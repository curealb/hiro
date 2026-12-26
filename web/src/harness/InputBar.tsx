// ui-conversation's InputBar and DraftEditor, with a local plain-text editor
// and hiro model selection in place of Cordis composer slots.
import { useEffect, useImperativeHandle, type Ref, useLayoutEffect, useRef, useState } from 'react'
import { $getRoot, CLEAR_HISTORY_COMMAND, COMMAND_PRIORITY_HIGH, createEditor, KEY_ENTER_COMMAND } from 'lexical'
import { createEmptyHistoryState, registerHistory } from '@lexical/history'
import { registerPlainText } from '@lexical/plain-text'
import { ArrowUp, ChevronDown, Cpu, Square } from 'lucide-react'
import { PermissionPicker } from '../Controls'
import type { Frame, Model, Post } from '../api'
import { ComposerContentEditable } from './ComposerContentEditable'
import css from './InputBar.module.css'

export type DraftActions = { insertCommand: (name: string) => void }

type Props = Pick<Frame,'mode' | 'permission'> & {
  ref?: Ref<DraftActions>
  modifierSend: boolean
  hero: boolean
  model: Model
  models: Model[]
  busy: string
  connected: boolean
  post: Post
  blocked: boolean
}

export function InputBar({ ref, mode, permission, hero, modifierSend, model, models, busy, connected, post, blocked }: Props) {
  const [editor] = useState(() => createEditor({ namespace: 'hiro', onError: error => { throw error } }))
  const [draft, setDraft] = useState<'empty' | 'command' | 'prompt'>('empty')
  const [sending, setSending] = useState(false)
  const pending = useRef(false)
  const submit = useRef(() => {})
  const prompt = busy === 'prompt'
  const disabled = !connected || !!busy || sending || blocked
  const canSend = !disabled && (draft === 'command' || (draft === 'prompt' && models.length > 0))
  const modelLabel = models.length === 0 ? '暂无可用模型' : model.name || model.id || '选择模型'
  const placeholder = hero ? '描述你想要构建的内容' : '给 hiro 发消息'

  useLayoutEffect(() => {
    const plain = registerPlainText(editor)
    const history = registerHistory(editor, createEmptyHistoryState(), 300)
    const changed = editor.registerUpdateListener(({ editorState }) => {
      const text = editorState.read(() => $getRoot().getTextContent())
      setDraft(text.startsWith('/') ? 'command' : text.trim() ? 'prompt' : 'empty')
    })
    const enter = editor.registerCommand(KEY_ENTER_COMMAND, event => {
      if (!event || event.shiftKey || event.isComposing || editor.isComposing() || event.keyCode === 229) return false
      if (modifierSend && !event.ctrlKey && !event.metaKey) return false
      event.preventDefault()
      if (!event.repeat) submit.current()
      return true
    }, COMMAND_PRIORITY_HIGH)
    return () => { enter(); changed(); history(); plain() }
  }, [editor, modifierSend])

  useEffect(() => {
    if (matchMedia('(pointer: fine)').matches) editor.focus()
  }, [editor])

  useImperativeHandle(ref, () => ({
    insertCommand(name) {
      editor.update(() => {
        $getRoot().selectStart().insertText('/' + name + ' ')
        $getRoot().selectEnd()
      }, {discrete: true})
      requestAnimationFrame(() => editor.focus())
    },
  }), [editor])

  async function send() {
    if (!canSend || pending.current) return
    const message = editor.getEditorState().read(() => $getRoot().getTextContent())
    if (!message.trim()) return
    pending.current = true
    setSending(true)
    if (await post('prompt', { message })) {
      editor.update(() => $getRoot().clear(), { discrete: true })
      editor.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined)
    }
    pending.current = false
    setSending(false)
    editor.focus()
  }
  useLayoutEffect(() => { submit.current = send })

  const selected = models.findIndex(m => m.id === model.id && m.provider === model.provider)
  return <div className={css.root + (hero ? ' ' + css.hero : '')}>
    <div className={css.card}>
      <div className={css.scroll}>
        <div className={css.grow}>
          <ComposerContentEditable editor={editor} editable={!sending} aria-label="消息" spellCheck={false} className={css.input} />
          {draft === 'empty' && <span className={css.placeholder}>{placeholder}</span>}
        </div>
      </div>
      <div className={css.row}>
        <div className={css.tools}>
          <PermissionPicker mode={mode} permission={permission} locked={disabled} post={post} />
        </div>
        <div className={css.trailing}>
          <label className="model-picker" title={models.length ? model.provider + '/' + model.id : modelLabel}>
            <Cpu size={15} /><span>{modelLabel}</span><ChevronDown size={13} />
            <select aria-label="模型" disabled={disabled || !models.length} value={selected}
              onChange={e => post('model', models[Number(e.target.value)])}>
              {selected < 0 && <option value="-1" disabled>{modelLabel}</option>}
              {models.map((m, i) => <option key={i} value={i}>{m.provider} / {m.name || m.id}</option>)}
            </select>
          </label>
          {prompt ?
            <button type="button" className={css.primary} disabled={!connected} title="停止 (Esc)" aria-label="停止" onClick={() => post('abort')}>
              <Square size={14} fill="currentColor" />
            </button> :
            <button type="button" className={css.primary} disabled={!canSend} title={modifierSend ? '发送 (Ctrl / ⌘ + Enter)' : '发送 (Enter)，换行 (Shift+Enter)'} aria-label="发送" onClick={send}>
              <ArrowUp size={21} strokeWidth={2.3} />
            </button>}
        </div>
      </div>
    </div>
  </div>
}
