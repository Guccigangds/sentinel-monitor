package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Guccigangds/sentinel-monitor/agent/internal/collector"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/identity"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/sender"
)

type ticking struct{ n int }

func (c *ticking) Collect(context.Context) (time.Time, []collector.Metric, error) {
	c.n++
	return time.Unix(int64(c.n), 0), []collector.Metric{{Name: "m", Value: float64(c.n)}}, nil
}

type silent struct{}

func (silent) Collect(context.Context) (time.Time, []collector.Metric, error) {
	return time.Now(), nil, errors.New("nothing readable")
}

type backend struct {
	mu         sync.Mutex
	fail       func(attempt int) error
	attempts   int
	registered int
	beats      int
	got        []int64
}

func (b *backend) Register(context.Context, identity.Info) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.registered++
	return "host", nil
}

func (b *backend) Heartbeat(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.beats++
	return nil
}

func (b *backend) Send(_ context.Context, x sender.Batch) (sender.Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attempts++
	if b.fail != nil {
		if err := b.fail(b.attempts); err != nil {
			return sender.Result{}, err
		}
	}
	if x.HostID != "host" {
		return sender.Result{}, errors.New("no host ID")
	}
	b.got = append(b.got, x.CollectedAt.Unix())
	return sender.Result{Accepted: 1}, nil
}

func fast() Timing {
	return Timing{Interval: 5 * time.Millisecond, Heartbeat: 20 * time.Millisecond, RetryMin: 2 * time.Millisecond, RetryMax: 10 * time.Millisecond, Flush: time.Second}
}

func run(t *testing.T, c Collector, b *backend, size int, d time.Duration) *Agent {
	t.Helper()
	a := New(c, b, identity.Info{AgentVersion: "t"}, size, fast(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(d + 3*time.Second):
		t.Fatal("agent did not stop after cancellation")
	}
	return a
}

func consecutive(t *testing.T, got []int64) {
	t.Helper()
	for i, v := range got {
		if v != int64(i+1) {
			t.Fatalf("batches lost or reordered: %v", got)
		}
	}
}

func TestOutageLosesNothingWithinTheBuffer(t *testing.T) {
	b := &backend{fail: func(n int) error {
		if n <= 10 {
			return errors.New("connection refused")
		}
		return nil
	}}
	c := &ticking{}
	run(t, c, b, 1000, 400*time.Millisecond)
	consecutive(t, b.got)
	if len(b.got) != c.n || c.n < 10 {
		t.Errorf("delivered %d of %d", len(b.got), c.n)
	}
}

func TestLongOutageKeepsNewest(t *testing.T) {
	b := &backend{fail: func(int) error { return errors.New("down") }}
	c := &ticking{}
	a := run(t, c, b, 5, 300*time.Millisecond)
	if a.buf.Len() != 5 || a.buf.Dropped() != uint64(c.n-5) {
		t.Errorf("collected %d, kept %d, dropped %d", c.n, a.buf.Len(), a.buf.Dropped())
	}
}

func TestRefusedBatchDoesNotBlockTheQueue(t *testing.T) {
	b := &backend{fail: func(n int) error {
		if n == 1 {
			return &sender.StatusError{Status: 422}
		}
		return nil
	}}
	run(t, &ticking{}, b, 100, 200*time.Millisecond)
	if len(b.got) == 0 || b.got[0] != 2 {
		t.Errorf("got %v", b.got)
	}
}

func TestRevokedTokenRecovers(t *testing.T) {
	b := &backend{fail: func(n int) error {
		if n <= 3 {
			return &sender.StatusError{Status: 401}
		}
		return nil
	}}
	run(t, &ticking{}, b, 1000, 400*time.Millisecond)
	consecutive(t, b.got)
	if b.registered < 4 || len(b.got) == 0 {
		t.Errorf("registered %d times, delivered %d", b.registered, len(b.got))
	}
}

func TestHeartbeatWhenNothingIsDelivered(t *testing.T) {
	b := &backend{}
	run(t, silent{}, b, 10, 300*time.Millisecond)
	if b.beats < 3 || b.attempts != 0 {
		t.Errorf("%d heartbeats, %d batches", b.beats, b.attempts)
	}
}

func TestRetryDelay(t *testing.T) {
	a := &Agent{timing: DefaultTiming(5 * time.Second)}
	for n := 1; n < 200; n++ {
		if d := a.retryDelay(n, errors.New("x")); d < 500*time.Millisecond || d > time.Minute {
			t.Fatalf("attempt %d waits %s", n, d)
		}
	}
	if d := a.retryDelay(1, &sender.StatusError{Status: 429, RetryAfter: 2 * time.Minute}); d != 2*time.Minute {
		t.Errorf("Retry-After ignored: %s", d)
	}
}
