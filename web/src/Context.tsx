import { useEffect, useState } from 'react'
import { FoldVertical } from 'lucide-react'
import { request, type Frame, type Post } from './api'
import './context.css'

type Accounting = {
  input: number; output: number; total: number; cost: number
  cacheRead: number; cacheWrite: number; latestCacheHitRate: number | null
  models: {name: string; tokens: number; cost: number}[]
}

function cost(value: number) {
  return value > 0 && value < .0001 ? '< $0.0001' : '$' + value.toFixed(4)
}

function Usage({stats}: {stats: Accounting}) {
  const input = stats.input + stats.cacheRead + stats.cacheWrite
  return <details className="context-stats">
    <summary>累计用量 <span>{stats.total.toLocaleString()} tokens{stats.cost > 0 && ' · ' + cost(stats.cost)}</span></summary>
    <dl className="session-details">
      <dt>输入 / 输出</dt><dd>{input.toLocaleString()} / {stats.output.toLocaleString()}</dd>
      <dt>缓存读取 / 写入</dt><dd>{stats.cacheRead.toLocaleString()} / {stats.cacheWrite.toLocaleString()}</dd>
      {stats.latestCacheHitRate != null && <><dt>最近缓存命中率</dt><dd>{stats.latestCacheHitRate.toFixed(1)}%</dd></>}
    </dl>
    {stats.models.map(m => <div className="context-model" key={m.name}>
      <span>{m.name === 'Tools/summaries' ? '工具与摘要' : m.name}</span>
      <span>{m.tokens.toLocaleString()} tokens{m.cost > 0 && ' · ' + cost(m.cost)}</span>
    </div>)}
    <p className="panel-note">含所有分支和摘要。输入包含缓存用量，费用按已记录的模型价格估算。</p>
  </details>
}

export function ContextControls({state, locked, close}: {state: Frame; locked: boolean; close: () => void}) {
  const [stats, setStats] = useState<Accounting>()
  const [unavailable, setUnavailable] = useState(false)
  const [instructions, setInstructions] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [controller] = useState(() => new AbortController())
  useEffect(() => () => controller.abort(), [controller])
  useEffect(() => {
    const controller = new AbortController()
    request('accounting', controller.signal, undefined, state.sessionId).then(r => r.json()).then(data => {
      if (controller.signal.aborted) return
      setStats(data)
      setUnavailable(false)
    }).catch(() => {
      if (!controller.signal.aborted) setUnavailable(true)
    })
    return () => controller.abort()
  }, [state.sessionId, state.busy, state.messages.length])

  async function compact() {
    setPending(true)
    setError('')
    try {
      await request('compact', controller.signal, {instructions}, state.sessionId)
      if (!controller.signal.aborted) close()
    } catch (e) {
      if (!controller.signal.aborted) {
        setError(e instanceof TypeError ? '连接中断，请先查看会话中的压缩状态。' : String(e))
        setPending(false)
      }
    }
  }
  return <>
    {unavailable ? <div className="panel-note">暂时无法读取累计用量</div> : stats && <Usage stats={stats} />}
    <details className="compact-form">
      <summary>手动压缩上下文</summary>
      <label className="field">摘要要求（可选）
        <textarea value={instructions} disabled={pending} rows={2} onChange={e => setInstructions(e.target.value)}
          placeholder="例如，保留关键决策和未完成任务" />
      </label>
      <div className="compact-action">
        <span className="panel-note">压缩可能调用模型并产生费用。</span>
        <button type="button" className="secondary" disabled={pending || locked || !state.model.id || !state.messages.length}
          onClick={compact}><FoldVertical size={15} />开始压缩</button>
      </div>
      {error && <div role="alert" className="error">{error}</div>}
    </details>
  </>
}

export function CompactProgress({progress, post, connected}: {
  progress: NonNullable<Frame['compaction']>; post: Post; connected: boolean
}) {
  const title = progress.reason === 'manual' ? '正在压缩上下文' : progress.reason === 'overflow' ? '上下文超限，正在压缩' : '正在自动压缩'
  return <div className="output output-heading compact-progress" data-kind="info">
    <FoldVertical size={16} />
    <div role="status">
      <strong>{progress.cancelling ? '正在取消压缩' : title}</strong> · {progress.seconds} 秒
      {progress.tokens > 0 && ' · 已生成约 ' + progress.tokens.toLocaleString() + ' tokens'}
    </div>
    <button type="button" disabled={!connected || progress.cancelling} onClick={() => post('compact/abort', {id:progress.id})}>取消压缩</button>
  </div>
}
