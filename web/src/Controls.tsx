import { Blend, Check, ChevronDown, Eye, ListChecks, ShieldAlert, ShieldCheck, ShieldQuestion } from 'lucide-react'
import { levelNames, ThinkingOptions } from './Settings'
import type { Frame, Model, Post } from './api'
import { Popup } from './Panel'

const modes = {
  standard: ['标准模式', '直接处理请求，按当前权限使用工具', Blend],
  plan: ['计划模式', '只读调查，提交计划供审批。手动切回标准模式会放弃审批', ListChecks],
} as const
const permissions = {
  readonly: ['只读', '仅允许读取和搜索，拒绝写入和执行命令', Eye],
  ask: ['逐次审批', '写入、编辑和命令执行前请求确认', ShieldQuestion],
  workspace: ['工作区内修改', '内置 Bash 在 Linux / WSL2 断网沙箱内自动执行，可写工作区和私有 /tmp。沙箱外执行需单独确认', ShieldCheck],
  full: ['完全访问', '无需逐次审批，可执行命令、修改工作区内外的文件', ShieldAlert],
} as const

type Props = Pick<Frame,'mode' | 'permission'> & {post: Post; locked: boolean}

export function ModePicker({mode,locked,post}: Omit<Props,'permission'>) {
  const [label,,Icon] = modes[mode] ?? modes.standard
  return <Popup className={'mode-picker ' + mode} label="会话模式" disabled={locked}
    trigger={<><Icon size={15} />{label}<ChevronDown size={13} /></>}>
    {Object.entries(modes).map(([value,[name,note,Symbol]]) =>
      <button className="control-choice" aria-label={name} key={value} onClick={() => post('settings',{key:'mode',value})}>
        <Symbol size={17} /><span>{name}<small>{note}</small></span>{value===mode && <Check size={15} />}
      </button>)}
  </Popup>
}

export function PermissionPicker({mode,permission,pendingPermission,runId,post,locked}: Props & Pick<Frame,'pendingPermission'|'runId'>) {
  const active = mode === 'plan' ? 'readonly' : permission
  const [label,note,Icon] = permissions[active] ?? permissions.ask
  const next = pendingPermission && permissions[pendingPermission][0]
  return <Popup className={'permission-picker ' + active} label="权限设置" above title={mode === 'plan' ? '计划模式下仅允许只读工具' : note}
    disabled={locked || mode === 'plan'} trigger={<><Icon size={16} /><span>{label}</span>{next && <small>下轮 · {next}</small>}<ChevronDown size={13} /></>}>
    <div className="popup-label">{runId ? '当前 · '+label+'，修改将在下一轮或追加消息生效' : '当前会话的工具权限'}</div>
    {next && <button onClick={() => post('settings',{key:'permission',value:permission,runId})}>撤销下轮变更</button>}
    {Object.entries(permissions).map(([value,[name,description,Symbol]]) =>
      <button className="control-choice" data-permission={value} aria-label={name} key={value} onClick={() => post('settings',{key:'permission',value,runId})}>
        <Symbol size={17} /><span>{name}<small>{description}</small></span>{value===(pendingPermission ?? active) && <Check size={15} />}
      </button>)}
  </Popup>
}

function shortCount(tokens: number) {
  if (tokens < 10000) return String(tokens)
  return tokens < 1_000_000 ? (tokens / 1000).toFixed(1) + 'k' : (tokens / 1_000_000).toFixed(1) + 'M'
}

export function ModelControls({model,models,settings,locked,post,showUsage}: Pick<Frame,'settings'|'model'> & {
  models: Model[]; locked: boolean; post: Post; showUsage: () => void
}) {
  const selected = models.findIndex(m => m.id === model.id && m.provider === model.provider)
  const modelLabel = model.name || model.id || (models.length ? '选择模型' : '暂无可用模型')
  const {usage, thinking, levels} = settings
  return <div className="model-controls">
    {usage && usage.tokens !== null && <button className="usage" aria-label="上下文用量" onClick={showUsage}
      title={'已用 ' + usage.tokens.toLocaleString('zh-CN') + ' / ' + usage.contextWindow.toLocaleString('zh-CN') + ' tokens'}>
      {shortCount(usage.tokens)}
    </button>}
    <label className="model-picker" title={models.length ? model.provider + '/' + model.id : '在设置的「模型」中管理模型菜单'}>
      <span>{modelLabel}</span>
      {levels?.length <= 1 && <ChevronDown size={13} />}
      <select aria-label="模型" disabled={locked || !models.length} value={selected}
        onChange={e => post('model', models[Number(e.target.value)])}>
        {selected < 0 && <option value="-1" disabled hidden>{modelLabel}</option>}
        {models.map((m,i) => <option key={i} value={i}>{m.provider} / {m.name || m.id}</option>)}
      </select>
    </label>
    {levels?.length > 1 && <label className="model-picker reasoning-picker" title="思考强度">
      <span>{thinking === 'off' ? levelNames.off : '思考 · ' + (levelNames[thinking] || thinking)}</span><ChevronDown size={13} />
      <select aria-label="思考强度" value={thinking} disabled={locked} onChange={e => post('settings',{key:'thinking',value:e.target.value})}>
        <ThinkingOptions settings={settings} />
      </select>
    </label>}
  </div>
}
