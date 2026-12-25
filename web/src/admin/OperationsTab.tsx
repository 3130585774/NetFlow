import React, { useState } from 'react'
import { api, bytes, CopyValue, DataSection, date, Field, FormBand, formatHostPort, SelectField } from '../shared/api'
import type { ACLRuleInfo, NodeInfo, TunnelInfo } from '../shared/types'

export function NodesTab({ nodes, reload }: { nodes: NodeInfo[]; reload: () => void }) {
  return (
    <DataSection
      title="节点列表"
      rows={nodes}
      cols={[
        ['node_id', '节点'],
        ['status', '状态'],
        ['online_source', '在线源'],
        ['tenant_id', '专属租户'],
        ['region_id', '区域'],
        ['transport', '主传输'],
        ['transport_addrs', '支持传输', (v) => (v ? Object.keys(v).join(', ') : 'tcp')],
        ['active_connections', '连接数'],
        ['addr', '入口'],
        ['public_domain', '域名'],
        ['port_start', '起始端口'],
        ['port_end', '结束端口'],
        ['last_seen_at', '最后心跳', date],
        [
          'node_id',
          '操作',
          (_, row) =>
            row.status === 'disabled' ? (
              '已禁用'
            ) : (
              <button
                className="danger"
                type="button"
                onClick={async () => {
                  if (!window.confirm(`禁用节点 ${row.node_id}？`)) return
                  await api.post(`/api/admin/nodes/${row.node_id}/disable`, {})
                  reload()
                }}
              >
                禁用
              </button>
            ),
        ],
      ]}
    />
  )
}

export function TunnelsTab({ tunnels, reload }: { tunnels: TunnelInfo[]; reload: () => void }) {
  return (
    <DataSection
      title="隧道列表"
      rows={tunnels}
      cols={[
        ['tunnel_id', 'ID'],
        ['tenant_id', '租户'],
        ['client_id', '客户端'],
        ['node_id', '节点'],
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
            row.status === 'closed' ? (
              '已关闭'
            ) : (
              <button
                className="danger"
                type="button"
                onClick={async () => {
                  if (!window.confirm(`关闭隧道 ${row.tunnel_id}？`)) return
                  await api.post(`/api/admin/tunnels/${row.tunnel_id}/close`, {})
                  reload()
                }}
              >
                关闭
              </button>
            ),
        ],
      ]}
    />
  )
}

export function AdminACLTab({ rules, reload }: { rules: ACLRuleInfo[]; reload: () => void }) {
  const [form, setForm] = useState({
    tenant_id: 'default',
    user_id: '',
    tunnel_id: '',
    action: 'deny',
    cidr: '',
    protocol: 'any',
    target_pattern: '',
    priority: '100',
    note: '',
  })
  return (
    <>
      <FormBand
        title="创建 ACL 规则"
        action="保存规则"
        onSubmit={async () => {
          await api.post('/api/admin/acl/rules', { ...form, priority: Number(form.priority), enabled: true })
          setForm({
            tenant_id: 'default',
            user_id: '',
            tunnel_id: '',
            action: 'deny',
            cidr: '',
            protocol: 'any',
            target_pattern: '',
            priority: '100',
            note: '',
          })
          reload()
        }}
      >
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
      <DataSection
        title="全部 ACL 规则"
        rows={rules}
        cols={[
          ['priority', '优先级'],
          ['tenant_id', '租户'],
          ['user_id', '用户'],
          ['tunnel_id', '隧道'],
          ['action', '动作'],
          ['protocol', '协议'],
          ['cidr', 'CIDR'],
          ['target_pattern', '目标匹配'],
          ['note', '备注'],
          [
            'rule_id',
            '操作',
            (_, row) => (
              <button
                className="danger"
                type="button"
                onClick={async () => {
                  await api.del(`/api/admin/acl/rules/${row.rule_id}`)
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
