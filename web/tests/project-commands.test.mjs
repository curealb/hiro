import assert from 'node:assert/strict'
import {readFile, writeFile} from 'node:fs/promises'
import {dirname, join} from 'node:path'
import {test} from 'node:test'
import {chromium} from 'playwright-core'
import {launch} from './fixture.mjs'

async function open(t, url) {
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const input = page.locator('[data-composer-input][contenteditable=true]')
  const send = async text => {
    await input.fill(text)
    await input.press('Enter')
  }
  const button = name => page.getByRole('button',{name,exact:true})
  return {page,send,button,input}
}

test('project trust applies only the confirmed scope and rejects stale parent decisions', async t => {
  const {url,cwd,request,headers,wait} = await launch(t)
  const initial = await wait()
  headers['X-Hiro-Session'] = initial.sessionId
  const before = await request('trust')
  const deny = {target:cwd,trust:false,confirmed:true,before}
  await assert.rejects(request('trust',{...deny,confirmed:false}),/400/)
  await assert.rejects(request('trust',{...deny,target:dirname(dirname(cwd)),trust:true}),/409/)
  assert.deepEqual(await request('trust'),before)
  const {page,send,button} = await open(t,url)
  await send('/trust')
  await page.getByLabel('下次启动时').selectOption('deny')
  await button('确认保存').click()
  await page.getByText(/重启 Hiro 后生效/).waitFor()
  const current = await request('trust')
  assert.equal(current.active,before.active)
  assert.equal(current.saved.Path,cwd)
  assert.equal(current.saved.Decision,false)
  await assert.rejects(request('trust',{...deny,trust:true}),/409/)
  const parent = dirname(cwd)
  const file = join(parent,'agent','trust.json')
  const saved = JSON.parse(await readFile(file,'utf8'))
  assert.equal(saved[cwd],false)
  await writeFile(file,JSON.stringify({...saved,[parent]:false}))
  const trustParent = {target:parent,trust:true,confirmed:true,before:current}
  await assert.rejects(request('trust',trustParent),/409/)
  assert.equal(JSON.parse(await readFile(file,'utf8'))[parent],false)
  await request('trust',{...trustParent,before:await request('trust')})
  const inherited = await request('trust')
  assert.equal(inherited.saved.Path,parent)
  assert.equal(inherited.saved.Decision,true)
  assert.equal(inherited.active,before.active)
  assert.equal(JSON.parse(await readFile(file,'utf8'))[cwd],undefined)
  assert.deepEqual((await wait()).messages,initial.messages)
})

test('logout requires confirmation for a stored credential and does not expose or remove other keys', async t => {
  const {cwd,request,headers,wait,restart} = await launch(t)
  const auth = join(dirname(cwd),'agent','auth.json')
  const data = {openai:{type:'api_key',key:'not-a-real-credential'},anthropic:{type:'api_key',key:'isolated-credential'},
    'removed-provider':{type:'api_key',key:'offline-credential'}}
  await writeFile(auth,JSON.stringify(data),{mode:0o600})
  const url = await restart()
  headers['X-Hiro-Session'] = (await wait()).sessionId
  const accounts = await request('accounts')
  assert.doesNotMatch(JSON.stringify(accounts),/not-a-real-credential|isolated-credential|offline-credential/)
  assert.equal(accounts.find(p=>p.id==='openai').stored,'api_key')
  await assert.rejects(request('logout',{provider:'openai',kind:'api_key'}),/400/)
  await assert.rejects(request('logout',{provider:'openai',kind:'oauth',confirmed:true}),/409/)
  assert.deepEqual(JSON.parse(await readFile(auth,'utf8')),data)
  const {version} = accounts.find(p=>p.id==='openai')
  assert.ok(version)
  data.openai.key = 'replacement-credential'
  await writeFile(auth,JSON.stringify(data))
  await assert.rejects(request('logout',{provider:'openai',kind:'api_key',version,confirmed:true}),/409/)
  assert.deepEqual(JSON.parse(await readFile(auth,'utf8')),data)
  const {page,button,send} = await open(t,url)
  await send('/logout openai')
  await button('退出 openai').click()
  assert.equal(await page.getByLabel('搜索提供商').count(),0)
  await button('确认退出').click()
  await page.getByLabel('搜索提供商').waitFor()
  assert.equal(await page.getByLabel('搜索提供商').inputValue(),'openai')
  assert.equal((await request('accounts')).find(p=>p.id==='openai').stored,undefined)
  assert.deepEqual(JSON.parse(await readFile(auth,'utf8')),{anthropic:data.anthropic,'removed-provider':data['removed-provider']})
  await page.getByLabel('搜索提供商').fill('removed-provider')
  await button('退出 removed-provider').click()
  await button('确认退出').click()
  await page.getByText('没有匹配的提供商',{exact:true}).waitFor()
  assert.deepEqual(JSON.parse(await readFile(auth,'utf8')),{anthropic:data.anthropic})
})

test('copy and bundled release notes stay in the browser, outside model history', async t => {
  const {url,request,wait} = await launch(t)
  await request('prompt',{message:'What is 20+22?'})
  const first = await wait()
  const {page,send} = await open(t,url)
  await page.context().grantPermissions(['clipboard-read','clipboard-write'])
  await send('/copy')
  await page.getByText('已复制最后一条回复',{exact:true}).waitFor()
  assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),'42')
  await send('/changelog')
  const select = page.getByLabel('发布版本')
  const entries = await request('changelog')
  assert.ok(entries.versions.length>1)
  await select.selectOption('1')
  const body = page.getByRole('dialog').locator('.markdown')
  await body.waitFor()
  assert.ok((await body.innerText()).includes(entries.versions[1].replace(/^v/,'')))
  await assert.rejects(request('changelog?index=-1'),/400/)
  assert.deepEqual((await wait()).messages,first.messages)
})

test('model and thinking commands use runtime settings, model rotation keys only act in the composer', async t => {
  const {request,headers,wait,url} = await launch(t,{models:{providers:{local:{
    api:'openai-completions',apiKey:'test-only',baseUrl:'http://127.0.0.1:1/v1',
    models:[{id:'alpha',reasoning:true},{id:'beta',reasoning:true}],
  }}}})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  async function command(message) {
    await request('prompt',{message})
    return wait()
  }
  assert.equal((await command('/model local/alpha')).model.id,'alpha')
  assert.equal((await command('/thinking HIGH')).settings.thinking,'high')
  assert.equal((await command('/compaction multi-tier')).settings.strategy,'multi-tier')
  assert.equal((await command('/model beta')).model.id,'beta')
  const failed = await command('/model unknown/missing')
  assert.match(failed.error,/未找到/)
  assert.equal(failed.model.id,'beta')
  const {input} = await open(t,url)
  await input.fill('unsent draft')
  await input.press('Control+p')
  await wait(s=>!s.busy && s.model.id!=='beta')
  await input.press('Control+Shift+p')
  const restored=await wait(s=>!s.busy && s.model.id==='beta')
  assert.equal((await input.innerText()).trim(),'unsent draft')
  assert.equal(restored.messages.length,0)
})
