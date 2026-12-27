import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

const catalog = (port = 1) => ({providers:{local:{
  api:'openai-completions',apiKey:'private-test-key',baseUrl:'http://127.0.0.1:'+port+'/v1',
  models:[{id:'alpha',reasoning:true},{id:'beta',reasoning:true}],
}}})

test('web model rotation uses live models, honors queue modes and persists only on request', {timeout:25000}, async t => {
  const seen = []
  const release = Promise.withResolvers()
  const server = createServer(async (req,res) => {
    let raw = ''
    for await (const chunk of req) raw += chunk
    const body = JSON.parse(raw)
    seen.push(body)
    if (seen.length === 1) await release.promise
    res.writeHead(200,{'Content-Type':'text/event-stream'})
    res.end('data: '+JSON.stringify({id:'reply',model:body.model,object:'chat.completion.chunk',
      choices:[{index:0,delta:{role:'assistant',content:'done'},finish_reason:'stop'}]})+'\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>{release.resolve();server.closeAllConnections();server.close()})
  const {headers,request,wait,cwd,restart} = await launch(t,{models:catalog(server.address().port)})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  const saved = async()=>JSON.parse(await readFile(join(dirname(cwd),'agent','settings.json'),'utf8'))
  async function setting(key,value) {
    await request('settings',{key,value})
    const state = await wait()
    assert.equal(state.error,undefined)
    assert.equal(String(state.settings[key]),value)
  }
  await setting('steeringMode','all')
  await setting('followUpMode','all')
  await setting('transport','sse')
  await setting('httpIdleTimeoutMs','60000')
  await setting('cacheWarmingMode','off')
  await request('settings',{key:'steeringMode',value:'invalid'})
  assert.match((await wait()).error,/队列模式/)
  assert.equal((await saved()).steeringMode,'all')

  const scope = async(models,persist,base = null) => {
    const {revision,modelRevision} = base ?? await request('scoped-models')
    await request('scoped-models',{revision,modelRevision,models,persist})
    return wait()
  }
  const old = await request('scoped-models')
  assert.equal((await scope(['local/alpha'],false)).error,undefined)
  assert.equal((await saved()).enabledModels,undefined)
  await assert.rejects(scope(['local/beta'],true,old),/409/)
  assert.match((await scope(['local/missing'],true)).error,/不可用/)
  assert.deepEqual((await request('scoped-models')).models,['local/alpha'])
  assert.equal((await saved()).enabledModels,undefined)
  const order = ['local/beta','local/alpha']
  assert.equal((await scope(order,true)).error,undefined)
  assert.deepEqual((await saved()).enabledModels,order)
  await assert.rejects(request('model/cycle',{direction:'unknown'}),/400/)
  assert.equal((await wait()).model.id,'faux-1')
  await request('model/cycle',{direction:'backward'})
  assert.equal((await wait()).model.id,'alpha')
  await request('model/cycle',{direction:'forward'})
  assert.equal((await wait()).model.id,'beta')
  await request('prompt',{message:'start'})
  const {runId} = await wait(s=>s.busy && seen.length===1)
  for (const streamingBehavior of ['followUp','steer']) {
    for (const n of [1,2]) await request('prompt',{message:streamingBehavior+n,streamingBehavior,runId})
  }
  release.resolve()
  const done = await wait()
  assert.equal(done.queued,undefined)
  assert.deepEqual(seen.map(r=>r.model),['beta','beta','beta'])
  assert.match(JSON.stringify(seen[1].messages),/steer1.*steer2/)
  assert.doesNotMatch(JSON.stringify(seen[1].messages),/followUp1/)
  assert.match(JSON.stringify(seen[2].messages),/followUp1.*followUp2/)

  await restart()
  const restored = await wait()
  headers['X-Hiro-Session'] = restored.sessionId
  assert.deepEqual((await request('scoped-models')).models,order)
  assert.equal(restored.settings.followUpMode,'all')
  assert.equal(restored.settings.httpIdleTimeoutMs,60000)
  assert.equal((await scope([],true)).error,undefined)
  assert.equal((await saved()).enabledModels,undefined)
})

test('browser separates session thinking, defaults and model rotation from menu visibility', async t => {
  const {url,wait,request,headers} = await launch(t,{models:catalog()})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage({viewport:{width:390,height:844}})
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const input = page.getByRole('textbox',{name:'消息'})
  await input.fill('/scoped-models')
  await input.press('Enter')
  const dialog = page.getByRole('dialog',{name:'设置'})
  const button = name=>dialog.getByRole('button',{name,exact:true})
  await button('清空').click()
  await dialog.getByRole('checkbox',{name:'轮换 local / alpha'}).check()
  await button('仅应用到本会话').click()
  await dialog.getByText('1 / 3',{exact:true}).waitFor()
  await button('下一个模型').click()
  await wait(s=>!s.busy && s.model.id==='alpha')
  await dialog.getByLabel('思考强度',{exact:true}).selectOption('high')
  const state = await wait(s=>!s.busy && s.settings.thinking==='high')
  assert.equal(state.settings.globalThinking,undefined)
  await button('保存当前值').click()
  await wait(s=>!s.busy && s.settings.globalThinking==='high')
  const override = dialog.getByLabel('此模型默认推理')
  await override.selectOption('low')
  await wait(s=>!s.busy && s.settings.modelThinking==='low' && s.settings.thinking==='low')
  await dialog.getByLabel('思考强度',{exact:true}).locator('option:checked[value=low]').waitFor({state:'attached'})
  await request('settings',{key:'modelThinking',value:'medium',model:'local/beta'})
  assert.match((await wait()).error,/已变化/)
  await override.selectOption('')
  await wait(s=>!s.busy && !s.settings.modelThinking && s.settings.thinking==='high')
  assert.equal(await dialog.getByLabel('当前模型').locator('option').count(),3)
  await button('运行').click()
  await dialog.getByLabel('引导消息').selectOption('all')
  await wait(s=>!s.busy && s.settings.steeringMode==='all')
  await dialog.getByRole('switch',{name:'阻止发送图片'}).click()
  await wait(s=>!s.busy && s.settings.blockImages)
  await dialog.locator('[role=switch][aria-label=自动调整图片大小]:disabled').waitFor()
  assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth))
})
