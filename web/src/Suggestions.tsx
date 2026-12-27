import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { $getRoot, $getSelection, $isRangeSelection, type LexicalEditor } from 'lexical'
import { CornerDownLeft, FileText, MessageSquare, Terminal } from 'lucide-react'
import { request, type Summary } from './api'
import type { Reference } from './Attachments'
import { useCatalog } from './Plugins'
import { CommandChip, commandKind, type CommandKind } from './CommandChip'
import type { MoreView } from './More'

export type View = MoreView | 'plugins' | 'tasks' | 'model' | 'login' | 'compaction' | 'rewind' | 'copy'
const local: Record<string, string> = {
  settings:'打开设置', plugins:'管理插件和工具', tasks:'查看自动化任务',
  tree:'切换会话分支', fork:'从提问分叉', clone:'复制当前会话', resume:'搜索历史',
  info:'会话详情与导出', shortcuts:'查看快捷键',
  session:'查看会话详情', export:'选择导出格式', import:'导入 JSONL 会话', hotkeys:'查看快捷键',
  model:'选择模型', thinking:'设置思考强度', login:'管理账号', compaction:'设置压缩策略', rewind:'查看文件回滚检查点',
  'scoped-models':'设置参与轮换的模型', logout:'移除已保存的账号凭据',
  trust:'保存项目信任决定', changelog:'查看各版本的更新日志', copy:'复制最后一条回复',
  share:'预览并确认分享会话', bug:'导出诊断报告，可附加问题描述',
}
const aliases: Partial<Record<string, View>> = {
  session:'info', hotkeys:'shortcuts', export:'info', import:'info', thinking:'model',
  'scoped-models':'model', logout:'login',
}
// These commands must be submitted, never executed by a completion click.
const actions = {
  compact:'压缩上下文，可附加摘要要求', plan:'进入计划模式，使用 /plan cancel 退出',
  new:'新建会话', name:'设置当前会话名称', reload:'重新加载插件',
}

type Choice = {label: string; value?: string; description?: string; view?: View; reference?: Reference; kind?: CommandKind}
type Completion = {value:string; label?:string; description?:string}

function Suggestions({editor, choices, active, choose, mentions, note}: {
  editor: LexicalEditor; choices: Choice[]; active: number; choose: (item: Choice) => void
  mentions:boolean; note?:string
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const menu = ref.current!
    function place() {
      const card = editor.getRootElement()?.closest('[data-dragging]')
      if (!card) return
      const box = card.getBoundingClientRect()
      const above = box.top > 240 || box.top > innerHeight - box.bottom
      menu.style.left = box.left + 'px'
      menu.style.width = Math.min(box.width, 520) + 'px'
      menu.style.bottom = above ? innerHeight - box.top + 6 + 'px' : 'auto'
      menu.style.top = above ? 'auto' : box.bottom + 6 + 'px'
      menu.style.maxHeight = Math.max(64, Math.min(300, (above ? box.top : innerHeight - box.bottom) - 16)) + 'px'
    }
    place()
    window.addEventListener('resize', place)
    window.addEventListener('scroll', place, true)
    return () => {window.removeEventListener('resize', place); window.removeEventListener('scroll', place, true)}
  },[editor])
  useLayoutEffect(() => {
    ref.current?.querySelector('[aria-selected=true]')?.scrollIntoView({block:'nearest'})
  }, [active, choices[0]?.label])
  return createPortal(<div ref={ref} id="suggestions" className="suggestions" role="listbox" aria-label={mentions ? '文件和对话' : '指令建议'}>
    {choices.map((item,idx) => <button type="button" role="option" id={'suggestion-'+idx} aria-selected={active === idx}
      key={item.reference ? item.reference.kind+item.reference.value : item.value ?? item.label}
      title={item.reference?.name ?? (item.description ? item.label+' · '+item.description : item.label)} onMouseDown={e => e.preventDefault()} onClick={() => choose(item)}>
      {item.kind ? <CommandChip label={item.label} kind={item.kind} /> : <>
        {!item.reference ? <Terminal size={15} /> : item.reference.kind === 'file' ? <FileText size={15} /> : <MessageSquare size={15} />}
        <span className={item.value && !item.description ? 'argument-value' : undefined}>{item.label}</span>
      </>}
      <small>{item.description}</small>
      {active===idx && (item.view || mentions ? <CornerDownLeft size={14} /> :
        <span className="completion-key"><kbd>Tab</kbd>补全</span>)}
    </button>)}
    {note && <div className="suggestion-note" role="status">{note}</div>}
  </div>,document.body)
}

