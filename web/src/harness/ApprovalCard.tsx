// Adapted from ui-approval. The hiro request ID and abortable response
// replace the slot registry, platform portal and application policy.
import { useRef, useState } from 'react'
import { ShieldQuestion } from 'lucide-react'
import type { Call, Dialog, Post } from '../api'
import css from './ApprovalPanel.module.css'

type Props = { dialog: Dialog; call?: Call; post: Post; connected: boolean }

export function ApprovalCard(props: Props) {
  return <ApprovalFlow key={props.dialog.id} {...props} />
}

function ApprovalFlow({ dialog, call, post, connected }: Props) {
  const { id, title, message, options, kind, prefill } = dialog
  const permission = kind === 'permission'
  const confirm = permission || kind === 'confirm'
  const [value, setValue] = useState(prefill ?? options?.[0] ?? '')
  const [answered, setAnswered] = useState(false)
  const waiting = useRef(false)
  async function answer(allow: boolean) {
    if (waiting.current || !connected) return
    waiting.current = true
    setAnswered(true)
    if (!await post('ui-response', { id, value, confirmed: allow, cancelled: !allow && !confirm })) {
      waiting.current = false
      setAnswered(false)
    }
  }
  const disabled = answered || !connected
  return <div className={css.root} data-approval-key={id} aria-busy={answered}>
    <div className={css.card} role="group" aria-labelledby="decision-title">
      <div className={css.strip}><ShieldQuestion size={16} />{permission ? '等待授权' : '等待回复'}</div>
      <div className={css.body} data-approval-scroll>
        <div className={css.heading}>
          <div className={css.headline} id="decision-title">{permission ? `允许执行 ${title}？` : title}</div>
        </div>
        {confirm && message && <div className={permission ? css.command : css.description}>{message}</div>}
        {permission && call?.args && <details>
          <summary>查看调用参数</summary>
          <pre>{JSON.stringify(call.args, null, 2)}</pre>
        </details>}
        {kind === 'select' && <select aria-label={title} value={value} onChange={e => setValue(e.target.value)}>
          {options?.map(option => <option key={option}>{option}</option>)}
        </select>}
        {kind === 'input' && <input aria-label={title} value={value} placeholder={message} onChange={e => setValue(e.target.value)} />}
        {kind === 'editor' && <textarea aria-label={title} rows={5} value={value} onChange={e => setValue(e.target.value)} />}
      </div>
      <div className={css.actionRow}>
        <div className={css.actions}>
          <button className={css.reject} disabled={disabled} onClick={() => answer(false)}>{confirm ? '拒绝' : '取消'}</button>
          <button className="allow" disabled={disabled || (kind === 'select' && !options?.length)} onClick={() => answer(true)}>
            {permission ? '允许一次' : '确认'}
          </button>
        </div>
      </div>
    </div>
  </div>
}
