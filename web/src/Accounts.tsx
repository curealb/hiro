import { useEffect, useState } from 'react'
import { Check, ExternalLink, KeyRound, Link2, LogIn, Search, Unlink } from 'lucide-react'
import { readEvents, request } from './api'

type Account = { id: string; name: string; oauth: boolean; apiKey: boolean; configured: boolean; localCodex?: boolean; stored?:string; version?:string }
type Login = { account: Account; kind: 'oauth' | 'api_key' | 'codex_local' | 'codex_unlink' }
type Prompt = { type: 'select' | 'text' | 'secret' | 'manual_code'; message: string; placeholder?: string
  options?: {id: string; label: string; description?: string}[] }
type AuthEvent =
  | { type: 'device_code'; verificationUri: string; userCode: string }
  | { type: 'auth_url'; url: string; instructions?: string }
  | { type: 'info' | 'progress'; message: string; links?: {url:string; label?:string}[] }
type Step = { id?: string; prompt?: Prompt; event?: AuthEvent; done?: boolean; error?: string }

function nameOf(account: Account) {
  return account.id === 'openai-codex' ? 'OpenAI Codex (ChatGPT)' : account.name || account.id
}

export function Accounts({session,locked,showModels,initialQuery}: {session:string; locked:boolean; showModels:()=>void; initialQuery?:string}) {
  const [accounts,setAccounts] = useState<Account[]>()
  const [query,setQuery] = useState(initialQuery ?? '')
  const [error,setError] = useState('')
  const [login,setLogin] = useState<Login>()
  const [remove,setRemove] = useState<Account>()
  const [pending,setPending] = useState(false)
  async function logout(account:Account) {
    setPending(true)
    setError('')
    try {
      await request('logout',undefined,{provider:account.id,kind:account.stored,version:account.version,confirmed:true},session)
    } catch (e) {
      setError(e instanceof TypeError ? '连接中断，请先核对账号状态。' : (e as Error).message)
    } finally {
      setAccounts(undefined)
      setRemove(undefined)
      setPending(false)
    }
  }
  useEffect(() => {
    if (login || remove) return
    const controller = new AbortController()
    request('accounts',controller.signal).then(r => r.json()).then((list: Account[]) => {
      const rank = (a: Account) => a.id === 'openai-codex' ? 0 : a.configured ? 1 : a.oauth ? 2 : 3
      setAccounts(list.sort((a,b) => rank(a)-rank(b) || nameOf(a).localeCompare(nameOf(b))))
    }).catch(e => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  },[login,remove])
  if (remove) return <section className="login-form">
    <strong>退出 {nameOf(remove)}？</strong>
    <div className="panel-note">将移除 Hiro 保存的 {remove.id} 凭据，影响这台主机上的终端和网页。环境变量及外部账号不受影响。</div>
    <div className="panel-buttons">
      <button className="secondary" disabled={pending} onClick={()=>setRemove(undefined)}>取消</button>
      <button className="primary danger" disabled={locked || pending} onClick={()=>logout(remove)}>确认退出</button>
    </div>
  </section>
  if (login) return <LoginForm session={session} login={login} back={() => setLogin(undefined)} showModels={showModels} />
  const matches = accounts?.filter(a => (nameOf(a) + ' ' + a.id).toLowerCase().includes(query.trim().toLowerCase()))
  return <section className="accounts">
    <div className="setting-caption">模型提供商</div>
    <div className="panel-note">凭据由运行 Hiro 的主机保存，终端和网页共用。</div>
    <label className="plugin-search"><Search size={15} />
      <input type="search" placeholder="搜索提供商" aria-label="搜索提供商" value={query} onChange={e => setQuery(e.target.value)} />
    </label>
    {error ? <div role="alert" className="error">{error}</div> : !matches?.length &&
      <div className="panel-note">{matches ? '没有匹配的提供商' : '正在加载…'}</div>}
    {matches?.map(account => <div className="account-row" key={account.id}>
      <div><strong>{nameOf(account)}</strong>
        <div className="panel-note">{account.id}{account.configured
          ? <span><Check size={12} />{account.localCodex ? '复用本机登录' : '已配置'}</span>
          : account.localCodex && <span>请刷新本机登录</span>}</div>
      </div>
      <div className="account-actions">
        {account.id === 'openai-codex' && account.oauth && (!account.localCodex || !account.configured) &&
          <button className="secondary" disabled={locked} title="只读使用运行 Hiro 的主机上的 Codex 登录，由 Codex 负责刷新"
            onClick={() => setLogin({account,kind:'codex_local'})}><Link2 size={14} />{account.localCodex ? '重新读取' : '复用本机 Codex 登录'}</button>}
        {account.localCodex ? <button className="secondary" disabled={locked} title="恢复 Hiro 原有的账号配置"
          onClick={() => setLogin({account,kind:'codex_unlink'})}><Unlink size={14} />取消复用</button> :
          account.oauth && <button className="secondary" disabled={locked} aria-label={'登录 ' + account.id}
          onClick={() => setLogin({account,kind:'oauth'})}><LogIn size={14} />登录</button>}
        {account.apiKey && <button className="secondary" disabled={locked} aria-label={'配置 ' + account.id + ' API Key'}
          onClick={() => setLogin({account,kind:'api_key'})}><KeyRound size={14} />API Key</button>}
        {account.stored && account.version && <button className="secondary" disabled={locked} aria-label={'退出 '+account.id}
          onClick={()=>setRemove(account)}>退出</button>}
      </div>
    </div>)}
  </section>
}

function AuthLink({url,label}: {url: string; label: string}) {
  if (!/^https?:\/\//i.test(url)) return null
  return <a href={url} target="_blank" rel="noopener noreferrer">{label}<ExternalLink size={14} /></a>
}

function LoginForm({session,login,back,showModels}: {session:string; login:Login; back:()=>void; showModels:()=>void}) {
  const {account,kind} = login
  const provider = account.id
  const local = kind === 'codex_local' || kind === 'codex_unlink'
  const [step,setStep] = useState<Step>({})
  const [event,setEvent] = useState<AuthEvent>()
  const [progress,setProgress] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    const {signal} = controller
    async function start() {
      const response = await request('login',signal,{provider,kind},session)
      let complete = false
      await readEvents<Step>(response, data => {
        if (data.done) complete = true
        if (data.event?.type === 'progress') setProgress(data.event.message)
        else if (data.event) setEvent(data.event)
        else setStep(data)
      })
      if (!complete) throw new Error('登录连接已中断，请重试。')
    }
    start().catch(e => { if (!signal.aborted) setStep({done:true,error:e.message}) })
    return () => controller.abort()
  },[session,provider,kind])

  async function answer(value:string) {
    setStep({})
    setProgress('正在验证…')
    try {
      await request('ui-response',undefined,{id:step.id,value},session)
    } catch {
      setStep(current => current.done ? current : {done:true,error:'无法提交，请返回账号列表重试。'})
    }
  }

  const {prompt} = step
  const codexMethod = provider === 'openai-codex' && prompt?.type === 'select'
  return <section className="login-form">
    <strong>{nameOf(account)}</strong>
    {step.done ? step.error ? <div className="error" role="alert">{step.error}</div> :
      <div role="status">{kind === 'codex_local' ? '已复用本机 Codex 登录。凭据由 Codex 刷新，Hiro 保留原有账号配置。'
        : kind === 'codex_unlink' ? '已取消复用，恢复 Hiro 原有的账号配置。'
        : kind === 'oauth' ? '登录成功，可在模型设置中选择可用模型。' : '配置已保存，可在模型设置中选择可用模型。'}</div>
      : local ? <div className="panel-note" role="status">正在更新登录设置…</div> : <>
      {account.configured && <div className="panel-note">完成后会更新此提供商已保存的凭据。</div>}
      {event?.type === 'device_code' && <>
        <div>在授权页面输入以下设备码，完成后此处会自动更新。</div>
        <code className="device-code">{event.userCode}</code>
        <AuthLink url={event.verificationUri} label="打开设备授权页面" />
      </>}
      {event?.type === 'auth_url' && <>
        <AuthLink url={event.url} label="在浏览器中授权" />
        {provider !== 'openai-codex' && event.instructions && <div className="panel-note">{event.instructions}</div>}
      </>}
      {event?.type === 'info' && <>
        <div>{event.message}</div>
        {event.links?.map(link => <AuthLink key={link.url} url={link.url} label={link.label || link.url} />)}
      </>}
      {prompt?.type === 'select' ? <>
        <div>{codexMethod ? '选择登录方式' : prompt.message}</div>
        {prompt.options?.map(o => <button key={o.id} className="secondary" title={o.description} onClick={() => answer(o.id)}>
          {codexMethod ? (o.id === 'device_code' ? '设备码登录' : '浏览器登录') : o.label}
        </button>)}
        {codexMethod && <div className="panel-note">通过 SSH 或 VS Code 转发端口时，推荐设备码登录。</div>}
      </> : prompt ? <form key={step.id} onSubmit={e => {
        e.preventDefault()
        void answer(String(new FormData(e.currentTarget).get('value')))
      }}>
        <label className="field">{prompt.type === 'manual_code' ? '若未自动返回，请粘贴授权码或重定向后的完整网址' : prompt.message}
          <input autoFocus name="value" type={prompt.type === 'text' ? 'text' : 'password'} required={prompt.type !== 'text'}
            autoComplete="off" spellCheck={false} placeholder={prompt.placeholder} />
        </label>
        <button className="primary" type="submit">继续</button>
      </form> : <div className="panel-note" role="status">{event ? '等待授权…' : progress || '正在连接…'}</div>}
    </>}
    <div className="panel-buttons">
      <button className="secondary" onClick={back}>{step.done ? '返回账号列表' : '取消登录'}</button>
      {step.done && !step.error && <button className="primary" onClick={showModels}>选择模型</button>}
    </div>
  </section>
}
