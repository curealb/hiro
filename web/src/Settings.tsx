import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Check, CircleUserRound, CodeXml, Cpu, Database, FileSearch, FileText, Monitor, Moon, RefreshCw, Search, Settings2, SlidersHorizontal, Sun } from 'lucide-react'
import { Accounts } from './Accounts'
import { Analysis } from './Analysis'
import { CodingTools } from './CodingTools'
import { ModelScope } from './ModelScope'
import { request, type Frame, type Model, type Post } from './api'
import { Panel } from './Panel'
import { inputKeys, type InputPreferences } from './inputKeys'

type Preferences = InputPreferences & {
  theme: 'system' | 'light' | 'dark'
  fontSize: number
  thinking: boolean
  expandTools: boolean
  hiddenModels: string[]
}

const defaults: Preferences = {theme:'system', fontSize:14, sendKey:'enter', streamingBehavior:'steer', thinking:true, expandTools:false, hiddenModels:[]}
const key = 'hiro-preferences'

function readPreferences(): Preferences {
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? 'null')
    return {
      ...defaults, theme: localStorage.getItem('hiro-theme') || 'system', ...saved,
      sendKey: saved?.sendKey === 'modifier' ? 'modifier' : 'enter',
      streamingBehavior: saved?.streamingBehavior === 'followUp' ? 'followUp' : 'steer',
    }
  } catch {
    return defaults
  }
}

const modelKey = (m: Model) => m.provider + '/' + m.id

export function usePreferences(models?: Model[]) {
  const [prefs, setPreferences] = useState(readPreferences)
  const [systemDark, setSystemDark] = useState(() => matchMedia('(prefers-color-scheme: dark)').matches)
  const dark = prefs.theme === 'system' ? systemDark : prefs.theme === 'dark'
  useEffect(() => {
    const media = matchMedia('(prefers-color-scheme: dark)')
    const sync = () => setSystemDark(media.matches)
    const storage = (e: StorageEvent) => { if (e.key === key) setPreferences(readPreferences()) }
    media.addEventListener('change', sync)
    window.addEventListener('storage', storage)
    return () => { media.removeEventListener('change', sync); window.removeEventListener('storage', storage) }
  }, [])
  useEffect(() => {
    document.body.toggleAttribute('data-ds-dark-theme', dark)
    document.body.style.colorScheme = dark ? 'dark' : 'light'
    document.body.style.setProperty('--dsh-content-font-size', prefs.fontSize + 'px')
  }, [dark, prefs.fontSize])
  function update(patch: Partial<Preferences>) {
    const value = {...prefs, ...patch}
    localStorage.setItem(key, JSON.stringify(value))
    setPreferences(value)
  }
  const hidden = useMemo(() => new Set(prefs.hiddenModels), [prefs.hiddenModels])
  const visibleModels = useMemo(() => models?.filter(m => !hidden.has(modelKey(m))) ?? [], [models,hidden])
  return {prefs, update, dark, hidden, visibleModels}
}

export function Switch({label, checked, disabled, change}: {
  label: string; checked: boolean; disabled?: boolean; change: (on: boolean) => void
}) {
  return <button type="button" className="toggle" role="switch" aria-label={label} aria-checked={checked}
    disabled={disabled} onClick={() => change(!checked)}><span /></button>
}

export function Row({name, note, children}: { name: string; note?: string; children: ReactNode }) {
  return <div className="setting-row">
    <div><div>{name}</div>{note && <div className="panel-note">{note}</div>}</div>
    {children}
  </div>
}

type PromptOptions = {enabled:boolean; source:string; selected:string; directory:string; templates:string[]}
const tabs = [['通用', SlidersHorizontal], ['模型', Cpu], ['账号', CircleUserRound], ['上下文', Database], ['运行', Settings2], ['编程工具', CodeXml], ['分析', FileSearch], ['DeepSeek', FileText]] as const
const themes = [['system','跟随系统', Monitor], ['light','浅色', Sun], ['dark','深色', Moon]] as const
export const levelNames: Record<string, string> = { off: '关闭思考', minimal: '最低', low: '低', medium: '中', high: '高', xhigh: '极高', max: '最高' }

