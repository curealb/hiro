import type { Message } from './api'

export function readingKey(cwd:string, sessionId:string) {
  return 'hiro-reading:'+JSON.stringify([cwd,sessionId])
}

// Store positions only. A different branch or a compacted prefix must not
// reuse an offset into unrelated messages, even within the same session.
type Reading = {start:number; count:number; first:string; last:string; anchor?:number; offset?:number}

function marker(row:Message) {
  return [row.role,row.timestamp,row.result?.id,row.text?.length,row.output?.length].join('/')
}

export function readPosition(key:string, messages:Message[]): Reading | undefined {
  try {
    const saved:Reading = JSON.parse(sessionStorage.getItem(key) || 'null')
    if (saved && Number.isInteger(saved.start) && saved.start >= 0 && saved.start < saved.count &&
        Number.isInteger(saved.count) && saved.count <= messages.length &&
        marker(messages[saved.start]) === saved.first && marker(messages[saved.count-1]) === saved.last) return saved
  } catch { /* Storage may be disabled. */ }
}

export function savePosition(key:string, el:HTMLElement, start:number, messages:Message[], pinned:boolean) {
  const count = messages.length
  if (start >= count) return
  const saved:Reading = {start,count,first:marker(messages[start]),last:marker(messages[count-1])}
  if (!pinned) {
    const top = el.getBoundingClientRect().top
    for (const node of el.querySelectorAll<HTMLElement>('[data-message-index]')) {
      const rect = node.getBoundingClientRect()
      if (rect.height && rect.bottom > top) {
        saved.anchor = Number(node.dataset.messageIndex)
        saved.offset = rect.top-top
        break
      }
    }
  }
  try { sessionStorage.setItem(key, JSON.stringify(saved)) } catch { /* Keep scrolling usable. */ }
}