function currentToken(text = $getRoot().getTextContent()) {
  const selection = $getSelection()
  if (!$isRangeSelection(selection) || !selection.isCollapsed() || selection.anchor.type !== 'text') return ''
  const {anchor} = selection
  if (text.startsWith('/')) {
    // A completion replaces the whole command line. Never eat text after the caret.
    const node = anchor.getNode()
    if (!node.is($getRoot().getLastDescendant()) || anchor.offset !== node.getTextContentSize()) return ''
    return /^\/[^\s/]*(?: [^\r\n]*)?$/.test(text) ? text : ''
  }
  const before = anchor.getNode().getTextContent().slice(0,anchor.offset)
  return before.match(/(?:^|\s|[\u4e00-\u9fff])(@[^@\s]*)$/u)?.[1] ?? ''
}

async function fetchChoices(token: string, revision: number, signal: AbortSignal): Promise<Choice[]> {
  if (token.startsWith('@')) {
    const response = await request('files?q='+encodeURIComponent(token.slice(1)), signal)
    const files: string[] = await response.json()
    return files.map(name => ({label:name, description:'工作区文件', reference:{kind:'file',value:name,name}}))
  }
  const space = token.indexOf(' ')
  const name = token.slice(1, space)
  const response = await request('plugins/complete', signal, {name, prefix:token.slice(space+1), revision})
  const items: Completion[] = await response.json()
  return items.map(({value,label,description}) => ({value:'/'+name+' '+value, label:label || value, description}))
}

function useRemoteChoices(token:string, revision:number) {
  const [result,setResult] = useState<{token:string; revision:number; choices:Choice[]; error?:string}>()
  useEffect(() => {
    if (!token) return
    const controller = new AbortController()
    const handle = setTimeout(async () => {
      try {
        const choices = await fetchChoices(token, revision, controller.signal)
        if (!controller.signal.aborted) setResult({token,revision,choices})
      } catch (e) {
        if (!controller.signal.aborted) setResult({token,revision,choices:[],error:e instanceof Error ? e.message : String(e)})
      }
    },100)
    return () => {clearTimeout(handle); controller.abort()}
  },[token,revision])
  return result?.token === token && result.revision === revision ? result : undefined
}

