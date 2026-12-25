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
  Users,
  Zap,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { api, array, bytes, DataSection, date, Kpi, Loading, money, useAuth } from '../shared/api'
import type {
  ACLRuleInfo,
  AuditLogInfo,
  BillingRecordInfo,
  MetricsSummary,
  NodeInfo,
  OrderInfo,
  PlanInfo,
  RedeemCardInfo,
  RegionInfo,
  TenantInfo,
  TunnelInfo,
  UserInfo,
} from '../shared/types'
import { CardsTab, OrdersTab, PlansTab } from './CommerceTab'
import { CustomersTab, TenantsTab } from './CustomersTab'
import { AdminACLTab, NodesTab, TunnelsTab } from './OperationsTab'
import { AdminOverview } from './OverviewTab'
import type { AdminData } from './types'

function AdminApp() {
  const auth = useAuth('admin')
  if (auth.loading) return <Loading />
  if (!auth.me) {
    window.location.replace('/login')
    return null
  }
  return (
    <AdminConsole
      me={auth.me}
      onLogout={async () => {
        await auth.logout()
        window.location.replace('/login')
      }}
    />
  )
}

function AdminConsole({ me, onLogout }: { me: UserInfo; onLogout: () => Promise<void> }) {
  const [tab, setTab] = useState('overview')
  const [data, setData] = useState<AdminData>({
    customers: [],
    nodes: [],
    tunnels: [],
    plans: [],
    regions: [],
    cards: [],
    auditLogs: [],
    tenants: [],
    aclRules: [],
    orders: [],
    billing: [],
    summary: null,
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
        const [nodes, tunnels, plans, customers, regions, cards, auditLogs, tenants, aclRules, orders, billing, summary] =
          await Promise.all([
            api.get<NodeInfo[]>('/api/nodes/available'),
            api.get<TunnelInfo[]>('/api/tunnels'),
            api.get<PlanInfo[]>('/api/plans'),
            api.get<UserInfo[]>('/api/admin/customers'),
            api.get<RegionInfo[]>('/api/admin/regions'),
            api.get<RedeemCardInfo[]>('/api/admin/cards'),
            api.get<AuditLogInfo[]>('/api/admin/audit-logs'),
            api.get<TenantInfo[]>('/api/admin/tenants'),
            api.get<ACLRuleInfo[]>('/api/admin/acl/rules'),
            api.get<OrderInfo[]>('/api/admin/orders'),
            api.get<BillingRecordInfo[]>('/api/admin/billing'),
            api.get<MetricsSummary>('/api/admin/metrics/summary'),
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
            summary,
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
    ['overview', '观测总览', Activity],
    ['tenants', '租户隔离', Zap],
    ['customers', '客户', Users],
    ['plans', '套餐', CircleDollarSign],
    ['orders', '订单账单', CircleDollarSign],
    ['cards', '卡密', Ticket],
    ['nodes', '节点', Globe2],
    ['tunnels', '隧道', Layers3],
    ['acl', 'ACL 规则', Shield],
    ['audit', '审计', Shield],
  ]
  const totalBytes = data.tunnels.reduce((sum, t) => sum + (t.rx_bytes || 0) + (t.tx_bytes || 0), 0)
  const summary = data.summary || {}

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
            <h1>管理后台</h1>
            <p>
              {me.username} · admin · Redis{' '}
              {summary.redis_enabled ? (summary.redis_healthy ? '在线' : '异常(已降级)') : '未启用(内存缓存)'}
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
          <Kpi icon={Globe2} label="在线节点" value={`${summary.nodes_online ?? 0} / ${data.nodes.length}`} />
          <Kpi icon={Layers3} label="活跃隧道" value={`${summary.tunnels_active ?? 0} / ${data.tunnels.length}`} />
          <Kpi icon={CircleDollarSign} label="已付营收" value={money(summary.revenue_cents || 0)} />
          <Kpi icon={Gauge} label="总流量" value={bytes(totalBytes)} />
        </section>
        {tab === 'overview' && <AdminOverview data={data} />}
        {tab === 'tenants' && <TenantsTab tenants={data.tenants} reload={reload} />}
        {tab === 'customers' && <CustomersTab customers={data.customers} reload={reload} />}
        {tab === 'plans' && <PlansTab plans={data.plans} reload={reload} />}
        {tab === 'orders' && <OrdersTab orders={data.orders} billing={data.billing} reload={reload} />}
        {tab === 'cards' && <CardsTab plans={data.plans} cards={data.cards} reload={reload} />}
        {tab === 'nodes' && <NodesTab nodes={data.nodes} reload={reload} />}
        {tab === 'tunnels' && <TunnelsTab tunnels={data.tunnels} reload={reload} />}
        {tab === 'acl' && <AdminACLTab rules={data.aclRules} reload={reload} />}
        {tab === 'audit' && (
          <DataSection
            title="审计日志"
            rows={data.auditLogs}
            cols={[
              ['created_at', '时间', date],
              ['tenant_id', '租户'],
              ['actor_name', '操作人'],
              ['action', '动作'],
              ['target', '目标'],
              ['ip', 'IP'],
              ['user_agent', '客户端'],
            ]}
          />
        )}
      </section>
    </main>
  )
}

createRoot(document.getElementById('root')!).render(<AdminApp />)
