import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, join } from 'node:path'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

// Script only model responses. Use real Web prompts, approval cards, the
// OpenAI adapter, the session's plan file, and native file permissions.
async function planningSession(t, script) {
  const requests = []
  const server = createServer(async (req, res) => {
    let raw=''
    for await (const chunk of req) raw+=chunk
    const input=JSON.parse(raw)
    const answer=script[requests.length] ?? 'unexpected turn'
    requests.push(input)
    const call=Array.isArray(answer)
    const delta=call ? {role:'assistant',tool_calls:[{
      index:0,id:'step-'+requests.length,type:'function',
      function:{name:answer[0],arguments:JSON.stringify(answer[1])},
    }]} : {role:'assistant',content:answer}
    res.writeHead(200,{'Content-Type':'text/event-stream'})
    res.end('data: '+JSON.stringify({id:'completion',model:input.model,object:'chat.completion.chunk',
      choices:[{index:0,delta,finish_reason:call?'tool_calls':'stop'}]})+'\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>{server.closeAllConnections();server.close()})
  const h=await launch(t,{models:{providers:{local:{
    api:'openai-completions',apiKey:'test-only',baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',
    models:[{id:'planner'}],
  }}}})
  await h.request('model',{provider:'local',id:'planner'})
  const initial=await h.wait()
  assert.equal(initial.model.id,'planner')
  h.headers['X-Hiro-Session']=initial.sessionId
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page=await browser.newPage({viewport:{width:1360,height:820},locale:'zh-CN'})
  page.setDefaultTimeout(7000)
  const errors=[]
  page.on('pageerror',e=>errors.push(e.message))
  t.after(()=>assert.deepEqual(errors,[]))
  await page.goto(h.url.href)
  const button=name=>page.getByRole('button',{name,exact:true})
  async function send(text) {
    await page.getByRole('textbox',{name:'消息'}).click()
    await page.keyboard.insertText(text)
    await button('发送').click()
  }
  async function review(markdown) {
    await button('确认').waitFor()
    const s=await h.wait(s=>s.dialog)
    assert.equal(s.mode,'plan')
    assert.equal(s.dialog.kind,'confirm')
    assert.ok(s.dialog.message.includes(markdown))
    const card=page.locator('[data-approval-key="'+s.dialog.id+'"]')
    assert.ok((await card.textContent()).includes(markdown))
    const file=join(dirname(h.cwd),'agent','plans',s.sessionId+'.md')
    assert.equal(await readFile(file,'utf8'),markdown)
    await button('权限设置').getByText('只读').waitFor({state:'attached'})
    assert.ok(await button('权限设置').isDisabled())
    return s.dialog.id
  }
  function checkRequests() {
    assert.equal(requests.length,script.length)
    const initial=requests[0].tools.map(t=>t.function)
    const search=initial.find(t=>t.name==='tool_search')
    assert.ok(search?.description.includes('exit_plan_mode'))
    assert.ok(!initial.some(t=>t.name==='enter_plan_mode' || t.name==='exit_plan_mode'))
    for (const [i,step] of script.entries()) {
      if (!Array.isArray(step)) continue
      const schema=requests[i].tools.find(t=>t.function.name===step[0])?.function
      assert.ok(schema,'missing declaration for '+step[0]+' at step '+(i+1))
      if (step[0]==='exit_plan_mode') assert.ok(schema.parameters.properties.plan)
    }
  }
  return {...h,page,button,send,review,checkRequests}
}

test('tool-entered plan blocks writes and stays active until the revised plan is approved', async t=>{
  const first='# Draft A\n1. Inspect the current files.'
  const revised='# Draft B\n1. Inspect the current files.\n2. Save approved.txt.'
  const h=await planningSession(t,[
    ['tool_search',{query:'select:enter_plan_mode,exit_plan_mode'}],
    ['enter_plan_mode',{}],
    ['write',{path:'blocked.txt',content:'forbidden'}],
    ['exit_plan_mode',{plan:first}],
    'Awaiting feedback',
    ['exit_plan_mode',{plan:revised}],
    ['write',{path:'approved.txt',content:'approved'}],
    'Changes applied',
  ])
  await h.send('Prepare a plan for review')
  const prior=await h.review(first)
  const blocked=(await h.request('messages')).messages.find(m=>m.result?.name==='write')
  assert.equal(blocked?.result.failed,true)
  await assert.rejects(readFile(join(h.cwd,'blocked.txt')),{code:'ENOENT'})
  await h.button('拒绝').click()
  await h.page.getByText('Awaiting feedback',{exact:true}).waitFor()
  const rejected=await h.wait()
  assert.equal(rejected.mode,'plan')
  assert.equal(rejected.permission,'ask')
  assert.match(rejected.messages.find(m=>m.result?.name==='exit_plan_mode').result.output,/reject|not approved/i)
  await h.send('Revise and resubmit the plan')
  const current=await h.review(revised)
  assert.notEqual(current,prior)
  await h.page.reload()
  assert.equal(await h.review(revised),current)
  await h.button('确认').click()
  await h.button('允许一次').waitFor()
  const writing=await h.wait(s=>s.dialog?.kind==='permission')
  assert.equal(writing.mode,'standard')
  assert.equal(writing.permission,'ask')
  assert.equal(writing.dialog.title,'write')
  assert.match(writing.dialog.message,/approved\.txt/)
  await assert.rejects(readFile(join(h.cwd,'approved.txt')),{code:'ENOENT'})
  await h.button('允许一次').click()
  await h.page.getByText('Changes applied',{exact:true}).waitFor()
  assert.equal(await readFile(join(h.cwd,'approved.txt'),'utf8'),'approved')
  await assert.rejects(readFile(join(h.cwd,'blocked.txt')),{code:'ENOENT'})
  h.checkRequests()
})

test('manual plan entry accepts direct submission and restores the previous full permission', async t=>{
  const plan='# Manual plan\n1. Create manual.txt.'
  const h=await planningSession(t,[
    ['tool_search',{query:'select:exit_plan_mode'}],
    ['exit_plan_mode',{plan}],
    ['write',{path:'manual.txt',content:'manual'}],
    'Manual plan applied',
  ])
  await h.button('权限设置').click()
  await h.button('完全访问').click()
  await h.wait(s=>!s.busy && s.permission==='full')
  await h.button('会话模式').click()
  await h.button('计划模式').click()
  await h.wait(s=>!s.busy && s.mode==='plan')
  await h.page.setViewportSize({width:375,height:760})
  await h.send('Submit the plan')
  await h.review(plan)
  await assert.rejects(readFile(join(h.cwd,'manual.txt')),{code:'ENOENT'})
  await h.button('确认').click()
  await h.page.getByText('Manual plan applied',{exact:true}).waitFor()
  const done=await h.wait()
  assert.equal(done.mode,'standard')
  assert.equal(done.permission,'full')
  assert.equal(await readFile(join(h.cwd,'manual.txt'),'utf8'),'manual')
  await h.button('权限设置').getByText('完全访问').waitFor({state:'attached'})
  h.checkRequests()
})
