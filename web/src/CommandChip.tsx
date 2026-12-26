import { Blocks, Clock3, FileText, Info, Keyboard, Network, Puzzle, Settings, Sparkles } from 'lucide-react'

const badges = {
  plugin: [Puzzle, '插件'],
  skill: [Sparkles, '技能'],
  prompt: [FileText, '模板'],
  mcp: [Network, 'MCP'],
  settings: [Settings, '设置'],
  plugins: [Blocks, '插件管理'],
  tasks: [Clock3, '自动化任务'],
  info: [Info, '会话详情'],
  shortcuts: [Keyboard, '快捷键'],
} as const

export type CommandKind = keyof typeof badges

export function commandKind({source, mcp}: {source?:string; mcp?:boolean}): CommandKind {
  if (source === 'skill' || source === 'prompt') return source
  return mcp ? 'mcp' : 'plugin'
}

export function CommandChip({label, kind, draft}: {label: string; kind: CommandKind; draft?: boolean}) {
  const [Icon, category] = badges[kind]
  return <span className={'command-chip '+kind+'-chip'} aria-hidden={draft || undefined}>
    <Icon size={14} aria-label={category} /><span>{label}</span>
  </span>
}
