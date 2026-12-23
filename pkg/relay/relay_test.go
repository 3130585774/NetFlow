package relay

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"

	"github.com/3130585774/netflow/pkg/ratelimit"
)

func TestPipeBidirectionalTransfersBothDirections(t *testing.T) {
	a1, a2 := net.Pipe()
	b1, b2 := net.Pipe()
	defer a1.Close()
	defer a2.Close()
	defer b1.Close()
	defer b2.Close()

	done := make(chan BidirectionalResult, 1)
	go func() {
		done <- PipeBidirectional(context.Background(), a2, b1, nil, nil)
		_ = a2.Close()
		_ = b1.Close()
	}()

	// Peer B reads request from A, writes response back to A, then closes.
	errCh := make(chan error, 1)
	go func() {
		req := make([]byte, 5)
		if _, err := io.ReadFull(b2, req); err != nil {
			errCh <- err
			return
		}
		if string(req) != "hello" {
			errCh <- io.ErrUnexpectedEOF
			return
		}
		if _, err := b2.Write([]byte("world!")); err != nil {
			errCh <- err
			return
		}
		errCh <- b2.Close()
	}()

	if _, err := a1.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, 6)
	if _, err := io.ReadFull(a1, resp); err != nil {
		t.Fatal(err)
	}
	if string(resp) != "world!" {
		t.Fatalf("got %q want world!", resp)
	}
	_ = a1.Close()

	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.AtoB != 5 || res.BtoA != 6 {
		t.Fatalf("unexpected byte counts: %+v", res)
	}
}

func BenchmarkCopyPooledUnlimited(b *testing.B) {
	payload := bytes.Repeat([]byte("a"), 64*1024)
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	for i := 0; i < b.N; i++ {
		if _, err := CopyPooled(ctx, io.Discard, bytes.NewReader(payload), nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopyPooledRateLimited(b *testing.B) {
	payload := bytes.Repeat([]byte("a"), 16*1024)
	lim := ratelimit.New(1 << 40) // very high rate to benchmark overhead
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	for i := 0; i < b.N; i++ {
		if _, err := CopyPooled(ctx, io.Discard, bytes.NewReader(payload), lim); err != nil {
			b.Fatal(err)
		}
	}
}
