package https

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/transport"
	"github.com/3130585774/netflow/pkg/tunnelproto"
)

const TunnelPath = "/tunnel"

func init() {
	transport.Register(New())
}

// Transport implements a yamux-multiplexed HTTPS tunnel carrier using TLS +
// HTTP/1.1 CONNECT hijack so multiple tunnel streams share one TLS connection.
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
		t.pool = transport.NewMuxClientPool(dialRawHTTPS)
	})
	return t.pool
}

func (t *Transport) Name() string { return "https" }

func (t *Transport) Listen(ctx context.Context, addr string, tlsCfg *tls.Config) (transport.Listener, error) {
	var cfg *tls.Config
	var err error
	if tlsCfg != nil {
		cfg = tlsCfg.Clone()
		cfg.NextProtos = []string{"http/1.1"}
	} else {
		cfg, err = transport.LoadOrGenerateServerTLS("", "", []string{"http/1.1"})
		if err != nil {
			return nil, err
		}
	}
	rawLn, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	tlsLn := tls.NewListener(rawLn, cfg)
	rawAcceptCh := make(chan net.Conn, 128)
	done := make(chan struct{})
	var closeOnce sync.Once
	closeDone := func() {
		closeOnce.Do(func() { close(done) })
	}

	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
				return
			}
			if r.Method != http.MethodConnect && !(r.Method == http.MethodPost && r.URL.Path == TunnelPath) {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\nX-NetFlow-Transport: https\r\n\r\n"); err != nil {
				_ = conn.Close()
				return
			}
			if err := rw.Flush(); err != nil {
				_ = conn.Close()
				return
			}
			wrapped := tunnelproto.NewBufferedConn(conn, rw.Reader)
			select {
			case rawAcceptCh <- wrapped:
			case <-done:
				_ = wrapped.Close()
			}
		}),
	}

	go func() {
		defer closeDone()
		_ = srv.Serve(tlsLn)
	}()

	acceptRaw := func() (net.Conn, error) {
		select {
		case c := <-rawAcceptCh:
			return c, nil
		case <-done:
			return nil, net.ErrClosed
		}
	}
	closeRaw := func() error {
		closeDone()
		err := tlsLn.Close()
		_ = srv.Close()
		for {
			select {
			case c := <-rawAcceptCh:
				_ = c.Close()
			default:
				return err
			}
		}
	}
	return transport.NewMuxListener(ctx, tlsLn.Addr(), acceptRaw, closeRaw), nil
}

func (t *Transport) Dial(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error) {
	return t.muxPool().Dial(ctx, addr, tlsCfg)
}

func dialRawHTTPS(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error) {
	var cfg *tls.Config
	if tlsCfg != nil {
		cfg = tlsCfg.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}
	}
	cfg.NextProtos = []string{"http/1.1"}
	if cfg.ServerName == "" {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			cfg.ServerName = host
		}
	}
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second},
		Config:    cfg,
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	host := cfg.ServerName
	if host == "" {
		host = addr
	}
	reqLine := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nX-NetFlow-Tunnel: 1\r\n\r\n", TunnelPath, host)
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(reqLine)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("https tunnel handshake failed: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("https tunnel rejected: status %d", resp.StatusCode)
	}
	return tunnelproto.NewBufferedConn(conn, br), nil
}

var _ transport.Plugin = (*Transport)(nil)
