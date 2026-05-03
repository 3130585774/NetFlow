package proto

import "time"

type RegisterNodeRequest struct {
	NodeID string `json:"node_id"`
	Addr   string `json:"addr"`
	Token  string `json:"token"`
}

type RegisterClientRequest struct {
	ClientID string `json:"client_id"`
	Token    string `json:"token"`
}

type CreateTunnelRequest struct {
	ClientID     string `json:"client_id"`
	NodeID       string `json:"node_id"`
	Protocol     string `json:"protocol"`
	TargetAddr   string `json:"target_addr"`
	ExternalPort int    `json:"external_port"`
}

type APIResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type NodeInfo struct {
	NodeID       string    `json:"node_id"`
	Addr         string    `json:"addr"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	Capabilities []string  `json:"capabilities"`
}

type TunnelInfo struct {
	TunnelID     string    `json:"tunnel_id"`
	ClientID     string    `json:"client_id"`
	NodeID       string    `json:"node_id"`
	Protocol     string    `json:"protocol"`
	TargetAddr   string    `json:"target_addr"`
	ExternalPort int       `json:"external_port"`
	CreatedAt    time.Time `json:"created_at"`
}
