package tcp

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"time"

	"github.com/3130585774/netflow/pkg/transport"
)

func init() {
	transport.Register(New())
}

type Transport struct{}

func New() *Transport             { return &Transport{} }
func (t *Transport) Name() string { return "tcp" }

func (t *Transport) Serve(ctx context.Context, req transport.ForwardRequest) error {
	ln, err := net.Listen("tcp", req.ListenAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	go func() { <-ctx.Done(); _ = ln.Close() }()

	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go pipe(c, req.TargetAddr)
	}
}

func (t *Transport) Listen(ctx context.Context, addr string, _ *tls.Config) (transport.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	return &listener{ln: ln}, nil
}

func (t *Transport) Dial(ctx context.Context, addr string, _ *tls.Config) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
	}
	return conn, err
}

type listener struct {
	ln net.Listener
}

func (l *listener) Accept(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := l.ln.Accept()
	if err == nil {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(15 * time.Second)
		}
	}
	return conn, err
}

func (l *listener) Addr() net.Addr { return l.ln.Addr() }
func (l *listener) Close() error   { return l.ln.Close() }

func pipe(src net.Conn, target string) {
	defer src.Close()
	dst, err := net.Dial("tcp", target)
	if err != nil {
		return
	}
	defer dst.Close()
	go io.Copy(dst, src)
	io.Copy(src, dst)
}
