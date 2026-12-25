import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  FolderOpen, Menu, MessageSquare, Moon, PanelLeftClose, PanelLeftOpen,
  Search, SquarePen, Sun, X,
} from 'lucide-react'
import { useHiro } from './api'
import { Chat } from './Chat'
import { ApprovalCard } from './harness/ApprovalCard'
import { InputBar } from './harness/InputBar'
import layout from './harness/AppFrame.module.css'
import sidebar from './harness/SidebarRoot.module.css'
import hero from './harness/HeroShell.module.css'
import './harness/base.css'
import './harness/design-platform.css'
import './harness/gradient-shadow-text.css'
import './harness/scrollbar.css'
import './style.css'

function useNarrow() {
  const [narrow, setNarrow] = useState(innerWidth <= 760)
  useEffect(() => {
    const breakpoint = matchMedia('(max-width: 760px)')
    const sync = () => setNarrow(breakpoint.matches)
    breakpoint.addEventListener('change', sync)
    return () => breakpoint.removeEventListener('change', sync)
  }, [])
  return narrow
}

function dateLabel(time: number) {
  const date = new Date(time)
  return date.toDateString() === new Date().toDateString()
    ? date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
    : date.toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' })
}

function App() {
  const { state, models, sessions, post, error, connected, invalid } = useHiro()
  const [dark, setDark] = useState(() => (localStorage.getItem('hiro-theme') ?? (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')) === 'dark')
  const narrow = useNarrow()
  const [show, setShow] = useState(!narrow)
  const [query, setQuery] = useState('')
  const [dismissed, setDismissed] = useState('')
  const alert = error || state?.error || state?.notice || ''
  useEffect(() => setDismissed(''), [alert, state?.busy])
  useEffect(() => setShow(!narrow), [narrow])
  useEffect(() => {
    document.body.toggleAttribute('data-ds-dark-theme', dark)
    document.body.style.colorScheme = dark ? 'dark' : 'light'
  }, [dark])
  const locked = !connected || !!state?.busy || !!state?.dialog
  function choose(id?: string) {
    if (locked) return
    if (id !== state?.sessionId) void post(id ? 'sessions/' + encodeURIComponent(id) + '/activate' : 'sessions')
    setQuery('')
    if (narrow) setShow(false)
  }

  useEffect(() => {
    function keydown(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || event.repeat) return
      if (event.key === 'Escape') {
        if (narrow && show) setShow(false)
        else if (state?.dialog) void post('ui-response', { id: state.dialog.id, cancelled: true })
        else if (connected && state?.busy === 'prompt') void post('abort')
      }
      if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === 'o') {
        event.preventDefault()
        choose()
      }
    }
    window.addEventListener('keydown', keydown)
    return () => window.removeEventListener('keydown', keydown)
  })
  if (invalid || !state) return <div className="landing">
    {invalid ? <><h2>打开 hiro</h2><p>请使用 <code>hiro web</code> 在终端中显示的完整链接。</p></> : <p>正在连接 hiro…</p>}
  </div>

  const project = state.cwd.split(/[\\/]/).filter(Boolean).pop() || state.cwd
  const blank = !state.messages.length && !state.partial && state.busy !== 'prompt'
  const items = sessions.filter(s => s.name.toLowerCase().includes(query.trim().toLowerCase()))
  const pendingCall = state.dialog?.callId
    ? state.messages.findLast(m => m.calls?.some(call => call.id === state.dialog?.callId))?.calls?.find(call => call.id === state.dialog?.callId)
    : undefined
  const name = state.name || state.messages.find(m => m.role === 'user')?.text || '新会话'
  return <div className={layout.frame} data-sidebar={show}>
    {show && <aside className={layout.sidebarCol}>
      <div className={sidebar.root}>
        <div className={sidebar.logoRow}>
          <div className={sidebar.brandIdentity}>
            <img src="/hiro.png" width={24} height={26} alt="" /><span className={sidebar.brandName}>hiro</span>
          </div>
          <button className="icon" title="收起侧栏" aria-label="收起侧栏" onClick={() => setShow(false)}>{narrow ? <X /> : <PanelLeftClose />}</button>
        </div>
        <div className={sidebar.newSessionRow}>
          <button className={sidebar.newSession} onClick={() => choose()} disabled={locked} title="Ctrl / ⌘ + Shift + O">
            <SquarePen size={16} />新建会话
          </button>
        </div>
        <label className="search">
          <Search size={16} /><input placeholder="搜索会话" aria-label="搜索会话" value={query} onChange={e => setQuery(e.target.value)} />
          {query && <button className="icon" aria-label="清除搜索" onClick={() => setQuery('')}><X size={14} /></button>}
        </label>
        <div className="section-label">最近会话</div>
        <nav aria-label="会话历史">
          {items.map(s => <button className="session" key={s.id} title={s.name}
            aria-current={s.id === state.sessionId ? 'page' : undefined} disabled={locked} onClick={() => choose(s.id)}>
            <MessageSquare size={15} /><span>{s.name || '未命名会话'}</span>
            <time>{dateLabel(s.modified)}</time>
          </button>)}
          {!items.length && <div className="empty">{query.trim() ? '未找到匹配的会话' : '暂无历史会话'}</div>}
        </nav>
        <footer>
          <span className="connection" data-online={connected}>{connected ? '已连接' : '正在重连'}</span>
          <button className="icon" aria-label={dark ? '浅色模式' : '深色模式'} title={dark ? '浅色模式' : '深色模式'}
            onClick={() => { localStorage.setItem('hiro-theme', dark ? 'light' : 'dark'); setDark(!dark) }}>
            {dark ? <Sun /> : <Moon />}
          </button>
        </footer>
      </div>
    </aside>}
    {show && narrow && <button aria-label="关闭侧栏" className="mask" onClick={() => setShow(false)} />}
    <main className={layout.centerCol} inert={narrow && show}>
      <header data-blank={blank}>
        {!show && <button className="icon" aria-label="展开侧栏" onClick={() => setShow(true)}>{narrow ? <Menu /> : <PanelLeftOpen />}</button>}
        {!blank && <><span className="workspace-title" title={state.cwd}><FolderOpen size={15} />{project}</span>
          <span className="slash">/</span><strong>{name}</strong></>}
        {!show && <button className="icon new" title="新建会话" aria-label="新建会话" onClick={() => choose()} disabled={locked}><SquarePen /></button>}
      </header>
      <section className={blank ? 'conversation blank' : 'conversation'}>
        {!blank && <Chat key={state.sessionId} messages={state.messages} partial={state.partial} tools={state.tools} waiting={state.dialog?.callId} busy={state.busy === 'prompt'} />}
        <div className="composer">
          {blank && <div className="workspace-row">
            <div className={hero.workspace} title={state.cwd}>
              <FolderOpen className={hero.folder} size={16} /><span className={hero.workspaceLabel}>{project}</span>
            </div>
          </div>}
          {!connected && <div className="notice" role="status">连接已断开，正在重连…</div>}
          {alert && alert !== dismissed && <div className="notice" role="alert">
            <span className={error || state.error ? 'error' : ''}>{alert}</span>
            <button className="icon" aria-label="关闭提示" onClick={() => setDismissed(alert)}><X /></button>
          </div>}
          {!alert && models?.length === 0 && <div className="notice">暂无可用模型。请在终端运行 hiro login 或配置模型密钥，然后重启 hiro web。</div>}
          {state.dialog && <ApprovalCard dialog={state.dialog} call={pendingCall} post={post} connected={connected} />}
          <InputBar key={state.sessionId} hero={blank} model={state.model} models={models ?? []}
            busy={state.busy} connected={connected} post={post} blocked={!!state.dialog} />
        </div>
      </section>
    </main>
  </div>
}

createRoot(document.getElementById('root')!).render(<App />)
