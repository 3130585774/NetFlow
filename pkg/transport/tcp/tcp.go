package tcp

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/transport"
)

func init() {
	transport.Register(New())
}

// Transport implements a yamux-multiplexed TCP tunnel carrier between client
// and node with single-flight physical connection sharing and keepalive pings.
type Transport struct {
	once sync.Once
	pool *transport.MuxClientPool
}

func New() *Transport {
	t := &Transport{}
	t.muxPool()
	return t
}

func (t *Transport) muxPool() *transport.MuxClientPool {
	t.once.Do(func() {
		t.pool = transport.NewMuxClientPool(dialRawTCP)
	})
	return t.pool
}

func (t *Transport) Name() string { return "tcp" }

func (t *Transport) Listen(ctx context.Context, addr string, _ *tls.Config) (transport.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	acceptRaw := func() (net.Conn, error) {
		conn, err := ln.Accept()
		if err == nil {
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetNoDelay(true)
				_ = tc.SetKeepAlive(true)
				_ = tc.SetKeepAlivePeriod(15 * time.Second)
			}
		}
		return conn, err
	}
	return transport.NewMuxListener(ctx, ln.Addr(), acceptRaw, ln.Close), nil
}

func (t *Transport) Dial(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error) {
	return t.muxPool().Dial(ctx, addr, tlsCfg)
}

func dialRawTCP(ctx context.Context, addr string, _ *tls.Config) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
	}
	return conn, err
}

var _ transport.Plugin = (*Transport)(nil)
