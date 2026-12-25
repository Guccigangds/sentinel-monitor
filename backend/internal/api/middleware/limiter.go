package middleware

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter is a set of token buckets keyed by caller. Memory is bounded: idle
// buckets are evicted, and once full, new keys share one overflow bucket.
type Limiter struct {
	mu       sync.Mutex
	limit    rate.Limit
	burst    int
	max      int
	buckets  map[string]*bucket
	overflow *rate.Limiter
	swept    time.Time
}

type bucket struct {
	*rate.Limiter
	used time.Time
}

// NewLimiter allows perSecond requests with the given burst for each key.
func NewLimiter(perSecond float64, burst int) *Limiter {
	return &Limiter{
		limit: rate.Limit(perSecond), burst: burst, max: 10000,
		buckets: map[string]*bucket{}, overflow: rate.NewLimiter(rate.Limit(perSecond), burst),
	}
}

func (l *Limiter) get(key string, now time.Time) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[key]; ok {
		b.used = now
		return b.Limiter
	}
	if len(l.buckets) >= l.max && now.Sub(l.swept) > time.Second {
		l.swept = now
		// A bucket idle long enough to have refilled carries no information.
		full := time.Duration(float64(l.burst) / float64(l.limit) * float64(time.Second))
		for k, b := range l.buckets {
			if now.Sub(b.used) > full {
				delete(l.buckets, k)
			}
		}
	}
	if len(l.buckets) >= l.max {
		return l.overflow
	}
	b := &bucket{Limiter: rate.NewLimiter(l.limit, l.burst), used: now}
	l.buckets[key] = b
	return b.Limiter
}

// Take consumes a token, or returns how long to wait for one.
func (l *Limiter) Take(key string, now time.Time) time.Duration {
	r := l.get(key, now).ReserveN(now, 1)
	d := r.DelayFrom(now)
	if d > 0 {
		r.CancelAt(now)
	}
	return d
}

// Wait reports the current wait without consuming a token.
func (l *Limiter) Wait(key string, now time.Time) time.Duration {
	missing := 1 - l.get(key, now).TokensAt(now)
	if missing <= 0 {
		return 0
	}
	return time.Duration(missing / float64(l.limit) * float64(time.Second))
}
