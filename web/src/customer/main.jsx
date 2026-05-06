import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Activity, CheckCircle2, Gauge, Globe2, Layers3, LogOut, Network, RefreshCw, Ticket, Zap } from 'lucide-react'
import { api, array, bytes, CopyValue, DataSection, date, Field, FormBand, Kpi, Loading, Notice, SelectField, useAuth } from '../shared/api.jsx'

function CustomerApp() {
  const auth = useAuth()
  if (auth.loading) return <Loading />
  if (!auth.token || !auth.me) {
    window.location.replace('/login')
    return null
  }
  return <CustomerConsole me={auth.me} onLogout={async () => { await auth.logout(); window.location.replace('/login') }} />
}

function CustomerConsole({ me, onLogout }) {
  const [tab, setTab] = useState('client')
  const [data, setData] = useState({ nodes: [], tunnels: [], plans: [] })
  const [error, setError] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)

  useEffect(() => {
    let active = true
    async function load() {
      setError('')
      try {
        const [nodes, tunnels, plans] = await Promise.all([
          api.get('/api/nodes/available'),
          api.get('/api/tunnels'),
          api.get('/api/plans')
        ])
        if (active) setData({ nodes: array(nodes), tunnels: array(tunnels), plans: array(plans) })
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [refreshKey])

  const tabs = [['client', '我的服务', Activity], ['redeem', '兑换卡密', Ticket], ['nodes', '可用节点', Globe2], ['tunnels', '我的隧道', Layers3]]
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
          <div><h1>客户控制台</h1><p>{me.username} · {me.plan_id || '未开通套餐'}</p></div>
          <button className="ghost" onClick={() => setRefreshKey((v) => v + 1)}><RefreshCw size={16} />刷新</button>
        </header>
        {error && <div className="error">{error}</div>}
        <section className="kpis">
          <Kpi icon={Globe2} label="可用节点" value={data.nodes.length} />
          <Kpi icon={Layers3} label="隧道数" value={data.tunnels.length} />
          <Kpi icon={Gauge} label="已统计流量" value={bytes(totalBytes)} />
          <Kpi icon={Zap} label="默认限速" value={me.default_rate_limit ? `${bytes(me.default_rate_limit)}/s` : '不限速'} />
        </section>
        {tab === 'client' && <ClientHome me={me} data={data} reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'redeem' && <Redeem reload={() => setRefreshKey((v) => v + 1)} />}
        {tab === 'nodes' && <Nodes nodes={data.nodes} />}
        {tab === 'tunnels' && <Tunnels tunnels={data.tunnels} />}
      </section>
    </main>
  )
}

function ClientHome({ me, data, reload }) {
  const defaultNode = data.nodes[0]?.node_id || ''
  const [form, setForm] = useState({ client_id: 'web-client', node_id: defaultNode, protocol: 'tcp', target_addr: '127.0.0.1:8080', external_port: 0 })
  useEffect(() => { if (!form.node_id && defaultNode) setForm((f) => ({ ...f, node_id: defaultNode })) }, [defaultNode])
  return (
    <>
      <Notice><span>当前套餐 {me.plan_id || '未开通'}，可用区域 {(me.regions || []).join(', ') || '无'}，到期 {date(me.expires_at)}</span></Notice>
      <Redeem reload={reload} compact />
      <FormBand title="创建隧道" action="创建" onSubmit={async () => { await api.post('/api/tunnels', { ...form, external_port: Number(form.external_port) }); reload() }}>
        <Field label="客户端 ID" value={form.client_id} onChange={(v) => setForm({ ...form, client_id: v })} />
        <label>节点<select value={form.node_id} onChange={(e) => setForm({ ...form, node_id: e.target.value })}>{data.nodes.map((n) => <option key={n.node_id} value={n.node_id}>{n.node_id} · {n.status}</option>)}</select></label>
        <SelectField label="协议" value={form.protocol} onChange={(v) => setForm({ ...form, protocol: v })} options={['tcp', 'udp']} />
        <Field label="本地目标" value={form.target_addr} onChange={(v) => setForm({ ...form, target_addr: v })} />
        <Field label="公网端口 0=自动" type="number" value={form.external_port} onChange={(v) => setForm({ ...form, external_port: v })} />
      </FormBand>
      <Tunnels tunnels={data.tunnels} />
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
  return <DataSection title="节点列表" rows={nodes} cols={[['node_id', '节点'], ['status', '状态'], ['region_id', '区域'], ['addr', '隧道入口'], ['public_domain', '域名'], ['port_start', '起始端口'], ['port_end', '结束端口'], ['last_seen_at', '最后心跳', date]]} />
}

function Tunnels({ tunnels }) {
  return <DataSection title="隧道列表" rows={tunnels} cols={[['tunnel_id', 'ID'], ['protocol', '协议'], ['public_host', '公网', (v, row) => <CopyValue value={`${v}:${row.external_port}`} />], ['target_addr', '目标'], ['rx_bytes', 'Rx', bytes], ['tx_bytes', 'Tx', bytes], ['status', '状态']]} />
}

createRoot(document.getElementById('root')).render(<CustomerApp />)
