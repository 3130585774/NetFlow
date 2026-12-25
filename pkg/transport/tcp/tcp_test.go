package tcp

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/relay"
)

func TestTCPMultiplexedConcurrentStreamsAndHalfClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tr := New()
	ln, err := tr.Listen(ctx, "127.0.0.1:0", nil)
	if err != nil {
		t.Skipf("loopback tcp listen unavailable: %v", err)
	}
	defer ln.Close()

	// Server echoes everything until client half-closes (EOF), then sends trailer and closes.
	go func() {
		for {
			conn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				data, err := io.ReadAll(conn)
				if err != nil {
					return
				}
				_, _ = conn.Write(append(data, []byte(":ok")...))
			}()
		}
	}()

	const workers = 8
	var wg sync.WaitGroup
	localAddrs := make([]string, workers)
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			conn, err := tr.Dial(ctx, ln.Addr().String(), nil)
			if err != nil {
				errs <- err
				return
			}
			defer conn.Close()
			localAddrs[idx] = conn.LocalAddr().String()

			payload := fmt.Sprintf("stream-%d-payload", idx)
			if _, err := conn.Write([]byte(payload)); err != nil {
				errs <- err
				return
			}
			// Half-close write side while still reading the server's reply.
			relay.CloseWrite(conn)
			got, err := io.ReadAll(conn)
			if err != nil {
				errs <- err
				return
			}
			if string(got) != payload+":ok" {
				errs <- fmt.Errorf("got %q, want %q", got, payload+":ok")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// All concurrent streams must have shared a single physical TCP connection.
	for i := 1; i < workers; i++ {
		if localAddrs[i] != localAddrs[0] {
			t.Fatalf("expected all streams to share 1 physical TCP conn, got %q vs %q", localAddrs[0], localAddrs[i])
		}
	}
}

func TestTCPLegacyRawClientCompatibility(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tr := New()
	ln, err := tr.Listen(ctx, "127.0.0.1:0", nil)
	if err != nil {
		t.Skipf("loopback tcp listen unavailable: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()

	raw, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	msg := []byte(`{"version":2,"legacy":"raw"}`)
	if _, err := raw.Write(msg); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(raw, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != string(msg) {
		t.Fatalf("got %q want %q", buf, msg)
	}
}
