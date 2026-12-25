// Package service runs the agent: one goroutine collects on a fixed schedule,
// another delivers, and a bounded buffer sits between them so that network
// trouble never delays collection.
package service

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/Guccigangds/sentinel-monitor/agent/internal/collector"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/identity"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/sender"
)

// Collector takes one reading.
type Collector interface {
	Collect(ctx context.Context) (time.Time, []collector.Metric, error)
}

// Backend is the agent API.
type Backend interface {
	Register(ctx context.Context, i identity.Info) (string, error)
	Heartbeat(ctx context.Context) error
	Send(ctx context.Context, b sender.Batch) (sender.Result, error)
}

// Timing holds the schedule; tests shorten it.
type Timing struct {
	Interval  time.Duration
	Heartbeat time.Duration // send a heartbeat after this long without a delivery
	RetryMin  time.Duration
	RetryMax  time.Duration
	Flush     time.Duration // final delivery attempt on shutdown
}

// DefaultTiming derives the schedule from the collection interval.
func DefaultTiming(interval time.Duration) Timing {
	return Timing{Interval: interval, Heartbeat: 15 * time.Second, RetryMin: time.Second, RetryMax: time.Minute, Flush: 5 * time.Second}
}

// Agent ties collection and delivery together.
type Agent struct {
	col     Collector
	backend Backend
	info    identity.Info
	buf     *sender.Buffer
	timing  Timing
	log     *slog.Logger
}

// New creates an agent buffering at most bufferSize batches.
func New(col Collector, backend Backend, info identity.Info, bufferSize int, timing Timing, log *slog.Logger) *Agent {
	return &Agent{col: col, backend: backend, info: info, buf: sender.NewBuffer(bufferSize), timing: timing, log: log}
}

// Run blocks until ctx is cancelled, then flushes what it can.
func (a *Agent) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { a.collectLoop(ctx) })
	var hostID string
	wg.Go(func() { hostID = a.deliverLoop(ctx) })
	wg.Wait()
	// Only now is the last reading certain to be in the buffer.
	a.flush(hostID)
}

func (a *Agent) collectLoop(ctx context.Context) {
	t := time.NewTicker(a.timing.Interval)
	defer t.Stop()
	for ctx.Err() == nil {
		a.collect(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *Agent) collect(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, max(a.timing.Interval, 2*time.Second))
	defer cancel()
	at, metrics, err := a.col.Collect(cctx)
	if err != nil && ctx.Err() != nil {
		return // cut short by shutdown; a complete reading is still kept
	}
	if err != nil {
		a.log.Warn("some metrics could not be collected", "error", err)
	}
	if len(metrics) == 0 {
		return
	}
	b := sender.Batch{AgentVersion: a.info.AgentVersion, CollectedAt: at.UTC().Truncate(time.Millisecond), Metrics: metrics}
	if a.buf.Push(b) {
		a.log.Warn("send buffer is full, dropped the oldest batch", "dropped_total", a.buf.Dropped())
	}
	a.log.Debug("collected", "metrics", len(metrics), "buffered", a.buf.Len())
}

// deliverLoop registers, then sends batches in order. A failed batch stays at
// the head of the buffer until it is delivered, refused or evicted. It returns
// the host ID, empty if the agent is not registered.
func (a *Agent) deliverLoop(ctx context.Context) string {
	hostID := ""
	failures := 0
	lastContact := time.Now()
	beat := time.NewTicker(a.timing.Heartbeat / 3)
	defer beat.Stop()
	for ctx.Err() == nil {
		var err error
		b, pending := a.buf.Peek()
		switch {
		case hostID == "":
			if hostID, err = a.backend.Register(ctx, a.info); err == nil {
				a.log.Info("registered with server", "host_id", hostID)
			}
		case pending:
			b.HostID = hostID
			err = a.send(ctx, b)
		case time.Since(lastContact) >= a.timing.Heartbeat:
			err = a.backend.Heartbeat(ctx)
		default:
			select {
			case <-ctx.Done():
			case <-a.buf.Ready():
			case <-beat.C:
			}
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if err == nil {
			if failures > 0 {
				a.log.Info("connection restored", "failed_attempts", failures, "buffered", a.buf.Len())
			}
			failures, lastContact = 0, time.Now()
			continue
		}
		failures++
		wait := a.retryDelay(failures, err)
		var se *sender.StatusError
		if errors.As(err, &se) && se.Unauthorized() {
			// Not fatal: the token may be restored, and exiting would only
			// make a service manager restart us in a loop.
			hostID = ""
			wait = a.timing.RetryMax
			a.log.Error("the server rejected the agent token; it may have been revoked or rotated", "retry_in", wait.String())
		} else {
			a.log.Warn("could not reach server", "error", err, "attempt", failures, "retry_in", wait.String(), "buffered", a.buf.Len())
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return hostID
}

// send delivers one batch. It returns nil when the batch is finished with,
// including when the server refused it for good.
func (a *Agent) send(ctx context.Context, b sender.Batch) error {
	res, err := a.backend.Send(ctx, b)
	var se *sender.StatusError
	if errors.As(err, &se) && se.Permanent() {
		a.log.Error("the server refused a batch, discarding it", "error", err, "collected_at", b.CollectedAt, "metrics", len(b.Metrics))
		a.buf.Remove(b)
		return nil
	}
	if err != nil {
		return err
	}
	a.buf.Remove(b)
	if res.Rejected > 0 {
		a.log.Warn("the server rejected some metrics", "rejected", res.Rejected, "accepted", res.Accepted, "details", res.Errors)
	}
	a.log.Debug("delivered", "accepted", res.Accepted, "buffered", a.buf.Len())
	return nil
}

// retryDelay is exponential with full jitter over the upper half, so a fleet
// does not reconnect in lockstep. The server's Retry-After sets a minimum.
func (a *Agent) retryDelay(failures int, err error) time.Duration {
	d := min(a.timing.RetryMin<<min(failures-1, 16), a.timing.RetryMax)
	d = d/2 + rand.N(d/2+1) // #nosec G404 -- jitter
	var se *sender.StatusError
	if errors.As(err, &se) {
		d = max(d, se.RetryAfter)
	}
	return d
}

func (a *Agent) flush(hostID string) {
	n := a.buf.Len()
	if n == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.timing.Flush)
	defer cancel()
	for hostID != "" && ctx.Err() == nil {
		b, ok := a.buf.Peek()
		if !ok {
			return
		}
		b.HostID = hostID
		if err := a.send(ctx, b); err != nil {
			break
		}
	}
	if left := a.buf.Len(); left > 0 {
		a.log.Warn("stopping with undelivered batches", "lost", left)
	}
}
