package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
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

func TestRunnerReceivesInstantSSESync(t *testing.T) {
	var mu sync.Mutex
	tunnels := []proto.TunnelInfo{}
	pushCh := make(chan string, 4)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/nodes/node-1/tunnels", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		snap := append([]proto.TunnelInfo(nil), tunnels...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(snap)
	})
	mux.HandleFunc("/api/nodes/node-1/events", func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, ": connected\n\n")
		flusher.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-pushCh:
				_, _ = fmt.Fprintf(w, "event: sync\ndata: %s\n\n", msg)
				flusher.Flush()
			}
		}
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Find a free ephemeral port for the test tunnel.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback tcp listen unavailable: %v", err)
	}
	freePort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	m := metrics.NewNode()
	broker := newClientBroker(m)
	runner := newTunnelRunner(nopLogger{}, "node-1", broker, m)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Run(ctx, srv.URL, "node-1", "tok")

	// Wait for SSE connection to establish.
	deadline := time.Now().Add(2 * time.Second)
	for !runner.sseConnected.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !runner.sseConnected.Load() {
		t.Fatal("expected runner to connect to SSE stream")
	}

	// Publish a new tunnel and trigger SSE push; runner should start it well under 500ms
	// (much faster than the 3s fallback polling interval).
	mu.Lock()
	tunnels = []proto.TunnelInfo{{
		TunnelID:     "tun-sse-1",
		TenantID:     "default",
		NodeID:       "node-1",
		Protocol:     "tcp",
		TargetAddr:   "127.0.0.1:8080",
		ExternalPort: freePort,
		TunnelSecret: "sec-sse",
	}}
	mu.Unlock()

	start := time.Now()
	pushCh <- `{"node_id":"node-1","reason":"tunnel.create"}`

	for time.Since(start) < time.Second {
		if _, ok := broker.lookup("tun-sse-1"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := broker.lookup("tun-sse-1"); !ok {
		t.Fatal("expected SSE push to trigger tunnel sync within 1s")
	}
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("SSE sync took too long: %s", elapsed)
	}
}
