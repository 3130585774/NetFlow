package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/store"
)

const (
	publicWebDir   = "web/dist/public"
	customerWebDir = "web/dist/customer"
	adminWebDir    = "web/dist/admin"
)

type app struct {
	store      *store.Store
	adminToken string
}

func main() {
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()

	log := logx.New("[center]")
	cfg, err := config.LoadApp(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if err := cfg.ValidateProductionSecrets(); err != nil {
		log.Fatal(err)
	}
	s, dbDSN, err := store.OpenDatabase(cfg.Database, cfg.Center.PortStart, cfg.Center.PortEnd)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	if err := s.EnsureAdmin(context.Background(), cfg.Center.AdminUser, cfg.Center.AdminPassword); err != nil {
		log.Fatal(err)
	}

	a := &app{store: s, adminToken: cfg.Center.AdminToken}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", a.healthz)
	mux.HandleFunc("/readyz", a.readyz)
	mux.HandleFunc("/api/auth/login", a.apiLogin)
	mux.HandleFunc("/api/auth/logout", a.apiLogout)
	mux.HandleFunc("/api/auth/register", a.apiRegisterUser)
	mux.HandleFunc("/api/me", a.apiMe)
	mux.HandleFunc("/api/account/sessions", a.apiSessions)
	mux.HandleFunc("/api/admin/customers", a.apiCustomers)
	mux.HandleFunc("/api/admin/users/", a.apiAdminUserSubroute)
	mux.HandleFunc("/api/admin/cards", a.apiAdminCards)
	mux.HandleFunc("/api/admin/cards/batch", a.apiAdminCardsBatch)
	mux.HandleFunc("/api/admin/plans", a.apiAdminPlans)
	mux.HandleFunc("/api/admin/regions", a.apiAdminRegions)
	mux.HandleFunc("/api/admin/audit-logs", a.apiAdminAuditLogs)
	mux.HandleFunc("/api/admin/nodes/", a.apiAdminNodeSubroute)
	mux.HandleFunc("/api/admin/tunnels/", a.apiAdminTunnelSubroute)
	mux.HandleFunc("/api/cards/redeem", a.apiRedeemCard)
	mux.HandleFunc("/api/plans", a.apiPlans)
	mux.HandleFunc("/api/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/api/nodes/available", a.apiNodes)
	mux.HandleFunc("/api/nodes/", a.apiNodeSubroute)
	mux.HandleFunc("/api/tunnels", a.apiTunnels)
	mux.HandleFunc("/v1/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/v1/nodes", a.apiNodes)
	mux.HandleFunc("/v1/tunnels", a.apiTunnels)
	mux.HandleFunc("/", a.serveWeb)
	log.Printf("center listening on %s db=%s web=%s config=%s", cfg.Center.Addr, redactDSN(dbDSN), "web/dist", *configPath)
	log.Fatal(http.ListenAndServe(cfg.Center.Addr, mux))
}

func (a *app) healthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) readyz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := a.store.Ping(r.Context()); err != nil {
		writeErr(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in proto.LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, "bad json", http.StatusBadRequest)
		return
	}
	out, err := a.store.LoginWithMeta(r.Context(), in.Username, in.Password, clientIP(r), r.UserAgent())
	if err != nil {
		writeErr(w, err.Error(), http.StatusUnauthorized)
		return
	}
	a.audit(r, out.User, "auth.login", out.User.UserID)
	http.SetCookie(w, &http.Cookie{Name: "nf_token", Value: out.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeOK(w, out)
}

func (a *app) apiLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	if token := tokenFromRequest(r); token != "" {
		_ = a.store.RevokeToken(r.Context(), token)
	}
	a.audit(r, u, "auth.logout", u.UserID)
	http.SetCookie(w, &http.Cookie{Name: "nf_token", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiRegisterUser(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in proto.RegisterUserRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, "bad json", http.StatusBadRequest)
		return
	}
	if in.Username == "" || in.Password == "" {
		writeErr(w, "username and password are required", http.StatusBadRequest)
		return
	}
	u, err := a.store.RegisterUser(r.Context(), in.Username, in.Password)
	if err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.audit(r, u, "auth.register", u.UserID)
	writeOK(w, u)
}

func (a *app) apiMe(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	writeOK(w, u)
}

func (a *app) apiSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	sessions, err := a.store.ListSessions(r.Context(), u.UserID)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, sessions)
}

func (a *app) apiPlans(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", 405)
		return
	}
	plans, err := a.store.ListPlans(r.Context())
	if err != nil {
		writeErr(w, err.Error(), 500)
		return
	}
	writeOK(w, plans)
}

