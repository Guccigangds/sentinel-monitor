package sender

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Guccigangds/sentinel-monitor/agent/internal/collector"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/identity"
)

func at(n int) Batch { return Batch{CollectedAt: time.Unix(int64(n), 0)} }

func TestBufferEvictsOldest(t *testing.T) {
	b := NewBuffer(2)
	if b.Push(at(1)) || b.Push(at(2)) || !b.Push(at(3)) {
		t.Error("eviction reported wrongly")
	}
	if x, _ := b.Peek(); !x.CollectedAt.Equal(at(2).CollectedAt) || b.Len() != 2 || b.Dropped() != 1 {
		t.Errorf("head %v len %d dropped %d", x.CollectedAt, b.Len(), b.Dropped())
	}
	b.Remove(at(1)) // evicted while in flight: must not remove another batch
	if b.Len() != 2 {
		t.Error("removed the wrong batch")
	}
	b.Remove(at(2))
	b.Remove(at(3))
	if _, ok := b.Peek(); ok {
		t.Error("buffer should be empty")
	}
}

func client(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "tok", "", 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSend(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		var b Batch
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil || r.Header.Get("Authorization") != "Bearer tok" ||
			r.URL.Path != "/api/v1/agent/metrics" || b.HostID != "h" || len(b.Metrics) != 1 || b.CollectedAt.Location() != time.UTC {
			w.WriteHeader(400)
		}
		_, _ = w.Write([]byte(`{"accepted":1,"rejected":0}`))
	})
	r, err := c.Send(context.Background(), Batch{HostID: "h", CollectedAt: time.Now().UTC(), Metrics: []collector.Metric{{Name: "x"}}})
	if err != nil || r.Accepted != 1 {
		t.Errorf("%+v %v", r, err)
	}
}

func TestErrorClassification(t *testing.T) {
	for status, want := range map[int]struct{ permanent, unauthorized bool }{
		400: {true, false}, 401: {false, true}, 403: {true, false}, 413: {true, false}, 422: {true, false},
		404: {false, false}, 429: {false, false}, 500: {false, false}, 503: {false, false}, 302: {false, false},
	} {
		c := client(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.Header().Set("Location", "http://127.0.0.1:1/")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"c","message":"m"}}`))
		})
		var e *StatusError
		if err := c.Heartbeat(context.Background()); !errors.As(err, &e) || e.Permanent() != want.permanent || e.Unauthorized() != want.unauthorized || e.Code != "c" || e.RetryAfter != 7*time.Second {
			t.Errorf("HTTP %d: %+v", status, err)
		}
	}
}

func TestTimeoutAndCancellation(t *testing.T) {
	c := client(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	start := time.Now()
	if err := c.Heartbeat(context.Background()); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("no timeout: %v after %s", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Heartbeat(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestRegisterRejectsForeignServer(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	if _, err := c.Register(context.Background(), identity.Info{}); err == nil {
		t.Error("accepted an answer without a host ID")
	}
}

func TestBadCAFile(t *testing.T) {
	if _, err := NewClient("https://x", "t", "/nonexistent", time.Second); err == nil {
		t.Error("missing CA file accepted")
	}
}
