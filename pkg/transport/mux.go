package transport

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/tunnelproto"
	"github.com/hashicorp/yamux"
)

const yamuxVersionByte = 0x00

func defaultYamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.AcceptBacklog = 512
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 10 * time.Second
	cfg.StreamCloseTimeout = 30 * time.Second
	cfg.MaxStreamWindowSize = 512 * 1024
	cfg.LogOutput = io.Discard
	return cfg
}

// muxStream wraps *yamux.Stream to expose CloseWrite() so relay.PipeBidirectional
// propagates TCP half-close (FIN) cleanly without truncating in-flight return data.
type muxStream struct {
	*yamux.Stream
}

func (s *muxStream) CloseWrite() error {
	return s.Stream.Close()
}

// MuxDialFunc dials a raw physical carrier connection (e.g. TCP or TLS+HTTP CONNECT).
type MuxDialFunc func(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error)

type muxDialCall struct {
	done chan struct{}
	sess *yamux.Session
	err  error
}

// MuxClientPool multiplexes logical tunnel streams over a single long-lived
// yamux session per remote address, with single-flight connection deduplication
// and automatic keepalive eviction/redial.
type MuxClientPool struct {
	dialRaw  MuxDialFunc
	mu       sync.Mutex
	sessions map[string]*yamux.Session
	inFlight map[string]*muxDialCall
}

func NewMuxClientPool(dialRaw MuxDialFunc) *MuxClientPool {
	return &MuxClientPool{
		dialRaw:  dialRaw,
		sessions: map[string]*yamux.Session{},
		inFlight: map[string]*muxDialCall{},
	}
}

// Dial opens a new logical yamux stream to addr, reusing a healthy session when available.
func (p *MuxClientPool) Dial(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error) {
	sess, err := p.getOrDial(ctx, addr, tlsCfg)
	if err != nil {
		return nil, err
	}
	stream, err := sess.OpenStream()
	if err != nil {
		p.evict(addr, sess)
		sess, err = p.getOrDial(ctx, addr, tlsCfg)
		if err != nil {
			return nil, err
		}
		stream, err = sess.OpenStream()
		if err != nil {
			p.evict(addr, sess)
			return nil, err
		}
	}
	return &muxStream{Stream: stream}, nil
}

func (p *MuxClientPool) getOrDial(ctx context.Context, addr string, tlsCfg *tls.Config) (*yamux.Session, error) {
	p.mu.Lock()
	if existing := p.sessions[addr]; existing != nil && !existing.IsClosed() {
		p.mu.Unlock()
		return existing, nil
	}
	if call, ok := p.inFlight[addr]; ok {
		p.mu.Unlock()
		select {
		case <-call.done:
			return call.sess, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &muxDialCall{done: make(chan struct{})}
	p.inFlight[addr] = call
	p.mu.Unlock()

	rawConn, err := p.dialRaw(ctx, addr, tlsCfg)
	var sess *yamux.Session
	if err == nil {
		sess, err = yamux.Client(rawConn, defaultYamuxConfig())
		if err != nil {
			_ = rawConn.Close()
		}
	}

	p.mu.Lock()
	if err == nil {
		if prev := p.sessions[addr]; prev != nil && prev != sess {
			_ = prev.Close()
		}
		p.sessions[addr] = sess
	}
	call.sess = sess
	call.err = err
	delete(p.inFlight, addr)
	close(call.done)
	p.mu.Unlock()

	return sess, err
}

func (p *MuxClientPool) evict(addr string, sess *yamux.Session) {
	p.mu.Lock()
	if p.sessions[addr] == sess {
		delete(p.sessions, addr)
	}
	p.mu.Unlock()
	if sess != nil {
		_ = sess.Close()
	}
}

// Close shuts down all cached multiplexed client sessions.
func (p *MuxClientPool) Close() {
	p.mu.Lock()
	sessions := make([]*yamux.Session, 0, len(p.sessions))
	for k, s := range p.sessions {
		sessions = append(sessions, s)
		delete(p.sessions, k)
	}
	p.mu.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
}

// MuxListener wraps a stream of raw accepted carrier connections and exposes
// multiplexed yamux streams via transport.Listener. Connections whose first
// byte is not yamux version 0x00 are passed through directly for backward
// compatibility with legacy non-multiplexed clients.
type MuxListener struct {
	addr     net.Addr
	closeRaw func() error
	acceptCh chan net.Conn
	done     chan struct{}
	once     sync.Once
	sessMu   sync.Mutex
	sessions map[*yamux.Session]struct{}
}

func NewMuxListener(ctx context.Context, addr net.Addr, acceptRaw func() (net.Conn, error), closeRaw func() error) *MuxListener {
	l := &MuxListener{
		addr:     addr,
		closeRaw: closeRaw,
		acceptCh: make(chan net.Conn, 256),
		done:     make(chan struct{}),
		sessions: map[*yamux.Session]struct{}{},
	}
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	go func() {
		defer l.closeDone()
		for {
			raw, err := acceptRaw()
			if err != nil {
				return
			}
			go l.handleRawConn(ctx, raw)
		}
	}()
	return l
}

func (l *MuxListener) handleRawConn(ctx context.Context, raw net.Conn) {
	_ = raw.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(raw)
	first, err := br.Peek(1)
	_ = raw.SetReadDeadline(time.Time{})
	if err != nil {
		_ = raw.Close()
		return
	}
	wrapped := tunnelproto.NewBufferedConn(raw, br)
	if first[0] != yamuxVersionByte {
		// Backward-compatible legacy un-multiplexed client connection.
		select {
		case l.acceptCh <- wrapped:
		case <-l.done:
			_ = wrapped.Close()
		case <-ctx.Done():
			_ = wrapped.Close()
		}
		return
	}

	sess, err := yamux.Server(wrapped, defaultYamuxConfig())
	if err != nil {
		_ = wrapped.Close()
		return
	}
	l.sessMu.Lock()
	select {
	case <-l.done:
		l.sessMu.Unlock()
		_ = sess.Close()
		return
	default:
		l.sessions[sess] = struct{}{}
	}
	l.sessMu.Unlock()

	defer func() {
		l.sessMu.Lock()
		delete(l.sessions, sess)
		l.sessMu.Unlock()
		_ = sess.Close()
	}()

	for {
		st, err := sess.AcceptStream()
		if err != nil {
			return
		}
		ms := &muxStream{Stream: st}
		select {
		case l.acceptCh <- ms:
		case <-l.done:
			_ = ms.Close()
			return
		case <-ctx.Done():
			_ = ms.Close()
			return
		}
	}
}

func (l *MuxListener) Accept(ctx context.Context) (net.Conn, error) {
	select {
	case conn := <-l.acceptCh:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *MuxListener) Addr() net.Addr { return l.addr }

func (l *MuxListener) Close() error {
	l.closeDone()
	if l.closeRaw != nil {
		return l.closeRaw()
	}
	return nil
}

func (l *MuxListener) closeDone() {
	l.once.Do(func() {
		close(l.done)
		l.sessMu.Lock()
		sessions := make([]*yamux.Session, 0, len(l.sessions))
		for s := range l.sessions {
			sessions = append(sessions, s)
			delete(l.sessions, s)
		}
		l.sessMu.Unlock()
		for _, s := range sessions {
			_ = s.Close()
		}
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
