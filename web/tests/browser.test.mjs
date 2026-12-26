import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile, rm } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('a fresh browser opens the bare fixed address and reconnects without storing a token', async t => {
  const { restart } = await launch(t)
  const url = await restart()
  assert.equal(url.href, url.origin + '/')
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  const input = page.getByRole('textbox', {name: '消息'})
  const stored = () => page.evaluate(() => [localStorage.getItem('hiro-access'), sessionStorage.getItem('hiro-access')])
  await page.goto(url.origin)
  await input.waitFor()
  assert.equal(page.url(), url.href)
  assert.deepEqual(await stored(), [null, null])
  const reconnected = page.waitForResponse(r => r.url().endsWith('/api/events') && r.ok(), {timeout:10000})
  assert.equal((await restart()).href, url.href)
  await reconnected
  await input.fill('What is 20+22?')
  await input.press('Enter')
  await page.getByText('42', {exact: true}).waitFor()
  await page.evaluate(() => localStorage.setItem('hiro-access', 'expired'))
  await page.reload()
  await page.getByText('42', {exact: true}).waitFor()
  assert.deepEqual(await stored(), [null, null])
})

test('a verified fixed link survives restarting both Hiro and the browser until reset', async t => {
  const { cwd, url: temporary, restart } = await launch(t, { extra: ['--require-token'] })
  const home = dirname(cwd)
  const open = () => chromium.launchPersistentContext(join(home, 'browser'), {
    executablePath: process.env.CHROMIUM_BIN, timeout: 15000,
  })
  const ready = page => page.getByRole('textbox', {name:'消息'}).waitFor({timeout:6000})
  const locked = page => page.getByText(/在终端中显示的完整链接/).waitFor({timeout:6000})
  let browser = await open()
  try {
    const tab = await browser.newPage()
    await tab.goto(temporary.href)
    await ready(tab)
    await tab.close()
    const page = await browser.newPage()
    await page.goto(temporary.origin)
    await locked(page)

    const first = await restart()
    assert.ok(first.hash && first.hash !== temporary.hash)
    await page.goto(first.href)
    await ready(page)
    assert.equal(new URL(page.url()).hash, '')
    const reconnected = page.waitForResponse(r => r.url().endsWith('/api/events') && r.ok(), {timeout:10000})
    const second = await restart()
    assert.ok(first.href === second.href, 'fixed link changed after restart')
    await reconnected
    await ready(page)
    await browser.close()

    browser = await open()
    const reopened = await browser.newPage()
    await reopened.goto(first.origin)
    await ready(reopened)
    await reopened.goto(first.origin+'/#invalid')
    await locked(reopened)
    await reopened.reload()
    await ready(reopened)

    await rm(join(home,'agent','web','access-'+first.port+'.json'))
    const reset = await restart()
    assert.ok(reset.hash !== first.hash)
    await reopened.reload()
    await locked(reopened)
    await reopened.goto(reset.href)
    await ready(reopened)
  } finally {
    await browser.close()
  }
})

test('continue a CLI session over a forwarded port and reject stale tabs', async t => {
  const { createServer, connect } = await import('node:net')
  const { url, wait, headers, restart } = await launch(t, { initialPrompt: 'What is 20+22?', extra: ['--continue'] })
  const proxy = createServer(client => {
    const upstream = connect(Number(url.port), url.hostname)
    client.on('error', () => upstream.destroy())
    upstream.on('error', () => client.destroy())
    client.pipe(upstream).pipe(client)
  })
  await new Promise(resolve => proxy.listen(0, '127.0.0.1', resolve))
  t.after(() => proxy.close())
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const local = new URL(url)
  local.port = proxy.address().port
  const temporary = await browser.newPage()
  temporary.setDefaultTimeout(6000)
  await temporary.goto(local.origin)
  await temporary.getByText(/在终端中显示的完整链接/).waitFor()
  await temporary.goto(local.href)
  await temporary.getByText('42', {exact: true}).waitFor()
  await temporary.close()

  await restart()
  const first = await wait()
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(local.origin)
  await page.getByText('42', {exact: true}).waitFor()
  const input = page.getByRole('textbox', {name: '消息'})
  await input.fill('Run: read parity-read-target.txt')
  await input.press('Enter')
  await page.getByText('done', {exact: true}).waitFor()
  assert.equal((await wait()).sessionId, first.sessionId)
  await page.getByRole('button', {name: '新建会话', exact: true}).click()
  await wait(s => !s.busy && s.sessionId !== first.sessionId)
  const stale = await fetch(new URL('/api/prompt', local), {
    method: 'POST', headers: { ...headers, 'X-Hiro-Session': first.sessionId },
    body: JSON.stringify({message: 'stale'}),
  })
  assert.equal(stale.status, 409)
  assert.equal((await wait()).messages.length, 0)
})

