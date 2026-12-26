// ui-tool's disclosure and input/output card, fed by hiro tool calls.
import { memo, useState } from 'react'
import { Check, CircleX, FilePenLine, FileText, Terminal, Wrench } from 'lucide-react'
import type { Call, Result } from '../api'
import { DisclosureRow } from './DisclosureRow'
import { TextShimmer } from './TextShimmer'
import css from './ToolRow.module.css'

export const ToolRow = memo(function ToolRow({ call, result, busy, waiting, initialOpen }: { initialOpen: boolean; call: Call; result?: Result; busy: boolean; waiting: boolean }) {
  const [open, setOpen] = useState(initialOpen)
  const { name, args } = call
  const Icon = name === 'bash' ? Terminal : name === 'read' ? FileText : name === 'write' || name === 'edit' ? FilePenLine : Wrench
  const running = busy && (!result || !!result.running)
  const subject = args?.command ?? args?.path ?? args?.pattern ?? args?.query
  const summary = typeof subject === 'string' ? subject : ''
  const label = waiting ? '等待授权' : running ? (result ? '执行中' : '等待中') : !result ? '已停止' : result.failed ? '失败' : '完成'
  return <DisclosureRow icon={<Icon />} title={name} open={open} expandable expandOnRowClick keepContentWhenOpen
    className={css.root} onToggle={() => setOpen(!open)} running={running && !waiting}
    collapsedContent={summary && <><span className={css.sep} /><TextShimmer className={css.summary}>{summary}</TextShimmer></>}
    headerAccessory={<span className={'tool-state ' + (result?.failed ? css.errorSummary : '')}>
      {result && !running && (result.failed ? <CircleX size={13} /> : <Check size={13} />)}
      {label}{result?.duration != null && ` · ${result.duration} ms`}
    </span>}>
    <div className={css.bodyWrap}>
      <div className={css.ioCard}>
        {args && <div className={css.ioSection}>
          <span className={css.ioLabel}>输入</span>
          <span className={css.ioText}>{JSON.stringify(args, null, 2)}</span>
        </div>}
        {args && result && <div className={css.ioDivider} />}
        {result && <div className={css.ioSection}>
          <span className={css.ioLabel}>输出</span>
          <span className={css.ioText} data-error={result.failed || undefined}>{result.output || (running ? '…' : '无输出')}</span>
        </div>}
      </div>
    </div>
  </DisclosureRow>
})
