import { test } from 'node:test'
import assert from 'node:assert/strict'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

// Keep a batch in progress long enough to inspect the panel at both widths.
// The shell, assets and session come from the isolated hiro fixture.
function teamFrame(initial) {
  const agents = Array.from({length:7}, (_,i) => ({
    id:'agent-'+(i+1), role:'general', model:'test-faux/faux-1', parentId:'parent', depth:1,
    ...(i<4 ? {status:'completed', turns:1, task:'上一轮的独立计算 '+(i+1), result:String(100+i)}
      : {status:'running', turns:i, task:'请先读取共享任务的描述，核对所有前置条件并联系相关同伴。'.repeat(5)}),
  }))
  const tasks = ['分析 README 中的项目定位','总结项目核心功能','提出三条改进建议'].map((subject,i)=>({
    id:'task-'+(i+1), subject, owner:agents[i+4].id, status:i?'pending':'in_progress',
    dependsOn:i?['task-'+i]:[],
  }))
  const messages = [{role:'user',text:'请分配三个共享任务，完成后汇总结果。'}]
  for (const name of ['spawn_agent','send_message']) {
    const calls = tasks.map(t=>({
      id:name+'-'+t.id, name, args:name==='spawn_agent'?{message:t.subject}:{id:t.owner,message:'请领取 '+t.id},
    }))
    messages.push({role:'assistant',calls})
    calls.forEach(({id},i)=>messages.push({role:'tool',result:{
      id, name, duration:0, output:name==='spawn_agent'?JSON.stringify({id:tasks[i].owner}):'message queued',
    }}))
  }
  messages.push({role:'assistant',text:'三个共享任务已派发，正在等待子代理回报。',calls:[{id:'wait',name:'wait_agent'}]})
  return {...initial,busy:'prompt',messages,from:0,codingAgents:agents,tools:{wait:{id:'wait',name:'wait_agent',running:true}},
    codingTeam:{currentAgentIds:tasks.map(t=>t.owner),tasks,unread:0,messages:[
      {id:1,from:'agent-5',to:'agent-6',at:Date.now(),text:'正在核对项目定位。',read:true},
    ]}}
}

test('current agents stay visible above retained history and repeated calls expand on demand', async t=>{
  const {url,wait}=await launch(t)
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page=await browser.newPage({viewport:{width:1360,height:860},locale:'zh-CN'})
  page.setDefaultTimeout(5000)
  const errors=[]
  page.on('pageerror',err=>errors.push(err.message))
  await page.addInitScript(frame=>{
    const original=window.fetch.bind(window)
    window.fetch=(path,options)=>path!=='/api/events'?original(path,options):Promise.resolve(
      new Response(new ReadableStream({
        start(controller) {
          const push=()=>controller.enqueue(new TextEncoder().encode('data: '+JSON.stringify(frame)+'\n\n'))
          push()
          window.nextPrompt=()=>{
            frame.codingAgents.forEach(a=>{a.status='completed'})
            frame.codingTeam.currentAgentIds=[]
            frame.messages.push({role:'user',text:'下一轮'})
            push()
          }
        },
      }),{headers:{'Content-Type':'text/event-stream'}}))
  },teamFrame(await wait()))
  await page.goto(url.href)
  const team=page.locator('.coding-agents')
  const tab=name=>team.getByRole('button',{name})
  const current=team.getByText('agent-5',{exact:true})
  const prior=team.getByText('agent-1',{exact:true})
  const spawn=page.getByRole('button',{name:/^启动 3 个子代理/})
  const send=page.getByRole('button',{name:/^发送 3 条消息/})
  await spawn.waitFor()
  await send.waitFor()
  await current.waitFor()
  await team.getByText('分析 README 中的项目定位',{exact:true}).waitFor()
  assert.equal(await prior.isVisible(),false)
  for (const [width,height,name] of [[1360,860,'team-current'],[375,760,'team-mobile']]) {
    await page.setViewportSize({width,height})
    if (width===375) await page.getByRole('button',{name:'展开侧栏'}).waitFor()
    assert.ok(await team.evaluate(el=>el.scrollWidth<=el.clientWidth))
    assert.ok(await page.locator('.transcript').evaluate(el=>el.scrollWidth<=el.clientWidth))
    if (process.env.SCREENSHOTS) await page.screenshot({path:join(process.env.SCREENSHOTS,name+'.png')})
  }
  await tab(/^历史/).click()
  await prior.waitFor()
  await tab(/^消息/).click()
  await team.getByText('正在核对项目定位。').waitFor()
  await tab(/^任务/).click()
  await team.getByText(/依赖 task-1/).waitFor()
  await tab(/^本轮/).click()
  await current.waitFor()
  for (const [group,pattern] of [[spawn,/^spawn_agent/],[send,/^send_message/]]) {
    const calls=page.getByRole('button',{name:pattern})
    assert.equal(await calls.count(),0)
    await group.click()
    assert.equal(await calls.count(),3)
    await group.click()
  }
  await page.evaluate(()=>window.nextPrompt())
  await team.getByText('历史代理 7').waitFor()
  assert.equal(await team.evaluate(el=>el.open),false)
  await team.locator(':scope > summary').click()
  await tab(/^历史/).click()
  await prior.waitFor()
  await current.waitFor()
  assert.deepEqual(errors,[])
})
