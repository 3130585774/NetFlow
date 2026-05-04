import React, { useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  Activity,
  Boxes,
  CheckCircle2,
  CircleDollarSign,
  Copy,
  Gauge,
  Globe2,
  KeyRound,
  Layers3,
  LogOut,
  Network,
  Plus,
  RefreshCw,
  Shield,
  Ticket,
  UserPlus,
  Users,
  Zap
} from 'lucide-react'
import './styles.css'

const api = {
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
  get(path) {
    return api.request(path)
  },
  post(path, body) {
    return api.request(path, { method: 'POST', body: JSON.stringify(body) })
  }
}

const empty = '—'
const bytes = (n = 0) => {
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
const date = (v) => (v ? new Date(v).toLocaleString() : empty)

function App() {
  const [token, setToken] = useState(api.token)
  const [me, setMe] = useState(null)
  const [loading, setLoading] = useState(Boolean(api.token))

  useEffect(() => {
    if (!token) return
    api.token = token
    localStorage.setItem('nf_token', token)
    api
      .get('/api/me')
      .then(setMe)
      .catch(() => {
        localStorage.removeItem('nf_token')
        api.token = ''
        setToken('')
      })
      .finally(() => setLoading(false))
  }, [token])

  if (loading) return <ShellLoading />
  if (!token || !me) return <AuthScreen onLogin={(out) => { setToken(out.token); setMe(out.user) }} />
  return <Console me={me} onLogout={() => { localStorage.removeItem('nf_token'); api.token = ''; setToken(''); setMe(null) }} />
}

function ShellLoading() {
  return <div className="loading"><RefreshCw size={18} className="spin" /> Loading NetFlow</div>
}

function AuthScreen({ onLogin }) {
  const [mode, setMode] = useState('login')
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')

  async function submit(e) {
    e.preventDefault()
    setError('')
    try {
      if (mode === 'register') await api.post('/api/auth/register', { username, password })
      const out = await api.post('/api/auth/login', { username, password })
      onLogin(out)
    } catch (err) {
      setError(err.message)
    }
  }

  return (
    <main className="auth-page">
      <section className="auth-hero">
        <div className="brand-row"><Network size={28} /><span>NetFlow</span></div>
        <h1>端口穿透运营控制台</h1>
        <p>为客户开通卡密套餐，管理公网节点，观察隧道流量，并让用户自助兑换和创建 TCP/UDP 穿透。</p>
        <div className="hero-metrics">
          <span><Shield size={16} /> Token Auth</span>
          <span><Globe2 size={16} /> Multi Region</span>
          <span><Gauge size={16} /> Rate Limit</span>
        </div>
      </section>
      <form className="auth-panel" onSubmit={submit}>
        <div className="segmented">
          <button type="button" className={mode === 'login' ? 'active' : ''} onClick={() => setMode('login')}>登录</button>
          <button type="button" className={mode === 'register' ? 'active' : ''} onClick={() => setMode('register')}>注册</button>
        </div>
        <label>账号<input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
        <label>密码<input value={password} type="password" onChange={(e) => setPassword(e.target.value)} autoComplete={mode === 'login' ? 'current-password' : 'new-password'} /></label>
        {error && <div className="error">{error}</div>}
        <button className="primary" type="submit">{mode === 'login' ? '登录控制台' : '注册并登录'}</button>
      </form>
    </main>
  )
}

function Console({ me, onLogout }) {
  const isAdmin = me.role === 'admin'
  const [tab, setTab] = useState(isAdmin ? 'overview' : 'client')
  const [data, setData] = useState({ customers: [], nodes: [], tunnels: [], plans: [], regions: [], cards: [] })
  const [error, setError] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)

  useEffect(() => {
    let active = true
    async function load() {
      setError('')
      try {
        const base = await Promise.all([
          api.get('/api/nodes/available'),
          api.get('/api/tunnels'),
          api.get('/api/plans')
        ])
        const next = { nodes: base[0], tunnels: base[1], plans: base[2], customers: [], regions: [], cards: [] }
        if (isAdmin) {
          const admin = await Promise.all([
            api.get('/api/admin/customers'),
            api.get('/api/admin/regions'),
            api.get('/api/admin/cards')
          ])
          next.customers = admin[0]
          next.regions = admin[1]
          next.cards = admin[2]
        }
        if (active) setData(next)
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [isAdmin, refreshKey])

  const totalBytes = data.tunnels.reduce((sum, t) => sum + (t.rx_bytes || 0) + (t.tx_bytes || 0), 0)
  const tabs = isAdmin
    ? [['overview', '总览', Activity], ['customers', '客户', Users], ['plans', '套餐', CircleDollarSign], ['cards', '卡密', Ticket], ['nodes', '节点', Globe2], ['tunnels', '隧道', Layers3]]
    : [['client', '我的服务', Activity], ['redeem', '兑换卡密', Ticket], ['nodes', '可用节点', Globe2], ['tunnels', '我的隧道', Layers3]]

  return (
    <main className="app-shell">
      <aside className="sidebar">
        <div className="brand-row"><Network size={24} /><span>NetFlow</span></div>
        <nav>{tabs.map(([id, label, Icon]) => <button key={id} className={tab === id ? 'active' : ''} onClick={() => setTab(id)}><Icon size={18} />{label}</button>)}</nav>
        <button className="logout" onClick={onLogout}><LogOut size={16} />退出登录</button>
      </aside>
      <section className="main-panel">
        <header className="topbar">
          <div>
            <h1>{isAdmin ? '管理后台' : '客户控制台'}</h1>
            <p>{me.username} · {me.role} · {me.plan_id || '未开通套餐'}</p>
          </div>
          <button className="ghost" onClick={() => setRefreshKey((v) => v + 1)}><RefreshCw size={16} />刷新</button>
        </header>
        {error && <div className="error">{error}</div>}
        <section className="kpis">
          <Kpi icon={Globe2} label="可用节点" value={data.nodes.length} />
          <Kpi icon={Layers3} label="隧道数" value={data.tunnels.length} />
          <Kpi icon={Gauge} label="已统计流量" value={bytes(totalBytes)} />
          <Kpi icon={Zap} label="默认限速" value={me.default_rate_limit ? `${bytes(me.default_rate_limit)}/s` : '不限速'} />
        </section>
        {tab === 'overview' && <AdminOverview data={data} />}
        {tab === 'customers' && <Customers data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'plans' && <Plans data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'cards' && <Cards data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'nodes' && <Nodes nodes={data.nodes} />}
        {tab === 'tunnels' && <Tunnels tunnels={data.tunnels} />}
        {tab === 'client' && <ClientHome me={me} data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'redeem' && <Redeem reload={() => setRefreshKey((v) => v + 1)} />}
      </section>
    </main>
  )
}

function Kpi({ icon: Icon, label, value }) {
  return <div className="kpi"><Icon size={20} /><span>{label}</span><strong>{value}</strong></div>
}

function AdminOverview({ data }) {
  return (
    <div className="content-grid">
      <DataSection title="近期卡密" rows={data.cards.slice(0, 8)} cols={[['code', '卡密'], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户']]} />
      <DataSection title="节点容量" rows={data.nodes} cols={[['node_id', '节点'], ['region_id', '区域'], ['addr', '入口'], ['port_start', '起始端口'], ['port_end', '结束端口']]} />
    </div>
  )
}

function Customers({ data, reload }) {
  const [form, setForm] = useState({ username: '', password: '', tunnel_limit: 3, monthly_traffic_max: 10737418240, default_rate_limit: 0, expires_at: '' })
  return (
    <>
      <FormBand title="创建客户" action="创建" onSubmit={async () => { await api.post('/api/admin/customers', form); setForm({ ...form, username: '', password: '' }); reload() }}>
        <Field label="账号" value={form.username} onChange={(v) => setForm({ ...form, username: v })} />
        <Field label="密码" type="password" value={form.password} onChange={(v) => setForm({ ...form, password: v })} />
        <Field label="隧道数" type="number" value={form.tunnel_limit} onChange={(v) => setForm({ ...form, tunnel_limit: Number(v) })} />
        <Field label="月流量 bytes" type="number" value={form.monthly_traffic_max} onChange={(v) => setForm({ ...form, monthly_traffic_max: Number(v) })} />
        <Field label="限速 B/s" type="number" value={form.default_rate_limit} onChange={(v) => setForm({ ...form, default_rate_limit: Number(v) })} />
        <Field label="过期时间 RFC3339" value={form.expires_at} onChange={(v) => setForm({ ...form, expires_at: v })} />
      </FormBand>
      <DataSection title="客户列表" rows={data.customers} cols={[['username', '账号'], ['role', '角色'], ['plan_id', '套餐'], ['tunnel_limit', '隧道'], ['monthly_traffic_max', '月流量', bytes], ['expires_at', '过期', date]]} />
    </>
  )
}

function Plans({ data, reload }) {
  const [form, setForm] = useState({ plan_id: '', name: '', days: 30, tunnel_limit: 3, monthly_traffic_max: 10737418240, default_rate_limit: 0, regions: 'default' })
  return (
    <>
      <FormBand title="创建/更新套餐" action="保存" onSubmit={async () => { await api.post('/api/admin/plans', { ...form, days: Number(form.days), tunnel_limit: Number(form.tunnel_limit), monthly_traffic_max: Number(form.monthly_traffic_max), default_rate_limit: Number(form.default_rate_limit), regions: form.regions.split(',').map((s) => s.trim()).filter(Boolean) }); reload() }}>
        <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
        <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
        <Field label="天数" type="number" value={form.days} onChange={(v) => setForm({ ...form, days: v })} />
        <Field label="隧道数" type="number" value={form.tunnel_limit} onChange={(v) => setForm({ ...form, tunnel_limit: v })} />
        <Field label="月流量 bytes" type="number" value={form.monthly_traffic_max} onChange={(v) => setForm({ ...form, monthly_traffic_max: v })} />
        <Field label="限速 B/s" type="number" value={form.default_rate_limit} onChange={(v) => setForm({ ...form, default_rate_limit: v })} />
        <Field label="区域 CSV" value={form.regions} onChange={(v) => setForm({ ...form, regions: v })} />
      </FormBand>
      <RegionForm reload={reload} />
      <DataSection title="套餐列表" rows={data.plans} cols={[['plan_id', 'ID'], ['name', '名称'], ['days', '天数'], ['tunnel_limit', '隧道'], ['monthly_traffic_max', '月流量', bytes], ['default_rate_limit', '限速', (v) => v ? `${bytes(v)}/s` : '不限速'], ['regions', '区域', (v) => (v || []).join(', ')]]} />
    </>
  )
}

function RegionForm({ reload }) {
  const [form, setForm] = useState({ region_id: '', name: '' })
  return <FormBand title="区域" action="保存区域" onSubmit={async () => { await api.post('/api/admin/regions', form); setForm({ region_id: '', name: '' }); reload() }}>
    <Field label="区域 ID" value={form.region_id} onChange={(v) => setForm({ ...form, region_id: v })} />
    <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
  </FormBand>
}

function Cards({ data, reload }) {
  const [form, setForm] = useState({ plan_id: data.plans[0]?.plan_id || 'trial', count: 10 })
  useEffect(() => { if (data.plans[0]?.plan_id && form.plan_id === 'trial') setForm((f) => ({ ...f, plan_id: data.plans[0].plan_id })) }, [data.plans])
  return (
    <>
      <FormBand title="批量生成卡密" action="生成" onSubmit={async () => { await api.post('/api/admin/cards/batch', { plan_id: form.plan_id, count: Number(form.count) }); reload() }}>
        <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
        <Field label="数量" type="number" value={form.count} onChange={(v) => setForm({ ...form, count: v })} />
      </FormBand>
      <DataSection title="卡密列表" rows={data.cards} cols={[['code', '卡密', (v) => <CopyValue value={v} />], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户'], ['redeemed_at', '兑换时间', date]]} />
    </>
  )
}

function ClientHome({ me, data, reload }) {
  const defaultNode = data.nodes[0]?.node_id || ''
  const [form, setForm] = useState({ client_id: 'web-client', node_id: defaultNode, protocol: 'tcp', target_addr: '127.0.0.1:8080', external_port: 0 })
  useEffect(() => { if (!form.node_id && defaultNode) setForm((f) => ({ ...f, node_id: defaultNode })) }, [defaultNode])
  return (
    <>
      <section className="notice">
        <CheckCircle2 size={18} />
        <span>当前套餐 {me.plan_id || '未开通'}，可用区域 {(me.regions || []).join(', ') || '无'}，到期 {date(me.expires_at)}</span>
      </section>
      <Redeem reload={reload} compact />
      <FormBand title="创建隧道" action="创建" onSubmit={async () => { await api.post('/api/tunnels', { ...form, external_port: Number(form.external_port) }); reload() }}>
        <Field label="客户端 ID" value={form.client_id} onChange={(v) => setForm({ ...form, client_id: v })} />
        <Field label="节点 ID" value={form.node_id} onChange={(v) => setForm({ ...form, node_id: v })} />
        <SelectField label="协议" value={form.protocol} onChange={(v) => setForm({ ...form, protocol: v })} options={['tcp', 'udp']} />
        <Field label="本地目标" value={form.target_addr} onChange={(v) => setForm({ ...form, target_addr: v })} />
        <Field label="公网端口 0=自动" type="number" value={form.external_port} onChange={(v) => setForm({ ...form, external_port: v })} />
      </FormBand>
      <DataSection title="我的隧道" rows={data.tunnels} cols={[['tunnel_id', 'ID'], ['protocol', '协议'], ['public_host', '公网'], ['external_port', '端口'], ['target_addr', '目标'], ['status', '状态']]} />
    </>
  )
}

function Redeem({ reload, compact }) {
  const [code, setCode] = useState('')
  const [message, setMessage] = useState('')
  return <FormBand title={compact ? '兑换卡密' : '输入卡密开通套餐'} action="兑换" onSubmit={async () => { const out = await api.post('/api/cards/redeem', { code }); setMessage(`兑换成功：${out.plan_id}`); setCode(''); reload?.() }}>
    <Field label="卡密" value={code} onChange={setCode} />
    {message && <div className="success">{message}</div>}
  </FormBand>
}

function Nodes({ nodes }) {
  return <DataSection title="节点列表" rows={nodes} cols={[['node_id', '节点'], ['region_id', '区域'], ['addr', '隧道入口'], ['public_domain', '域名'], ['port_start', '起始端口'], ['port_end', '结束端口'], ['last_seen_at', '最后心跳', date]]} />
}

function Tunnels({ tunnels }) {
  return <DataSection title="隧道列表" rows={tunnels} cols={[['tunnel_id', 'ID'], ['client_id', '客户端'], ['node_id', '节点'], ['region_id', '区域'], ['protocol', '协议'], ['public_host', '公网'], ['external_port', '端口'], ['target_addr', '目标'], ['rx_bytes', 'Rx', bytes], ['tx_bytes', 'Tx', bytes], ['status', '状态']]} />
}

function FormBand({ title, action, children, onSubmit }) {
  const [error, setError] = useState('')
  async function submit(e) {
    e.preventDefault()
    setError('')
    try { await onSubmit() } catch (err) { setError(err.message) }
  }
  return <form className="form-band" onSubmit={submit}><h2>{title}</h2><div className="form-grid">{children}</div>{error && <div className="error">{error}</div>}<button className="primary" type="submit"><Plus size={16} />{action}</button></form>
}

function Field({ label, value, onChange, type = 'text' }) {
  return <label>{label}<input type={type} value={value ?? ''} onChange={(e) => onChange(e.target.value)} /></label>
}

function SelectField({ label, value, onChange, options }) {
  return <label>{label}<select value={value} onChange={(e) => onChange(e.target.value)}>{options.map((o) => <option key={o} value={o}>{o}</option>)}</select></label>
}

function DataSection({ title, rows, cols }) {
  return <section className="data-section"><h2>{title}</h2><div className="table-wrap"><table><thead><tr>{cols.map(([, label]) => <th key={label}>{label}</th>)}</tr></thead><tbody>{rows.length === 0 ? <tr><td colSpan={cols.length}>暂无数据</td></tr> : rows.map((row, idx) => <tr key={row.id || row.code || row.tunnel_id || row.node_id || idx}>{cols.map(([key, label, format]) => <td key={label}>{format ? format(row[key], row) : renderValue(row[key])}</td>)}</tr>)}</tbody></table></div></section>
}

function renderValue(v) {
  if (Array.isArray(v)) return v.join(', ')
  if (v === '' || v === null || v === undefined) return empty
  return String(v)
}

function CopyValue({ value }) {
  return <button className="copy" type="button" onClick={() => navigator.clipboard?.writeText(value)}><Copy size={14} />{value}</button>
}

createRoot(document.getElementById('root')).render(<App />)
