import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdir, readFile, symlink, writeFile, unlink } from 'node:fs/promises'
import { basename, join, dirname } from 'node:path'
import { launch } from './fixture.mjs'

test('workspace setup failure preserves the current permission and never runs Bash', async t => {
  const {cwd,wait,request}=await launch(t)
  await request('settings',{key:'permission',value:'readonly'})
  assert.equal((await wait()).permission,'readonly')
  // A linked Git directory cannot be made a trusted read-only mount.
  await symlink(dirname(cwd),join(cwd,'.git'),'junction')
  await request('settings',{key:'permission',value:'workspace'})
  const state=await wait()
  assert.match(state.error,/沙箱/)
  assert.equal(state.permission,'readonly')
  await request('prompt',{message:'Run: ext tool bash {"command":"touch should-not-run"}'})
  const denied=await wait(s=>!s.busy || s.dialog)
  assert.equal(denied.dialog,undefined)
  assert.equal(denied.messages.filter(m=>m.result).at(-1).result.failed,true)
  await assert.rejects(readFile(join(cwd,'should-not-run')),{code:'ENOENT'})
})

test('workspace runs built-in tools in isolation and asks before leaving the sandbox', async t => {
  const {cwd,wait,request}=await launch(t)
  const bash=(command,options)=>request('prompt',{message:'Run: ext tool bash '+JSON.stringify({command,...options})})
  const run=async command=>{
    await bash(command)
    const state=await wait(s=>!s.busy || s.dialog)
    assert.equal(state.dialog,undefined,JSON.stringify(state.dialog))
    return state.messages.filter(m=>m.result).at(-1).result
  }
  await mkdir(join(cwd,'.git'))
  const protectedFile=join(cwd,'.git','guard')
  await writeFile(protectedFile,'original')
  await request('settings',{key:'permission',value:'workspace'})
  const workspace=await wait()
  if (process.platform!=='linux' || spawnSync('/usr/bin/bwrap',['--unshare-all','--ro-bind','/','/','--','/bin/true']).status!==0) {
    assert.match(workspace.error,/bwrap|bubblewrap|沙箱|Linux/i)
    assert.equal(workspace.permission,'ask')
    return
  }
  assert.equal(workspace.error,undefined)
  assert.equal(workspace.permission,'workspace')
  const write=()=>request('prompt',{message:'Run: write parity-write-output.txt'})
  const output=join(cwd,'parity-write-output.txt')
  await write()
  const ok = await wait(s=>!s.busy || s.dialog)
  assert.equal(ok.dialog,undefined,JSON.stringify(ok.dialog))
  assert.match(await readFile(output,'utf8'), /hello from faux/)
  await request('prompt',{message:'Run: ext tool edit '+JSON.stringify({
    path:basename(output),edits:[{oldText:'hello from faux',newText:'edited'}],
  })})
  assert.equal((await wait(s=>!s.busy || s.dialog)).dialog,undefined)
  assert.match(await readFile(output,'utf8'),/edited/)
  await unlink(output)
  const outside=join(dirname(cwd),'private.txt')
  await writeFile(outside,'unchanged')
  await symlink(outside,output)
  await write()
  const pending=await wait(s=>s.dialog)
  assert.equal(pending.dialog.title,'write')
  await assert.rejects(request('settings',{key:'permission',value:'ask'}),/409/)
  await request('ui-response',{id:pending.dialog.id,confirmed:false})
  await wait()
  await run('echo changed > parity-write-output.txt')
  assert.equal(await readFile(outside,'utf8'),'unchanged')
  await unlink(output)
  assert.equal((await run('echo changed > .git/guard')).failed,true)
  assert.equal(await readFile(protectedFile,'utf8'),'original')

  const scratch='/tmp/'+basename(dirname(cwd))+'-sandbox'
  await run(`printf workspace > result.txt && printf private > ${scratch}`)
  assert.equal(await readFile(join(cwd,'result.txt'),'utf8'),'workspace')
  await assert.rejects(readFile(scratch),{code:'ENOENT'})
  await request('plugins',{action:'reload'})
  assert.equal((await wait()).notice,'已重新加载插件')
  assert.equal((await run(`cat ${scratch} && rm -f result.txt ${scratch}`)).output,'private')
  await assert.rejects(readFile(join(cwd,'result.txt')),{code:'ENOENT'})

  const command='echo changed > ../private.txt'
  await bash(command,{sandbox_permissions:'require_escalated',justification:'写入工作区外的文件'})
  const {dialog}=await wait(s=>!s.busy || s.dialog)
  assert.match(dialog.message,/沙箱外/)
  assert.ok(dialog.message.includes(command))
  await request('ui-response',{id:dialog.id,confirmed:false})
  await wait()
  assert.equal(await readFile(outside,'utf8'),'unchanged')
  const host={sandbox_permissions:'require_escalated',justification:'确认一次性读取测试目录'}
  await bash('cat ../private.txt',host)
  const approval=await wait(s=>s.dialog)
  assert.ok(approval.dialog.message.includes(host.justification))
  await request('ui-response',{id:approval.dialog.id,confirmed:true})
  assert.equal((await wait()).messages.filter(m=>m.result).at(-1).result.output,'unchanged')
  assert.notEqual((await run('cat ../private.txt')).output,'unchanged')

  await request('settings',{key:'mode',value:'plan'})
  assert.equal((await wait()).mode,'plan')
  assert.equal((await run('echo blocked')).failed,true)
  await request('settings',{key:'mode',value:'standard'})
  assert.equal((await wait()).permission,'workspace')
  assert.equal((await run('printf restored')).output,'restored')
  await request('settings',{key:'permission',value:'ask'})
  assert.equal((await wait()).permission,'ask')
  await request('prompt',{message:'Run: sleep for a while'})
  assert.equal((await wait(s=>s.dialog)).dialog.title,'bash')
  await request('abort',{})
  await wait()
})

