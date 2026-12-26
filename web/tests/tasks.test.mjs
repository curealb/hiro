import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { launch } from './fixture.mjs'

test('scheduled and on-demand jobs have separate read-only sessions, preserve the active chat and history', async t => {
  const {cwd,request,wait} = await launch(t)
  const active = await wait()
  const spec = {name:'自动检查',workspace:cwd,model:'test-faux/faux-1',prompt:'What is 20+22?',schedule:'once',start:Date.now()+800}
  await assert.rejects(request('tasks',{action:'save',spec:{...spec,workspace:'/not-registered'}}),/400/)
  await assert.rejects(request('tasks',{action:'save',spec:{...spec,model:'bogus'}}),/400/)
  await request('tasks',{action:'save',spec})
  const [job] = await request('tasks')
  async function finished(previous) {
    for (let n=0; n<140; n++) {
      const [run] = await request('tasks')
      if (run.state === 'done' && run.sessionId !== previous) return run
      if (run.state === 'failed') assert.fail(run.error)
      await delay(50)
    }
    assert.fail('task did not finish')
  }
  const done = await finished()
  assert.equal(done.enabled,false)
  assert.ok(done.sessionId)
  assert.equal((await wait()).sessionId,active.sessionId)
  assert.equal((await wait()).messages.length,0)
  await request('tasks',{action:'save',id:job.id,spec:{...spec,prompt:'Run: write parity-write-output.txt',schedule:'interval',minutes:10}})
  await request('tasks',{action:'pause',id:job.id})
  await request('tasks',{action:'run',id:job.id})
  const next = await finished(done.sessionId)
  assert.equal(next.enabled,false)
  await assert.rejects(readFile(join(cwd,'parity-write-output.txt')),{code:'ENOENT'})
  assert.equal((await wait()).sessionId,active.sessionId)
  await request('tasks',{action:'resume',id:job.id})
  assert.ok((await request('tasks'))[0].next > Date.now())
  await request('tasks',{action:'remove',id:job.id})
  assert.deepEqual(await request('tasks'),[])
  await request('sessions/'+done.sessionId+'/activate',{})
  assert.equal((await wait()).messages.at(-1).text,'42')
})

test('switch the foreground session and stop a running task independently', async t => {
  const { createServer } = await import('node:http')
  const server = createServer((_req,res) => {
    res.writeHead(200, {'Content-Type':'text/event-stream'})
    res.write(': waiting\n\n')
  })
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve))
  t.after(() => {server.closeAllConnections();server.close()})
  const {cwd,request,wait}=await launch(t,{models:{providers:{local:{
    api:'openai-completions',apiKey:'test',baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',models:[{id:'pending'}],
  }}}})
  const initial=await wait()
  await request('tasks',{action:'save',spec:{name:'stop',workspace:cwd,model:'local/pending',prompt:'test',schedule:'interval',minutes:10,start:Date.now()+120_000}})
  const [{id}] = await request('tasks')
  await request('tasks',{action:'run',id})
  await wait(s => s.taskRevision >= 3)
  assert.equal((await request('tasks'))[0].state,'running')
  await assert.rejects(request('tasks',{action:'remove',id}),/400/)
  await request('sessions',{})
  const changed=await wait(s=>!s.busy && s.sessionId!==initial.sessionId)
  await request('tasks',{action:'cancel',id})
  await wait(s => s.taskRevision >= 4)
  assert.equal((await request('tasks'))[0].state,'cancelled')
  assert.equal((await wait()).sessionId,changed.sessionId)
})
