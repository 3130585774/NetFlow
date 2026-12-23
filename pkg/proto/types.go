package proto

import "time"

type RegisterNodeRequest struct {
	NodeID            string            `json:"node_id"`
	Addr              string            `json:"addr"`
	PublicDomain      string            `json:"public_domain,omitempty"`
	RegionID          string            `json:"region_id,omitempty"`
	TenantID          string            `json:"tenant_id,omitempty"`
	Token             string            `json:"token"`
	PortStart         int               `json:"port_start,omitempty"`
	PortEnd           int               `json:"port_end,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
	Transport         string            `json:"transport,omitempty"`
	TransportAddrs    map[string]string `json:"transport_addrs,omitempty"`
	ActiveConnections int               `json:"active_connections,omitempty"`
}

type CreateTunnelRequest struct {
	ClientID     string `json:"client_id"`
	NodeID       string `json:"node_id"`
	Protocol     string `json:"protocol"`
	TargetAddr   string `json:"target_addr"`
	ExternalPort int    `json:"external_port,omitempty"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Token string   `json:"token"`
	User  UserInfo `json:"user"`
}

type SessionInfo struct {
	TokenHash string    `json:"token_hash"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	RevokedAt time.Time `json:"revoked_at,omitempty"`
	IP        string    `json:"ip,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
}

type RegisterUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type UpdateUserRequest struct {
	Username          string `json:"username,omitempty"`
	Password          string `json:"password,omitempty"`
	TenantID          string `json:"tenant_id,omitempty"`
	TunnelLimit       int    `json:"tunnel_limit,omitempty"`
	MonthlyTrafficMax int64  `json:"monthly_traffic_max,omitempty"`
	DefaultRateLimit  int64  `json:"default_rate_limit,omitempty"`
	ExpiresAt         string `json:"expires_at,omitempty"`
	Disabled          bool   `json:"disabled,omitempty"`
}

type RedeemCardRequest struct {
	Code string `json:"code"`
}

type PlanInfo struct {
	PlanID            string   `json:"plan_id"`
	Name              string   `json:"name"`
	Days              int      `json:"days"`
	TunnelLimit       int      `json:"tunnel_limit"`
	MonthlyTrafficMax int64    `json:"monthly_traffic_max"`
	DefaultRateLimit  int64    `json:"default_rate_limit"`
	PriceCents        int64    `json:"price_cents,omitempty"`
	Currency          string   `json:"currency,omitempty"`
	Regions           []string `json:"regions"`
}

type RegionInfo struct {
	RegionID string `json:"region_id"`
	Name     string `json:"name"`
}

