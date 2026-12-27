import { useRef, useState } from 'react'
import { FileText, Image, MessageSquare, Plus, X } from 'lucide-react'

export type Reference = { kind:'file' | 'session'; value:string; name:string }

const isImage = (file: File) => /^image\/(png|gif|jpeg|webp|bmp)$/i.test(file.type)

function upload(file: File) {
  return new Promise<{name:string;data:string}>((resolve,reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve({name:file.name, data:String(reader.result).split(',')[1]})
    reader.onerror = () => reject(new Error('无法读取 ' + file.name))
    reader.readAsDataURL(file)
  })
}

export function useAttachments(sending: boolean) {
  const [files, setFiles] = useState<File[]>([])
  const [references, setReferences] = useState<Reference[]>([])
  const count = files.length + references.length
  const [error, setError] = useState('')
  const picker = useRef<HTMLInputElement>(null)
  const [drag, setDrag] = useState(false)
  function add(input: FileList | null) {
    if (!input?.length || sending) return
    const next = files.concat(Array.from(input))
    if (next.length + references.length > 8 || next.reduce((n,f) => n + f.size,0) > 8 * 1024 * 1024) {
      setError('一次最多添加 8 个附件，总大小不能超过 8 MiB')
      return
    }
    setError('')
    setFiles(next)
  }
  function addReference(ref: Reference) {
    if (sending) return false
    if (references.some(r => ref.kind === r.kind && ref.value === r.value)) return true
    if (count >= 8) {
      setError('附件和引用合计不能超过 8 个')
      return false
    }
    setError('')
    setReferences([...references, ref])
    return true
  }
  function restore(uploads:{name:string;data:string}[], refs:Omit<Reference,'name'>[]) {
    setFiles(uploads.map(({name,data}) => {
      const bytes = Uint8Array.from(atob(data), ch => ch.charCodeAt(0))
      const ext = /\.(png|gif|jpe?g|webp|bmp)$/i.exec(name)?.[1].toLowerCase()
      return new File([bytes],name,{type:ext ? 'image/'+(ext === 'jpg' ? 'jpeg' : ext) : 'text/plain'})
    }))
    setReferences(refs.map(r => ({...r, name:r.value})))
    setError('')
  }
  function clear() { setFiles([]); setReferences([]); setError('') }
  const button = <>
    <input ref={picker} type="file" aria-label="选择附件" hidden multiple onChange={e => {
      add(e.target.files)
      e.target.value=''
    }} />
    <button className="icon attach" type="button" disabled={sending} aria-label="添加附件"
      title="添加文本或图片，也可以拖入文件、粘贴截图" onClick={() => picker.current?.click()}>
      <Plus />
    </button>
  </>
  const preview = <>
    {count > 0 && <div className="attachment-list">
      {[...files, ...references].map((file,i) => <div key={i} className="attachment" title={file.name}>
        {file instanceof File && isImage(file) ? <Image size={16} /> :
          'kind' in file && file.kind === 'session' ? <MessageSquare size={16} /> : <FileText size={16} />}
        <span>{file.name}</span>
        <button type="button" className="icon" aria-label={'移除 ' + file.name} disabled={sending}
          onClick={() => {
            if ('kind' in file) setReferences(references.filter(r => r !== file))
            else setFiles(files.filter((_,k) => k !== i))
            setError('')
          }}><X size={14} /></button>
      </div>)}
    </div>}
    {error && <div className="attachment-note error" role="alert">{error}
      <button className="icon" aria-label="关闭附件提示" onClick={() => setError('')}><X size={14} /></button></div>}
  </>
  return {
    count, clear, restore, drag, setDrag, button, preview, add, addReference, setError,
    references: references.map(({kind,value}) => ({kind,value})),
    hasImage:files.some(isImage), read: () => Promise.all(files.map(upload)),
  }
}
