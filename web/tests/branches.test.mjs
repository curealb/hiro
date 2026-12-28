import test from 'node:test'
import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('tree navigation, labels, fork and clone reconcile the active session and reject stale mutations', async t => {
  const {request, wait, headers} = await launch(t)
  const source = (await wait()).sessionId
  headers['X-Hiro-Session'] = source
  const prompt = async message => {
    await request('prompt', {message})
    return wait()
  }
  const change = (tree, action, entryId, options) =>
    request('branches', {revision: tree.revision, leafId: tree.leafId, action, entryId, ...options})
  await prompt('What is 20+22?')
  const first = await request('branches')
  await prompt('later question What is 20+22?')
  await assert.rejects(change(first, 'clone'), /409/)
  const second = await request('branches')
  assert.deepEqual(second.nodes.map(n=>n.role), ['user','assistant','user','assistant'])
  const target = second.nodes[1].id
  await assert.rejects(change(second, 'fork', target), /400/)
  assert.equal((await wait()).messages.length,4)
  await change(second, 'label', target, {label:'checkpoint'})
  const labelled = await request('branches')
  assert.equal(labelled.nodes[1].label, 'checkpoint')
  await change(labelled, 'navigate', target)
  assert.equal((await wait()).messages.length,2)
  await prompt('new branch What is 20+22?')
  const branched = await request('branches')
  assert.equal(branched.nodes.filter(n=>n.parent===target).length,2)
  await change(branched, 'fork', second.nodes[2].id)
  const fork = await wait()
  assert.notEqual(fork.sessionId, source)
  assert.equal(fork.messages.length,2)
  await assert.rejects(change(branched, 'clone'),/409/)
  headers['X-Hiro-Session'] = fork.sessionId
  await change(await request('branches'), 'clone')
  const clone = await wait()
  assert.notEqual(clone.sessionId, fork.sessionId)
  assert.equal(clone.messages.length,2)
  headers['X-Hiro-Session'] = clone.sessionId
  await request('sessions/'+source+'/activate',{})
  const restored = await wait()
  assert.equal(restored.messages[2].text,'new branch What is 20+22?')
  headers['X-Hiro-Session'] = source
  assert.equal((await request('branches')).nodes[1].label,'checkpoint')
})

test('history searches body text and only deletes an explicitly confirmed, unchanged, inactive session', async t => {
  const {request, wait, headers} = await launch(t)
  const source = (await wait()).sessionId
  headers['X-Hiro-Session'] = source
  await request('prompt',{message:'What is 20+22?'})
  await wait()
  await request('sessions/rename',{name:'A short name'})
  await wait()
  const [item] = await request('history?q=42')
  assert.equal(item.id,source)
  assert.equal(item.name,'A short name')
  const cwd = item.cwd
  const remove = overrides => request('history',{id:item.id,cwd,version:item.version,confirmed:true,...overrides})
  await assert.rejects(remove(),/409/)
  await request('sessions',{})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  await assert.rejects(remove({confirmed:false}), /400/)
  await assert.rejects(remove({version:'stale'}), /409/)
  await assert.rejects(remove({cwd:cwd+'/..'}), /409/)
  await assert.rejects(remove({id:'../'+item.id}), /409/)
  assert.equal((await request('history?q=42')).length,1)
  await remove()
  assert.equal((await request('history?q=42')).length,0)
  assert.ok(!(await request('sessions')).some(s=>s.id===source))
})

test('browser forks an earlier question into the editor and searches and deletes inactive history', async t => {
  const {url, request, wait} = await launch(t)
  const first = (await wait()).sessionId
  await request('prompt',{message:'What is 20+22?'})
  await wait()
  const original = 'another question What is 20+22?'
  await request('prompt',{message:original})
  await wait()
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(7000)
  await page.goto(url.href)
  const input = page.getByRole('textbox',{name:'消息'})
  const button = name=>page.getByRole('button',{name,exact:true})
  await input.fill('/fork')
  await button('发送').click()
  const panel = page.getByRole('dialog')
  await panel.getByText(original,{exact:true}).click()
  await button('创建分叉会话').click()
  await panel.waitFor({state:'detached'})
  const branch = await wait(s=>!s.busy && s.sessionId!==first)
  assert.equal(branch.messages.length,2)
  assert.equal((await input.innerText()).trim(),original)
  await button('更多').click()
  await button('搜索历史').click()
  await page.getByRole('textbox',{name:'搜索历史正文'}).fill('another question')
  await panel.getByRole('button',{name:/删除会话/}).click()
  await button('确认删除').click()
  await panel.getByText('没有匹配的会话').waitFor()
  assert.ok(!(await request('sessions')).some(s=>s.id===first))
  assert.equal((await wait()).sessionId,branch.sessionId)
})

