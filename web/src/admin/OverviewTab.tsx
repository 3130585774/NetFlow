import React from 'react'
import { bytes, DataSection, money, Notice } from '../shared/api'
import type { AdminData } from './types'

export function AdminOverview({ data }: { data: AdminData }) {
  const s = data.summary || {}
  return (
    <>
      <Notice>
        <span>
          租户 {s.tenants_count ?? data.tenants.length} · ACL 规则 {s.acl_rules_count ?? data.aclRules.length} ·
          待付订单 {s.orders_pending ?? 0} · 已付订单 {s.orders_paid ?? 0} · Prometheus 指标地址 /metrics
        </span>
      </Notice>
      <div className="content-grid">
        <DataSection
          title="节点实时状态与短期指标"
          rows={s.realtime_nodes || []}
          cols={[
            ['node_id', '节点'],
            ['region_id', '区域'],
            ['status', '状态'],
            ['online_source', '状态源'],
            ['active_connections', '活跃连接'],
            ['rx_bytes', '短期 Rx', bytes],
            ['tx_bytes', '短期 Tx', bytes],
          ]}
        />
        <DataSection
          title="近期订单"
          rows={data.orders.slice(0, 8)}
          cols={[
            ['order_id', '订单号'],
            ['plan_id', '套餐'],
            ['amount_cents', '金额', (v, row) => money(v, row.currency)],
            ['status', '状态'],
            ['provider', '渠道'],
          ]}
        />
      </div>
      <div className="content-grid">
        <DataSection
          title="近期卡密"
          rows={data.cards.slice(0, 8)}
          cols={[
            ['code', '卡密'],
            ['plan_id', '套餐'],
            ['status', '状态'],
            ['redeemed_by', '兑换用户'],
          ]}
        />
        <DataSection
          title="节点容量"
          rows={data.nodes}
          cols={[
            ['node_id', '节点'],
            ['tenant_id', '租户'],
            ['transport', '传输'],
            ['port_start', '起始端口'],
            ['port_end', '结束端口'],
          ]}
        />
      </div>
    </>
  )
}
