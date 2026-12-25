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

export interface AdminData {
  customers: UserInfo[]
  nodes: NodeInfo[]
  tunnels: TunnelInfo[]
  plans: PlanInfo[]
  regions: RegionInfo[]
  cards: RedeemCardInfo[]
  auditLogs: AuditLogInfo[]
  tenants: TenantInfo[]
  aclRules: ACLRuleInfo[]
  orders: OrderInfo[]
  billing: BillingRecordInfo[]
  summary: MetricsSummary | null
}
