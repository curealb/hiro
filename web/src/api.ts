import { useEffect, useMemo, useState } from 'react'

export type Model = { images?: boolean; provider: string; id: string; name: string }
export type Workspace = { path: string; name?: string }
export type Summary = { cwd: string; id: string; name: string; modified: number }
export type Call = { id: string; name: string; args?: Record<string, unknown> }
export type Result = { id: string; name: string; output: string; failed?: boolean; running?: boolean; duration?: number }
export type CodingAgent = {
  id: string; role: string; task: string; model: string; turns: number; tool?: string
  status: 'running' | 'completed' | 'partial' | 'cancelled' | 'failed'; result?: string; error?: string
  parentId?: string; depth?: number; unread?: number
}
type TeamMessage = {id: number; from: string; to: string; text: string; at: number; read: boolean}
type TeamTask = {
  id: string; subject: string; description?: string; status: 'pending' | 'in_progress' | 'completed'
  owner?: string; dependsOn?: string[]; result?: string
}
export type TeamState = {currentAgentIds?: string[]; messages: TeamMessage[]; tasks: TeamTask[]; unread: number}
export type Message = {
  role: 'user' | 'assistant' | 'tool' | 'compactionSummary' | 'branchSummary' | 'bashExecution'
  output?: string
  exitCode?: number
  truncated?: boolean
  excludeFromContext?: boolean
  before?: number
  after?: number
  text?: string
  timestamp?: number
  images?: {name?:string}[]
  attached?: string
  thinking?: string
  calls?: Call[]
  result?: Result
  error?: string
  aborted?: boolean
  tokens?: number
}
export type Dialog = {
  id: string
  callId?: string
  kind: 'permission' | 'select' | 'input' | 'editor' | 'confirm'
  title: string
  message?: string
  options?: string[]
  prefill?: string
}
export type Settings = {
  thinking: string
  levels: string[]
  defaultThinking?: string
  globalThinking?: string
  modelThinking?: string
  steeringMode: 'all' | 'one-at-a-time'
  followUpMode: 'all' | 'one-at-a-time'
  transport: string
  httpIdleTimeoutMs: number
  cacheWarmingMode: string
  blockImages: boolean
  imageAutoResize: boolean
  maxOutputTokens?: number
  usage?: { tokens: number | null; contextWindow: number; percent: number | null }
  defaultModel?: string
  retry: boolean
  autoCompact: boolean
  strategy: string
}
export type QueuedInput = { id:string; mode:'steer'|'followUp'; text:string; files?:number; paused?:boolean }
export type Frame = {
  compaction?: {id: string; reason: string; seconds: number; tokens: number; cancelling?: boolean}
  runId?: string
  queued?: QueuedInput[]
  mode: 'standard' | 'plan'
  permission: 'readonly' | 'ask' | 'workspace' | 'full'
  pendingPermission?: Frame['permission']
  taskRevision: number
  historyRevision: number
  modelRevision: number
  pluginRevision: number
  settings: Settings
  workspaces: Workspace[]
  sessionId: string
  transcriptId: string
  name: string
  cwd: string
  model: Model
  busy: string
  modified?: number
  error?: string
  notice?: string
  noticeKind?: 'info' | 'warning' | 'success'
  command?: string
  messages: Message[]
  from: number
  tools?: Record<string, Result>
  codingAgents?: CodingAgent[]
  codingTeam?: TeamState
  analysisTeam?: TeamState & {sessionId: string; agents: CodingAgent[]}
  partial?: Message
  dialog?: Dialog
}

const storageKey = 'hiro-access'
let token = location.hash.slice(1) || sessionStorage.getItem(storageKey) || localStorage.getItem(storageKey) || ''
if (location.hash) history.replaceState(null, '', location.pathname)
// Port forwarding may open the bare URL first. Pasting the full URL into
// that same tab changes only the fragment, without loading the app again.
window.addEventListener('hashchange', () => {
  if (location.hash) location.reload()
})

class AccessError extends Error {}

export async function request(path: string, signal?: AbortSignal, data?: unknown, session?: string, transcript?: string) {
  const response = await fetch('/api/' + path, {
    signal,
    method: data === undefined ? 'GET' : 'POST',
    headers: {
      ...(token ? { Authorization: 'Bearer ' + token } : { 'X-Hiro-Web': '1' }),
      'Content-Type': data instanceof Blob ? 'application/octet-stream' : 'application/json',
      'X-Hiro-Session': session ?? '',
      ...(transcript ? { 'X-Hiro-Transcript': transcript } : {}),
    },
    body: data instanceof Blob ? data : JSON.stringify(data),
  })
  if (!response.ok) {
    if (response.status === 401) throw new AccessError()
    if (response.status === 409) throw new Error('会话状态已变化，请检查当前操作')
    throw new Error(await response.text())
  }
  return response
}

