// ui-conversation's InputBar and DraftEditor, with a local plain-text editor
// and hiro model selection in place of Cordis composer slots.
import { useEffect, useImperativeHandle, type Ref, useLayoutEffect, useRef, useState } from 'react'
import { $getRoot, CLEAR_HISTORY_COMMAND, COMMAND_PRIORITY_HIGH, createEditor, KEY_ENTER_COMMAND } from 'lexical'
import { createEmptyHistoryState, registerHistory } from '@lexical/history'
import { registerPlainText } from '@lexical/plain-text'
import { ArrowUp, Square } from 'lucide-react'
import { useSuggestions, type View } from '../Suggestions'
import { CommandChip } from '../CommandChip'
import { useAttachments } from '../Attachments'
import { ModelControls, PermissionPicker } from '../Controls'
import type { Frame, Model, Post, Summary } from '../api'
import { ComposerContentEditable } from './ComposerContentEditable'
import css from './InputBar.module.css'

export type DraftActions = { insertCommand: (name: string) => void }

type Props = Pick<Frame,'mode' | 'permission' | 'settings' | 'pluginRevision'> & {
  ref?: Ref<DraftActions>
  open: (view: View) => void
  modifierSend: boolean
  hero: boolean
  model: Model
  models: Model[]
  hasModels: boolean
  sessions: Summary[]
  busy: string
  connected: boolean
  post: Post
  blocked: boolean
}

export function InputBar({ ref, sessions, settings, open, pluginRevision, mode, permission, hero, modifierSend, model, models, hasModels, busy, connected, post, blocked }: Props) {
  const [editor] = useState(() => createEditor({ namespace: 'hiro', onError: error => { throw error } }))
  const [draft, setDraft] = useState<'empty' | 'command' | 'prompt'>('empty')
  const [sending, setSending] = useState(false)
  const files = useAttachments(sending)
  const pending = useRef(false)
  const submit = useRef(() => {})
  const prompt = busy === 'prompt'
  const disabled = !connected || !!busy || sending || blocked
  const suggestions = useSuggestions(editor, pluginRevision, open, disabled, sessions, files.addReference)
  const conflict = files.count && draft === 'command' ? '请将附件和斜杠指令分开发送'
    : files.hasImage && !model.images ? '当前模型不支持图片，请切换模型或移除图片' : ''
  const canSend = !disabled && !conflict && (draft === 'command' || ((draft === 'prompt' || files.count > 0) && hasModels))
  const placeholder = (hero ? '描述你想要构建的内容' : '给 hiro 发消息') + '，/ 调用指令，@ 文件或对话'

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
    if (!message.trim() && !files.count) return
    if (suggestions.localCommand(message)) return
    pending.current = true
    setSending(true)
    try {
      if (await post('prompt', { message, attachments: await files.read(), references: files.references })) {
        editor.update(() => $getRoot().clear(), { discrete: true })
        editor.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined)
        files.clear()
      }
    } catch (e) {
      files.setError(e instanceof Error ? e.message : String(e))
    } finally {
      pending.current = false
      setSending(false)
      editor.focus()
    }
  }
  useLayoutEffect(() => { submit.current = send })

  return <div className={css.root + (hero ? ' ' + css.hero : '')}>
    <div className={css.card} data-dragging={files.drag} onKeyDownCapture={suggestions.onKeyDown}
      onPasteCapture={e => {
        if (e.clipboardData.files.length) {
          e.preventDefault()
          e.stopPropagation()
          files.add(e.clipboardData.files)
        }
      }}
      onDragOver={e => {
        if (e.dataTransfer.types.includes('Files')) {
          e.preventDefault()
          files.setDrag(true)
        }
      }}
      onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) files.setDrag(false) }}
      onDropCapture={e => {
        files.setDrag(false)
        if (e.dataTransfer.files.length) {
          e.preventDefault()
          e.stopPropagation()
          files.add(e.dataTransfer.files)
        }
      }}>
      {suggestions.menu}
      {files.preview}
      {conflict && <div className="attachment-note error" role="alert">{conflict}</div>}
      <div className={css.scroll}>
        <div className={css.grow}>
          {suggestions.chip && <CommandChip {...suggestions.chip} draft />}
          <ComposerContentEditable editor={editor} editable={!sending} aria-label="消息" spellCheck={false} className={css.input}
            aria-autocomplete="both" aria-controls={suggestions.menu ? 'suggestions' : undefined}
            aria-activedescendant={suggestions.activeId} />
          {suggestions.hint && <span className={css.completion} aria-hidden="true">
            <span>{suggestions.token}</span><span>{suggestions.hint}</span>
          </span>}
          {draft === 'empty' && <span className={css.placeholder}>{placeholder}</span>}
        </div>
      </div>
      <div className={css.row}>
        <div className={css.tools}>
          {files.button}
          <PermissionPicker mode={mode} permission={permission} locked={disabled} post={post} />
        </div>
        <div className={css.trailing}>
          <ModelControls model={model} models={models} settings={settings} locked={disabled} post={post} showUsage={() => open('info')} />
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
