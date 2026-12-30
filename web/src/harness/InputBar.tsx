// ui-conversation's InputBar and DraftEditor, with a local plain-text editor
// and hiro model selection in place of Cordis composer slots.
import { useEffect, useImperativeHandle, type Ref, useLayoutEffect, useRef, useState } from 'react'
import { $getRoot, CLEAR_HISTORY_COMMAND, COMMAND_PRIORITY_HIGH, createEditor, INSERT_LINE_BREAK_COMMAND, KEY_ENTER_COMMAND } from 'lexical'
import { createEmptyHistoryState, registerHistory } from '@lexical/history'
import { registerPlainText } from '@lexical/plain-text'
import { ArrowUp, Square, Terminal, Undo2 } from 'lucide-react'
import { useSuggestions, type View } from '../Suggestions'
import { CommandChip } from '../CommandChip'
import { useAttachments } from '../Attachments'
import { ModelControls, PermissionPicker } from '../Controls'
import { inputKeys, type InputPreferences } from '../inputKeys'
import { request, type Frame, type Model, type Post, type QueuedInput, type Summary } from '../api'
import { ComposerContentEditable } from './ComposerContentEditable'
import css from './InputBar.module.css'

export type DraftActions = { insertDraft:(text:string)=>void; insertCommand: (name: string) => void }

// Keep a retrying tab identifiable after a reload without storing the draft.
function withdrawalReader() {
  const key = 'hiro-withdrawal-reader'
  let id = sessionStorage.getItem(key)
  if (!id) {
    id = crypto.getRandomValues(new Uint32Array(4)).join('-')
    sessionStorage.setItem(key,id)
  }
  return id
}

