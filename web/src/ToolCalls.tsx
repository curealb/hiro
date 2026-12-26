import { useState, type ComponentProps } from 'react'
import { Check, CircleAlert, Clock3, ListChecks, Mail, Send, UsersRound, type LucideIcon } from 'lucide-react'
import type { Call, Result } from './api'
import { DisclosureRow } from './harness/DisclosureRow'
import { ToolRow } from './harness/ToolRow'
import css from './ToolCalls.module.css'

type Props = {
  calls: Call[]
  pending: Map<string, Call>
  results: Map<Call, Result>
  tools?: Record<string, Result>
  waiting?: string
  busy: boolean
  expandTools: boolean
}

type Row = ComponentProps<typeof ToolRow>
type Summary = [LucideIcon, string, string]
const summaries: Record<string, Summary> = {
  spawn_agent: [UsersRound, '启动', '个子代理'],
  send_message: [Send, '发送', '条消息'],
  wait_agent: [Clock3, '等待', '个结果'],
  read_mailbox: [Mail, '查看收件箱', '次'],
  followup_task: [UsersRound, '继续', '个任务'],
  interrupt_agent: [UsersRound, '中断', '个子代理'],
  close_agent: [UsersRound, '关闭', '个子代理'],
  list_agents: [UsersRound, '查看子代理', '次'],
  task_create: [ListChecks, '创建', '个任务'],
  task_get: [ListChecks, '查看', '个任务'],
  task_list: [ListChecks, '查看任务列表', '次'],
  task_update: [ListChecks, '更新', '个任务'],
}

function target({call, result}: Row) {
  if (typeof call.args?.id === 'string') return call.args.id
  if (call.name === 'spawn_agent' && result?.output && !result.failed) {
    try {
      const id = JSON.parse(result.output)?.id
      if (typeof id === 'string') return id
    } catch { /* Incomplete or truncated output still has its own tool row. */ }
  }
}

function Batch({rows}: {rows: Row[]}) {
  const [Icon, verb, unit] = summaries[rows[0].call.name]
  const ids = [...new Set(rows.map(target).filter(Boolean))].join('、')
  const waiting = rows.some(r => r.waiting)
  const failed = rows.filter(r => r.result?.failed).length
  const stopped = rows.filter(r => !r.result && !r.busy).length
  const pending = rows.filter(r => r.busy && (!r.result || r.result.running)).length
  const issues = [waiting && '等待授权', failed && `${failed} 失败`, stopped && `${stopped} 已停止`].filter(Boolean).join(' · ')
  const [expanded, setExpanded] = useState(rows[0].initialOpen)
  const [dismissed, setDismissed] = useState('')
  const open = expanded || issues !== dismissed && !!issues
  return <DisclosureRow icon={<Icon />} title={`${verb} ${rows.length} ${unit}`} expandable expandOnRowClick
    open={open} onToggle={() => { setExpanded(!open); setDismissed(issues) }}
    running={!!pending && !issues}
    collapsedContent={ids && <span className={css.ids}>{ids}</span>}
    headerAccessory={<span className="tool-state">
      {issues ? <span className={css.alert}><CircleAlert size={13} />{issues}</span>
        : pending ? `进行中 · ${rows.length - pending}/${rows.length}` : <><Check size={13} />完成</>}
    </span>}>
    <div className={css.calls}>
      {rows.map(row => <ToolRow key={row.call.id} {...row} />)}
    </div>
  </DisclosureRow>
}

export function ToolCalls({calls, pending, results, tools, waiting, busy, expandTools}: Props) {
  // Keep the same call identity even if a provider reuses an ID in a later turn.
  const groups: Row[][] = []
  for (const call of calls) {
    const active = pending.get(call.id) === call
    const row = {call, result:active ? tools?.[call.id] : results.get(call),
      busy:active && busy, waiting:active && call.id === waiting, initialOpen:expandTools}
    const last = groups.at(-1)
    if (last && last[0].call.name === call.name && Object.hasOwn(summaries, call.name)) last.push(row)
    else groups.push([row])
  }
  return groups.map(rows => {
    const key = rows[0].call.id + String(expandTools)
    return rows.length === 1 ? <ToolRow key={key} {...rows[0]} /> : <Batch key={key} rows={rows} />
  })
}
