package quic

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/transport"
	quicgo "github.com/quic-go/quic-go"
)

const ALPN = "netflow-quic"

func init() {
	transport.Register(New())
}

// Transport implements a multiplexed QUIC carrier between client and node with
// single-flight connection deduplication per remote address so concurrent
// standby workers share one QUIC connection cleanly without leaking handshakes.
type Transport struct {
	mu       sync.Mutex
	conns    map[string]*quicgo.Conn
	inFlight map[string]*dialCall
}

type dialCall struct {
	done chan struct{}
	conn *quicgo.Conn
	err  error
}

func New() *Transport {
	return &Transport{
		conns:    map[string]*quicgo.Conn{},
		inFlight: map[string]*dialCall{},
	}
}

func (t *Transport) Name() string { return "quic" }

func (t *Transport) Listen(ctx context.Context, addr string, tlsCfg *tls.Config) (transport.Listener, error) {
	var cfg *tls.Config
	var err error
	if tlsCfg != nil {
		cfg = tlsCfg.Clone()
		cfg.NextProtos = []string{ALPN}
		cfg.MinVersion = tls.VersionTLS13
	} else {
		cfg, err = transport.LoadOrGenerateServerTLS("", "", []string{ALPN})
		if err != nil {
			return nil, err
		}
		cfg.MinVersion = tls.VersionTLS13
	}
	ln, err := quicgo.ListenAddr(addr, cfg, &quicgo.Config{
		KeepAlivePeriod:    15 * time.Second,
		MaxIdleTimeout:     60 * time.Second,
		MaxIncomingStreams: 4096,
	})
	if err != nil {
		return nil, err
	}
	l := &listener{
		ln:       ln,
		acceptCh: make(chan net.Conn, 256),
		done:     make(chan struct{}),
	}
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	go l.acceptLoop(ctx)
	return l, nil
}

// Dial opens a QUIC stream to addr, reusing a healthy multiplexed QUIC
// connection per remote address when available.
func (t *Transport) Dial(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error) {
	qconn, err := t.getOrDial(ctx, addr, tlsCfg)
	if err != nil {
		return nil, err
	}
	stream, err := qconn.OpenStreamSync(ctx)
	if err != nil {
		t.evict(addr, qconn)
		qconn, err = t.getOrDial(ctx, addr, tlsCfg)
		if err != nil {
			return nil, err
		}
		stream, err = qconn.OpenStreamSync(ctx)
		if err != nil {
			t.evict(addr, qconn)
			return nil, err
		}
	}
	return &streamConn{stream: stream, local: qconn.LocalAddr(), remote: qconn.RemoteAddr()}, nil
}

func (t *Transport) getOrDial(ctx context.Context, addr string, tlsCfg *tls.Config) (*quicgo.Conn, error) {
	t.mu.Lock()
	if existing := t.conns[addr]; existing != nil && existing.Context().Err() == nil {
		t.mu.Unlock()
		return existing, nil
	}
	if call, ok := t.inFlight[addr]; ok {
		t.mu.Unlock()
		select {
		case <-call.done:
			return call.conn, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &dialCall{done: make(chan struct{})}
	t.inFlight[addr] = call
	t.mu.Unlock()

	var cfg *tls.Config
	if tlsCfg != nil {
		cfg = tlsCfg.Clone()
	} else {
		cfg = &tls.Config{InsecureSkipVerify: true}
	}
	cfg.MinVersion = tls.VersionTLS13
	cfg.NextProtos = []string{ALPN}
	if cfg.ServerName == "" {
		if host, _, err := net.SplitHostPort(addr); err == nil {
			cfg.ServerName = host
		}
	}
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	qconn, err := quicgo.DialAddr(dialCtx, addr, cfg, &quicgo.Config{
		KeepAlivePeriod: 15 * time.Second,
		MaxIdleTimeout:  60 * time.Second,
	})
	cancel()

	t.mu.Lock()
	if err == nil {
		if prev := t.conns[addr]; prev != nil && prev != qconn {
			_ = prev.CloseWithError(0, "replaced")
		}
		t.conns[addr] = qconn
	}
	call.conn = qconn
	call.err = err
	delete(t.inFlight, addr)
	close(call.done)
	t.mu.Unlock()

	return qconn, err
}

func (t *Transport) evict(addr string, qconn *quicgo.Conn) {
	t.mu.Lock()
	if t.conns[addr] == qconn {
		delete(t.conns, addr)
	}
	t.mu.Unlock()
	if qconn != nil {
		_ = qconn.CloseWithError(0, "evicted")
	}
}

type listener struct {
	ln       *quicgo.Listener
	acceptCh chan net.Conn
	done     chan struct{}
	once     sync.Once
}

func (l *listener) acceptLoop(ctx context.Context) {
	defer l.closeDone()
	for {
		qconn, err := l.ln.Accept(ctx)
		if err != nil {
			return
		}
		go l.acceptStreams(ctx, qconn)
	}
}

func (l *listener) acceptStreams(ctx context.Context, qconn *quicgo.Conn) {
	for {
		stream, err := qconn.AcceptStream(ctx)
		if err != nil {
			return
		}
		sc := &streamConn{stream: stream, local: qconn.LocalAddr(), remote: qconn.RemoteAddr()}
		select {
		case l.acceptCh <- sc:
		case <-l.done:
			_ = sc.Close()
			return
		case <-ctx.Done():
			_ = sc.Close()
			return
		}
	}
}

func (l *listener) Accept(ctx context.Context) (net.Conn, error) {
	select {
	case conn := <-l.acceptCh:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *listener) Addr() net.Addr { return l.ln.Addr() }

func (l *listener) Close() error {
	l.closeDone()
	return l.ln.Close()
}

func (l *listener) closeDone() {
	l.once.Do(func() {
		close(l.done)
		for {
			select {
			case c := <-l.acceptCh:
				_ = c.Close()
			default:
				return
			}
		}
	})
}

type streamConn struct {
	stream *quicgo.Stream
	local  net.Addr
	remote net.Addr
}

func (s *streamConn) Read(p []byte) (int, error)         { return s.stream.Read(p) }
func (s *streamConn) Write(p []byte) (int, error)        { return s.stream.Write(p) }
func (s *streamConn) LocalAddr() net.Addr                { return s.local }
func (s *streamConn) RemoteAddr() net.Addr               { return s.remote }
func (s *streamConn) SetDeadline(t time.Time) error      { return s.stream.SetDeadline(t) }
func (s *streamConn) SetReadDeadline(t time.Time) error  { return s.stream.SetReadDeadline(t) }
func (s *streamConn) SetWriteDeadline(t time.Time) error { return s.stream.SetWriteDeadline(t) }
func (s *streamConn) CloseWrite() error                  { return s.stream.Close() }
func (s *streamConn) Close() error {
	s.stream.CancelRead(0)
	return s.stream.Close()
}

var _ transport.Plugin = (*Transport)(nil)