type TenantInfo struct {
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type ACLRuleInfo struct {
	RuleID        string    `json:"rule_id"`
	TenantID      string    `json:"tenant_id,omitempty"`
	UserID        string    `json:"user_id,omitempty"`
	TunnelID      string    `json:"tunnel_id,omitempty"`
	Action        string    `json:"action"`
	CIDR          string    `json:"cidr,omitempty"`
	Protocol      string    `json:"protocol,omitempty"`
	TargetPattern string    `json:"target_pattern,omitempty"`
	Priority      int       `json:"priority"`
	Enabled       bool      `json:"enabled"`
	Note          string    `json:"note,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type RedeemCardInfo struct {
	Code       string    `json:"code"`
	PlanID     string    `json:"plan_id"`
	Status     string    `json:"status"`
	RedeemedBy string    `json:"redeemed_by,omitempty"`
	RedeemedAt time.Time `json:"redeemed_at,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

type EntitlementInfo struct {
	UserID            string    `json:"user_id"`
	TenantID          string    `json:"tenant_id,omitempty"`
	PlanID            string    `json:"plan_id"`
	TunnelLimit       int       `json:"tunnel_limit"`
	MonthlyTrafficMax int64     `json:"monthly_traffic_max"`
	DefaultRateLimit  int64     `json:"default_rate_limit"`
	Regions           []string  `json:"regions"`
	ExpiresAt         time.Time `json:"expires_at"`
}

type UserInfo struct {
	UserID            string    `json:"user_id"`
	TenantID          string    `json:"tenant_id,omitempty"`
	Username          string    `json:"username"`
	Role              string    `json:"role"`
	PlanID            string    `json:"plan_id,omitempty"`
	TunnelLimit       int       `json:"tunnel_limit"`
	MonthlyTrafficMax int64     `json:"monthly_traffic_max"`
	DefaultRateLimit  int64     `json:"default_rate_limit"`
	Regions           []string  `json:"regions,omitempty"`
	ExpiresAt         time.Time `json:"expires_at"`
	DisabledAt        time.Time `json:"disabled_at,omitempty"`
}

type APIResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type NodeInfo struct {
	NodeID            string            `json:"node_id"`
	Addr              string            `json:"addr"`
	PublicDomain      string            `json:"public_domain,omitempty"`
	PublicHost        string            `json:"public_host,omitempty"`
	RegionID          string            `json:"region_id,omitempty"`
	TenantID          string            `json:"tenant_id,omitempty"`
	Transport         string            `json:"transport,omitempty"`
	TransportAddrs    map[string]string `json:"transport_addrs,omitempty"`
	ActiveConnections int               `json:"active_connections,omitempty"`
	OnlineSource      string            `json:"online_source,omitempty"`
	LastSeenAt        time.Time         `json:"last_seen_at"`
	Capabilities      []string          `json:"capabilities"`
	PortStart         int               `json:"port_start,omitempty"`
	PortEnd           int               `json:"port_end,omitempty"`
	Status            string            `json:"status,omitempty"`
	DisabledAt        time.Time         `json:"disabled_at,omitempty"`
}

type TunnelInfo struct {
	TunnelID     string        `json:"tunnel_id"`
	TenantID     string        `json:"tenant_id,omitempty"`
	UserID       string        `json:"user_id,omitempty"`
	ClientID     string        `json:"client_id"`
	NodeID       string        `json:"node_id"`
	RegionID     string        `json:"region_id,omitempty"`
	Protocol     string        `json:"protocol"`
	TargetAddr   string        `json:"target_addr"`
	ExternalPort int           `json:"external_port"`
	PublicHost   string        `json:"public_host,omitempty"`
	TunnelSecret string        `json:"tunnel_secret,omitempty"`
	RateLimitBPS int64         `json:"rate_limit_bps,omitempty"`
	Status       string        `json:"status,omitempty"`
	RxBytes      int64         `json:"rx_bytes,omitempty"`
	TxBytes      int64         `json:"tx_bytes,omitempty"`
	ACLRules     []ACLRuleInfo `json:"acl_rules,omitempty"`
	ExpiresAt    time.Time     `json:"expires_at,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
}

type TrafficReport struct {
	TunnelID          string    `json:"tunnel_id"`
	RxBytes           int64     `json:"rx_bytes"`
	TxBytes           int64     `json:"tx_bytes"`
	ActiveConnections int       `json:"active_connections"`
	Minute            time.Time `json:"minute,omitempty"`
}

type AuditLogInfo struct {
	LogID     string    `json:"log_id"`
	TenantID  string    `json:"tenant_id,omitempty"`
	ActorID   string    `json:"actor_id,omitempty"`
	ActorName string    `json:"actor_name,omitempty"`
	Action    string    `json:"action"`
	Target    string    `json:"target,omitempty"`
	IP        string    `json:"ip,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type CreateOrderRequest struct {
	PlanID   string `json:"plan_id"`
	Provider string `json:"provider,omitempty"`
}

type OrderInfo struct {
	OrderID         string    `json:"order_id"`
	TenantID        string    `json:"tenant_id,omitempty"`
	UserID          string    `json:"user_id"`
	PlanID          string    `json:"plan_id"`
	AmountCents     int64     `json:"amount_cents"`
	Currency        string    `json:"currency"`
	Status          string    `json:"status"`
	Provider        string    `json:"provider"`
	ProviderTradeNo string    `json:"provider_trade_no,omitempty"`
	PayURL          string    `json:"pay_url,omitempty"`
	PaidAt          time.Time `json:"paid_at,omitempty"`
	ExpiresAt       time.Time `json:"expires_at,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type PaymentWebhookEvent struct {
	EventID         string    `json:"event_id"`
	EventType       string    `json:"event_type"`
	OrderID         string    `json:"order_id"`
	ProviderTradeNo string    `json:"provider_trade_no,omitempty"`
	AmountCents     int64     `json:"amount_cents,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	PaidAt          time.Time `json:"paid_at,omitempty"`
}

type BillingRecordInfo struct {
	RecordID  string    `json:"record_id"`
	TenantID  string    `json:"tenant_id,omitempty"`
	UserID    string    `json:"user_id"`
	Kind      string    `json:"kind"`
	Amount    int64     `json:"amount"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

type NodeRealtimeMetric struct {
	NodeID            string    `json:"node_id"`
	RegionID          string    `json:"region_id,omitempty"`
	Status            string    `json:"status"`
	OnlineSource      string    `json:"online_source"`
	ActiveConnections int       `json:"active_connections"`
	RxBytes           int64     `json:"rx_bytes"`
	TxBytes           int64     `json:"tx_bytes"`
	LastSeenAt        time.Time `json:"last_seen_at"`
}

type MetricsSummary struct {
	NodesOnline      int                  `json:"nodes_online"`
	NodesOffline     int                  `json:"nodes_offline"`
	NodesDisabled    int                  `json:"nodes_disabled"`
	TunnelsActive    int                  `json:"tunnels_active"`
	TunnelsClosed    int                  `json:"tunnels_closed"`
	TunnelsSuspended int                  `json:"tunnels_suspended"`
	TotalRxBytes     int64                `json:"total_rx_bytes"`
	TotalTxBytes     int64                `json:"total_tx_bytes"`
	OrdersPending    int                  `json:"orders_pending"`
	OrdersPaid       int                  `json:"orders_paid"`
	RevenueCents     int64                `json:"revenue_cents"`
	ACLRulesCount    int                  `json:"acl_rules_count"`
	TenantsCount     int                  `json:"tenants_count"`
	RedisEnabled     bool                 `json:"redis_enabled"`
	RedisHealthy     bool                 `json:"redis_healthy"`
	RealtimeNodes    []NodeRealtimeMetric `json:"realtime_nodes"`
}
