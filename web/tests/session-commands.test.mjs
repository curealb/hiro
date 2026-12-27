import assert from 'node:assert/strict'
import { test } from 'node:test'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('browser commands and terminal-only inputs stay out of the transcript', async t => {
  const { url, request, wait, headers } = await launch(t, { extensions:true })
  const initial = await wait()
  headers['X-Hiro-Session'] = initial.sessionId
  for (const message of ['/exit', '/share', '/tree', '/plan invalid', '/export host.jsonl']) {
    await assert.rejects(request('prompt', {message}), /400.*未发送/)
  }
  await assert.rejects(request('prompt',{message:' /name foo',references:[{kind:'file',value:'parity-read-target.txt'}]}), /400.*附件/)
  const browser = await chromium.launch({ executablePath:process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  await page.goto(url.href)
  const input = page.locator('[data-composer-input][contenteditable=true]')
  const send = async text => {
    await input.fill(text)
    await page.getByRole('button',{name:'发送',exact:true}).click()
  }
  await send('/session')
  await page.getByRole('dialog',{name:'会话详情'}).waitFor()
  await page.getByRole('button',{name:'关闭面板'}).click()
  await send('/plan')
  await wait(s => !s.busy && s.mode === 'plan')
  await send('/plan cancel')
  await wait(s => !s.busy && s.mode === 'standard')
  await send('/name local-only')
  const state = await wait(s => !s.busy && s.name === 'local-only')
  assert.equal(state.messages.length,0)
  await send('/exit')
  await page.getByText(/网页暂不支持此指令/).waitFor()
  assert.equal(await input.innerText(),'/exit')
  assert.equal((await wait()).messages.length,0)
})
