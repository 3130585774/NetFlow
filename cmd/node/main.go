package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/nodeagent"
	"github.com/3130585774/netflow/pkg/proto"
)

func main() {
	log := logx.New("[node]")
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()
	cfg, err := config.LoadApp(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if err := cfg.ValidateProductionSecrets(); err != nil {
		log.Fatal(err)
	}
	node := cfg.Node

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	agent := &nodeagent.Agent{CenterURL: node.Center, NodeID: node.NodeID, NodeAddr: node.NodeAddr, PublicDomain: node.PublicDomain, RegionID: node.Region, Token: node.Token, PortStart: node.PortStart, PortEnd: node.PortEnd, Interval: 10 * time.Second}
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

	broker := newClientBroker()
	go serveClientTunnels(ctx, log, node.TunnelListen, broker)

	runner := newTunnelRunner(log, broker)
	runner.Run(ctx, node.Center, node.NodeID, node.Token)
}

type tunnelHello struct {
	TunnelID string `json:"tunnel_id"`
	Secret   string `json:"secret"`
}

type clientBroker struct {
	mu      sync.Mutex
	conns   map[string]chan net.Conn
	secrets map[string]string
}

func newClientBroker() *clientBroker {
	return &clientBroker{conns: map[string]chan net.Conn{}, secrets: map[string]string{}}
}

func (b *clientBroker) allow(t proto.TunnelInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.secrets[t.TunnelID] = t.TunnelSecret
}

func (b *clientBroker) valid(tunnelID, secret string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	want := b.secrets[tunnelID]
	return want != "" && secret == want
}

func (b *clientBroker) register(tunnelID string, conn net.Conn) {
	ch := b.channel(tunnelID)
	select {
	case ch <- conn:
	default:
		_ = conn.Close()
	}
}

func (b *clientBroker) take(ctx context.Context, tunnelID string) (net.Conn, error) {
	ch := b.channel(tunnelID)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case conn := <-ch:
		return conn, nil
	case <-timer.C:
		return nil, fmt.Errorf("no client connection available for tunnel %s", tunnelID)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *clientBroker) channel(tunnelID string) chan net.Conn {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch, ok := b.conns[tunnelID]
	if !ok {
		ch = make(chan net.Conn, 128)
		b.conns[tunnelID] = ch
	}
	return ch
}

func serveClientTunnels(ctx context.Context, log interface{ Printf(string, ...any) }, listenAddr string, broker *clientBroker) {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		log.Printf("client tunnel listen failed: %v", err)
		return
	}
	defer ln.Close()
	log.Printf("client tunnel listening on %s", listenAddr)
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("accept client tunnel failed: %v", err)
			continue
		}
		go acceptClientTunnel(log, broker, conn)
	}
}

func acceptClientTunnel(log interface{ Printf(string, ...any) }, broker *clientBroker, conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	var hello tunnelHello
	if err := json.Unmarshal(line, &hello); err != nil || hello.TunnelID == "" || !broker.valid(hello.TunnelID, hello.Secret) {
		_ = conn.Close()
		return
	}
	log.Printf("client connection ready for tunnel %s", hello.TunnelID)
	broker.register(hello.TunnelID, conn)
}

type tunnelRunner struct {
	log     interface{ Printf(string, ...any) }
	center  string
	nodeID  string
	token   string
	broker  *clientBroker
	started map[string]context.CancelFunc
	stats   *trafficStats
	mu      sync.Mutex
}

func newTunnelRunner(log interface{ Printf(string, ...any) }, broker *clientBroker) *tunnelRunner {
	return &tunnelRunner{log: log, broker: broker, started: map[string]context.CancelFunc{}, stats: newTrafficStats()}
}

func (r *tunnelRunner) Run(ctx context.Context, center, nodeID, token string) {
	r.center = center
	r.nodeID = nodeID
	r.token = token
	tk := time.NewTicker(3 * time.Second)
	reportTk := time.NewTicker(time.Minute)
	defer tk.Stop()
	defer reportTk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			r.syncTunnels(ctx, center, nodeID)
		case <-reportTk.C:
			r.reportTraffic(ctx)
		}
	}
}

func (r *tunnelRunner) syncTunnels(ctx context.Context, center, nodeID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/nodes/%s/tunnels", center, nodeID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := http.DefaultClient.Do(req)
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
		r.broker.allow(t)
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
	r.log.Printf("starting public %s tunnel %s: %s -> client target %s", t.Protocol, t.TunnelID, listenAddr, t.TargetAddr)
	go func() {
		var err error
		switch strings.ToLower(t.Protocol) {
		case "udp":
			err = r.servePublicUDP(tCtx, t, listenAddr)
		default:
			err = r.servePublicTCP(tCtx, t, listenAddr)
		}
		if err != nil && tCtx.Err() == nil {
			r.log.Printf("tunnel %s stopped: %v", t.TunnelID, err)
		}
	}()
}

