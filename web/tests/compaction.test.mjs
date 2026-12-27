import {test} from 'node:test'
import assert from 'node:assert/strict'
import {createServer} from 'node:http'
import {chromium} from 'playwright-core'
import {launch} from './fixture.mjs'

// Keep the recent turn, summarize the older one. The summary response
// streams long enough for another tab to inspect and cancel the operation.
async function setup(t, automatic = false) {
  const requests = []
  let finish
  const server = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    const input = JSON.parse(body)
    requests.push(input)
    const index = requests.length
    const prompt = index === 2 ? (automatic ? 90000 : 24000) : 100
    res.writeHead(200, {'Content-Type':'text/event-stream'})
    function chunk(delta, stop) {
      res.write('data: ' + JSON.stringify({
        id:'completion', model:input.model, object:'chat.completion.chunk',
        choices:[{index:0, delta, finish_reason:stop ? 'stop' : null}],
        usage:stop ? {prompt_tokens:prompt, completion_tokens:10, total_tokens:prompt+10,
          prompt_tokens_details:{cached_tokens:20}} : undefined,
      }) + '\n\n')
    }
    const summary = index >= 3 && !JSON.stringify(input.messages.at(-1)).includes('queued during compact')
    chunk({role:'assistant',content:summary ? 'summary of the earlier request' : 'first response'}, false)
    finish = () => { chunk({}, true); res.end('data: [DONE]\n\n') }
    if (!summary) finish()
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => { server.closeAllConnections(); server.close() })
  const h = await launch(t, {models:{providers:{local:{
    api:'openai-completions', apiKey:'test-only', baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',
    models:[{id:'test', contextWindow:100000, cost:{input:1,output:2,cacheRead:.5,cacheWrite:1}}],
  }}}})
  await h.request('model',{provider:'local',id:'test'})
  h.headers['X-Hiro-Session'] = (await h.wait()).sessionId
  await h.request('settings',{key:'strategy',value:'full-summary'})
  await h.wait()
  await h.request('prompt',{message:'original history'})
  await h.wait()
  await h.request('prompt',{message:'remaining context ' + 'x'.repeat(90000)})
  if (!automatic) await h.wait()
  return {...h, requests, finish:() => finish()}
}

test('web manual compaction tracks the summary request, cancels by ID, and restores usage and context', async t => {
  const {request,wait,requests,finish,headers} = await setup(t)
  const before = await wait()
  headers['X-Hiro-Session'] = 'stale'
  await assert.rejects(request('compact',{}), /409/)
  headers['X-Hiro-Session'] = before.sessionId
  assert.equal(requests.length,2)
  await request('compact',{instructions:'keep the agreed milestones'})
  const running = await wait(s => s.compaction?.tokens > 0)
  assert.equal(running.busy,'compact')
  assert.equal(running.compaction.reason,'manual')
  assert.match(JSON.stringify(requests[2].messages), /keep the agreed milestones/)
  await assert.rejects(request('compact',{}), /409/)
  await request('compact/abort',{id:running.compaction.id})
  const cancelled = await wait()
  assert.equal(cancelled.error,undefined)
  assert.match(cancelled.notice,/取消/)
  assert.deepEqual(cancelled.messages,before.messages)
  await request('compact',{})
  const retry = await wait(s => s.compaction?.tokens > 0)
  assert.notEqual(retry.compaction.id,running.compaction.id)
  await assert.rejects(request('compact/abort',{id:running.compaction.id}), /409/)
  finish()
  const complete = await wait()
  assert.equal(complete.compaction,undefined)
  assert.equal(complete.messages.at(-1).role,'compactionSummary')
  assert.match(complete.messages.at(-1).text,/summary of the earlier request/)
  assert.ok(complete.messages.at(-1).before && complete.messages.at(-1).after)
  const stats = await request('accounting')
  assert.equal(stats.cacheRead,60)
  assert.equal(stats.output,30)
  assert.equal(stats.total,24230)
  assert.ok(stats.cost > 0)
  assert.deepEqual(stats.models.map(m => m.name).sort(),['Tools/summaries','local/test'])
  await request('sessions',{})
  headers['X-Hiro-Session'] = (await wait()).sessionId
  await request('sessions/'+before.sessionId+'/activate',{})
  const restored = await wait()
  assert.equal(restored.sessionId,before.sessionId)
  assert.equal(restored.messages.filter(m => m.role === 'compactionSummary').length,1)
  assert.equal(restored.messages.find(m => m.role === 'compactionSummary').text,complete.messages.at(-1).text)
  assert.ok(!restored.messages.some(m => m.text === 'original history'))
  headers['X-Hiro-Session'] = restored.sessionId
  assert.deepEqual(await request('accounting'),stats)
})

