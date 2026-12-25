package notification

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/testutil"
)

const path = "/api/webhooks/123/SECRET-token"

func TestWebhookURLValidation(t *testing.T) {
	d := NewDiscord([]string{"discord.com"}, []string{"sink:9000"})
	for u, ok := range map[string]bool{
		"https://discord.com" + path:               true,
		"https://discord.com/api/v10/webhooks/1/a": true,
		"http://sink:9000" + path:                  true,
		"http://discord.com" + path:                false,
		"https://sink:9000" + path:                 false,
		"https://evil.example" + path:              false,
		"https://discord.com.evil.io" + path:       false,
		"https://u:p@discord.com" + path:           false,
		"https://discord.com/api/users/@me":        false,
		"https://discord.com" + path + "?x=1":      false,
		"http://169.254.169.254/latest":            false,
		"":                                         false,
	} {
		if got := d.ValidateURL(u) == ""; got != ok {
			t.Errorf("%s: valid=%v, want %v", u, got, ok)
		}
	}
}

func TestSendNeverLeaksTheURLAndNeverPings(t *testing.T) {
	d := NewDiscord(nil, nil)
	if err := d.Send(context.Background(), "http://127.0.0.1:1"+path, Message{}); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _ = json.NewDecoder(r.Body).Decode(&body) }))
	defer srv.Close()
	if err := d.Send(context.Background(), srv.URL+path, Message{Title: "@everyone " + strings.Repeat("x", 400), At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if p := body["allowed_mentions"].(map[string]any)["parse"].([]any); len(p) != 0 {
		t.Error("mentions allowed")
	}
	if title := body["embeds"].([]any)[0].(map[string]any)["title"].(string); len([]rune(title)) != 256 {
		t.Errorf("title length %d", len([]rune(title)))
	}
}

func TestSendClassifiesFailures(t *testing.T) {
	for _, tc := range []struct {
		status    int
		permanent bool
		retry     time.Duration
	}{{404, true, 0}, {500, false, 0}, {429, false, 2500 * time.Millisecond}, {302, true, 0}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "2.5")
			w.Header().Set("Location", "http://127.0.0.1:1/")
			w.WriteHeader(tc.status)
		}))
		err := NewDiscord(nil, nil).Send(context.Background(), srv.URL+path, Message{})
		srv.Close()
		var de *deliveryError
		if !errors.As(err, &de) || de.permanent != tc.permanent || de.retryAfter != tc.retry {
			t.Errorf("HTTP %d: %+v", tc.status, err)
		}
	}
}

func TestVault(t *testing.T) {
	v, err := NewVault(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := v.Seal([]byte("secret"), []byte("a"))
	if strings.Contains(string(sealed), "secret") {
		t.Error("not encrypted")
	}
	if p, err := v.Open(sealed, []byte("a")); err != nil || string(p) != "secret" {
		t.Errorf("%q %v", p, err)
	}
	if _, err := v.Open(sealed, []byte("b")); err == nil {
		t.Error("ciphertext moved between channels must not open")
	}
	if _, err := v.Open([]byte("x"), nil); err == nil {
		t.Error("short ciphertext accepted")
	}
}

func TestDeliveryRetriesAndDeduplicates(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	var hits, fail atomic.Int32
	fail.Store(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if fail.Add(-1) >= 0 {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	v, _ := NewVault(make([]byte, 32))
	s := NewService(pool, v, NewDiscord(nil, []string{strings.TrimPrefix(srv.URL, "http://")}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.backoff = func(int) time.Duration { return 0 }

	ch, err := s.Create(ctx, Input{Name: "ops", Type: "discord", WebhookURL: srv.URL + path, Enabled: true}, audit.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT configuration FROM notification_channels`).Scan(&raw); err != nil || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("webhook stored in clear text (%v)", err)
	}
	if b, _ := json.Marshal(ch); strings.Contains(string(b), "webhook") {
		t.Errorf("API view exposes the webhook: %s", b)
	}
	for range 3 { // the same transition announced repeatedly
		if err := s.Enqueue(ctx, pool, "alert:1:firing", false, Message{Title: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Enqueue(ctx, pool, "host:1", true, Message{}); err != nil { // channel opted out of host status
		t.Fatal(err)
	}
	for range 5 {
		if _, err := s.DeliverDue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 3 {
		t.Errorf("webhook called %d times, want 2 failures + 1 success", hits.Load())
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].LastStatus == nil || *list[0].LastStatus != "sent" {
		t.Errorf("list = %+v, %v", list, err)
	}
	// Updating without a URL keeps the stored one working.
	if _, err := s.Update(ctx, ch.ID, Input{Name: "ops2", Type: "discord", Enabled: true}, audit.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, ch.ID); err != nil {
		t.Errorf("test after rename: %v", err)
	}
}

func TestDeliveryGivesUp(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	v, _ := NewVault(make([]byte, 32))
	s := NewService(pool, v, NewDiscord(nil, []string{strings.TrimPrefix(srv.URL, "http://")}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.backoff = func(int) time.Duration { return 0 }
	if _, err := s.Create(ctx, Input{Name: "ops", Type: "discord", WebhookURL: srv.URL + path, Enabled: true}, audit.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, pool, "k", false, Message{}); err != nil {
		t.Fatal(err)
	}
	for range maxAttempts + 3 {
		if _, err := s.DeliverDue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var status, lastErr string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT status, attempts, last_error FROM notification_deliveries`).Scan(&status, &attempts, &lastErr); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != maxAttempts || !strings.Contains(lastErr, "503") {
		t.Errorf("%s after %d: %s", status, attempts, lastErr)
	}
}

func TestBackoffIsBounded(t *testing.T) {
	for a := 1; a < 100; a++ {
		if d := backoff(a); d < 2*time.Second || d > 10*time.Minute {
			t.Fatalf("backoff(%d) = %s", a, d)
		}
	}
}
