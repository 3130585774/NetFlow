package main

import (
	"context"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/store"
)

// CenterStore decouples HTTP handlers in cmd/center from concrete PostgreSQL
// persistence so handlers can be unit-tested cleanly with lightweight fakes.
type CenterStore interface {
	Ping(ctx context.Context) error
	Close() error
	EnsureAdmin(ctx context.Context, username, password string) error
	SweepExpired(ctx context.Context) (expiredOrders, expiredTunnels, prunedTokens int64, err error)

	// Auth & Users
	RegisterUser(ctx context.Context, username, password string) (proto.UserInfo, error)
	CreateUserWithTenant(ctx context.Context, tenantID, username, password, role string, tunnelLimit int, monthlyTrafficMax, defaultRateLimit int64, expiresAt time.Time) (proto.UserInfo, error)
	LoginWithMeta(ctx context.Context, username, password, ip, userAgent string) (proto.LoginResponse, error)
	UserByToken(ctx context.Context, token string) (proto.UserInfo, error)
	RevokeToken(ctx context.Context, token string) error
	ListSessions(ctx context.Context, userID string) ([]proto.SessionInfo, error)
	ListUsers(ctx context.Context) ([]proto.UserInfo, error)
	UpdateUser(ctx context.Context, userID string, in proto.UpdateUserRequest) (proto.UserInfo, error)
	DisableUser(ctx context.Context, userID string) error
	DeleteUser(ctx context.Context, userID string) error

	// Nodes & Tunnels
	UpsertNodeWithChange(ctx context.Context, in proto.RegisterNodeRequest) (bool, error)
	NodeTokenValid(ctx context.Context, nodeID, token string) bool
	ListNodesForUserWithCache(ctx context.Context, user *proto.UserInfo, nodeCache cache.NodeCache) ([]proto.NodeInfo, error)
	DisableNode(ctx context.Context, nodeID string) error
	CreateTunnelWithCache(ctx context.Context, user proto.UserInfo, in proto.CreateTunnelRequest, nodeCache cache.NodeCache) (proto.TunnelInfo, error)
	ListTunnels(ctx context.Context, user *proto.UserInfo, nodeID string) ([]proto.TunnelInfo, error)
	TunnelNodeID(ctx context.Context, tunnelID string) (string, error)
	CloseTunnel(ctx context.Context, tunnelID string) error
	CloseTunnelForUser(ctx context.Context, user proto.UserInfo, tunnelID string) error
	AddTraffic(ctx context.Context, reports []proto.TrafficReport) error

	// Tenants, ACL & Audit
	ListTenants(ctx context.Context) ([]proto.TenantInfo, error)
	UpsertTenant(ctx context.Context, id, name, status string) (proto.TenantInfo, error)
	CreateACLRule(ctx context.Context, actor proto.UserInfo, in proto.ACLRuleInfo) (proto.ACLRuleInfo, error)
	ListACLRules(ctx context.Context, user *proto.UserInfo, tunnelID string) ([]proto.ACLRuleInfo, error)
	DeleteACLRule(ctx context.Context, actor proto.UserInfo, ruleID string) error
	AddAuditLog(ctx context.Context, in proto.AuditLogInfo) error
	ListAuditLogs(ctx context.Context, limit int) ([]proto.AuditLogInfo, error)

	// Plans, Regions, Cards, Orders & Billing
	ListRegions(ctx context.Context) ([]proto.RegionInfo, error)
	UpsertRegion(ctx context.Context, id, name string) (proto.RegionInfo, error)
	ListPlans(ctx context.Context) ([]proto.PlanInfo, error)
	UpsertPlan(ctx context.Context, p proto.PlanInfo) (proto.PlanInfo, error)
	GenerateCards(ctx context.Context, planID string, count int) ([]proto.RedeemCardInfo, error)
	ListCards(ctx context.Context) ([]proto.RedeemCardInfo, error)
	RedeemCard(ctx context.Context, user proto.UserInfo, code string) (proto.EntitlementInfo, error)
	CreateOrder(ctx context.Context, user proto.UserInfo, req proto.CreateOrderRequest, callbackBaseURL string, ttlMinutes int) (proto.OrderInfo, error)
	ListOrders(ctx context.Context, user *proto.UserInfo) ([]proto.OrderInfo, error)
	CancelOrder(ctx context.Context, actor proto.UserInfo, orderID string) error
	ApplyPaymentWebhook(ctx context.Context, provider string, evt proto.PaymentWebhookEvent) (proto.OrderInfo, bool, error)
	ListBillingRecords(ctx context.Context, user *proto.UserInfo) ([]proto.BillingRecordInfo, error)

	// Metrics
	MetricsSummary(ctx context.Context, nodeCache cache.NodeCache) (proto.MetricsSummary, error)
}

var _ CenterStore = (*store.Store)(nil)
