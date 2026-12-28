import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { test } from 'node:test'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('queued web input reaches the model after tools, before follow-ups, exactly once', {timeout:15000}, async t => {
  const seen = []
  const first = Promise.withResolvers()
  const released = Promise.withResolvers()
  const server = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    const {messages,model} = JSON.parse(body)
    seen.push(messages)
    const tools = seen.length === 1
    if (tools) {
      first.resolve()
      await released.promise
    }
    const delta = tools ? {role:'assistant', tool_calls:[{
      id:'read1',index:0,type:'function',function:{name:'read',arguments:JSON.stringify({path:'parity-read-target.txt'})},
    }]} : {role:'assistant',content:'completed'}
    res.writeHead(200,{'Content-Type':'text/event-stream'})
    res.end('data: ' + JSON.stringify({id:'reply',model,object:'chat.completion.chunk',
      choices:[{index:0,delta,finish_reason:tools?'tool_calls':'stop'}]}) + '\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve))
  t.after(() => { released.resolve(); server.closeAllConnections(); server.close() })
  const {url, request, wait, headers} = await launch(t, { models:{providers:{local:{
    api:'openai-completions',apiKey:'test-only',baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',models:[{id:'queue'}],
  }}}})
  await request('model',{provider:'local',id:'queue'})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  await request('prompt',{message:'start'})
  await first.promise
  const {runId} = await request('messages')
  const steer = {runId,streamingBehavior:'steer',message:'redirect'}
  await assert.rejects(request('prompt',{...steer,runId:'stale'}), /409/)
  await assert.rejects(request('abort',{runId:'stale'}), /409/)
  await assert.rejects(request('prompt',{...steer,message:'/tree'}), /400/)
  await request('prompt',{...steer,message:'afterwards',streamingBehavior:'followUp'})
  await request('prompt',steer)
  await request('prompt',steer)
  const {queued} = await request('messages')
  assert.deepEqual(queued.map(q=>q.text),['afterwards','redirect','redirect'])
  assert.notEqual(queued[1].id,queued[2].id)
  const id = queued[1].id
  const reply = await fetch(new URL('/api/queue/withdraw',url),{method:'POST',headers,body:JSON.stringify({id})})
  assert.equal(reply.status,200)
  const {receipt,message} = await reply.json()
  assert.equal(message,steer.message)
  assert.ok(receipt)
  await assert.rejects(request('queue/withdraw',{id,receipt:'wrong'}),/409/)
  const paused = (await request('messages')).queued[1]
  assert.equal(paused.paused,true)
  assert.equal(paused.receipt,undefined)
  await request('queue/withdraw',{id,receipt})
  await assert.rejects(request('queue/withdraw',{id:queued[1].id}), /409/)
  assert.equal((await request('messages')).queued[1].id,queued[2].id)
  released.resolve()
  const done = await wait()
  assert.equal(done.queued,undefined)
  assert.equal(seen.length,3)
  assert.match(JSON.stringify(seen[1].at(-2)),/hello from the project/)
  assert.match(JSON.stringify(seen[1].at(-1)),/redirect/)
  assert.doesNotMatch(JSON.stringify(seen[1]),/afterwards/)
  assert.match(JSON.stringify(seen[2].at(-1)),/afterwards/)
  assert.deepEqual(done.messages.filter(m=>m.role==='user').map(m=>m.text), ['start','redirect','afterwards'])
  await assert.rejects(request('queue/withdraw',{id:queued[2].id}), /409/)
  await assert.rejects(request('prompt',steer), /409/)
})

test('withdrawal survives a lost draft and a failed acknowledgement without duplicate insertion', async t => {
  const {url,wait,request} = await launch(t)
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const editor = page.getByRole('textbox',{name:'消息'})
  const button = name => page.getByRole('button',{name,exact:true})
  await editor.fill('Run: write parity-write-output.txt')
  await button('发送').click()
  const {runId} = await wait(s=>s.dialog)
  await button('引导').waitFor()
  await page.getByLabel('选择附件').setInputFiles({name:'saved.txt',mimeType:'text/plain',buffer:Buffer.from('private attachment')})
  await editor.fill('recover once')
  await editor.press('Enter')
  const queued = await wait(s=>s.queued?.length===1)
  const endpoint = '**/api/queue/withdraw'
  await page.route(endpoint,async route=>{
    assert.equal((await route.fetch()).status(),200)
    const other = await route.fetch({postData:{id:queued.queued[0].id,reader:'another-tab'}})
    assert.equal(other.status(),423)
    assert.doesNotMatch(await other.text(),/saved.txt|recover once/)
    await route.abort('failed')
  },{times:1})
  await button('撤回').click()
  await page.getByText(/连接中断，请核对队列/).waitFor()
  const paused = await wait(s=>s.queued?.[0].paused)
  assert.equal(paused.queued[0].id,queued.queued[0].id)
  assert.doesNotMatch(JSON.stringify(paused.queued),/private attachment/)
  await page.reload()
  await page.getByText('未发送',{exact:true}).waitFor()
  let dropped = false
  await page.route(endpoint,route=>{
    if (!dropped && route.request().postDataJSON().receipt) {
      dropped = true
      return route.abort('failed')
    }
    return route.continue()
  })
  await button('撤回').click()
  await button('移除 saved.txt').waitFor()
  await button('确认取回').click()
  await wait(s=>!s.queued)
  assert.equal((await editor.innerText()).trim(),'recover once')
  assert.equal(await button('移除 saved.txt').count(),1)
  await request('abort',{runId})
  assert.ok(!(await wait()).messages.some(m=>m.text==='recover once'))
})

test('browser pending messages survive refresh, withdrawal restores the draft, abort never replays', async t => {
  const {request,wait,url} = await launch(t)
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage({viewport:{width:390,height:844}})
  page.setDefaultTimeout(5000)
  await page.goto(url.href)
  const editor = page.getByRole('textbox',{name:'消息'})
  const button = name => page.getByRole('button',{name,exact:true})
  await editor.fill('Run: write parity-write-output.txt')
  await button('发送').click()
  const {dialog} = await wait(s=>s.dialog)
  await button('引导').waitFor()
  await editor.fill('first')
  await editor.press('Enter')
  await wait(s=>s.queued?.length===1)
  await page.locator('[data-composer-input][contenteditable=true]').waitFor()
  await page.locator('input[type=file]').first().setInputFiles({name:'item.txt',mimeType:'text/plain',buffer:Buffer.from('hidden draft')})
  await editor.fill('second')
  await editor.press('Alt+Enter')
  const state = await wait(s=>s.queued?.length===2)
  assert.deepEqual(state.queued.map(q=>q.mode),['steer','followUp'])
  assert.equal(state.dialog.id,dialog.id)
  assert.equal(state.queued[1].files,1)
  assert.doesNotMatch(JSON.stringify(state.queued),/hidden draft/)
  await page.reload()
  const list = page.getByRole('list',{name:'待处理消息'})
  await list.getByText('second').waitFor()
  await editor.fill('draft')
  await editor.press('Alt+ArrowUp')
  await wait(s=>s.queued?.length===1)
  await page.waitForFunction(()=>document.querySelector('[data-composer-input]')?.innerText.includes('second'))
  assert.match(await editor.innerText(),/second\s+draft/)
  await button('移除 item.txt').waitFor()
  await button('停止').click()
  const after = await wait()
  assert.equal(after.queued[0].paused,true)
  assert.equal(after.dialog,undefined)
  await list.getByText('未发送').waitFor()
  await request('prompt',{message:'What is 20+22?'})
  const done = await wait()
  assert.equal(done.messages.at(-1).text,'42')
  assert.equal(done.queued[0].text,'first')
  assert.ok(!done.messages.some(m=>['first','second'].includes(m.text)))
  await request('sessions',{})
  assert.equal((await wait()).queued,undefined)
  await request('sessions/'+done.sessionId+'/activate',{})
  assert.deepEqual((await wait()).queued,done.queued)
})

test('permission picker defers changes through steering and applies before a queued follow-up', async t=>{
  const {url,request,wait,headers}=await launch(t)
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page=await browser.newPage({viewport:{width:390,height:844}})
  page.setDefaultTimeout(5000)
  await page.goto(url.href)
  const button=name=>page.getByRole('button',{name,exact:true})
  const choose=async name=>{await button('权限设置').click();await button(name).click()}
  await request('prompt',{message:'Run: write parity-write-output.txt'})
  const {sessionId,transcriptId,runId,dialog}=await wait(s=>s.dialog)
  headers['X-Hiro-Session']=sessionId
  headers['X-Hiro-Transcript']=transcriptId
  await assert.rejects(request('settings',{key:'permission',value:'full',runId:'stale'}), /409/)
  const queue=(streamingBehavior,message)=>request('prompt',{runId,streamingBehavior,message})
  await queue('followUp','Run: expr 20 + 22')
  await choose('只读')
  await wait(s=>s.pendingPermission==='readonly')
  await choose('撤销下轮变更')
  await wait(s=>!s.pendingPermission)
  await choose('完全访问')
  await button('权限设置').getByText('下轮 · 完全访问').waitFor()
  await page.reload()
  await button('权限设置').getByText('下轮 · 完全访问').waitFor()
  await queue('steer','Run: expr 20 + 22')
  const current=await request('messages')
  assert.equal(current.permission,'ask')
  assert.equal(current.dialog.id,dialog.id)
  await request('ui-response',{id:dialog.id,confirmed:false})
  const steer=await wait(s=>!s.busy || s.dialog && s.dialog.id!==dialog.id)
  assert.equal(steer.dialog?.title,'bash')
  assert.equal(steer.permission,'ask')
  await request('ui-response',{id:steer.dialog.id,confirmed:false})
  const done=await wait(s=>!s.busy || s.dialog)
  assert.equal(done.dialog,undefined)
  assert.equal(done.permission,'full')
  assert.equal(done.pendingPermission,undefined)
  assert.deepEqual(done.messages.filter(m=>m.result).map(m=>m.result.failed??false),[true,true,false])
  assert.match(done.messages.filter(m=>m.result).at(-1).result.output,/42/)
  assert.equal(done.queued,undefined)
})
