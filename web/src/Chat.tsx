import { memo, useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowDown, Brain, Check, ChevronDown, ChevronRight, Copy, UsersRound } from 'lucide-react'
import type { Call, CodingAgent, Message, Result, TeamState } from './api'
import { DisclosureRow } from './harness/DisclosureRow'
import { MessageImage } from './Attachments'
import { readingKey, readPosition, savePosition } from './reading'
import { ToolCalls } from './ToolCalls'
import { UserMessageBubble } from './harness/UserMessageBubble'
import css from './harness/MessageItem.module.css'
import './bash.css'

export function CopyButton({ text }: { text: string }) {
  const [state, setState] = useState('')
  return <button className="icon copy" title={state || '复制'} aria-label={state || '复制'} onClick={async () => {
    try {
      await navigator.clipboard.writeText(text)
      setState('已复制')
    } catch {
      setState('复制失败')
    }
    setTimeout(() => setState(''), 1800)
  }}>{state === '已复制' ? <Check size={15} /> : <Copy size={15} />}{state}</button>
}

function Code({ children }: ComponentProps<'pre'>) {
  const code = useRef<HTMLPreElement>(null)
  const [source, setSource] = useState('')
  const [language, setLanguage] = useState('')
  useLayoutEffect(() => {
    setSource(code.current?.textContent ?? '')
    setLanguage(code.current?.firstElementChild?.className.replace(/^language-/, '') ?? '')
  }, [children])
  return <div className="code-block">
    <div><span>{language || '代码'}</span><CopyButton text={source} /></div>
    <pre ref={code}>{children}</pre>
  </div>
}

export const Body = memo(function Body({ text }: { text: string }) {
  return <div className="markdown">
    <Markdown remarkPlugins={[remarkGfm]} components={{
      pre: Code,
      a: ({ href, children }) => href && /^https?:\/\//i.test(href)
        ? <a href={href} target="_blank" rel="noreferrer noopener">{children}</a> : <span>{children}</span>,
      img: ({ alt }) => <span>{alt}</span>,
      table: ({ children }) => <div className="table-scroll"><table>{children}</table></div>,
    }}>{text}</Markdown>
  </div>
})

function Thinking({ children, active }: { children: ReactNode; active: boolean }) {
  const [open, setOpen] = useState(false)
  return <DisclosureRow icon={<Brain />} title={active ? '思考中' : '思考过程'} open={open}
    onToggle={() => setOpen(!open)} expandable expandOnRowClick running={active}>
    <div className="thinking">{children}</div>
  </DisclosureRow>
}

function BashMessage({index, row, running, waiting}: {index:number; row: Message; running: boolean; waiting: boolean}) {
  const output = useRef<HTMLPreElement>(null)
  useLayoutEffect(() => {
    if (running && output.current) output.current.scrollTop = output.current.scrollHeight
  }, [row, running])
  const status = running ? waiting ? '等待授权' : '执行中'
    : row.aborted ? '已停止' : row.exitCode === undefined ? '无退出码' : '退出码 ' + row.exitCode
  return <section data-message-index={index} className="code-block bash-result" aria-label="Bash 命令">
    <div>
      <strong>Bash</strong>
      <span className={row.exitCode ? 'error' : ''}>{status}</span>
      {row.excludeFromContext && <span>已排除模型上下文</span>}
      {row.truncated && <span>输出已截断</span>}
      {!!row.output && <CopyButton text={row.output} />}
    </div>
    <pre>{row.excludeFromContext ? '!! ' : '! '}{row.text}</pre>
    {row.output && <pre ref={output}>{row.output}</pre>}
  </section>
}

const agentStatus = {running:'运行中',completed:'已完成',partial:'部分完成',cancelled:'已取消',failed:'失败'}
const taskStatus = {pending:'待领取',in_progress:'进行中',completed:'已完成'}
const messageTime = new Intl.DateTimeFormat('zh-CN', {timeStyle:'medium',hour12:false})
function recipient(id: string) {
  return id === 'parent' ? '主代理' : id === '*' ? '全体成员' : id
}

type Tasks = TeamState['tasks']
type View = 'current' | 'tasks' | 'messages' | 'history'

