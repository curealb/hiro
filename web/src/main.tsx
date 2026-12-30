import { useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  Blocks, Clock3, FolderOpen, Menu, Moon, PanelLeftClose, PanelLeftOpen,
  Settings, SquarePen, Sun, X,
} from 'lucide-react'
import { useHiro } from './api'
import { usePreferences, SettingsPanel } from './Settings'
import { ModePicker } from './Controls'
import { Branches, BranchProgress, HistoryPanel } from './Branches'
import { Chat } from './Chat'
import { CompactProgress } from './Context'
import { Output } from './Output'
import { ApprovalCard } from './harness/ApprovalCard'
import { TasksPanel } from './Tasks'
import type { View } from './Suggestions'
import { More, SessionInfo, Shortcuts } from './More'
import { Changelog, ProjectTrust } from './Project'
import { Reports } from './Reports'
import { PluginsPanel } from './Plugins'
import { Panel } from './Panel'
import { InputBar, type DraftActions } from './harness/InputBar'
import layout from './harness/AppFrame.module.css'
import sidebar from './harness/SidebarRoot.module.css'
import { Workspaces, WorkspaceDialog, WorkspacePicker, projectName, type EditWorkspace } from './Workspaces'
import './harness/base.css'
import './harness/design-platform.css'
import './harness/gradient-shadow-text.css'
import './harness/scrollbar.css'
import './style.css'
import './panels.css'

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

