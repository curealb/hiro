import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { X } from 'lucide-react'

export function Panel({ title, close, children, className = '' }: {
  title: string; close: () => void; children: ReactNode; className?: string
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    const el = ref.current!
    el.showModal()
    return () => el.close()
  }, [])
  return <dialog className={'panel ' + className} ref={ref} aria-labelledby={id}
    onCancel={e => { e.preventDefault(); close() }}
    onClick={e => { if (e.target === e.currentTarget) close() }}>
    <div className="panel-inner">
      <div className="panel-title">
        <h2 id={id}>{title}</h2>
        <button className="icon" aria-label="关闭面板" onClick={close}><X /></button>
      </div>
      {children}
    </div>
  </dialog>
}

// The native popover top layer keeps menus out of scrolling/overflowing
// containers and handles Escape, outside clicks and focus restoration.
export function Popup({ label, trigger, children, className = 'icon', title, disabled, align = 'left', above = false }: {
  label: string; trigger: ReactNode; children: ReactNode; className?: string
  title?: string; disabled?: boolean; align?: 'left' | 'right'; above?: boolean
}) {
  const id = useId()
  const button = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = menu.current!
    function place() {
      if (!el.matches(':popover-open')) return
      const rect = button.current!.getBoundingClientRect()
      const w = el.offsetWidth, h = el.offsetHeight
      const up = above ? rect.top >= h + 14 || rect.top > innerHeight - rect.bottom
        : rect.bottom + h + 14 > innerHeight && rect.top > innerHeight - rect.bottom
      const x = align === 'right' ? rect.right - w : rect.left
      el.style.left = Math.max(8, Math.min(x, innerWidth - w - 8)) + 'px'
      el.style.top = Math.max(8, Math.min(up ? rect.top - h - 5 : rect.bottom + 5, innerHeight - h - 8)) + 'px'
    }
    function toggle() {
      if (el.matches(':popover-open')) {
        place()
        el.style.visibility = 'visible'
        window.addEventListener('resize', place)
        window.addEventListener('scroll', place, true)
      } else { el.style.visibility = ''; cleanup() }
    }
    function cleanup() {
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', place, true)
    }
    el.addEventListener('toggle', toggle)
    return () => { cleanup(); el.removeEventListener('toggle', toggle) }
  }, [align, above])
  return <>
    <button ref={button} type="button" className={className} title={title ?? label} aria-label={label}
      popoverTarget={id} disabled={disabled}>{trigger}</button>
    <div id={id} ref={menu} popover="auto" className="popup"
      onClick={e => { if ((e.target as Element).closest('button')) menu.current?.hidePopover() }}>
      {children}
    </div>
  </>
}
