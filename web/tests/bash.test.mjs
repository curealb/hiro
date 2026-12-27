import assert from 'node:assert/strict'
import { readFile, writeFile } from 'node:fs/promises'
import { spawnSync } from 'node:child_process'
import { createServer } from 'node:http'
import { join } from 'node:path'
import { test } from 'node:test'
import { chromium } from 'playwright-core'
import { launch } from './fixture.mjs'

test('Web Bash persists both commands and excludes !! from the next provider request', async t => {
  const seen = []
  const server = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    seen.push(body)
    res.writeHead(200, {'Content-Type':'text/event-stream'})
    res.end('data: ' + JSON.stringify({id:'reply',model:'bash-test',object:'chat.completion.chunk',
      choices:[{index:0,delta:{role:'assistant',content:'done'},finish_reason:'stop'}]}) + '\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => { server.closeAllConnections(); server.close() })
  const {headers, request, wait} = await launch(t, { models:{providers:{local:{
    api:'openai-completions',apiKey:'test-only',baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',models:[{id:'bash-test'}],
  }}}})
  await request('model',{provider:'local',id:'bash-test'})
  const {sessionId} = await wait()
  headers['X-Hiro-Session'] = sessionId
  for (const message of [' ! printf visible%s marker', '!!printf localonly-%s marker; exit 7']) {
    await request('prompt',{message})
    const {dialog} = await wait(s=>s.dialog || !s.busy)
    assert.equal(dialog?.title,'bash')
    assert.equal(dialog.message,message.trim().replace(/^!!?\s*/, ''))
    await request('ui-response',{id:dialog.id,confirmed:true})
    const row = (await wait()).messages.at(-1)
    assert.equal(row.role,'bashExecution')
    assert.equal(row.exitCode,message.includes('!!') ? 7 : 0)
  }
  assert.equal(seen.length,0)
  await request('prompt',{message:'next turn'})
  await wait()
  assert.equal(seen.length,1)
  assert.match(seen[0],/visiblemarker/)
  assert.doesNotMatch(seen[0],/localonly-/)
  await request('sessions',{})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  await request('sessions/'+sessionId+'/activate',{})
  const history = (await wait()).messages.filter(m=>m.role==='bashExecution')
  assert.deepEqual(history.map(m=>[m.output,m.exitCode,!!m.excludeFromContext]),[['visiblemarker',0,false],['localonly-marker',7,true]])
  headers['X-Hiro-Session'] = sessionId
  assert.equal((await request('branches')).nodes.filter(n=>n.role==='bashExecution').length,2)
})

test('Web Bash cannot run after rejection, on stale sessions, with attachments, or in read-only mode', async t => {
  const {headers,request,wait,cwd} = await launch(t)
  const message = ' !touch rejected'
  await assert.rejects(request('prompt',{message}), /409/)
  headers['X-Hiro-Session'] = 'stale'
  await assert.rejects(request('prompt',{message}), /409/)
  headers['X-Hiro-Session'] = (await wait()).sessionId
  await assert.rejects(request('prompt',{message,attachments:[{name:'file.txt',data:'YQ=='}]}),/400/)
  await assert.rejects(request('prompt',{message,references:[{kind:'file',value:'parity-read-target.txt'}]}),/400/)
  await request('prompt',{message})
  const {dialog} = await wait(s=>s.dialog)
  await request('ui-response',{id:dialog.id,confirmed:false})
  assert.ok((await wait()).error)
  await request('settings',{key:'permission',value:'readonly'})
  assert.equal((await wait()).permission,'readonly')
  await request('prompt',{message})
  const state = await wait(s=>s.dialog || !s.busy)
  assert.equal(state.dialog,undefined)
  assert.ok(state.error)
  assert.equal(state.messages.length,0)
  await request('settings',{key:'permission',value:'full'})
  assert.equal((await wait()).permission,'full')
  await request('prompt',{message:'\ufeff'+message,shellPermission:'ask'})
  assert.ok((await wait()).error)
  assert.equal((await wait()).messages.length,0)
  await assert.rejects(readFile(join(cwd,'rejected')),{code:'ENOENT'})
})

test('direct Bash respects plan mode and runs inside the selected workspace sandbox', async t => {
  const {headers,request,wait,cwd} = await launch(t)
  headers['X-Hiro-Session'] = (await wait()).sessionId
  const outside = join(cwd,'..','outside')
  await writeFile(outside,'unchanged')
  await request('prompt',{message:'/plan'})
  assert.equal((await wait()).mode,'plan')
  await request('prompt',{message:'!printf denied > plan-write'})
  const denied = await wait(s=>s.dialog || !s.busy)
  assert.ok(denied.error)
  assert.equal(denied.dialog,undefined)
  await assert.rejects(readFile(join(cwd,'plan-write')),{code:'ENOENT'})
  await request('prompt',{message:'/plan cancel'})
  await wait()
  await request('settings',{key:'permission',value:'workspace'})
  const state = await wait()
  if (process.platform !== 'linux' || spawnSync('/usr/bin/bwrap',['--unshare-all','--ro-bind','/','/','--','/bin/true']).status !== 0) {
    assert.equal(state.permission,'ask')
    assert.match(state.error,/bwrap|bubblewrap|沙箱|Linux/i)
    t.diagnostic('Sandbox not supported here. Verified failed activation preserves ask mode.')
    return
  }
  assert.equal(state.permission,'workspace',state.error)
  // This fixture lives under /tmp. The sandbox has a private /tmp, so the
  // parent's file may be writable there without touching its host namesake.
  await request('prompt',{message:'!!printf inside > allowed && test ! -e ../outside && printf isolated; printf private > ../outside',shellPermission:'workspace'})
  const result = await wait(s=>s.dialog || !s.busy)
  assert.equal(result.dialog,undefined)
  assert.equal(await readFile(join(cwd,'allowed'),'utf8'),'inside')
  assert.equal(await readFile(outside,'utf8'),'unchanged')
  assert.match(result.messages.at(-1).output,/^isolated/)
})

test('browser streams user Bash and stops only the active command', async t => {
  const {url,request,wait} = await launch(t)
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page = await browser.newPage({viewport:{width:390,height:844}})
  page.setDefaultTimeout(5000)
  await page.goto(url.href)
  const editor = page.getByRole('textbox',{name:'消息'})
  const button = name => page.getByRole('button',{name,exact:true})
  await editor.fill('!!printf ready; sleep 30')
  await button('执行命令').click()
  await button('允许一次').click()
  const row = page.getByRole('region',{name:'Bash 命令'})
  await row.getByText('ready',{exact:true}).waitFor()
  await assert.rejects(request('abort',{runId:'stale'}),/409/)
  await page.reload()
  await row.getByText('ready',{exact:true}).waitFor()
  await button('停止').click()
  await row.getByText('已停止').waitFor()
  const done = await wait()
  assert.equal(done.messages.length,1)
  assert.equal(done.messages[0].aborted,true)
  assert.equal(done.messages[0].excludeFromContext,true)
  assert.equal(done.messages[0].output,'ready')
})
