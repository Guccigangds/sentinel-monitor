package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/config"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/testutil"
)

const (
	setupToken = "test-setup-token-0123"
	adminEmail = "admin@example.com"
	password   = "a long enough password"
)

type api struct {
	*testing.T
	app  *App
	pool *pgxpool.Pool
	url  string
	logs *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func newAPI(t *testing.T, env map[string]string) *api {
	t.Helper()
	pool := testutil.Pool(t)
	vars := map[string]string{
		"SENTINEL_DATABASE_URL": "unused", "SENTINEL_ENCRYPTION_KEY": "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=",
		"SENTINEL_SETUP_TOKEN": setupToken, "SENTINEL_COOKIE_SECURE": "false", "SENTINEL_LOG_LEVEL": "debug", "SENTINEL_LOGIN_RATE_PER_MINUTE": "100",
	}
	for k, v := range env {
		vars[k] = v
	}
	cfg, err := config.Load(func(k string) (string, bool) { v, ok := vars[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	app, err := Build(context.Background(), cfg, pool, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.Handler)
	t.Cleanup(func() { app.Hub.Close(); srv.Close() })
	return &api{T: t, app: app, pool: pool, url: srv.URL, logs: logs}
}

type client struct {
	a      *api
	http   *http.Client
	csrf   string
	bearer string
}

func (a *api) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{a: a, http: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

type obj = map[string]any

func (c *client) do(method, path string, body any) (int, obj) {
	c.a.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.a.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.a.url+path, r)
	if err != nil {
		c.a.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.a.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := obj{}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		c.a.Fatalf("%s %s: response is not JSON: %v", method, path, err)
	}
	return res.StatusCode, out
}

func (c *client) want(status int, method, path string, body any) obj {
	c.a.Helper()
	got, out := c.do(method, path, body)
	if got != status {
		c.a.Fatalf("%s %s = %d %v, want %d", method, path, got, out, status)
	}
	return out
}

func code(o obj) string {
	e, _ := o["error"].(obj)
	s, _ := e["code"].(string)
	return s
}

func (c *client) login(email string) *client {
	c.a.Helper()
	c.csrf = c.want(200, "POST", "/api/v1/auth/login", obj{"email": email, "password": password})["csrf_token"].(string)
	return c
}

func (a *api) admin() *client {
	a.Helper()
	c := a.client()
	c.want(201, "POST", "/api/v1/setup", obj{"setup_token": setupToken, "email": adminEmail, "display_name": "Admin", "password": password})
	return c.login(adminEmail)
}

func (a *api) agent(token string) *client {
	c := a.client()
	c.bearer = token
	return c
}

func info(machine string) obj {
	return obj{"machine_id": machine, "hostname": "box", "operating_system": "linux", "architecture": "amd64", "cpu_cores": 4, "agent_version": "1.0"}
}

func batch(hostID any, cpu float64) obj {
	return obj{"host_id": hostID, "agent_version": "1.0", "collected_at": time.Now().UTC(), "metrics": []obj{
		{"name": "system.cpu.utilization", "type": "gauge", "unit": "%", "value": cpu, "attributes": obj{"cpu": "total"}},
		{"name": "system.memory.utilization", "type": "gauge", "unit": "%", "value": 40},
	}}
}

func TestSetupAndSessionLifecycle(t *testing.T) {
	a := newAPI(t, nil)
	anon := a.client()
	if anon.want(200, "GET", "/api/v1/setup", nil)["setup_required"] != true {
		t.Error("setup must be required on an empty database")
	}
	in := obj{"setup_token": "wrong", "email": adminEmail, "display_name": "Admin", "password": password}
	anon.want(403, "POST", "/api/v1/setup", in)
	in["setup_token"], in["password"] = setupToken, "short"
	if out := anon.want(422, "POST", "/api/v1/setup", in); out["error"].(obj)["fields"].(obj)["password"] == nil {
		t.Error("missing field error")
	}
	c := a.admin()
	in["password"] = password
	anon.want(409, "POST", "/api/v1/setup", in)

	anon.want(401, "GET", "/api/v1/auth/me", nil)
	_, wrongPw := anon.do("POST", "/api/v1/auth/login", obj{"email": adminEmail, "password": "nope"})
	_, unknown := anon.do("POST", "/api/v1/auth/login", obj{"email": "ghost@example.com", "password": "nope"})
	if code(wrongPw) != "invalid_credentials" || code(unknown) != code(wrongPw) {
		t.Error("login errors reveal which accounts exist")
	}

	if u := c.want(200, "GET", "/api/v1/auth/me", nil)["user"].(obj); u["role"] != "admin" || u["password_hash"] != nil {
		t.Errorf("me = %v", u)
	}
	// CSRF: a valid cookie alone cannot change anything.
	token := c.csrf
	c.csrf = ""
	if _, out := c.do("POST", "/api/v1/hosts/enroll", obj{"display_name": "x"}); code(out) != "csrf_failed" {
		t.Errorf("CSRF check missing: %v", out)
	}
	c.csrf = token

	other := a.client().login(adminEmail)
	c.want(422, "POST", "/api/v1/auth/password", obj{"current_password": "wrong", "new_password": password + "2"})
	c.want(204, "POST", "/api/v1/auth/password", obj{"current_password": password, "new_password": password + "2"})
	other.want(401, "GET", "/api/v1/auth/me", nil) // other sessions end
	c.want(200, "GET", "/api/v1/auth/me", nil)

	c.want(204, "POST", "/api/v1/auth/logout", nil)
	c.want(401, "GET", "/api/v1/auth/me", nil)
	var sessions int
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Errorf("%d sessions survive logout (%v)", sessions, err)
	}
	for _, secret := range []string{password, token, "sentinel_session"} {
		if strings.Contains(a.logs.String(), secret) {
			t.Errorf("log contains %q", secret)
		}
	}
}

func TestCookieAttributes(t *testing.T) {
	a := newAPI(t, map[string]string{"SENTINEL_COOKIE_SECURE": "true"})
	a.client().want(201, "POST", "/api/v1/setup", obj{"setup_token": setupToken, "email": adminEmail, "display_name": "A", "password": password})
	res, err := http.Post(a.url+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"`+adminEmail+`","password":"`+password+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	ck := res.Cookies()[0]
	if ck.Name != "__Host-sentinel_session" || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" {
		t.Errorf("cookie = %+v", ck)
	}
	res2, err := http.Post(a.url+"/api/v1/auth/login", "text/plain", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res2.Body.Close()
	if res2.StatusCode != 415 {
		t.Errorf("non-JSON login = %d", res2.StatusCode)
	}
}

func TestSessionExpiry(t *testing.T) {
	a := newAPI(t, nil)
	c := a.admin()
	if _, err := a.pool.Exec(context.Background(), `UPDATE sessions SET expires_at = now()`); err != nil {
		t.Fatal(err)
	}
	c.want(401, "GET", "/api/v1/auth/me", nil)
}

func TestLoginRateLimit(t *testing.T) {
	a := newAPI(t, map[string]string{"SENTINEL_LOGIN_RATE_PER_MINUTE": "3"})
	c, limited := a.client(), 0
	for range 5 {
		if s, _ := c.do("POST", "/api/v1/auth/login", obj{"email": "x@example.com", "password": "y"}); s == 429 {
			limited++
		}
	}
	if limited != 2 {
		t.Errorf("%d requests limited, want 2", limited)
	}
}

func TestViewerCannotChangeAnything(t *testing.T) {
	a := newAPI(t, nil)
	admin := a.admin()
	admin.want(201, "POST", "/api/v1/users", obj{"email": "v@example.com", "display_name": "V", "password": password, "role": "viewer"})
	v := a.client().login("v@example.com")
	for _, p := range []string{"/hosts", "/metrics/summary", "/metrics/catalog", "/alerts", "/alerts/rules", "/alerts/events", "/settings/retention", "/system/info"} {
		v.want(200, "GET", "/api/v1"+p, nil)
	}
	id := "/00000000-0000-0000-0000-000000000001"
	for _, r := range [][2]string{
		{"POST", "/hosts/enroll"}, {"DELETE", "/hosts" + id}, {"POST", "/hosts" + id + "/agent/rotate"}, {"POST", "/hosts" + id + "/agent/revoke"},
		{"POST", "/alerts/rules"}, {"PUT", "/alerts/rules" + id}, {"DELETE", "/alerts/rules" + id}, {"POST", "/alerts/events" + id + "/acknowledge"},
		{"GET", "/notifications/channels"}, {"POST", "/notifications/channels"}, {"PUT", "/notifications/channels" + id},
		{"DELETE", "/notifications/channels" + id}, {"POST", "/notifications/channels" + id + "/test"},
		{"PUT", "/settings/retention"}, {"GET", "/users"}, {"POST", "/users"}, {"DELETE", "/users" + id}, {"GET", "/audit-logs"},
	} {
		if s, out := v.do(r[0], "/api/v1"+r[1], obj{}); s != 403 || code(out) != "admin_required" {
			t.Errorf("%s %s = %d %v", r[0], r[1], s, out)
		}
	}
	me := admin.want(200, "GET", "/api/v1/auth/me", nil)["user"].(obj)["id"].(string)
	admin.want(409, "DELETE", "/api/v1/users/"+me, nil)
}

func TestHostAndAgentLifecycle(t *testing.T) {
	a := newAPI(t, nil)
	c := a.admin()
	e := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "web-1"})
	token, id := e["agent_token"].(string), e["host_id"].(string)
	c.want(409, "POST", "/api/v1/hosts/enroll", obj{"display_name": "WEB-1"})
	c.want(422, "POST", "/api/v1/hosts/enroll", obj{"display_name": "  "})

	ag := a.agent(token)
	if ag.want(200, "POST", "/api/v1/agent/register", info("m1"))["host_id"] != id {
		t.Error("agent got a different host")
	}
	if r := ag.want(200, "POST", "/api/v1/agent/metrics", batch(id, 33)); r["accepted"] != 2.0 || r["rejected"] != 0.0 {
		t.Errorf("ingest = %v", r)
	}
	h := c.want(200, "GET", "/api/v1/hosts/"+id, nil)
	if h["status"] != "online" || h["cpu_percent"] != 33.0 || h["disk_percent"] != nil || h["agent_status"] != "active" || !strings.HasSuffix(h["last_seen_at"].(string), "Z") {
		t.Errorf("host = %v", h)
	}
	page := c.want(200, "GET", "/api/v1/hosts?search=web&status=online&sort=cpu&order=desc", nil)
	if page["pagination"].(obj)["total"] != 1.0 {
		t.Errorf("list = %v", page)
	}
	if n := c.want(200, "GET", "/api/v1/hosts?search=%25", nil)["pagination"].(obj)["total"]; n != 0.0 {
		t.Error("LIKE wildcards are not escaped")
	}
	c.want(400, "GET", "/api/v1/hosts?sort=id%3Bdrop+table+hosts", nil)
	q := c.want(200, "GET", "/api/v1/hosts/"+id+"/metrics?metric=system.cpu.utilization&attr[cpu]=total", nil)
	if s := q["series"].([]any); len(s) != 1 || s[0].(obj)["stats"].(obj)["current"] != 33.0 {
		t.Errorf("query = %v", q)
	}
	if n := len(c.want(200, "GET", "/api/v1/metrics/hosts/"+id, nil)["items"].([]any)); n != 2 {
		t.Errorf("snapshot has %d series", n)
	}
	c.want(200, "GET", "/api/v1/metrics/availability", nil)

	// A second host on the same machine is a duplicate registration.
	e2 := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "web-2"})
	ag2 := a.agent(e2["agent_token"].(string))
	if _, out := ag2.do("POST", "/api/v1/agent/register", info("m1")); code(out) != "machine_already_registered" {
		t.Errorf("duplicate machine: %v", out)
	}
	// Host ownership.
	if _, out := ag2.do("POST", "/api/v1/agent/metrics", batch(id, 1)); code(out) != "host_mismatch" {
		t.Errorf("foreign host: %v", out)
	}

	rot := c.want(200, "POST", "/api/v1/hosts/"+id+"/agent/rotate", nil)
	ag.want(401, "POST", "/api/v1/agent/heartbeat", nil)
	ag = a.agent(rot["agent_token"].(string))
	ag.want(200, "POST", "/api/v1/agent/heartbeat", nil)
	c.want(204, "POST", "/api/v1/hosts/"+id+"/agent/revoke", nil)
	ag.want(401, "POST", "/api/v1/agent/heartbeat", nil)
	c.want(409, "POST", "/api/v1/hosts/"+id+"/agent/revoke", nil)

	c.want(204, "DELETE", "/api/v1/hosts/"+id, nil)
	c.want(404, "GET", "/api/v1/hosts/"+id, nil)
	e3 := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "web-1"}) // name and machine are free again
	a.agent(e3["agent_token"].(string)).want(200, "POST", "/api/v1/agent/register", info("m1"))

	b, _ := json.Marshal(c.want(200, "GET", "/api/v1/audit-logs", nil))
	for _, action := range []string{"agent.enrolled", "agent.token_rotated", "agent.revoked", "host.deleted", "user.login"} {
		if !strings.Contains(string(b), action) {
			t.Errorf("audit log lacks %s", action)
		}
	}
	for _, s := range []string{token, rot["agent_token"].(string)} {
		if strings.Contains(string(b), s) || strings.Contains(a.logs.String(), s) {
			t.Error("agent token leaked into a log")
		}
	}
}

