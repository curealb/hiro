import { useEffect, useState } from 'react'
import { ArrowUpLeft, Blocks, RefreshCw, Search, Terminal, Wrench } from 'lucide-react'
import { request, type Frame, type Post } from './api'
import { Panel } from './Panel'
import { Switch } from './Settings'

export type Resource = { name: string; description?: string; active?: boolean; source?: string }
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

const tabs = [['extensions', '已加载', Blocks], ['tools', '工具', Wrench], ['commands', '指令与技能', Terminal]] as const
const sources: Record<string,string> = { extension:'指令', prompt:'模板', skill:'技能', project:'项目', user:'用户', temporary:'临时' }

export function PluginsPanel({state, post, locked, close, insert}: {
  state: Frame; post: Post; locked: boolean; close: () => void; insert: (name: string) => void
}) {
  const [tab, setTab] = useState<keyof Catalog>('extensions')
  const [query, setQuery] = useState('')
  const {catalog, error} = useCatalog(state.pluginRevision)
  const items = catalog?.[tab].filter(r => (r.name + ' ' + (r.description || '')).toLowerCase().includes(query.trim().toLowerCase()))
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
      {tab === 'extensions' ? '当前会话加载的扩展' : tab === 'tools' ? '选择本次会话向模型提供的工具，仍需遵守审批设置。' : '点击指令插入输入框，发送后运行。'}
    </div>
    {(error || state.error) && <div className="error plugin-note" role="alert">{error || state.error}</div>}
    {state.notice === '已重新加载插件' && <div role="status" className="plugin-note panel-note">{state.notice}</div>}
    <div className="resource-list" key={tab}>
      {items?.map((item,i) => <div className="resource" key={i}>
        <div className="resource-text">
          <div>{tab === 'commands' ? '/' : ''}{item.name}
            {item.source && sources[item.source] && <span className="source-label">{sources[item.source]}</span>}
          </div>
          {item.description && <div className="panel-note" title={item.description}>{item.description}</div>}
        </div>
        {tab === 'tools' && <Switch label={item.name} checked={!!item.active} disabled={locked}
          change={enabled => post('plugins', {action:'tool', name:item.name, enabled})} />}
        {tab === 'commands' && <button className="icon" title="插入指令" aria-label={'插入 /' + item.name} disabled={locked}
          onClick={() => insert(item.name)}><ArrowUpLeft /></button>}
      </div>)}
      {!items?.length && <div className="empty">{!items ? '正在读取…' : query ? '没有匹配的结果' : '当前工作区没有此类资源'}</div>}
    </div>
  </Panel>
}