test('optional branch summary is attached to the selected node without erasing the previous path', async t => {
  const {request, wait, headers} = await launch(t)
  headers['X-Hiro-Session'] = (await wait()).sessionId
  for (const message of ['What is 20+22?', 'again What is 20+22?']) {
    await request('prompt',{message})
    await wait()
  }
  const {revision,leafId,nodes} = await request('branches')
  await request('branches',{action:'navigate',revision,leafId,entryId:nodes[1].id,summarize:true,instructions:'Keep decisions'})
  const tree = await request('branches')
  const summary = tree.nodes.find(n=>n.role==='branch_summary')
  assert.equal(tree.current,summary.id)
  assert.equal(summary.parent,nodes[1].id)
  assert.match(summary.text,/exploring a conversation branch/)
  assert.ok(tree.nodes.some(n=>n.id===leafId))
})

test('a branch change resets paging and rejects a delayed prompt without clearing its draft', async t => {
  const {url,request,wait,headers} = await launch(t,{
    initialPrompt:'What is 20+22?',extraTurns:100,extra:['--continue'],
  })
  const before = await wait()
  headers['X-Hiro-Session'] = before.sessionId
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  const errors = []
  page.on('pageerror',err=>errors.push(err.message))
  await page.goto(url.href)
  await page.getByText('assistant-100',{exact:true}).waitFor()
  const earlier = page.getByRole('button',{name:'加载更早的消息'})
  assert.equal(await earlier.count(),1)
  const tree = await request('branches')
  const target = tree.nodes[1].id
  const pending = Promise.withResolvers()
  await page.route('**/api/prompt',route=>pending.resolve(route),{times:1})
  const editor = page.getByRole('textbox',{name:'消息'})
  const message = 'draft for previous branch'
  await editor.fill(message)
  await editor.press('Enter')
  const route = await pending.promise
  assert.equal(route.request().headers()['x-hiro-transcript'],before.transcriptId)
  await request('branches',{action:'navigate',entryId:target,revision:tree.revision,leafId:tree.leafId})
  const after = await wait()
  assert.equal(after.sessionId,before.sessionId)
  assert.notEqual(after.transcriptId,before.transcriptId)
  assert.equal(after.messages.length,2)
  await page.getByText('42',{exact:true}).first().waitFor()
  assert.equal(await earlier.count(),0)
  const response = page.waitForResponse('**/api/prompt')
  await route.continue()
  assert.equal((await response).status(),409)
  await page.getByText(/会话状态已变化/).waitFor()
  assert.equal(await editor.innerText(),message)
  assert.deepEqual((await wait()).messages,after.messages)
  assert.deepEqual(errors,[])

  // The HTML payload must contain only the selected branch, even if a
  // different leaf is still the last entry in the backing log.
  const exportHTML = () => fetch(new URL('/api/sessions/export?format=html',url),{method:'POST',headers,body:'{}'})
  headers['X-Hiro-Transcript'] = before.transcriptId
  assert.equal((await exportHTML()).status,409)
  headers['X-Hiro-Transcript'] = after.transcriptId
  const html = await (await exportHTML()).text()
  const encoded = html.match(/<script id="session-data" type="application\/json">([^<]+)</)[1]
  const payload = JSON.parse(Buffer.from(encoded,'base64'))
  assert.equal(payload.leafId,target)
  assert.match(JSON.stringify(payload.entries),/What is 20/)
  assert.doesNotMatch(JSON.stringify(payload.entries),/assistant-100/)
})

test('earlier pages and reading position survive switching and reloading', async t=>{
  const {url,request,wait}=await launch(t,{initialPrompt:'What is 20+22?',extraTurns:100,extra:['--continue']})
  const first=await wait()
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page=await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const earlier=page.getByRole('button',{name:'加载更早的消息'})
  await earlier.click()
  await earlier.click()
  const target=page.getByText('assistant-15',{exact:true})
  await target.evaluate(el=>el.scrollIntoView({block:'center'}))
  await page.getByRole('button',{name:'滚动到最新'}).waitFor()
  const position=()=>target.evaluate(el=>el.getBoundingClientRect().top-el.closest('.scroller').getBoundingClientRect().top)
  const top=await position()
  await page.getByRole('button',{name:'新建会话',exact:true}).click()
  await target.waitFor({state:'detached'})
  await request('sessions/'+first.sessionId+'/activate',{})
  await wait()
  await target.waitFor()
  assert.ok(Math.abs(await position()-top)<3)
  assert.equal(await earlier.count(),0)
  await page.reload()
  await target.waitFor()
  assert.ok(Math.abs(await position()-top)<3)
  await page.getByRole('button',{name:'滚动到最新'}).click()
  await page.getByText('assistant-100',{exact:true}).waitFor()
  await page.getByRole('button',{name:'滚动到最新'}).waitFor({state:'detached'})
})