func TestAgentAPIRejectsBadInput(t *testing.T) {
	a := newAPI(t, map[string]string{"SENTINEL_MAX_BODY_BYTES": "4096"})
	c := a.admin()
	e := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "h"})
	ag, id := a.agent(e["agent_token"].(string)), e["host_id"]
	bad := batch(id, 101)
	bad["metrics"] = bad["metrics"].([]obj)[:1]
	if _, out := ag.do("POST", "/api/v1/agent/metrics", bad); code(out) != "all_metrics_rejected" {
		t.Errorf("%v", out)
	}
	mixed := ag.want(200, "POST", "/api/v1/agent/metrics", batch(id, 101))
	if mixed["accepted"] != 1.0 || mixed["rejected"] != 1.0 {
		t.Errorf("partial batch = %v", mixed)
	}
	ag.want(400, "POST", "/api/v1/agent/metrics", obj{"host_id": 5})
	ag.want(413, "POST", "/api/v1/agent/metrics", obj{"agent_version": strings.Repeat("x", 5000)})
	// Browser sessions and agent tokens are not interchangeable.
	c.want(401, "POST", "/api/v1/agent/metrics", batch(id, 1))
	ag.want(401, "GET", "/api/v1/hosts", nil)
	limited := false
	for range 30 {
		s, _ := a.agent("snt_"+strings.Repeat("0", 64)).do("POST", "/api/v1/agent/heartbeat", nil)
		limited = limited || s == 429
	}
	if !limited {
		t.Error("token guessing is not throttled")
	}
}

