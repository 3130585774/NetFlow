import React, { useEffect, useState } from 'react'
import { CheckCircle2, Copy, Network, Plus, RefreshCw } from 'lucide-react'
import '../styles.css'

export const api = {
  token: localStorage.getItem('nf_token') || '',
  async request(path, options = {}) {
    const headers = { 'Content-Type': 'application/json', ...(options.headers || {}) }
    if (api.token) headers.Authorization = `Bearer ${api.token}`
    const res = await fetch(path, { ...options, headers })
    const text = await res.text()
    const data = text ? JSON.parse(text) : null
    if (!res.ok) throw new Error(data?.error || `${res.status} ${res.statusText}`)
    return data
  },
  get(path) { return api.request(path) },
  post(path, body) { return api.request(path, { method: 'POST', body: JSON.stringify(body) }) },
  put(path, body) { return api.request(path, { method: 'PUT', body: JSON.stringify(body) }) },
  del(path) { return api.request(path, { method: 'DELETE' }) }
}

export const empty = '-'
export const array = (v) => Array.isArray(v) ? v : []
export const bytes = (n = 0) => {
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i += 1
  }
  return `${v.toFixed(v >= 10 || i === 0 ? 0 : 1)} ${units[i]}`
}
export const date = (v) => {
  if (!v || v === '0001-01-01T00:00:00Z') return empty
  if (String(v).startsWith('9999-12-31')) return '永不过期'
  return new Date(v).toLocaleString()
}
export const formatHostPort = (host, port) => {
  if (!host) return empty
  const clean = String(host).replace(/:\d+$/, '')
  return port ? `${clean}:${port}` : clean
}
export const money = (cents = 0, currency = 'CNY') => `${currency || 'CNY'} ${(Number(cents || 0) / 100).toFixed(2)}`

export const toLocalDateTimeInput = (v) => {
  if (!v || String(v).startsWith('9999-12-31')) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return ''
  const local = new Date(d.getTime() - d.getTimezoneOffset() * 60000)
  return local.toISOString().slice(0, 16)
}

