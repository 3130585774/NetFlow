package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/payment"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/transport"
	_ "github.com/3130585774/netflow/pkg/transport/https"
	_ "github.com/3130585774/netflow/pkg/transport/quic"
	_ "github.com/3130585774/netflow/pkg/transport/tcp"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

type apiClient struct {
	base string
	hc   *http.Client
}

func newAPIClient(base string) *apiClient {
	return &apiClient{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: 10 * time.Second}}
}

func (c *apiClient) doJSON(t *testing.T, method, path, token string, body any, out any) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s %s failed: %v body=%s", method, path, err, raw)
		}
	}
	return resp.StatusCode, raw
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestDockerClusterEndToEnd(t *testing.T) {
	centerURL := os.Getenv("NETFLOW_E2E_CENTER")
	if centerURL == "" {
		t.Skip("NETFLOW_E2E_CENTER not set (run via `make cluster-test`)")
	}
	node1MetricsURL := os.Getenv("NETFLOW_E2E_NODE1_METRICS")
	if node1MetricsURL == "" {
		node1MetricsURL = "http://127.0.0.1:19101/metrics"
	}
	webhookSecret := os.Getenv("NETFLOW_E2E_WEBHOOK_SECRET")
	if webhookSecret == "" {
		webhookSecret = "cluster-webhook-secret"
	}
	adminPass := os.Getenv("NETFLOW_E2E_ADMIN_PASSWORD")
	if adminPass == "" {
		adminPass = "cluster-admin-password"
	}

	// Build host netflow-client binary once for real CLI/daemon end-to-end execution.
	clientBin := filepath.Join(t.TempDir(), "netflow-client")
	buildCmd := exec.Command("go", "build", "-o", clientBin, "../../cmd/client")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build host netflow-client failed: %v\n%s", err, out)
	}

	api := newAPIClient(centerURL)

	// 1. Health, Ready, Web Auth Isolation, and Redis Online Nodes
	t.Log("1) Checking center health, web auth boundary, and Redis node presence...")
	waitForCondition(t, 30*time.Second, "center /readyz", func() bool {
		resp, err := api.hc.Get(api.base + "/readyz")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	if resp, err := api.hc.Get(api.base + "/admin/assets/index.js"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected unauthenticated admin asset to return 404, got err=%v resp=%v", err, resp)
	} else {
		resp.Body.Close()
	}

	var adminLogin proto.LoginResponse
	code, raw := api.doJSON(t, http.MethodPost, "/api/auth/login", "", proto.LoginRequest{Username: "admin", Password: adminPass}, &adminLogin)
	if code != http.StatusOK || adminLogin.Token == "" {
		t.Fatalf("admin login failed: code=%d body=%s", code, raw)
	}
	adminTok := adminLogin.Token

	// Verify cookie-authenticated mutating API requests enforce X-Requested-With CSRF protection.
	csrfReq, _ := http.NewRequest(http.MethodPost, api.base+"/api/admin/regions", strings.NewReader(`{"region_id":"csrf-test","name":"CSRF"}`))
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.AddCookie(&http.Cookie{Name: "nf_token", Value: adminTok})
	csrfResp, err := api.hc.Do(csrfReq)
	if err != nil {
		t.Fatalf("csrf check request failed: %v", err)
	}
	csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cookie POST without CSRF header, got %d", csrfResp.StatusCode)
	}

	var summary proto.MetricsSummary
	waitForCondition(t, 30*time.Second, "both nodes online via Redis", func() bool {
		code, _ := api.doJSON(t, http.MethodGet, "/api/admin/metrics/summary", adminTok, nil, &summary)
		if code != http.StatusOK {
			return false
		}
		return summary.RedisEnabled && summary.RedisHealthy && summary.NodesOnline >= 2
	})
	foundRedisNode := false
	for _, n := range summary.RealtimeNodes {
		if n.NodeID == "node-1" && n.OnlineSource == "redis" {
			foundRedisNode = true
		}
	}
	if !foundRedisNode {
		t.Fatalf("expected node-1 online_source=redis, got %+v", summary.RealtimeNodes)
	}
	t.Logf("   OK: redis_healthy=%v nodes_online=%d", summary.RedisHealthy, summary.NodesOnline)

	// 2. Setup Region, Paid Plan, Tenant, Customer Orders & Idempotent Signed Webhook
	t.Log("2) Verifying regions, paid plan, orders, and signed HMAC payment webhook...")
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	planID := "pro-cn-" + suffix
	api.doJSON(t, http.MethodPost, "/api/admin/regions", adminTok, proto.RegionInfo{RegionID: "cn-east", Name: "华东"}, nil)
	api.doJSON(t, http.MethodPost, "/api/admin/tenants", adminTok, proto.TenantInfo{TenantID: "tenant-vip", Name: "VIP Tenant", Status: "active"}, nil)
	code, raw = api.doJSON(t, http.MethodPost, "/api/admin/plans", adminTok, proto.PlanInfo{
		PlanID:            planID,
		Name:              "Cluster Pro",
		Days:              30,
		TunnelLimit:       5,
		MonthlyTrafficMax: 100 * 1024 * 1024,
		DefaultRateLimit:  0,
		PriceCents:        2990,
		Currency:          "CNY",
		Regions:           []string{"cn-east"},
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("upsert plan failed: %d %s", code, raw)
	}

	userAName := "alice_" + suffix
	code, raw = api.doJSON(t, http.MethodPost, "/api/auth/register", "", proto.RegisterUserRequest{Username: userAName, Password: "secret"}, nil)
	if code != http.StatusOK {
		t.Fatalf("register alice failed: %d %s", code, raw)
	}
	var userALogin proto.LoginResponse
	api.doJSON(t, http.MethodPost, "/api/auth/login", "", proto.LoginRequest{Username: userAName, Password: "secret"}, &userALogin)
	tokA := userALogin.Token

	var order proto.OrderInfo
	code, raw = api.doJSON(t, http.MethodPost, "/api/orders", tokA, proto.CreateOrderRequest{PlanID: planID, Provider: "stripe"}, &order)
	if code != http.StatusOK || order.Status != "pending" || order.AmountCents != 2990 {
		t.Fatalf("create order failed: %d %s", code, raw)
	}

	evtBody, _ := json.Marshal(proto.PaymentWebhookEvent{
		EventID:         "evt_" + suffix,
		EventType:       "payment.succeeded",
		OrderID:         order.OrderID,
		ProviderTradeNo: "ch_" + suffix,
		AmountCents:     2990,
		Currency:        "CNY",
	})
	// Unsigned webhook must fail with 401.
	resp, err := api.hc.Post(api.base+"/api/payments/webhook/stripe", "application/json", bytes.NewReader(evtBody))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned webhook, got err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Signed webhook must succeed and fulfill entitlement.
	sendSignedWebhook := func() map[string]any {
		ts := time.Now().UTC().Unix()
		req, _ := http.NewRequest(http.MethodPost, api.base+"/api/payments/webhook/stripe", bytes.NewReader(evtBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(payment.HeaderTimestamp, strconv.FormatInt(ts, 10))
		req.Header.Set(payment.HeaderSignature, payment.SignWebhook(webhookSecret, ts, evtBody))
		r, err := api.hc.Do(req)
		if err != nil {
			t.Fatalf("signed webhook failed: %v", err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("signed webhook status=%d body=%s", r.StatusCode, raw)
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	firstRes := sendSignedWebhook()
	if firstRes["duplicate"] != false {
		t.Fatalf("expected first webhook duplicate=false, got %+v", firstRes)
	}
	secondRes := sendSignedWebhook()
	if secondRes["duplicate"] != true {
		t.Fatalf("expected replayed webhook duplicate=true, got %+v", secondRes)
	}

	var meA proto.UserInfo
	api.doJSON(t, http.MethodGet, "/api/me", tokA, nil, &meA)
	if meA.PlanID != planID {
		t.Fatalf("expected alice plan %s after webhook, got %+v", planID, meA)
	}
	var billing []proto.BillingRecordInfo
	api.doJSON(t, http.MethodGet, "/api/billing", tokA, nil, &billing)
	if len(billing) == 0 || billing[0].Kind != "order_paid" {
		t.Fatalf("expected order_paid billing record, got %+v", billing)
	}

	// 3. Tenant Isolation Check (default tenant cannot see or use tenant-vip's node-2)
	t.Log("3) Verifying multi-tenant node isolation...")
	var nodesA []proto.NodeInfo
	api.doJSON(t, http.MethodGet, "/api/nodes/available", tokA, nil, &nodesA)
	if len(nodesA) != 1 || nodesA[0].NodeID != "node-1" {
		t.Fatalf("expected default tenant to see only shared node-1, got %+v", nodesA)
	}
	if len(nodesA[0].TransportAddrs) < 3 {
		t.Fatalf("expected node-1 to advertise tcp/https/quic transports, got %+v", nodesA[0].TransportAddrs)
	}
	code, _ = api.doJSON(t, http.MethodPost, "/api/tunnels", tokA, proto.CreateTunnelRequest{
		ClientID:   "c1",
		NodeID:     "node-2",
		Protocol:   "tcp",
		TargetAddr: "127.0.0.1:8080",
	}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected cross-tenant tunnel creation on node-2 to be rejected (400), got %d", code)
	}

	// Create VIP tenant user + redeem card -> can see node-2!
	var cards []proto.RedeemCardInfo
	api.doJSON(t, http.MethodPost, "/api/admin/cards/batch", adminTok, map[string]any{"plan_id": planID, "count": 1}, &cards)
	userBName := "vip_" + suffix
	api.doJSON(t, http.MethodPost, "/api/admin/customers", adminTok, map[string]any{
		"tenant_id": "tenant-vip",
		"username":  userBName,
		"password":  "secret",
	}, nil)
	var userBLogin proto.LoginResponse
	api.doJSON(t, http.MethodPost, "/api/auth/login", "", proto.LoginRequest{Username: userBName, Password: "secret"}, &userBLogin)
	tokB := userBLogin.Token
	code, raw = api.doJSON(t, http.MethodPost, "/api/cards/redeem", tokB, proto.RedeemCardRequest{Code: cards[0].Code}, nil)
	if code != http.StatusOK {
		t.Fatalf("vip redeem card failed: %d %s", code, raw)
	}
	var nodesB []proto.NodeInfo
	api.doJSON(t, http.MethodGet, "/api/nodes/available", tokB, nil, &nodesB)
	if len(nodesB) < 2 {
		t.Fatalf("expected tenant-vip user to see both shared node-1 and dedicated node-2, got %+v", nodesB)
	}
	t.Log("   OK: tenant isolation verified")

	// 4. Real Data-Plane TCP Echo over ALL 3 Transports (TCP, HTTPS, QUIC) + Mutual Auth Rejection + Port Reuse
	t.Log("4) Testing real data-plane TCP relay across TCP, HTTPS, and QUIC transports...")
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Verify mutual auth rejects invalid secret and increments node auth failure metric.
	tcpPlugin, _ := transport.Get("tcp")
	badConn, err := tcpPlugin.Dial(context.Background(), "127.0.0.1:19100", nil)
	if err != nil {
		t.Fatalf("dial node-1 tcp failed: %v", err)
	}
	if _, err := tunnelproto.ClientHandshake(badConn, "tun-nonexistent", "default", "node-1", "bad-secret"); err == nil {
		t.Fatal("expected mutual auth handshake to reject unknown tunnel/secret")
	}
	_ = badConn.Close()

	var reusedPort int
	for idx, trName := range []string{"tcp", "https", "quic"} {
		t.Logf("   -> Testing carrier transport: %s", trName)
		ctx, cancel := context.WithCancel(context.Background())
		extPortArg := "0"
		if idx == 1 && reusedPort > 0 {
			// Explicitly reuse the port released by the previous closed tunnel!
			extPortArg = strconv.Itoa(reusedPort)
		}
		cmd := exec.CommandContext(ctx, clientBin,
			"--center", centerURL,
			"--token", tokA,
			"--mode", "create",
			"--node-id", "node-1",
			"--protocol", "tcp",
			"--transport", trName,
			"--tls-insecure",
			"--target", echoLn.Addr().String(),
			"--external-port", extPortArg,
			"--pool", "2",
		)
		var outBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &outBuf
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatalf("start client (%s) failed: %v", trName, err)
		}

		// Find newly created active tunnel for userA.
		var activeTun proto.TunnelInfo
		waitForCondition(t, 15*time.Second, "tunnel created for "+trName, func() bool {
			var list []proto.TunnelInfo
			code, _ := api.doJSON(t, http.MethodGet, "/api/tunnels", tokA, nil, &list)
			if code != http.StatusOK {
				return false
			}
			for _, item := range list {
				if item.Status == "active" && item.Protocol == "tcp" {
					activeTun = item
					return true
				}
			}
			return false
		})
		if idx == 0 {
			reusedPort = activeTun.ExternalPort
		} else if idx == 1 && activeTun.ExternalPort != reusedPort {
			cancel()
			t.Fatalf("expected reused port %d, got %d", reusedPort, activeTun.ExternalPort)
		}

		publicTarget := fmt.Sprintf("127.0.0.1:%d", activeTun.ExternalPort)
		payload := fmt.Sprintf("hello-over-%s-transport-halfclose-check!", trName)
		waitForCondition(t, 15*time.Second, "tcp echo over "+trName, func() bool {
			c, err := net.DialTimeout("tcp", publicTarget, time.Second)
			if err != nil {
				return false
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := c.Write([]byte(payload)); err != nil {
				return false
			}
			// Exercise TCP half-close (CloseWrite) so in-flight echo is never truncated!
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			got, err := io.ReadAll(c)
			return err == nil && string(got) == payload
		})
		t.Logf("      OK: %s transport echoed %d bytes cleanly on %s", trName, len(payload), publicTarget)

		// Stop client & close tunnel, then wait for node-1 to reconcile and stop the listener.
		cancel()
		_ = cmd.Wait()
		api.doJSON(t, http.MethodPost, "/api/tunnels/"+activeTun.TunnelID+"/close", tokA, map[string]any{}, nil)
		waitForCondition(t, 12*time.Second, "node-1 stops listener after close", func() bool {
			r, err := api.hc.Get(node1MetricsURL)
			if err != nil {
				return false
			}
			body, _ := io.ReadAll(r.Body)
			r.Body.Close()
			if !strings.Contains(string(body), "netflow_node_active_tunnels 0") {
				return false
			}
			// Verify public port no longer relays traffic (Docker Desktop host proxy
			// accepts TCP SYN and immediately resets/EOFs when container listener stops).
			c, err := net.DialTimeout("tcp", publicTarget, 300*time.Millisecond)
			if err != nil {
				return true
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(500 * time.Millisecond))
			_, _ = c.Write([]byte("ping"))
			buf := make([]byte, 8)
			n, rerr := c.Read(buf)
			return n == 0 && rerr != nil
		})
	}

	// 5. Real Persistent UDP Session Relay over QUIC (verifying source port affinity!)
	t.Log("5) Testing persistent UDP session relay over QUIC (source port affinity)...")
	udpAddr, _ := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	udpEcho, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer udpEcho.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, remote, err := udpEcho.ReadFromUDP(buf)
			if err != nil {
				return
			}
			// Include the local client UDP socket's remote address in reply so we prove session reuse!
			reply := fmt.Sprintf("%s|%s", remote.String(), string(buf[:n]))
			_, _ = udpEcho.WriteToUDP([]byte(reply), remote)
		}
	}()

	udpCtx, udpCancel := context.WithCancel(context.Background())
	defer udpCancel()
	udpCmd := exec.CommandContext(udpCtx, clientBin,
		"--center", centerURL,
		"--token", tokA,
		"--mode", "create",
		"--node-id", "node-1",
		"--protocol", "udp",
		"--transport", "quic",
		"--tls-insecure",
		"--target", udpEcho.LocalAddr().String(),
		"--pool", "2",
	)
	if err := udpCmd.Start(); err != nil {
		t.Fatalf("start udp client failed: %v", err)
	}

	var udpTun proto.TunnelInfo
	waitForCondition(t, 15*time.Second, "udp tunnel active", func() bool {
		var list []proto.TunnelInfo
		api.doJSON(t, http.MethodGet, "/api/tunnels", tokA, nil, &list)
		for _, item := range list {
			if item.Status == "active" && item.Protocol == "udp" {
				udpTun = item
				return true
			}
		}
		return false
	})

	pubUDPAddr, _ := net.ResolveUDPAddr("udp", fmt.Sprintf("127.0.0.1:%d", udpTun.ExternalPort))
	pubUDPConn, err := net.DialUDP("udp", nil, pubUDPAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer pubUDPConn.Close()

	var firstLocalPeer string
	waitForCondition(t, 15*time.Second, "first udp packet round-trip", func() bool {
		_ = pubUDPConn.SetDeadline(time.Now().Add(time.Second))
		_, _ = pubUDPConn.Write([]byte("pkt-0"))
		buf := make([]byte, 1024)
		n, err := pubUDPConn.Read(buf)
		if err != nil {
			return false
		}
		parts := strings.SplitN(string(buf[:n]), "|", 2)
		if len(parts) == 2 && parts[1] == "pkt-0" {
			firstLocalPeer = parts[0]
			return true
		}
		return false
	})
	for i := 1; i <= 4; i++ {
		msg := fmt.Sprintf("pkt-%d", i)
		_ = pubUDPConn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := pubUDPConn.Write([]byte(msg)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 1024)
		n, err := pubUDPConn.Read(buf)
		if err != nil {
			t.Fatalf("udp packet %d read failed: %v", i, err)
		}
		parts := strings.SplitN(string(buf[:n]), "|", 2)
		if len(parts) != 2 || parts[1] != msg {
			t.Fatalf("unexpected udp reply: %q", string(buf[:n]))
		}
		if parts[0] != firstLocalPeer {
			t.Fatalf("expected persistent UDP session peer %s, got %s", firstLocalPeer, parts[0])
		}
	}
	t.Logf("   OK: all 5 UDP packets reused persistent session peer %s over QUIC", firstLocalPeer)
	udpCancel()
	_ = udpCmd.Wait()
	api.doJSON(t, http.MethodPost, "/api/tunnels/"+udpTun.TunnelID+"/close", tokA, map[string]any{}, nil)

	// 6. ACL Enforcement (Target Deny on Center + Runtime IP Deny on Node)
	t.Log("6) Testing ACL target enforcement on center and runtime IP deny on node...")
	var targetRule proto.ACLRuleInfo
	code, raw = api.doJSON(t, http.MethodPost, "/api/acl/rules", tokA, proto.ACLRuleInfo{
		Action:        "deny",
		Protocol:      "tcp",
		TargetPattern: "*:22",
		Priority:      10,
		Enabled:       true,
		Note:          "block ssh target",
	}, &targetRule)
	if code != http.StatusOK {
		t.Fatalf("create target acl failed: %d %s", code, raw)
	}
	code, _ = api.doJSON(t, http.MethodPost, "/api/tunnels", tokA, proto.CreateTunnelRequest{
		ClientID:   "c-acl",
		NodeID:     "node-1",
		Protocol:   "tcp",
		TargetAddr: "127.0.0.1:22",
	}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected ACL target rule to reject port 22, got status %d", code)
	}

	// Start a TCP tunnel, then attach a deny-all IP ACL rule and verify node-1 blocks connections.
	var aclTun proto.TunnelInfo
	code, raw = api.doJSON(t, http.MethodPost, "/api/tunnels", tokA, proto.CreateTunnelRequest{
		ClientID:   "c-acl-ip",
		NodeID:     "node-1",
		Protocol:   "tcp",
		TargetAddr: echoLn.Addr().String(),
	}, &aclTun)
	if code != http.StatusOK {
		t.Fatalf("create acl test tunnel failed: %d %s", code, raw)
	}
	defer api.doJSON(t, http.MethodPost, "/api/tunnels/"+aclTun.TunnelID+"/close", tokA, map[string]any{}, nil)

	api.doJSON(t, http.MethodPost, "/api/acl/rules", tokA, proto.ACLRuleInfo{
		TunnelID: aclTun.TunnelID,
		Action:   "deny",
		CIDR:     "0.0.0.0/0",
		Protocol: "tcp",
		Priority: 1,
		Enabled:  true,
		Note:     "deny all for e2e test",
	}, nil)

	// Wait until node-1 syncs the ACL and blocks a public dial, incrementing acl_denied metric.
	pubACLAddr := fmt.Sprintf("127.0.0.1:%d", aclTun.ExternalPort)
	waitForCondition(t, 15*time.Second, "node-1 ACL blocks public TCP connection", func() bool {
		c, err := net.DialTimeout("tcp", pubACLAddr, 500*time.Millisecond)
		if err != nil {
			return false
		}
		_ = c.SetDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 16)
		_, _ = c.Read(buf)
		_ = c.Close()
		resp, err := api.hc.Get(node1MetricsURL)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		mRaw, _ := io.ReadAll(resp.Body)
		return strings.Contains(string(mRaw), fmt.Sprintf(`netflow_node_acl_denied_total{protocol="tcp",tunnel_id="%s"}`, aclTun.TunnelID))
	})
	t.Log("   OK: runtime ACL blocked public peer and incremented node metric")

	// 7. Verify Prometheus /metrics on Center and Node
	t.Log("7) Verifying Prometheus /metrics endpoints on center and node-1...")
	for _, check := range []struct {
		url   string
		wants []string
	}{
		{
			url: api.base + "/metrics",
			wants: []string{
				"netflow_center_http_requests_total",
				`netflow_center_payment_webhooks_total{provider="stripe",result="ok"}`,
				`netflow_center_payment_webhooks_total{provider="stripe",result="duplicate"}`,
				"netflow_center_revenue_cents_total",
			},
		},
		{
			url: node1MetricsURL,
			wants: []string{
				"netflow_node_active_tunnels",
				"netflow_node_auth_failures_total",
				"netflow_node_acl_denied_total",
				"netflow_node_traffic_bytes_total",
			},
		},
	} {
		r, err := api.hc.Get(check.url)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("scrape %s failed: err=%v resp=%v", check.url, err, r)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		s := string(body)
		for _, want := range check.wants {
			if !strings.Contains(s, want) {
				t.Fatalf("missing metric %q from %s", want, check.url)
			}
		}
	}
	t.Log("   OK: all Prometheus metrics verified")

	// Also verify host TLS check works when using self-signed HTTPS transport directly.
	httpsPlugin, _ := transport.Get("https")
	hc, err := httpsPlugin.Dial(context.Background(), "127.0.0.1:19443", &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("direct https dial probe failed: %v", err)
	}
	_ = hc.Close()
}
