import { useEffect, useState } from 'react'
import { Archive, ArchiveRestore, Copy, GitBranch, GitFork, Trash2 } from 'lucide-react'
import { request, type Frame, type Post, type Summary } from './api'
import { readingKey } from './reading'
import { Panel } from './Panel'
import './branches.css'

const titles = {tree:'会话分支', fork:'从提问分叉', clone:'复制当前会话'}
const roles = {user:'提问', assistant:'回答', tool:'工具', bashExecution:'Bash 命令', compaction:'压缩摘要', branch_summary:'分支摘要'}
type Node = {id:string; parent?:string; depth:number; role:keyof typeof roles; text:string; label?:string}
type Tree = {revision:number; leafId:string; current:string; nodes:Node[]}
type Change = {sessionId:string; draft?:string}
type Props = {state:Frame; locked:boolean; close:()=>void; onChoose:()=>void}

export function BranchProgress({state}: {state:Frame}) {
  const [error,setError] = useState('')
  if (state.busy !== 'branchSummary' || !state.runId) return null
  return <div className="compact-action" role="status">
    <span>{error || '正在生成分支摘要…'}</span>
    <button className="secondary" onClick={() => {
      void request('abort',undefined,{runId:state.runId},state.sessionId).catch(e=>setError(e.message))
    }}>取消分支摘要</button>
  </div>
}

