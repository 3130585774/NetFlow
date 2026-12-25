package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/3130585774/netflow/pkg/acl"
	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/ratelimit"
	"github.com/3130585774/netflow/pkg/relay"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

type runningTunnel struct {
	mu      sync.RWMutex
	info    proto.TunnelInfo
	aclSet  atomic.Pointer[acl.CompiledSet]
	limiter *ratelimit.Limiter
	cancel  context.CancelFunc
}

func newRunningTunnel(t proto.TunnelInfo, cancel context.CancelFunc) *runningTunnel {
	rt := &runningTunnel{
		info:    t,
		limiter: ratelimit.New(t.RateLimitBPS),
		cancel:  cancel,
	}
	rt.aclSet.Store(acl.Compile(t.ACLRules))
	return rt
}

func (rt *runningTunnel) snapshot() proto.TunnelInfo {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.info
}

// update hot-reloads tunnel ACLs and shared token-bucket rate limit in place
// without interrupting active connections.
func (rt *runningTunnel) update(t proto.TunnelInfo) {
	rt.mu.Lock()
	rt.info = t
	rt.mu.Unlock()
	rt.aclSet.Store(acl.Compile(t.ACLRules))
	rt.limiter.SetRate(t.RateLimitBPS)
}

func (rt *runningTunnel) allowsRemote(remoteAddr, protocol string) bool {
	return rt.aclSet.Load().AllowsRemote(remoteAddr, protocol)
}

func (rt *runningTunnel) allowsAddr(ip netip.Addr, protocol string) bool {
	return rt.aclSet.Load().AllowsAddr(ip, protocol)
}

type tunnelRunner struct {
	log          interface{ Printf(string, ...any) }
	center       string
	nodeID       string
	token        string
	httpClient   *http.Client
	sseClient    *http.Client
	broker       *clientBroker
	metrics      *metrics.NodeMetrics
	started      map[string]*runningTunnel
	stats        *trafficStats
	totalActive  atomic.Int64
	sseConnected atomic.Bool
	syncCh       chan struct{}
	mu           sync.Mutex
}

func newTunnelRunner(log interface{ Printf(string, ...any) }, nodeID string, broker *clientBroker, m *metrics.NodeMetrics) *tunnelRunner {
	return &tunnelRunner{
		log:    log,
		nodeID: nodeID,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        16,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     60 * time.Second,
			},
		},
		sseClient: &http.Client{
			Timeout: 0, // Long-lived SSE stream; lifecycle bounded by request context.
			Transport: &http.Transport{
				DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
			},
		},
		broker:  broker,
		metrics: m,
		started: map[string]*runningTunnel{},
		stats:   newTrafficStats(),
		syncCh:  make(chan struct{}, 1),
	}
}

func (r *tunnelRunner) TotalActiveConnections() int {
	return int(r.totalActive.Load())
}

func (r *tunnelRunner) triggerSync() {
	select {
	case r.syncCh <- struct{}{}:
	default:
	}
}

func (r *tunnelRunner) Run(ctx context.Context, center, nodeID, token string) {
	r.center = center
	r.nodeID = nodeID
	r.token = token
	r.syncTunnels(ctx, center, nodeID)

	go r.watchEvents(ctx, center, nodeID)

	tk := time.NewTicker(3 * time.Second)
	reportTk := time.NewTicker(time.Minute)
	defer tk.Stop()
	defer reportTk.Stop()
	var sseTicks int
	for {
		select {
		case <-ctx.Done():
			r.stopAll()
			// Graceful drain: flush any buffered traffic counts before exiting.
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			r.reportTraffic(flushCtx)
			cancel()
			return
		case <-r.syncCh:
			sseTicks = 0
			r.syncTunnels(ctx, center, nodeID)
		case <-tk.C:
			// While SSE push stream is connected, drop full-list reconciliation to every 30s;
			// automatically fall back to 3s polling if SSE is disconnected.
			if r.sseConnected.Load() {
				sseTicks++
				if sseTicks < 10 {
					continue
				}
				sseTicks = 0
			}
			r.syncTunnels(ctx, center, nodeID)
		case <-reportTk.C:
			r.reportTraffic(ctx)
		}
	}
}

