import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Activity, CircleDollarSign, Gauge, Globe2, Layers3, LogOut, Network, RefreshCw, Shield, Ticket, Users, Zap } from 'lucide-react'
import { api, array, bytes, CopyValue, DataSection, date, DateTimeField, Field, FormBand, formatHostPort, fromLocalDateTimeInput, Kpi, Loading, money, Notice, SelectField, toLocalDateTimeInput, useAuth } from '../shared/api.jsx'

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
  const [data, setData] = useState({
    customers: [], nodes: [], tunnels: [], plans: [], regions: [], cards: [],
    auditLogs: [], tenants: [], aclRules: [], orders: [], billing: [], summary: null
  })
  const [error, setError] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)
  const [autoRefresh, setAutoRefresh] = useState(true)

  useEffect(() => {
    if (!autoRefresh) return
    const id = setInterval(() => setRefreshKey((v) => v + 1), 10000)
    return () => clearInterval(id)
  }, [autoRefresh])

  useEffect(() => {
    let active = true
    async function load() {
      setError('')
      try {
        const [nodes, tunnels, plans, customers, regions, cards, auditLogs, tenants, aclRules, orders, billing, summary] = await Promise.all([
          api.get('/api/nodes/available'),
          api.get('/api/tunnels'),
          api.get('/api/plans'),
          api.get('/api/admin/customers'),
          api.get('/api/admin/regions'),
          api.get('/api/admin/cards'),
          api.get('/api/admin/audit-logs'),
          api.get('/api/admin/tenants'),
          api.get('/api/admin/acl/rules'),
          api.get('/api/admin/orders'),
          api.get('/api/admin/billing'),
          api.get('/api/admin/metrics/summary')
        ])
        if (active) {
          setData({
            nodes: array(nodes),
            tunnels: array(tunnels),
            plans: array(plans),
            customers: array(customers),
            regions: array(regions),
            cards: array(cards),
            auditLogs: array(auditLogs),
            tenants: array(tenants),
            aclRules: array(aclRules),
            orders: array(orders),
            billing: array(billing),
            summary
          })
        }
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [refreshKey])

  const reload = () => setRefreshKey((v) => v + 1)
  const tabs = [
    ['overview', '观测总览', Activity],
    ['tenants', '租户隔离', Zap],
    ['customers', '客户', Users],
    ['plans', '套餐', CircleDollarSign],
    ['orders', '订单账单', CircleDollarSign],
    ['cards', '卡密', Ticket],
    ['nodes', '节点', Globe2],
    ['tunnels', '隧道', Layers3],
    ['acl', 'ACL 规则', Shield],
    ['audit', '审计', Shield]
  ]
  const totalBytes = data.tunnels.reduce((sum, t) => sum + (t.rx_bytes || 0) + (t.tx_bytes || 0), 0)
  const summary = data.summary || {}
  return (
    <main className="app-shell">
      <aside className="sidebar">
        <div className="brand-row"><Network size={24} /><span>NetFlow</span></div>
        <nav>{tabs.map(([id, label, Icon]) => <button key={id} className={tab === id ? 'active' : ''} onClick={() => setTab(id)}><Icon size={18} />{label}</button>)}</nav>
        <button className="logout" onClick={onLogout}><LogOut size={16} />退出登录</button>
      </aside>
      <section className="main-panel">
        <header className="topbar">
          <div><h1>管理后台</h1><p>{me.username} · admin · Redis {summary.redis_enabled ? (summary.redis_healthy ? '在线' : '异常(已降级)') : '未启用(内存缓存)'}</p></div>
          <div className="row-actions">
            <button className={autoRefresh ? 'ghost active-toggle' : 'ghost'} onClick={() => setAutoRefresh((v) => !v)}>{autoRefresh ? '自动刷新: 开(10s)' : '自动刷新: 关'}</button>
            <button className="ghost" onClick={reload}><RefreshCw size={16} />刷新</button>
          </div>
        </header>
        {error && <div className="error">{error}</div>}
        <section className="kpis">
          <Kpi icon={Globe2} label="在线节点" value={`${summary.nodes_online ?? 0} / ${data.nodes.length}`} />
          <Kpi icon={Layers3} label="活跃隧道" value={`${summary.tunnels_active ?? 0} / ${data.tunnels.length}`} />
          <Kpi icon={CircleDollarSign} label="已付营收" value={money(summary.revenue_cents || 0)} />
          <Kpi icon={Gauge} label="总流量" value={bytes(totalBytes)} />
        </section>
        {tab === 'overview' && <AdminOverview data={data} />}
        {tab === 'tenants' && <Tenants tenants={data.tenants} reload={reload} />}
        {tab === 'customers' && <Customers data={data} reload={reload} />}
        {tab === 'plans' && <Plans data={data} reload={reload} />}
        {tab === 'orders' && <AdminOrders orders={data.orders} billing={data.billing} reload={reload} />}
        {tab === 'cards' && <Cards data={data} reload={reload} />}
        {tab === 'nodes' && <Nodes nodes={data.nodes} reload={reload} />}
        {tab === 'tunnels' && <Tunnels tunnels={data.tunnels} reload={reload} />}
        {tab === 'acl' && <AdminACL rules={data.aclRules} reload={reload} />}
        {tab === 'audit' && <DataSection title="审计日志" rows={data.auditLogs} cols={[['created_at', '时间', date], ['tenant_id', '租户'], ['actor_name', '操作人'], ['action', '动作'], ['target', '目标'], ['ip', 'IP'], ['user_agent', '客户端']]} />}
      </section>
    </main>
  )
}

function AdminOverview({ data }) {
  const s = data.summary || {}
  return (
    <>
      <Notice>
        <span>
          租户 {s.tenants_count ?? data.tenants.length} · ACL 规则 {s.acl_rules_count ?? data.aclRules.length} · 待付订单 {s.orders_pending ?? 0} · 已付订单 {s.orders_paid ?? 0} · Prometheus 指标地址 /metrics
        </span>
      </Notice>
      <div className="content-grid">
        <DataSection title="节点实时状态与短期指标" rows={s.realtime_nodes || []} cols={[
          ['node_id', '节点'], ['region_id', '区域'], ['status', '状态'], ['online_source', '状态源'],
          ['active_connections', '活跃连接'], ['rx_bytes', '短期 Rx', bytes], ['tx_bytes', '短期 Tx', bytes]
        ]} />
        <DataSection title="近期订单" rows={data.orders.slice(0, 8)} cols={[
          ['order_id', '订单号'], ['plan_id', '套餐'], ['amount_cents', '金额', (v, row) => money(v, row.currency)],
          ['status', '状态'], ['provider', '渠道']
        ]} />
      </div>
      <div className="content-grid">
        <DataSection title="近期卡密" rows={data.cards.slice(0, 8)} cols={[['code', '卡密'], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户']]} />
        <DataSection title="节点容量" rows={data.nodes} cols={[['node_id', '节点'], ['tenant_id', '租户'], ['transport', '传输'], ['port_start', '起始端口'], ['port_end', '结束端口']]} />
      </div>
    </>
  )
}

function Tenants({ tenants, reload }) {
  const [form, setForm] = useState({ tenant_id: '', name: '', status: 'active' })
  return (
    <>
      <FormBand title="创建 / 更新租户" action="保存租户" onSubmit={async () => {
        await api.post('/api/admin/tenants', form)
        setForm({ tenant_id: '', name: '', status: 'active' })
        reload()
      }}>
        <Field label="租户 ID" value={form.tenant_id} onChange={(v) => setForm({ ...form, tenant_id: v })} />
        <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
        <SelectField label="状态" value={form.status} onChange={(v) => setForm({ ...form, status: v })} options={['active', 'disabled']} />
      </FormBand>
      <DataSection title="租户列表" rows={tenants} cols={[['tenant_id', 'ID'], ['name', '名称'], ['status', '状态'], ['created_at', '创建时间', date]]} />
    </>
  )
}

function Customers({ data, reload }) {
  const blank = { tenant_id: 'default', username: '', password: '', tunnel_limit: 3, monthly_traffic_max: 10737418240, default_rate_limit: 0, expires_at: '', disabled: false }
  const [form, setForm] = useState(blank)
  const [editing, setEditing] = useState(null)

  function edit(row) {
    setEditing(row.user_id)
    setForm({
      tenant_id: row.tenant_id || 'default',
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
        <Field label="租户 ID" value={form.tenant_id} onChange={(v) => setForm({ ...form, tenant_id: v })} />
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
        ['username', '账号'], ['tenant_id', '租户'], ['role', '角色'], ['plan_id', '套餐'], ['tunnel_limit', '隧道'], ['monthly_traffic_max', '月流量', bytes],
        ['expires_at', '过期', (v) => isNever(v) ? '永不过期' : date(v)], ['disabled_at', '禁用', date],
        ['user_id', '操作', (_, row) => <div className="row-actions"><button className="ghost" type="button" onClick={() => edit(row)}>编辑</button><button className="danger" type="button" onClick={async () => { if (!window.confirm(`删除客户 ${row.username}？`)) return; await api.del(`/api/admin/users/${row.user_id}`); reload() }}>删除</button></div>]
      ]} />
    </>
  )
}

function Plans({ data, reload }) {
  const [form, setForm] = useState({ plan_id: '', name: '', days: 30, tunnel_limit: 3, monthly_traffic_max: 10737418240, default_rate_limit: 0, price_cents: 990, currency: 'CNY', regions: 'default' })
  return (
    <>
      <FormBand title="创建/更新套餐" action="保存" onSubmit={async () => {
        await api.post('/api/admin/plans', {
          ...form,
          days: Number(form.days),
          tunnel_limit: Number(form.tunnel_limit),
          monthly_traffic_max: Number(form.monthly_traffic_max),
          default_rate_limit: Number(form.default_rate_limit),
          price_cents: Number(form.price_cents),
          regions: form.regions.split(',').map((s) => s.trim()).filter(Boolean)
        })
        reload()
      }}>
        <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
        <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
        <Field label="价格(分)" type="number" value={form.price_cents} onChange={(v) => setForm({ ...form, price_cents: v })} />
        <Field label="币种" value={form.currency} onChange={(v) => setForm({ ...form, currency: v })} />
        <Field label="天数" type="number" value={form.days} onChange={(v) => setForm({ ...form, days: v })} />
        <Field label="隧道数" type="number" value={form.tunnel_limit} onChange={(v) => setForm({ ...form, tunnel_limit: v })} />
        <Field label="月流量 bytes" type="number" value={form.monthly_traffic_max} onChange={(v) => setForm({ ...form, monthly_traffic_max: v })} />
        <Field label="限速 B/s" type="number" value={form.default_rate_limit} onChange={(v) => setForm({ ...form, default_rate_limit: v })} />
        <Field label="区域 CSV" value={form.regions} onChange={(v) => setForm({ ...form, regions: v })} />
      </FormBand>
      <RegionForm reload={reload} />
      <DataSection title="套餐列表" rows={data.plans} cols={[
        ['plan_id', 'ID'], ['name', '名称'], ['price_cents', '价格', (v, row) => money(v, row.currency)],
        ['days', '天数'], ['tunnel_limit', '隧道'], ['monthly_traffic_max', '月流量', bytes],
        ['default_rate_limit', '限速', (v) => v ? `${bytes(v)}/s` : '不限速'], ['regions', '区域', (v) => (v || []).join(', ')]
      ]} />
    </>
  )
}

function AdminOrders({ orders, billing, reload }) {
  return (
    <>
      <DataSection title="订单列表" rows={orders} cols={[
        ['order_id', '订单号', (v) => <CopyValue value={v} />], ['tenant_id', '租户'], ['user_id', '用户'],
        ['plan_id', '套餐'], ['amount_cents', '金额', (v, row) => money(v, row.currency)],
        ['provider', '渠道'], ['status', '状态'], ['paid_at', '支付时间', date], ['created_at', '创建时间', date],
        ['order_id', '操作', (_, row) => row.status === 'pending'
          ? <div className="row-actions">
              <button className="ghost" type="button" onClick={async () => { if (!window.confirm(`确认人工入账订单 ${row.order_id}？`)) return; await api.post(`/api/admin/orders/${row.order_id}/mark-paid`, {}); reload() }}>确认支付</button>
              <button className="danger" type="button" onClick={async () => { await api.post(`/api/admin/orders/${row.order_id}/cancel`, {}); reload() }}>取消</button>
            </div>
          : '-']
      ]} />
      <DataSection title="账单流水" rows={billing} cols={[
        ['created_at', '时间', date], ['tenant_id', '租户'], ['user_id', '用户'], ['kind', '类型'], ['amount', '金额(分)'], ['note', '备注']
      ]} />
    </>
  )
}

function AdminACL({ rules, reload }) {
  const [form, setForm] = useState({ tenant_id: 'default', user_id: '', tunnel_id: '', action: 'deny', cidr: '', protocol: 'any', target_pattern: '', priority: 100, note: '' })
  return (
    <>
      <FormBand title="创建 ACL 规则" action="保存规则" onSubmit={async () => {
        await api.post('/api/admin/acl/rules', { ...form, priority: Number(form.priority), enabled: true })
        setForm({ tenant_id: 'default', user_id: '', tunnel_id: '', action: 'deny', cidr: '', protocol: 'any', target_pattern: '', priority: 100, note: '' })
        reload()
      }}>
        <Field label="租户 ID" value={form.tenant_id} onChange={(v) => setForm({ ...form, tenant_id: v })} />
        <Field label="用户 ID (可空)" value={form.user_id} onChange={(v) => setForm({ ...form, user_id: v })} />
        <Field label="隧道 ID (可空)" value={form.tunnel_id} onChange={(v) => setForm({ ...form, tunnel_id: v })} />
        <SelectField label="动作" value={form.action} onChange={(v) => setForm({ ...form, action: v })} options={['allow', 'deny']} />
        <SelectField label="协议" value={form.protocol} onChange={(v) => setForm({ ...form, protocol: v })} options={['any', 'tcp', 'udp']} />
        <Field label="来源 CIDR" value={form.cidr} onChange={(v) => setForm({ ...form, cidr: v })} />
        <Field label="目标限制 (如 *:22)" value={form.target_pattern} onChange={(v) => setForm({ ...form, target_pattern: v })} />
        <Field label="优先级" type="number" value={form.priority} onChange={(v) => setForm({ ...form, priority: v })} />
        <Field label="备注" value={form.note} onChange={(v) => setForm({ ...form, note: v })} />
      </FormBand>
      <DataSection title="全部 ACL 规则" rows={rules} cols={[
        ['priority', '优先级'], ['tenant_id', '租户'], ['user_id', '用户'], ['tunnel_id', '隧道'],
        ['action', '动作'], ['protocol', '协议'], ['cidr', 'CIDR'], ['target_pattern', '目标匹配'], ['note', '备注'],
        ['rule_id', '操作', (_, row) => <button className="danger" type="button" onClick={async () => { await api.del(`/api/admin/acl/rules/${row.rule_id}`); reload() }}>删除</button>]
      ]} />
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
  const [lastBatch, setLastBatch] = useState([])
  useEffect(() => { if (data.plans[0]?.plan_id && form.plan_id === 'trial') setForm((f) => ({ ...f, plan_id: data.plans[0].plan_id })) }, [data.plans])
  const unusedCodes = data.cards.filter((c) => c.status === 'unused').map((c) => c.code).join('\n')
  return <>
    <FormBand title="批量生成卡密" action="生成" onSubmit={async () => {
      const created = await api.post('/api/admin/cards/batch', { plan_id: form.plan_id, count: Number(form.count) })
      setLastBatch(array(created))
      reload()
    }}>
      <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
      <Field label="数量" type="number" value={form.count} onChange={(v) => setForm({ ...form, count: v })} />
      {lastBatch.length > 0 && <div className="success">本次已生成 {lastBatch.length} 张卡密：<CopyValue label="复制本批卡密" value={lastBatch.map((c) => c.code).join('\n')} /></div>}
    </FormBand>
    <DataSection
      title="卡密列表"
      rows={data.cards}
      actions={unusedCodes ? <CopyValue label="复制全部未使用卡密" value={unusedCodes} /> : null}
      cols={[['code', '卡密', (v) => <CopyValue value={v} />], ['plan_id', '套餐'], ['status', '状态'], ['redeemed_by', '兑换用户'], ['redeemed_at', '兑换时间', date]]}
    />
  </>
}

function Nodes({ nodes, reload }) {
  return <DataSection title="节点列表" rows={nodes} cols={[
    ['node_id', '节点'], ['status', '状态'], ['online_source', '在线源'], ['tenant_id', '专属租户'],
    ['region_id', '区域'], ['transport', '主传输'], ['transport_addrs', '支持传输', (v) => v ? Object.keys(v).join(', ') : 'tcp'],
    ['active_connections', '连接数'], ['addr', '入口'], ['public_domain', '域名'],
    ['port_start', '起始端口'], ['port_end', '结束端口'], ['last_seen_at', '最后心跳', date],
    ['node_id', '操作', (_, row) => row.status === 'disabled' ? '已禁用' : <button className="danger" type="button" onClick={async () => { if (!window.confirm(`禁用节点 ${row.node_id}？`)) return; await api.post(`/api/admin/nodes/${row.node_id}/disable`, {}); reload() }}>禁用</button>]
  ]} />
}

function Tunnels({ tunnels, reload }) {
  return <DataSection title="隧道列表" rows={tunnels} cols={[
    ['tunnel_id', 'ID'], ['tenant_id', '租户'], ['client_id', '客户端'], ['node_id', '节点'], ['protocol', '协议'],
    ['public_host', '公网', (v, row) => <CopyValue value={formatHostPort(v, row.external_port)} />],
    ['target_addr', '目标'], ['rx_bytes', 'Rx', bytes], ['tx_bytes', 'Tx', bytes], ['status', '状态'],
    ['tunnel_id', '操作', (_, row) => row.status === 'closed' ? '已关闭' : <button className="danger" type="button" onClick={async () => { if (!window.confirm(`关闭隧道 ${row.tunnel_id}？`)) return; await api.post(`/api/admin/tunnels/${row.tunnel_id}/close`, {}); reload() }}>关闭</button>]
  ]} />
}

function isNever(v) {
  return !v || String(v).startsWith('9999-12-31')
}

createRoot(document.getElementById('root')).render(<AdminApp />)