export function ThinkingOptions({settings}: Pick<Frame, 'settings'>) {
  return settings.levels.map(level => <option key={level} value={level}>
    {levelNames[level] || level}{level === settings.defaultThinking ? '（模型默认）' : ''}
  </option>)
}

function ModelVisibility({models, current, hidden, change}: {
  models: Model[]; current: string; hidden: Set<string>; change: (keys: string[]) => void
}) {
  const [query,setQuery] = useState('')
  const search = query.trim().toLowerCase()
  const groups = new Map<string, Model[]>()
  let shown = 0
  for (const model of models) {
    if (!hidden.has(modelKey(model))) shown++
    if (!(modelKey(model) + ' ' + model.name).toLowerCase().includes(search)) continue
    if (!groups.has(model.provider)) groups.set(model.provider, [])
    groups.get(model.provider)!.push(model)
  }
  function toggle(items: Model[], show: boolean) {
    const next = new Set(hidden)
    for (const item of items) {
      if (show) next.delete(modelKey(item))
      else next.add(modelKey(item))
    }
    change([...next])
  }
  return <section className="model-visibility">
    <div className="visibility-heading">
      <strong>模型菜单</strong><span>{shown} / {models.length}</span>
      <button disabled={shown === models.length} onClick={() => change([])}>全部显示</button>
    </div>
    <div className="panel-note">仅影响此浏览器的模型列表，隐藏模型不会中断当前会话。</div>
    <label className="plugin-search"><Search size={15} />
      <input type="search" aria-label="搜索模型" placeholder="搜索模型或提供商" value={query} onChange={e => setQuery(e.target.value)} />
    </label>
    <div className="visibility-list">
      {!groups.size && <div className="panel-note">没有匹配的模型</div>}
      {[...groups].map(([provider,items]) => {
        const all = items.every(m => !hidden.has(modelKey(m)))
        return <div key={provider}>
          <div className="visibility-heading"><span>{provider}</span>
            <button onClick={() => toggle(items,!all)}>{all ? '隐藏' : '显示'}{search ? '匹配项' : '此组'}</button>
          </div>
          {items.map(m => {
            const id = modelKey(m)
            return <label key={id} title={id}>
              <input type="checkbox" aria-label={id} checked={!hidden.has(id)} onChange={e => toggle([m],e.target.checked)} />
              <span>{m.name || m.id}</span>{id === current && <small>当前</small>}
            </label>
          })}
        </div>
      })}
    </div>
  </section>
}

