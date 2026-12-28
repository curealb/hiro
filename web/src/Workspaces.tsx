import { useEffect, useState } from 'react'
import {
  Archive, ArrowUp, Check, ChevronDown, Ellipsis, Folder, FolderClosed, FolderOpen,
  FolderPlus, House, Pencil, Search, SlidersHorizontal, SquarePen, Trash2, X,
} from 'lucide-react'
import { request, type Frame, type Post, type Summary, type Workspace } from './api'
import { HistoryPanel, useHistoryActions } from './Branches'
import { Panel, Popup } from './Panel'
import hero from './harness/HeroShell.module.css'

export function projectName(w: Workspace) {
  return w.name || w.path.split(/[\\/]/).filter(Boolean).pop() || w.path
}

function dateLabel(time: number) {
  const date = new Date(time)
  return date.toDateString() === new Date().toDateString()
    ? date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
    : date.toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' })
}

export type EditWorkspace = { action: 'add' | 'rename' | 'remove'; item: Workspace; sessionId?: string }
type Props = {
  state: Frame; locked: boolean; post: Post; onChoose: () => void
  edit: (value: EditWorkspace) => void
}

export function WorkspacePicker({state, locked, post, edit, onChoose}: Props) {
  const current = state.workspaces.find(w => w.path === state.cwd) ?? {path: state.cwd}
  return <Popup className={hero.workspace + ' workspace-picker'} label="切换工作区" title={state.cwd} disabled={locked}
    trigger={<><FolderOpen className={hero.folder} size={16} /><span className={hero.workspaceLabel}>{projectName(current)}</span><ChevronDown size={13} /></>}>
    <div className="popup-label">新会话工作区</div>
    {state.workspaces.map(w => <button key={w.path} title={w.path} onClick={() => {
      if (w.path !== state.cwd) void post('workspaces', { action: 'activate', path: w.path }).then(ok => { if (ok) onChoose() })
    }}>
      <Folder size={16} /><span>{projectName(w)}</span>{w.path === state.cwd && <Check size={15} />}
    </button>)}
    <hr />
    <button onClick={() => edit({action: 'add', item: {path: state.cwd}})}><FolderPlus size={16} />添加工作区</button>
  </Popup>
}

export function Workspaces(props: Props & { sessions: Summary[] }) {
  const {state, locked, edit} = props
  const [archived,setArchived] = useState(false)
  const actions = useHistoryActions(state,locked)
  const [search, setSearch] = useState(false)
  const [query, setQuery] = useState('')
  const [sort, setSort] = useState(() => localStorage.getItem('hiro-workspace-sort') || 'recent')
  const add = () => edit({action: 'add', item: {path: state.cwd}})
  function stopSearch() { setSearch(false); setQuery('') }
  const sortOptions = [['recent', '最近更新'], ['oldest', '最早更新'], ['name', '会话名称']]
  const group = { ...props, actions, sort, query: query.trim().toLowerCase(), onChoose: () => { stopSearch(); props.onChoose() } }
  return <>
    <div className="workspace-heading">
      <span>工作区</span>
      <button className="icon" aria-label="搜索会话" title="搜索会话" onClick={() => search ? stopSearch() : setSearch(true)}>
        <Search />
      </button>
      <Popup label="会话排序" align="right" trigger={<SlidersHorizontal />}>
        <div className="popup-label">会话排序</div>
        {sortOptions.map(([value, label]) => <button key={value} onClick={() => {
          setSort(value); localStorage.setItem('hiro-workspace-sort', value)
        }}><span>{label}</span>{value === sort && <Check size={15} />}</button>)}
      </Popup>
      <button className="icon" aria-label="添加工作区" title="添加工作区" disabled={locked} onClick={add}><FolderPlus /></button>
    </div>
    {search && <div className="search">
      <Search size={16} /><input autoFocus placeholder="搜索工作区或会话" aria-label="搜索会话" value={query} onChange={e => setQuery(e.target.value)}
        onKeyDown={e => { if (e.key === 'Escape') { e.preventDefault(); stopSearch() } }} />
      <button className="icon" aria-label="关闭搜索" onClick={stopSearch}><X size={14} /></button>
    </div>}
    <nav aria-label="会话历史">
      {state.workspaces.map(w => <WorkspaceGroup key={w.path} {...group} workspace={w} />)}
      <WorkspaceGroup {...group} />
      <button className="workspace-name archive-link" onClick={()=>setArchived(true)}><Archive size={16}/>已归档</button>
    </nav>
    {archived && <HistoryPanel archived state={state} post={props.post} locked={locked} close={()=>setArchived(false)} onChoose={props.onChoose}/>}
    {(actions.confirmation || actions.error) && <Panel title={actions.confirmation?'删除会话':'会话操作'} close={actions.cancel} className="branch-panel">
      <div className="panel-form">
        {actions.confirmation}
        {actions.error && <div role="alert" className="error">{actions.error}</div>}
      </div>
    </Panel>}
  </>
}

