package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limiter is a smooth, goroutine-safe token bucket byte/event rate limiter that
// supports dynamic rate updates and context cancellation without coarse
// 1-second sleep stalls.
type Limiter struct {
	mu       sync.Mutex
	rate     float64 // tokens per second; <= 0 means unlimited
	burst    float64
	tokens   float64
	lastTick time.Time
}

// New creates a token bucket limiter at ratePerSec (<= 0 means unlimited).
// Burst defaults to max(32 KiB, 100ms worth of rate) for smooth pacing.
func New(ratePerSec int64) *Limiter {
	l := &Limiter{lastTick: time.Now()}
	l.SetRate(ratePerSec)
	return l
}

// NewWithBurst creates a limiter with an explicit burst capacity (useful for
// HTTP/API request rate limiting).
func NewWithBurst(ratePerSec float64, burst float64) *Limiter {
	if burst < 1 && ratePerSec > 0 {
		burst = 1
	}
	return &Limiter{
		rate:     ratePerSec,
		burst:    burst,
		tokens:   burst,
		lastTick: time.Now(),
	}
}

// SetRate dynamically updates the limiter's rate without disrupting callers.
func (l *Limiter) SetRate(ratePerSec int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ratePerSec <= 0 {
		l.rate = 0
		l.burst = 0
		l.tokens = 0
		return
	}
	r := float64(ratePerSec)
	burst := r * 0.1 // 100ms burst window for low-jitter pacing
	if burst < 32*1024 {
		burst = 32 * 1024
	}
	if burst > r {
		burst = r
	}
	l.rate = r
	l.burst = burst
	if l.tokens == 0 || l.tokens > burst {
		l.tokens = burst
	}
	if l.lastTick.IsZero() {
		l.lastTick = time.Now()
	}
}

// Rate returns the current configured rate in tokens/sec (0 = unlimited).
func (l *Limiter) Rate() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return int64(l.rate)
}

// AllowN reports whether n tokens can be consumed immediately without blocking.
func (l *Limiter) AllowN(n int64) bool {
	if l == nil || n <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return true
	}
	l.refillLocked(time.Now())
	need := float64(n)
	if l.tokens >= need {
		l.tokens -= need
		return true
	}
	return false
}

// WaitN blocks until n tokens are available or ctx is canceled.
func (l *Limiter) WaitN(ctx context.Context, n int64) error {
	if l == nil || n <= 0 {
		return nil
	}
	for {
		l.mu.Lock()
		if l.rate <= 0 {
			l.mu.Unlock()
			return nil
		}
		now := time.Now()
		l.refillLocked(now)
		need := float64(n)
		if need > l.burst {
			// Allow single oversized read chunks by borrowing cleanly without deadlocking.
			if l.tokens >= 0 {
				l.tokens -= need
				l.mu.Unlock()
				return nil
			}
		} else if l.tokens >= need {
			l.tokens -= need
			l.mu.Unlock()
			return nil
		}
		deficit := need - l.tokens
		if need > l.burst {
			deficit = -l.tokens
		}
		waitDur := time.Duration(deficit / l.rate * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		l.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (l *Limiter) refillLocked(now time.Time) {
	if now.After(l.lastTick) {
		elapsed := now.Sub(l.lastTick).Seconds()
		l.tokens += elapsed * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.lastTick = now
	}
}

// KeyedLimiter manages per-key (e.g. per-IP) non-blocking token buckets with
// bounded memory via lazy expiry pruning.
type KeyedLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	ttl     time.Duration
	lastGC  time.Time
	entries map[string]*keyEntry
}

type keyEntry struct {
	limiter  *Limiter
	lastSeen time.Time
}

func NewKeyed(ratePerSec, burst float64, ttl time.Duration) *KeyedLimiter {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &KeyedLimiter{
		rate:    ratePerSec,
		burst:   burst,
		ttl:     ttl,
		lastGC:  time.Now(),
		entries: map[string]*keyEntry{},
	}
}

func (k *KeyedLimiter) Allow(key string) bool {
	now := time.Now()
	k.mu.Lock()
	if now.Sub(k.lastGC) > k.ttl {
		for id, e := range k.entries {
			if now.Sub(e.lastSeen) > k.ttl {
				delete(k.entries, id)
			}
		}
		k.lastGC = now
	}
	entry, ok := k.entries[key]
	if !ok {
		entry = &keyEntry{limiter: NewWithBurst(k.rate, k.burst), lastSeen: now}
		k.entries[key] = entry
	} else {
		entry.lastSeen = now
	}
	lim := entry.limiter
	k.mu.Unlock()
	return lim.AllowN(1)
}