func (a *app) apiRedeemCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", 405)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var in proto.RedeemCardRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, "bad json", 400)
		return
	}
	entitlement, err := a.store.RedeemCard(r.Context(), u, in.Code)
	if err != nil {
		writeErr(w, err.Error(), 400)
		return
	}
	writeOK(w, entitlement)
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
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, users)
	case http.MethodPost:
		var in struct {
			Username          string `json:"username"`
			Password          string `json:"password"`
			TunnelLimit       int    `json:"tunnel_limit"`
			MonthlyTrafficMax int64  `json:"monthly_traffic_max"`
			DefaultRateLimit  int64  `json:"default_rate_limit"`
			ExpiresAt         string `json:"expires_at"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		exp := store.NeverExpires()
		if in.ExpiresAt != "" {
			if parsed, err := time.Parse(time.RFC3339, in.ExpiresAt); err == nil {
				exp = parsed
			}
		}
		user, err := a.store.CreateUser(r.Context(), in.Username, in.Password, store.RoleCustomer, in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, exp)
		if err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		a.audit(r, u, "admin.customer.create", user.UserID)
		writeOK(w, user)
	default:
		writeErr(w, "method not allowed", 405)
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
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				writeErr(w, "bad json", http.StatusBadRequest)
				return
			}
			user, err := a.store.UpdateUser(r.Context(), parts[0], in)
			if err != nil {
				writeErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.audit(r, u, "admin.user.update", parts[0])
			writeOK(w, user)
			return
		case http.MethodDelete:
			if err := a.store.DeleteUser(r.Context(), parts[0]); err != nil {
				writeErr(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.audit(r, u, "admin.user.delete", parts[0])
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
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, regions)
	case http.MethodPost:
		var in proto.RegionInfo
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		out, err := a.store.UpsertRegion(r.Context(), in.RegionID, in.Name)
		if err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		a.audit(r, u, "admin.region.upsert", out.RegionID)
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", 405)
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
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, plans)
	case http.MethodPost:
		var in proto.PlanInfo
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		out, err := a.store.UpsertPlan(r.Context(), in)
		if err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		a.audit(r, u, "admin.plan.upsert", out.PlanID)
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", 405)
	}
}

func (a *app) apiAdminCards(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", 405)
		return
	}
	cards, err := a.store.ListCards(r.Context())
	if err != nil {
		writeErr(w, err.Error(), 500)
		return
	}
	writeOK(w, cards)
}

func (a *app) apiAdminCardsBatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", 405)
		return
	}
	var in struct {
		PlanID string `json:"plan_id"`
		Count  int    `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, "bad json", 400)
		return
	}
	cards, err := a.store.GenerateCards(r.Context(), in.PlanID, in.Count)
	if err != nil {
		writeErr(w, err.Error(), 400)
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
		if err := a.store.CloseTunnel(r.Context(), parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "admin.tunnel.close", parts[0])
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiRegisterNode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", 405)
		return
	}
	var in proto.RegisterNodeRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, "bad json", 400)
		return
	}
	if err := in.Validate(); err != nil {
		writeErr(w, err.Error(), 400)
		return
	}
	if in.Token != a.adminToken {
		writeErr(w, "unauthorized", 401)
		return
	}
	if err := a.store.UpsertNode(r.Context(), in); err != nil {
		writeErr(w, err.Error(), 500)
		return
	}
	a.audit(r, proto.UserInfo{Username: in.NodeID}, "node.register", in.NodeID)
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", 405)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	nodes, err := a.store.ListNodesForUser(r.Context(), &u)
	if err != nil {
		writeErr(w, err.Error(), 500)
		return
	}
	writeOK(w, nodes)
}

func (a *app) apiNodeSubroute(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/nodes/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "tunnels" && r.Method == http.MethodGet {
		if !a.requireNode(w, r, parts[0]) {
			return
		}
		ts, err := a.store.ListTunnels(r.Context(), nil, parts[0])
		if err != nil {
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, ts)
		return
	}
	if len(parts) == 2 && parts[1] == "traffic" && r.Method == http.MethodPost {
		if !a.requireNode(w, r, parts[0]) {
			return
		}
		var reports []proto.TrafficReport
		if err := json.NewDecoder(r.Body).Decode(&reports); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		if err := a.store.AddTraffic(r.Context(), reports); err != nil {
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", 404)
}

func (a *app) apiTunnels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		user, ok := a.userFromRequest(r)
		if !ok {
			writeErr(w, "unauthorized", 401)
			return
		}
		var in proto.CreateTunnelRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		if err := in.Validate(); err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		t, err := a.store.CreateTunnel(r.Context(), user, in)
		if err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		writeOK(w, t)
	case http.MethodGet:
		nodeID := r.URL.Query().Get("node_id")
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		ts, err := a.store.ListTunnels(r.Context(), &u, nodeID)
		if err != nil {
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, ts)
	default:
		writeErr(w, "method not allowed", 405)
	}
}