export function Branches({state, locked, close, onChoose, view, insert}: Props & {
  view:keyof typeof titles; insert:(draft:string)=>void
}) {
  const [tree, setTree] = useState<Tree>()
  const [id, setId] = useState('')
  const [label, setLabel] = useState('')
  const [summary, setSummary] = useState(false)
  const [instructions, setInstructions] = useState('')
  const [mode, setMode] = useState(view)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<Change>()
  const [error, setError] = useState('')
  const [source] = useState(state.sessionId)
  const session = state.sessionId
  const disabled = locked || busy || !!result
  const nodes = tree?.nodes.filter(n => mode !== 'fork' || n.role === 'user')
  const selected = nodes?.find(n => n.id === id)
  useEffect(() => {
    if (disabled || source !== session) return
    const controller = new AbortController()
    setTree(undefined)
    setId('')
    request('branches',controller.signal,undefined,session).then(r=>r.json()).then((t:Tree) => {
      if (!controller.signal.aborted) setTree(t)
    }).catch(e=>{if (!controller.signal.aborted) setError(e.message)})
    return () => controller.abort()
  }, [session,source,disabled])
  // The replacement response may arrive before the feed switches editors.
  useEffect(() => {
    if (!busy && !result && source !== session) close()
    if (result && result.sessionId === session && !locked) {
      close()
      onChoose()
      if (result.draft) insert(result.draft)
    }
  }, [busy,result,source,session,locked,close,onChoose,insert])
  function select(n:Node) {
    setId(n.id)
    setLabel(n.label ?? '')
    setSummary(false)
    setInstructions('')
  }
  async function change(action:'fork'|'clone'|'navigate'|'label') {
    if (disabled || !tree || session !== source) return
    setBusy(true)
    setError('')
    try {
      const response = await request('branches',undefined,{
        revision:tree.revision,leafId:tree.leafId,action,entryId:selected?.id,label,
        summarize:action === 'navigate' && summary, instructions:summary ? instructions : '',
      },session)
      if (action === 'label') {
        setTree(undefined)
        setId('')
      } else setResult(await response.json())
    } catch (e) {
      setError(e instanceof TypeError ? '连接中断，请核对当前会话后再操作。' : (e as Error).message)
    } finally { setBusy(false) }
  }
  // Keep the initiating editor's request alive across extension dialogs.
  if (state.dialog) return null
  return <Panel title={titles[mode]} close={() => {if (!busy) close()}} className="branch-panel">
    <div className="panel-form">
      <BranchProgress state={state} />
      <div className="choices">
        {([['tree',GitBranch,'切换分支'],['fork',GitFork,'分叉'],['clone',Copy,'复制']] as const).map(([tab,Icon,text]) =>
          <button key={tab} aria-pressed={mode === tab} disabled={disabled} onClick={() => {setMode(tab);setId('');setError('')}}>
            <Icon size={15}/>{text}
          </button>)}
      </div>
      {mode === 'clone' ? <>
        <div className="panel-note">将当前分支完整复制到新会话，原会话保持不变。未发送的草稿不会复制。</div>
        <button className="primary" disabled={disabled || !tree?.current} onClick={() => change('clone')}>确认复制</button>
      </> : <>
        <div className="panel-note">{mode === 'tree' ?
          '选择回答可从该处继续。选择提问将回到提问之前，并取回文字。原分支保留，工作区文件不会回滚。' :
          '从所选提问之前创建新会话，取回提问文字。附件和未发送的草稿不会复制。'}</div>
        <div className="branch-list">
          {nodes?.map(n => <button key={n.id} className="branch-node" aria-pressed={selected?.id === n.id}
            style={{paddingLeft:10+Math.min(n.depth,6)*12}} disabled={disabled} onClick={()=>select(n)}>
            <small>{n.depth>0 && <GitBranch size={13}/>}{roles[n.role]}{n.id===tree?.current && ' · 当前'}
              {n.label && <strong>{n.label}</strong>}</small>
            <span>{n.text || n.id}</span>
          </button>)}
          {!nodes?.length && <div className="panel-note">{tree ? '暂无可选消息' : locked ? '请等待当前操作结束' : '正在读取…'}</div>}
        </div>
        {selected && mode === 'tree' && <>
          <div className="folder-path">
            <input aria-label="节点标签" placeholder="添加节点标签" value={label} maxLength={100} disabled={disabled} onChange={e=>setLabel(e.target.value)}/>
            <button className="secondary" disabled={disabled || (selected.label ?? '')===label.trim()} onClick={() => change('label')}>
              {label.trim() ? '保存标签' : '清除标签'}
            </button>
          </div>
          <label className="check"><input type="checkbox" checked={summary} disabled={disabled || !state.model.id}
            onChange={e=>setSummary(e.target.checked)} /> 调用模型总结离开的分支，并将摘要带入新分支</label>
          {summary && <input aria-label="分支摘要要求" placeholder="补充摘要要求（选填）" value={instructions}
            disabled={disabled} onChange={e=>setInstructions(e.target.value)} />}
        </>}
        <button className="primary" disabled={disabled || !selected || (mode==='tree' && selected.id===tree?.current && selected.role!=='user')}
          onClick={() => change(mode === 'tree' ? 'navigate' : 'fork')}>
          {busy ? '处理中…' : mode === 'tree' ? '从这里继续' : '创建分叉会话'}
        </button>
      </>}
      {error && <div role="alert" className="error">{error}</div>}
    </div>
  </Panel>
}

type Item = Summary & {version?:string}

type HistoryAction = 'delete' | 'archive' | 'restore'

