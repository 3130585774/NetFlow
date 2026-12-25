import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  Activity,
  CircleDollarSign,
  Gauge,
  Globe2,
  Layers3,
  LogOut,
  Network,
  RefreshCw,
  Shield,
  Ticket,
  Zap,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import {
  api,
  array,
  bytes,
  CopyValue,
  DataSection,
  date,
  Field,
  FormBand,
  formatHostPort,
  Kpi,
  Loading,
  money,
  Notice,
  SelectField,
  useAuth,
} from '../shared/api'
import type {
  ACLRuleInfo,
  BillingRecordInfo,
  EntitlementInfo,
  NodeInfo,
  OrderInfo,
  PlanInfo,
  TunnelInfo,
  UserInfo,
} from '../shared/types'

interface CustomerData {
  nodes: NodeInfo[]
  tunnels: TunnelInfo[]
  plans: PlanInfo[]
  orders: OrderInfo[]
  billing: BillingRecordInfo[]
  aclRules: ACLRuleInfo[]
}

function CustomerApp() {
  const auth = useAuth()
  if (auth.loading) return <Loading />
  if (!auth.me) {
    window.location.replace('/login')
    return null
  }
  return (
    <CustomerConsole
      me={auth.me}
      onLogout={async () => {
        await auth.logout()
        window.location.replace('/login')
      }}
    />
  )
}

function CustomerConsole({ me, onLogout }: { me: UserInfo; onLogout: () => Promise<void> }) {
  const [tab, setTab] = useState('client')
  const [data, setData] = useState<CustomerData>({
    nodes: [],
    tunnels: [],
    plans: [],
    orders: [],
    billing: [],
    aclRules: [],
  })
  const [error, setError] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)
  const [autoRefresh, setAutoRefresh] = useState(false)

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
        const [nodes, tunnels, plans, orders, billing, aclRules] = await Promise.all([
          api.get<NodeInfo[]>('/api/nodes/available'),
          api.get<TunnelInfo[]>('/api/tunnels'),
          api.get<PlanInfo[]>('/api/plans'),
          api.get<OrderInfo[]>('/api/orders'),
          api.get<BillingRecordInfo[]>('/api/billing'),
          api.get<ACLRuleInfo[]>('/api/acl/rules'),
        ])
        if (active) {
          setData({
            nodes: array(nodes),
            tunnels: array(tunnels),
            plans: array(plans),
            orders: array(orders),
            billing: array(billing),
            aclRules: array(aclRules),
          })
        }
      } catch (err) {
        if (active) setError(err instanceof Error ? err.message : String(err))
      }
    }
    load()
    return () => {
      active = false
    }
  }, [refreshKey])

  const reload = () => setRefreshKey((v) => v + 1)
  const tabs: [string, string, LucideIcon][] = [
    ['client', '我的服务', Activity],
    ['orders', '套餐与订单', CircleDollarSign],
    ['redeem', '兑换卡密', Ticket],
    ['nodes', '可用节点', Globe2],
    ['tunnels', '我的隧道', Layers3],
    ['acl', '访问控制', Shield],
  ]
  const totalBytes = data.tunnels.reduce((sum, t) => sum + (t.rx_bytes || 0) + (t.tx_bytes || 0), 0)

  return (
    <main className="app-shell">
      <aside className="sidebar">
        <div className="brand-row">
          <Network size={24} />
          <span>NetFlow</span>
        </div>
        <nav>
          {tabs.map(([id, label, Icon]) => (
            <button key={id} className={tab === id ? 'active' : ''} onClick={() => setTab(id)}>
              <Icon size={18} />
              {label}
            </button>
          ))}
        </nav>
        <button className="logout" onClick={onLogout}>
          <LogOut size={16} />
          退出登录
        </button>
      </aside>
      <section className="main-panel">
        <header className="topbar">
          <div>
            <h1>客户控制台</h1>
            <p>
              {me.username} · 租户 {me.tenant_id || 'default'} · {me.plan_id || '未开通套餐'}
            </p>
          </div>
          <div className="row-actions">
            <button className={autoRefresh ? 'ghost active-toggle' : 'ghost'} onClick={() => setAutoRefresh((v) => !v)}>
              {autoRefresh ? '自动刷新: 开(10s)' : '自动刷新: 关'}
            </button>
            <button className="ghost" onClick={reload}>
              <RefreshCw size={16} />
              刷新
            </button>
          </div>
        </header>
        {error && <div className="error">{error}</div>}
        <section className="kpis">
          <Kpi icon={Globe2} label="可用节点" value={data.nodes.length} />
          <Kpi icon={Layers3} label="隧道数" value={data.tunnels.length} />
          <Kpi icon={Gauge} label="已统计流量" value={bytes(totalBytes)} />
          <Kpi icon={Zap} label="默认限速" value={me.default_rate_limit ? `${bytes(me.default_rate_limit)}/s` : '不限速'} />
        </section>
        {tab === 'client' && <ClientHome me={me} data={data} reload={reload} />}
        {tab === 'orders' && <Orders data={data} reload={reload} />}
        {tab === 'redeem' && <Redeem reload={reload} />}
        {tab === 'nodes' && <Nodes nodes={data.nodes} />}
        {tab === 'tunnels' && <Tunnels tunnels={data.tunnels} reload={reload} />}
        {tab === 'acl' && <ACLSection rules={data.aclRules} tunnels={data.tunnels} reload={reload} />}
      </section>
    </main>
  )
}

