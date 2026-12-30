import { useRef, useState } from 'react'
import { Bug, Download, FileText, GitBranch, History, Info, Keyboard, LayoutGrid, Settings, Share2, ShieldCheck } from 'lucide-react'
import { request, type Frame, type Post } from './api'
import { Panel, Popup } from './Panel'
import { ContextControls } from './Context'
import { inputKeys, type InputPreferences } from './inputKeys'

export type MoreView = 'info' | 'shortcuts' | 'settings' | 'tree' | 'fork' | 'clone' | 'resume'
  | 'trust' | 'changelog' | 'share' | 'bug'

export function More({open}: {open: (view: MoreView) => void}) {
  return <Popup label="更多" className="sidebar-more" trigger={<><LayoutGrid />更多</>}>
    <button onClick={() => open('info')}><Info />会话详情</button>
    <button onClick={() => open('tree')}><GitBranch />会话分支</button>
    <button onClick={() => open('resume')}><History />搜索历史</button>
    <button onClick={() => open('share')}><Share2 />分享会话</button>
    <button onClick={() => open('trust')}><ShieldCheck />项目信任</button>
    <button onClick={() => open('bug')}><Bug />导出诊断报告</button>
    <button onClick={() => open('changelog')}><FileText />更新日志</button>
    <button onClick={() => open('shortcuts')}><Keyboard />快捷键</button>
    <button onClick={() => open('settings')}><Settings />设置</button>
  </Popup>
}

export function Shortcuts({close, input}: {close: () => void; input: InputPreferences}) {
  const shortcuts = inputKeys(input)
  const keys = [
    ['新建会话','Ctrl / ⌘ + Shift + O'],
    ['打开设置','Ctrl / ⌘ + ,'],
    ['输入框内切换到下一模型','Ctrl + P'],
    ['输入框内切换到上一模型','Ctrl + Shift + P'],
    ['发送消息',shortcuts.send],
    ['运行中引导',shortcuts.steer],
    ['任务结束后追加',shortcuts.followUp + ' 或 Alt + Enter'],
    ['撤回最后一条排队消息','Alt + ↑'],
    ['执行命令，结果进入上下文','! 命令'],
    ['执行命令，结果不发给模型','!! 命令'],
    ['插入换行',shortcuts.newline + ' 或 Shift + Enter'],
    ['切换补全候选','↑ / ↓'],
    ['补全指令、参数或引用','Tab'],
    ['关闭建议、面板或停止生成','Esc'],
  ]
  return <Panel title="快捷键" close={close}>
    <div className="panel-form shortcuts">
      {keys.map(([name,key]) => <div key={name}><span>{name}</span><kbd>{key}</kbd></div>)}
    </div>
  </Panel>
}

function exportMarkdown(state: Frame, title: string) {
  const lines = ['# ' + title]
  for (const m of state.messages) {
    if (!m.text || (m.role !== 'user' && m.role !== 'assistant')) continue
    lines.push(m.role === 'user' ? '## 我' : '## hiro', m.text)
  }
  const object = new Blob([lines.join('\n\n') + '\n'], {type:'text/markdown;charset=utf-8'})
  download(object, title, 'md')
}

function download(object: Blob, title: string, extension: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(object)
  link.download = (title.replace(/[<>:"/\\|?*\x00-\x1f]/g, '_').slice(0, 64) || 'hiro') + '.' + extension
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

export function SessionInfo({state, name, locked, close, post}: {
  state: Frame; name: string; locked: boolean; close: () => void; post: Post
}) {
  const [text, setText] = useState(name.slice(0,100))
  const messages = state.messages
  const usage = state.settings.usage
  return <Panel title="会话详情" close={close}>
    <form className="panel-form" onSubmit={e => {
      e.preventDefault()
      void post('sessions/rename',{name:text.trim()})
    }}>
      <label className="field">会话名称
        <div className="folder-path">
          <input aria-label="会话名称" required maxLength={100} value={text} onChange={e => setText(e.target.value)} />
          <button className="secondary" disabled={locked || !text.trim() || text.trim() === state.name}>保存名称</button>
        </div>
      </label>
      <dl className="session-details">
        <dt>工作区</dt><dd>{state.cwd}</dd>
        <dt>模型</dt><dd>{state.model.id ? state.model.provider + ' / ' + state.model.id : '未配置'}</dd>
        <dt>对话</dt><dd>{messages.filter(m => m.role === 'user').length} 次提问，{messages.filter(m => m.role === 'tool').length} 条工具结果</dd>
        {usage && <><dt>上下文</dt><dd>{usage.tokens?.toLocaleString() ?? '待估算'} / {usage.contextWindow.toLocaleString()} tokens</dd></>}
        <dt>会话 ID</dt><dd>{state.sessionId}</dd>
      </dl>
      <ContextControls state={state} locked={locked} close={close} />
      <div className="panel-note">导出当前会话中的提问和回复正文，不包含思考过程和工具详情。</div>
      <div className="panel-buttons">
        <button type="button" className="primary" disabled={!messages.length || !!state.busy}
          onClick={() => exportMarkdown(state,name)}><Download size={16} />导出 Markdown</button>
      </div>
      <SessionFiles state={state} title={name} locked={locked} close={close} />
    </form>
  </Panel>
}

function SessionFiles({state, title, locked, close}: {
  state: Frame; title: string; locked: boolean; close: () => void
}) {
  const picker = useRef<HTMLInputElement>(null)
  const [file, setFile] = useState<File>()
  const [working, setWorking] = useState(false)
  const [error, setError] = useState('')
  const disabled = locked || working
  async function transfer(format: 'html' | 'jsonl' | 'import') {
    if (disabled) return
    setWorking(true)
    setError('')
    try {
      if (format === 'import') {
        if (!file) return
        await request('sessions/import', undefined, file, state.sessionId)
        close()
      } else {
        const result = await request('sessions/export?format=' + format, undefined, {}, state.sessionId, state.transcriptId)
        download(await result.blob(), title, format)
      }
    } catch (err) {
      setError(err instanceof TypeError ? '连接中断，请先检查会话历史或下载记录。' : String(err))
    } finally {
      setWorking(false)
    }
  }
  return <div className="session-files">
    <strong>会话文件</strong>
    <div className="panel-note">仅导出当前分支。JSONL 可用于恢复，HTML 可离线查看。文件可能包含附件、工具输出和私密信息，请谨慎分享。</div>
    <div className="panel-buttons">
      <input ref={picker} type="file" hidden accept=".jsonl" aria-label="选择会话文件" onChange={e => {
        setFile(e.target.files?.[0])
        setError('')
        e.target.value = ''
      }} />
      <button type="button" className="secondary" disabled={disabled} onClick={() => picker.current?.click()}>导入 JSONL</button>
      {(['jsonl','html'] as const).map(format => <button type="button" key={format} className="secondary"
        disabled={disabled || !state.messages.length} onClick={() => transfer(format)}>导出 {format.toUpperCase()}</button>)}
    </div>
    {file && <>
      <div className="panel-note">将「{file.name}」导入当前工作区并切换到新会话，原会话保留。仅导入可信来源的文件，最大 64 MiB。</div>
      <div className="panel-buttons">
        <button type="button" className="secondary" disabled={disabled} onClick={() => setFile(undefined)}>取消</button>
        <button type="button" className="primary" disabled={disabled || file.size > 64*1024*1024} onClick={() => transfer('import')}>确认导入</button>
      </div>
    </>}
    {error && <div role="alert" className="error">{error}</div>}
  </div>
}