export function useHistoryActions(state:Frame, locked:boolean) {
  const [remove,setRemove] = useState<{item:Item; transcript:string}>()
  const [error,setError] = useState('')
  const [busy,setBusy] = useState(false)
  const disabled = locked || busy
  const cancel = ()=>{setRemove(undefined);setError('')}

  async function change(action:HistoryAction, target:Item, confirmed=false) {
    setBusy(true)
    setError('')
    try {
      let item = target
      // Sidebar rows may be optimistic. Resolve the version before showing
      // confirmation, then keep that exact version until the user answers.
      if (!item.version) {
        const query = new URLSearchParams({workspace:item.cwd,q:item.id})
        const items:Item[] = await (await request('history?'+query)).json()
        const found = items.filter(i=>i.cwd===item.cwd && i.id===item.id)
        if (found.length!==1 || !found[0].version) throw new Error('会话状态已变化，请刷新列表')
        item = found[0]
      }
      if (action==='delete' && !confirmed) {
        setRemove({item,transcript:state.transcriptId})
        return
      }
      const leaveCurrent = item.id===state.sessionId && action!=='restore'
      await request('history',undefined,{action,cwd:item.cwd,id:item.id,version:item.version,confirmed,leaveCurrent},
        state.sessionId,state.transcriptId)
      setRemove(undefined)
      if (action==='delete') {
        try { sessionStorage.removeItem(readingKey(item.cwd,item.id)) } catch { /* Storage may be disabled. */ }
      }
    } catch (e) {
      setError(e instanceof TypeError ? '连接中断，请先核对会话列表。' : (e as Error).message)
    } finally {setBusy(false)}
  }
  const confirmation = remove && <>
    <strong>确认删除会话「{remove.item.name || '未命名会话'}」？</strong>
    <div className="panel-note">{remove.item.cwd} · {remove.item.id}</div>
    <div className="panel-note">此操作会删除会话文件及其所有分支，可能无法恢复。工作区文件不受影响。
      {remove.item.id===state.sessionId && '删除后会在此工作区新建会话。'}</div>
    {remove.transcript!==state.transcriptId && !busy && <div className="panel-note">会话已切换，请取消后重新选择。</div>}
    <div className="panel-buttons">
      <button className="secondary" disabled={busy} onClick={cancel}>取消</button>
      <button className="primary danger" disabled={disabled || remove.transcript!==state.transcriptId}
        onClick={()=>change('delete',remove.item,true)}>确认删除</button>
    </div>
  </>
  return {disabled,confirmation,cancel,change,error,setError}
}

export function HistoryPanel({state, locked, close, onChoose, post, archived=false}: Props & {post:Post; archived?:boolean}) {
  const [query,setQuery] = useState('')
  const [items,setItems] = useState<Item[]>()
  const {disabled,confirmation,change,error,setError} = useHistoryActions(state,locked)
  useEffect(() => {
    const controller = new AbortController()
    setItems(undefined)
    const timer = setTimeout(async()=>{
      try {
        const rows = await (await request('history?q='+encodeURIComponent(query)+(archived?'&archived=true':''),controller.signal)).json()
        if (!controller.signal.aborted) setItems(rows)
      } catch (e) {
        if (!controller.signal.aborted) setError((e as Error).message)
      }
    },250)
    return ()=>{clearTimeout(timer);controller.abort()}
  },[query,state.historyRevision,state.sessionId,archived])
  return <Panel title={archived?'已归档':'搜索历史'} close={close} className="branch-panel">
    <div className="panel-form">
      {confirmation || <>
        <input autoFocus aria-label="搜索历史正文" value={query} placeholder="在已添加的工作区搜索正文、名称、目录或 ID"
          onChange={e=>{setError('');setQuery(e.target.value)}}/>
        <div className="branch-list">
          {items?.map(item=><div className="history-item" key={item.cwd+item.id}>
            <button className="branch-node" disabled={disabled || archived || item.id===state.sessionId} onClick={async()=>{
              if (await post('workspaces',{action:'activate',path:item.cwd,sessionId:item.id})) {close();onChoose()}
            }}>
              <span>{item.name || '未命名会话'}{item.id===state.sessionId && ' · 当前'}</span>
              <small>{item.cwd} · {new Date(item.modified).toLocaleString('zh-CN')}</small>
            </button>
            <button className="icon" title={archived?'取消归档':'归档会话'} aria-label={(archived?'取消归档 ':'归档会话 ')+item.name}
              disabled={disabled || !item.version} onClick={()=>change(archived?'restore':'archive',item)}>
              {archived?<ArchiveRestore size={16}/>:<Archive size={16}/>}
            </button>
            <button className="icon" title="删除会话" aria-label={'删除会话 '+item.name} onClick={()=>change('delete',item)}
              disabled={disabled || !item.version}><Trash2 size={16}/></button>
          </div>)}
          {!items?.length && !error && <div className="panel-note">{items ? '没有匹配的会话' : '正在搜索…'}</div>}
        </div>
      </>}
      {error && <div role="alert" className="error">{error}</div>}
    </div>
  </Panel>
}