function ClientHome({ me, data, reload }: { me: UserInfo; data: CustomerData; reload: () => void }) {
  const defaultNode = data.nodes[0]?.node_id || ''
  const [form, setForm] = useState({
    client_id: 'web-client',
    node_id: defaultNode,
    protocol: 'tcp',
    target_addr: '127.0.0.1:8080',
    external_port: '0',
  })
  useEffect(() => {
    if (!form.node_id && defaultNode) setForm((f) => ({ ...f, node_id: defaultNode }))
  }, [defaultNode, form.node_id])

  return (
    <>
      <Notice>
        <span>
          当前套餐 {me.plan_id || '未开通'}，可用区域 {(me.regions || []).join(', ') || '无'}，到期 {date(me.expires_at)}
        </span>
      </Notice>
      <Redeem reload={reload} compact />
      <FormBand
        title="创建隧道"
        action="创建"
        onSubmit={async () => {
          await api.post('/api/tunnels', { ...form, external_port: Number(form.external_port) })
          reload()
        }}
      >
        <Field label="客户端 ID" value={form.client_id} onChange={(v) => setForm({ ...form, client_id: v })} />
        <label>
          节点
          <select value={form.node_id} onChange={(e) => setForm({ ...form, node_id: e.target.value })}>
            {data.nodes.map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.node_id} · {n.transport || 'tcp'} · {n.status}
              </option>
            ))}
          </select>
        </label>
        <SelectField label="协议" value={form.protocol} onChange={(v) => setForm({ ...form, protocol: v })} options={['tcp', 'udp']} />
        <Field label="本地目标" value={form.target_addr} onChange={(v) => setForm({ ...form, target_addr: v })} />
        <Field
          label="公网端口 0=自动"
          type="number"
          value={form.external_port}
          onChange={(v) => setForm({ ...form, external_port: v })}
        />
      </FormBand>
      <Tunnels tunnels={data.tunnels} reload={reload} />
    </>
  )
}