function TaskList({tasks}: {tasks: Tasks}) {
  const done = new Set(tasks.filter(t => t.status === 'completed').map(t => t.id))
  return <ul className="team-list" aria-label="共享任务">
    {tasks.map(t => {
      const blocked = t.dependsOn?.some(id => !done.has(id))
      const status = blocked ? '等待依赖' : t.status === 'pending' && t.owner ? '待开始' : taskStatus[t.status]
      return <li key={t.id}>
        <div className="team-label">
          <span data-status={t.status}>{status}</span>
          <strong>{t.id} · {t.subject}</strong>
          {t.owner && <span>{recipient(t.owner)}</span>}
        </div>
        {!!t.dependsOn?.length && <div className="team-deps">依赖 {t.dependsOn.join('、')}</div>}
        {t.description && <div className="team-text">{t.description}</div>}
        {t.result && <div className="team-text">结果 · {t.result}</div>}
      </li>
    })}
  </ul>
}

function MailList({messages}: {messages: TeamState['messages']}) {
  return <ol className="team-list" aria-label="团队消息，最新在前">
    {messages.toReversed().map(m => <li key={m.id}>
      <div className="team-label">
        <strong>{recipient(m.from)} → {recipient(m.to)}</strong>
        <span className={m.read ? '' : 'team-unread'}>{m.read ? '已读' : '未读'}</span>
        <time title={new Date(m.at).toLocaleString()}>{messageTime.format(m.at)}</time>
      </div>
      <div className="team-text">{m.text}</div>
    </li>)}
  </ol>
}

function Member({agent: a, subject}: {agent: CodingAgent; subject?: string}) {
  const [open,setOpen] = useState(false)
  return <details className="team-member" onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>
      <ChevronRight size={14} />
      <strong>{a.id}</strong>
      <span className="agent-task">{subject || a.task}</span>
      {!!a.unread && <span className="team-unread">未读 {a.unread}</span>}
      <span className="agent-activity">{a.tool && a.tool + ' · '}{a.turns || 0} 轮</span>
      <span className="agent-status" data-status={a.status}>{agentStatus[a.status]}</span>
    </summary>
    {open && <div className="agent-detail">
      <div className="team-label">
        <span>{a.role}</span>
        <span>{a.model}</span>
        {a.parentId && <span>由 {recipient(a.parentId)} 委派{a.depth && ' · 第 ' + a.depth + ' 层'}</span>}
      </div>
      {a.task && <div className="team-text">{a.task}</div>}
      {a.error && <div className="error">{a.error}</div>}
      {a.result && <Body text={a.result} />}
    </div>}
  </details>
}

