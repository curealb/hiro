import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowUp, FolderOpen, Plus, SlidersHorizontal, Square, Trash2 } from 'lucide-react'
import { request, type CodingAgent, type Frame, type TeamState } from './api'
import { AgentProgress, Body } from './Chat'

export type Config = {
  read: { defaultLines: number; maxLines: number; maxBytes: number; deduplicate: boolean }
  sandbox: { timeoutSeconds: number; maxMemoryMiB: number; maxConcurrency: number; tempSpaceMiB: number }
  results: { inlineTokenBudget: number; batchTokenBudget: number; maxArtifactMiB: number; sessionStorageMiB: number }
  agents: { maxAgents: number; maxDepth: number; maxTurns: number; maxTotalTurns: number; maxRetained: number; autoWake: boolean }
  external: { mcpServers: { name: string; url: string }[]; searchUrl: string }
  tools: string[]
  toolSearch?: string
  skills: { sources: string[]; enabled: string[]; implicitInvocation: false }
}
type Session = {
  id: string; root: string; reports: string; config: Config; model: string
  messages: {role: 'assistant' | 'user' | 'tool'; text: string}[]
  agents?: CodingAgent[]
  team?: TeamState
}
type Snapshot = { defaults: Config; defaultsInvalid?: boolean; tools: string[]; active?: Session }
type Skill = { id: string; description: string }
type Change =
  | {action:'defaults' | 'configure'; id?: string; config: Config}
  | {action:'start'; root: string}
  | {action:'close'; id: string}
  | {action:'prompt'; id: string; text: string; skill: string}
type Send = (data: Change) => Promise<boolean>

const sources = { builtin: '内置', codex: 'Codex', agents: 'Agents', hiro: 'hiro', project: '当前项目' }
const toolGroups = [
  {title:'文件与二进制', note:'只读访问选定目录中的样本。', codingNote:'只读访问当前工作区中的文件。', items:{
    read: '按行读取文本', read_many: '批量读取文本', ls: '列出目录', directory_tree: '查看目录树',
    grep: '查找文本', search_files: '跨文件查找文本', find: '查找文件', compare_files: '比较文件',
    file_info: '文件信息', binary_info: '二进制结构', hex_view: '十六进制片段', strings_view: '可打印字符串',
    log_view: '日志片段', view_image: '确认后发送缩略图',
  }},
  {title:'受限任务与报告', note:'后台任务与轮询一同开关，只运行固定分析器。修订报告需要启用保存报告。', items:{
    exec_command: '后台运行只读分析器', write_stdin: '轮询任务输出',
    save_report: '保存报告', apply_patch: '生成报告修订版',
  }},
  {title:'子代理协作', note:'子代理共用当前模型，可能增加模型用量。启动时一并启用等待结果。',
    codingNote:'启用启动工具时会勾选等待结果。模型和工具权限在「子代理设置」中配置。', items:{
    spawn_agent: '启动子代理', wait_agent: '等待结果', list_agents: '列出子代理',
    send_message: '私信、广播与汇报', read_mailbox: '读取收件箱',
    followup_task: '继续任务', interrupt_agent: '中断任务', close_agent: '关闭子代理',
  }},
  {title:'共享任务', note:'代理可领取和更新任务，等待依赖任务完成后再开始。', items:{
    task_create: '创建任务', task_list: '列出任务', task_get: '查看任务详情', task_update: '领取、更新或完成任务',
  }},
  {title:'上下文与技能', note:'只使用本次会话的历史。启用缓存时一并启用产物读取。', items:{
    search_history: '检索本次对话', compact_context: '压缩对话上下文',
    cache_result: '缓存分析结果', read_artifact: '读取分析产物',
    update_plan: '更新计划', request_user_input: '向你提问', load_skill: '按需调用技能',
  }},
  {title:'计划审批', note:'两个工具同步启停。提交时保存完整计划并请求审批，获批后恢复原权限。', items:{
    enter_plan_mode:'进入计划模式',exit_plan_mode:'提交计划审批',
  }},
  {title:'外部资源', note:'默认关闭。仅连接预先配置的服务，每次发送请求前都需确认。', items:{
    list_mcp_resources: '列出 MCP 资源', list_mcp_resource_templates: '列出 MCP 资源模板',
    read_mcp_resource: '读取 MCP 资源', web_search: '联网搜索',
  }},
]
const toolLabels = Object.fromEntries(toolGroups.flatMap(group => Object.entries(group.items)))

