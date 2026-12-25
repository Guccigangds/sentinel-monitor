package middleware

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l, now := NewLimiter(1, 2), time.Now()
	if l.Take("a", now) != 0 || l.Take("a", now) != 0 {
		t.Fatal("burst refused")
	}
	if w := l.Take("a", now); w <= 0 || w > time.Second {
		t.Errorf("wait = %s", w)
	}
	if l.Take("b", now) != 0 {
		t.Error("keys are not independent")
	}
	if l.Take("a", now.Add(time.Second)) != 0 {
		t.Error("token was not refilled")
	}
	if l.Wait("b", now) != 0 || l.Wait("b", now) != 0 {
		t.Error("Wait must not consume")
	}
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	l, now := NewLimiter(1, 1), time.Now()
	for i := range l.max + 500 {
		l.Take(strconv.Itoa(i), now)
	}
	if len(l.buckets) > l.max {
		t.Errorf("%d buckets", len(l.buckets))
	}
	l.Take("later", now.Add(time.Minute))
	if len(l.buckets) != 1 {
		t.Errorf("idle buckets kept: %d", len(l.buckets))
	}
}
