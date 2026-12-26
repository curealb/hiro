import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { $getRoot, type LexicalEditor } from 'lexical'
import { CornerDownLeft, Terminal } from 'lucide-react'
import { useCatalog } from './Plugins'
import type { MoreView } from './More'

export type View = MoreView | 'plugins' | 'tasks'
const local: Record<string, string> = {
  settings:'打开设置', plugins:'管理插件和工具', tasks:'查看自动化任务',
  info:'会话详情与导出', shortcuts:'查看快捷键',
}

type Choice = {label: string; description?: string; view?: View}

function Suggestions({editor, choices, active, choose}: {
  editor: LexicalEditor; choices: Choice[]; active: number; choose: (item: Choice) => void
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
  return createPortal(<div ref={ref} className="suggestions" role="listbox" aria-label="指令建议">
    {choices.map((item,idx) => <button type="button" role="option" aria-selected={active === idx} key={item.label}
      title={item.description} onMouseDown={e => e.preventDefault()} onClick={() => choose(item)}>
      <Terminal size={15} /><span>{item.label}</span><small>{item.description}</small>
      {active===idx && <CornerDownLeft size={14} />}
    </button>)}
  </div>,document.body)
}

export function useSuggestions(editor: LexicalEditor, revision: number, open: (view:View) => void, disabled: boolean) {
  const [token, setToken] = useState('')
  const [index, setIndex] = useState(0)
  const {catalog} = useCatalog(revision, token.startsWith('/'))
  const hide = () => setToken('')
  useEffect(() => editor.registerUpdateListener(({editorState}) => {
    const value = editorState.read(() => $getRoot().getTextContent())
    setToken(/^\/[^\s/]*$/.test(value) ? value : '')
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

  const commands = catalog?.commands ?? []
  const localView = (name:string) => Object.hasOwn(local,name) && !commands.some(c => c.name === name) ? name as View : undefined
  const needle = token.slice(1).toLowerCase()
  const choices: Choice[] = !token || disabled ? [] : [
    ...Object.entries(local).filter(([name]) => localView(name)).map(([name,description]) => ({label:'/'+name, description, view:name as View})),
    ...commands.map(c => ({label:'/'+c.name, description:c.description})),
  ].filter(c => c.label.slice(1).toLowerCase().startsWith(needle)).slice(0,80)
  const active = Math.min(index, choices.length-1)

  function choose(item: Choice) {
    editor.update(() => {
      const root = $getRoot().clear()
      if (!item.view) root.selectStart().insertText(item.label+' ')
    }, {discrete:true})
    hide()
    if (item.view) open(item.view)
    else editor.focus()
  }
  function onKeyDown(e: KeyboardEvent) {
    if (editor.isComposing() || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) {
      // Leave the native IME in control. Lexical's plain-text fallback
      // otherwise inserts a line break on the candidate confirmation key.
      if (e.key === 'Enter' || e.key === 'Escape') e.stopPropagation()
      return
    }
    if (!choices.length || e.shiftKey || e.ctrlKey || e.metaKey) return
    const selected = choices[active]
    if (e.key === 'Enter' && token === selected.label && !selected.view) return
    if (e.key === 'Escape') hide()
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') setIndex((active + (e.key === 'ArrowUp' ? -1 : 1) + choices.length) % choices.length)
    else if (e.key === 'Tab' || e.key === 'Enter') choose(selected)
    else return
    e.stopPropagation()
    e.preventDefault()
  }
  function localCommand(message:string) {
    const view = message.startsWith('/') && localView(message.slice(1).trim())
    if (!view) return false
    choose({label:message,view})
    return true
  }
  return {onKeyDown, localCommand, menu: choices.length > 0 && <Suggestions editor={editor} choices={choices} active={active} choose={choose} />}
}
