import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFile } from 'node:fs/promises'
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

test('session files round-trip to a new ID in the active workspace without replaying prompts', async t => {
  const {url, request, wait, headers, cwd} = await launch(t)
  const initial = await wait()
  headers['X-Hiro-Session'] = initial.sessionId
  await request('prompt', {message:'What is 20+22?'})
  const first = await wait()
  const browser = await chromium.launch({ executablePath:process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  await page.locator('.session-title').click()
  const download = async format => {
    const result = page.waitForEvent('download')
    await page.getByRole('button', {name:'导出 '+format}).click()
    return readFile(await (await result).path(),'utf8')
  }
  const jsonl = await download('JSONL')
  const records = jsonl.trim().split('\n').map(line => JSON.parse(line))
  assert.equal(records[0].id, first.sessionId)
  assert.equal(records.at(-1).message.role, 'assistant')
  assert.match(await download('HTML'), /<html/i)
  const upload = body => fetch(new URL('/api/sessions/import', url), { method:'POST', headers, body })
  for (const bad of ['{}',jsonl+'broken',jsonl+JSON.stringify(records.at(-1))]) {
    assert.equal((await upload(bad)).status,400)
    assert.equal((await wait()).sessionId,first.sessionId)
  }
  assert.equal((await request('sessions')).length,1)
  records[0].cwd = '/do-not-switch-here'
  const buffer = Buffer.from(records.map(row => JSON.stringify(row)).join('\n'))
  await page.getByLabel('选择会话文件').setInputFiles({name:'copy.jsonl',mimeType:'application/octet-stream',buffer})
  await page.getByRole('button',{name:'确认导入'}).click()
  const copy = await wait(s => !s.busy && s.sessionId !== first.sessionId)
  assert.equal(copy.cwd,cwd)
  assert.deepEqual(copy.messages,first.messages)
  assert.equal((await upload(jsonl)).status,409)
  assert.equal((await request('sessions')).length,2)
  await page.reload()
  await page.getByText('42',{exact:true}).first().waitFor()
})
