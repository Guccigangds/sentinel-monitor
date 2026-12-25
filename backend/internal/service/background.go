// Package service runs the backend's periodic work.
package service

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Job is a task repeated at a fixed interval. Runs of one job never overlap.
type Job struct {
	Name    string
	Every   time.Duration
	Timeout time.Duration
	Run     func(ctx context.Context) error
}

// Runner owns one goroutine per job.
type Runner struct {
	wg     sync.WaitGroup
	cancel context.CancelFunc
}

// Start launches the jobs; each runs once immediately.
func Start(parent context.Context, log *slog.Logger, jobs ...Job) *Runner {
	ctx, cancel := context.WithCancel(parent)
	r := &Runner{cancel: cancel}
	for _, j := range jobs {
		r.wg.Go(func() {
			t := time.NewTicker(j.Every)
			defer t.Stop()
			for {
				runOnce(ctx, log, j)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		})
	}
	return r
}

func runOnce(parent context.Context, log *slog.Logger, j Job) {
	ctx, cancel := context.WithTimeout(parent, j.Timeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			log.Error("background job panicked", "job", j.Name, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	if err := j.Run(ctx); err != nil && parent.Err() == nil {
		log.Error("background job failed", "job", j.Name, "error", err)
	}
}

// Stop cancels all jobs and waits for them, or for ctx.
func (r *Runner) Stop(ctx context.Context) error {
	r.cancel()
	done := make(chan struct{})
	go func() { r.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