export function useSuggestions(editor: LexicalEditor, revision: number, open: (view:View, argument?:string) => void, disabled: boolean,
  sessions:Summary[], attach:(ref:Reference) => boolean) {
  const [token, setToken] = useState('')
  const [command, setCommand] = useState('')
  const [index, setIndex] = useState(0)
  const pendingTab = useRef('')
  const {catalog, error} = useCatalog(revision, !!command)
  const commands = catalog?.commands ?? []
  const current = commands.find(c => '/'+c.name === command)
  const mentions = token.startsWith('@') && !disabled
  const args = token.startsWith('/') && token.includes(' ')
  const completeArgs = args && !disabled && !!current?.completes
  const result = useRemoteChoices(mentions || completeArgs ? token : '', revision)
  const hide = () => setToken('')
  useEffect(() => editor.registerUpdateListener(({editorState}) => {
    editorState.read(() => {
      const text = $getRoot().getTextContent()
      setCommand(text.match(/^\/\S*/)?.[0] ?? '')
      setToken(currentToken(text))
    })
    setIndex(0)
  }),[editor])
  useEffect(() => {
    const root = editor.getRootElement()
    if (!root || !token) return
    const outside = (e: Event) => {
      if (e.target instanceof Element && !root.contains(e.target) && !e.target.closest('.suggestions')) hide()
    }
    document.addEventListener('pointerdown',outside)
    return () => document.removeEventListener('pointerdown',outside)
  },[editor,token])

  const localView = (name:string) => Object.hasOwn(local,name) && !commands.some(c => c.name === name)
    ? aliases[name] ?? name as View : undefined
  const needle = token.slice(1).toLowerCase()
  const choices: Choice[] = !token || disabled ? [] : mentions ? [
    ...sessions.filter(s => s.name.toLowerCase().includes(needle)).slice(0,6).map(({name,id}) => ({
      label:name, description:'对话 · 最近 20 条', reference:{kind:'session' as const,value:id,name},
    })),
    ...(result?.choices ?? []),
  ] : args ? result?.choices ?? [] : [
    ...Object.entries(actions).filter(([name]) => !commands.some(c => c.name === name))
      .map(([name,description]) => ({label:'/'+name,description,kind:'builtin' as const})),
    ...Object.entries(local).filter(([name]) => localView(name)).map(([name,description]) => ({label:'/'+name, description, view:localView(name), kind:localView(name)})),
    ...commands.map(c => ({label:'/'+c.name, description:c.description, kind:commandKind(c)})),
  ].filter(c => c.label.slice(1).toLowerCase().startsWith(needle)).slice(0,80)
  const active = Math.min(index, choices.length-1)
  const selected = choices[active]
  const target = selected?.value ?? selected?.label
  const hint = !mentions && target?.startsWith(token) ? target.slice(token.length).trimEnd() : ''
  const kind = current ? commandKind(current) : Object.hasOwn(actions,command.slice(1)) ? 'builtin' : localView(command.slice(1))
  const chip = kind ? {label:command, kind} : choices.length === 1 && selected?.kind && hint ? {label:selected.label, kind:selected.kind} : undefined
  const loading = !disabled && token.startsWith('/') && ((!catalog && !error) || (completeArgs && !result))
  const note = mentions ? !result ? '正在查找文件…' : result.error || (!choices.length ? '未找到匹配的文件或对话' : undefined)
    : token && !disabled ? result?.error || error : undefined

  function choose(item: Choice, argument?:string) {
    if (item.reference && !attach(item.reference)) return
    editor.update(() => {
      if (item.reference) {
        const selection = $getSelection()
        if ($isRangeSelection(selection) && currentToken() === token) {
          const {key,offset} = selection.anchor
          selection.anchor.set(key,offset-token.length,'text')
          selection.removeText()
        }
        return
      }
      const root = $getRoot().clear()
      if (!item.view) root.selectStart().insertText(item.value ?? item.label+' ')
    }, {discrete:true})
    if (item.reference || item.view) hide()
    if (item.view) open(item.view,argument)
    else editor.focus()
  }
  // A quick Tab may beat the response over a forwarded port.
  useEffect(() => {
    if (!pendingTab.current) return
    if (pendingTab.current !== token) pendingTab.current = ''
    else if (!loading) {
      pendingTab.current = ''
      if (selected) choose(selected)
    }
  }, [token, loading, selected])

  function onKeyDown(e: KeyboardEvent) {
    if (editor.isComposing() || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
      // Leave the native IME in control. Lexical's plain-text fallback
      // otherwise inserts a line break on the candidate confirmation key.
      if (e.key === 'Enter' || e.key === 'Escape') e.stopPropagation()
      return
    }
    if (!token || disabled || e.shiftKey || e.ctrlKey || e.metaKey || e.altKey) return
    if (!mentions && e.key === 'Enter' && (!selected || (token === target && !selected.view))) return
    if (e.key === 'Escape' || (!selected && e.key === 'Enter' && result)) hide()
    else if (!selected && loading && e.key === 'Tab') pendingTab.current = token
    else if (!selected) {
      if (e.key !== 'Enter') return
    }
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') setIndex((active + (e.key === 'ArrowUp' ? -1 : 1) + choices.length) % choices.length)
    else if (e.key === 'Tab' || e.key === 'Enter') choose(selected)
    else return
    e.stopPropagation()
    e.preventDefault()
  }
  function localCommand(message:string) {
    const parsed = /^\/(\S+)(?:\s+([\s\S]+))?$/.exec(message.trim())
    if (!parsed) return false
    const [,name,argument] = parsed
    if (argument && !['login','logout','bug'].includes(name)) return false
    const view = localView(name)
    if (!view) return false
    choose({label:message,view},argument)
    return true
  }
  return {onKeyDown, localCommand, token, hint, chip, activeId:selected ? 'suggestion-'+active : undefined, menu: !!(choices.length || note) &&
    <Suggestions editor={editor} choices={choices} active={active} choose={choose} mentions={mentions} note={note} />}
}
