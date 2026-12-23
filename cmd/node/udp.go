package main

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/3130585774/netflow/pkg/relay"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

const udpSessionIdleTimeout = 60 * time.Second

type udpSession struct {
	remote     *net.UDPAddr
	clientConn net.Conn
	sendCh     chan []byte
	lastActive atomic.Int64
	cancel     context.CancelFunc
}

func (r *tunnelRunner) servePublicUDP(ctx context.Context, rt *runningTunnel, listenAddr string) error {
	addr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	var sessMu sync.Mutex
	sessions := map[string]*udpSession{}
	closeSession := func(key string, s *udpSession) {
		sessMu.Lock()
		if cur, ok := sessions[key]; ok && cur == s {
			delete(sessions, key)
		}
		sessMu.Unlock()
		s.cancel()
		_ = s.clientConn.Close()
	}

	go func() {
		<-ctx.Done()
		_ = conn.Close()
		sessMu.Lock()
		for k, s := range sessions {
			s.cancel()
			_ = s.clientConn.Close()
			delete(sessions, k)
		}
		sessMu.Unlock()
	}()

	go func() {
		tk := time.NewTicker(15 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				cutoff := time.Now().Add(-udpSessionIdleTimeout).UnixNano()
				sessMu.Lock()
				var expired []*udpSession
				for k, s := range sessions {
					if s.lastActive.Load() < cutoff {
						expired = append(expired, s)
						delete(sessions, k)
					}
				}
				sessMu.Unlock()
				for _, s := range expired {
					s.cancel()
					_ = s.clientConn.Close()
				}
			}
		}
	}()

	bufPtr := relay.GetUDPBuffer()
	defer relay.PutUDPBuffer(bufPtr)
	buf := *bufPtr

	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		t := rt.snapshot()
		if !rt.allowsAddr(remote.AddrPort().Addr(), "udp") {
			if r.metrics != nil {
				r.metrics.IncACLDenied(t.TunnelID, "udp")
			}
			continue
		}
		// Enforce shared per-tunnel token bucket on incoming UDP datagrams.
		if !rt.limiter.AllowN(int64(n)) {
			continue
		}
		data := append([]byte(nil), buf[:n]...)
		key := remote.String()

		sessMu.Lock()
		s := sessions[key]
		sessMu.Unlock()

		if s == nil {
			newSess, err := r.startUDPSession(ctx, rt, conn, remote, func(dead *udpSession) {
				closeSession(key, dead)
			})
			if err != nil {
				r.log.Printf("udp tunnel %s dropped packet from %s: %v", t.TunnelID, key, err)
				continue
			}
			sessMu.Lock()
			if existing, ok := sessions[key]; ok {
				sessMu.Unlock()
				newSess.cancel()
				_ = newSess.clientConn.Close()
				s = existing
			} else {
				sessions[key] = newSess
				sessMu.Unlock()
				s = newSess
			}
		}
		s.lastActive.Store(time.Now().UnixNano())
		select {
		case s.sendCh <- data:
		default:
		}
	}
}

func (r *tunnelRunner) startUDPSession(ctx context.Context, rt *runningTunnel, publicConn *net.UDPConn, remote *net.UDPAddr, onClose func(*udpSession)) (*udpSession, error) {
	t := rt.snapshot()
	clientConn, err := r.broker.takeAndStart(ctx, t.TunnelID, tunnelproto.CmdStartUDPSession)
	if err != nil {
		return nil, err
	}
	sCtx, cancel := context.WithCancel(ctx)
	s := &udpSession{
		remote:     remote,
		clientConn: clientConn,
		sendCh:     make(chan []byte, 128),
		cancel:     cancel,
	}
	s.lastActive.Store(time.Now().UnixNano())
	r.trackConnStart(t.TunnelID, "udp")

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			r.trackConnEnd(t.TunnelID, "udp")
			onClose(s)
		})
	}

	// Public UDP -> Client tunnel stream
	go func() {
		defer cleanup()
		for {
			select {
			case <-sCtx.Done():
				return
			case pkt := <-s.sendCh:
				if err := tunnelproto.WriteFrame(clientConn, pkt); err != nil {
					return
				}
				r.recordTraffic(t.TunnelID, int64(len(pkt)), 0)
			}
		}
	}()

	// Client tunnel stream -> Public UDP
	go func() {
		defer cleanup()
		for {
			resp, err := tunnelproto.ReadFrame(clientConn)
			if err != nil {
				return
			}
			if len(resp) == 0 {
				continue
			}
			s.lastActive.Store(time.Now().UnixNano())
			if !rt.limiter.AllowN(int64(len(resp))) {
				continue
			}
			if _, err := publicConn.WriteToUDP(resp, remote); err != nil {
				return
			}
			r.recordTraffic(t.TunnelID, 0, int64(len(resp)))
		}
	}()
	return s, nil
}