export const AgentProgress = memo(function AgentProgress({agents = [], team}: {agents?: CodingAgent[]; team?: TeamState}) {
  const panel = useRef<HTMLDetailsElement>(null)
  const [selected,select] = useState<View>()
  const tasks = team?.tasks ?? []
  const mail = team?.messages ?? []
  const active = agents.some(a => a.status === 'running')
  // Old streams only have status. Prefer running agents until new snapshots
  // can distinguish completed work in this prompt from previous prompts.
  const ids = team?.currentAgentIds && new Set(team.currentAgentIds)
  const current: CodingAgent[] = [], history: CodingAgent[] = []
  for (const a of agents) {
    const here = ids ? ids.has(a.id) : !active || a.status === 'running'
    if (here) current.push(a)
    else history.push(a)
  }
  useLayoutEffect(() => {
    if (active && panel.current) panel.current.open = true
  }, [active])
  useLayoutEffect(() => {
    if (current.length === 0) {
      select(undefined)
      if (panel.current) panel.current.open = false
    }
  }, [current.length])
  if (!agents.length && !mail.length && !tasks.length) return null

  const done = tasks.filter(t => t.status === 'completed').length
  const tabs: {id:View; label:string; count:string|number}[] = []
  if (current.length) tabs.push({id:'current',label:'本轮',count:current.length})
  if (tasks.length) tabs.push({id:'tasks',label:'任务',count:done+'/'+tasks.length})
  if (mail.length) tabs.push({id:'messages',label:'消息',count:mail.length})
  if (history.length) tabs.push({id:'history',label:'历史',count:history.length})
  const view = tabs.find(tab => tab.id === selected)?.id ?? tabs[0].id
  const members = view === 'history' ? history : current
  return <details className="coding-agents" ref={panel}>
    <summary aria-live="polite">
      <UsersRound size={16} />
      <strong>{current.length ? '子代理 · ' + current.length : '团队协作'}</strong>
      {Object.entries(agentStatus).map(([status,label]) => {
        const count = current.filter(a => a.status === status).length
        return count > 0 && <span key={status} data-status={status}>{count} {label}</span>
      })}
      {!current.length && !!history.length && <span>历史代理 {history.length}</span>}
      {!current.length && !!tasks.length && <span>任务 {done}/{tasks.length}</span>}
      {!!team?.unread && <span className="team-unread">主代理未读 {team.unread}</span>}
      <ChevronDown size={15} />
    </summary>
    {tabs.length > 1 && <div className="team-switch" role="group" aria-label="团队视图">
      {tabs.map(tab => <button key={tab.id} type="button" aria-pressed={view === tab.id} onClick={() => select(tab.id)}>
        {tab.label}<span>{tab.count}</span>
      </button>)}
    </div>}
    {view === 'messages' ? <MailList messages={mail} /> : view === 'tasks' ? <TaskList tasks={tasks} /> :
      <div className="agent-members" key={view}>
        {members.map(a => {
          const mentioned = a.task?.match(/\btask-\d+\b/)?.[0]
          const task = tasks.find(t => t.owner === a.id && t.status === 'in_progress')
            ?? tasks.find(t => t.owner === a.id && t.status === 'pending')
            ?? tasks.find(t => t.id === mentioned && (!t.owner || t.owner === a.id))
          return <Member key={a.id} agent={a} subject={task?.subject} />
        })}
      </div>}
  </details>
})

type Props = {
  sessionId:string
  transcriptId:string
  cwd:string
  showThinking: boolean
  expandTools: boolean
  messages: Message[]
  tools?: Record<string, Result>
  agents?: CodingAgent[]
  team?: TeamState
  waiting?: string
  partial?: Message
  busy: boolean
}

// Keep the first paint of a long transcript bounded. Start at a user turn
// so a tool response is always shown with the call that produced it.
function previousPage(messages: Message[], end: number) {
  let start = Math.max(0, end - 80)
  while (start > 0 && messages[start].role !== 'user' && messages[start].role !== 'bashExecution') start--
  return start
}

