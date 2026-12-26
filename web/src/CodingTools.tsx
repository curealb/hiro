import { useEffect, useState } from 'react'
import { ArrowUp } from 'lucide-react'
import { Limits, ServiceNote, Services, Skills, ToolLoading, ToolSelection, toggle, type Config } from './Analysis'
import { request, type Frame, type Model } from './api'

type CodingConfig = Config & {agentTools: string[]; agentModel: string}
type Point = {token:string; path:string; created:boolean}
type Snapshot = {points:Point[]; defaults: CodingConfig; active: CodingConfig; tools: string[]; agentTools: string[]}
type Change = {action:'rewind';checkpoint:string} | {action:'defaults' | 'configure'; config:CodingConfig} | {action:'skill'; skill:string; text:string}

function AgentSettings({config, models, tools, change}: {
  config: CodingConfig; models: Model[]; tools: string[]; change: (cfg: CodingConfig) => void
}) {
  const modelKey = (m: Model) => m.provider + '/' + m.id
  return <div className="analysis-services">
    <label className="field">子代理模型
      <select value={config.agentModel} onChange={e => change({...config,agentModel:e.target.value})}>
        <option value="">跟随当前会话</option>
        {config.agentModel && !models.some(m => modelKey(m) === config.agentModel) &&
          <option disabled value={config.agentModel}>{config.agentModel}（不在模型列表中）</option>}
        {models.map(m => <option key={modelKey(m)} value={modelKey(m)}>{m.provider} / {m.name || m.id}</option>)}
      </select>
    </label>
    <div className="panel-note">子代理会向所选模型发送任务、收到的团队消息和工具结果，产生额外模型用量。</div>
    <div>子代理可用的工作区工具</div>
    <div className="panel-note">只可使用父会话已启用的工具，沿用父会话的沙箱和审批规则。探索与规划角色始终只读。通信和共享任务在「编程工具」中单独开关。</div>
    <div className="analysis-sources">
      {tools.map(name => <label key={name}>
        <input type="checkbox" aria-label={'子代理 ' + name} checked={config.agentTools.includes(name)}
          onChange={() => change({...config,agentTools:toggle(config.agentTools,name)})} />{name}
      </label>)}
    </div>
    {!config.tools.includes('spawn_agent') &&
      <div className="analysis-notice">请在「编程工具 → 子代理协作」启用 spawn_agent，允许模型启动子代理。</div>}
  </div>
}

function SkillPrompt({config, disabled, dirty, send}: {
  config: CodingConfig; disabled: boolean; dirty: boolean; send: (body: Change) => void
}) {
  const [skill, setSkill] = useState('')
  const [text, setText] = useState('')
  const skills = config.tools.includes('load_skill') ? config.skills.enabled : []
  const selection = skills.includes(skill) ? skill : ''
  return <details className="analysis-options">
    <summary>手动调用技能</summary>
    {dirty ? <p className="panel-note">请先应用本次会话的更改。</p>
      : !skills.length ? <p className="panel-note">请启用 load_skill 并选择至少一项技能。</p>
      : <form className="analysis-services" onSubmit={e => {
        e.preventDefault()
        if (selection && !disabled) send({action:'skill',skill:selection,text:text.trim()})
      }}>
        <select aria-label="选择编程技能" disabled={disabled} required value={selection} onChange={e => setSkill(e.target.value)}>
          <option value="">选择技能</option>
          {skills.map(id => <option key={id}>{id}</option>)}
        </select>
        <textarea aria-label="技能任务" placeholder="说明要处理的任务和文件（可选）" rows={2} disabled={disabled}
          value={text} onChange={e => setText(e.target.value)} />
        <div className="analysis-group-actions">
          <div className="panel-note">技能正文和任务将发送给当前模型并记入本次对话。</div>
          <button disabled={disabled || !selection} className="primary"><ArrowUp size={15} />发送到会话</button>
        </div>
      </form>}
  </details>
}

