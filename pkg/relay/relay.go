package relay

import (
	"context"
	"io"
	"net"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/ratelimit"
)

const (
	TCPBufferSize = 32 * 1024
	UDPBufferSize = 64 * 1024
)

var (
	tcpBufPool = sync.Pool{New: func() any { b := make([]byte, TCPBufferSize); return &b }}
	udpBufPool = sync.Pool{New: func() any { b := make([]byte, UDPBufferSize); return &b }}
)

// GetTCPBuffer retrieves a pooled 32 KiB buffer. Call PutTCPBuffer when done.
func GetTCPBuffer() *[]byte { return tcpBufPool.Get().(*[]byte) }
func PutTCPBuffer(b *[]byte) {
	if b != nil && cap(*b) >= TCPBufferSize {
		*b = (*b)[:TCPBufferSize]
		tcpBufPool.Put(b)
	}
}

// GetUDPBuffer retrieves a pooled 64 KiB buffer. Call PutUDPBuffer when done.
func GetUDPBuffer() *[]byte { return udpBufPool.Get().(*[]byte) }
func PutUDPBuffer(b *[]byte) {
	if b != nil && cap(*b) >= UDPBufferSize {
		*b = (*b)[:UDPBufferSize]
		udpBufPool.Put(b)
	}
}

// TuneConn optimizes TCP socket parameters for low-latency tunneling:
// disables Nagle's algorithm and enables TCP keepalives.
func TuneConn(conn net.Conn) {
	type underlying interface{ NetConn() net.Conn }
	for {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(15 * time.Second)
			return
		}
		if u, ok := conn.(underlying); ok {
			conn = u.NetConn()
			continue
		}
		return
	}
}

// CloseWrite half-closes the write side when supported by the connection so
// peer protocols receive clean EOF without truncating in-flight return data.
func CloseWrite(conn net.Conn) {
	type closeWriter interface{ CloseWrite() error }
	if cw, ok := conn.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
}

// CopyPooled copies from src to dst using a pooled 32 KiB buffer and optional
// smooth token-bucket rate limiting and context cancellation.
func CopyPooled(ctx context.Context, dst io.Writer, src io.Reader, limiter *ratelimit.Limiter) (int64, error) {
	bufPtr := GetTCPBuffer()
	defer PutTCPBuffer(bufPtr)
	buf := *bufPtr

	if limiter == nil || limiter.Rate() <= 0 {
		return io.CopyBuffer(dst, src, buf)
	}

	var written int64
	for {
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		nr, er := src.Read(buf)
		if nr > 0 {
			if err := limiter.WaitN(ctx, int64(nr)); err != nil {
				return written, err
			}
			nw, ew := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if ew != nil {
				return written, ew
			}
			if nw != nr {
				return written, io.ErrShortWrite
			}
		}
		if er != nil {
			if er == io.EOF {
				return written, nil
			}
			return written, er
		}
	}
}

// BidirectionalResult reports bytes transferred in each direction.
type BidirectionalResult struct {
	AtoB int64
	BtoA int64
}

// PipeBidirectional relays data between connA and connB using pooled buffers,
// propagating TCP half-close (FIN) properly so neither direction truncates
// in-flight responses, and unblocking immediately if ctx is canceled.
func PipeBidirectional(ctx context.Context, connA, connB net.Conn, readerB io.Reader, limiter *ratelimit.Limiter) BidirectionalResult {
	if readerB == nil {
		readerB = connB
	}
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = connA.SetDeadline(time.Now())
			_ = connB.SetDeadline(time.Now())
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)

	var res BidirectionalResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := CopyPooled(ctx, connB, connA, limiter)
		res.AtoB = n
		CloseWrite(connB)
	}()
	go func() {
		defer wg.Done()
		n, _ := CopyPooled(ctx, connA, readerB, limiter)
		res.BtoA = n
		CloseWrite(connA)
	}()
	wg.Wait()
	return res
}
