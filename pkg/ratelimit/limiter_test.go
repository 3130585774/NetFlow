package ratelimit

import (
	"context"
	"testing"
	"time"
)

func TestLimiterWaitAndCancel(t *testing.T) {
	lim := NewWithBurst(1000, 100) // 1000 B/s, 100 B burst
	ctx := context.Background()

	// Consuming burst should be immediate.
	start := time.Now()
	if err := lim.WaitN(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 30*time.Millisecond {
		t.Fatalf("burst wait took too long: %v", time.Since(start))
	}

	// Next 50 bytes should wait ~50ms.
	start = time.Now()
	if err := lim.WaitN(ctx, 50); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond {
		t.Fatalf("expected pacing delay, got %v", elapsed)
	}

	// Context cancellation must unblock immediately.
	cCtx, cancel := context.WithTimeout(ctx, 15*time.Millisecond)
	defer cancel()
	if err := lim.WaitN(cCtx, 100); err == nil {
		t.Fatal("expected context deadline exceeded")
	}
}

func TestKeyedLimiter(t *testing.T) {
	kl := NewKeyed(1, 2, time.Minute)
	if !kl.Allow("1.2.3.4") || !kl.Allow("1.2.3.4") {
		t.Fatal("expected first 2 burst requests allowed")
	}
	if kl.Allow("1.2.3.4") {
		t.Fatal("expected 3rd immediate request denied")
	}
	if !kl.Allow("5.6.7.8") {
		t.Fatal("expected different IP allowed")
	}
}

func BenchmarkLimiterUnlimited(b *testing.B) {
	lim := New(0)
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = lim.WaitN(ctx, 4096)
	}
}
