import { useEffect, useState } from 'react'
import { ChevronLeft, ChevronRight, Search } from 'lucide-react'
import { request, type Frame, type Model, type Post } from './api'
import './model-scope.css'

type Scope = {revision:number; modelRevision:number; models:string[]; saved:string[]; unavailable?:string[]}

export function ModelScope({state, models, locked, post, expanded}: {
  state:Frame; models:Model[]; locked:boolean; post:Post; expanded:boolean
}) {
  const [scope, setScope] = useState<Scope>()
  const [selection, select] = useState<string[]>()
  const [query, setQuery] = useState('')
  const [error, setError] = useState('')
  const [open, setOpen] = useState(expanded)
  const editing = selection !== undefined
  useEffect(() => {
    // Keep the exact revision the user started editing. A later feed event
    // must not authorize overwriting another tab's changes with this draft.
    if (editing) return
    const controller = new AbortController()
    request('scoped-models',controller.signal,undefined,state.sessionId).then(r => r.json()).then((data:Scope) => {
      if (controller.signal.aborted) return
      setScope(data)
      setError('')
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [state.sessionId,state.pluginRevision,state.modelRevision,editing])

  const ids = models.map(m => m.provider + '/' + m.id)
  const enabled = scope?.models.length ? scope.models.filter(id => ids.includes(id)) : ids
  const chosen = selection ?? enabled
  const current = state.model.provider + '/' + state.model.id
  const stale = !!scope && (scope.revision !== state.pluginRevision || scope.modelRevision !== state.modelRevision)
  const disabled = locked || !scope || stale
  const cannotCycle = disabled || !enabled.length || (enabled.length === 1 && enabled[0] === current)
  const search = query.toLowerCase().trim()
  const matching = models.filter((m,i) => (ids[i] + ' ' + m.name).toLowerCase().includes(search))
  async function apply(persist:boolean) {
    if (!scope || disabled || !chosen.length) return
    const {revision,modelRevision} = scope
    if (await post('scoped-models',{revision,modelRevision,models:chosen,persist})) select(undefined)
  }
  return <section className="model-scope model-visibility">
    <div className="visibility-heading">
      <strong>模型轮换</strong>
      <span>{scope ? scope.models.length ? enabled.length + ' / ' + ids.length : '全部模型' : ''}</span>
      <button aria-label="上一个模型" disabled={cannotCycle} onClick={()=>post('model/cycle',{direction:'backward'})}><ChevronLeft size={14}/>上一个</button>
      <button aria-label="下一个模型" disabled={cannotCycle} onClick={()=>post('model/cycle',{direction:'forward'})}>下一个<ChevronRight size={14}/></button>
    </div>
    <details open={open} onToggle={e => setOpen(e.currentTarget.open)}>
      <summary>设置轮换范围</summary>
      <div className="panel-note">按勾选顺序切换。全选会取消范围限制，包含以后新增的模型。手动选择模型不受限制。</div>
      <label className="plugin-search"><Search size={15} />
        <input type="search" aria-label="筛选轮换模型" placeholder="筛选轮换模型" value={query} onChange={e=>setQuery(e.target.value)}/>
      </label>
      <div className="scope-selection">
        <span>已选 {chosen.length} 个</span>
        <button disabled={disabled} onClick={()=>select(ids)}>全选</button>
        <button disabled={disabled} onClick={()=>select([])}>清空</button>
        <button disabled={locked || !editing} onClick={()=>select(undefined)}>还原</button>
      </div>
      {editing && stale && <div className="error" role="alert">会话状态已变化，请点击还原后重新选择。</div>}
      <div className="visibility-list">
        {!matching.length && <div className="panel-note">没有匹配的模型</div>}
        {matching.map(m => {
          const id = m.provider + '/' + m.id
          const index = chosen.indexOf(id)
          return <label key={id} title={id}>
            <input type="checkbox" disabled={disabled} checked={index >= 0} aria-label={'轮换 ' + m.provider + ' / ' + m.id}
              onChange={e=>select(e.target.checked ? [...chosen,id] : chosen.filter(item=>item!==id))} />
            <span>{m.provider} / {m.name || m.id}</span>
            {index >= 0 && chosen.length < ids.length && <small>{index + 1}</small>}
          </label>
        })}
      </div>
      <p className="panel-note">保存到全局会同时应用到本次会话，并替换终端与网页共用的模型范围。
        {scope && (scope.saved.length ? '已保存 ' + scope.saved.length + ' 个可用模型。' : '已保存的范围不限。')}
        {!!scope?.unavailable?.length && '另有 ' + scope.unavailable.length + ' 项暂不可用，保存部分模型时会保留这些配置。'}
      </p>
      <div className="scope-buttons">
        <button className="secondary" disabled={disabled || !chosen.length || !selection} onClick={()=>apply(false)}>仅应用到本会话</button>
        <button className="primary" disabled={disabled || !chosen.length} onClick={()=>apply(true)}>保存到全局</button>
      </div>
    </details>
    {error && <div role="alert" className="error">{error}</div>}
  </section>
}
