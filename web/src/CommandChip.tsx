import { Blocks, Brain, Bug, Clock3, Copy, FileText, GitBranch, GitFork, History, Info, Keyboard, Network, Puzzle, Settings, Share2, ShieldCheck, Sparkles, Terminal, User } from 'lucide-react'

const badges = {
  builtin: [Terminal, '会话指令'],
  model: [Brain, '模型'],
  login: [User, '账号'],
  compaction: [Settings, '上下文'],
  rewind: [History, '文件回滚'],
  plugin: [Puzzle, '插件'],
  skill: [Sparkles, '技能'],
  prompt: [FileText, '模板'],
  mcp: [Network, 'MCP'],
  settings: [Settings, '设置'],
  plugins: [Blocks, '插件管理'],
  tasks: [Clock3, '自动化任务'],
  tree: [GitBranch, '会话分支'],
  fork: [GitFork, '从提问分叉'],
  clone: [Copy, '复制当前会话'],
  resume: [History, '搜索历史'],
  trust: [ShieldCheck, '项目信任'],
  share: [Share2, '分享会话'],
  bug: [Bug, '诊断报告'],
  changelog: [FileText, '更新日志'],
  copy: [Copy, '复制回复'],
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
