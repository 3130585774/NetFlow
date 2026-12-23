package main

import (
	"bufio"
	"context"
	"net"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

type nopLogger struct{}

func (nopLogger) Printf(string, ...any) {}

func TestBrokerMutualAuthAndRevoke(t *testing.T) {
	m := metrics.NewNode()
	broker := newClientBroker(m)
	broker.allow(proto.TunnelInfo{TunnelID: "tun-1", TenantID: "t-a", TunnelSecret: "sec-1"})

	c1, c2 := net.Pipe()
	defer c1.Close()
	go acceptClientTunnel(nopLogger{}, "node-1", broker, m, c2)

	if _, err := tunnelproto.ClientHandshake(c1, "tun-1", "t-a", "node-1", "sec-1"); err != nil {
		t.Fatalf("expected valid mutual auth, got %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	gotConn, err := broker.take(ctx, "tun-1")
	if err != nil {
		t.Fatalf("expected registered conn, got %v", err)
	}
	_ = gotConn.Close()

	broker.revoke("tun-1")
	if _, ok := broker.lookup("tun-1"); ok {
		t.Fatal("expected revoked tunnel removed from broker")
	}
}

func TestBrokerTakeAndStartRetriesDeadStandby(t *testing.T) {
	m := metrics.NewNode()
	broker := newClientBroker(m)

	// Queue a dead closed connection followed by a healthy connection.
	dead1, dead2 := net.Pipe()
	_ = dead1.Close()
	_ = dead2.Close()
	broker.register("tun-1", dead2)

	liveClient, liveNode := net.Pipe()
	defer liveClient.Close()
	defer liveNode.Close()
	broker.register("tun-1", liveNode)

	cmdCh := make(chan string, 1)
	go func() {
		cmd, _ := tunnelproto.ReadCommand(bufio.NewReader(liveClient))
		cmdCh <- cmd
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := broker.takeAndStart(ctx, "tun-1", tunnelproto.CmdStartTCP)
	if err != nil {
		t.Fatalf("expected retry to pick healthy standby conn, got %v", err)
	}
	if conn != liveNode {
		t.Fatal("expected liveNode connection")
	}
	if cmd := <-cmdCh; cmd != tunnelproto.CmdStartTCP {
		t.Fatalf("expected %s, got %q", tunnelproto.CmdStartTCP, cmd)
	}
}

func TestReconcileStopsClosedTunnelsAndUpdatesACL(t *testing.T) {
	m := metrics.NewNode()
	broker := newClientBroker(m)
	runner := newTunnelRunner(nopLogger{}, "node-1", broker, m)

	stopped := make(chan struct{})
	_, cancel := context.WithCancel(context.Background())
	rt := newRunningTunnel(proto.TunnelInfo{TunnelID: "tun-old", TenantID: "default", TunnelSecret: "s", RateLimitBPS: 1000}, func() {
		cancel()
		close(stopped)
	})
	runner.started["tun-old"] = rt
	broker.allow(proto.TunnelInfo{TunnelID: "tun-old", TenantID: "default", TunnelSecret: "s"})

	// Dynamic update compiles new ACL and updates limiter rate without stopping tunnel.
	rt.update(proto.TunnelInfo{
		TunnelID:     "tun-old",
		RateLimitBPS: 4096,
		ACLRules:     []proto.ACLRuleInfo{{RuleID: "r1", Action: "deny", CIDR: "10.0.0.0/8", Protocol: "tcp", Priority: 1, Enabled: true}},
	})
	if rt.limiter.Rate() != 4096 {
		t.Fatalf("expected updated rate 4096, got %d", rt.limiter.Rate())
	}
	if rt.allowsRemote("10.1.2.3:5555", "tcp") {
		t.Fatal("expected compiled ACL to deny 10.1.2.3")
	}

	runner.reconcileTunnels(context.Background(), nil)

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("expected removed tunnel cancel function to be called")
	}
	if _, ok := broker.lookup("tun-old"); ok {
		t.Fatal("expected revoked secret after tunnel removal")
	}
}

func TestDeriveAdvertiseAddr(t *testing.T) {
	if got := deriveAdvertiseAddr("10.0.0.5:19100", ":19443"); got != "10.0.0.5:19443" {
		t.Fatalf("got %q, want 10.0.0.5:19443", got)
	}
}
