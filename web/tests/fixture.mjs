import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { appendFile, mkdtemp, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { setTimeout as delay } from 'node:timers/promises'

// Use the actual CLI, session store and tool runner. Do not inherit provider
// credentials, user settings or extensions from the developer's home.
export async function launch(t, {extra = [], models, initialPrompt, extraTurns = 0, faux = true, extensions = false} = {}) {
  const home = await mkdtemp(join(tmpdir(), 'hiro-web-'))
  const cwd = join(home, 'workspace')
  await mkdir(cwd)
  await mkdir(join(home, 'agent'))
  if (models) await writeFile(join(home, 'agent', 'models.json'), JSON.stringify(models))
  await writeFile(join(cwd, 'parity-read-target.txt'), 'hello from the project')
  const binary = resolve(process.env.HIRO_BIN || '../bin/hiro')
  const options = { cwd, env: { HOME: home, PATH: process.env.PATH, PIG_HOME: home } }
  const flags = ['--offline']
  if (!extensions) flags.push('--no-extensions')
  if (faux) {
    options.env.PIG_TEST_FAUX = '1'
    flags.push('--model', 'test-faux/faux-1')
  }
  if (initialPrompt) {
    execFileSync(binary, [...flags, '--print', initialPrompt], { ...options, timeout: 15000 })
    if (extraTurns) await extendHistory(home, extraTurns)
  }
  let stop
  function start(port) {
    const child = spawn(binary, ['web', '--port', port, '--no-open', ...flags, ...extra], options)
    let stderr = ''
    child.stderr.on('data', data => { stderr += data })
    const exit = once(child, 'exit')
    stop = async () => {
      if (child.exitCode === null) child.kill('SIGTERM')
      const kill = setTimeout(() => child.kill('SIGKILL'), 8000)
      const [code, signal] = await exit
      clearTimeout(kill)
      if (code !== 0) throw new Error(`hiro web exited with ${code || signal}: ${stderr}`)
    }
    const lines = createInterface({ input: child.stdout })
    return Promise.race([
      once(lines, 'line', { signal: AbortSignal.timeout(15000) }).then(([line]) => new URL(line)),
      exit.then(() => { throw new Error(stderr) }),
    ])
  }
  t.after(async () => {
    try { await stop() } finally { await rm(home, { recursive: true, force: true }) }
  })
  const url = await start('0')
  const headers = { Authorization: 'Bearer ' + url.hash.slice(1) }
  // Reuse the OS-assigned port as a fixed port without hard-coding a test port.
  async function restart() {
    await stop()
    const next = await start(url.port)
    // The direct URL omits credentials. Use the test agent's private token
    // for the fixture's own API calls, independently of the browser.
    const token = next.hash.slice(1) || JSON.parse(await readFile(join(home, 'agent', 'web', 'access-' + next.port + '.json'), 'utf8'))
    headers.Authorization = 'Bearer ' + token
    await wait()
    return next
  }
  async function request(path, data) {
    const response = await fetch(new URL('/api/' + path, url), {
      headers,
      method: data ? 'POST' : 'GET',
      body: JSON.stringify(data),
      signal: AbortSignal.timeout(5000),
    })
    if (!response.ok) throw new Error(response.status + ' ' + await response.text())
    return data ? undefined : response.json()
  }
  async function wait(predicate = s => !s.busy) {
    let state
    for (let n = 0; n < 200; n++) {
      state = await request('messages')
      if (predicate(state)) return state
      await delay(40)
    }
    throw new Error('Timed out: ' + JSON.stringify(state).slice(-1000))
  }
  await wait()
  return { cwd, url, request, wait, headers, restart }
}

// Reuse the CLI's real message schema and linked entries for long histories.
async function extendHistory(home, count) {
  const files = await readdir(home, { recursive: true })
  const file = join(home, files.find(name => name.endsWith('.jsonl')))
  const pair = (await readFile(file, 'utf8')).trim().split('\n').slice(-2).map(line => JSON.parse(line))
  let parentId = pair[1].id
  const lines = []
  for (let n = 1; n <= count; n++) {
    for (const entry of pair) {
      entry.parentId = parentId
      entry.id = parentId = (lines.length + 1).toString(16).padStart(8, '0')
      entry.message.content[0].text = entry.message.role + '-' + n
      lines.push(JSON.stringify(entry))
    }
  }
  await appendFile(file, lines.join('\n') + '\n')
}
