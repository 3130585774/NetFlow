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

const webDir = "web/dist"

type app struct {
	store      *store.Store
	adminToken string
	webDir     string
}

func main() {
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()

	log := logx.New("[center]")
	cfg, err := config.LoadApp(*configPath)
	if err != nil {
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

	a := &app{store: s, adminToken: cfg.Center.AdminToken, webDir: webDir}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", a.apiLogin)
	mux.HandleFunc("/api/auth/register", a.apiRegisterUser)
	mux.HandleFunc("/api/me", a.apiMe)
	mux.HandleFunc("/api/admin/customers", a.apiCustomers)
	mux.HandleFunc("/api/admin/cards", a.apiAdminCards)
	mux.HandleFunc("/api/admin/cards/batch", a.apiAdminCardsBatch)
	mux.HandleFunc("/api/admin/plans", a.apiAdminPlans)
	mux.HandleFunc("/api/admin/regions", a.apiAdminRegions)
	mux.HandleFunc("/api/cards/redeem", a.apiRedeemCard)
	mux.HandleFunc("/api/plans", a.apiPlans)
	mux.HandleFunc("/api/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/api/nodes/available", a.apiNodes)
	mux.HandleFunc("/api/nodes/", a.apiNodeSubroute)
	mux.HandleFunc("/api/tunnels", a.apiTunnels)
	mux.HandleFunc("/v1/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/v1/nodes", a.apiNodes)
	mux.HandleFunc("/v1/tunnels", a.apiTunnels)
	mux.HandleFunc("/", a.serveSPA)
	log.Printf("center listening on %s db=%s web=%s config=%s", cfg.Center.Addr, redactDSN(dbDSN), webDir, *configPath)
	log.Fatal(http.ListenAndServe(cfg.Center.Addr, mux))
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
	out, err := a.store.Login(r.Context(), in.Username, in.Password)
	if err != nil {
		writeErr(w, err.Error(), http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "nf_token", Value: out.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeOK(w, out)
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
	writeOK(w, u)
}

func (a *app) apiMe(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	writeOK(w, u)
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
		exp := time.Now().UTC().AddDate(0, 1, 0)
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
		writeOK(w, user)
	default:
		writeErr(w, "method not allowed", 405)
	}
}

func (a *app) apiAdminRegions(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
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
		writeOK(w, out)
	default:
		writeErr(w, "method not allowed", 405)
	}
}

func (a *app) apiAdminPlans(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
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
	writeOK(w, cards)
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
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", 405)
		return
	}
	var user *proto.UserInfo
	if u, ok := a.userFromRequest(r); ok {
		user = &u
	}
	nodes, err := a.store.ListNodesForUser(r.Context(), user)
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
		ts, err := a.store.ListTunnels(r.Context(), nil, parts[0])
		if err != nil {
			writeErr(w, err.Error(), 500)
			return
		}
		writeOK(w, ts)
		return
	}
	if len(parts) == 2 && parts[1] == "traffic" && r.Method == http.MethodPost {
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
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeErr(w, "unauthorized", 401)
				return
			}
			user = proto.UserInfo{UserID: "legacy", Username: "legacy", Role: store.RoleCustomer, TunnelLimit: 1000, ExpiresAt: time.Now().UTC().AddDate(10, 0, 0)}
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
		var user *proto.UserInfo
		if u, ok := a.userFromRequest(r); ok {
			user = &u
		}
		ts, err := a.store.ListTunnels(r.Context(), user, nodeID)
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
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		if c, err := r.Cookie("nf_token"); err == nil {
			token = c.Value
		}
	}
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

func (a *app) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
		writeErr(w, "not found", http.StatusNotFound)
		return
	}
	cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), string(os.PathSeparator))
	path := filepath.Join(a.webDir, cleanPath)
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return
	}
	index := filepath.Join(a.webDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "web frontend not built; run `npm --prefix web install && npm --prefix web run build`", http.StatusNotFound)
		return
	}
	http.ServeFile(w, r, index)
}