func (r *tunnelRunner) watchEvents(ctx context.Context, center, nodeID string) {
	if center == "" || nodeID == "" {
		return
	}
	backoff := 500 * time.Millisecond
	for ctx.Err() == nil {
		connected := r.consumeEventStream(ctx, center, nodeID)
		r.sseConnected.Store(false)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = 500 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
}

func (r *tunnelRunner) consumeEventStream(ctx context.Context, center, nodeID string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/nodes/%s/events", center, nodeID), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := r.sseClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}

	r.sseConnected.Store(true)
	// Reconcile immediately after (re)subscribing so no changes during disconnect are missed.
	r.triggerSync()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			r.triggerSync()
		}
	}
	return true
}

func (r *tunnelRunner) syncTunnels(ctx context.Context, center, nodeID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/nodes/%s/tunnels", center, nodeID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.httpClient.Do(req)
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
	r.reconcileTunnels(ctx, tunnels)
}

func (r *tunnelRunner) reconcileTunnels(ctx context.Context, tunnels []proto.TunnelInfo) {
	seen := make(map[string]struct{}, len(tunnels))
	for _, t := range tunnels {
		seen[t.TunnelID] = struct{}{}
		r.broker.allow(t)
		r.ensureStarted(ctx, t)
	}

	var toStop []string
	var cancels []context.CancelFunc
	r.mu.Lock()
	for id, rt := range r.started {
		if _, ok := seen[id]; !ok {
			toStop = append(toStop, id)
			cancels = append(cancels, rt.cancel)
			delete(r.started, id)
		}
	}
	activeCount := len(r.started)
	r.mu.Unlock()

	for i, id := range toStop {
		r.log.Printf("stopping removed/closed tunnel %s", id)
		cancels[i]()
		r.broker.revoke(id)
	}
	if r.metrics != nil {
		r.metrics.SetActiveTunnels(activeCount)
	}
}

func (r *tunnelRunner) stopAll() {
	r.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(r.started))
	ids := make([]string, 0, len(r.started))
	for id, rt := range r.started {
		ids = append(ids, id)
		cancels = append(cancels, rt.cancel)
		delete(r.started, id)
	}
	r.mu.Unlock()
	for i, id := range ids {
		cancels[i]()
		r.broker.revoke(id)
	}
	if r.metrics != nil {
		r.metrics.SetActiveTunnels(0)
	}
}

func (r *tunnelRunner) ensureStarted(ctx context.Context, t proto.TunnelInfo) {
	r.mu.Lock()
	if existing, ok := r.started[t.TunnelID]; ok {
		existing.update(t)
		r.mu.Unlock()
		return
	}
	tCtx, cancel := context.WithCancel(ctx)
	rt := newRunningTunnel(t, cancel)
	r.started[t.TunnelID] = rt
	activeCount := len(r.started)
	r.mu.Unlock()

	if r.metrics != nil {
		r.metrics.SetActiveTunnels(activeCount)
	}
	listenAddr := fmt.Sprintf(":%d", t.ExternalPort)
	r.log.Printf("starting public %s tunnel %s: %s -> client target %s", t.Protocol, t.TunnelID, listenAddr, t.TargetAddr)
	go func() {
		var err error
		switch strings.ToLower(t.Protocol) {
		case "udp":
			err = r.servePublicUDP(tCtx, rt, listenAddr)
		default:
			err = r.servePublicTCP(tCtx, rt, listenAddr)
		}
		if err != nil && tCtx.Err() == nil {
			r.log.Printf("tunnel %s stopped: %v", t.TunnelID, err)
			r.mu.Lock()
			if cur, ok := r.started[t.TunnelID]; ok && cur == rt {
				delete(r.started, t.TunnelID)
				if r.metrics != nil {
					r.metrics.SetActiveTunnels(len(r.started))
				}
			}
			r.mu.Unlock()
		}
	}()
}