test('page through a long persisted conversation and keep the reading position', async t => {
  const { url } = await launch(t, { initialPrompt: 'What is 20+22?', extraTurns: 500, extra: ['--continue'] })
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  await page.getByText('assistant-500', {exact: true}).waitFor()
  const rows = page.locator('.transcript .markdown')
  assert.equal(await rows.count(), 40)
  const earlier = page.getByRole('button', {name: '加载更早的消息'})
  await earlier.scrollIntoViewIfNeeded()
  const anchor = page.getByText('assistant-461', {exact: true})
  const before = await anchor.boundingBox()
  await earlier.click()
  await page.getByText('assistant-421', {exact: true}).waitFor()
  assert.equal(await rows.count(), 80)
  assert.ok(Math.abs(before.y - (await anchor.boundingBox()).y) < 2)
  const input = page.getByRole('textbox', {name: '消息'})
  await input.fill('What is 20+22?')
  await input.press('Enter')
  await page.getByText('42', {exact: true}).waitFor()
  assert.equal(await rows.count(), 81)
})

test('a missing provider leaves the draft intact', async t => {
  const { url, wait } = await launch(t, { faux: false })
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  await page.getByText(/请在终端运行 hiro login/).waitFor()
  const input = page.getByRole('textbox', {name: '消息'})
  await input.fill('待配置后发送')
  await input.press('Enter')
  assert.ok(await page.getByRole('button', { name: '发送' }).isDisabled())
  assert.equal(await input.innerText(), '待配置后发送')
  assert.equal((await wait()).messages.length, 0)
})

test('browser chat, approval across reload, history, narrow layout', async t => {
  const { cwd, url } = await launch(t)
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1360, height: 820 }, locale: 'zh-CN' })
  page.setDefaultTimeout(6000)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()) })
  async function screenshot(name) {
    if (process.env.SCREENSHOTS) await page.screenshot({ path: join(process.env.SCREENSHOTS, name + '.png') })
  }
  async function checkSidebarLogo() {
    const logo = page.locator('aside img[src="/hiro.png"]')
    const bounds = await logo.evaluate(async img => {
      await img.decode()
      const box = img.getBoundingClientRect()
      return { width: box.width, height: box.height, ratio: img.naturalWidth / img.naturalHeight }
    })
    assert.ok(bounds.height > 0 && bounds.height <= 30)
    assert.ok(Math.abs(bounds.width - bounds.height * bounds.ratio) < 1)
  }
  const input = page.getByRole('textbox', {name: '消息'})
  async function checkHome() {
    const picker = page.locator('.workspace-row').getByRole('button', {name:'切换工作区'})
    await picker.waitFor()
    assert.equal(await picker.getAttribute('title'), cwd)
    await input.waitFor()
    assert.equal(await page.locator('main h1, main img').count(), 0)
  }
  const button = name => page.getByRole('button', {name, exact: true})
  async function send(text) {
    await input.click()
    await page.keyboard.insertText(text)
    await button('发送').click()
  }
  try {
    await page.goto(url.href)
    await checkHome()
    assert.equal(new URL(page.url()).hash, '')
    assert.equal(await page.locator('link[rel=icon]').getAttribute('href'), '/hiro.png')
    await checkSidebarLogo()
    await screenshot('home')
    await input.click()
    await page.keyboard.insertText('中文')
    await input.dispatchEvent('keydown', {key: 'Enter', keyCode: 229, isComposing: true})
    await page.keyboard.press('Shift+Enter')
    await page.keyboard.insertText('What is 20+22?')
    await page.keyboard.press('Enter')
    await page.getByText('42', {exact: true}).first().waitFor()
    await send('Run: read parity-read-target.txt')
    await page.getByRole('button', {name: /read.*parity-read-target/}).click()
    await page.getByText('hello from the project', {exact: true}).waitFor()
    await send('Run: write parity-write-output.txt')
    await button('允许一次').waitFor()
    await page.getByText('等待授权', {exact: true}).first().waitFor()
    await screenshot('approval')
    await page.reload()
    await page.getByText('查看调用参数').click()
    assert.match(await page.locator('details pre').innerText(), /hello from faux/)
    await button('拒绝').click()
    await page.getByText('失败', {exact: false}).first().waitFor()
    await assert.rejects(readFile(join(cwd, 'parity-write-output.txt')), {code: 'ENOENT'})
    await send('Run: write parity-write-output.txt')
    await button('允许一次').click()
    await page.getByText('wrote', {exact: true}).last().waitFor()
    await button('新建会话').click()
    await checkHome()
    assert.match(await readFile(join(cwd, 'parity-write-output.txt'), 'utf8'), /hello from faux/)
    await page.getByRole('navigation').getByText(/中文/).first().click()
    await page.getByText('42', {exact: true}).first().waitFor()
    await send('markdown parity fixture')
    await page.getByRole('table').waitFor()
    await screenshot('chat')
    await button('深色模式').click()
    await page.setViewportSize({ width: 390, height: 844 })
    await button('展开侧栏').waitFor()
    await screenshot('mobile')
    await button('展开侧栏').click()
    await button('新建会话').click()
    await checkHome()
    await screenshot('mobile-home')
    assert.equal(await page.evaluate(() => document.body.scrollWidth), 390)
    assert.deepEqual(errors, [])
  } catch (err) {
    await screenshot('failure')
    console.error(errors, (await page.locator('body').innerText()).slice(-850))
    throw err
  }
})