func (r *tunnelRunner) servePublicTCP(ctx context.Context, t proto.TunnelInfo, listenAddr string) error {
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
		go r.handlePublicConn(ctx, t, publicConn)
	}
}

func (r *tunnelRunner) servePublicUDP(ctx context.Context, t proto.TunnelInfo, listenAddr string) error {
	addr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	buf := make([]byte, 64*1024)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		data := append([]byte(nil), buf[:n]...)
		go r.handlePublicPacket(ctx, t, conn, remote, data)
	}
}

func (r *tunnelRunner) handlePublicConn(ctx context.Context, t proto.TunnelInfo, publicConn net.Conn) {
	defer publicConn.Close()
	clientConn, err := r.broker.take(ctx, t.TunnelID)
	if err != nil {
		r.log.Printf("tunnel %s rejected public connection: %v", t.TunnelID, err)
		return
	}
	defer clientConn.Close()
	if _, err := clientConn.Write([]byte("START\n")); err != nil {
		r.log.Printf("tunnel %s failed to start client connection: %v", t.TunnelID, err)
		return
	}
	pipe(publicConn, clientConn, t, r.stats)
}

func (r *tunnelRunner) handlePublicPacket(ctx context.Context, t proto.TunnelInfo, publicConn *net.UDPConn, remote *net.UDPAddr, data []byte) {
	clientConn, err := r.broker.take(ctx, t.TunnelID)
	if err != nil {
		r.log.Printf("udp tunnel %s dropped packet: %v", t.TunnelID, err)
		return
	}
	defer clientConn.Close()
	if _, err := clientConn.Write([]byte("START_UDP\n")); err != nil {
		return
	}
	if err := writeFrame(clientConn, data); err != nil {
		return
	}
	resp, err := readFrame(clientConn)
	if err == nil && len(resp) > 0 {
		_, _ = publicConn.WriteToUDP(resp, remote)
	}
	r.stats.add(t.TunnelID, int64(len(data)), int64(len(resp)))
}

func writeFrame(w io.Writer, data []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(r, buf)
	return buf, err
}

func pipe(publicConn, clientConn net.Conn, t proto.TunnelInfo, stats *trafficStats) {
	done := make(chan struct{}, 2)
	go func() {
		n, _ := copyLimited(publicConn, clientConn, t.RateLimitBPS)
		stats.add(t.TunnelID, 0, n)
		done <- struct{}{}
	}()
	go func() {
		n, _ := copyLimited(clientConn, publicConn, t.RateLimitBPS)
		stats.add(t.TunnelID, n, 0)
		done <- struct{}{}
	}()
	<-done
}

func copyLimited(dst io.Writer, src io.Reader, bytesPerSecond int64) (int64, error) {
	if bytesPerSecond <= 0 {
		return io.Copy(dst, src)
	}
	buf := make([]byte, 32*1024)
	var written int64
	windowStart := time.Now()
	var windowBytes int64
	for {
		nr, er := src.Read(buf)
		if nr > 0 {
			for windowBytes+int64(nr) > bytesPerSecond {
				sleep := time.Second - time.Since(windowStart)
				if sleep > 0 {
					time.Sleep(sleep)
				}
				windowStart = time.Now()
				windowBytes = 0
			}
			nw, ew := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
				windowBytes += int64(nw)
			}
			if ew != nil {
				return written, ew
			}
			if nw != nr {
				return written, io.ErrShortWrite
			}
		}
		if er != nil {
			if er == io.EOF {
				return written, nil
			}
			return written, er
		}
	}
}

type trafficStats struct {
	mu sync.Mutex
	m  map[string]proto.TrafficReport
}

func newTrafficStats() *trafficStats { return &trafficStats{m: map[string]proto.TrafficReport{}} }

func (s *trafficStats) add(tunnelID string, rx, tx int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.m[tunnelID]
	r.TunnelID = tunnelID
	r.RxBytes += rx
	r.TxBytes += tx
	s.m[tunnelID] = r
}

func (s *trafficStats) drain() []proto.TrafficReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]proto.TrafficReport, 0, len(s.m))
	now := time.Now().UTC().Truncate(time.Minute)
	for _, r := range s.m {
		r.Minute = now
		out = append(out, r)
	}
	s.m = map[string]proto.TrafficReport{}
	return out
}

func (r *tunnelRunner) reportTraffic(ctx context.Context) {
	reports := r.stats.drain()
	if len(reports) == 0 {
		return
	}
	body, _ := json.Marshal(reports)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/api/nodes/%s/traffic", r.center, r.nodeID), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.log.Printf("traffic report failed: %v", err)
		return
	}
	_ = resp.Body.Close()
}