for (const scenario of ['manual', 'cancelled', 'automatic']) {
  test('web delivers input once after ' + scenario + ' compaction', async t => {
    const {request,wait,requests,finish} = await setup(t, scenario === 'automatic')
    if (scenario !== 'automatic') await request('prompt',{message:'/compact retain the decisions'})
    const active = await wait(s => s.compaction?.tokens > 0)
    if (scenario !== 'automatic') assert.match(JSON.stringify(requests[2].messages),/retain the decisions/)
    const message = 'queued during compact'
    await request('prompt',{message, streamingBehavior:scenario === 'cancelled' ? 'followUp' : 'steer', runId:active.runId})
    assert.equal((await request('messages')).queued[0].text, message)
    assert.equal(requests.length,3)
    if (scenario === 'cancelled') await request('compact/abort',{id:active.compaction.id})
    else finish()
    const state = await wait()
    assert.equal(state.queued,undefined)
    assert.equal(state.messages.filter(m => m.text === message).length,1)
    assert.equal(requests.length,4)
    const context = JSON.stringify(requests[3].messages)
    assert.equal(context.split(message).length,2)
    assert.equal(context.includes('original history'),scenario === 'cancelled')
    assert.equal(context.includes('summary of the earlier request'),scenario !== 'cancelled')
  })
}

for (const [streamingBehavior, key] of [['steer','steeringMode'],['followUp','followUpMode']]) {
  for (const mode of ['one-at-a-time','all']) {
    test(`manual compaction respects ${key}=${mode} on the first request`, async t => {
      const {request,wait,requests,finish} = await setup(t)
      await request('settings',{key,value:mode})
      assert.equal((await wait()).settings[key],mode)
      await request('compact',{})
      const {runId} = await wait(s => s.compaction?.tokens > 0)
      const messages = ['first queued during compact','second queued during compact']
      for (const message of messages) await request('prompt',{message,streamingBehavior,runId})
      assert.equal(requests.length,3)
      finish()
      const done = await wait()
      assert.equal(done.error,undefined)
      assert.equal(done.queued,undefined)
      assert.deepEqual(done.messages.filter(m => messages.includes(m.text)).map(m => m.text),messages)
      const batches = requests.slice(3).map(({messages:history}) => {
        const text = JSON.stringify(history.slice(history.findLastIndex(m => m.role === 'assistant')+1))
        return messages.filter(message => text.includes(message))
      })
      assert.deepEqual(batches,mode === 'all' ? [messages] : messages.map(message => [message]))
    })
  }
}

test('browser prioritizes steering over a follow-up queued first during /compact', async t => {
  const {url,wait,requests,finish} = await setup(t)
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  await page.goto(url.href)
  const editor = page.locator('[data-composer-input][contenteditable=true]')
  await editor.fill('/compact')
  await editor.press('Enter')
  await page.getByText('正在压缩上下文').waitFor()
  const later = 'follow-up queued during compact'
  const first = 'steering queued during compact'
  await editor.fill(later)
  await editor.press('Alt+Enter')
  const queue = page.getByRole('list',{name:'待处理消息'})
  await queue.getByText(later).waitFor()
  await editor.fill(first)
  await editor.press('Enter')
  await queue.getByText(first).waitFor()
  finish()
  await queue.waitFor({state:'detached'})
  const done = await wait()
  assert.deepEqual(done.messages.filter(m=>m.role==='user').slice(-2).map(m=>m.text), [first,later])
  assert.equal(requests.length,5)
  assert.ok(!JSON.stringify(requests[3].messages).includes(later))
  assert.ok(JSON.stringify(requests[4].messages.at(-1)).includes(later))
})

test('a second tab can cancel a branch summary without moving the active branch', async t => {
  const {url,request,wait,requests} = await setup(t)
  const {leafId,revision,nodes} = await request('branches')
  const cancelled = assert.rejects(request('branches',{
    action:'navigate', entryId:nodes[1].id, summarize:true, revision, leafId,
  }), /400.*取消/)
  await wait(s => s.busy === 'branchSummary' && requests.length === 3)
  await assert.rejects(request('abort',{runId:'stale'}), /409/)
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(() => browser.close())
  const page = await browser.newPage()
  await page.goto(url.href)
  await page.getByRole('button',{name:'取消分支摘要'}).click({timeout:4000})
  await cancelled
  await wait()
  assert.equal((await request('branches')).leafId,leafId)
})

test('web automatic compaction shows live progress and summary through the browser', async t => {
  const {url,wait,finish} = await setup(t,true)
  const active = await wait(s => s.compaction?.tokens > 0)
  assert.equal(active.compaction.reason,'threshold')
  const browser = await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(() => browser.close())
  const page = await browser.newPage({viewport:{width:390,height:800}})
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  await page.getByText('正在自动压缩').waitFor()
  await page.getByRole('button',{name:'取消压缩'}).waitFor()
  finish()
  await page.getByText('上下文压缩摘要').click()
  await page.getByText('summary of the earlier request',{exact:true}).waitFor()
  await page.getByTitle('会话详情').click()
  await page.getByText('累计用量').click()
  await page.getByText('工具与摘要',{exact:true}).waitFor()
  await page.getByText('手动压缩上下文').click()
  await page.getByLabel('摘要要求（可选）').fill('remember these decisions')
  await page.getByRole('button',{name:'开始压缩'}).click()
  await page.getByText(/Already compacted/).waitFor()
  assert.equal((await wait()).messages.filter(m => m.role === 'compactionSummary').length,1)
})
