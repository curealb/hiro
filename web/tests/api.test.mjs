import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { launch } from './fixture.mjs'

test('local API, permissions and persisted sessions', async t => {
  const { cwd, url, request, wait, headers } = await launch(t)
  assert.equal(url.hostname, '127.0.0.1')
  const endpoint = new URL('/api/messages', url)
  assert.equal((await fetch(endpoint)).status, 401)
  assert.equal((await fetch(endpoint, { headers: { ...headers, Origin: 'https://example.org' } })).status, 403)
  const initial = await wait()
  assert.equal(initial.model.id, 'faux-1', JSON.stringify(initial))
  await request('prompt', { message: 'What is 20+22?' })
  const first = await wait()
  assert.deepEqual(first.messages?.map(m => m.text), ['What is 20+22?', '42'], JSON.stringify(first))
  await request('prompt', { message: 'Run: read parity-read-target.txt' })
  const read = await wait()
  assert.match(read.messages.find(m => m.result)?.result.output ?? '', /hello from the project/)
  const file = join(cwd, 'parity-write-output.txt')
  for (const confirmed of [false, true]) {
    await request('prompt', { message: 'Run: write parity-write-output.txt' })
    const { dialog, messages } = await wait(s => s.dialog)
    assert.equal(dialog.kind, 'permission')
    assert.equal(dialog.title, 'write')
    assert.ok(dialog.callId)
    assert.equal(messages.at(-1).calls[0].id, dialog.callId)
    await assert.rejects(request('sessions', {}), /409/)
    await assert.rejects(request('prompt', { message: 'busy' }), /409/)
    await assert.rejects(request('ui-response', { id: 'wrong', confirmed: true }), /409/)
    await request('ui-response', {id: dialog.id, confirmed})
    await assert.rejects(request('ui-response', {id: dialog.id, confirmed: true}), /409/)
    await wait()
    if (confirmed) assert.match(await readFile(file, 'utf8'), /hello from faux/)
    else await assert.rejects(readFile(file), {code: 'ENOENT'})
  }
  await request('sessions', {})
  const next = await wait()
  assert.notEqual(next.sessionId, first.sessionId)
  assert.equal(next.messages?.length ?? 0, 0)
  assert.ok((await request('sessions')).some(s => s.id === first.sessionId))
  await request('sessions/' + first.sessionId + '/activate', {})
  const restored = await wait()
  assert.equal(restored.sessionId, first.sessionId)
  assert.equal(restored.messages[1].text, '42')
  await request('prompt', { message: 'Run: sleep for a while' })
  const pending = await wait(s => s.dialog)
  await request('abort', {})
  assert.equal((await wait()).dialog, undefined)
  await assert.rejects(request('ui-response', { id: pending.dialog.id, confirmed: true }), /409/)
  await assert.rejects(readFile(join(cwd, '.pig-faux-tool-started')), {code: 'ENOENT'})
})

test('extension dialogs round-trip through the browser bridge', async t => {
  const { fileURLToPath } = await import('node:url')
  const fixture = fileURLToPath(new URL('../../coding/cli/testdata/rpc-ui.mjs', import.meta.url))
  const { request, wait } = await launch(t, {extra: ['-e', fixture]})
  await request('prompt', {message: '/ask'})
  const { dialog } = await wait(s => s.dialog)
  assert.deepEqual(dialog.options, ['A', 'B'])
  await assert.rejects(request('ui-response', {id: dialog.id, value: 'unknown'}), /409/)
  await request('ui-response', {id: dialog.id, value: 'B'})
  await wait(s => s.notice === 'selected:B')
})

test('shutdown while an approved tool is still running drains the session', async t => {
  const { request, wait, cwd } = await launch(t)
  await request('prompt', { message: 'Run: sleep for a while' })
  const { dialog } = await wait(s => s.dialog)
  assert.equal(dialog.title, 'bash')
  await request('ui-response', {id: dialog.id, confirmed: true})
  const marker = join(cwd, '.pig-faux-tool-started')
  const { setTimeout: delay } = await import('node:timers/promises')
  for (let n = 0; n < 100; n++) {
    try {
      await readFile(marker)
      return // launch's cleanup requires a graceful exit within 8 seconds.
    } catch (err) {
      if (err.code !== 'ENOENT') throw err
      await delay(40)
    }
  }
  assert.fail('tool never started')
})
