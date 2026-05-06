package tcp

import (
	"context"
	"io"
	"net"

	"github.com/3130585774/netflow/pkg/transport"
)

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