func (r *tunnelRunner) servePublicTCP(ctx context.Context, rt *runningTunnel, listenAddr string) error {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		publicConn, err := ln.Accept()
		if err != nil {
			return err
		}
		relay.TuneConn(publicConn)
		go r.handlePublicConn(ctx, rt, publicConn)
	}
}

func (r *tunnelRunner) handlePublicConn(ctx context.Context, rt *runningTunnel, publicConn net.Conn) {
	defer publicConn.Close()
	t := rt.snapshot()
	if !rt.allowsRemote(publicConn.RemoteAddr().String(), "tcp") {
		if r.metrics != nil {
			r.metrics.IncACLDenied(t.TunnelID, "tcp")
		}
		r.log.Printf("tunnel %s denied tcp peer %s by ACL", t.TunnelID, publicConn.RemoteAddr())
		return
	}

	clientConn, err := r.broker.takeAndStart(ctx, t.TunnelID, tunnelproto.CmdStartTCP)
	if err != nil {
		r.log.Printf("tunnel %s rejected public connection: %v", t.TunnelID, err)
		return
	}
	defer clientConn.Close()

	r.trackConnStart(t.TunnelID, "tcp")
	defer r.trackConnEnd(t.TunnelID, "tcp")

	res := relay.PipeBidirectional(ctx, publicConn, clientConn, nil, rt.limiter)
	r.recordTraffic(t.TunnelID, res.AtoB, res.BtoA)
}

func (r *tunnelRunner) trackConnStart(tunnelID, protocol string) {
	r.totalActive.Add(1)
	r.stats.deltaActive(tunnelID, 1)
	if r.metrics != nil {
		r.metrics.IncActiveConn(tunnelID, protocol)
	}
}

func (r *tunnelRunner) trackConnEnd(tunnelID, protocol string) {
	r.totalActive.Add(-1)
	r.stats.deltaActive(tunnelID, -1)
	if r.metrics != nil {
		r.metrics.DecActiveConn(tunnelID, protocol)
	}
}

func (r *tunnelRunner) recordTraffic(tunnelID string, rx, tx int64) {
	if rx == 0 && tx == 0 {
		return
	}
	r.stats.add(tunnelID, rx, tx)
	if r.metrics != nil {
		r.metrics.AddTraffic(tunnelID, rx, tx)
	}
}

type trafficStats struct {
	mu     sync.Mutex
	m      map[string]proto.TrafficReport
	active map[string]int
}

func newTrafficStats() *trafficStats {
	return &trafficStats{
		m:      map[string]proto.TrafficReport{},
		active: map[string]int{},
	}
}

func (s *trafficStats) deltaActive(tunnelID string, delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[tunnelID] += delta
	if s.active[tunnelID] < 0 {
		s.active[tunnelID] = 0
	}
}

func (s *trafficStats) add(tunnelID string, rx, tx int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.m[tunnelID]
	r.TunnelID = tunnelID
	r.RxBytes += rx
	r.TxBytes += tx
	r.ActiveConnections = s.active[tunnelID]
	s.m[tunnelID] = r
}

func (s *trafficStats) drain() []proto.TrafficReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]proto.TrafficReport, 0, len(s.m))
	now := time.Now().UTC().Truncate(time.Minute)
	for id, r := range s.m {
		r.Minute = now
		r.ActiveConnections = s.active[id]
		out = append(out, r)
	}
	s.m = map[string]proto.TrafficReport{}
	return out
}

func (r *tunnelRunner) reportTraffic(ctx context.Context) {
	reports := r.stats.drain()
	if len(reports) == 0 || r.center == "" {
		return
	}
	body, _ := json.Marshal(reports)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/api/nodes/%s/traffic", r.center, r.nodeID), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.httpClient.Do(req)
	if err != nil {
		r.log.Printf("traffic report failed: %v", err)
		return
	}
	_ = resp.Body.Close()
}
