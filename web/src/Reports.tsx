import { useEffect, useRef, useState } from 'react'
import { Download, Share2 } from 'lucide-react'
import { request, type Frame } from './api'
import { Panel } from './Panel'
import './reports.css'

type Kind = 'share' | 'metadata' | 'transcript' | 'summary'
type Preview = {
  kind:Kind; sessionId:string; revision:number; leafId:string; target:string; standard?:boolean; endpoint:string
}

export function Reports({state, locked, close, view, hint = ''}: {
  state:Frame; locked:boolean; close:()=>void; view:'share'|'bug'; hint?:string
}) {
  const sharing = view === 'share'
  const [kind,setKind] = useState<Kind>(sharing ? 'share' : 'metadata')
  const [description,setDescription] = useState(hint)
  const [preview,setPreview] = useState<Preview>()
  const [confirmed,setConfirmed] = useState(false)
  const [busy,setBusy] = useState(false)
  const [error,setError] = useState('')
  const [link,setLink] = useState('')
  const [retry,setRetry] = useState(0)
  const active = useRef<AbortController | null>(null)
  const session = state.sessionId
  const disabled = locked || busy
  const summary = kind === 'summary'
  useEffect(() => () => active.current?.abort(), [])
  useEffect(() => {
    if (disabled || link) return
    const controller = new AbortController()
    setPreview(undefined)
    setConfirmed(false)
    request('reports?kind='+kind,controller.signal,undefined,session).then(r=>r.json()).then((p:Preview) => {
      if (!controller.signal.aborted && p.sessionId === session && p.kind === kind) setPreview(p)
    }).catch(e=>{if (!controller.signal.aborted) setError(e.message)})
    return () => controller.abort()
  },[session,kind,disabled,link,retry])
  async function create() {
    if (!confirmed || active.current || !preview || disabled || preview.sessionId !== session || preview.kind !== kind) return
    const controller = active.current = new AbortController()
    setBusy(true)
    setError('')
    try {
      const response = await request('reports',controller.signal,{
        preview, confirmed, hint:sharing ? undefined : description.trim(),
      },session)
      if (sharing) {
        const result = await response.json()
        if (!controller.signal.aborted) setLink(result.url)
      } else {
        const file = await response.blob()
        if (controller.signal.aborted) return
        const a = document.createElement('a')
        a.href = URL.createObjectURL(file)
        a.download = response.headers.get('Content-Disposition')?.match(/hiro-bug-report-[a-f0-9-]+\.zip/i)?.[0] ?? 'hiro-bug-report.zip'
        a.click()
        setTimeout(()=>URL.revokeObjectURL(a.href),1000)
        close()
      }
    } catch (e) {
      setError(controller.signal.aborted || e instanceof TypeError
        ? (sharing ? '请求已中断，上传可能已完成，请先核对分享服务。' : '请求已中断，请检查下载记录。')
        : (e as Error).message)
    } finally {
      active.current = null
      setConfirmed(false)
      setBusy(false)
    }
  }
  return <Panel title={sharing ? '分享当前分支' : '导出问题报告'} close={busy ? ()=>active.current?.abort() : close} className="report-panel">
    <div className="panel-form">
      {link ? <>
        <label className="field">分享链接
          <input value={link} readOnly onFocus={e=>e.target.select()}/>
        </label>
        <div className="panel-note">任何持有链接的人都可能查看此分支，请妥善保管。</div>
        <div className="panel-buttons"><button className="primary" onClick={close}>完成</button></div>
      </> : <>
        {!sharing && <>
          <div className="panel-note">下载的 ZIP 包含系统和版本信息、模型配置、扩展路径、已脱敏的设置、当前会话的错误和崩溃诊断。请在对外提供前检查其中的敏感信息。hiro 不会上传报告。</div>
          <label className="field">问题描述（选填）
            <textarea value={description} maxLength={4000} rows={3} disabled={disabled}
              onChange={e=>{setDescription(e.target.value);setConfirmed(false)}} />
          </label>
          <label className="field">报告内容
            <select value={kind} disabled={disabled} onChange={e=>{
              setKind(e.target.value as Kind); setPreview(undefined); setError(''); setConfirmed(false)
            }}>
              <option value="metadata">仅诊断信息</option>
              <option value="transcript">诊断信息和当前分支完整记录</option>
              <option value="summary" disabled={!state.model.id}>诊断信息和模型生成的摘要</option>
            </select>
          </label>
        </>}
        {preview && <>
          <dl className="session-details">
            <dt>会话 ID</dt><dd>{preview.sessionId}</dd>
            <dt>当前节点</dt><dd>{preview.leafId || '空会话'} · 版本 {preview.revision}</dd>
            <dt>{sharing ? '分享服务' : summary ? '摘要模型' : '保存位置'}</dt>
            <dd>{preview.target === 'download' ? '浏览器下载' : preview.target}</dd>
          </dl>
          {(sharing || kind === 'transcript') && <div className="panel-note">
            完整记录包含工作区路径、系统提示、工具定义、消息、附件和工具调用结果，也包含 !! 命令和输出，可能含有密钥和文件内容。
            {sharing && (preview.standard ? '链接不公开列出，持有链接的人都可查看。服务将在 30 天后删除记录。' :
              '自定义服务的可见范围和保留期限由该服务决定。')}
          </div>}
          {summary && <div className="panel-note">生成摘要会将会话内容和描述发送到上方模型，可能产生费用。ZIP 只附加摘要。</div>}
          <label className="check"><input type="checkbox" checked={confirmed} disabled={disabled} onChange={e=>setConfirmed(e.target.checked)} />
            {sharing ? '我同意将该分支完整记录上传至上述服务' : summary ? '我同意将会话和描述发给上述模型并下载报告' : '我已核对内容并同意下载报告'}
          </label>
        </>}
        {!preview && !error && <div className="panel-note">{locked ? '请等待当前操作结束' : '正在核对会话…'}</div>}
        {error && <div role="alert" className="error">{error}</div>}
        <div className="panel-buttons">
          {!preview && error && <button className="secondary" disabled={disabled} onClick={()=>{setError('');setRetry(x=>x+1)}}>重新核对</button>}
          <button className="secondary" onClick={busy ? ()=>active.current?.abort() : close}>{busy ? '停止请求' : '取消'}</button>
          <button className="primary" disabled={disabled || !preview || !confirmed || description.length>4000} onClick={create}>
            {sharing ? <Share2 size={15}/> : <Download size={15}/>}
            {busy ? '处理中…' : sharing ? '确认上传' : '下载 ZIP'}
          </button>
        </div>
      </>}
    </div>
  </Panel>
}