function App() {
  const { state, models, sessions, post, error, connected, invalid } = useHiro()
  const preferences = usePreferences(models)
  const { dark, prefs, update } = preferences
  const [panel, setPanel] = useState<View>()
  const [command,setCommand] = useState<{transcriptId:string; argument:string}>()
  useEffect(() => {
    if (command && command.transcriptId !== state?.transcriptId) {
      setCommand(undefined)
      setPanel(current => current === 'bug' || current === 'share' ? undefined : current)
    }
  }, [command,state?.transcriptId])
  const [copyNotice,setCopyNotice] = useState('')
  useEffect(() => {
    if (!copyNotice) return
    const timer = setTimeout(()=>setCopyNotice(''),2500)
    return () => clearTimeout(timer)
  },[copyNotice])
  async function open(view:View, args = '') {
    if (view === 'copy') {
      const text = state?.messages.findLast(m=>m.role === 'assistant' && m.text)?.text
      if (!text) return setCopyNotice('没有可复制的回复')
      try {
        await navigator.clipboard.writeText(text)
        setCopyNotice('已复制最后一条回复')
      } catch {
        setCopyNotice('无法访问剪贴板，请手动复制回复')
      }
      return
    }
    if (state) setCommand({transcriptId:state.transcriptId, argument:args})
    setPanel(view)
  }
  const editor = useRef<DraftActions>(null)
  const analysisDialog = state?.busy === 'analysis' && panel === 'plugins' && state.dialog
  const branchPanel = panel === 'tree' || panel === 'fork' || panel === 'clone'
  // A refreshed frame for the same pending approval must not dismiss
  // settings that the user deliberately opened during the run.
  const approvalId = state?.dialog?.id
  useEffect(() => {
    if (approvalId && !analysisDialog && !branchPanel) setPanel(undefined)
  }, [state?.sessionId, approvalId, analysisDialog, branchPanel])
  const narrow = useNarrow()
  const [show, setShow] = useState(!narrow)
  const [editing, setEditing] = useState<EditWorkspace>()
  const [dismissed, setDismissed] = useState('')
  const alert = error || state?.error || state?.notice || ''
  useEffect(() => setDismissed(''), [alert, state?.busy, state?.pluginRevision])
  useEffect(() => setShow(!narrow), [narrow])
  const locked = !connected || !!state?.busy || !!state?.dialog
  function onChoose() {
    if (narrow) setShow(false)
  }
  function choose() {
    if (!locked) void post('sessions').then(ok => { if (ok) onChoose() })
  }
  useEffect(() => {
    function keydown(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || event.repeat || document.querySelector('dialog[open], :popover-open')) return
      if ((event.ctrlKey || event.metaKey) && event.key === ',') {
        event.preventDefault()
        setPanel('settings')
      }
      if (event.ctrlKey && !event.altKey && !event.metaKey && event.key.toLowerCase() === 'p' &&
          event.target instanceof Element && event.target.closest('[data-composer-input]')) {
        event.preventDefault()
        if (!locked) void post('model/cycle',{direction:event.shiftKey ? 'backward' : 'forward'})
      }
      if (event.key === 'Escape') {
        if (narrow && show) setShow(false)
        else if (state?.dialog) void post('ui-response', { id: state.dialog.id, cancelled: true })
        else if (connected && state?.compaction) {
          if (!state.compaction.cancelling) void post('compact/abort', {id: state.compaction.id})
        }
        else if (connected && (state?.busy === 'prompt' || state?.busy === 'branchSummary' || state?.busy === 'bash') && state.runId) void post('abort', {runId:state.runId})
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
    {invalid ? <><h2>打开 hiro</h2><p>请打开 <code>hiro web</code> 在终端中显示的完整链接。<br />
      使用固定端口时，验证一次后就可以直接打开此地址。</p></> : <p>正在连接 hiro…</p>}
  </div>

  const workspaceProps = {state, post, locked, onChoose, edit: setEditing}
  const project = projectName(state.workspaces.find(w => w.path === state.cwd) ?? {path: state.cwd})
  const blank = !state.messages.length && !state.partial && state.busy !== 'prompt'
  const modePicker = <ModePicker mode={state.mode} locked={locked} post={post} />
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
        <div className="sidebar-links">
          <button onClick={() => setPanel('plugins')}><Blocks />插件</button>
          <button onClick={() => setPanel('tasks')}><Clock3 />自动化任务</button>
          <More open={open} />
        </div>
        <Workspaces {...workspaceProps} sessions={sessions} />
        <footer>
          <button className="open-settings" title="Ctrl / ⌘ + ," onClick={() => setPanel('settings')}>
            <Settings size={17} />设置
          </button>
          <span className="connection" data-online={connected}>{connected ? '已连接' : '正在重连'}</span>
          <button className="icon" aria-label={dark ? '浅色模式' : '深色模式'} title={dark ? '浅色模式' : '深色模式'}
            onClick={() => update({theme: dark ? 'light' : 'dark'})}>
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
          <span className="slash">/</span><button className="session-title" title="会话详情" onClick={() => setPanel('info')}><strong>{name}</strong></button>{modePicker}</>}
        {!show && <button className="icon new" title="新建会话" aria-label="新建会话" onClick={() => choose()} disabled={locked}><SquarePen /></button>}
      </header>
      <section className={blank ? 'conversation blank' : 'conversation'}>
        {!blank && <Chat key={state.transcriptId} sessionId={state.sessionId} transcriptId={state.transcriptId} cwd={state.cwd} messages={state.messages} showThinking={prefs.thinking} expandTools={prefs.expandTools} partial={state.partial} tools={state.tools} agents={state.codingAgents} team={state.codingTeam} waiting={state.dialog?.callId} busy={state.busy === 'prompt' && !state.compaction} />}
        <div className="composer">
          {blank && <div className="workspace-row">
            <WorkspacePicker {...workspaceProps} />{modePicker}
          </div>}
          {!connected && <Output kind="warning" text="连接已断开，正在重连…" />}
          {copyNotice && <Output text={copyNotice} close={()=>setCopyNotice('')} />}
          {state.compaction && <CompactProgress progress={state.compaction} post={post} connected={connected} />}
          {!branchPanel && <BranchProgress state={state} />}
          {alert && alert !== dismissed && <Output key={alert} text={alert} command={error ? undefined : state.command}
            kind={error || state.error ? 'error' : state.noticeKind} close={() => setDismissed(alert)} />}
          {!alert && models?.length === 0 && <Output text="暂无可用模型。请在「设置 → 账号」中登录或配置 API Key。" />}
          {state.dialog && !analysisDialog && <ApprovalCard dialog={state.dialog} call={pendingCall} post={post} connected={connected} />}
          <InputBar ref={editor} sessions={sessions.filter(s => s.id !== state.sessionId)} settings={state.settings} open={open} pluginRevision={state.pluginRevision} mode={state.mode} permission={state.permission} pendingPermission={state.pendingPermission} key={state.sessionId} hero={blank} input={prefs} model={state.model} models={preferences.visibleModels} hasModels={!!models?.length}
            sessionId={state.sessionId} transcriptId={state.transcriptId} runId={state.runId} queued={state.queued} busy={state.busy} connected={connected} post={post} blocked={!!state.dialog} />
        </div>
      </section>
    </main>
    {branchPanel && <Branches view={panel} state={state} locked={locked} onChoose={onChoose}
      close={() => setPanel(undefined)} insert={text => editor.current?.insertDraft(text)} />}
    {panel === 'resume' && <HistoryPanel state={state} post={post} onChoose={onChoose} locked={locked} close={() => setPanel(undefined)} />}
    {panel === 'trust' && <ProjectTrust key={state.sessionId} session={state.sessionId} locked={locked} close={()=>setPanel(undefined)} />}
    {panel === 'changelog' && <Changelog close={()=>setPanel(undefined)} />}
    {(panel === 'share' || panel === 'bug') && command?.transcriptId === state.transcriptId &&
      <Reports key={panel} view={panel} state={state} locked={locked}
        hint={command.argument} close={()=>{setPanel(undefined);setCommand(undefined)}} />}
    {panel === 'tasks' && <TasksPanel state={state} models={models ?? []} hidden={preferences.hidden} post={post} locked={locked} onChoose={onChoose} close={() => setPanel(undefined)} />}
    {panel === 'shortcuts' && <Shortcuts close={() => setPanel(undefined)} input={prefs} />}
    {panel === 'info' && <SessionInfo key={state.sessionId} state={state} name={name} post={post} locked={locked} close={() => setPanel(undefined)} />}
    {(panel === 'plugins' || panel === 'rewind') && <PluginsPanel coding={panel === 'rewind'} state={state} models={preferences.visibleModels} post={post} locked={locked} onChoose={onChoose}
      close={() => setPanel(undefined)} insert={name => {
        setPanel(undefined)
        onChoose()
        editor.current?.insertCommand(name)
      }} />}
    {(panel === 'settings' || panel === 'model' || panel === 'login' || panel === 'compaction') &&
      <SettingsPanel initialTab={{settings:'通用',model:'模型',login:'账号',compaction:'上下文'}[panel]} providerQuery={panel === 'login' ? command?.argument : undefined} {...preferences} state={state} post={post} locked={locked} models={models ?? []}
      error={error || state.error || ''} close={() => setPanel(undefined)} />}
    {editing && <WorkspaceDialog change={editing} close={() => setEditing(undefined)} post={post} locked={locked} onChoose={onChoose} />}
    {analysisDialog && <Panel title="分析会话" className="analysis-dialog"
      close={() => post('ui-response', {id: analysisDialog.id, cancelled: true})}>
      <ApprovalCard dialog={analysisDialog} post={post} connected={connected} />
      {error && <div role="alert" className="error plugin-note">{error}</div>}
    </Panel>}
  </div>
}

createRoot(document.getElementById('root')!).render(<App />)
