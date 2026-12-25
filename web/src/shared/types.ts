export interface UserInfo {
  user_id: string
  tenant_id?: string
  username: string
  role: 'admin' | 'customer' | string
  plan_id?: string
  tunnel_limit?: number
  monthly_traffic_max?: number
  default_rate_limit?: number
  regions?: string[]
  expires_at?: string
  disabled_at?: string
}

export interface LoginResponse {
  token: string
  user: UserInfo
}

export interface EntitlementInfo {
  user_id: string
  tenant_id?: string
  plan_id: string
  tunnel_limit: number
  monthly_traffic_max: number
  default_rate_limit: number
  regions?: string[]
  expires_at: string
}

export interface NodeInfo {
  node_id: string
  addr: string
  public_domain?: string
  public_host?: string
  region_id?: string
  tenant_id?: string
  transport?: string
  transport_addrs?: Record<string, string>
  active_connections?: number
  port_start: number
  port_end: number
  last_seen_at?: string
  disabled_at?: string
  capabilities?: string[]
  status?: string
  online_source?: string
}

export interface TunnelInfo {
  tunnel_id: string
  tenant_id?: string
  user_id?: string
  client_id: string
  node_id: string
  region_id?: string
  protocol: string
  target_addr: string
  external_port: number
  public_host?: string
  tunnel_secret?: string
  rate_limit_bps?: number
  status?: string
  rx_bytes?: number
  tx_bytes?: number
  expires_at?: string
  created_at?: string
}

export interface RegionInfo {
  region_id: string
  name: string
}

export interface PlanInfo {
  plan_id: string
  name: string
  days: number
  tunnel_limit: number
  monthly_traffic_max: number
  default_rate_limit: number
  price_cents: number
  currency?: string
  regions?: string[]
}

export interface RedeemCardInfo {
  code: string
  plan_id: string
  status: string
  redeemed_by?: string
  redeemed_at?: string
  expires_at?: string
  created_at?: string
}

export interface TenantInfo {
  tenant_id: string
  name: string
  status: string
  created_at?: string
}

export interface ACLRuleInfo {
  rule_id: string
  tenant_id?: string
  user_id?: string
  tunnel_id?: string
  action: 'allow' | 'deny' | string
  cidr?: string
  protocol?: string
  target_pattern?: string
  priority: number
  enabled: boolean
  note?: string
  created_at?: string
}

export interface OrderInfo {
  order_id: string
  tenant_id?: string
  user_id: string
  plan_id: string
  amount_cents: number
  currency?: string
  status: string
  provider: string
  provider_trade_no?: string
  pay_url?: string
  paid_at?: string
  expires_at?: string
  created_at?: string
  updated_at?: string
}

export interface BillingRecordInfo {
  record_id: string
  tenant_id?: string
  user_id: string
  kind: string
  amount: number
  note: string
  created_at?: string
}

export interface AuditLogInfo {
  log_id: string
  tenant_id?: string
  actor_id?: string
  actor_name?: string
  action: string
  target?: string
  ip?: string
  user_agent?: string
  created_at?: string
}

export interface NodeRealtimeMetric {
  node_id: string
  region_id?: string
  status?: string
  online_source?: string
  active_connections?: number
  rx_bytes?: number
  tx_bytes?: number
  last_seen_at?: string
}

export interface MetricsSummary {
  redis_enabled?: boolean
  redis_healthy?: boolean
  nodes_online?: number
  nodes_offline?: number
  nodes_disabled?: number
  tunnels_active?: number
  tunnels_closed?: number
  tunnels_suspended?: number
  orders_pending?: number
  orders_paid?: number
  revenue_cents?: number
  acl_rules_count?: number
  tenants_count?: number
  total_rx_bytes?: number
  total_tx_bytes?: number
  realtime_nodes?: NodeRealtimeMetric[]
}
