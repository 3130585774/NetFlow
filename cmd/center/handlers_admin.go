package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/store"
)

func (a *app) apiAdminMetricsSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sum, err := a.store.MetricsSummary(r.Context(), a.cache)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.metrics.UpdateSummary(sum)
	writeOK(w, sum)
}

func (a *app) apiAdminTenants(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		tenants, err := a.store.ListTenants(r.Context())
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, tenants)
	case http.MethodPost:
		var in proto.TenantInfo
		if !decodeJSON(w, r, &in) {
			return
		}
		out, err := a.store.UpsertTenant(r.Context(), in.TenantID, in.Name, in.Status)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.tenant.upsert", out.TenantID)
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiAdminACLRules(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rules, err := a.store.ListACLRules(r.Context(), nil, r.URL.Query().Get("tunnel_id"))
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, rules)
	case http.MethodPost:
		var in proto.ACLRuleInfo
		if !decodeJSON(w, r, &in) {
			return
		}
		if !in.Enabled {
			in.Enabled = true
		}
		rule, err := a.store.CreateACLRule(r.Context(), u, in)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.acl.create", rule.RuleID)
		targetNode := "*"
		if rule.TunnelID != "" {
			if nid, err := a.store.TunnelNodeID(r.Context(), rule.TunnelID); err == nil && nid != "" {
				targetNode = nid
			}
		}
		a.notifyNode(r.Context(), targetNode, "admin.acl.create")
		writeOK(w, rule)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiAdminACLRuleSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/acl/rules/"), "/")
	if id != "" && !strings.Contains(id, "/") && r.Method == http.MethodDelete {
		if err := a.store.DeleteACLRule(r.Context(), u, id); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.acl.delete", id)
		a.notifyNode(r.Context(), "*", "admin.acl.delete")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiAdminOrders(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	orders, err := a.store.ListOrders(r.Context(), nil)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, orders)
}

func (a *app) apiAdminOrderSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/orders/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "mark-paid" && r.Method == http.MethodPost {
		evt := proto.PaymentWebhookEvent{
			EventID:         fmt.Sprintf("manual:%s:%d", parts[0], time.Now().UTC().UnixNano()),
			EventType:       "payment.succeeded",
			OrderID:         parts[0],
			ProviderTradeNo: "manual-" + u.Username,
			PaidAt:          time.Now().UTC(),
		}
		ord, _, err := a.store.ApplyPaymentWebhook(r.Context(), "manual", evt)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.order.mark_paid", ord.OrderID)
		writeOK(w, ord)
		return
	}
	if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
		if err := a.store.CancelOrder(r.Context(), u, parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.order.cancel", parts[0])
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiAdminBilling(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	records, err := a.store.ListBillingRecords(r.Context(), nil)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, records)
}

func (a *app) apiCustomers(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok || u.UserID == "" {
		return
	}
	switch r.Method {
	case http.MethodGet:
		users, err := a.store.ListUsers(r.Context())
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, users)
	case http.MethodPost:
		var in struct {
			TenantID          string `json:"tenant_id"`
			Username          string `json:"username"`
			Password          string `json:"password"`
			TunnelLimit       int    `json:"tunnel_limit"`
			MonthlyTrafficMax int64  `json:"monthly_traffic_max"`
			DefaultRateLimit  int64  `json:"default_rate_limit"`
			ExpiresAt         string `json:"expires_at"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		exp := store.NeverExpires()
		if in.ExpiresAt != "" {
			if parsed, err := time.Parse(time.RFC3339, in.ExpiresAt); err == nil {
				exp = parsed
			}
		}
		user, err := a.store.CreateUserWithTenant(r.Context(), in.TenantID, in.Username, in.Password, store.RoleCustomer, in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, exp)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.customer.create", user.UserID)
		writeOK(w, user)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiAdminUserSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 1 && parts[0] != "" {
		switch r.Method {
		case http.MethodPut:
			var in proto.UpdateUserRequest
			if !decodeJSON(w, r, &in) {
				return
			}
			user, err := a.store.UpdateUser(r.Context(), parts[0], in)
			if err != nil {
				writeErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.audit(r, u, "admin.user.update", parts[0])
			if in.Disabled {
				a.notifyNode(r.Context(), "*", "admin.user.disable")
			}
			writeOK(w, user)
			return
		case http.MethodDelete:
			if err := a.store.DeleteUser(r.Context(), parts[0]); err != nil {
				writeErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.audit(r, u, "admin.user.delete", parts[0])
			a.notifyNode(r.Context(), "*", "admin.user.delete")
			writeOK(w, proto.APIResponse{OK: true})
			return
		}
	}
	if len(parts) == 2 && parts[1] == "disable" && r.Method == http.MethodPost {
		if err := a.store.DisableUser(r.Context(), parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.user.disable", parts[0])
		a.notifyNode(r.Context(), "*", "admin.user.disable")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiAdminRegions(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		regions, err := a.store.ListRegions(r.Context())
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, regions)
	case http.MethodPost:
		var in proto.RegionInfo
		if !decodeJSON(w, r, &in) {
			return
		}
		out, err := a.store.UpsertRegion(r.Context(), in.RegionID, in.Name)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.region.upsert", out.RegionID)
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiAdminPlans(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		plans, err := a.store.ListPlans(r.Context())
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, plans)
	case http.MethodPost:
		var in proto.PlanInfo
		if !decodeJSON(w, r, &in) {
			return
		}
		out, err := a.store.UpsertPlan(r.Context(), in)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.plan.upsert", out.PlanID)
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiAdminCards(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cards, err := a.store.ListCards(r.Context())
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, cards)
}

func (a *app) apiAdminCardsBatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		PlanID string `json:"plan_id"`
		Count  int    `json:"count"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	cards, err := a.store.GenerateCards(r.Context(), in.PlanID, in.Count)
	if err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	if u, ok := a.userFromRequest(r); ok {
		a.audit(r, u, "admin.cards.generate", fmt.Sprintf("%s:%d", in.PlanID, in.Count))
	}
	writeOK(w, cards)
}

func (a *app) apiAdminAuditLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	logs, err := a.store.ListAuditLogs(r.Context(), 100)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, logs)
}

func (a *app) apiAdminNodeSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/nodes/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "disable" && r.Method == http.MethodPost {
		if err := a.store.DisableNode(r.Context(), parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.node.disable", parts[0])
		a.notifyNode(r.Context(), parts[0], "admin.node.disable")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiAdminTunnelSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/tunnels/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "close" && r.Method == http.MethodPost {
		nodeID, _ := a.store.TunnelNodeID(r.Context(), parts[0])
		if err := a.store.CloseTunnel(r.Context(), parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.tunnel.close", parts[0])
		a.notifyNode(r.Context(), nodeID, "admin.tunnel.close")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}