function RuntimeSettings({settings,locked,set}: {
  settings:Frame['settings']; locked:boolean; set:(key:string,value:string|boolean)=>void
}) {
  const timeouts = [[30000,'30 秒'],[60000,'1 分钟'],[120000,'2 分钟'],[300000,'5 分钟'],[0,'关闭']] as const
  return <>
    <div className="setting-caption">消息队列 · Hiro 全局配置</div>
    {([['steeringMode','引导消息','当前工具执行完后交给模型'],['followUpMode','追加消息','任务结束后交给模型']] as const).map(([key,label,note]) =>
      <Row key={key} name={label} note={note}>
        <select aria-label={label} value={settings[key]} disabled={locked} onChange={e=>set(key,e.target.value)}>
          <option value="one-at-a-time">逐条发送</option>
          <option value="all">一次发送全部</option>
        </select>
      </Row>)}
    <div className="setting-caption">模型请求 · Hiro 全局配置</div>
    <Row name="传输方式" note="仅对支持多种传输方式的提供商生效">
      <select aria-label="传输方式" value={settings.transport} disabled={locked} onChange={e=>set('transport',e.target.value)}>
        <option value="auto">自动</option>
        <option value="sse">SSE</option>
        <option value="websocket">WebSocket</option>
        <option value="websocket-cached">WebSocket 缓存</option>
      </select>
    </Row>
    <Row name="HTTP 空闲超时" note="等待响应头或后续数据的最长间隔">
      <select aria-label="HTTP 空闲超时" value={settings.httpIdleTimeoutMs} disabled={locked} onChange={e=>set('httpIdleTimeoutMs',e.target.value)}>
        {!timeouts.some(([value])=>value===settings.httpIdleTimeoutMs) && <option disabled value={settings.httpIdleTimeoutMs}>{settings.httpIdleTimeoutMs/1000} 秒</option>}
        {timeouts.map(([value,label])=><option key={value} value={value}>{label}</option>)}
      </select>
    </Row>
    <Row name="缓存预热" note="可能产生额外模型请求和费用">
      <select aria-label="缓存预热" value={settings.cacheWarmingMode} disabled={locked} onChange={e=>set('cacheWarmingMode',e.target.value)}>
        <option value="off">关闭</option>
        <option value="streaming">仅任务运行时</option>
        <option value="idle">空闲时也预热</option>
      </select>
    </Row>
    <Row name="阻止发送图片" note="向模型发送上下文时过滤图片">
      <Switch label="阻止发送图片" checked={settings.blockImages} disabled={locked} change={on=>set('blockImages',on)} />
    </Row>
    <Row name="自动调整图片大小" note="按模型要求处理图片。上传附件仍受大小限制">
      <Switch label="自动调整图片大小" checked={settings.imageAutoResize} disabled={locked || settings.blockImages} change={on=>set('imageAutoResize',on)} />
    </Row>
  </>
}