export function Chat({ sessionId, transcriptId, cwd, messages, tools, agents, team, partial, busy, waiting, showThinking, expandTools }: Props) {
  const scroller = useRef<HTMLDivElement>(null)
  const key = readingKey(cwd,sessionId)
  const [saved] = useState(()=>readPosition(key,messages))
  const pinned = useRef(true)
  const [away, setAway] = useState(false)
  const [start, setStart] = useState(() => saved?.start ?? previousPage(messages, messages.length))
  const distanceFromBottom = useRef<number | undefined>(undefined)
  const visible = useMemo(() => messages.slice(start), [messages, start])
  const { results, pending } = useMemo(() => {
    // Some providers reuse call IDs in a later turn. Keep the result with
    // the exact invocation it followed, even after resuming from disk.
    const results = new Map<Call, Result>()
    const pending = new Map<string, Call>()
    for (const m of visible) {
      if (m.role === 'user') pending.clear()
      for (const call of m.calls ?? []) pending.set(call.id, call)
      if (m.result) {
        const call = pending.get(m.result.id)
        if (call) results.set(call, m.result)
        pending.delete(m.result.id)
      }
    }
    return { results, pending }
  }, [visible])
  const last = messages.at(-1)
  function showEarlier() {
    const el = scroller.current!
    distanceFromBottom.current = el.scrollHeight - el.scrollTop
    setStart(previousPage(messages, start))
  }
  useLayoutEffect(() => {
    const el = scroller.current!
    if (distanceFromBottom.current !== undefined) {
      el.scrollTop = el.scrollHeight - distanceFromBottom.current
      distanceFromBottom.current = undefined
    }
  }, [start])
  const current = useRef({start,messages})
  useLayoutEffect(()=>{ current.current = {start,messages} },[start,messages])
  useLayoutEffect(()=>{
    const el = scroller.current!
    if (saved?.anchor !== undefined && Number.isInteger(saved.anchor) && Number.isFinite(saved.offset)) {
      const anchor = el.querySelector<HTMLElement>('[data-message-index="'+saved.anchor+'"]')
      if (anchor) {
        pinned.current = false
        el.scrollTop += anchor.getBoundingClientRect().top-el.getBoundingClientRect().top-saved.offset!
        setAway(true)
      }
    }
    const save = ()=>savePosition(key,el,current.current.start,current.current.messages,pinned.current)
    window.addEventListener('pagehide',save)
    return ()=>{ save(); window.removeEventListener('pagehide',save) }
  },[key,saved])
  useLayoutEffect(() => {
    const el = scroller.current!
    if (pinned.current) el.scrollTop = el.scrollHeight
  }, [last, partial, tools, agents, team, busy])
  useLayoutEffect(() => {
    const el = scroller.current!
    const observer = new ResizeObserver(() => {
      if (pinned.current) el.scrollTop = el.scrollHeight
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  const rows = partial ? [...visible, partial] : visible
  return <div className="chat-wrap">
    <div ref={scroller} className="scroller" onScroll={e => {
      const el = e.currentTarget
      pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
      setAway(!pinned.current)
    }}>
      <div className="transcript">
        {start > 0 && <button className="earlier" onClick={showEarlier}>加载更早的消息</button>}
        {rows.map((m, i) => {
          if (m.role === 'tool') return null
          if (m.role === 'bashExecution') return <BashMessage index={start+i} key={start + i} row={m} running={m === partial} waiting={!!waiting} />
          if (m.role === 'compactionSummary' || m.role === 'branchSummary') return <details data-message-index={start+i} key={start + i} className="context-summary">
            <summary>{m.role === 'branchSummary' ? '分支摘要' : '上下文压缩摘要'}
              {!!m.before && <span>压缩前 {m.before.toLocaleString()} tokens{m.after ? ' · 压缩后约 ' + m.after.toLocaleString() : ''}</span>}
            </summary>
            {m.text && <Body text={m.text} />}
          </details>
          if (m.role === 'user') return <div data-message-index={start+i} key={start + i} className={css.userRow}>
            <div className={css.userStack}>
              <UserMessageBubble>
                {m.text || (!m.images?.length && '[非文本消息]')}
                {!!m.images?.length && <div className="message-images">
                  {m.images.map((img,index)=><MessageImage key={index} name={img.name || '图片 '+(index+1)}
                    sessionId={sessionId} transcriptId={transcriptId} row={start+i} index={index} />)}
                </div>}
                {m.attached && <details className="attached-content">
                  <summary>附件内容</summary><pre>{m.attached.trim()}</pre>
                </details>}
              </UserMessageBubble>
              {m.text && <CopyButton text={m.text} />}
            </div>
          </div>
          return <div data-message-index={start+i} key={start + i} className="assistant">
            {showThinking && m.thinking && <Thinking active={m === partial && !m.text}>{m.thinking}</Thinking>}
            {m.text && <Body text={m.text} />}
            {m.calls && <ToolCalls calls={m.calls} pending={pending} results={results}
              tools={tools} waiting={waiting} busy={busy} expandTools={expandTools} />}
            {m.aborted ? <span className="muted">已停止</span> : m.error && <div className="error">{m.error}</div>}
            {m.text && m !== partial && <div className="actions">
              <CopyButton text={m.text} />{m.tokens ? <span>{m.tokens.toLocaleString()} tokens</span> : null}
            </div>}
          </div>
        })}
        <AgentProgress agents={agents} team={team} />
        {busy && !waiting && <div role="status" aria-label="生成中" className="typing"><i /><i /><i /></div>}
      </div>
    </div>
    {away && <button className="icon latest" aria-label="滚动到最新" onClick={() => {
      const el = scroller.current!
      el.scrollTop = el.scrollHeight
    }}><ArrowDown size={17} /></button>}
  </div>
}