func TestHealthAndErrorFormat(t *testing.T) {
	a := newAPI(t, nil)
	c := a.client()
	c.want(200, "GET", "/health", nil)
	c.want(200, "GET", "/health/live", nil)
	c.want(200, "GET", "/health/ready", nil)
	if out := c.want(404, "GET", "/api/v1/nope", nil); code(out) != "not_found" || out["error"].(obj)["request_id"] == "" {
		t.Errorf("%v", out)
	}
	c.want(405, "DELETE", "/health", nil)
	admin := a.admin()
	admin.want(400, "GET", "/api/v1/hosts/not-a-uuid", nil)
	a.pool.Close()
	c.want(200, "GET", "/health/live", nil)
	c.want(503, "GET", "/health/ready", nil)
	out := admin.want(500, "GET", "/api/v1/hosts", nil)
	if b, _ := json.Marshal(out); strings.Contains(string(b), "pool") {
		t.Errorf("internal detail exposed: %s", b)
	}
}

func TestCORSAllowlist(t *testing.T) {
	a := newAPI(t, map[string]string{"SENTINEL_ALLOWED_ORIGINS": "https://ok.example"})
	for origin, want := range map[string]string{"https://ok.example": "https://ok.example", "https://evil.example": ""} {
		req, _ := http.NewRequest("OPTIONS", a.url+"/api/v1/auth/login", nil)
		req.Header.Set("Origin", origin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if got := res.Header.Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("%s: %q", origin, got)
		}
	}
}