test('model selection, streaming, reload during generation and abort', async t => {
  const { createServer } = await import('node:http')
  const requests = []
  const server = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    requests.push(JSON.parse(body).model)
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    const send = (delta, finish_reason = null) => res.write('data: ' + JSON.stringify({
      id: 'completion', model: 'stream-2', object: 'chat.completion.chunk',
      choices: [{ index: 0, delta, finish_reason }],
    }) + '\n\n')
    send({role: 'assistant', content: '第一段回答'})
    if (requests.length > 1) {
      send({content: '，第二段回答。\n\n```go\nfmt.Println("hello")\n```'}, 'stop')
      res.end('data: [DONE]\n\n')
    }
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => { server.closeAllConnections(); server.close() })
  const { url, wait, request } = await launch(t, {models: {providers: {local: {
    api: 'openai-completions', apiKey: 'test-only', baseUrl: 'http://127.0.0.1:' + server.address().port + '/v1',
    models: [{id: 'stream-2', name: 'Streaming Test'}],
  }}}})
  const models = await request('models')
  assert.ok(models.some(m => m.id === 'stream-2'), JSON.stringify(models))
  assert.ok(!JSON.stringify(models).includes('test-only'))
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  try {
    const select = page.getByRole('combobox', {name: '模型'})
    await select.selectOption({label: 'local / Streaming Test'})
    await wait(s => !s.busy && s.model.id === 'stream-2')
    const send = async () => {
      await page.getByRole('textbox', {name: '消息'}).click()
      await page.keyboard.insertText('请分段回答')
      await page.getByRole('button', {name:'发送'}).click()
    }
    await send()
    await page.getByText('第一段回答', {exact: true}).waitFor()
    await page.reload()
    await page.getByText('第一段回答', {exact: true}).waitFor()
    await page.getByRole('button', {name:'停止'}).click()
    await wait()
    await send()
    await page.getByText('第一段回答，第二段回答。').waitFor()
    assert.match(await page.locator('pre code').innerText(), /fmt\.Println\("hello"\)/)
    assert.deepEqual(requests, ['stream-2', 'stream-2'])
  } catch (err) {
    console.error(requests, (await page.locator('body').innerText()).slice(-750))
    throw err
  }
})
