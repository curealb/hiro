import { useState } from 'react'
import { Download, Info, Keyboard, LayoutGrid, Settings } from 'lucide-react'
import { type Frame, type Post } from './api'
import { Panel, Popup } from './Panel'
import { ContextControls } from './Context'

export type MoreView = 'info' | 'shortcuts' | 'settings'

export function More({open}: {open: (view: MoreView) => void}) {
  return <Popup label="更多" className="sidebar-more" trigger={<><LayoutGrid />更多</>}>
    <button onClick={() => open('info')}><Info />会话详情</button>
    <button onClick={() => open('shortcuts')}><Keyboard />快捷键</button>
    <button onClick={() => open('settings')}><Settings />设置</button>
  </Popup>
}

export function Shortcuts({close, modifier}: {close: () => void; modifier: boolean}) {
  const keys = [
    ['新建会话','Ctrl / ⌘ + Shift + O'],
    ['打开设置','Ctrl / ⌘ + ,'],
    ['输入框内切换到下一模型','Ctrl + P'],
    ['输入框内切换到上一模型','Ctrl + Shift + P'],
    ['发送消息',modifier ? 'Ctrl / ⌘ + Enter' : 'Enter'],
    ['运行中引导',modifier ? 'Ctrl / ⌘ + Enter' : 'Enter'],
    ['任务结束后追加','Alt + Enter'],
    ['撤回最后一条排队消息','Alt + ↑'],
    ['执行命令，结果进入上下文','! 命令'],
    ['执行命令，结果不发给模型','!! 命令'],
    ['插入换行','Shift + Enter'],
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
    </form>
  </Panel>
}