export function SettingsPanel({state, models, visibleModels, hidden, post, locked, close, prefs, update, error, initialTab, providerQuery}: {
  initialTab?: string
  providerQuery?: string
  state: Frame; models: Model[]; post: Post; locked: boolean; close: () => void; error: string
} & ReturnType<typeof usePreferences>) {
  const [tab, setTab] = useState<string>(initialTab ?? '通用')
  const [options,setOptions] = useState<PromptOptions | null>(null)
  const [loadingError,setLoadingError] = useState('')
  const [refresh,setRefresh] = useState(0)
  useEffect(() => {
    if (!state.pluginRevision) return
    const controller = new AbortController()
    request('settings/deepseek',controller.signal).then(r => r.json()).then(data => {
      if (controller.signal.aborted) return
      setOptions(data)
      setLoadingError('')
      if (!data) setTab(current => current === 'DeepSeek' ? '通用' : current)
    }).catch(e => { if (!controller.signal.aborted) setLoadingError(e.message) })
    return () => controller.abort()
  },[state.pluginRevision, refresh])
  const {settings, model} = state
  const modelId = modelKey(model)
  const selected = visibleModels.findIndex(m => modelKey(m) === modelId)
  const isDefault = settings.defaultModel === modelId
  const usage = settings.usage
  const set = (key: string, value: string | boolean) => post('settings', {key, value:String(value),
    model: ['thinking','globalThinking','modelThinking'].includes(key) ? modelId : undefined})
  return <Panel title="设置" className="settings-panel" close={close}>
    <div className="settings-body">
      <div className="settings-tabs">
        {tabs.map(([label, Icon]) => (label !== 'DeepSeek' || !!options || !!loadingError) && <button key={label} aria-pressed={label === tab} onClick={() => setTab(label)}>
          <Icon size={16} />{label}
        </button>)}
      </div>
      <div className="settings-content" key={tab}>
        {tab === '通用' && <>
          <div className="setting-caption">仅保存在此浏览器</div>
          <Row name="外观">
            <div className="choices">{themes.map(([value, label, Icon]) =>
              <button key={value} aria-pressed={prefs.theme === value} onClick={() => update({theme:value})}>
                <Icon size={15} />{label}
              </button>)}</div>
          </Row>
          <Row name="对话字号">
            <select aria-label="对话字号" value={prefs.fontSize} onChange={e => update({fontSize:Number(e.target.value)})}>
              {[13,14,15,16,18,20].map(n => <option key={n} value={n}>{n} px</option>)}
            </select>
          </Row>
          <Row name="发送快捷键" note={inputKeys(prefs).newline + ' 换行，Shift + Enter 始终换行'}>
            <select aria-label="发送快捷键" value={prefs.sendKey} onChange={e => update({sendKey:e.target.value as Preferences['sendKey']})}>
              <option value="enter">Enter</option>
              <option value="modifier">Ctrl / ⌘ + Enter</option>
            </select>
          </Row>
          <Row name="追加消息行为" note="运行中，选择引导当前任务或排队等任务结束。Ctrl / ⌘ + Shift + Enter 可临时切换一次。">
            <select aria-label="追加消息行为" value={prefs.streamingBehavior} onChange={e => update({streamingBehavior:e.target.value as Preferences['streamingBehavior']})}>
              <option value="steer">引导当前任务</option>
              <option value="followUp">加入队列</option>
            </select>
          </Row>
          <Row name="显示思考过程" note="仅控制对话中的显示，思考强度在「模型」中调整">
            <Switch label="显示思考过程" checked={prefs.thinking} change={thinking => update({thinking})} />
          </Row>
          <Row name="默认展开工具详情">
            <Switch label="默认展开工具详情" checked={prefs.expandTools} change={expandTools => update({expandTools})} />
          </Row>
          <button className="settings-reset" onClick={() => update(defaults)}>恢复界面默认设置</button>
        </>}
        {tab === '账号' && <Accounts key={state.sessionId} session={state.sessionId} locked={locked} initialQuery={providerQuery} showModels={() => setTab('模型')} />}
        {tab === '运行' && <RuntimeSettings settings={settings} locked={locked} set={set} />}
        {tab === '分析' && <Analysis key={state.sessionId} state={state} locked={locked} global />}
        {tab === '编程工具' && <CodingTools key={state.sessionId} state={state} models={visibleModels} locked={locked} />}
        {tab === '模型' && <>
          <div className="visibility-heading setting-caption"><span>当前会话</span>
            <button onClick={() => setTab('账号')}><CircleUserRound size={14} /> 管理账号</button>
          </div>
          <Row name="当前模型" note={settings.maxOutputTokens ? '单次输出上限 ' + settings.maxOutputTokens.toLocaleString('zh-CN') + ' tokens' : undefined}>
            <select aria-label="当前模型" disabled={locked || !visibleModels.length} value={selected}
              onChange={e => post('model', visibleModels[Number(e.target.value)])}>
              {selected < 0 && <option value="-1" disabled hidden>{model.name || model.id || (models.length ? '选择模型' : '暂无可用模型')}</option>}
              {visibleModels.map((m, i) => <option key={modelKey(m)} value={i}>{m.provider} / {m.name || m.id}</option>)}
            </select>
          </Row>
          <Row name="思考强度" note={settings.levels.length <= 1 ? '当前模型不支持调节' : settings.thinking === 'off' ? '关闭额外推理，仍可正常对话' : undefined}>
            <select aria-label="思考强度" disabled={locked || settings.levels.length <= 1} value={settings.thinking}
              onChange={e => set('thinking', e.target.value)}>
              <ThinkingOptions settings={settings} />
            </select>
          </Row>
          {!!models.length && <ModelScope key={state.sessionId} state={state} models={models} post={post} locked={locked} expanded={initialTab === '模型'}/>}
          <div className="setting-caption">Hiro 全局配置</div>
          {settings.levels.length > 1 && <>
            <Row name="全局默认推理" note="保存当前思考强度，供新会话和切换模型时使用">
              <button className="secondary" disabled={locked || settings.globalThinking === settings.thinking}
                onClick={()=>set('globalThinking','')}>
                {settings.globalThinking === settings.thinking ? '已保存' : '保存当前值'}
              </button>
            </Row>
            <Row name="此模型默认推理" note={'优先于全局默认值' + (settings.globalThinking ? '（' + levelNames[settings.globalThinking] + '）' : '')}>
              <select aria-label="此模型默认推理" disabled={locked} value={settings.modelThinking ?? ''}
                onChange={e=>set('modelThinking',e.target.value)}>
                <option value="">跟随全局</option>
                <ThinkingOptions settings={settings}/>
              </select>
            </Row>
          </>}
          <div className="panel-note">{settings.defaultModel ? '默认模型为 ' + settings.defaultModel : '未指定默认模型'}。更改后会影响终端和网页的新会话，启动参数优先。</div>
          {models.length ? <button className="secondary set-default" disabled={locked || !models.some(m => modelKey(m) === modelId) || isDefault} onClick={() => set('defaultModel', modelId)}>
            {isDefault && <Check size={15} />}{isDefault ? '已设为全局默认模型' : '设为全局默认模型'}
          </button> : <button className="secondary set-default" onClick={() => setTab('账号')}>登录或配置 API Key</button>}
          {!!models.length && <ModelVisibility models={models} current={modelId} hidden={hidden} change={hiddenModels => update({hiddenModels})} />}
        </>}
        {tab === '上下文' && <>
          <div className="setting-caption">当前会话</div>
          {usage && <div className="context-meter">
            <span>上下文用量</span><span>{usage.tokens?.toLocaleString() ?? '待估算'} / {usage.contextWindow.toLocaleString()} tokens</span>
            <progress max={100} value={usage.percent ?? 0} aria-label="上下文用量" />
          </div>}
          <Row name="压缩策略" note="切换会话后恢复启动配置">
            <select aria-label="压缩策略" disabled={locked} value={settings.strategy} onChange={e => set('strategy', e.target.value)}>
              <option value="full-summary">完整摘要</option><option value="multi-tier">分层压缩</option>
            </select>
          </Row>
          <div className="setting-caption">Hiro 全局配置</div>
          <Row name="自动压缩" note="接近上下文上限时压缩历史">
            <Switch label="自动压缩" checked={settings.autoCompact} disabled={locked} change={on => set('autoCompact', on)} />
          </Row>
          <Row name="失败自动重试" note="遇到临时性模型错误时重试">
            <Switch label="失败自动重试" checked={settings.retry} disabled={locked} change={on => set('retry', on)} />
          </Row>
        </>}
        {tab === 'DeepSeek' && <>
          <div className="prompt-heading">
            <span className="setting-caption">Hiro 全局配置</span>
            <button className="icon" aria-label="刷新提示词模板" title="刷新提示词模板" disabled={locked} onClick={() => setRefresh(n => n+1)}>
              <RefreshCw size={15} />
            </button>
          </div>
          {loadingError ? <div className="error" role="alert">{loadingError}</div> : options && <>
            <Row name="使用自定义系统提示词" note="只对 DeepSeek 模型生效">
              <Switch label="使用自定义系统提示词" checked={options.enabled} disabled={locked}
                change={on => set('deepSeekEnabled',on)} />
            </Row>
            <Row name="提示词模板">
              <select aria-label="提示词模板" value={options.selected} disabled={locked || !options.templates.length}
                onChange={e => set('deepSeekTemplate',e.target.value)}>
                {!options.selected && <option value="" disabled>{options.source ? '自定义文件' : '默认文件'}</option>}
                {options.templates.map(name => <option key={name} value={name}>{name}</option>)}
              </select>
            </Row>
            <div className="setting-caption">当前文件</div>
            <div className="panel-note">{options.source || 'purge/deepseek.md'}</div>
            <div className="setting-caption">模板目录</div>
            <div className="panel-note">{options.directory}</div>
            <p className="panel-note">将 Markdown 文件放入这个目录，点击右上角刷新。开启后，下一轮 DeepSeek 请求会用模板正文替换默认系统提示词，并附上工作目录。此设置也会影响终端。</p>
          </>}
        </>}
        {error && tab !== '通用' && <div className="error" role="alert">{error}</div>}
      </div>
    </div>
  </Panel>
}