test('session controls enforce plan/readonly and reset on replacement', async t => {
  const {cwd,wait,request}=await launch(t)
  const set=async (key,value)=>{
    await request('settings',{key,value})
    const next=await wait()
    assert.equal(next.error,undefined)
    return next
  }
  const write=()=>request('prompt',{message:'Run: write parity-write-output.txt'})
  const output=join(cwd,'parity-write-output.txt')
  assert.equal((await wait()).permission,'ask')
  await set('permission','readonly')
  await write()
  const denied=await wait()
  assert.equal(denied.messages.filter(m=>m.result).at(-1).result.failed,true)
  await assert.rejects(readFile(output),{code:'ENOENT'})
  await set('permission','full')
  await set('mode','plan')
  await write()
  const plan=await wait()
  assert.equal(plan.mode,'plan')
  await assert.rejects(readFile(output),{code:'ENOENT'})
  await request('settings',{key:'permission',value:'full'})
  assert.ok((await wait()).error)
  assert.equal((await set('mode','standard')).permission,'full')
  await request('prompt',{message:'Run: expr 20 + 22'})
  const executed=await wait(s=>!s.busy || s.dialog)
  assert.equal(executed.dialog,undefined)
  assert.match(executed.messages.filter(m=>m.result).at(-1).result.output,/42/)
  await request('sessions',{})
  const fresh=await wait()
  assert.equal(fresh.permission,'ask')
  assert.equal(fresh.mode,'standard')
})

test('Web restores permissions and plan per session, never across restart', async t => {
  const {wait,request,restart}=await launch(t)
  const {sessionId}=await wait()
  const send=async (path, data)=>{
    await request(path,data)
    const state=await wait(s=>!s.busy || s.dialog)
    assert.equal(state.error,undefined)
    return state
  }
  await send('prompt',{message:'What is 20+22?'})
  await send('settings',{key:'permission',value:'full'})
  await send('settings',{key:'mode',value:'plan'})
  const other=await send('sessions',{})
  assert.equal(other.permission,'ask')
  await send('prompt',{message:'What is 20+22?'})
  await send('settings',{key:'permission',value:'readonly'})
  const resume=id=>send('sessions/'+id+'/activate',{})
  const restored=await resume(sessionId)
  assert.equal(restored.permission,'full')
  assert.equal(restored.mode,'plan')
  const denied=await send('prompt',{message:'Run: expr 20 + 22'})
  assert.equal(denied.messages.filter(m=>m.result).at(-1).result.failed,true)
  await send('settings',{key:'mode',value:'standard'})
  assert.equal((await resume(other.sessionId)).permission,'readonly')
  assert.equal((await resume(sessionId)).permission,'full')
  const done=await send('prompt',{message:'Run: expr 20 + 22'})
  assert.equal(done.dialog,undefined)
  assert.match(done.messages.filter(m=>m.result).at(-1).result.output,/42/)
  await restart()
  assert.equal((await resume(sessionId)).permission,'ask')
})

test('a failed next-turn sandbox leaves follow-ups recoverable and never executes them', async t=>{
  const {cwd,request,wait,headers}=await launch(t)
  await symlink(dirname(cwd),join(cwd,'.git'),'junction')
  await request('prompt',{message:'Run: expr 20 + 22'})
  const {sessionId,transcriptId,runId,dialog}=await wait(s=>s.dialog)
  headers['X-Hiro-Session']=sessionId
  headers['X-Hiro-Transcript']=transcriptId
  const next=value=>request('settings',{key:'permission',value,runId})
  await next('full')
  await next('workspace')
  const message='Run: write parity-write-output.txt'
  const follow=()=>request('prompt',{message,runId,streamingBehavior:'followUp'})
  await follow()
  const first=(await request('messages')).queued[0]
  await request('queue/withdraw',{id:first.id,reader:'first'})
  await follow()
  await request('ui-response',{id:dialog.id,confirmed:false})
  const failed=await wait(s=>!s.busy || s.dialog && s.dialog.id!==dialog.id)
  assert.match(failed.error,/沙箱|bwrap|Linux/)
  assert.equal(failed.permission,'ask')
  assert.equal(failed.pendingPermission,undefined)
  assert.deepEqual(failed.queued.map(q=>q.paused),[true,true])
  assert.ok(!failed.messages.some(m=>m.text===message))
  await assert.rejects(readFile(join(cwd,'parity-write-output.txt')),{code:'ENOENT'})
})
