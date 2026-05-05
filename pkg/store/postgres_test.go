package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
)

func openTestStore(t *testing.T, portStart, portEnd int) *Store {
	t.Helper()
	s, _, err := OpenDatabase(config.DefaultApp().Database, portStart, portEnd)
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
