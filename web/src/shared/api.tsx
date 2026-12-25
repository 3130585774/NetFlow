import React, { useEffect, useState } from 'react'
import { CheckCircle2, Copy, Network, Plus, RefreshCw } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { LoginResponse, UserInfo } from './types'
import '../styles.css'

export const api = {
  async request<T = unknown>(path: string, options: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      'X-Requested-With': 'NetFlow',
      ...(options.headers as Record<string, string> | undefined),
    }
    const res = await fetch(path, {
      ...options,
      credentials: 'same-origin',
      headers,
    })
    const text = await res.text()
    const data = text ? JSON.parse(text) : null
    if (!res.ok) {
      throw new Error(data?.error || `${res.status} ${res.statusText}`)
    }
    return data as T
  },
  get<T = unknown>(path: string): Promise<T> {
    return api.request<T>(path)
  },
  post<T = unknown>(path: string, body: unknown): Promise<T> {
    return api.request<T>(path, { method: 'POST', body: JSON.stringify(body) })
  },
  put<T = unknown>(path: string, body: unknown): Promise<T> {
    return api.request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
  },
  del<T = unknown>(path: string): Promise<T> {
    return api.request<T>(path, { method: 'DELETE' })
  },
}

export const empty = '-'
export const array = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : [])

export const bytes = (n = 0): string => {
  if (!n) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = Number(n)
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i += 1
  }
  return `${v.toFixed(v >= 10 || i === 0 ? 0 : 1)} ${units[i]}`
}

export const isNever = (v?: string | null): boolean => !v || String(v).startsWith('9999-12-31')

export const date = (v?: string | null): string => {
  if (!v || v === '0001-01-01T00:00:00Z') return empty
  if (String(v).startsWith('9999-12-31')) return '永不过期'
  return new Date(v).toLocaleString()
}

export const formatHostPort = (host?: string, port?: number): string => {
  if (!host) return empty
  const clean = String(host).replace(/:\d+$/, '')
  return port ? `${clean}:${port}` : clean
}

export const money = (cents = 0, currency = 'CNY'): string =>
  `${currency || 'CNY'} ${(Number(cents || 0) / 100).toFixed(2)}`

export const toLocalDateTimeInput = (v?: string): string => {
  if (!v || String(v).startsWith('9999-12-31')) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return ''
  const local = new Date(d.getTime() - d.getTimezoneOffset() * 60000)
  return local.toISOString().slice(0, 16)
}

