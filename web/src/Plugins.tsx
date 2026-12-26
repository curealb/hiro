import { useEffect, useState } from 'react'
import { ArrowUpLeft, Blocks, Puzzle, RefreshCw, Search, Terminal, Wrench } from 'lucide-react'
import { request, type Frame, type Post } from './api'
import { Panel } from './Panel'
import { Switch } from './Settings'

export type Resource = { name: string; description?: string; active?: boolean; source?: string; completes?: boolean }
type Catalog = { extensions: Resource[]; tools: Resource[]; commands: Resource[] }

export function useCatalog(revision: number, enabled = true) {
  const [catalog, setCatalog] = useState<Catalog>()
  const [error, setError] = useState('')
  useEffect(() => {
    if (!revision || !enabled) return
    const controller = new AbortController()
    setError('')
    request('plugins',controller.signal).then(r => r.json()).then(data => {
      if (!controller.signal.aborted) setCatalog(data)
    }).catch(err => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [revision, enabled])
  return {catalog, error}
}

const tabs = [['all', '全部', Blocks], ['tools', '工具', Wrench], ['commands', '指令与技能', Terminal]] as const
const sections = [['extensions','已加载的扩展'], ['commands','指令与技能'], ['tools','会话工具']] as const
const sources: Record<string,string> = { prompt:'模板', skill:'技能', project:'项目', user:'用户', temporary:'临时' }

export function PluginChip({label, draft = false}: {label:string; draft?:boolean}) {
  return <span className="plugin-chip" aria-hidden={draft || undefined}>
    <Puzzle size={14} aria-label="插件" /><span>{label}</span>
  </span>
}

export function PluginsPanel({state, post, locked, close, insert}: {
  state: Frame; post: Post; locked: boolean; close: () => void; insert: (name: string) => void
}) {
  const [tab, setTab] = useState<typeof tabs[number][0]>('all')
  const [query, setQuery] = useState('')
  const {catalog, error} = useCatalog(state.pluginRevision)
  const needle = query.trim().toLowerCase()
  const groups = sections.filter(([key]) => tab === 'all' || key === tab).map(([key,label]) => {
    const items = catalog?.[key].filter(r => {
      const name = (key === 'commands' ? '/' : '') + r.name
      return (name + ' ' + (r.description || '')).toLowerCase().includes(needle)
    }) ?? []
    return {key,label,items}
  }).filter(group => group.items.length)
  return <Panel title="插件" className="plugins-panel" close={close}>
    <div className="plugin-header">
      <div className="choices">
        {tabs.map(([key,label,Icon]) => <button key={key} aria-pressed={tab === key}
          onClick={() => {setTab(key); setQuery('')}}><Icon size={15} />{label}</button>)}
      </div>
      <button className="icon" disabled={locked} title="重新加载插件" aria-label="重新加载插件"
        onClick={() => post('plugins',{action:'reload'})}><RefreshCw /></button>
    </div>
    <div className="plugin-search"><Search size={16} />
      <input type="search" value={query} aria-label="搜索插件" placeholder="搜索名称或描述" onChange={e => setQuery(e.target.value)} />
    </div>
    <div className="panel-note plugin-note">
      {tab === 'all' ? '查看当前工作区的扩展、指令和工具。工具开关仅影响本次会话。' : tab === 'tools' ? '选择本次会话向模型提供的工具，仍需遵守审批设置。' : '点击指令旁的箭头插入输入框，发送后运行。'}
    </div>
    {(error || state.error) && <div className="error plugin-note" role="alert">{error || state.error}</div>}
    {state.notice === '已重新加载插件' && <div role="status" className="plugin-note panel-note">{state.notice}</div>}
    <div className="resource-list" key={tab + needle}>
      {groups.map(({key,label,items}) => <section key={key}>
        {tab === 'all' && <h3 className="setting-caption">{label} · {items.length}</h3>}
        {items.map((item,i) => <div className="resource" key={i}>
          <div className="resource-text">
            <div>{key === 'commands' && item.source === 'extension'
              ? <PluginChip label={'/'+item.name} />
              : (key === 'commands' ? '/' : '') + item.name}
              {item.source && sources[item.source] && <span className="source-label">{sources[item.source]}</span>}
            </div>
            {item.description && <div className="panel-note" title={item.description}>{item.description}</div>}
          </div>
          {key === 'tools' && <Switch label={item.name} checked={!!item.active} disabled={locked}
            change={enabled => post('plugins', {action:'tool', name:item.name, enabled})} />}
          {key === 'commands' && <button className="icon" title="插入指令" aria-label={'插入 /' + item.name} disabled={locked}
            onClick={() => insert(item.name)}><ArrowUpLeft /></button>}
        </div>)}
      </section>)}
      {!groups.length && !error && <div className="empty">{!catalog ? '正在读取…' : query ? '没有匹配的结果' : '当前工作区没有此类资源'}</div>}
    </div>
  </Panel>
}
