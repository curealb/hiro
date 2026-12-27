import { useEffect, useState } from 'react'
import { request } from './api'
import { Body } from './Chat'
import { Panel } from './Panel'

type Decision = {Path:string; Decision:boolean}
type Trust = {path:string; parent?:string; active:boolean; saved:Decision|null; parentSaved:Decision|null}

export function ProjectTrust({session,locked,close}:{session:string; locked:boolean; close:()=>void}) {
  const [status,setStatus] = useState<Trust>()
  const [choice,setChoice] = useState('')
  const [error,setError] = useState('')
  const [busy,setBusy] = useState(false)
  const [saved,setSaved] = useState(false)
  const [revision,setRevision] = useState(0)
  useEffect(()=>{
    const controller = new AbortController()
    request('trust',controller.signal,undefined,session).then(r=>r.json()).then(data=>{
      if (!controller.signal.aborted) setStatus(data)
    }).catch(e=>{if (!controller.signal.aborted) setError(e.message)})
    return ()=>controller.abort()
  },[session,revision])

  async function save() {
    if (!choice || !status || busy || locked) return
    setBusy(true)
    setError('')
    try {
      await request('trust',undefined,{
        before:status, confirmed:true, trust:choice !== 'deny', target:choice === 'parent' ? status.parent : status.path,
      },session)
      setSaved(true)
    } catch (e) {
      setError(e instanceof TypeError ? '保存结果未知，请核对信任设置。' : (e as Error).message)
    } finally {
      setBusy(false)
      setChoice('')
      setStatus(undefined)
      setRevision(n=>n+1)
    }
  }
  return <Panel title="项目信任" close={close}>
    <div className="panel-form">
      {status ? <>
        <dl className="session-details">
          <dt>工作区</dt><dd>{status.path}</dd>
          <dt>本次会话</dt><dd>{status.active ? '已信任' : '未信任'}</dd>
          <dt>已保存</dt><dd>{status.saved
            ? (status.saved.Decision ? '信任 ' : '不信任 ') + status.saved.Path : '尚未指定'}</dd>
        </dl>
        <p className="panel-note">信任后，Hiro 可以加载项目提供的设置、扩展和技能。扩展可以在主机运行代码。仅信任你了解的项目。</p>
        <label className="field">下次启动时
          <select value={choice} disabled={busy || locked} onChange={e=>{setChoice(e.target.value);setSaved(false)}}>
            <option value="">选择信任范围</option>
            <option value="allow">信任当前目录</option>
            {status.parent && <option value="parent">信任父目录及其子目录</option>}
            <option value="deny">不信任当前目录</option>
          </select>
        </label>
        {choice && <div role="status" className="panel-note">
          {choice === 'parent' ? '信任 '+status.parent+'，同时清除当前目录的单独设置。其他子目录也会继承此决定。'
            : (choice === 'allow' ? '信任 ' : '不信任 ') + status.path}
        </div>}
        <div className="panel-buttons">
          <button className="secondary" onClick={close}>取消</button>
          <button className="primary" disabled={busy || locked || !choice} onClick={save}>确认保存</button>
        </div>
        {saved && <div role="status">信任设置已保存，重启 Hiro 后生效。</div>}
      </> : !error && <div className="panel-note">正在读取信任设置…</div>}
      {error && <div className="error" role="alert">{error}</div>}
    </div>
  </Panel>
}

export function Changelog({close}:{close:()=>void}) {
  const [index,setIndex] = useState(0)
  const [data,setData] = useState<{versions:string[];content:string}>()
  const [error,setError] = useState('')
  useEffect(()=>{
    const controller = new AbortController()
    setError('')
    request('changelog'+(index ? '?index='+index : ''),controller.signal).then(r=>r.json()).then(data=>{
      if (!controller.signal.aborted) setData(data)
    }).catch(e=>{if (!controller.signal.aborted) setError(e.message)})
    return ()=>controller.abort()
  },[index])
  return <Panel title="更新日志" close={close} className="release-notes">
    {!!data?.versions.length && <select aria-label="发布版本" value={index} onChange={e=>{
      setIndex(Number(e.target.value))
      setData({...data,content:''})
    }}>
      {data.versions.map((version,i)=><option value={i} key={i}>{version}</option>)}
    </select>}
    <div key={index} className="panel-form">
      {error ? <div role="alert" className="error">{error}</div> :
        data && !data.versions.length ? '当前版本未包含更新日志' :
        data?.content ? <Body text={data.content}/> : '正在读取更新日志…'}
    </div>
  </Panel>
}
