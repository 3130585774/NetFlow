package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
)

func openTestStore(t *testing.T, portStart, portEnd int) *Store {
	t.Helper()
	dbCfg := config.DefaultApp().Database
	if dsn := os.Getenv("NETFLOW_TEST_DSN"); dsn != "" {
		dbCfg.DSN = dsn
	}
	s, _, err := OpenDatabase(dbCfg, portStart, portEnd)
	if err != nil {
		t.Skipf("postgres is not available: %v", err)
	}
	return s
}

func testID(prefix string) string {
	return fmt.Sprintf("%s_%s", prefix, newToken()[:8])
}

func TestPostgresAuthTunnelAndTraffic(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 20000, 20002)
	defer s.Close()

	username := testID("admin")
	_, err := s.CreateUser(ctx, username, "secret", RoleAdmin, 1000, 1<<40, 0, time.Now().UTC().AddDate(20, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	login, err := s.Login(ctx, username, "secret")
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.UserByToken(ctx, login.Token)
	if err != nil {
		t.Fatal(err)
	}
	if user.Role != RoleAdmin {
		t.Fatalf("expected admin role, got %s", user.Role)
	}

	nodeID := testID("node")
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: nodeID, Addr: "127.0.0.1:19100", PublicDomain: "node.example.test", Token: "node-token", PortStart: 20000, PortEnd: 20002}); err != nil {
		t.Fatal(err)
	}
	tun, err := s.CreateTunnel(ctx, user, proto.CreateTunnelRequest{ClientID: "c1", NodeID: nodeID, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if tun.ExternalPort != 20000 {
		t.Fatalf("expected auto port 20000, got %d", tun.ExternalPort)
	}
	if tun.TunnelSecret == "" {
		t.Fatal("expected tunnel secret")
	}
	if tun.PublicHost != "node.example.test" {
		t.Fatalf("expected public domain, got %s", tun.PublicHost)
	}

	err = s.AddTraffic(ctx, []proto.TrafficReport{{TunnelID: tun.TunnelID, RxBytes: 10, TxBytes: 20, Minute: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	tunnels, err := s.ListTunnels(ctx, &user, "")
	if err != nil {
		t.Fatal(err)
	}
	var got *proto.TunnelInfo
	for i := range tunnels {
		if tunnels[i].TunnelID == tun.TunnelID {
			got = &tunnels[i]
			break
		}
	}
	if got == nil || got.RxBytes != 10 || got.TxBytes != 20 {
		t.Fatalf("unexpected traffic totals: %+v", tunnels)
	}
}

func TestCardRedeemFiltersRegionsAndEnablesTunnel(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 21000, 21002)
	defer s.Close()

	cnRegion := testID("cn")
	usRegion := testID("us")
	planID := testID("basic")
	cnNode := testID("cnnode")
	usNode := testID("usnode")
	username := testID("alice")
	if _, err := s.UpsertRegion(ctx, cnRegion, "China"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertRegion(ctx, usRegion, "US"); err != nil {
		t.Fatal(err)
	}
	plan, err := s.UpsertPlan(ctx, proto.PlanInfo{PlanID: planID, Name: "Basic CN", Days: 30, TunnelLimit: 1, MonthlyTrafficMax: 1024, DefaultRateLimit: 128, Regions: []string{cnRegion}})
	if err != nil {
		t.Fatal(err)
	}
	cards, err := s.GenerateCards(ctx, plan.PlanID, 1)
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.RegisterUser(ctx, username, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: cnNode, Addr: "127.0.0.1:19100", RegionID: cnRegion, Token: "t", PortStart: 21000, PortEnd: 21002}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: usNode, Addr: "127.0.0.1:19101", RegionID: usRegion, Token: "t", PortStart: 22000, PortEnd: 22002}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTunnel(ctx, user, proto.CreateTunnelRequest{ClientID: "c1", NodeID: cnNode, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"}); err == nil {
		t.Fatal("expected tunnel creation to require card entitlement")
	}
	ent, err := s.RedeemCard(ctx, user, cards[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if ent.PlanID != plan.PlanID || len(ent.Regions) != 1 || ent.Regions[0] != cnRegion {
		t.Fatalf("unexpected entitlement: %+v", ent)
	}
	user, err = s.UserByID(ctx, user.UserID)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := s.ListNodesForUser(ctx, &user)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].NodeID != cnNode {
		t.Fatalf("expected cn-only node list, got %+v", nodes)
	}
	if _, err := s.CreateTunnel(ctx, user, proto.CreateTunnelRequest{ClientID: "c1", NodeID: usNode, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"}); err == nil {
		t.Fatal("expected region restricted tunnel creation to fail")
	}
	if _, err := s.CreateTunnel(ctx, user, proto.CreateTunnelRequest{ClientID: "c1", NodeID: cnNode, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemCard(ctx, user, cards[0].Code); err == nil {
		t.Fatal("expected redeemed card to be single-use")
	}
}

func TestLegacyPasswordMigratesAndSessionsCanBeRevoked(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 23000, 23002)
	defer s.Close()

	username := testID("legacy")
	userID := testID("usr")
	_, err := s.ExecContext(ctx, `insert into users(user_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, created_at) values(?,?,?,?,?,?,?,?,?)`,
		userID, username, hashSecret("secret"), RoleCustomer, 1, 0, 0, encodeTime(time.Now().UTC().AddDate(0, 1, 0)), encodeTime(time.Now().UTC()))
	if err != nil {
		t.Fatal(err)
	}
	login, err := s.Login(ctx, username, "secret")
	if err != nil {
		t.Fatal(err)
	}
	var passwordHash string
	if err := s.QueryRowContext(ctx, `select password_hash from users where user_id = ?`, userID).Scan(&passwordHash); err != nil {
		t.Fatal(err)
	}
	if passwordHash == hashSecret("secret") {
		t.Fatal("expected legacy password hash to be upgraded")
	}
	if sessions, err := s.ListSessions(ctx, userID); err != nil || len(sessions) == 0 {
		t.Fatalf("expected active session, sessions=%+v err=%v", sessions, err)
	}
	if err := s.RevokeToken(ctx, login.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByToken(ctx, login.Token); err == nil {
		t.Fatal("expected revoked token to be rejected")
	}
}

func TestDisableUserAndNodeCloseActiveTunnels(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 24000, 24002)
	defer s.Close()

	admin, err := s.CreateUser(ctx, testID("admin"), "secret", RoleAdmin, 10, 0, 0, time.Now().UTC().AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	nodeID := testID("node")
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: nodeID, Addr: "127.0.0.1:19100", Token: "node-token", PortStart: 24000, PortEnd: 24002}); err != nil {
		t.Fatal(err)
	}
	if !s.NodeTokenValid(ctx, nodeID, "node-token") {
		t.Fatal("expected node token to validate")
	}
	tun, err := s.CreateTunnel(ctx, admin, proto.CreateTunnelRequest{ClientID: "c1", NodeID: nodeID, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseTunnel(ctx, tun.TunnelID); err != nil {
		t.Fatal(err)
	}
	if err := s.DisableNode(ctx, nodeID); err != nil {
		t.Fatal(err)
	}
	if s.NodeTokenValid(ctx, nodeID, "node-token") {
		t.Fatal("expected disabled node token to be rejected")
	}
}

func TestListNodesForCustomerOnlyReturnsOnlineNodes(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 24500, 24502)
	defer s.Close()

	region := testID("region")
	onlineNode := testID("online")
	offlineNode := testID("offline")
	user, err := s.CreateUser(ctx, testID("customer"), "secret", RoleCustomer, 3, 0, 0, NeverExpires())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertRegion(ctx, region, region); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertPlan(ctx, proto.PlanInfo{PlanID: testID("plan"), Name: "Online", Days: 30, TunnelLimit: 3, Regions: []string{region}}); err != nil {
		t.Fatal(err)
	}
	user.Regions = []string{region}
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: onlineNode, Addr: "127.0.0.1:19100", RegionID: region, Token: "t", PortStart: 24500, PortEnd: 24501}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{NodeID: offlineNode, Addr: "127.0.0.1:19101", RegionID: region, Token: "t", PortStart: 24502, PortEnd: 24502}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecContext(ctx, `update nodes set last_seen_at = ? where node_id = ?`, encodeTime(time.Now().UTC().Add(-time.Minute)), offlineNode); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.ListNodesForUser(ctx, &user)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].NodeID != onlineNode || nodes[0].Status != "online" {
		t.Fatalf("expected only online node, got %+v", nodes)
	}
	admin := user
	admin.Role = RoleAdmin
	nodes, err = s.ListNodesForUser(ctx, &admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) < 2 {
		t.Fatalf("expected admin to see offline nodes too, got %+v", nodes)
	}
}

func TestUserDefaultsUpdateAndDelete(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 25000, 25002)
	defer s.Close()

	user, err := s.RegisterUser(ctx, testID("customer"), "secret")
	if err != nil {
		t.Fatal(err)
	}
	if !user.ExpiresAt.Equal(NeverExpires()) {
		t.Fatalf("expected registered user to never expire, got %s", user.ExpiresAt)
	}
	updated, err := s.UpdateUser(ctx, user.UserID, proto.UpdateUserRequest{
		Username:          user.Username + "_renamed",
		TunnelLimit:       9,
		MonthlyTrafficMax: 2048,
		DefaultRateLimit:  128,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Username != user.Username+"_renamed" || updated.TunnelLimit != 9 || updated.MonthlyTrafficMax != 2048 || !updated.ExpiresAt.Equal(NeverExpires()) {
		t.Fatalf("unexpected updated user: %+v", updated)
	}
	if _, err := s.UpdateUser(ctx, user.UserID, proto.UpdateUserRequest{
		Username:          updated.Username,
		Password:          "new-secret",
		TunnelLimit:       updated.TunnelLimit,
		MonthlyTrafficMax: updated.MonthlyTrafficMax,
		DefaultRateLimit:  updated.DefaultRateLimit,
		Disabled:          true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, updated.Username, "new-secret"); err == nil {
		t.Fatal("expected disabled user login to fail")
	}
	if _, err := s.UpdateUser(ctx, user.UserID, proto.UpdateUserRequest{
		Username:          updated.Username,
		TunnelLimit:       updated.TunnelLimit,
		MonthlyTrafficMax: updated.MonthlyTrafficMax,
		DefaultRateLimit:  updated.DefaultRateLimit,
		Disabled:          false,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, updated.Username, "new-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, user.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByIDAllowDisabled(ctx, user.UserID); err == nil {
		t.Fatal("expected deleted user to be gone")
	}
}

func TestExtractHost(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:19100":        "127.0.0.1",
		"node.example.com:19100": "node.example.com",
		"node.example.com":       "node.example.com",
		"[::1]:19100":            "::1",
	}
	for in, want := range cases {
		if got := extractHost(in); got != want {
			t.Fatalf("extractHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEncodeTimeMonotonicSubSecond(t *testing.T) {
	// Whole-second timestamp must sort strictly before sub-second timestamp in the same second.
	whole := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	half := time.Date(2026, 6, 1, 12, 0, 0, 500_000_000, time.UTC)
	if !(encodeTime(whole) < encodeTime(half)) {
		t.Fatalf("expected %q < %q", encodeTime(whole), encodeTime(half))
	}
	if !parseTime(encodeTime(half)).Equal(half) {
		t.Fatalf("round-trip failed for %v", half)
	}
}

func TestSchemaMigrationsAndTimestamptzSweep(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 26500, 26510)
	defer s.Close()

	ver, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ver != len(schemaMigrations) {
		t.Fatalf("expected schema version %d, got %d", len(schemaMigrations), ver)
	}

	// Verify key timestamp columns are native PostgreSQL timestamp with time zone.
	for _, tc := range [][2]string{
		{"users", "expires_at"},
		{"users", "disabled_at"},
		{"nodes", "last_seen_at"},
		{"tunnels", "expires_at"},
		{"orders", "expires_at"},
		{"api_tokens", "revoked_at"},
	} {
		var dtype string
		err := s.QueryRowContext(ctx, `select data_type from information_schema.columns where table_schema = current_schema() and table_name = ? and column_name = ?`, tc[0], tc[1]).Scan(&dtype)
		if err != nil {
			t.Fatalf("inspect %s.%s: %v", tc[0], tc[1], err)
		}
		if dtype != "timestamp with time zone" {
			t.Fatalf("expected %s.%s to be timestamp with time zone, got %q", tc[0], tc[1], dtype)
		}
	}

	// Sub-second SweepExpired precision check: order expiring at whole second T
	// must expire when Swept at T+500ms.
	user, err := s.CreateUser(ctx, testID("sweep"), "secret", RoleCustomer, 3, 0, 0, NeverExpires())
	if err != nil {
		t.Fatal(err)
	}
	ord, err := s.CreateOrder(ctx, user, proto.CreateOrderRequest{PlanID: "trial", Provider: "mock"}, "http://127.0.0.1:18000", 30)
	if err != nil {
		t.Fatal(err)
	}
	pastWholeSec := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Second)
	if _, err := s.ExecContext(ctx, `update orders set expires_at = ? where order_id = ?`, pastWholeSec, ord.OrderID); err != nil {
		t.Fatal(err)
	}
	expOrders, _, _, err := s.SweepExpired(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if expOrders < 1 {
		t.Fatalf("expected at least 1 expired order, got %d", expOrders)
	}
}

func TestPortReuseTenantIsolationACLAndPaymentWebhook(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, 26000, 26001)
	defer s.Close()

	tenantA := testID("tenA")
	tenantB := testID("tenB")
	region := testID("reg")
	planID := testID("paid")
	nodeA := testID("nodeA")

	if _, err := s.UpsertTenant(ctx, tenantA, "Tenant A", "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTenant(ctx, tenantB, "Tenant B", "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertRegion(ctx, region, "Region"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertPlan(ctx, proto.PlanInfo{
		PlanID:            planID,
		Name:              "Pro",
		Days:              30,
		TunnelLimit:       2,
		MonthlyTrafficMax: 1024 * 1024,
		PriceCents:        1990,
		Currency:          "CNY",
		Regions:           []string{region},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertNode(ctx, proto.RegisterNodeRequest{
		NodeID:       nodeA,
		Addr:         "127.0.0.1:19100",
		RegionID:     region,
		TenantID:     tenantA,
		Token:        "tok",
		Transport:    "quic",
		PortStart:    26000,
		PortEnd:      26000,
		Capabilities: []string{"tcp", "udp", "quic"},
	}); err != nil {
		t.Fatal(err)
	}

	userA, err := s.CreateUserWithTenant(ctx, tenantA, testID("userA"), "secret", RoleCustomer, 0, 0, 0, NeverExpires())
	if err != nil {
		t.Fatal(err)
	}
	userB, err := s.CreateUserWithTenant(ctx, tenantB, testID("userB"), "secret", RoleCustomer, 0, 0, 0, NeverExpires())
	if err != nil {
		t.Fatal(err)
	}

	// Order + idempotent payment webhook grants plan entitlement.
	ord, err := s.CreateOrder(ctx, userA, proto.CreateOrderRequest{PlanID: planID, Provider: "stripe"}, "http://127.0.0.1:18000", 30)
	if err != nil {
		t.Fatal(err)
	}
	evt := proto.PaymentWebhookEvent{EventID: testID("evt"), EventType: "payment.succeeded", OrderID: ord.OrderID, ProviderTradeNo: "ch_123", AmountCents: 1990}
	paidOrd, dup, err := s.ApplyPaymentWebhook(ctx, "stripe", evt)
	if err != nil || dup || paidOrd.Status != "paid" {
		t.Fatalf("unexpected webhook result: ord=%+v dup=%v err=%v", paidOrd, dup, err)
	}
	_, dup, err = s.ApplyPaymentWebhook(ctx, "stripe", evt)
	if err != nil || !dup {
		t.Fatalf("expected duplicate webhook to be idempotent: dup=%v err=%v", dup, err)
	}

	userA, err = s.UserByID(ctx, userA.UserID)
	if err != nil || userA.PlanID != planID {
		t.Fatalf("expected userA to have active plan %s, got %+v err=%v", planID, userA, err)
	}

	// Tenant B cannot see Tenant A's dedicated node.
	userB.Regions = []string{region}
	userB.PlanID = planID
	nodesB, err := s.ListNodesForUser(ctx, &userB)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodesB {
		if n.NodeID == nodeA {
			t.Fatalf("tenant B should not see tenant A dedicated node %s", nodeA)
		}
	}

	// ACL target rule blocks port 22.
	if _, err := s.CreateACLRule(ctx, userA, proto.ACLRuleInfo{Action: "deny", TargetPattern: "*:22", Protocol: "tcp", Priority: 10, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTunnel(ctx, userA, proto.CreateTunnelRequest{ClientID: "c1", NodeID: nodeA, Protocol: "tcp", TargetAddr: "127.0.0.1:22"}); err == nil {
		t.Fatal("expected ACL target rule to reject port 22")
	}

	// Create tunnel on single-port pool, close it, then reuse the same port!
	t1, err := s.CreateTunnel(ctx, userA, proto.CreateTunnelRequest{ClientID: "c1", NodeID: nodeA, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if t1.PublicHost != "127.0.0.1" {
		t.Fatalf("expected PublicHost without port, got %q", t1.PublicHost)
	}
	if err := s.CloseTunnelForUser(ctx, userA, t1.TunnelID); err != nil {
		t.Fatal(err)
	}
	t2, err := s.CreateTunnel(ctx, userA, proto.CreateTunnelRequest{ClientID: "c1", NodeID: nodeA, Protocol: "tcp", TargetAddr: "127.0.0.1:8081"})
	if err != nil {
		t.Fatalf("expected port reuse after tunnel close, got %v", err)
	}
	if t2.ExternalPort != t1.ExternalPort {
		t.Fatalf("expected reused port %d, got %d", t1.ExternalPort, t2.ExternalPort)
	}
}
