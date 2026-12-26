import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdir, readFile, readdir, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, join } from 'node:path'
import { launch } from './fixture.mjs'

// Drive both sides through the real Web session and OpenAI streaming adapter.
// Only the remote provider is replaced. Never use the developer's credentials.
async function chatProvider(t, respond) {
  const requests = []
  const server = createServer(async (req,res) => {
    let body=''
    for await (const chunk of req) body+=chunk
    const input=JSON.parse(body)
    requests.push(input)
    const reply=await respond(input)
    const calls=Array.isArray(reply)
    const delta = calls ? {role:'assistant',tool_calls:reply.map(([name,args],index)=>({
      index,id:'call-'+requests.length+'-'+index,type:'function',function:{name,arguments:JSON.stringify(args)},
    }))} : {role:'assistant',content:reply}
    res.writeHead(200,{'Content-Type':'text/event-stream'})
    res.end('data: '+JSON.stringify({id:'completion',model:input.model,object:'chat.completion.chunk',
      choices:[{index:0,delta,finish_reason:calls?'tool_calls':'stop'}]})+'\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>{server.closeAllConnections();server.close()})
  return {requests,baseUrl:'http://127.0.0.1:'+server.address().port+'/v1'}
}

async function codingChat(t, respond, extra = []) {
  const {requests,baseUrl}=await chatProvider(t,respond)
  const h=await launch(t,{extra,models:{providers:{local:{
    api:'openai-completions',apiKey:'test-only',baseUrl,
    models:[{id:'parent'},{id:'worker'}],
  }}}})
  await h.request('model',{provider:'local',id:'parent'})
  h.headers['X-Hiro-Session']=(await h.wait()).sessionId
  const {active,tools}=await h.request('coding-tools')
  const configure = config => h.request('coding-tools',{action:'configure', config})
  return {...h,requests,active,tools,configure}
}

const names = r => (r.tools||[]).map(t=>t.function.name).sort()
const last = r => JSON.stringify(r.messages.at(-1).content)

test('ordinary coding agents use a configured model, inherit approval and resume until permissions change', async t=>{
  const h=await codingChat(t,r=>{
    if (r.model==='worker') {
      if (r.messages.at(-1).role==='tool') return 'handled write'
      if (last(r).includes('first task')) return [['write',{path:'blocked.txt',content:'denied'}]]
      return 'worker reply'
    }
    if (r.messages.at(-1).role==='tool') return 'received'
    if (last(r).includes('resume')) return [['followup_task',{id:'agent-1',message:'second task'}],['wait_agent',{id:'agent-1'}]]
    const first=last(r).includes('start')
    return [['spawn_agent',{role:'worker',message:first?'first task':'readonly task'}],['wait_agent',{id:first?'agent-1':'agent-2'}]]
  })
  await h.configure({...h.active,toolSearch:'false',agentModel:'local/worker',agentTools:['read','write','bash']})
  await h.request('prompt',{message:'start private parent note'})
  const pending=await h.wait(s=>s.dialog || !s.busy)
  assert.equal(pending.dialog?.title,'write',JSON.stringify(pending.codingAgents))
  assert.equal(pending.codingAgents[0].tool,'write')
  await h.request('ui-response',{id:pending.dialog.id,confirmed:false})
  const end=await h.wait()
  assert.equal(end.codingAgents[0].result,'handled write')
  assert.equal(end.codingAgents[0].turns,2)
  assert.match(last(h.requests.at(-1)),/handled write/)
  await assert.rejects(readFile(join(h.cwd,'blocked.txt')),{code:'ENOENT'})
  await h.request('prompt',{message:'resume'})
  assert.equal((await h.wait()).codingAgents[0]?.result,'worker reply')
  const workers=h.requests.filter(r=>r.model==='worker')
  const collaboration=['spawn_agent','list_agents','close_agent','interrupt_agent','followup_task','wait_agent','send_message','read_mailbox','task_create','task_list','task_get','task_update']
  assert.deepEqual(names(workers[0]),[...collaboration,'bash','read','write'].sort())
  assert.doesNotMatch(JSON.stringify(workers),/private parent note/)
  assert.match(JSON.stringify(workers.at(-1).messages),/first task/)
  await h.request('settings',{key:'permission',value:'readonly'})
  await h.wait()
  await h.request('prompt',{message:'new role'})
  const restricted=await h.wait()
  assert.deepEqual(restricted.codingAgents.map(a=>a.id),['agent-2'])
  assert.deepEqual(names(h.requests.filter(r=>r.model==='worker').at(-1)),[...collaboration,'read'].sort())
})

test('coding catalog loads selected tools on the next request and keeps disabled tools out', async t=>{
  const h=await codingChat(t,r=>{
    switch(r.messages.filter(m=>m.role==='tool').length) {
      case 0: return [['tool_search',{query:'select:task_create,task_list,web_search'}]]
      case 1: return [['task_create',{subject:'check loading'}]]
      case 2: return [['task_list',{}]]
      default: return 'finished'
    }
  })
  await h.configure({...h.active,tools:['task_create','task_list']})
  await h.request('prompt',{message:'check catalog'})
  const s=await h.wait()
  assert.equal(s.error,undefined)
  assert.equal(h.requests.length,4)
  const first=h.requests[0]
  const initial=['bash','edit','find','grep','ls','read','tool_search','write']
  assert.deepEqual(names(first),initial)
  const search=first.tools.find(t=>t.function.name==='tool_search').function
  assert.match(search.description,/task_create/)
  assert.doesNotMatch(search.description,/web_search/)
  for (const r of h.requests.slice(1)) assert.deepEqual(names(r),[...initial,'task_create','task_list'].sort())
  assert.match(last(h.requests.at(-1)),/check loading/)
  assert.equal(s.codingTeam.tasks[0].subject,'check loading')
})

test('coding catalog declares all selected tools in eager mode and respects startup restrictions', async t=>{
  const h=await codingChat(t,()=> 'done')
  assert.equal(h.tools.length,37)
  await h.configure({...h.active,toolSearch:'false',tools:h.tools})
  await h.request('prompt',{message:'catalog'})
  await h.wait()
  assert.deepEqual(names(h.requests[0]),[...h.tools,'bash','read','write','edit','ls','grep','find'].sort())
  await h.configure({...h.active,tools:[]})
  await h.request('prompt',{message:'disabled'})
  await h.wait()
  assert.deepEqual(names(h.requests.at(-1)),['bash','edit','find','grep','ls','read','write'])
  const limited=await codingChat(t,()=> 'limited',['--tools','read,file_info,load_skill','--no-skills'])
  assert.deepEqual(limited.active.tools,['file_info'])
  await limited.configure({...limited.active,tools:limited.tools})
  await limited.request('prompt',{message:'limited'})
  await limited.wait()
  assert.deepEqual(names(limited.requests[0]),['file_info','read'])
})

test('coding tools refresh after resuming seven-tool history with a strict DeepSeek prompt', async t=>{
  const stale='I have only seven tools.'
  const {requests,baseUrl}=await chatProvider(t,r=>last(r).includes('initial')?stale:'done')
  const model={provider:'deepseek',id:'simulated-flash'}
  const h=await launch(t,{extensions:true,models:{providers:{deepseek:{
    api:'openai-completions',apiKey:'test-only',baseUrl,models:[{id:model.id}],
  }}}})
  const agent=join(dirname(h.cwd),'agent')
  const dir=join(agent,'purge','deepseek')
  await mkdir(dir,{recursive:true})
  await writeFile(join(dir,'demo.md'),'Demo custom prompt.')
  const initial=(await h.wait()).sessionId
  h.headers['X-Hiro-Session']=initial
  async function act(path,data) {
    await h.request(path,data)
    const state=await h.wait()
    assert.equal(state.error,undefined)
    h.headers['X-Hiro-Session']=state.sessionId
    return state
  }
  const {active}=await h.request('coding-tools')
  const disable=()=>act('coding-tools',{action:'configure',config:{...active,tools:[]}})
  const system=r=>r.messages.filter(m=>m.role==='system').map(m=>m.content).join('\n')
  const native=['bash','edit','find','grep','ls','read','write']
  await act('settings',{key:'deepSeekTemplate',value:'demo'})
  await act('settings',{key:'deepSeekEnabled',value:'true'})
  await act('model',model)
  await disable()
  await act('prompt',{message:'initial tools?'})
  assert.deepEqual(names(requests[0]),native)

  // The fixture's startup model takes precedence when restoring a session.
  await act('sessions',{})
  await act('sessions/'+initial+'/activate',{})
  await act('model',model)
  await act('prompt',{message:'current tools?'})
  const resumed=requests[1]
  assert.deepEqual(names(resumed),[...native,'spawn_agent','wait_agent','tool_search'].sort())
  const search=resumed.tools.find(t=>t.function.name==='tool_search').function
  for (const name of active.tools) assert.ok(names(resumed).includes(name) || search.description.includes(name), name)
  assert.equal(system(resumed),'Demo custom prompt.\n\nCurrent working directory: '+h.cwd.replaceAll('\\','/'))
  assert.ok(resumed.messages.some(m=>m.role==='assistant' && m.content===stale))
  const notice=/\[hiro tool update\]/
  assert.match(last(resumed),notice)
  assert.match(last(resumed),/spawn_agent/)
  assert.match(last(resumed),/wait_agent/)
  const spawn=resumed.tools.find(t=>t.function.name==='spawn_agent').function
  assert.match(spawn.description,/parallel/i)
  assert.match(spawn.description,/wait_agent/)

  await act('settings',{key:'deepSeekEnabled',value:'false'})
  await act('prompt',{message:'standard prompt'})
  assert.match(system(requests[2]),/- spawn_agent:/)
  assert.match(system(requests[2]),/- wait_agent:/)
  assert.doesNotMatch(last(requests[2]),notice)
  await disable()
  const final=await act('prompt',{message:'disabled tools'})
  assert.deepEqual(names(requests[3]),native)
  assert.doesNotMatch(system(requests[3]),/- (spawn_agent|wait_agent):/)
  assert.match(last(requests[3]),notice)
  assert.doesNotMatch(last(requests[3]),/spawn_agent|wait_agent/)
  assert.deepEqual(final.messages.map(m=>m.text),[
    'initial tools?',stale,'current tools?','done','standard prompt','done','disabled tools','done',
  ])
  const sessions=join(agent,'sessions')
  const log=(await readdir(sessions,{recursive:true})).find(f=>f.endsWith(initial+'.jsonl'))
  assert.ok(log)
  assert.doesNotMatch(await readFile(join(sessions,log),'utf8'),notice)
})

test('coding worker runs the parent workspace sandbox and needs approval for a host command',async t=>{
  if(process.platform!=='linux') return t.skip('Linux workspace sandbox')
  const h=await codingChat(t,r=>{
    if(r.model==='parent') return r.messages.at(-1).role==='tool'?'done':[
      ['spawn_agent',{role:'worker',message:'test workspace'}],['wait_agent',{id:'agent-1'}],
    ]
    const count=r.messages.filter(m=>m.role==='tool').length
    if(!count) return [['bash',{command:'printf "sandboxed" > child.txt'}]]
    if(count===1) return [['bash',{command:'printf "host" > child.txt',sandbox_permissions:'require_escalated',justification:'test approval'}]]
    return 'finished'
  })
  await h.configure({...h.active,agentModel:'local/worker',agentTools:['bash']})
  await h.request('settings',{key:'permission',value:'workspace'})
  const setup=await h.wait()
  if (setup.permission!=='workspace') {
    assert.match(setup.error,/bwrap|bubblewrap|沙箱|Linux/i)
    return t.skip(setup.error)
  }
  await h.request('prompt',{message:'test'})
  const s=await h.wait(s=>s.dialog || !s.busy)
  assert.equal(s.dialog?.title,'bash')
  assert.match(s.dialog.message,/test approval/)
  assert.equal(await readFile(join(h.cwd,'child.txt'),'utf8'),'sandboxed')
  await h.request('ui-response',{id:s.dialog.id,confirmed:false})
  assert.equal((await h.wait()).codingAgents[0].status,'completed')
  assert.equal(await readFile(join(h.cwd,'child.txt'),'utf8'),'sandboxed')
})

test('coding context tools consult this conversation and only compact model input',async t=>{
  const h=await codingChat(t,r=>{
    const tail=last(r)
    if(r.messages.at(-1).role==='tool') return 'done'
    if(tail.includes('second')) return [['compact_context',{summary:'short note',keepTurns:1}]]
    if(tail.includes('lookup')) return [['search_history',{query:'unique-evidence'}]]
    if(!names(r).includes('compact_context')) return [['tool_search',{query:'select:compact_context,search_history'}]]
    return 'first reply'
  })
  await h.configure({...h.active,tools:['compact_context','search_history']})
  for (const message of ['unique-evidence','second','lookup']) {
    await h.request('prompt',{message})
    const s=await h.wait()
    assert.equal(s.messages[0].text,'unique-evidence')
    assert.equal(s.error,undefined)
  }
  const projected=JSON.stringify(h.requests.at(-2).messages)
  assert.match(projected,/short note/)
  assert.doesNotMatch(projected,/unique-evidence/)
  assert.match(last(h.requests.at(-1)),/unique-evidence/)
})

test('nested coding agents inherit read-only ancestry and the depth ceiling',async t=>{
  const h=await codingChat(t,r=>{
    const user=r.messages.find(m=>m.role==='user')
    const hasResult=r.messages.at(-1).role==='tool'
    if (r.model==='parent') return hasResult?'done':[
      ['spawn_agent',{role:'explore',message:'first level'}],['wait_agent',{id:'agent-1'}],
    ]
    if (JSON.stringify(user).includes('first level')) return hasResult?'reviewed':[
      ['spawn_agent',{role:'worker',message:'second level'}],['wait_agent',{id:'agent-2'}],
    ]
    return 'inspected'
  })
  await h.configure({...h.active,agentModel:'local/worker',agentTools:['read','bash','edit','write'],
    agents:{...h.active.agents,maxAgents:2,maxDepth:2}})
  await h.request('prompt',{message:'delegate'})
  const s=await h.wait()
  assert.deepEqual(s.codingAgents.map(a=>[a.id,a.parentId,a.depth,a.result]),[
    ['agent-1','parent',1,'reviewed'],['agent-2','agent-1',2,'inspected'],
  ])
  const [first,second]=h.requests.filter(r=>r.model==='worker')
  assert.ok(names(first).includes('spawn_agent'))
  assert.ok(!names(second).includes('spawn_agent'))
  for(const r of [first,second]){
    assert.ok(names(r).includes('read'))
    for(const denied of ['bash','edit','write']) assert.ok(!names(r).includes(denied))
  }
})

test('default delegation permits four concurrent agents and forty total model turns', async t=>{
  // Hold all four initial worker requests until the last one arrives. A serial
  // dispatcher or the old three-slot limit cannot pass by recycling slots.
  const barrier=Promise.withResolvers()
  const timeout=setTimeout(()=>barrier.resolve(false),5000)
  t.after(()=>clearTimeout(timeout))
  let arrived=0
  const h=await codingChat(t,async r=>{
    if (r.model==='parent') {
      if (r.messages.at(-1).role==='tool') return 'collected'
      const ids=[1,2,3,4]
      return [...ids.map(n=>['spawn_agent',{message:'worker '+n}]),
        ...ids.map(n=>['wait_agent',{id:'agent-'+n}])]
    }
    const count=r.messages.filter(m=>m.role==='tool').length
    if (count===0) {
      if (++arrived===4) barrier.resolve(true)
      if (!await barrier.promise) return 'concurrency limit'
      return [['tool_search',{query:'select:list_agents'}]]
    }
    return count<9?[['list_agents',{}]]:'finished'
  })
  assert.ok(h.active.agents.maxAgents>=4)
  assert.equal(h.active.agents.maxTurns,0)
  assert.equal(h.active.agents.maxTotalTurns,0)
  await h.configure({...h.active,agentModel:'local/worker',agentTools:[]})
  await h.request('prompt',{message:'check default limits'})
  const s=await h.wait()
  assert.equal(s.codingAgents.length,4)
  for (const a of s.codingAgents) {
    assert.equal(a.status,'completed')
    assert.equal(a.result,'finished')
    assert.equal(a.turns,10)
  }
  const workers=h.requests.filter(r=>r.model==='worker')
  assert.equal(workers.length,40)
  for (const r of workers.slice(0,4)) {
    assert.ok(names(r).includes('tool_search'))
    assert.ok(!names(r).includes('list_agents'))
  }
  for (const r of workers.slice(4)) assert.ok(names(r).includes('list_agents'))
})
