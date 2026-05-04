package proto

import "time"

type RegisterNodeRequest struct {
	NodeID       string   `json:"node_id"`
	Addr         string   `json:"addr"`
	PublicDomain string   `json:"public_domain,omitempty"`
	RegionID     string   `json:"region_id,omitempty"`
	Token        string   `json:"token"`
	PortStart    int      `json:"port_start,omitempty"`
	PortEnd      int      `json:"port_end,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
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

type RegisterUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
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
	Regions           []string `json:"regions"`
}

type RegionInfo struct {
	RegionID string `json:"region_id"`
	Name     string `json:"name"`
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
	PlanID            string    `json:"plan_id"`
	TunnelLimit       int       `json:"tunnel_limit"`
	MonthlyTrafficMax int64     `json:"monthly_traffic_max"`
	DefaultRateLimit  int64     `json:"default_rate_limit"`
	Regions           []string  `json:"regions"`
	ExpiresAt         time.Time `json:"expires_at"`
}

type UserInfo struct {
	UserID            string    `json:"user_id"`
	Username          string    `json:"username"`
	Role              string    `json:"role"`
	PlanID            string    `json:"plan_id,omitempty"`
	TunnelLimit       int       `json:"tunnel_limit"`
	MonthlyTrafficMax int64     `json:"monthly_traffic_max"`
	DefaultRateLimit  int64     `json:"default_rate_limit"`
	Regions           []string  `json:"regions,omitempty"`
	ExpiresAt         time.Time `json:"expires_at"`
}

type APIResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type NodeInfo struct {
	NodeID       string    `json:"node_id"`
	Addr         string    `json:"addr"`
	PublicDomain string    `json:"public_domain,omitempty"`
	PublicHost   string    `json:"public_host,omitempty"`
	RegionID     string    `json:"region_id,omitempty"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	Capabilities []string  `json:"capabilities"`
	PortStart    int       `json:"port_start,omitempty"`
	PortEnd      int       `json:"port_end,omitempty"`
}

type TunnelInfo struct {
	TunnelID     string    `json:"tunnel_id"`
	UserID       string    `json:"user_id,omitempty"`
	ClientID     string    `json:"client_id"`
	NodeID       string    `json:"node_id"`
	RegionID     string    `json:"region_id,omitempty"`
	Protocol     string    `json:"protocol"`
	TargetAddr   string    `json:"target_addr"`
	ExternalPort int       `json:"external_port"`
	PublicHost   string    `json:"public_host,omitempty"`
	TunnelSecret string    `json:"tunnel_secret,omitempty"`
	RateLimitBPS int64     `json:"rate_limit_bps,omitempty"`
	Status       string    `json:"status,omitempty"`
	RxBytes      int64     `json:"rx_bytes,omitempty"`
	TxBytes      int64     `json:"tx_bytes,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type TrafficReport struct {
	TunnelID          string    `json:"tunnel_id"`
	RxBytes           int64     `json:"rx_bytes"`
	TxBytes           int64     `json:"tx_bytes"`
	ActiveConnections int       `json:"active_connections"`
	Minute            time.Time `json:"minute,omitempty"`
}
