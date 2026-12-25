package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/ratelimit"
	"github.com/3130585774/netflow/pkg/store"
)

const (
	publicWebDir   = "web/dist/public"
	customerWebDir = "web/dist/customer"
	adminWebDir    = "web/dist/admin"
	maxJSONBody    = 1 << 20 // 1 MiB cap on JSON payloads
)

type app struct {
	store        CenterStore
	cache        cache.NodeCache
	events       *nodeEventHub
	metrics      *metrics.CenterMetrics
	authLimiter  *ratelimit.KeyedLimiter
	log          *logx.Logger
	adminToken   string
	metricsToken string
	paymentCfg   config.Payment
}

func main() {
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()

	log := logx.New("center")
	cfg, err := config.LoadCenter(*configPath)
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

	nodeCache := cache.New(cfg.Redis)
	defer nodeCache.Close()

	a := &app{
		store:        s,
		cache:        nodeCache,
		events:       newNodeEventHub(),
		metrics:      metrics.NewCenter(),
		authLimiter:  ratelimit.NewKeyed(2, 15, 10*time.Minute),
		log:          log,
		adminToken:   cfg.Center.AdminToken,
		metricsToken: cfg.Center.MetricsToken,
		paymentCfg:   cfg.Payment,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go a.events.Run(ctx, nodeCache)
	go a.runSweeper(ctx)

	srv := &http.Server{
		Addr:              cfg.Center.Addr,
		Handler:           a.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Info("center started",
		"addr", cfg.Center.Addr,
		"db", redactDSN(dbDSN),
		"redis_enabled", cfg.Redis.Enabled,
		"web", "web/dist",
		"config", *configPath,
	)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (a *app) handler() http.Handler {
	h := http.Handler(a.routes())
	h = a.csrfMiddleware(h)
	if a.metrics != nil {
		h = a.metrics.Instrument(h)
	}
	h = a.requestLogMiddleware(h)
	return a.recoverMiddleware(h)
}

func (a *app) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", a.healthz)
	mux.HandleFunc("/readyz", a.readyz)
	mux.HandleFunc("/metrics", a.serveMetrics)
	mux.HandleFunc("/api/auth/login", a.apiLogin)
	mux.HandleFunc("/api/auth/logout", a.apiLogout)
	mux.HandleFunc("/api/auth/register", a.apiRegisterUser)
	mux.HandleFunc("/api/me", a.apiMe)
	mux.HandleFunc("/api/account/sessions", a.apiSessions)
	mux.HandleFunc("/api/plans", a.apiPlans)
	mux.HandleFunc("/api/cards/redeem", a.apiRedeemCard)
	mux.HandleFunc("/api/orders", a.apiOrders)
	mux.HandleFunc("/api/orders/", a.apiOrderSubroute)
	mux.HandleFunc("/api/billing", a.apiBilling)
	mux.HandleFunc("/api/acl/rules", a.apiACLRules)
	mux.HandleFunc("/api/acl/rules/", a.apiACLRuleSubroute)
	mux.HandleFunc("/api/payments/webhook/", a.apiPaymentWebhook)
	mux.HandleFunc("/api/admin/metrics/summary", a.apiAdminMetricsSummary)
	mux.HandleFunc("/api/admin/tenants", a.apiAdminTenants)
	mux.HandleFunc("/api/admin/customers", a.apiCustomers)
	mux.HandleFunc("/api/admin/users/", a.apiAdminUserSubroute)
	mux.HandleFunc("/api/admin/cards", a.apiAdminCards)
	mux.HandleFunc("/api/admin/cards/batch", a.apiAdminCardsBatch)
	mux.HandleFunc("/api/admin/plans", a.apiAdminPlans)
	mux.HandleFunc("/api/admin/regions", a.apiAdminRegions)
	mux.HandleFunc("/api/admin/acl/rules", a.apiAdminACLRules)
	mux.HandleFunc("/api/admin/acl/rules/", a.apiAdminACLRuleSubroute)
	mux.HandleFunc("/api/admin/orders", a.apiAdminOrders)
	mux.HandleFunc("/api/admin/orders/", a.apiAdminOrderSubroute)
	mux.HandleFunc("/api/admin/billing", a.apiAdminBilling)
	mux.HandleFunc("/api/admin/audit-logs", a.apiAdminAuditLogs)
	mux.HandleFunc("/api/admin/nodes/", a.apiAdminNodeSubroute)
	mux.HandleFunc("/api/admin/tunnels/", a.apiAdminTunnelSubroute)
	mux.HandleFunc("/api/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/api/nodes/available", a.apiNodes)
	mux.HandleFunc("/api/nodes/", a.apiNodeSubroute)
	mux.HandleFunc("/api/tunnels", a.apiTunnels)
	mux.HandleFunc("/api/tunnels/", a.apiTunnelSubroute)
	mux.HandleFunc("/v1/nodes/register", a.apiRegisterNode)
	mux.HandleFunc("/v1/nodes", a.apiNodes)
	mux.HandleFunc("/v1/tunnels", a.apiTunnels)
	mux.HandleFunc("/", a.serveWeb)
	return mux
}

// runSweeper periodically expires stale orders, closes expired tunnels, and
// prunes old revoked/expired API tokens.
func (a *app) runSweeper(ctx context.Context) {
	if a.store == nil {
		return
	}
	tk := time.NewTicker(time.Minute)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			orders, tunnels, tokens, err := a.store.SweepExpired(ctx)
			if err != nil {
				if a.log != nil {
					a.log.Printf("sweeper error: %v", err)
				}
				continue
			}
			if tunnels > 0 {
				a.notifyNode(ctx, "*", "sweeper.expired")
			}
			if (orders > 0 || tunnels > 0 || tokens > 0) && a.log != nil {
				a.log.Info("sweeper cleaned expired records",
					"expired_orders", orders,
					"expired_tunnels", tunnels,
					"pruned_tokens", tokens,
				)
			}
		}
	}
}
