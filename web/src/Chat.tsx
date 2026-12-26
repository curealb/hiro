import { memo, useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowDown, Brain, Check, Copy } from 'lucide-react'
import type { Call, CodingAgent, Message, Result, TeamState } from './api'
import { DisclosureRow } from './harness/DisclosureRow'
import { ToolRow } from './harness/ToolRow'
import { UserMessageBubble } from './harness/UserMessageBubble'
import css from './harness/MessageItem.module.css'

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

const agentStatus = {running:'运行中',completed:'已完成',partial:'部分完成',cancelled:'已取消',failed:'失败'}
const taskStatus = {pending:'待领取',in_progress:'进行中',completed:'已完成'}
const messageTime = new Intl.DateTimeFormat('zh-CN', {timeStyle:'medium',hour12:false})
function recipient(id: string) {
  return id === 'parent' ? '主代理' : id === '*' ? '全体成员' : id
}

function TeamActivity({team}: {team: TeamState}) {
  const messages = team.messages ?? []
  const tasks = team.tasks ?? []
  const done = new Set(tasks.filter(t => t.status === 'completed').map(t => t.id))
  return <>
    {!!messages.length && <details className="team-section" open>
      <summary>团队消息 · {messages.length}{!!team.unread && <span className="team-unread">主代理未读 {team.unread}</span>}</summary>
      <ol className="team-list" aria-label="团队消息，最新在前">
        {messages.toReversed().map(m => <li key={m.id}>
          <div className="team-label">
            <strong>{recipient(m.from)} → {recipient(m.to)}</strong>
            <span className={m.read ? '' : 'team-unread'}>{m.read ? '已读' : '未读'}</span>
            <time title={new Date(m.at).toLocaleString()}>{messageTime.format(m.at)}</time>
          </div>
          <div className="team-text">{m.text}</div>
        </li>)}
      </ol>
    </details>}
    {!!tasks.length && <details className="team-section" open>
      <summary>共享任务 · 已完成 {done.size} / {tasks.length}</summary>
      <ul className="team-list" aria-label="共享任务">
        {tasks.map(t => {
          const blockers = t.dependsOn?.filter(id => !done.has(id))
          const status = blockers?.length ? '等待依赖' : t.status === 'pending' && t.owner ? '待开始' : taskStatus[t.status]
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
    </details>}
  </>
}

function Member({agent: a}: {agent: CodingAgent}) {
  const [open,setOpen] = useState(false)
  return <details onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>
      <span data-status={a.status}>{agentStatus[a.status]}</span>
      <strong>{a.id}</strong> · {a.role} · {a.turns || 0} 轮{a.tool && ' · ' + a.tool}
      {!!a.unread && <span className="team-unread">未读 {a.unread}</span>}
      <span className="agent-task">{a.task}</span>
    </summary>
    <div className="agent-detail">
      {a.parentId && <div>由 {recipient(a.parentId)} 委派{a.depth && ' · 第 ' + a.depth + ' 层'}</div>}
      <div className="muted">{a.model}</div>
      {a.error && <div className="error">{a.error}</div>}
      {open && a.result && <Body text={a.result} />}
    </div>
  </details>
}

export const AgentProgress = memo(function AgentProgress({agents = [], team}: {agents?: CodingAgent[]; team?: TeamState}) {
  if (!agents.length && !team?.messages?.length && !team?.tasks?.length) return null
  return <details className="coding-agents" open={agents.some(a => a.status === 'running')}>
    <summary aria-live="polite">{agents.length ? '子代理 · ' + agents.length : '团队协作'}
      {Object.entries(agentStatus).map(([status,label]) => {
        const count = agents.filter(a => a.status === status).length
        return count > 0 && <span key={status} data-status={status}>{count} {label}</span>
      })}
      {!!team?.messages?.length && <span>{team.messages.length} 条消息</span>}
      {!!team?.tasks?.length && <span>{team.tasks.length} 项任务</span>}
    </summary>
    {team && <TeamActivity team={team} />}
    {!!agents.length && <div className="agent-members">{agents.map(a => <Member key={a.id} agent={a} />)}</div>}
  </details>
})

type Props = {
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
  while (start > 0 && messages[start].role !== 'user') start--
  return start
}

export function Chat({ messages, tools, agents, team, partial, busy, waiting, showThinking, expandTools }: Props) {
  const scroller = useRef<HTMLDivElement>(null)
  const pinned = useRef(true)
  const [away, setAway] = useState(false)
  const [start, setStart] = useState(() => previousPage(messages, messages.length))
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
  useLayoutEffect(() => {
    if (last?.role === 'user') pinned.current = true
  }, [last])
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
          if (m.role === 'user') return <div key={start + i} className={css.userRow}>
            <div className={css.userStack}>
              <UserMessageBubble>
                {m.text || '[非文本消息]'}
                {m.attached && <details className="attached-content">
                  <summary>附件内容</summary><pre>{m.attached.trim()}</pre>
                </details>}
              </UserMessageBubble>
              {m.text && <CopyButton text={m.text} />}
            </div>
          </div>
          return <div key={start + i} className="assistant">
            {showThinking && m.thinking && <Thinking active={m === partial && !m.text}>{m.thinking}</Thinking>}
            {m.text && <Body text={m.text} />}
            {m.calls?.map(call => {
              const active = pending.get(call.id) === call
              return <ToolRow key={call.id + String(expandTools)} initialOpen={expandTools} call={call} result={active ? tools?.[call.id] : results.get(call)}
                busy={active && busy} waiting={active && call.id === waiting} />
            })}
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
