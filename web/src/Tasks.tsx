import { useEffect, useState } from 'react'
import { CalendarClock, CirclePause, CirclePlay, Clock3, Folder, Pencil, Play, Plus, Square, Trash2 } from 'lucide-react'
import { request, type Frame, type Model, type Post } from './api'
import { Panel } from './Panel'
import { projectName } from './Workspaces'

type Spec = {
  name: string; prompt: string; workspace: string; model: string; schedule: 'once' | 'daily' | 'interval'
  minutes?: number; start: number; zone?: string
}
type Task = Spec & {
  id: string; enabled: boolean; next: number; state: string; last?: number; sessionId?: string
  lastWorkspace?: string; error?: string
}
type Draft = {id?: string; spec: Spec}
const statuses: Record<string, string> = {queued:'排队中', running:'运行中', done:'已完成', failed:'运行失败', cancelled:'已停止'}
const format = (n: number) => new Date(n).toLocaleString('zh-CN', {dateStyle:'short',timeStyle:'short'})
const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone

function inputTime(n: number) {
  if (!n) return ''
  const date = new Date(n)
  return new Date(n - date.getTimezoneOffset() * 60000).toISOString().slice(0,16)
}

function describe(task: Task) {
  if (task.schedule === 'interval') return '每 ' + task.minutes + ' 分钟'
  if (task.schedule === 'once') return '单次 · ' + format(task.start)
  const time = new Date(task.start).toLocaleTimeString('zh-CN', {hour:'2-digit',minute:'2-digit',timeZone:task.zone})
  return '每天 ' + time + (task.zone === localZone ? '' : ' · ' + task.zone)
}

type Props = {
  hidden: Set<string>
  state: Frame; post: Post; models: Model[]; locked: boolean; close: () => void; onChoose: () => void
}

