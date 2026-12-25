import React, { useEffect, useState } from 'react'
import { api, array, bytes, CopyValue, DataSection, date, Field, FormBand, money } from '../shared/api'
import type { BillingRecordInfo, OrderInfo, PlanInfo, RedeemCardInfo } from '../shared/types'

export function PlansTab({ plans, reload }: { plans: PlanInfo[]; reload: () => void }) {
  const [form, setForm] = useState({
    plan_id: '',
    name: '',
    days: '30',
    tunnel_limit: '3',
    monthly_traffic_max: '10737418240',
    default_rate_limit: '0',
    price_cents: '990',
    currency: 'CNY',
    regions: 'default',
  })
  return (
    <>
      <FormBand
        title="创建/更新套餐"
        action="保存"
        onSubmit={async () => {
          await api.post('/api/admin/plans', {
            ...form,
            days: Number(form.days),
            tunnel_limit: Number(form.tunnel_limit),
            monthly_traffic_max: Number(form.monthly_traffic_max),
            default_rate_limit: Number(form.default_rate_limit),
            price_cents: Number(form.price_cents),
            regions: form.regions
              .split(',')
              .map((s) => s.trim())
              .filter(Boolean),
          })
          reload()
        }}
      >
        <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
        <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
        <Field label="价格(分)" type="number" value={form.price_cents} onChange={(v) => setForm({ ...form, price_cents: v })} />
        <Field label="币种" value={form.currency} onChange={(v) => setForm({ ...form, currency: v })} />
        <Field label="天数" type="number" value={form.days} onChange={(v) => setForm({ ...form, days: v })} />
        <Field label="隧道数" type="number" value={form.tunnel_limit} onChange={(v) => setForm({ ...form, tunnel_limit: v })} />
        <Field
          label="月流量 bytes"
          type="number"
          value={form.monthly_traffic_max}
          onChange={(v) => setForm({ ...form, monthly_traffic_max: v })}
        />
        <Field
          label="限速 B/s"
          type="number"
          value={form.default_rate_limit}
          onChange={(v) => setForm({ ...form, default_rate_limit: v })}
        />
        <Field label="区域 CSV" value={form.regions} onChange={(v) => setForm({ ...form, regions: v })} />
      </FormBand>
      <RegionForm reload={reload} />
      <DataSection
        title="套餐列表"
        rows={plans}
        cols={[
          ['plan_id', 'ID'],
          ['name', '名称'],
          ['price_cents', '价格', (v, row) => money(v, row.currency)],
          ['days', '天数'],
          ['tunnel_limit', '隧道'],
          ['monthly_traffic_max', '月流量', bytes],
          ['default_rate_limit', '限速', (v) => (v ? `${bytes(v)}/s` : '不限速')],
          ['regions', '区域', (v: string[] | undefined) => (v || []).join(', ')],
        ]}
      />
    </>
  )
}

function RegionForm({ reload }: { reload: () => void }) {
  const [form, setForm] = useState({ region_id: '', name: '' })
  return (
    <FormBand
      title="区域"
      action="保存区域"
      onSubmit={async () => {
        await api.post('/api/admin/regions', form)
        setForm({ region_id: '', name: '' })
        reload()
      }}
    >
      <Field label="区域 ID" value={form.region_id} onChange={(v) => setForm({ ...form, region_id: v })} />
      <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
    </FormBand>
  )
}

export function OrdersTab({
  orders,
  billing,
  reload,
}: {
  orders: OrderInfo[]
  billing: BillingRecordInfo[]
  reload: () => void
}) {
  return (
    <>
      <DataSection
        title="订单列表"
        rows={orders}
        cols={[
          ['order_id', '订单号', (v) => <CopyValue value={v} />],
          ['tenant_id', '租户'],
          ['user_id', '用户'],
          ['plan_id', '套餐'],
          ['amount_cents', '金额', (v, row) => money(v, row.currency)],
          ['provider', '渠道'],
          ['status', '状态'],
          ['paid_at', '支付时间', date],
          ['created_at', '创建时间', date],
          [
            'order_id',
            '操作',
            (_, row) =>
              row.status === 'pending' ? (
                <div className="row-actions">
                  <button
                    className="ghost"
                    type="button"
                    onClick={async () => {
                      if (!window.confirm(`确认人工入账订单 ${row.order_id}？`)) return
                      await api.post(`/api/admin/orders/${row.order_id}/mark-paid`, {})
                      reload()
                    }}
                  >
                    确认支付
                  </button>
                  <button
                    className="danger"
                    type="button"
                    onClick={async () => {
                      await api.post(`/api/admin/orders/${row.order_id}/cancel`, {})
                      reload()
                    }}
                  >
                    取消
                  </button>
                </div>
              ) : (
                '-'
              ),
          ],
        ]}
      />
      <DataSection
        title="账单流水"
        rows={billing}
        cols={[
          ['created_at', '时间', date],
          ['tenant_id', '租户'],
          ['user_id', '用户'],
          ['kind', '类型'],
          ['amount', '金额(分)'],
          ['note', '备注'],
        ]}
      />
    </>
  )
}

export function CardsTab({
  plans,
  cards,
  reload,
}: {
  plans: PlanInfo[]
  cards: RedeemCardInfo[]
  reload: () => void
}) {
  const [form, setForm] = useState({ plan_id: plans[0]?.plan_id || 'trial', count: '10' })
  const [lastBatch, setLastBatch] = useState<RedeemCardInfo[]>([])
  useEffect(() => {
    if (plans[0]?.plan_id && form.plan_id === 'trial') {
      setForm((f) => ({ ...f, plan_id: plans[0].plan_id }))
    }
  }, [plans, form.plan_id])
  const unusedCodes = cards
    .filter((c) => c.status === 'unused')
    .map((c) => c.code)
    .join('\n')

  return (
    <>
      <FormBand
        title="批量生成卡密"
        action="生成"
        onSubmit={async () => {
          const created = await api.post<RedeemCardInfo[]>('/api/admin/cards/batch', {
            plan_id: form.plan_id,
            count: Number(form.count),
          })
          setLastBatch(array(created))
          reload()
        }}
      >
        <Field label="套餐 ID" value={form.plan_id} onChange={(v) => setForm({ ...form, plan_id: v })} />
        <Field label="数量" type="number" value={form.count} onChange={(v) => setForm({ ...form, count: v })} />
        {lastBatch.length > 0 && (
          <div className="success">
            本次已生成 {lastBatch.length} 张卡密：
            <CopyValue label="复制本批卡密" value={lastBatch.map((c) => c.code).join('\n')} />
          </div>
        )}
      </FormBand>
      <DataSection
        title="卡密列表"
        rows={cards}
        actions={unusedCodes ? <CopyValue label="复制全部未使用卡密" value={unusedCodes} /> : null}
        cols={[
          ['code', '卡密', (v) => <CopyValue value={v} />],
          ['plan_id', '套餐'],
          ['status', '状态'],
          ['redeemed_by', '兑换用户'],
          ['redeemed_at', '兑换时间', date],
        ]}
      />
    </>
  )
}