func TestEventStream(t *testing.T) {
	a := newAPI(t, nil)
	c := a.admin()
	a.client().want(401, "GET", "/api/v1/events/stream", nil)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", a.url+"/api/v1/events/stream", nil)
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := bufio.NewScanner(res.Body)
	waitFor := func(event string) {
		t.Helper()
		for lines.Scan() {
			if lines.Text() == "event: "+event {
				return
			}
		}
		t.Fatalf("stream ended before %s: %v", event, lines.Err())
	}
	waitFor("ready")
	e := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "h"})
	waitFor("hosts.changed")
	ag := a.agent(e["agent_token"].(string))
	ag.want(200, "POST", "/api/v1/agent/metrics", batch(e["host_id"], 1))
	waitFor("host.status")
	waitFor("metrics.updated")
	cancel()
	for range 50 {
		if a.app.Hub.Count() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("disconnected client was not released")
}

func (a *api) job(name string) {
	a.Helper()
	for _, j := range a.app.Jobs {
		if j.Name == name {
			if err := j.Run(context.Background()); err != nil {
				a.Fatalf("%s: %v", name, err)
			}
			return
		}
	}
	a.Fatalf("no job %s", name)
}

func TestOfflineDetectionNotifiesOnce(t *testing.T) {
	a := newAPI(t, map[string]string{"SENTINEL_HOST_OFFLINE_AFTER": "5s"})
	c, ctx := a.admin(), context.Background()
	c.want(201, "POST", "/api/v1/notifications/channels", obj{"name": "ops", "type": "discord", "enabled": true, "notify_host_status": true,
		"webhook_url": "https://discord.com/api/webhooks/1/SECRETHOOK"})
	e := c.want(201, "POST", "/api/v1/hosts/enroll", obj{"display_name": "h"})
	ag := a.agent(e["agent_token"].(string))
	ag.want(200, "POST", "/api/v1/agent/heartbeat", nil)
	status := func() any { return c.want(200, "GET", "/api/v1/hosts/"+e["host_id"].(string)+"/status", nil)["status"] }

	if _, err := a.pool.Exec(ctx, `UPDATE hosts SET last_seen_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	a.job("host-monitor")
	if status() != "online" {
		t.Error("host marked offline during the startup grace period")
	}
	time.Sleep(5100 * time.Millisecond)
	a.job("host-monitor")
	a.job("host-monitor")
	if status() != "offline" {
		t.Error("host not marked offline")
	}
	ag.want(200, "POST", "/api/v1/agent/heartbeat", nil)
	ag.want(200, "POST", "/api/v1/agent/heartbeat", nil)
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries`).Scan(&n); err != nil || n != 2 || status() != "online" {
		t.Errorf("%d deliveries, want one offline and one online (%v)", n, err)
	}
	b, _ := json.Marshal(c.want(200, "GET", "/api/v1/notifications/channels", nil))
	if strings.Contains(string(b), "SECRETHOOK") || strings.Contains(a.logs.String(), "SECRETHOOK") {
		t.Error("webhook URL exposed")
	}
}

func TestSettings(t *testing.T) {
	a := newAPI(t, nil)
	c := a.admin()
	if c.want(200, "GET", "/api/v1/settings/retention", nil)["raw_days"] != 7.0 {
		t.Error("default retention is not 7 days")
	}
	c.want(422, "PUT", "/api/v1/settings/retention", obj{"raw_days": 0})
	c.want(200, "PUT", "/api/v1/settings/retention", obj{"raw_days": 30})
	if c.want(200, "GET", "/api/v1/settings/retention", nil)["raw_days"] != 30.0 {
		t.Error("retention not saved")
	}
	a.job("retention")
	a.job("housekeeping")
}

func TestRunnerStopsAndSurvivesPanics(t *testing.T) {
	runs := make(chan struct{}, 100)
	r := Start(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), Job{Name: "x", Every: 5 * time.Millisecond, Timeout: time.Second, Run: func(context.Context) error {
		runs <- struct{}{}
		panic("boom")
	}})
	<-runs
	<-runs
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.Stop(ctx); err != nil {
		t.Error(err)
	}
}