function Orders({ data, reload }: { data: CustomerData; reload: () => void }) {
  const defaultPlan = data.plans[0]?.plan_id || 'trial'
  const [form, setForm] = useState({ plan_id: defaultPlan, provider: 'mock' })
  const [createdOrder, setCreatedOrder] = useState<OrderInfo | null>(null)
  useEffect(() => {
    if (data.plans[0]?.plan_id && !form.plan_id) setForm((f) => ({ ...f, plan_id: data.plans[0].plan_id }))
  }, [data.plans, form.plan_id])

  return (
    <>
      <FormBand
        title="下单购买套餐"
        action="创建订单"
        onSubmit={async () => {
          const ord = await api.post<OrderInfo>('/api/orders', form)
          setCreatedOrder(ord)
          reload()
        }}
      >
        <label>
          套餐
          <select value={form.plan_id} onChange={(e) => setForm({ ...form, plan_id: e.target.value })}>
            {data.plans.map((p) => (
              <option key={p.plan_id} value={p.plan_id}>
                {p.name} ({p.plan_id}) · {money(p.price_cents, p.currency)} / {p.days}天
              </option>
            ))}
          </select>
        </label>
        <SelectField
          label="支付渠道"
          value={form.provider}
          onChange={(v) => setForm({ ...form, provider: v })}
          options={['mock', 'stripe', 'alipay', 'wechat']}
        />
        {createdOrder && <div className="success">订单已创建：{createdOrder.order_id}（等待支付回调）</div>}
      </FormBand>
      <DataSection
        title="可选套餐"
        rows={data.plans}
        cols={[
          ['plan_id', 'ID'],
          ['name', '名称'],
          ['price_cents', '价格', (v, row) => money(v, row.currency)],
          ['days', '天数'],
          ['tunnel_limit', '隧道数'],
          ['monthly_traffic_max', '月流量', bytes],
          ['regions', '区域'],
        ]}
      />
      <DataSection
        title="我的订单"
        rows={data.orders}
        cols={[
          ['order_id', '订单号', (v) => <CopyValue value={v} />],
          ['plan_id', '套餐'],
          ['amount_cents', '金额', (v, row) => money(v, row.currency)],
          ['provider', '渠道'],
          ['status', '状态'],
          ['created_at', '创建时间', date],
          ['paid_at', '支付时间', date],
          [
            'order_id',
            '操作',
            (_, row) =>
              row.status === 'pending' ? (
                <button
                  className="danger"
                  type="button"
                  onClick={async () => {
                    await api.post(`/api/orders/${row.order_id}/cancel`, {})
                    reload()
                  }}
                >
                  取消
                </button>
              ) : (
                '-'
              ),
          ],
        ]}
      />
      <DataSection
        title="账单记录"
        rows={data.billing}
        cols={[
          ['created_at', '时间', date],
          ['kind', '类型'],
          ['amount', '金额(分)'],
          ['note', '备注'],
        ]}
      />
    </>
  )
}

function ACLSection({
  rules,
  tunnels,
  reload,
}: {
  rules: ACLRuleInfo[]
  tunnels: TunnelInfo[]
  reload: () => void
}) {
  const [form, setForm] = useState({
    tunnel_id: '',
    action: 'allow',
    cidr: '',
    protocol: 'any',
    target_pattern: '',
    priority: '100',
    note: '',
  })
  return (
    <>
      <FormBand
        title="新增访问控制规则 (ACL)"
        action="添加规则"
        onSubmit={async () => {
          await api.post('/api/acl/rules', { ...form, priority: Number(form.priority), enabled: true })
          setForm({ tunnel_id: '', action: 'allow', cidr: '', protocol: 'any', target_pattern: '', priority: '100', note: '' })
          reload()
        }}
      >
        <label>
          生效隧道（空=全局）
          <select value={form.tunnel_id} onChange={(e) => setForm({ ...form, tunnel_id: e.target.value })}>
            <option value="">全部隧道</option>
            {tunnels.map((t) => (
              <option key={t.tunnel_id} value={t.tunnel_id}>
                {t.tunnel_id} ({t.protocol} :{t.external_port})
              </option>
            ))}
          </select>
        </label>
        <SelectField label="动作" value={form.action} onChange={(v) => setForm({ ...form, action: v })} options={['allow', 'deny']} />
        <SelectField label="协议" value={form.protocol} onChange={(v) => setForm({ ...form, protocol: v })} options={['any', 'tcp', 'udp']} />
        <Field label="来源 CIDR (如 1.2.3.4/32)" value={form.cidr} onChange={(v) => setForm({ ...form, cidr: v })} />
        <Field label="目标限制 (如 *:22)" value={form.target_pattern} onChange={(v) => setForm({ ...form, target_pattern: v })} />
        <Field label="优先级 (越小越先)" type="number" value={form.priority} onChange={(v) => setForm({ ...form, priority: v })} />
        <Field label="备注" value={form.note} onChange={(v) => setForm({ ...form, note: v })} />
      </FormBand>
      <DataSection
        title="ACL 规则列表"
        rows={rules}
        cols={[
          ['priority', '优先级'],
          ['action', '动作'],
          ['protocol', '协议'],
          ['cidr', '来源 CIDR'],
          ['target_pattern', '目标匹配'],
          ['tunnel_id', '隧道'],
          ['note', '备注'],
          [
            'rule_id',
            '操作',
            (_, row) => (
              <button
                className="danger"
                type="button"
                onClick={async () => {
                  await api.del(`/api/acl/rules/${row.rule_id}`)
                  reload()
                }}
              >
                删除
              </button>
            ),
          ],
        ]}
      />
    </>
  )
}