export const fromLocalDateTimeInput = (v?: string): string => {
  if (!v) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

export function useAuth(requiredRole?: string) {
  const [me, setMe] = useState<UserInfo | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let active = true
    // Remove any legacy localStorage token left over from earlier versions.
    try {
      window.localStorage.removeItem('nf_token')
    } catch {
      // ignore storage errors
    }
    api
      .get<UserInfo>('/api/me')
      .then((user) => {
        if (!active) return
        if (requiredRole && user.role !== requiredRole) {
          throw new Error('forbidden')
        }
        setMe(user)
      })
      .catch(() => {
        if (active) setMe(null)
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [requiredRole])

  async function logout() {
    try {
      await api.post('/api/auth/logout', {})
    } catch {
      // ignore logout error on expired session
    }
    setMe(null)
  }

  return { me, setMe, loading, logout }
}

export function Loading() {
  return (
    <div className="loading">
      <RefreshCw size={18} className="spin" /> Loading NetFlow
    </div>
  )
}

export function AuthScreen({ admin, onLogin }: { admin?: boolean; onLogin: (out: LoginResponse) => void }) {
  const [mode, setMode] = useState<'login' | 'register'>('login')
  const [username, setUsername] = useState(admin ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    try {
      if (mode === 'register') {
        await api.post('/api/auth/register', { username, password })
      }
      const out = await api.post<LoginResponse>('/api/auth/login', { username, password })
      if (admin && out.user.role !== 'admin') {
        throw new Error('需要管理员账号')
      }
      onLogin(out)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  return (
    <main className="auth-page">
      <section className="auth-hero">
        <div className="brand-row">
          <Network size={28} />
          <span>NetFlow</span>
        </div>
        <h1>{admin ? '运营管理后台' : '内网穿透客户控制台'}</h1>
        <p>
          {admin
            ? '管理客户、套餐、卡密、节点、隧道和审计日志。'
            : '兑换套餐，选择节点，创建 TCP/UDP 隧道，让外网访问你的本地服务。'}
        </p>
        <div className="hero-metrics">
          <span>
            <CheckCircle2 size={16} /> HttpOnly Session
          </span>
          <span>
            <CheckCircle2 size={16} /> TCP / HTTPS / QUIC
          </span>
          <span>
            <CheckCircle2 size={16} /> ACL & Traffic Limit
          </span>
        </div>
      </section>
      <form className="auth-panel" onSubmit={submit}>
        {!admin && (
          <div className="segmented">
            <button type="button" className={mode === 'login' ? 'active' : ''} onClick={() => setMode('login')}>
              登录
            </button>
            <button type="button" className={mode === 'register' ? 'active' : ''} onClick={() => setMode('register')}>
              注册
            </button>
          </div>
        )}
        <label>
          账号
          <input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" />
        </label>
        <label>
          密码
          <input
            value={password}
            type="password"
            onChange={(e) => setPassword(e.target.value)}
            autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
          />
        </label>
        {error && <div className="error">{error}</div>}
        <button className="primary" type="submit">
          {mode === 'login' ? '登录' : '注册并登录'}
        </button>
      </form>
    </main>
  )
}

export function Kpi({ icon: Icon, label, value }: { icon: LucideIcon; label: string; value: React.ReactNode }) {
  return (
    <div className="kpi">
      <Icon size={20} />
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  )
}

export function Notice({ children }: { children: React.ReactNode }) {
  return (
    <section className="notice">
      <CheckCircle2 size={18} />
      <span>{children}</span>
    </section>
  )
}

export function FormBand({
  title,
  action,
  children,
  onSubmit,
}: {
  title: string
  action: string
  children: React.ReactNode
  onSubmit: () => Promise<void> | void
}) {
  const [error, setError] = useState('')
  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    try {
      await onSubmit()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }
  return (
    <form className="form-band" onSubmit={submit}>
      <h2>{title}</h2>
      <div className="form-grid">{children}</div>
      {error && <div className="error">{error}</div>}
      <button className="primary" type="submit">
        <Plus size={16} />
        {action}
      </button>
    </form>
  )
}

export function Field({
  label,
  value,
  onChange,
  type = 'text',
}: {
  label: string
  value: string | number | undefined
  onChange: (value: string) => void
  type?: string
}) {
  return (
    <label>
      {label}
      <input type={type} value={value ?? ''} onChange={(e) => onChange(e.target.value)} />
    </label>
  )
}

export function DateTimeField({
  label,
  value,
  onChange,
  allowNever = true,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  allowNever?: boolean
}) {
  function setDays(days: number) {
    const d = new Date()
    d.setDate(d.getDate() + days)
    onChange(toLocalDateTimeInput(d.toISOString()))
  }
  return (
    <label>
      {label}
      <div className="date-control">
        <input type="datetime-local" value={value ?? ''} onChange={(e) => onChange(e.target.value)} />
        {allowNever && (
          <button type="button" className="mini" onClick={() => onChange('')}>
            永不过期
          </button>
        )}
        <button type="button" className="mini" onClick={() => setDays(30)}>
          30天
        </button>
        <button type="button" className="mini" onClick={() => setDays(365)}>
          1年
        </button>
      </div>
    </label>
  )
}

export function SelectField({
  label,
  value,
  onChange,
  options,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  options: string[]
}) {
  return (
    <label>
      {label}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
    </label>
  )
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type TableColumn<T> = [keyof T & string, string, ((val: any, row: T) => React.ReactNode)?]

export function DataSection<T extends object>({
  title,
  rows,
  cols,
  actions,
}: {
  title: string
  rows: T[] | null | undefined
  cols: TableColumn<T>[]
  actions?: React.ReactNode
}) {
  const safeRows = array(rows)
  const [query, setQuery] = useState('')
  const q = query.trim().toLowerCase()
  const filtered = q
    ? safeRows.filter((row) =>
        cols.some(([key]) => {
          const val = (row as Record<string, unknown>)[key]
          if (val === null || val === undefined) return false
          const str = Array.isArray(val)
            ? val.join(' ')
            : typeof val === 'object'
              ? Object.keys(val as Record<string, unknown>).join(' ')
              : String(val)
          return str.toLowerCase().includes(q)
        }),
      )
    : safeRows

  return (
    <section className="data-section">
      <div className="section-head">
        <h2>
          {title}{' '}
          <span className="count-badge">{q ? `${filtered.length}/${safeRows.length}` : safeRows.length}</span>
        </h2>
        <div className="section-tools">
          {actions}
          {safeRows.length > 0 && (
            <input
              className="table-search"
              placeholder="筛选..."
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          )}
        </div>
      </div>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              {cols.map(([, label]) => (
                <th key={label}>{label}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {filtered.length === 0 ? (
              <tr>
                <td colSpan={cols.length}>{q ? '无匹配结果' : '暂无数据'}</td>
              </tr>
            ) : (
              filtered.map((row, idx) => {
                const r = row as Record<string, unknown>
                const rowKey = String(
                  r.user_id ||
                    r.id ||
                    r.code ||
                    r.tunnel_id ||
                    r.node_id ||
                    r.order_id ||
                    r.rule_id ||
                    r.record_id ||
                    r.log_id ||
                    r.tenant_id ||
                    r.plan_id ||
                    idx,
                )
                return (
                  <tr key={rowKey}>
                    {cols.map(([key, label, format]) => (
                      <td key={label}>{format ? format(r[key], row) : renderValue(r[key])}</td>
                    ))}
                  </tr>
                )
              })
            )}
          </tbody>
        </table>
      </div>
    </section>
  )
}

export function CopyValue({ value, label }: { value?: string | number; label?: string }) {
  const [copied, setCopied] = useState(false)
  function copy() {
    navigator.clipboard?.writeText(String(value || ''))
    setCopied(true)
    setTimeout(() => setCopied(false), 1400)
  }
  return (
    <button className="copy" type="button" onClick={copy}>
      <Copy size={14} />
      {copied ? '已复制' : label || value}
    </button>
  )
}

function renderValue(v: unknown): string {
  if (Array.isArray(v)) return v.join(', ')
  if (v === '' || v === null || v === undefined) return empty
  return String(v)
}