type Props = Pick<Frame,'runId' | 'sessionId' | 'transcriptId' | 'queued' | 'mode' | 'permission' | 'pendingPermission' | 'settings' | 'pluginRevision'> & {
  ref?: Ref<DraftActions>
  open: (view: View, argument?: string) => void
  input: InputPreferences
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

export function InputBar({ ref, sessionId, transcriptId, runId, queued = [], sessions, settings, open, pluginRevision, mode, permission, pendingPermission, hero, input, model, models, hasModels, busy, connected, post, blocked }: Props) {
  const {sendKey, streamingBehavior} = input
  const keys = inputKeys(input)
  const [editor] = useState(() => createEditor({ namespace: 'hiro', onError: error => { throw error } }))
  const [draft, setDraft] = useState<'empty' | 'command' | 'prompt' | '!' | '!!'>('empty')
  const [sending, setSending] = useState(false)
  const files = useAttachments(sending)
  const pending = useRef(false)
  const activeTranscript = useRef('')
  const [restored, setRestored] = useState<Record<string,string>>({})
  useLayoutEffect(() => {
    activeTranscript.current = transcriptId
    return () => { activeTranscript.current = '' }
  }, [transcriptId])
  const submit = useRef<(mode:QueuedInput['mode']) => void>(() => {})
  const prompt = busy === 'prompt'
  const shell = draft === '!' || draft === '!!'
  const queueing = !!runId && (prompt || busy === 'compact')
  const locked = !connected || !!busy || sending || blocked
  const disabled = !connected || sending || (!queueing && (!!busy || blocked))
  const suggestions = useSuggestions(editor, pluginRevision, open, disabled || shell, sessions, files.addReference)
  const conflict = queueing && (shell || draft === 'command') ? '指令请等本轮结束后再发送'
    : shell && files.count ? 'Bash 命令不能包含附件或引用'
    : shell && (mode === 'plan' || permission === 'readonly') ? '当前为只读模式，不能执行 Bash 命令'
    : files.count && draft === 'command' ? '请将附件和斜杠指令分开发送'
    : files.hasImage && !model.images ? '当前模型不支持图片，请切换模型或移除图片' : ''
  const canSend = !disabled && !conflict && (shell || draft === 'command' || ((draft === 'prompt' || files.count > 0) && hasModels))
  const placeholder = queueing ? keys.send + (streamingBehavior === 'followUp' ? ' 追加到任务结束后' : ' 引导当前任务')
    : (hero ? '描述你想要构建的内容' : '给 hiro 发消息') + '，/ 调用指令，@ 文件或对话'

  useLayoutEffect(() => {
    const plain = registerPlainText(editor)
    const history = registerHistory(editor, createEmptyHistoryState(), 300)
    const changed = editor.registerUpdateListener(({ editorState }) => {
      const text = editorState.read(() => $getRoot().getTextContent()).trim()
      if (text.startsWith('!') && text !== '!' && text !== '!!') setDraft(text.startsWith('!!') ? '!!' : '!')
      else setDraft(text.startsWith('/') ? 'command' : text ? 'prompt' : 'empty')
    })
    return () => { changed(); history(); plain() }
  }, [editor])

  useLayoutEffect(() => editor.registerCommand(KEY_ENTER_COMMAND, event => {
    if (!event || event.isComposing || editor.isComposing() || event.keyCode === 229) return false
    const modified = event.ctrlKey || event.metaKey
    let mode = streamingBehavior
    if (event.shiftKey) {
      if (!queueing || !modified || event.altKey) return false
      mode = mode === 'followUp' ? 'steer' : 'followUp'
    } else if (queueing && event.altKey) {
      mode = 'followUp'
    } else if (modified !== (sendKey === 'modifier')) {
      if (!modified) return false
      // Some browsers have no native line break for Ctrl/Cmd + Enter.
      event.preventDefault()
      return editor.dispatchCommand(INSERT_LINE_BREAK_COMMAND, false)
    }
    event.preventDefault()
    if (!event.repeat) submit.current(mode)
    return true
  }, COMMAND_PRIORITY_HIGH), [editor, sendKey, streamingBehavior, queueing])

  useEffect(() => {
    if (matchMedia('(pointer: fine)').matches) editor.focus()
  }, [editor])

  useImperativeHandle(ref, () => ({
    insertDraft(text) {
      editor.update(() => {
        const root = $getRoot()
        root.selectStart().insertText(text + (root.getTextContent() ? '\n\n' : ''))
        root.selectEnd()
      }, {discrete:true})
      requestAnimationFrame(() => editor.focus())
    },
    insertCommand(name) {
      editor.update(() => {
        $getRoot().selectStart().insertText('/' + name + ' ')
        $getRoot().selectEnd()
      }, {discrete: true})
      requestAnimationFrame(() => editor.focus())
    },
  }), [editor])

  async function send(behavior:QueuedInput['mode'] = streamingBehavior) {
    if (!canSend || pending.current) return
    const message = editor.getEditorState().read(() => $getRoot().getTextContent())
    if (!message.trim() && !files.count) return
    if (suggestions.localCommand(message.trimStart())) return
    pending.current = true
    setSending(true)
    try {
      const delivery = queueing ? {streamingBehavior:behavior, runId} : shell ? {shellPermission:permission} : {}
      if (await post('prompt', { ...delivery, message, attachments: await files.read(), references: files.references })) {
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

  async function withdraw(item:QueuedInput) {
    if (!connected || pending.current) return
    let receipt = restored[item.id]
    if (!receipt && item.files && files.count) {
      files.setError('请先处理输入框中的附件，再撤回带附件的消息')
      return
    }
    pending.current = true
    setSending(true)
    try {
      if (!receipt) {
        const reply = await request('queue/withdraw', undefined, {id:item.id,reader:withdrawalReader()}, sessionId)
        const draft = await reply.json()
        if (activeTranscript.current !== transcriptId) return
        if (item.files) files.restore(draft.attachments ?? [], draft.references ?? [])
        if (draft.message) editor.update(() => {
          const root = $getRoot()
          const current = root.getTextContent()
          root.selectStart().insertRawText(draft.message + (current ? '\n\n' : ''))
          root.selectEnd()
        }, {discrete: true})
        receipt = draft.receipt
      }
      await request('queue/withdraw', undefined, {id:item.id,receipt}, sessionId)
      if (restored[item.id]) setRestored(current => {
        const next = {...current}
        delete next[item.id]
        return next
      })
      files.setError('')
    } catch (err) {
      if (receipt) {
        // A failed acknowledgement must not insert the same contents again.
        setRestored(current => ({...current, [item.id]:receipt}))
        files.setError('已取回草稿。若消息仍在队列中，请再次确认取回。')
      } else {
        files.setError(err instanceof TypeError ? '连接中断，请核对队列并重试撤回。' : String(err))
      }
    } finally {
      pending.current = false
      setSending(false)
      requestAnimationFrame(() => editor.focus())
    }
  }

  return <div className={css.root + (hero ? ' ' + css.hero : '')}>
    {queued.length > 0 && <div className={css.queue} role="list" aria-label="待处理消息">
      {queued.map(item => <div key={item.id} role="listitem">
        <strong>{item.paused ? '未发送' : item.mode === 'steer' ? '引导' : '追加'}</strong>
        <span title={item.text}>{item.text || '附件消息'}</span>
        {item.files ? <small>{item.files} 个附件</small> : null}
        <button type="button" disabled={!connected || sending} title="撤回到输入框"
          onClick={() => withdraw(item)}><Undo2 size={14} />{restored[item.id] ? '确认取回' : '撤回'}</button>
      </div>)}
    </div>}
    <div className={css.card} data-dragging={files.drag} onKeyDownCapture={e => {
      if (e.altKey && e.key === 'ArrowUp' && queued.length && !e.nativeEvent.isComposing) {
        e.preventDefault()
        if (!e.repeat) void withdraw(queued[queued.length-1])
      } else suggestions.onKeyDown(e)
    }}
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
      {shell && !conflict && <div className="bash-hint"><Terminal size={14} />
        {draft === '!!' ? '命令和输出保存在本地会话中，不发送给模型' : '命令和输出将加入模型上下文，改用 !! 可排除'}
      </div>}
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
          <PermissionPicker mode={mode} permission={permission} pendingPermission={pendingPermission}
            runId={prompt ? runId : undefined} locked={locked && !(connected && prompt && runId && !sending)} post={post} />
        </div>
        <div className={css.trailing}>
          {queueing && <div className={css.actions}>
            <button type="button" disabled={!canSend} title={'当前工具执行完后引导下一步 (' + keys.steer + ')'} onClick={() => send('steer')}>引导</button>
            <button type="button" disabled={!canSend} title={'当前任务完成后发送 (' + keys.followUp + ' 或 Alt + Enter)'} onClick={() => send('followUp')}>追加</button>
          </div>}
          <ModelControls model={model} models={models} settings={settings} locked={locked} post={post} showUsage={() => open('info')} />
          {prompt || busy === 'bash' ?
            <button type="button" className={css.primary} disabled={!connected || !runId} title="停止 (Esc)" aria-label="停止" onClick={() => post('abort',{runId})}>
              <Square size={14} fill="currentColor" />
            </button> : !queueing &&
            <button type="button" className={css.primary} disabled={!canSend} title={shell ? '执行 Bash 命令' : '发送 (' + keys.send + ')，换行 (' + keys.newline + ' 或 Shift + Enter)'} aria-label={shell ? '执行命令' : '发送'} onClick={() => send()}>
              {shell ? <Terminal size={19} /> : <ArrowUp size={21} strokeWidth={2.3} />}
            </button>}
        </div>
      </div>
    </div>
  </div>
}
