package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/payment"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/ratelimit"
	"github.com/3130585774/netflow/pkg/store"
)

func TestCenterMetricsAndTokenGuard(t *testing.T) {
	a := &app{
		metrics:      metrics.NewCenter(),
		metricsToken: "metrics-secret",
	}
	h := a.handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without metrics token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer metrics-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "netflow_center_http_requests_total") {
		t.Fatalf("unexpected metrics response: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPaymentWebhookRejectsUnsignedRequests(t *testing.T) {
	a := &app{
		metrics:    metrics.NewCenter(),
		paymentCfg: config.Payment{WebhookSecret: "whsec_test"},
	}
	h := a.handler()

	body := []byte(`{"event_id":"e1","event_type":"payment.succeeded","order_id":"ord_1"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/payments/webhook/stripe", bytes.NewReader(body)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing signature, got %d", rec.Code)
	}

	ts := time.Now().UTC().Unix()
	req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/stripe", bytes.NewReader(body))
	req.Header.Set(payment.HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(payment.HeaderSignature, payment.SignWebhook("whsec_test", ts, body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected signature verification to pass and hit 503 store check, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthRateLimiterAndBodySizeCap(t *testing.T) {
	a := &app{
		metrics:     metrics.NewCenter(),
		authLimiter: ratelimit.NewKeyed(0.1, 2, time.Minute),
	}
	h := a.handler()

	// Oversized JSON body (> 1 MiB) should be rejected with 413 even when streamed.
	big := append([]byte(`{"username":"`), bytes.Repeat([]byte("a"), maxJSONBody+128)...)
	big = append(big, []byte(`"}`)...)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(big))
	req.ContentLength = -1 // simulate chunked transfer to exercise MaxBytesReader
	req.RemoteAddr = "10.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", rec.Code)
	}

	// Second request consumes remaining burst (hits 503 because store is nil).
	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader([]byte(`{"username":"a","password":"b"}`)))
	req2.RemoteAddr = "10.0.0.1:1234"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on second request, got %d", rec2.Code)
	}

	// Third immediate request from same IP should be rate-limited (429).
	req3 := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader([]byte(`{"username":"a","password":"b"}`)))
	req3.RemoteAddr = "10.0.0.1:1234"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after exceeding auth burst, got %d", rec3.Code)
	}
}

func TestRecoverMiddlewareHandlesPanic(t *testing.T) {
	a := &app{}
	h := a.recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on recovered panic, got %d", rec.Code)
	}
}

func TestUnauthenticatedAdminAssetReturns404(t *testing.T) {
	a := &app{metrics: metrics.NewCenter()}
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/assets/index.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unauthenticated admin bundle asset, got %d", rec.Code)
	}
}

type stubCenterStore struct {
	CenterStore
	userByToken   func(token string) (proto.UserInfo, error)
	nodeTokenOK   func(nodeID, token string) bool
	createTunnel  func(user proto.UserInfo, in proto.CreateTunnelRequest) (proto.TunnelInfo, error)
	tunnelNodeID  func(tunnelID string) (string, error)
	closeForUser  func(user proto.UserInfo, tunnelID string) error
	auditRecorded []string
}

func (s *stubCenterStore) Ping(context.Context) error { return nil }
func (s *stubCenterStore) UserByToken(_ context.Context, token string) (proto.UserInfo, error) {
	if s.userByToken != nil {
		return s.userByToken(token)
	}
	return proto.UserInfo{}, errors.New("unauthorized")
}
func (s *stubCenterStore) NodeTokenValid(_ context.Context, nodeID, token string) bool {
	if s.nodeTokenOK != nil {
		return s.nodeTokenOK(nodeID, token)
	}
	return false
}
func (s *stubCenterStore) CreateTunnelWithCache(_ context.Context, user proto.UserInfo, in proto.CreateTunnelRequest, _ cache.NodeCache) (proto.TunnelInfo, error) {
	return s.createTunnel(user, in)
}
func (s *stubCenterStore) TunnelNodeID(_ context.Context, tunnelID string) (string, error) {
	if s.tunnelNodeID != nil {
		return s.tunnelNodeID(tunnelID)
	}
	return "", nil
}
func (s *stubCenterStore) CloseTunnelForUser(_ context.Context, user proto.UserInfo, tunnelID string) error {
	if s.closeForUser != nil {
		return s.closeForUser(user, tunnelID)
	}
	return nil
}
func (s *stubCenterStore) AddAuditLog(_ context.Context, in proto.AuditLogInfo) error {
	s.auditRecorded = append(s.auditRecorded, in.Action)
	return nil
}