// EventSource cannot send the private Authorization header. The Go server
// sends one JSON data line per event. Decode across arbitrary UTF-8 chunks.
async function stream(signal: AbortSignal, receive: (frame: Frame) => void) {
  const response = await request('events', signal)
  // Remember only a verified link, scoped to this browser origin (including
  // the forwarded port). Temporary servers keep their original tab lifetime.
  if (token && response.headers.get('X-Hiro-Stable-Link') === '1') {
    localStorage.setItem(storageKey, token)
    sessionStorage.removeItem(storageKey)
  } else if (token) {
    sessionStorage.setItem(storageKey, token)
  }
  let history: Message[] = []
  let agents: CodingAgent[] = []
  let team: Frame['codingTeam']
  let analysisTeam: Frame['analysisTeam']
  let session = ''
  await readEvents<Frame>(response, frame => {
    if (frame.from > history.length) throw new Error('消息同步中断')
    if (frame.from !== history.length || frame.messages?.length) {
      history = history.slice(0, frame.from).concat(frame.messages ?? [])
    }
    // Progress snapshots replace the entire team. An omitted snapshot
    // means no change, while [] clears a previous team's results.
    agents = frame.codingAgents ?? (frame.sessionId === session ? agents : [])
    team = frame.codingTeam ?? (frame.sessionId === session && !frame.codingAgents ? team : undefined)
    analysisTeam = frame.analysisTeam ?? (frame.sessionId === session ? analysisTeam : undefined)
    session = frame.sessionId
    receive({ ...frame, messages: history, codingAgents: agents, codingTeam: team, analysisTeam })
  })
}

export async function readEvents<T>(response: Response, receive: (event: T) => void) {
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader()
  let pending = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      pending += value
      let end: number
      while ((end = pending.indexOf('\n\n')) >= 0) {
        const line = pending.slice(0, end)
        pending = pending.slice(end + 2)
        if (!line.startsWith('data: ')) continue
        receive(JSON.parse(line.slice(6)))
      }
    }
  } finally {
    await reader.cancel()
  }
}

export function useHiro() {
  const [state, setState] = useState<Frame>()
  const [connected, setConnected] = useState(false)
  const [history, setHistory] = useState<Summary[]>([])
  const [models, setModels] = useState<Model[]>()
  const [error, setError] = useState('')
  const [invalid, setInvalid] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    let retry: number
    async function connect() {
      try {
        await stream(controller.signal, frame => {
          setConnected(true)
          setState(frame)
        })
      } catch (err) {
        if (err instanceof AccessError) {
          // A different server may have used this port. Retry the event
          // stream once without the stale link, never replay a write.
          if (token) {
            if (sessionStorage.getItem(storageKey) === token) sessionStorage.removeItem(storageKey)
            if (localStorage.getItem(storageKey) === token) localStorage.removeItem(storageKey)
            token = ''
            void connect()
            return
          }
          setInvalid(true)
          return
        }
      }
      if (controller.signal.aborted) return
      setConnected(false)
      retry = window.setTimeout(connect, 1500)
    }
    void connect()
    return () => { controller.abort(); clearTimeout(retry) }
  }, [])

  // Listing JSONL files can be expensive. Only load the project history on
  // connect or replacement. Completed turns update their one row locally.
  const sessionId = state?.sessionId
  useEffect(() => {
    if (!connected || !sessionId) return
    const controller = new AbortController()
    const { signal } = controller
    async function load<T>(path: string, apply: (data: T) => void) {
      try {
        const data = await (await request(path, signal)).json()
        if (!signal.aborted) apply(data)
      } catch (err) {
        if (!signal.aborted) setError(err instanceof Error ? err.message : String(err))
      }
    }
    void load<Summary[]>('sessions', setHistory)
    void load<Model[]>('models', setModels)
    return () => controller.abort()
  }, [connected, sessionId, state?.historyRevision, state?.modelRevision])

  const firstMessage = state?.messages.find(m => m.role === 'user')?.text
  const modified = state?.modified
  const sessions = useMemo(() => {
    const currentHistory = history.filter(s => s.cwd === state?.cwd)
    if (!state || !sessionId || !modified || !firstMessage) return currentHistory
    const current = currentHistory.find(s => s.id === sessionId)
    const name = state?.name || current?.name || firstMessage.trim().slice(0, 100)
    return [{ id: sessionId, name, modified, cwd: state.cwd }, ...currentHistory.filter(s => s.id !== sessionId)]
  }, [history, sessionId, modified, state?.name, state?.cwd, firstMessage])

  async function post(path: string, data: unknown = {}) {
    setError('')
    try {
      await request(path, undefined, data, state?.sessionId, state?.transcriptId)
      return true
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
      return false
    }
  }

  return { state, sessions, models, error, post, connected, invalid }
}

export type Post = ReturnType<typeof useHiro>['post']
