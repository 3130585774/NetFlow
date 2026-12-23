package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/relay"
	"github.com/3130585774/netflow/pkg/transport"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

const (
	standbyQueueCap  = 256
	maxStandbyRetry  = 4
	standbyMaxAge    = 10 * time.Minute
	standbyTakeLimit = 8 * time.Second
)

type queuedConn struct {
	conn      net.Conn
	createdAt time.Time
}

type clientBroker struct {
	mu      sync.Mutex
	conns   map[string]chan queuedConn
	auth    map[string]tunnelproto.TunnelAuthInfo
	metrics *metrics.NodeMetrics
}

func newClientBroker(m *metrics.NodeMetrics) *clientBroker {
	return &clientBroker{
		conns:   map[string]chan queuedConn{},
		auth:    map[string]tunnelproto.TunnelAuthInfo{},
		metrics: m,
	}
}

func (b *clientBroker) allow(t proto.TunnelInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.auth[t.TunnelID] = tunnelproto.TunnelAuthInfo{
		TunnelID: t.TunnelID,
		TenantID: t.TenantID,
		Secret:   t.TunnelSecret,
	}
}

func (b *clientBroker) lookup(tunnelID string) (tunnelproto.TunnelAuthInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info, ok := b.auth[tunnelID]
	return info, ok
}

func (b *clientBroker) revoke(tunnelID string) {
	b.mu.Lock()
	delete(b.auth, tunnelID)
	ch := b.conns[tunnelID]
	delete(b.conns, tunnelID)
	b.mu.Unlock()
	if ch != nil {
		for {
			select {
			case item := <-ch:
				_ = item.conn.Close()
			default:
				if b.metrics != nil {
					b.metrics.SetStandbyPool(tunnelID, 0)
				}
				return
			}
		}
	}
}

func (b *clientBroker) register(tunnelID string, conn net.Conn) {
	ch := b.channel(tunnelID)
	select {
	case ch <- queuedConn{conn: conn, createdAt: time.Now()}:
		if b.metrics != nil {
			b.metrics.SetStandbyPool(tunnelID, len(ch))
		}
	default:
		_ = conn.Close()
	}
}

func (b *clientBroker) take(ctx context.Context, tunnelID string) (net.Conn, error) {
	ch := b.channel(tunnelID)
	deadline := time.NewTimer(standbyTakeLimit)
	defer deadline.Stop()
	for {
		select {
		case item := <-ch:
			if b.metrics != nil {
				b.metrics.SetStandbyPool(tunnelID, len(ch))
			}
			if time.Since(item.createdAt) > standbyMaxAge {
				_ = item.conn.Close()
				continue
			}
			return item.conn, nil
		case <-deadline.C:
			return nil, fmt.Errorf("no client connection available for tunnel %s", tunnelID)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// takeAndStart dequeues a standby client connection and writes the start command.
// If a queued standby connection went stale while idle, it automatically retries
// with the next healthy standby connection instead of failing the public user.
func (b *clientBroker) takeAndStart(ctx context.Context, tunnelID, cmd string) (net.Conn, error) {
	var lastErr error
	for attempt := 0; attempt < maxStandbyRetry; attempt++ {
		conn, err := b.take(ctx, tunnelID)
		if err != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		err = tunnelproto.WriteCommand(conn, cmd)
		_ = conn.SetWriteDeadline(time.Time{})
		if err == nil {
			return conn, nil
		}
		lastErr = err
		_ = conn.Close()
	}
	return nil, fmt.Errorf("all standby connections failed for tunnel %s: %w", tunnelID, lastErr)
}

func (b *clientBroker) channel(tunnelID string) chan queuedConn {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch, ok := b.conns[tunnelID]
	if !ok {
		ch = make(chan queuedConn, standbyQueueCap)
		b.conns[tunnelID] = ch
	}
	return ch
}

func serveClientTransport(ctx context.Context, log interface{ Printf(string, ...any) }, nodeID, transportName string, ln transport.Listener, broker *clientBroker, m *metrics.NodeMetrics) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			if m != nil {
				m.IncTransportError(transportName)
			}
			log.Printf("accept client tunnel (%s) failed: %v", transportName, err)
			continue
		}
		relay.TuneConn(conn)
		go acceptClientTunnel(log, nodeID, broker, m, conn)
	}
}

func acceptClientTunnel(log interface{ Printf(string, ...any) }, nodeID string, broker *clientBroker, m *metrics.NodeMetrics, conn net.Conn) {
	info, authedConn, err := tunnelproto.ServerHandshake(conn, nodeID, broker.lookup)
	if err != nil {
		if m != nil {
			var authErr *tunnelproto.AuthError
			if errors.As(err, &authErr) {
				m.IncAuthFailure(authErr.Reason)
			} else {
				m.IncAuthFailure("handshake_error")
			}
		}
		_ = conn.Close()
		return
	}
	log.Printf("client connection authenticated for tunnel %s (tenant=%s)", info.TunnelID, info.TenantID)
	broker.register(info.TunnelID, authedConn)
}
