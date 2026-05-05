import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Activity, CircleDollarSign, Gauge, Globe2, Layers3, LogOut, Network, RefreshCw, Shield, Ticket, Users, Zap } from 'lucide-react'
import { api, array, bytes, CopyValue, DataSection, date, DateTimeField, Field, FormBand, fromLocalDateTimeInput, Kpi, Loading, toLocalDateTimeInput, useAuth } from '../shared/api.jsx'

function AdminApp() {
  const auth = useAuth('admin')
  if (auth.loading) return <Loading />
  if (!auth.token || !auth.me) {
    window.location.replace('/login')
    return null
  }
  return <AdminConsole me={auth.me} onLogout={async () => { await auth.logout(); window.location.replace('/login') }} />
}

function AdminConsole({ me, onLogout }) {
  const [tab, setTab] = useState('overview')
  const [data, setData] = useState({ customers: [], nodes: [], tunnels: [], plans: [], regions: [], cards: [], auditLogs: [] })
  const [error, setError] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)

  useEffect(() => {
    let active = true
    async function load() {
      setError('')
      try {
        const [nodes, tunnels, plans, customers, regions, cards, auditLogs] = await Promise.all([
          api.get('/api/nodes/available'),
          api.get('/api/tunnels'),
          api.get('/api/plans'),
          api.get('/api/admin/customers'),
          api.get('/api/admin/regions'),
          api.get('/api/admin/cards'),
          api.get('/api/admin/audit-logs')
        ])
        if (active) setData({ nodes: array(nodes), tunnels: array(tunnels), plans: array(plans), customers: array(customers), regions: array(regions), cards: array(cards), auditLogs: array(auditLogs) })
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [refreshKey])

  const tabs = [['overview', '总览', Activity], ['customers', '客户', Users], ['plans', '套餐', CircleDollarSign], ['cards', '卡密', Ticket], ['nodes', '节点', Globe2], ['tunnels', '隧道', Layers3], ['audit', '审计', Shield]]
  const totalBytes = data.tunnels.reduce((sum, t) => sum + (t.rx_bytes || 0) + (t.tx_bytes || 0), 0)
  return (
    <main className="app-shell">
      <aside className="sidebar">
        <div className="brand-row"><Network size={24} /><span>NetFlow</span></div>
        <nav>{tabs.map(([id, label, Icon]) => <button key={id} className={tab === id ? 'active' : ''} onClick={() => setTab(id)}><Icon size={18} />{label}</button>)}</nav>
        <button className="logout" onClick={onLogout}><LogOut size={16} />退出登录</button>
      </aside>
      <section className="main-panel">
        <header className="topbar">
          <div><h1>管理后台</h1><p>{me.username} · admin</p></div>
          <button className="ghost" onClick={() => setRefreshKey((v) => v + 1)}><RefreshCw size={16} />刷新</button>
        </header>
        {error && <div className="error">{error}</div>}
        <section className="kpis">
          <Kpi icon={Users} label="客户" value={data.customers.length} />
          <Kpi icon={Globe2} label="节点" value={data.nodes.length} />
          <Kpi icon={Layers3} label="隧道" value={data.tunnels.length} />
          <Kpi icon={Gauge} label="总流量" value={bytes(totalBytes)} />
        </section>
        {tab === 'overview' && <AdminOverview data={data} />}
        {tab === 'customers' && <Customers data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'plans' && <Plans data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'cards' && <Cards data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'nodes' && <Nodes nodes={data.nodes} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'tunnels' && <Tunnels tunnels={data.tunnels} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'audit' && <DataSection title="审计日志" rows={data.auditLogs} cols={[['created_at', '时间', date], ['actor_name', '操作人'], ['action', '动作'], ['target', '目标'], ['ip', 'IP'], ['user_agent', '客户端']]} />}
      </section>
    </main>
  )
}

function AdminOverview({ data }) {
  return <div className="content-grid">
    <DataSection title="近期卡密" rows={data.cards.slice(0, 8)} cols={[['code', '卡密'], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户']]} />
    <DataSection title="节点容量" rows={data.nodes} cols={[['node_id', '节点'], ['region_id', '区域'], ['addr', '入口'], ['port_start', '起始端口'], ['port_end', '结束端口']]} />
  </div>
}

function Customers({ data, reload }) {
  const blank = { username: '', password: '', tunnel_limit: 3, monthly_traffic_max: 10737418240, default_rate_limit: 0, expires_at: '', disabled: false }
  const [form, setForm] = useState(blank)
  const [editing, setEditing] = useState(null)

  function edit(row) {
    setEditing(row.user_id)
    setForm({
      username: row.username,
      password: '',
      tunnel_limit: row.tunnel_limit || 0,
      monthly_traffic_max: row.monthly_traffic_max || 0,
      default_rate_limit: row.default_rate_limit || 0,
      expires_at: toLocalDateTimeInput(row.expires_at),
      disabled: Boolean(row.disabled_at)
    })
  }

  async function save() {
    const payload = { ...form, tunnel_limit: Number(form.tunnel_limit), monthly_traffic_max: Number(form.monthly_traffic_max), default_rate_limit: Number(form.default_rate_limit), expires_at: fromLocalDateTimeInput(form.expires_at) }
    if (editing) await api.put(`/api/admin/users/${editing}`, payload)
    else await api.post('/api/admin/customers', payload)
    setEditing(null)
    setForm(blank)
    reload()
  }

  return (
    <>
      <FormBand title={editing ? '编辑客户' : '创建客户'} action={editing ? '保存修改' : '创建'} onSubmit={save}>
        <Field label="账号" value={form.username} onChange={(v) => setForm({ ...form, username: v })} />
        <Field label={editing ? '新密码 留空不变' : '密码'} type="password" value={form.password} onChange={(v) => setForm({ ...form, password: v })} />
        <Field label="隧道数" type="number" value={form.tunnel_limit} onChange={(v) => setForm({ ...form, tunnel_limit: v })} />
        <Field label="月流量 bytes" type="number" value={form.monthly_traffic_max} onChange={(v) => setForm({ ...form, monthly_traffic_max: v })} />
        <Field label="限速 B/s" type="number" value={form.default_rate_limit} onChange={(v) => setForm({ ...form, default_rate_limit: v })} />
        <DateTimeField label="过期时间" value={form.expires_at} onChange={(v) => setForm({ ...form, expires_at: v })} />
        <label>账号状态<select value={form.disabled ? 'disabled' : 'enabled'} onChange={(e) => setForm({ ...form, disabled: e.target.value === 'disabled' })}><option value="enabled">enabled</option><option value="disabled">disabled</option></select></label>
        {editing && <button className="ghost" type="button" onClick={() => { setEditing(null); setForm(blank) }}>取消编辑</button>}
      </FormBand>
      <DataSection title="客户列表" rows={data.customers} cols={[
        ['username', '账号'], ['role', '角色'], ['plan_id', '套餐'], ['tunnel_limit', '隧道'], ['monthly_traffic_max', '月流量', bytes],
        ['expires_at', '过期', (v) => isNever(v) ? '永不过期' : date(v)], ['disabled_at', '禁用', date],
        ['user_id', '操作', (_, row) => <div className="row-actions"><button className="ghost" type="button" onClick={() => edit(row)}>编辑</button><button className="danger" type="button" onClick={async () => { if (!window.confirm(`删除客户 ${row.username}？`)) return; await api.del(`/api/admin/users/${row.user_id}`); reload() }}>删除</button></div>]
      ]} />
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
  return <>
    <FormBand title="批量生成卡密" action="生成" onSubmit={async () => { await api.post('/api/admin/cards/batch', { plan_id: form.plan_id, count: Number(form.count) }); reload() }}>
      <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
      <Field label="数量" type="number" value={form.count} onChange={(v) => setForm({ ...form, count: v })} />
    </FormBand>
    <DataSection title="卡密列表" rows={data.cards} cols={[['code', '卡密', (v) => <CopyValue value={v} />], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户'], ['redeemed_at', '兑换时间', date]]} />
  </>
}

function Nodes({ nodes, reload }) {
  return <DataSection title="节点列表" rows={nodes} cols={[['node_id', '节点'], ['status', '状态'], ['region_id', '区域'], ['addr', '入口'], ['public_domain', '域名'], ['port_start', '起始端口'], ['port_end', '结束端口'], ['last_seen_at', '最后心跳', date], ['node_id', '操作', (_, row) => row.status === 'disabled' ? '已禁用' : <button className="danger" type="button" onClick={async () => { if (!window.confirm(`禁用节点 ${row.node_id}？`)) return; await api.post(`/api/admin/nodes/${row.node_id}/disable`, {}); reload() }}>禁用</button>]]} />
}

function Tunnels({ tunnels, reload }) {
  return <DataSection title="隧道列表" rows={tunnels} cols={[['tunnel_id', 'ID'], ['client_id', '客户端'], ['node_id', '节点'], ['protocol', '协议'], ['public_host', '公网'], ['external_port', '端口'], ['target_addr', '目标'], ['rx_bytes', 'Rx', bytes], ['tx_bytes', 'Tx', bytes], ['status', '状态'], ['tunnel_id', '操作', (_, row) => row.status === 'closed' ? '已关闭' : <button className="danger" type="button" onClick={async () => { if (!window.confirm(`关闭隧道 ${row.tunnel_id}？`)) return; await api.post(`/api/admin/tunnels/${row.tunnel_id}/close`, {}); reload() }}>关闭</button>]]} />
}

function isNever(v) {
  return !v || String(v).startsWith('9999-12-31')
}

createRoot(document.getElementById('root')).render(<AdminApp />)
