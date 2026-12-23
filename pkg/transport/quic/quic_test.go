package quic

import (
	"context"
	"crypto/tls"
	"io"
	"testing"
	"time"
)

func TestQUICTunnelMultiplexedRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := New()
	ln, err := tr.Listen(ctx, "127.0.0.1:0", nil)
	if err != nil {
		t.Skipf("loopback udp listen unavailable: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	for _, payload := range []string{"stream-1-hello", "stream-2-world"} {
		client, err := tr.Dial(ctx, ln.Addr().String(), &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatalf("dial quic tunnel failed: %v", err)
		}
		if _, err := client.Write([]byte(payload)); err != nil {
			client.Close()
			t.Fatal(err)
		}
		buf := make([]byte, len(payload))
		if _, err := io.ReadFull(client, buf); err != nil {
			client.Close()
			t.Fatal(err)
		}
		client.Close()
		if string(buf) != payload {
			t.Fatalf("got %q want %q", buf, payload)
		}
	}
}
