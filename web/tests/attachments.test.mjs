import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { launch } from './fixture.mjs'

const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='
const data = text => Buffer.from(text).toString('base64')

test('file attachments reach a vision model, binary and invalid requests fail before a turn', async t => {
  let sent
  const server = createServer(async (req,res)=>{
    let body=''
    for await (const chunk of req) body+=chunk
    sent=JSON.parse(body)
    res.writeHead(200,{'Content-Type':'text/event-stream'})
    res.end('data: '+JSON.stringify({id:'completion',object:'chat.completion.chunk',model:'vision',choices:[{index:0,delta:{role:'assistant',content:'附件已收到'},finish_reason:'stop'}]})+'\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  t.after(()=>{server.closeAllConnections();server.close()})
  const {request,wait} = await launch(t,{models:{providers:{local:{
    api:'openai-completions',apiKey:'fake',baseUrl:'http://127.0.0.1:'+server.address().port+'/v1',
    models:[{id:'vision',input:['text','image']},{id:'only-text',input:['text']}],
  }}}})
  const files=[{name:'文档.txt',data:data('from Windows')},{name:'small.png',data:png}]
  await request('model',{provider:'local',id:'only-text'})
  await wait()
  for (const attachments of [files, [{name:'bin',data:data('a\x00b')}],[{name:'../unexpected',data:data('text')}],Array(9).fill(files[0])]) {
    await assert.rejects(request('prompt',{message:'test',attachments}),/400/)
  }
  assert.equal((await wait()).messages.length,0)
  await request('model',{provider:'local',id:'vision'})
  await wait()
  await request('prompt',{message:'说明附件',attachments:files})
  const result=await wait()
  assert.equal(result.messages.at(-1).text,'附件已收到')
  assert.ok(!JSON.stringify(result).includes(png))
  const content=sent.messages.find(m=>m.role==='user').content
  assert.ok(content.some(c=>c.type==='image_url' && c.image_url.url.startsWith('data:image/png;base64,')))
  assert.match(content.find(c=>c.type==='text').text,/文档.txt[\s\S]*from Windows/)
})

test('references read files and previous conversations only inside the active workspace', async t => {
  const {writeFile,symlink,mkdir} = await import('node:fs/promises')
  const {join,dirname}=await import('node:path')
  const {request,cwd,wait}=await launch(t)
  await mkdir(join(cwd,'sub'))
  await writeFile(join(cwd,'sub','one note.md'),'reference content')
  await writeFile(join(dirname(cwd),'private.txt'),'not for this request')
  await symlink('../private.txt',join(cwd,'out.txt'))
  await symlink('..',join(cwd,'other'))
  assert.deepEqual(await request('files?q=note'),['sub/one note.md'])
  const initial=await wait()
  await request('prompt',{message:'What is 20+22?'})
  await wait()
  await request('sessions',{})
  const next=await wait()
  const send=references=>request('prompt',{message:'compare',references})
  for(const value of ['../private.txt','/etc/hostname','out.txt','other/private.txt','sub','missing']) {
    await assert.rejects(send([{kind:'file',value}]),/400/)
  }
  for(const value of [next.sessionId, '../foo', 'missing']) {
    await assert.rejects(send([{kind:'session',value}]),/400/)
  }
  assert.equal((await wait()).messages.length,0)
  await send([{kind:'file',value:'sub/one note.md'},{kind:'session',value:initial.sessionId}])
  const sent=await wait()
  const text=sent.messages[0].attached
  assert.match(text,/reference content/)
  assert.match(text,/What is 20\+22\?[\s\S]*42/)
  assert.doesNotMatch(text,/not for this request/)
})
