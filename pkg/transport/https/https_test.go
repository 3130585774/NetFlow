package https

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/relay"
)

func TestHTTPSTunnelMultiplexedRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tr := New()
	ln, err := tr.Listen(ctx, "127.0.0.1:0", nil)
	if err != nil {
		t.Skipf("loopback listen unavailable: %v", err)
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
				data, err := io.ReadAll(conn)
				if err != nil {
					return
				}
				_, _ = conn.Write(append(data, []byte(":https-ok")...))
			}()
		}
	}()

	const workers = 6
	var wg sync.WaitGroup
	localAddrs := make([]string, workers)
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			client, err := tr.Dial(ctx, ln.Addr().String(), &tls.Config{InsecureSkipVerify: true})
			if err != nil {
				errs <- fmt.Errorf("dial https tunnel failed: %w", err)
				return
			}
			defer client.Close()
			localAddrs[idx] = client.LocalAddr().String()

			msg := fmt.Sprintf("ping-over-https-stream-%d", idx)
			if _, err := client.Write([]byte(msg)); err != nil {
				errs <- err
				return
			}
			relay.CloseWrite(client)
			got, err := io.ReadAll(client)
			if err != nil {
				errs <- err
				return
			}
			if string(got) != msg+":https-ok" {
				errs <- fmt.Errorf("got %q want %q", got, msg+":https-ok")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Verify single TLS+CONNECT session multiplexed all 6 concurrent streams.
	for i := 1; i < workers; i++ {
		if localAddrs[i] != localAddrs[0] {
			t.Fatalf("expected all HTTPS streams to share 1 TLS conn, got %q vs %q", localAddrs[0], localAddrs[i])
		}
	}
}
