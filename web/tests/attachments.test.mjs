import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { chromium } from 'playwright-core'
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
  const {request,wait,url,headers} = await launch(t,{models:{providers:{local:{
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
  const first=await wait()
  const browser=await chromium.launch({executablePath:process.env.CHROMIUM_BIN})
  t.after(()=>browser.close())
  const page=await browser.newPage()
  page.setDefaultTimeout(6000)
  await page.goto(url.href)
  const uploads=[...files,{name:'two.png',data:png}]
  await page.getByLabel('选择附件').setInputFiles(uploads.map(f=>({
    name:f.name,mimeType:f.name.endsWith('.png')?'image/png':'text/plain',buffer:Buffer.from(f.data,'base64'),
  })))
  await page.locator('.attachment img').nth(1).waitFor()
  await page.getByRole('textbox',{name:'消息'}).fill('说明附件')
  await page.getByRole('button',{name:'发送',exact:true}).click()
  await page.getByText('附件已收到',{exact:true}).waitFor()
  const result=await wait()
  const images=page.locator('.message-image button img')
  async function rendered(){
    await images.nth(1).waitFor()
    assert.deepEqual(await images.evaluateAll(async nodes=>Promise.all(nodes.map(async img=>{
      await img.decode()
      return [img.alt,img.naturalWidth]
    }))),[['small.png',1],['two.png',1]])
  }
  await rendered()
  await page.getByRole('button',{name:'放大 small.png'}).click()
  await page.getByRole('dialog').locator('img').waitFor()
  await page.keyboard.press('Escape')
  await page.getByText('附件内容',{exact:true}).click()
  assert.match(await page.locator('.attached-content pre').innerText(),/from Windows/)
  assert.doesNotMatch(await page.locator('.attached-content pre').innerText(),/png/)
  await page.reload()
  await rendered()
  await request('sessions',{})
  await wait()
  await images.first().waitFor({state:'detached'})
  await request('sessions/'+first.sessionId+'/activate',{})
  const resumed=await wait()
  await rendered()
  const fetchImage=(row,transcript)=>fetch(new URL('/api/images/'+row+'/0',url),{headers:{
    ...headers,'X-Hiro-Session':first.sessionId,'X-Hiro-Transcript':transcript,
  }})
  assert.equal((await fetchImage(0,first.transcriptId)).status,409)
  assert.equal((await fetchImage(1,resumed.transcriptId)).status,404)
  assert.equal((await fetchImage(0,resumed.transcriptId)).headers.get('content-type'),'image/png')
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