export const fromLocalDateTimeInput = (v) => {
  if (!v) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

export function useAuth(requiredRole) {
  const [token, setToken] = useState(api.token)
  const [me, setMe] = useState(null)
  const [loading, setLoading] = useState(Boolean(api.token))

  useEffect(() => {
    if (!token) {
      setLoading(false)
      return
    }
    api.token = token
    localStorage.setItem('nf_token', token)
    api.get('/api/me')
      .then((user) => {
        if (requiredRole && user.role !== requiredRole) throw new Error('forbidden')
        setMe(user)
      })
      .catch(() => {
        localStorage.removeItem('nf_token')
        api.token = ''
        setToken('')
        setMe(null)
      })
      .finally(() => setLoading(false))
  }, [token, requiredRole])

  async function logout() {
    try { await api.post('/api/auth/logout', {}) } catch {}
    localStorage.removeItem('nf_token')
    api.token = ''
    setToken('')
    setMe(null)
  }

  return { token, setToken, me, setMe, loading, logout }
}

export function Loading() {
  return <div className="loading"><RefreshCw size={18} className="spin" /> Loading NetFlow</div>
}

export function AuthScreen({ admin, onLogin }) {
  const [mode, setMode] = useState('login')
  const [username, setUsername] = useState(admin ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')

  async function submit(e) {
    e.preventDefault()
    setError('')
    try {
      if (mode === 'register') await api.post('/api/auth/register', { username, password })
      const out = await api.post('/api/auth/login', { username, password })
      if (admin && out.user.role !== 'admin') throw new Error('需要管理员账号')
      onLogin(out)
    } catch (err) {
      setError(err.message)
    }
  }

  return (
    <main className="auth-page">
      <section className="auth-hero">
        <div className="brand-row"><Network size={28} /><span>NetFlow</span></div>
        <h1>{admin ? '运营管理后台' : '内网穿透客户控制台'}</h1>
        <p>{admin ? '管理客户、套餐、卡密、节点、隧道和审计日志。' : '兑换套餐，选择节点，创建 TCP/UDP 隧道，让外网访问你的本地服务。'}</p>
        <div className="hero-metrics">
          <span><CheckCircle2 size={16} /> Token Auth</span>
          <span><CheckCircle2 size={16} /> TCP / UDP</span>
          <span><CheckCircle2 size={16} /> Traffic Limit</span>
        </div>
      </section>
      <form className="auth-panel" onSubmit={submit}>
        {!admin && <div className="segmented">
          <button type="button" className={mode === 'login' ? 'active' : ''} onClick={() => setMode('login')}>登录</button>
          <button type="button" className={mode === 'register' ? 'active' : ''} onClick={() => setMode('register')}>注册</button>
        </div>}
        <label>账号<input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
        <label>密码<input value={password} type="password" onChange={(e) => setPassword(e.target.value)} autoComplete={mode === 'login' ? 'current-password' : 'new-password'} /></label>
        {error && <div className="error">{error}</div>}
        <button className="primary" type="submit">{mode === 'login' ? '登录' : '注册并登录'}</button>
      </form>
    </main>
  )
}

export function Kpi({ icon: Icon, label, value }) {
  return <div className="kpi"><Icon size={20} /><span>{label}</span><strong>{value}</strong></div>
}

export function Notice({ children }) {
  return <section className="notice"><CheckCircle2 size={18} /><span>{children}</span></section>
}

export function FormBand({ title, action, children, onSubmit }) {
  const [error, setError] = useState('')
  async function submit(e) {
    e.preventDefault()
    setError('')
    try { await onSubmit() } catch (err) { setError(err.message) }
  }
  return <form className="form-band" onSubmit={submit}><h2>{title}</h2><div className="form-grid">{children}</div>{error && <div className="error">{error}</div>}<button className="primary" type="submit"><Plus size={16} />{action}</button></form>
}

export function Field({ label, value, onChange, type = 'text' }) {
  return <label>{label}<input type={type} value={value ?? ''} onChange={(e) => onChange(e.target.value)} /></label>
}

export function DateTimeField({ label, value, onChange, allowNever = true }) {
  function setDays(days) {
    const d = new Date()
    d.setDate(d.getDate() + days)
    onChange(toLocalDateTimeInput(d.toISOString()))
  }
  return <label>{label}<div className="date-control"><input type="datetime-local" value={value ?? ''} onChange={(e) => onChange(e.target.value)} />{allowNever && <button type="button" className="mini" onClick={() => onChange('')}>永不过期</button>}<button type="button" className="mini" onClick={() => setDays(30)}>30天</button><button type="button" className="mini" onClick={() => setDays(365)}>1年</button></div></label>
}

export function SelectField({ label, value, onChange, options }) {
  return <label>{label}<select value={value} onChange={(e) => onChange(e.target.value)}>{options.map((o) => <option key={o} value={o}>{o}</option>)}</select></label>
}

export function DataSection({ title, rows, cols, actions }) {
  rows = array(rows)
  const [query, setQuery] = useState('')
  const q = query.trim().toLowerCase()
  const filtered = q
    ? rows.filter((row) => cols.some(([key]) => {
        const val = row?.[key]
        if (val === null || val === undefined) return false
        const str = Array.isArray(val) ? val.join(' ') : typeof val === 'object' ? Object.keys(val).join(' ') : String(val)
        return str.toLowerCase().includes(q)
      }))
    : rows
  return (
    <section className="data-section">
      <div className="section-head">
        <h2>{title} <span className="count-badge">{q ? `${filtered.length}/${rows.length}` : rows.length}</span></h2>
        <div className="section-tools">
          {actions}
          {rows.length > 0 && <input className="table-search" placeholder="筛选..." value={query} onChange={(e) => setQuery(e.target.value)} />}
        </div>
      </div>
      <div className="table-wrap">
        <table>
          <thead><tr>{cols.map(([, label]) => <th key={label}>{label}</th>)}</tr></thead>
          <tbody>
            {filtered.length === 0
              ? <tr><td colSpan={cols.length}>{q ? '无匹配结果' : '暂无数据'}</td></tr>
              : filtered.map((row, idx) => (
                  <tr key={row.user_id || row.id || row.code || row.tunnel_id || row.node_id || row.order_id || row.rule_id || row.record_id || row.log_id || idx}>
                    {cols.map(([key, label, format]) => <td key={label}>{format ? format(row[key], row) : renderValue(row[key])}</td>)}
                  </tr>
                ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}

export function CopyValue({ value, label }) {
  const [copied, setCopied] = useState(false)
  function copy() {
    navigator.clipboard?.writeText(String(value || ''))
    setCopied(true)
    setTimeout(() => setCopied(false), 1400)
  }
  return <button className="copy" type="button" onClick={copy}><Copy size={14} />{copied ? '已复制' : (label || value)}</button>
}

function renderValue(v) {
  if (Array.isArray(v)) return v.join(', ')
  if (v === '' || v === null || v === undefined) return empty
  return String(v)
}
