import { Blend, Check, ChevronDown, Eye, ListChecks, ShieldCheck, ShieldQuestion } from 'lucide-react'
import type { Frame, Post } from './api'
import { Popup } from './Panel'

const modes = {
  standard: ['标准模式', '直接处理请求，按当前权限使用工具', Blend],
  plan: ['计划模式', '只读调查并给出计划，切回标准模式后实施', ListChecks],
} as const
const permissions = {
  readonly: ['只读', '仅允许读取和搜索，拒绝写入和执行命令', Eye],
  ask: ['逐次审批', '写入、编辑和命令执行前请求确认', ShieldQuestion],
  workspace: ['工作区内修改', '自动允许项目内文件编辑，命令和其他写入仍需确认', ShieldCheck],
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

export function PermissionPicker({mode,permission,post,locked}: Props) {
  const active = mode === 'plan' ? 'readonly' : permission
  const [label,note,Icon] = permissions[active] ?? permissions.ask
  return <Popup className="permission-picker" label="权限设置" above title={mode === 'plan' ? '计划模式下仅允许只读工具' : note}
    disabled={locked || mode === 'plan'} trigger={<><Icon size={16} /><span>{label}</span><ChevronDown size={13} /></>}>
    <div className="popup-label">当前会话的工具权限</div>
    {Object.entries(permissions).map(([value,[name,description,Symbol]]) =>
      <button className="control-choice" aria-label={name} key={value} onClick={() => post('settings',{key:'permission',value})}>
        <Symbol size={17} /><span>{name}<small>{description}</small></span>{value===active && <Check size={15} />}
      </button>)}
  </Popup>
}