function WorkspaceGroup({ workspace, actions, state, locked, sessions, post, edit, query, sort, onChoose }: Props & {
  actions: ReturnType<typeof useHistoryActions>
  workspace?: Workspace; sessions: Summary[]; query: string; sort: string
}) {
  const path = workspace?.path
  const active = path === state.cwd
  const name = workspace ? projectName(workspace) : '未分组'
  const [expanded, setExpanded] = useState(active)
  const [other, setOther] = useState<Summary[]>()
  const [error, setError] = useState('')
  const open = expanded || (!!query && !!workspace)
  const paths = state.workspaces.map(w => w.path).join('\n')
  useEffect(() => { if (active) setExpanded(true) }, [active, state.sessionId])
  useEffect(() => {
    if (active || !open) return
    const controller = new AbortController()
    setError('')
    setOther(undefined)
    const url = path ? 'workspace=' + encodeURIComponent(path) : 'ungrouped=true'
    request('sessions?' + url, controller.signal).then(r => r.json()).then(data => {
      if (!controller.signal.aborted) setOther(data)
    }).catch(err => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [open, path, paths, active, state.sessionId, state.historyRevision])
  const items = active ? sessions : other
  const rows = items?.filter(s => s.name.toLowerCase().includes(query) || name.toLowerCase().includes(query))
  if (rows && sort === 'name') rows.sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'))
  if (rows && sort === 'oldest') rows.sort((a, b) => a.modified - b.modified)
  const FolderIcon = !workspace ? FolderClosed : open ? FolderOpen : Folder
  async function choose(session?: Summary) {
    if (locked) return
    if (!workspace && session) {
      edit({ action: 'add', item: { path: session.cwd }, sessionId: session.id })
      return
    }
    if (session?.id === state.sessionId || await post('workspaces', { action: 'activate', path, sessionId: session?.id })) onChoose()
  }
  return <div className="workspace-group" data-active={active}>
    <div className="workspace-head">
      <button className="workspace-name" aria-expanded={open} title={path ?? '其他目录的会话'} onClick={() => setExpanded(!expanded)}>
        <FolderIcon size={16} /><span>{name}</span>
      </button>
      {workspace && <div className="workspace-actions">
        <button className="icon" title="在此工作区新建会话" aria-label={'在 ' + name + ' 新建会话'} disabled={locked} onClick={() => void choose()}><SquarePen size={15} /></button>
        <Popup label={name + ' 的工作区菜单'} align="right" disabled={locked} trigger={<Ellipsis />}>
          <button onClick={() => void choose()}><SquarePen size={15} />在此新建会话</button>
          <button onClick={() => edit({action: 'rename', item: workspace})}><Pencil size={15} />重命名工作区</button>
          <button disabled={active} title={active ? '请先切换到其他工作区' : undefined}
            onClick={() => edit({action: 'remove', item: workspace})}><Trash2 size={15} />移除工作区</button>
        </Popup>
      </div>}
    </div>
    {open && <div className="workspace-sessions">
      {active && !query && !items?.some(s => s.id === state.sessionId) &&
        <button className="session" aria-current="page" onClick={onChoose}><span>{state.name || state.messages.find(m => m.role === 'user')?.text || '新会话'}</span></button>}
      {rows?.map(s => <div className="session-row" key={s.cwd+s.id}>
        <button className="session" title={workspace ? s.name : s.cwd + '\n' + s.name}
          aria-current={s.id === state.sessionId ? 'page' : undefined} disabled={locked} onClick={() => void choose(s)}>
          <span>{s.name || '未命名会话'}</span>
          <time>{dateLabel(s.modified)}</time>
        </button>
        {workspace && <Popup label={(s.name || '未命名会话')+' 的会话菜单'} align="right" disabled={actions.disabled} trigger={<Ellipsis />}>
          <button onClick={()=>actions.change('archive',s)}><Archive size={15}/>归档会话</button>
          <button className="delete-session" onClick={()=>actions.change('delete',s)}><Trash2 size={15}/>删除会话</button>
        </Popup>}
      </div>)}
      {!active && !items && <div className="empty">{error || '正在读取…'}</div>}
      {rows?.length === 0 && (query || !active) && <div className="empty">{query ? '未找到匹配的会话' : '暂无会话'}</div>}
    </div>}
  </div>
}

type Listing = { path: string; parent: string; separator: string; entries: string[] }

export function WorkspaceDialog({ change, close, post, locked, onChoose }: {
  change: EditWorkspace; close: () => void; post: Post; locked: boolean; onChoose: () => void
}) {
  const { action, item, sessionId } = change
  const [path, setPath] = useState(item.path)
  const [dir, setDir] = useState({path:item.path})
  const [name, setName] = useState(item.name || '')
  const [hidden, setHidden] = useState(false)
  const [listing, setListing] = useState<Listing>()
  const [error, setError] = useState('')
  const browsing = action === 'add' && !sessionId
  useEffect(() => {
    if (!browsing) return
    const controller = new AbortController()
    setError('')
    setListing(undefined)
    request('directories?path=' + encodeURIComponent(dir.path), controller.signal).then(r => r.json()).then((data: Listing) => {
      if (controller.signal.aborted) return
      setListing(data)
      setPath(current => current === dir.path ? data.path : current)
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [browsing, dir])
  function browse(next: string) {
    setPath(next)
    // Reopening the same path retries a failed or temporarily offline directory.
    if (next !== listing?.path) setDir({path:next})
  }
  const entries = listing?.entries.filter(n => hidden || !n.startsWith('.'))
  const title = { add: '添加工作区', rename: '重命名工作区', remove: '移除工作区' }[action]
  return <Panel title={title} close={close}>
    <form className="panel-form" onSubmit={async e => {
      e.preventDefault()
      if (browsing && path !== listing?.path) { browse(path); return }
      if (await post('workspaces', { action, path, name, sessionId })) {
        close()
        if (action === 'add') onChoose()
      }
    }}>
      {browsing ? <>
        <div className="field">
          <label htmlFor="workspace-path">Hiro 所在机器的目录</label>
          <div className="folder-path">
            <button type="button" className="icon" aria-label="主目录" title="主目录" onClick={() => browse('~')}><House /></button>
            <button type="button" className="icon" aria-label="上一级" title="上一级" disabled={!listing || listing.path === listing.parent}
              onClick={() => browse(listing!.parent)}><ArrowUp /></button>
            <input id="workspace-path" aria-label="目录路径" value={path} onChange={e => setPath(e.target.value)} required spellCheck={false} />
          </div>
        </div>
        <div className="directory-list" key={listing?.path}>
          {listing && path !== listing.path ? <div className="empty">按 Enter 打开输入的目录</div> : <>
          {entries?.map(n => <button key={n} type="button" onClick={() => {
            const {path, separator} = listing!
            browse(path + (path.endsWith(separator) ? '' : separator) + n)
          }}><Folder size={16} /><span>{n}</span></button>)}
          {error && <div className="error" role="alert">{error}</div>}
          {!error && !entries?.length && <div className="empty">{listing ? '没有子目录，可直接添加当前目录' : '正在读取…'}</div>}
          </>}
        </div>
        <label className="check"><input type="checkbox" checked={hidden} onChange={e => setHidden(e.target.checked)} />显示隐藏目录</label>
      </> : <div className="panel-note">{path}</div>}
      {action === 'remove' ? <div>仅从侧栏移除，文件和会话历史都会保留。</div>
        : <label className="field">显示名称（可选）<input value={name} maxLength={80}
          onChange={e => setName(e.target.value)} placeholder={projectName({path})} /></label>}
      {sessionId && <div className="panel-note">添加此目录并恢复选中的会话。</div>}
      <div className="panel-buttons">
        <button type="button" className="secondary" onClick={close}>取消</button>
        <button className={action === 'remove' ? 'primary danger' : 'primary'} disabled={locked || !path}>
          {browsing && path !== listing?.path ? '打开目录' : {add: '添加并切换', rename: '保存', remove: '移除'}[action]}
        </button>
      </div>
    </form>
  </Panel>
}