export function TasksPanel({state, models, hidden, post, locked, close, onChoose}: Props) {
  const [tasks, setTasks] = useState<Task[]>()
  const [draft,setDraft] = useState<Draft>()
  const [removing,setRemoving] = useState('')
  const [error,setError] = useState('')
  const [pending,setPending] = useState(false)
  useEffect(() => {
    const controller = new AbortController()
    request('tasks',controller.signal).then(r => r.json()).then(data => {
      if (!controller.signal.aborted) setTasks(data)
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [state.taskRevision])

  async function change(action: string, id?: string, spec?: Spec) {
    setError('')
    setPending(true)
    try {
      await request('tasks',undefined,{action,id,spec},state.sessionId)
      setDraft(undefined)
      setRemoving('')
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setPending(false)
    }
  }
  const edit = (item?: Task) => {
    setError('')
    setRemoving('')
    const {name, prompt, workspace, model, schedule, minutes, start, zone}: Spec = item ?? {
      name:'', prompt:'', workspace:state.cwd, model:state.model.provider + '/' + state.model.id,
      schedule:'daily', minutes:60, start: Math.ceil((Date.now()+300_000)/60000)*60000, zone:localZone,
    }
    setDraft({id:item?.id, spec:{name,prompt,workspace,model,schedule,minutes,start,zone}})
  }
  const view = async (job:Task) => {
    const action = state.workspaces.some(w => w.path === job.lastWorkspace) ? 'activate' : 'add'
    if (await post('workspaces',{action, path:job.lastWorkspace, sessionId:job.sessionId})) {
      close()
      onChoose()
    }
  }
  const cancel = () => { setDraft(undefined); setError('') }
  if (draft) {
    const {spec,id}=draft
    const patch = (updates: Partial<Spec>) => setDraft({id,spec:{...spec,...updates}})
    const validModel = models.some(m => m.provider + '/' + m.id === spec.model)
    return <Panel title={id ? '编辑任务' : '新建任务'} close={cancel} className="task-panel">
      <form className="panel-form" onSubmit={e => {e.preventDefault(); void change('save',id,spec)}}>
        <label className="field">任务名称<input required aria-label="任务名称" maxLength={80} value={spec.name}
          placeholder="例如，每日项目进展" onChange={e => patch({name:e.target.value})} /></label>
        <label className="field">任务内容<textarea required aria-label="任务内容" rows={4} value={spec.prompt}
          placeholder="描述要定期完成的工作" onChange={e => patch({prompt:e.target.value})} /></label>
        <div className="task-fields">
          <label className="field">工作区<select value={spec.workspace} onChange={e => patch({workspace:e.target.value})}>
            {!state.workspaces.some(w => w.path === spec.workspace) && <option disabled value={spec.workspace}>请重新选择工作区</option>}
            {state.workspaces.map(w => <option key={w.path} title={w.path} value={w.path}>{projectName(w)}</option>)}
          </select></label>
          <label className="field">运行模型<select value={spec.model} onChange={e => patch({model:e.target.value})}>
            {!validModel && <option value={spec.model} disabled>请选择可用模型</option>}
            {models.map(m => {
              const key = m.provider + '/' + m.id
              return (!hidden.has(key) || spec.model === key) && <option key={key} hidden={hidden.has(key)} value={key}>{m.provider} / {m.name || m.id}</option>
            })}
          </select></label>
        </div>
        <div className="task-fields">
          <label className="field">运行频率<select aria-label="运行频率" value={spec.schedule}
            onChange={e => patch({schedule:e.target.value as Spec['schedule'], minutes:spec.minutes || 60})}>
            <option value="once">仅一次</option>
            <option value="daily">每天</option>
            <option value="interval">固定间隔</option>
          </select></label>
          <label className="field">开始时间<input type="datetime-local" value={inputTime(spec.start)} required
            onChange={e => patch({start:new Date(e.target.value).getTime() || 0,zone:localZone})} /></label>
        </div>
        {spec.schedule === 'interval' && <label className="field">间隔分钟数
          <input type="number" min={1} max={10080} required value={spec.minutes || ''} onChange={e => patch({minutes:Number(e.target.value)})} />
        </label>}
        <div className="panel-note">按 {spec.zone || localZone} 时间运行。保存后启用，每次使用独立会话和只读工具，可能消耗模型额度。</div>
        {error && <div className="error" role="alert">{error}</div>}
        <div className="panel-buttons">
          <button type="button" className="secondary" onClick={cancel}>取消</button>
          <button className="primary" disabled={pending || !validModel || !spec.name.trim() || !spec.prompt.trim()}>保存任务</button>
        </div>
      </form>
    </Panel>
  }

  return <Panel title="自动化任务" className="task-panel" close={close}>
    <div className="task-top">
      <div className="panel-note">仅在 Hiro Web 服务运行时执行，关闭浏览器不影响任务。</div>
      <button className="primary" disabled={!tasks} onClick={() => edit()}><Plus size={16} />新建任务</button>
    </div>
    {error && <div role="alert" className="error plugin-note">{error}</div>}
    <div className="task-list">
      {!tasks?.length && !error && <div className="no-tasks">
        <CalendarClock size={32} /><span>{tasks ? '还没有自动化任务' : '正在读取…'}</span>
      </div>}
      {tasks?.map(job => {
        const running = job.state === 'running' || job.state === 'queued'
        return <div className="task" key={job.id}>
          <div className="task-summary">
            <strong>{job.name}</strong>
            <span className="task-state" data-state={job.state}>{statuses[job.state] || (job.enabled ? '等待运行' : '已暂停')}</span>
          </div>
          <div className="panel-note task-description">{job.prompt}</div>
          <div className="task-meta"><Folder size={14} />
            <span title={job.workspace}>{projectName(state.workspaces.find(w => w.path === job.workspace) ?? {path:job.workspace})}</span>
            <Clock3 size={14} />{describe(job)}
          </div>
          <div className="panel-note">{job.enabled ? '下次运行 ' + format(job.next) : job.schedule === 'once' && job.last ? '单次任务已结束' : '已暂停'}</div>
          {job.error && <div className="error">{job.error}</div>}
          {removing === job.id ? <div className="task-controls">
            <span className="panel-note">删除任务会保留历史会话。</span>
            <button className="secondary" onClick={() => setRemoving('')}>取消</button>
            <button className="primary danger" disabled={pending} onClick={() => change('remove',job.id)}>确认删除</button>
          </div> : <div className="task-controls">
            {job.last && <span className="panel-note">上次 {format(job.last)}</span>}
            {job.sessionId && !running && <button className="task-link" disabled={locked} onClick={() => view(job)}>查看会话</button>}
            <div className="task-actions">
              <button className="icon" disabled={pending} aria-label={running ? '停止任务' : '立即运行'} title={running ? '停止任务' : '立即运行'}
                onClick={() => change(running ? 'cancel' : 'run',job.id)}>{running ? <Square /> : <Play />}</button>
              {!running && <>
                {!(job.schedule === 'once' && !job.enabled && job.last) && <button className="icon" disabled={pending}
                  title={job.enabled ? '暂停任务' : '启用任务'} aria-label={job.enabled ? '暂停任务' : '启用任务'}
                  onClick={() => change(job.enabled ? 'pause' : 'resume',job.id)}>{job.enabled ? <CirclePause /> : <CirclePlay />}</button>}
                <button className="icon" disabled={pending} title="编辑任务" aria-label="编辑任务" onClick={() => edit(job)}><Pencil /></button>
                <button className="icon" disabled={pending} title="删除任务" aria-label="删除任务" onClick={() => setRemoving(job.id)}><Trash2 /></button>
              </>}
            </div>
          </div>}
        </div>
      })}
    </div>
  </Panel>
}