function Redeem({ reload, compact }: { reload?: () => void; compact?: boolean }) {
  const [code, setCode] = useState('')
  const [message, setMessage] = useState('')
  return (
    <FormBand
      title={compact ? '兑换卡密' : '输入卡密开通套餐'}
      action="兑换"
      onSubmit={async () => {
        const out = await api.post<EntitlementInfo>('/api/cards/redeem', { code })
        setMessage(`兑换成功：${out.plan_id}`)
        setCode('')
        reload?.()
      }}
    >
      <Field label="卡密" value={code} onChange={setCode} />
      {message && <div className="success">{message}</div>}
    </FormBand>
  )
}

function Nodes({ nodes }: { nodes: NodeInfo[] }) {
  const origin = window.location.origin
  return (
    <DataSection
      title="节点列表"
      rows={nodes}
      cols={[
        ['node_id', '节点'],
        ['status', '状态'],
        ['region_id', '区域'],
        ['transport', '主传输'],
        ['transport_addrs', '支持传输', (v) => (v ? Object.keys(v).join(', ') : 'tcp')],
        ['addr', '隧道入口'],
        ['public_domain', '域名'],
        ['active_connections', '活跃连接'],
        ['port_start', '起始端口'],
        ['port_end', '结束端口'],
        ['last_seen_at', '最后心跳', date],
        [
          'node_id',
          '快速接入',
          (_, row) => (
            <CopyValue
              label="复制 CLI"
              value={`netflow-client --center ${origin} --mode create --node-id ${row.node_id} --transport ${row.transport || 'tcp'} --target 127.0.0.1:8080`}
            />
          ),
        ],
      ]}
    />
  )
}

function Tunnels({ tunnels, reload }: { tunnels: TunnelInfo[]; reload?: () => void }) {
  return (
    <DataSection
      title="隧道列表"
      rows={tunnels}
      cols={[
        ['tunnel_id', 'ID'],
        ['protocol', '协议'],
        ['public_host', '公网', (v, row) => <CopyValue value={formatHostPort(v, row.external_port)} />],
        ['target_addr', '目标'],
        ['rx_bytes', 'Rx', bytes],
        ['tx_bytes', 'Tx', bytes],
        ['status', '状态'],
        [
          'tunnel_id',
          '操作',
          (_, row) =>
            row.status === 'active' ? (
              <button
                className="danger"
                type="button"
                onClick={async () => {
                  if (!window.confirm(`关闭隧道 ${row.tunnel_id}？`)) return
                  await api.post(`/api/tunnels/${row.tunnel_id}/close`, {})
                  reload?.()
                }}
              >
                关闭
              </button>
            ) : (
              '-'
            ),
        ],
      ]}
    />
  )
}

createRoot(document.getElementById('root')!).render(<CustomerApp />)