function selectTools(current: string[], names: string[], enabled: boolean) {
  const selected = new Set(current)
  const batch = names.some(n => n === 'enter_plan_mode' || n === 'exit_plan_mode') ? ['enter_plan_mode','exit_plan_mode'] : ['exec_command','write_stdin']
  const affected = names.some(name => batch.includes(name)) ? [...names,...batch] : names
  for (const name of affected) enabled ? selected.add(name) : selected.delete(name)
  if (enabled && names.includes('apply_patch')) selected.add('save_report')
  if (!selected.has('save_report')) selected.delete('apply_patch')
  if (enabled && names.includes('spawn_agent')) selected.add('wait_agent')
  if (enabled && names.includes('cache_result')) selected.add('read_artifact')
  if (!selected.has('read_artifact')) selected.delete('cache_result')
  return [...selected]
}

export function ServiceNote({config, coding}: {config: Config; coding?: boolean}) {
  const mcp = config.tools.some(name => name.includes('_mcp_'))
  const search = config.tools.includes('web_search')
  if (!mcp && !search) return null
  const missing = [mcp && !config.external.mcpServers?.length && 'MCP', search && !config.external.searchUrl && 'SearXNG'].filter(Boolean)
  return <div className="panel-note analysis-notice">{missing.length
    ? <>请在「{coding ? '外部服务' : '设置 → 分析 → 外部服务'}」填写 {missing.join('、')} 地址{!coding && '，保存后新建分析会话'}。</>
    : <>已启用外部资源访问。每次请求都需确认目标和发送内容。</>}</div>
}

export function ToolLoading({value = '', change}: {value?: string; change: (mode: string) => void}) {
  const custom = value.startsWith('auto:')
  return <div className="analysis-services">
    <label className="field">工具加载方式
      <select value={custom ? 'custom' : value} onChange={e => change(e.target.value === 'custom' ? 'auto:10' : e.target.value)}>
        <option value="">跟随环境（默认按需）</option>
        <option value="true">按需加载</option>
        <option value="auto">自动（上下文的 10%）</option>
        <option value="custom">自定义阈值</option>
        <option value="false">全部加载</option>
      </select>
    </label>
    {custom && <label className="field">按需加载阈值（%）
      <input type="number" min={0} max={100} step={1} required value={value.slice(5)}
        onChange={e => change('auto:' + e.target.value)} />
    </label>}
    <div className="panel-note">仅影响已启用的工具。按需模式下，模型先看到常用工具和可搜索的名称，搜索后才收到参数说明。自动模式按工具说明占上下文的估算比例决定。</div>
  </div>
}

export function ToolSelection({config, tools, change, coding}: {config: Config; tools: string[]; change: (selection: string[]) => void; coding?: boolean}) {
  const selected = config.tools
  return <details className="analysis-options">
    <summary>{coding ? '编程工具' : '分析工具'} · {selected.length} / {tools.length}</summary>
    {toolGroups.map(({title, note, codingNote, items}, index) => {
      const names = Object.keys(items).filter(name => tools.includes(name))
      const count = names.filter(name => selected.includes(name)).length
      const all = names.length === count
      const action = all ? '全部停用' : '全部启用'
      return !!names.length && <details key={title} className="analysis-group" open={index === 0}>
        <summary>{title} · {count} / {names.length}</summary>
        <div className="analysis-group-actions">
          <span className="panel-note">{coding && codingNote || note}</span>
          <button type="button" className="secondary" aria-label={action + title}
            onClick={() => change(selectTools(selected, names, !all))}>{action}</button>
        </div>
        <div className="analysis-grid">{names.map(name =>
          <label key={name}>
            <input type="checkbox" aria-label={name} checked={selected.includes(name)}
              onChange={e => change(selectTools(selected, [name], e.target.checked))} />
            <span>{toolLabels[name]}<span className="panel-note">{name}</span></span>
          </label>)}</div>
      </details>
    })}
  </details>
}

