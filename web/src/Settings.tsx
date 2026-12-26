import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Check, CircleUserRound, CodeXml, Cpu, Database, FileSearch, FileText, Monitor, Moon, RefreshCw, Search, SlidersHorizontal, Sun } from 'lucide-react'
import { Accounts } from './Accounts'
import { Analysis } from './Analysis'
import { CodingTools } from './CodingTools'
import { request, type Frame, type Model, type Post } from './api'
import { Panel } from './Panel'

type Preferences = {
  theme: 'system' | 'light' | 'dark'
  fontSize: number
  sendKey: 'enter' | 'modifier'
  thinking: boolean
  expandTools: boolean
  hiddenModels: string[]
}

const defaults: Preferences = {theme:'system', fontSize:14, sendKey:'enter', thinking:true, expandTools:false, hiddenModels:[]}
const key = 'hiro-preferences'

function readPreferences(): Preferences {
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? 'null')
    return { ...defaults, theme: localStorage.getItem('hiro-theme') || 'system', ...saved }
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
const tabs = [['通用', SlidersHorizontal], ['模型', Cpu], ['账号', CircleUserRound], ['上下文', Database], ['编程工具', CodeXml], ['分析', FileSearch], ['DeepSeek', FileText]] as const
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

export function SettingsPanel({state, models, visibleModels, hidden, post, locked, close, prefs, update, error}: {
  state: Frame; models: Model[]; post: Post; locked: boolean; close: () => void; error: string
} & ReturnType<typeof usePreferences>) {
  const [tab, setTab] = useState<string>('通用')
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
  const set = (key: string, value: string | boolean) => post('settings', {key, value:String(value)})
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
          <Row name="发送快捷键" note="Shift + Enter 始终换行">
            <select aria-label="发送快捷键" value={prefs.sendKey} onChange={e => update({sendKey:e.target.value as Preferences['sendKey']})}>
              <option value="enter">Enter</option>
              <option value="modifier">Ctrl / ⌘ + Enter</option>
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
        {tab === '账号' && <Accounts key={state.sessionId} session={state.sessionId} locked={locked} showModels={() => setTab('模型')} />}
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
          {!!models.length && <ModelVisibility models={models} current={modelId} hidden={hidden} change={hiddenModels => update({hiddenModels})} />}
          <div className="setting-caption">Hiro 全局配置</div>
          <div className="panel-note">{settings.defaultModel ? '默认模型为 ' + settings.defaultModel : '未指定默认模型'}。更改后会影响终端和网页的新会话，启动参数优先。</div>
          {models.length ? <button className="secondary set-default" disabled={locked || !models.some(m => modelKey(m) === modelId) || isDefault} onClick={() => set('defaultModel', modelId)}>
            {isDefault && <Check size={15} />}{isDefault ? '已设为全局默认模型' : '设为全局默认模型'}
          </button> : <button className="secondary set-default" onClick={() => setTab('账号')}>登录或配置 API Key</button>}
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
