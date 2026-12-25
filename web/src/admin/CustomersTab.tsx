import React, { useState } from 'react'
import {
  api,
  bytes,
  DataSection,
  date,
  DateTimeField,
  Field,
  FormBand,
  fromLocalDateTimeInput,
  isNever,
  SelectField,
  toLocalDateTimeInput,
} from '../shared/api'
import type { TenantInfo, UserInfo } from '../shared/types'

export function TenantsTab({ tenants, reload }: { tenants: TenantInfo[]; reload: () => void }) {
  const [form, setForm] = useState({ tenant_id: '', name: '', status: 'active' })
  return (
    <>
      <FormBand
        title="创建 / 更新租户"
        action="保存租户"
        onSubmit={async () => {
          await api.post('/api/admin/tenants', form)
          setForm({ tenant_id: '', name: '', status: 'active' })
          reload()
        }}
      >
        <Field label="租户 ID" value={form.tenant_id} onChange={(v) => setForm({ ...form, tenant_id: v })} />
        <Field label="名称" value={form.name} onChange={(v) => setForm({ ...form, name: v })} />
        <SelectField
          label="状态"
          value={form.status}
          onChange={(v) => setForm({ ...form, status: v })}
          options={['active', 'disabled']}
        />
      </FormBand>
      <DataSection
        title="租户列表"
        rows={tenants}
        cols={[
          ['tenant_id', 'ID'],
          ['name', '名称'],
          ['status', '状态'],
          ['created_at', '创建时间', date],
        ]}
      />
    </>
  )
}

export function CustomersTab({ customers, reload }: { customers: UserInfo[]; reload: () => void }) {
  const blank = {
    tenant_id: 'default',
    username: '',
    password: '',
    tunnel_limit: '3',
    monthly_traffic_max: '10737418240',
    default_rate_limit: '0',
    expires_at: '',
    disabled: false,
  }
  const [form, setForm] = useState(blank)
  const [editing, setEditing] = useState<string | null>(null)

  function edit(row: UserInfo) {
    setEditing(row.user_id)
    setForm({
      tenant_id: row.tenant_id || 'default',
      username: row.username,
      password: '',
      tunnel_limit: String(row.tunnel_limit || 0),
      monthly_traffic_max: String(row.monthly_traffic_max || 0),
      default_rate_limit: String(row.default_rate_limit || 0),
      expires_at: toLocalDateTimeInput(row.expires_at),
      disabled: Boolean(row.disabled_at),
    })
  }

  async function save() {
    const payload = {
      ...form,
      tunnel_limit: Number(form.tunnel_limit),
      monthly_traffic_max: Number(form.monthly_traffic_max),
      default_rate_limit: Number(form.default_rate_limit),
      expires_at: fromLocalDateTimeInput(form.expires_at),
    }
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
        <Field
          label={editing ? '新密码 留空不变' : '密码'}
          type="password"
          value={form.password}
          onChange={(v) => setForm({ ...form, password: v })}
        />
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
        <DateTimeField label="过期时间" value={form.expires_at} onChange={(v) => setForm({ ...form, expires_at: v })} />
        <label>
          账号状态
          <select
            value={form.disabled ? 'disabled' : 'enabled'}
            onChange={(e) => setForm({ ...form, disabled: e.target.value === 'disabled' })}
          >
            <option value="enabled">enabled</option>
            <option value="disabled">disabled</option>
          </select>
        </label>
        {editing && (
          <button
            className="ghost"
            type="button"
            onClick={() => {
              setEditing(null)
              setForm(blank)
            }}
          >
            取消编辑
          </button>
        )}
      </FormBand>
      <DataSection
        title="客户列表"
        rows={customers}
        cols={[
          ['username', '账号'],
          ['tenant_id', '租户'],
          ['role', '角色'],
          ['plan_id', '套餐'],
          ['tunnel_limit', '隧道'],
          ['monthly_traffic_max', '月流量', bytes],
          ['expires_at', '过期', (v) => (isNever(v) ? '永不过期' : date(v))],
          ['disabled_at', '禁用', date],
          [
            'user_id',
            '操作',
            (_, row) => (
              <div className="row-actions">
                <button className="ghost" type="button" onClick={() => edit(row)}>
                  编辑
                </button>
                <button
                  className="danger"
                  type="button"
                  onClick={async () => {
                    if (!window.confirm(`删除客户 ${row.username}？`)) return
                    await api.del(`/api/admin/users/${row.user_id}`)
                    reload()
                  }}
                >
                  删除
                </button>
              </div>
            ),
          ],
        ]}
      />
    </>
  )
}