export function toggle(items: string[], value: string) {
  return items.includes(value) ? items.filter(x => x !== value) : [...items, value]
}

export function Skills({config, change}: {config: Config['skills']; change: (value: Config['skills']) => void}) {
  const [list, setList] = useState<Skill[]>()
  const [error, setError] = useState('')
  const selected = config.sources.join(',')
  useEffect(() => {
    setError('')
    setList(undefined)
    if (!selected) return
    const controller = new AbortController()
    request('analysis/skills?sources=' + encodeURIComponent(selected), controller.signal)
      .then(r => r.json()).then(data => { if (!controller.signal.aborted) setList(data ?? []) })
      .catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [selected])
  function setSource(source: string) {
    const next = toggle(config.sources, source)
    change({...config, sources: next, enabled: config.enabled.filter(id => next.includes(id.split(':')[0]))})
  }
  const missing = config.enabled.filter(id => !list?.some(s => s.id === id))
  return <details className="analysis-options">
    <summary>技能与来源 · {config.enabled.length} 项已启用</summary>
    <div className="panel-note">只勾选可信来源。列表仅读取说明，手动调用或确认模型请求时才会加载正文。项目来源指当前工作区的 .agents/skills。</div>
    <div className="analysis-sources">
      {Object.entries(sources).map(([id, label]) => <label key={id}>
        <input type="checkbox" checked={config.sources.includes(id)} onChange={() => setSource(id)} />{label}
      </label>)}
    </div>
    {error && <div className="error" role="alert">{error}</div>}
    {selected && !error && !list && <div className="panel-note">正在读取技能说明…</div>}
    {list?.length === 0 && <div className="panel-note">所选来源中没有可用技能</div>}
    {(list || error) && [...(list ?? []), ...missing.map(id => ({id,description:'此技能当前不可用'}))].map(s =>
      <label className="analysis-skill" key={s.id}>
        <input type="checkbox" checked={config.enabled.includes(s.id)}
          onChange={() => change({...config, enabled: toggle(config.enabled, s.id)})} />
        <span>{s.id}<span className="panel-note">{s.description}</span></span>
      </label>)}
  </details>
}

export function Limits<T extends Config>({config, change, children, agentsOnly}: {
  config: T; change: (cfg: T) => void; children?: ReactNode; agentsOnly?: boolean
}) {
  function field<T extends 'read' | 'sandbox' | 'results' | 'agents'>(group: T, key: Exclude<keyof Config[T], 'deduplicate' | 'autoWake'>, label: string, max?: number, min = 1) {
    return <label className="field">{label}
      <input type="number" required min={min} max={max} value={Number(config[group][key]) || (min === 0 ? 0 : '')}
        onChange={e => change({...config, [group]: {...config[group], [key]: Number(e.target.value)}})} />
    </label>
  }
  const {maxAgents, maxRetained, autoWake} = config.agents
  const limits = <details className="analysis-options">
    <summary>{children ? '子代理设置' : '子代理限制'}</summary>
    <div className="analysis-grid">
      {field('agents','maxAgents','最大并发数')}
      {field('agents','maxDepth','最大委派层数')}
    </div>
    <div className="panel-note">只计算正在运行的子代理。委派层数设为 1 时，只有主代理能派发任务。</div>
    <div className="analysis-grid">
      {field('agents','maxTurns','每个任务最多轮数',undefined,0)}
      {field('agents','maxTotalTurns','本轮所有子代理总轮数',undefined,0)}
      {field('agents','maxRetained','最多保留子代理数',undefined,maxRetained > 0 ? maxAgents : 0)}
      <label><input type="checkbox" checked={autoWake}
        onChange={e => change({...config,agents:{...config.agents,autoWake:e.target.checked}})} />有新消息时唤醒空闲代理</label>
    </div>
    <div className="panel-note">轮数和保留数设为 0 表示不限。保留数包括运行和空闲的代理，设置上限时不能小于并发数。唤醒会增加模型用量。</div>
    {children}
  </details>
  if (agentsOnly) return limits
  return <>
    {limits}
    <details className="analysis-options">
      <summary>{children ? '文件读取与分析器沙箱' : '文件读取与沙箱'}</summary>
      <div className="analysis-grid">
        {field('read','defaultLines','默认读取行数',config.read.maxLines)}
        {field('read','maxLines','最多读取行数',10000)}
        {field('read','maxBytes','最多读取字节数',262144)}
        <label><input type="checkbox" checked={config.read.deduplicate}
          onChange={() => change({...config, read:{...config.read, deduplicate: !config.read.deduplicate}})} />重复内容去重</label>
        {field('sandbox','timeoutSeconds','超时（秒）',120)}
        {field('sandbox','maxConcurrency','并发数',8)}
        {field('sandbox','maxMemoryMiB','内存（MiB）',4096)}
        {field('sandbox','tempSpaceMiB','临时空间（MiB）',1024)}
      </div>
    </details>
    <details className="analysis-options">
      <summary>结果与存储</summary>
      <div className="analysis-grid">
        {field('results','inlineTokenBudget','单次结果（token）',config.results.batchTokenBudget)}
        {field('results','batchTokenBudget','整批结果（token）')}
        {field('results','maxArtifactMiB','单个产物（MiB）',Math.min(64,config.results.sessionStorageMiB))}
        {field('results','sessionStorageMiB','会话空间（MiB）')}
      </div>
    </details>
  </>
}

export function Services({config, change}: {config: Config['external']; change: (cfg: Config['external']) => void}) {
  const servers = config.mcpServers ?? []
  function update(index: number, patch: Partial<typeof servers[number]>) {
    change({...config, mcpServers:servers.map((server, i) => i === index ? {...server, ...patch} : server)})
  }
  return <details className="analysis-options">
    <summary>外部服务</summary>
    <div className="analysis-services">
      <div className="panel-note">使用 HTTPS 或本机回环 HTTP 地址，勿包含账号、密钥、查询参数或片段。配置后在工具列表的「外部资源」中启用。</div>
      <label className="field">SearXNG 搜索地址（JSON 接口）
        <input type="url" placeholder="https://search.example.org/search" value={config.searchUrl}
          onChange={e => change({...config, searchUrl:e.target.value})} />
      </label>
      <div className="analysis-group-actions">
        <span>MCP 服务 · {servers.length} / 16</span>
        <button type="button" className="secondary" disabled={servers.length >= 16}
          onClick={() => change({...config, mcpServers:[...servers, {name:'',url:''}]})}><Plus size={14} />添加服务</button>
      </div>
      <div className="panel-note">仅支持 Streamable HTTP。名称不可重复，可用字母、汉字、数字和 - _ .，最多 64 字节。</div>
      {servers.map(({name, url}, i) => <div className="analysis-server" key={i}>
        <label className="field">名称
          <input required maxLength={64} aria-label={'MCP 名称 ' + (i+1)} value={name} placeholder="docs"
            onChange={e => update(i,{name:e.target.value})} />
        </label>
        <label className="field">服务地址
          <input type="url" required aria-label={'MCP 地址 ' + (i+1)} value={url} placeholder="https://example.org/mcp"
            onChange={e => update(i,{url:e.target.value})} />
        </label>
        <button type="button" className="icon" aria-label={'移除 MCP 服务 ' + (i+1)}
          onClick={() => change({...config, mcpServers:servers.filter((_, j) => j !== i)})}><Trash2 size={16} /></button>
      </div>)}
    </div>
  </details>
}

function ConfigEditor({base, tools, session, repair, disabled, send, done}: {
  base: Config; tools: string[]; session?: string; repair?: boolean; disabled: boolean; send: Send; done?: () => void
}) {
  const [draft, setDraft] = useState<Config>()
  const [saved, setSaved] = useState(false)
  const cfg = draft ?? base
  return <form className="analysis-config" onSubmit={async e => {
    e.preventDefault()
    if ((!draft && !repair) || disabled) return
    if (await send({action: session ? 'configure' : 'defaults', id: session, config:cfg})) {
      setDraft(undefined)
      setSaved(true)
      done?.()
    }
  }}>
    <div className="panel-note">{session
      ? '设置仅对当前分析会话生效。'
      : '全局默认值适用于新建的终端和网页分析会话。可在「插件 → 分析」开始会话。'}</div>
    <ServiceNote config={cfg} />
    <fieldset disabled={disabled}>
      <ToolLoading value={cfg.toolSearch} change={toolSearch => setDraft({...cfg, toolSearch})} />
      <ToolSelection config={cfg} tools={tools} change={next => setDraft({...cfg, tools:next})} />
      <Skills config={cfg.skills} change={skills => setDraft({...cfg, skills})} />
      {!session && <Services config={cfg.external} change={external => setDraft({...cfg, external})} />}
      <Limits config={cfg} change={setDraft} agentsOnly={!!session} />
    </fieldset>
    <div className="panel-buttons">
      {saved && !draft && <span className="panel-note" role="status">已保存</span>}
      {done && <button type="button" className="secondary" disabled={disabled} onClick={done}>取消</button>}
      <button className="primary" disabled={disabled || (!draft && !repair)}>{session ? '应用到本次会话' : '保存全局默认值'}</button>
    </div>
  </form>
}

function Entry({role, text}: Session['messages'][number]) {
  if (role === 'user') return <div className="analysis-user">{text}</div>
  if (role === 'assistant') return <Body text={text} />
  const end = text.indexOf('\n')
  const tool = end > 0 ? text.slice(0,end) : ''
  return <details open={tool === 'update_plan' || tool === 'save_report'}>
    <summary>{toolLabels[tool] || '工具记录'}{tool && ' · ' + tool}</summary>
    <pre>{text.slice(end + 1)}</pre>
  </details>
}

function Conversation({active, tools, disabled, running, send, stop, live}: {
  active: Session; tools: string[]; disabled: boolean; running: boolean; send: Send; stop: () => void
  live: Frame['analysisTeam']
}) {
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState('')
  const [skill, setSkill] = useState('')
  const scroll = useRef<HTMLDivElement>(null)
  const skills = active.config.tools.includes('load_skill') ? active.config.skills.enabled : []
  const selection = skills.includes(skill) ? skill : ''
  useEffect(() => {
    if (scroll.current) scroll.current.scrollTop = scroll.current.scrollHeight
  }, [active.messages.length, editing, running])
  if (editing) return <ConfigEditor session={active.id} tools={tools} base={active.config} disabled={disabled}
    send={send} done={() => setEditing(false)} />
  return <>
    <div className="analysis-heading">
      <strong>独立分析会话</strong>
      <button className="secondary" disabled={disabled} onClick={() => setEditing(true)}><SlidersHorizontal size={14} />会话配置</button>
      <button className="secondary" disabled={disabled} onClick={() => send({action:'close',id:active.id})}>结束分析</button>
    </div>
    <details className="analysis-paths">
      <summary>{active.root}</summary>
      <div className="panel-note">报告目录 · {active.reports}</div>
      <div className="panel-note">模型 · {active.model || '未选择'}</div>
      <div className="panel-note">切换主会话将结束分析，本次对话与临时设置随之清除。</div>
    </details>
    <ServiceNote config={active.config} />
    <AgentProgress agents={live?.agents ?? active.agents} team={live ?? active.team} />
    <div className="analysis-log" ref={scroll} role="log" aria-label="分析记录">
      {!active.messages.length && <div className="panel-note">
        {active.model ? <>首次调用 {active.model} 前会请求确认。模型可接收问题、所选片段、工具结果和你同意调用的技能正文。原始文件不会自动上传。</>
          : '请结束分析，在设置中选好模型后重新开始。'}
      </div>}
      {active.messages.map((m,i) => <Entry key={i} {...m} />)}
      {running && <div role="status" className="panel-note">分析中…</div>}
    </div>
    <form onSubmit={async e => {
      e.preventDefault()
      if (disabled || (!text.trim() && !selection)) return
      if (await send({action:'prompt',id:active.id,text:text.trim(),skill:selection})) {
        setText('')
        setSkill('')
      }
    }}>
      <textarea value={text} rows={2} aria-label="分析问题" placeholder="输入问题和样本目录中的文件名" disabled={disabled}
        onChange={e => setText(e.target.value)} />
      <div className="analysis-actions">
        <select aria-label="手动调用技能" disabled={disabled || !skills.length} value={selection} onChange={e => setSkill(e.target.value)}>
          <option value="">{skills.length ? '手动调用技能（可选）' : '未启用技能调用'}</option>
          {skills.map(id => <option key={id}>{id}</option>)}
        </select>
        {running ? <button type="button" className="secondary" onClick={stop}><Square size={14} />停止</button>
          : <button className="primary" disabled={disabled || !active.model || (!selection && !text.trim())}><ArrowUp size={16} />发送</button>}
      </div>
    </form>
  </>
}

export function Analysis({state, locked, global}: {state: Frame; locked: boolean; global?: boolean}) {
  const [data, setData] = useState<Snapshot>()
  const [root, setRoot] = useState('')
  const [error, setError] = useState('')
  const [pending, setPending] = useState('')
  const [refresh, setRefresh] = useState(0)
  const reading = useRef<AbortController | null>(null)
  const busy = state.busy === 'analysis'
  useEffect(() => {
    // Read on reconnect or when another tab finishes. A successful local
    // POST supplies its own snapshot. A failed POST requests a fresh read.
    if (locked || pending) return
    const controller = new AbortController()
    reading.current = controller
    request('analysis', controller.signal, undefined, state.sessionId).then(r => r.json()).then(result => {
      if (!controller.signal.aborted) setData(result)
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [locked, refresh, state.sessionId])

  async function send(body: Change) {
    reading.current?.abort()
    setPending(body.action)
    setError('')
    try {
      const response = await request('analysis', undefined, body, state.sessionId)
      setData(await response.json())
      return true
    } catch (e) {
      // The server owns an admitted operation, even if its response is
      // lost. Reconcile by session once idle. Never replay the submission.
      setError(e instanceof TypeError ? '连接中断，操作未重试。请核对最新会话记录。'
        : e instanceof Error ? e.message : String(e))
      setRefresh(n => n+1)
      return false
    } finally { setPending('') }
  }
  const disabled = locked || !!pending
  const active = data?.active
  const stop = () => {
    if (busy && state.runId) void request('abort', undefined, {runId:state.runId}, state.sessionId).catch(e => setError(e.message))
  }
  return <div className={global ? 'analysis-settings' : 'analysis'}>
    {data?.defaultsInvalid && <div className="error" role="alert">分析默认配置无效。{global
      ? '当前显示内置默认值，保存后才会替换原配置。'
      : '请在「设置 → 分析」修复后再启动新会话。'}</div>}
    {error && <div className="error" role="alert">{error}
      <button type="button" className="secondary" disabled={disabled} onClick={() => {
        setError('')
        setRefresh(n => n+1)
      }}>刷新</button>
    </div>}
    {!data ? !error && <div className="panel-note">{busy
      ? <>分析中… <button className="secondary" onClick={stop}>停止</button></> : '正在读取分析配置…'}</div>
      : global ? <ConfigEditor tools={data.tools} base={data.defaults} repair={data.defaultsInvalid} disabled={disabled} send={send} />
      : active ? <Conversation key={active.id} active={active} tools={data.tools} disabled={disabled}
        live={state.analysisTeam?.sessionId === active.id ? state.analysisTeam : undefined}
        running={busy || pending === 'prompt'} send={send} stop={stop} />
      : <form onSubmit={e => {
        e.preventDefault()
        if (!disabled && !data.defaultsInvalid && root.trim()) void send({action:'start',root:root.trim()})
      }}>
        <strong>新建独立分析会话</strong>
        <p className="panel-note">分析工具只读访问所选目录，默认断网。报告保存到单独目录。普通会话的消息和工具不会带入。</p>
        <label className="field">样本目录
          <input value={root} placeholder="运行 hiro 的计算机上的绝对路径" required disabled={disabled} onChange={e => setRoot(e.target.value)} />
        </label>
        <div className="panel-buttons">
          <button type="button" disabled={disabled} className="secondary" onClick={() => setRoot(state.cwd)}><FolderOpen size={15} />当前工作区</button>
          <button className="primary" disabled={disabled || data.defaultsInvalid || !root.trim()}>开始分析</button>
        </div>
      </form>}
  </div>
}