function Rewind({points, disabled, undo}: {points:Point[]; disabled:boolean; undo:(token:string)=>void}) {
  const [token, setToken] = useState('')
  const index = points.findIndex(p => p.token === token)
  const affected = new Map<string,boolean>()
  if (index >= 0) for (const p of points.slice(index)) {
    if (!affected.has(p.path)) affected.set(p.path,p.created)
  }
  return <details className="analysis-options">
    <summary>文件回滚 · {points.length}</summary>
    <div className="analysis-services">
      <div className="panel-note">撤销选中项及之后的内置编辑和写入。仅保留当前会话内最近 100 项，切换会话后清空。不会撤销 Bash 命令或删除聊天记录。</div>
      <select disabled={disabled || !points.length} aria-label="回滚检查点" value={index < 0 ? '' : token} onChange={e => setToken(e.target.value)}>
        <option value="">{points.length ? '选择要撤销的第一项' : '没有可回滚的修改'}</option>
        {points.map((point,i) => <option key={point.token} value={point.token}>{i+1} · {point.created?'新建':'修改'} · {point.path}</option>).reverse()}
      </select>
      {index >= 0 && <>
        <div className="panel-note">以下文件将被更改。请核对后确认。</div>
        <ul>{[...affected].map(([path,remove]) => <li key={path} style={{overflowWrap:'anywhere'}}>{remove?'删除':'还原'} · {path}</li>)}</ul>
        <button type="button" className="secondary" disabled={disabled} onClick={() => undo(token)}>确认回滚 {affected.size} 个文件</button>
      </>}
    </div>
  </details>
}

export function CodingTools({state, models, locked, onSkillSent}: {
  state: Frame; models: Model[]; locked: boolean; onSkillSent?: () => void
}) {
  const [data, setData] = useState<Snapshot>()
  const [draft, setDraft] = useState<CodingConfig>()
  const [error, setError] = useState('')
  const [pending, setPending] = useState(false)
  const [saved, setSaved] = useState(false)
  const [rewound, setRewound] = useState(false)
  const [refresh, setRefresh] = useState(0)
  const session = !!onSkillSent
  const disabled = locked || pending
  const config = draft ?? (session ? data?.active : data?.defaults)
  useEffect(() => {
    const controller = new AbortController()
    request('coding-tools', controller.signal, undefined, state.sessionId).then(r => r.json()).then(result => {
      if (!controller.signal.aborted) setData(result)
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [state.sessionId, state.pluginRevision, refresh])

  async function send(body: Change) {
    setPending(true)
    setRewound(false)
    setSaved(false)
    setError('')
    try {
      const response = await request('coding-tools', undefined, body, state.sessionId)
      if (body.action === 'skill') {
        onSkillSent?.()
        return
      }
      setData(await response.json())
      setDraft(undefined)
      if (body.action === 'rewind') setRewound(true)
      else setSaved(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally { setPending(false) }
  }
  return <div className={session ? 'analysis' : 'analysis-settings'}>
    {!data && (error ? <div className="error" role="alert">{error}
      <button className="secondary" onClick={() => {setError(''); setRefresh(n => n+1)}}>刷新</button>
    </div> : <div className="panel-note">正在读取编程工具配置…</div>)}
    {data && config && <>
      <p className="panel-note">{session
        ? '仅对本次编程会话生效，启动参数可限制可用工具。原有工具在「插件 → 工具」中配置。'
        : '新建编程会话使用这些默认值。在「插件 → 编程工具」中可临时调整当前会话。'}</p>
      {session && <Rewind points={data.points ?? []} disabled={disabled || !!draft || state.mode === 'plan' || state.permission === 'readonly'} undo={checkpoint => send({action:'rewind',checkpoint})} />}
      {rewound && <div role="status" className="panel-note">已回滚文件</div>}
      {session && <SkillPrompt config={data.active} disabled={disabled} dirty={!!draft} send={send} />}
      <form className="analysis-config" onSubmit={e => {
        e.preventDefault()
        if (!disabled && draft) void send({action:session ? 'configure' : 'defaults',config:draft})
      }}>
        <ServiceNote coding config={config} />
        <fieldset disabled={disabled}>
          <ToolLoading value={config.toolSearch} change={toolSearch => setDraft({...config, toolSearch})} />
          <ToolSelection coding config={config} tools={data.tools} change={tools => setDraft({...config,tools})} />
          <Skills config={config.skills} change={skills => setDraft({...config,skills})} />
          <Limits config={config} change={setDraft}>
            <AgentSettings config={config} models={models} tools={data.agentTools} change={setDraft} />
          </Limits>
          <Services config={config.external} change={external => setDraft({...config,external})} />
        </fieldset>
        <div className="panel-buttons">
          {error && <div role="alert" className="error">{error}</div>}
          {saved && !draft && !error && <span className="panel-note" role="status">{session ? '已应用' : '已保存'}</span>}
          {session && <button type="button" className="secondary" disabled={disabled}
            onClick={() => setDraft(data.defaults)}>载入全局默认值</button>}
          <button className="primary" disabled={disabled || !draft}>{session ? '应用到本次会话' : '保存全局默认值'}</button>
        </div>
      </form>
    </>}
  </div>
}
