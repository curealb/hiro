import { Check, ChevronDown, CircleAlert, CircleCheck, FileText, Info, Terminal, TriangleAlert, X } from 'lucide-react'
import type { Frame } from './api'
import { CopyButton } from './Chat'
import { CommandChip } from './CommandChip'

const kinds = {
  info: { icon: Info, title: '输出' },
  warning: { icon: TriangleAlert, title: '提醒' },
  success: { icon: CircleCheck, title: '完成' },
  error: { icon: CircleAlert, title: '错误' },
}
const promptTitle = <><span className="output-provider">DeepSeek </span>系统提示词</>
const mode = <span title="Pure Mode">纯净模式</span>
const purgeLabels: Record<string, string> = {
  '/purge help': '查看指令帮助',
  '/purge status': '查看启用状态和当前模板',
  '/purge deepseek list': '列出模板，标记当前选择',
  '/purge deepseek use <name>': '按名称选择模板，省略 .md 后缀',
  '/purge deepseek source <path>': '指定自定义模板路径',
  '/purge deepseek on': '从下一次 DeepSeek 请求开始使用所选模板',
  '/purge deepseek off': '恢复默认系统提示词',
}

// Only format complete, aligned command tables. Other extension output stays verbatim.
function commandHelp(text: string) {
  const [table, ...notes] = text.split(/\r?\n\r?\n/)
  const lines = table.split(/\r?\n/)
  const title = lines[0].startsWith('/') ? '指令帮助' : lines.shift()
  const rows = []
  for (const line of lines) {
    const match = line.match(/^(\/\S+.*?)\s{2,}(\S.*)$/)
    if (!match) return
    rows.push({ usage: match[1], description: match[2] })
  }
  if (rows.length) return { title, rows, notes: notes.join('\n\n') }
}

function templates(text: string) {
  const empty = 'No DeepSeek prompts in '
  if (text.startsWith(empty)) return <div className="output-path">此目录下暂无模板<code>{text.slice(empty.length)}</code></div>
  return <ul className="output-templates">
    {text.split(/\r?\n/).map((line, index) => {
      const selected = line.startsWith('* ')
      return <li key={index} data-selected={selected}>
        <FileText size={15} /><span>{selected ? line.slice(2) : line}</span>
        {selected && <small><Check size={14} />当前选择</small>}
      </li>
    })}
  </ul>
}

function commandOutput(command: string, text: string) {
  if (command === '/mcp') {
    const empty = text.match(/^No MCP servers configured\. Add them to (.+) or (.+\/mcp\.json)\.$/)
    return {
      title: 'MCP 服务器',
      badge: empty && <small>尚未配置</small>,
      body: empty ? <div className="output-path">将服务器配置写入以下任一文件
        <code>{empty[1]}</code><code>{empty[2]}</code>
      </div> : <pre>{text}</pre>,
    }
  }
  if (command === '/purge deepseek list') return { title: <><span className="output-provider">DeepSeek </span>提示词模板</>, body: templates(text) }
  const status = command === '/purge' && text.match(/^DeepSeek (on|off) \(strict\)\r?\nPrompt file: (.+)$/)
  if (status) return {
    title: promptTitle,
    badge: <small data-enabled={status[1] === 'on'}>{status[1] === 'on' ? '已启用' : '未启用'}</small>,
    body: <div className="output-path">模板文件 · {mode}<code>{status[2]}</code></div>,
  }
  const help = commandHelp(text)
  if (!help) return { title: '指令输出', body: <pre>{text}</pre> }
  const purge = command === '/purge help'
  return {
    title: purge ? promptTitle : help.title,
    badge: purge && <small>{mode}</small>,
    body: <>
      <dl className="output-help">
        {help.rows.map(({usage, description}) => <div key={usage}>
          <dt><code>{usage}</code></dt>
          <dd>{purge ? purgeLabels[usage] ?? description : description}</dd>
        </div>)}
      </dl>
      {help.notes && <details className="output-notes" onToggle={e => {
        if (e.currentTarget.open) e.currentTarget.scrollIntoView({block: 'nearest'})
      }}>
        <summary>{purge && <span>按 <kbd>Tab</kbd> 补全指令、模板名或路径</span>}使用说明 <ChevronDown size={14} /></summary>
        {purge ? <p>将 .md 模板放入 Agent 目录下的 <code>purge/deepseek/</code>。模板选择和启用状态分别保存。纯净模式会跳过 YAML 文件头，用模板正文替换默认系统提示词，并保留当前工作目录。</p>
          : <p>{help.notes}</p>}
      </details>}
    </>,
  }
}

type Props = Pick<Frame, 'command'> & { text: string; kind?: keyof typeof kinds; close?: () => void }

export function Output({ text, kind = 'info', command, close }: Props) {
  const {icon: Icon, title} = kinds[kind] ?? kinds.info
  const result = command && kind === 'info' ? commandOutput(command, text) : null
  const expanded = !!result || text.includes('\n')
  const role = kind === 'error' || kind === 'warning' ? 'alert' : 'status'
  return <div className="output" role={role} data-kind={kind}>
    <div className="output-heading">
      {command ? <CommandChip label={command.split(' ')[0]} kind={command === '/mcp' ? 'mcp' : 'plugin'} /> : expanded && kind === 'info' ? <Terminal size={16} /> : <Icon size={16} />}
      {expanded ? <>
        <strong>{result?.title ?? title}</strong>
        {result?.badge}
        <CopyButton text={text} />
      </> : <span className="output-message">{text}</span>}
      {close && <button className="icon" aria-label="关闭提示" onClick={close}><X /></button>}
    </div>
    {expanded && <div className="output-body">{result?.body ?? <pre>{text}</pre>}</div>}
  </div>
}