func TestCenterMockStoreAndNodeSSEPush(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	memCache := cache.NewMemory(time.Minute, time.Minute)
	hub := newNodeEventHub()
	go hub.Run(ctx, memCache)

	stub := &stubCenterStore{
		userByToken: func(token string) (proto.UserInfo, error) {
			if token == "user-tok" {
				return proto.UserInfo{UserID: "u1", Username: "alice", Role: store.RoleCustomer, TenantID: "default"}, nil
			}
			return proto.UserInfo{}, errors.New("unauthorized")
		},
		nodeTokenOK: func(nodeID, token string) bool {
			return nodeID == "node-1" && token == "node-tok"
		},
		createTunnel: func(user proto.UserInfo, in proto.CreateTunnelRequest) (proto.TunnelInfo, error) {
			return proto.TunnelInfo{
				TunnelID:     "tun_1",
				NodeID:       in.NodeID,
				UserID:       user.UserID,
				Protocol:     in.Protocol,
				TargetAddr:   in.TargetAddr,
				ExternalPort: 20000,
			}, nil
		},
		tunnelNodeID: func(tunnelID string) (string, error) {
			return "node-1", nil
		},
	}

	a := &app{
		store:   stub,
		cache:   memCache,
		events:  hub,
		metrics: metrics.NewCenter(),
	}

	srv := httptest.NewServer(a.handler())
	defer srv.Close()

	// Connect node SSE stream through full middleware stack (recover + requestLog + metrics).
	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/nodes/node-1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Authorization", "Bearer node-tok")
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on SSE endpoint, got %d", sseResp.StatusCode)
	}

	eventsCh := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				eventsCh <- strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
	}()

	// Give SSE subscription a brief moment to register, then create a tunnel via API.
	time.Sleep(40 * time.Millisecond)
	createBody := `{"client_id":"c1","node_id":"node-1","protocol":"tcp","target_addr":"127.0.0.1:8080"}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/tunnels", strings.NewReader(createBody))
	req.Header.Set("Authorization", "Bearer user-tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 creating tunnel, got %d", resp.StatusCode)
	}

	select {
	case raw := <-eventsCh:
		var evt cache.NodeEvent
		if err := json.Unmarshal([]byte(raw), &evt); err != nil {
			t.Fatalf("bad SSE JSON %q: %v", raw, err)
		}
		if evt.NodeID != "node-1" || evt.Reason != "tunnel.create" {
			t.Fatalf("unexpected SSE event: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE push event after tunnel create")
	}
}

func TestCookieCSRFProtection(t *testing.T) {
	stub := &stubCenterStore{
		userByToken: func(token string) (proto.UserInfo, error) {
			if token == "cookie-tok" {
				return proto.UserInfo{UserID: "u1", Username: "alice", Role: store.RoleCustomer, TenantID: "default"}, nil
			}
			return proto.UserInfo{}, errors.New("unauthorized")
		},
		createTunnel: func(user proto.UserInfo, in proto.CreateTunnelRequest) (proto.TunnelInfo, error) {
			return proto.TunnelInfo{TunnelID: "tun_csrf", NodeID: in.NodeID}, nil
		},
	}
	a := &app{store: stub, metrics: metrics.NewCenter()}
	h := a.handler()
	body := `{"client_id":"c1","node_id":"node-1","protocol":"tcp","target_addr":"127.0.0.1:8080"}`

	// Cookie-authenticated POST without X-Requested-With header must be blocked (403).
	req := httptest.NewRequest(http.MethodPost, "/api/tunnels", strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "nf_token", Value: "cookie-tok"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cookie POST without CSRF header, got %d: %s", rec.Code, rec.Body.String())
	}

	// Cookie-authenticated POST WITH X-Requested-With: NetFlow must succeed (200).
	req2 := httptest.NewRequest(http.MethodPost, "/api/tunnels", strings.NewReader(body))
	req2.AddCookie(&http.Cookie{Name: "nf_token", Value: "cookie-tok"})
	req2.Header.Set("X-Requested-With", "NetFlow")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for cookie POST with CSRF header, got %d: %s", rec2.Code, rec2.Body.String())
	}

	// Bearer-authenticated POST without X-Requested-With must still succeed for CLI clients.
	req3 := httptest.NewRequest(http.MethodPost, "/api/tunnels", strings.NewReader(body))
	req3.Header.Set("Authorization", "Bearer cookie-tok")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for Bearer POST without CSRF header, got %d: %s", rec3.Code, rec3.Body.String())
	}
}