func (a *app) userFromRequest(r *http.Request) (proto.UserInfo, bool) {
	token := tokenFromRequest(r)
	if token == "" {
		return proto.UserInfo{}, false
	}
	u, err := a.store.UserByToken(r.Context(), token)
	return u, err == nil
}

func (a *app) requireUser(w http.ResponseWriter, r *http.Request) (proto.UserInfo, bool) {
	u, ok := a.userFromRequest(r)
	if !ok {
		writeErr(w, "unauthorized", 401)
	}
	return u, ok
}

func (a *app) requireAdmin(w http.ResponseWriter, r *http.Request) (proto.UserInfo, bool) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return u, false
	}
	if u.Role != store.RoleAdmin {
		writeErr(w, "forbidden", 403)
		return u, false
	}
	return u, true
}

func (a *app) requireNode(w http.ResponseWriter, r *http.Request, nodeID string) bool {
	token := tokenFromRequest(r)
	if token == "" || !a.store.NodeTokenValid(r.Context(), nodeID, token) {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func tokenFromRequest(r *http.Request) string {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		if c, err := r.Cookie("nf_token"); err == nil {
			token = c.Value
		}
	}
	return token
}

func (a *app) audit(r *http.Request, actor proto.UserInfo, action, target string) {
	_ = a.store.AddAuditLog(r.Context(), proto.AuditLogInfo{
		ActorID:   actor.UserID,
		ActorName: actor.Username,
		Action:    action,
		Target:    target,
		IP:        clientIP(r),
		UserAgent: r.UserAgent(),
	})
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	return r.RemoteAddr
}

func writeOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, msg string, code int) {
	w.WriteHeader(code)
	writeOK(w, proto.APIResponse{OK: false, Error: msg})
}

func redactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if username := u.User.Username(); username != "" {
		u.User = url.UserPassword(username, "xxxxx")
	}
	return u.String()
}

func (a *app) String() string { return fmt.Sprintf("%p", a) }

func (a *app) serveWeb(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
		writeErr(w, "not found", http.StatusNotFound)
		return
	}
	switch {
	case r.URL.Path == "/" || r.URL.Path == "/login":
		serveSPAIndex(w, r, publicWebDir)
	case strings.HasPrefix(r.URL.Path, "/public/"):
		if !serveStaticFile(w, r, publicWebDir, strings.TrimPrefix(r.URL.Path, "/public/")) {
			http.NotFound(w, r)
		}
	case r.URL.Path == "/app" || strings.HasPrefix(r.URL.Path, "/app/"):
		if _, ok := a.userFromRequest(r); !ok {
			serveUnauthenticatedWeb(w, r)
			return
		}
		serveStaticOrIndex(w, r, customerWebDir, strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/app"), "/"))
	case r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/"):
		u, ok := a.userFromRequest(r)
		if !ok || u.Role != store.RoleAdmin {
			serveUnauthenticatedWeb(w, r)
			return
		}
		serveStaticOrIndex(w, r, adminWebDir, strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/admin"), "/"))
	default:
		serveSPAIndex(w, r, publicWebDir)
	}
}

func serveUnauthenticatedWeb(w http.ResponseWriter, r *http.Request) {
	if isDirectStaticPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	serveSPAIndex(w, r, publicWebDir)
}

func serveStaticOrIndex(w http.ResponseWriter, r *http.Request, root, cleanPath string) {
	if cleanPath == "" {
		serveSPAIndex(w, r, root)
		return
	}
	if serveStaticFile(w, r, root, cleanPath) {
		return
	}
	if isDirectStaticPath(cleanPath) {
		http.NotFound(w, r)
		return
	}
	serveSPAIndex(w, r, root)
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, root, rel string) bool {
	cleanPath := strings.TrimPrefix(filepath.Clean("/"+rel), string(os.PathSeparator))
	path := filepath.Join(root, cleanPath)
	if !strings.HasPrefix(path, filepath.Clean(root)+string(os.PathSeparator)) && filepath.Clean(path) != filepath.Clean(root) {
		http.NotFound(w, r)
		return true
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return true
	}
	return false
}

func serveSPAIndex(w http.ResponseWriter, r *http.Request, root string) {
	index := filepath.Join(root, "index.html")
	if _, err := os.Stat(index); err != nil {
		matches, _ := filepath.Glob(filepath.Join(root, "*.html"))
		if len(matches) == 0 {
			http.Error(w, "web frontend not built; run `npm --prefix web install && npm --prefix web run build`", http.StatusNotFound)
			return
		}
		index = matches[0]
	}
	http.ServeFile(w, r, index)
}

func isDirectStaticPath(path string) bool {
	return strings.Contains(path, "/assets/") || filepath.Ext(path) != ""
}
