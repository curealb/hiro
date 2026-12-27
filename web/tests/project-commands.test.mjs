import assert from 'node:assert/strict'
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
