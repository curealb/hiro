import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('report dialogs require explicit consent and only the chosen local ZIP is downloaded', async t => {
  const {url,request,wait} = await launch(t)
  await request('prompt',{message:'What is 20+22?'})
  const initial = await wait()
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(7000)
  const submitted = []
  // Real uploads are covered separately with a loopback-only test gateway.
  // Never forward a share from the browser fixture.
  await page.route('**/api/reports*', route => {
    const req = route.request()
    if (req.method() === 'POST') {
      const body = req.postDataJSON()
      submitted.push(body.preview.kind)
      if (body.preview.kind === 'share') return route.abort()
    }
    return route.continue()
  })
  await page.goto(url.href)
  const input = page.getByRole('textbox',{name:'消息'})
  const button = name=>page.getByRole('button',{name,exact:true})
  const send = async text=>{
    await input.fill(text)
    await button('发送').click()
  }
  const panel = page.getByRole('dialog')
  await send('/share')
  await panel.getByText('https://pi-in-go.dev',{exact:true}).waitFor()
  assert.equal(await button('确认上传').isEnabled(),false)
  await panel.getByRole('checkbox').check()
  assert.equal(await button('确认上传').isEnabled(),true)
  await button('取消').click()
  assert.deepEqual(submitted,[])
  await send('/bug example error')
  assert.equal(await panel.getByRole('textbox').inputValue(),'example error')
  await panel.getByRole('checkbox').check()
  await panel.getByRole('textbox').fill('local description')
  assert.equal(await button('下载 ZIP').isEnabled(),false)
  await panel.getByRole('combobox').selectOption('summary')
  await panel.getByText(/test-faux\/faux-1/).waitFor()
  assert.equal(await button('下载 ZIP').isEnabled(),false)
  await panel.getByRole('checkbox').check()
  const download = page.waitForEvent('download')
  await button('下载 ZIP').click()
  const zip = await readFile(await (await download).path())
  assert.ok(zip.includes('summary.md'))
  assert.ok(!zip.includes('session.jsonl'))
  assert.deepEqual(submitted,['summary'])
  assert.deepEqual((await wait()).messages,initial.messages)
})

test('changing session closes an open bug report and discards the old description', async t => {
  const {url,request,wait,headers} = await launch(t)
  const first = await wait()
  headers['X-Hiro-Session'] = first.sessionId
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const input = page.getByRole('textbox',{name:'消息'})
  const panel = page.getByRole('dialog')
  const open = async message=>{
    await input.fill(message)
    await page.getByRole('button',{name:'发送',exact:true}).click()
    await panel.waitFor()
  }
  await open('/bug first session only')
  await panel.getByText(first.sessionId,{exact:true}).waitFor()
  await panel.getByRole('textbox').fill('private edit')
  await panel.getByRole('checkbox').check()
  await request('sessions',{})
  const next = await wait(s=>!s.busy && s.sessionId!==first.sessionId)
  await panel.waitFor({state:'detached'})
  await open('/bug')
  await panel.getByText(next.sessionId,{exact:true}).waitFor()
  assert.equal(await panel.getByRole('textbox').inputValue(),'')
  assert.equal(await panel.getByRole('checkbox').isChecked(),false)
})
