package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/nodeagent"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/transport"
	tcpt "github.com/3130585774/netflow/pkg/transport/tcp"
)

func main() {
	log := logx.New("[node]")
	center := flag.String("center", "http://127.0.0.1:18000", "center api")
	nodeID := flag.String("node-id", "node-1", "node id")
	nodeAddr := flag.String("node-addr", "127.0.0.1", "node addr")
	token := flag.String("token", "change-me", "admin token")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	agent := &nodeagent.Agent{CenterURL: *center, NodeID: *nodeID, NodeAddr: *nodeAddr, Token: *token, Interval: 10 * time.Second}
	go func() {
		for {
			err := agent.Run(ctx)
			if err == nil || ctx.Err() != nil {
				return
			}
			log.Printf("register failed: %v; retry in 3s", err)
			time.Sleep(3 * time.Second)
		}
	}()

	runner := newTunnelRunner(log, tcpt.New())
	runner.Run(ctx, *center, *nodeID)
}

type tunnelRunner struct {
	log     interface{ Printf(string, ...any) }
	tr      transport.Transport
	started map[string]context.CancelFunc
	mu      sync.Mutex
}

func newTunnelRunner(log interface{ Printf(string, ...any) }, tr transport.Transport) *tunnelRunner {
	return &tunnelRunner{log: log, tr: tr, started: map[string]context.CancelFunc{}}
}

func (r *tunnelRunner) Run(ctx context.Context, center, nodeID string) {
	tk := time.NewTicker(3 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			r.syncTunnels(ctx, center, nodeID)
		}
	}
}

func (r *tunnelRunner) syncTunnels(ctx context.Context, center, nodeID string) {
	resp, err := http.Get(fmt.Sprintf("%s/v1/tunnels?node_id=%s", center, nodeID))
	if err != nil {
		r.log.Printf("fetch tunnels failed: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		r.log.Printf("fetch tunnels bad status: %d", resp.StatusCode)
		return
	}
	var tunnels []proto.TunnelInfo
	if err := json.NewDecoder(resp.Body).Decode(&tunnels); err != nil {
		return
	}
	for _, t := range tunnels {
		r.ensureStarted(ctx, t)
	}
}

func (r *tunnelRunner) ensureStarted(ctx context.Context, t proto.TunnelInfo) {
	r.mu.Lock()
	if _, ok := r.started[t.TunnelID]; ok {
		r.mu.Unlock()
		return
	}
	tCtx, cancel := context.WithCancel(ctx)
	r.started[t.TunnelID] = cancel
	r.mu.Unlock()

	listenAddr := fmt.Sprintf(":%d", t.ExternalPort)
	r.log.Printf("starting tunnel %s: %s -> %s", t.TunnelID, listenAddr, t.TargetAddr)
	go func() {
		if err := r.tr.Serve(tCtx, transport.ForwardRequest{ListenAddr: listenAddr, TargetAddr: t.TargetAddr}); err != nil && tCtx.Err() == nil {
			r.log.Printf("tunnel %s stopped: %v", t.TunnelID, err)
		}
	}()
}
