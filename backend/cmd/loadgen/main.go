// Command loadgen simulates agents and dashboard viewers against a running
// Sentinel server and reports latencies as JSON. The metric values it sends are
// synthetic: point it only at disposable installations (see scripts/bench.mjs).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"
)

type recorder struct {
	mu      sync.Mutex
	samples map[string][]float64
	errors  map[string]int
	points  int
	rejects int
}

func (r *recorder) add(kind string, d time.Duration, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.errors[kind+": "+err.Error()]++
		return
	}
	r.samples[kind] = append(r.samples[kind], float64(d.Microseconds())/1000)
}

type summary struct {
	Requests int     `json:"requests"`
	P50      float64 `json:"p50_ms"`
	P95      float64 `json:"p95_ms"`
	P99      float64 `json:"p99_ms"`
	Max      float64 `json:"max_ms"`
}

func summarize(v []float64) summary {
	slices.Sort(v)
	at := func(q float64) float64 { return v[min(len(v)-1, int(math.Ceil(q*float64(len(v))))-1)] }
	return summary{len(v), at(0.50), at(0.95), at(0.99), v[len(v)-1]}
}

type client struct {
	base    string
	http    *http.Client
	headers http.Header
}

func (c *client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	req.Header = c.headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("transport failure")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return errors.New("transport failure")
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

type metric struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Value      float64           `json:"value"`
	Unit       string            `json:"unit"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// sample builds what a 16-core machine with two disks and three network
// interfaces reports.
func sample(n int, t time.Time) []metric {
	wave := 50 + 40*math.Sin(float64(t.Unix())/300+float64(n))
	up := float64(t.Unix() % 10_000_000)
	const gib = 1 << 30
	type a = map[string]string
	g := func(name, unit string, v float64, at a) metric { return metric{name, "gauge", v, unit, at} }
	out := []metric{
		g("system.cpu.utilization", "%", wave, a{"cpu": "total"}),
		g("system.memory.utilization", "%", wave/2+30, nil),
		g("system.memory.usage", "By", wave*gib/10, a{"state": "used"}),
		g("system.memory.usage", "By", (100-wave)*gib/10, a{"state": "available"}),
		g("system.memory.limit", "By", 16*gib, nil),
		g("system.network.throughput", "By/s", wave*10_000, a{"direction": "receive"}),
		g("system.network.throughput", "By/s", wave*4_000, a{"direction": "transmit"}),
		g("system.uptime", "s", up, nil),
	}
	for i := range 16 {
		out = append(out, g("system.cpu.utilization", "%", math.Mod(wave+float64(i*7), 100), a{"cpu": strconv.Itoa(i)}))
	}
	for _, m := range []string{"/", "/data"} {
		out = append(out,
			g("system.filesystem.utilization", "%", 60, a{"mountpoint": m}),
			g("system.filesystem.usage", "By", 60*gib, a{"mountpoint": m, "state": "used"}),
			g("system.filesystem.usage", "By", 40*gib, a{"mountpoint": m, "state": "free"}),
			g("system.filesystem.limit", "By", 100*gib, a{"mountpoint": m}))
	}
	for _, d := range []string{"eth0", "eth1", "wlan0"} {
		for _, dir := range []string{"receive", "transmit"} {
			at := a{"device": d, "direction": dir}
			out = append(out,
				metric{"system.network.io", "counter", up * 10_000, "By", at},
				metric{"system.network.packets", "counter", up * 20, "{packet}", at},
				metric{"system.network.errors", "counter", 0, "{error}", at})
		}
	}
	return out
}

type agent struct {
	*client
	n      int
	hostID string
}

func (a *agent) send(ctx context.Context, rec *recorder, t time.Time) {
	batch := map[string]any{"host_id": a.hostID, "agent_version": "loadgen", "collected_at": t, "metrics": sample(a.n, t)}
	var res struct{ Accepted, Rejected int }
	start := time.Now()
	err := a.call(ctx, http.MethodPost, "/agent/metrics", batch, &res)
	if ctx.Err() != nil {
		return
	}
	rec.add("ingest", time.Since(start), err)
	rec.mu.Lock()
	rec.points += res.Accepted
	rec.rejects += res.Rejected
	rec.mu.Unlock()
}

// dashboard performs the requests of one overview refresh.
func dashboard(ctx context.Context, c *client, rec *recorder, window time.Duration) {
	now := time.Now().UTC()
	span := url.Values{"start": {now.Add(-window).Format(time.RFC3339)}, "end": {now.Format(time.RFC3339)}}
	q := func(metric, agg string, extra ...string) string {
		v := url.Values{"metric": {metric}, "agg": {agg}, "group_by": {"none"}, "start": span["start"], "end": span["end"]}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i], extra[i+1])
		}
		return "/metrics/query?" + v.Encode()
	}
	for _, r := range [][2]string{
		{"summary", "/metrics/summary"},
		{"hosts", "/hosts?page_size=10"},
		{"chart", q("system.cpu.utilization", "avg")},
		{"chart", q("system.cpu.utilization", "max")},
		{"chart", q("system.memory.utilization", "avg")},
		{"chart", q("system.memory.utilization", "max")},
		{"chart", q("system.network.throughput", "sum", "attr[direction]", "receive")},
		{"chart", q("system.network.throughput", "sum", "attr[direction]", "transmit")},
		{"availability", "/metrics/availability?" + span.Encode()},
		{"alerts", "/alerts"},
	} {
		start := time.Now()
		err := c.call(ctx, http.MethodGet, r[1], nil, nil)
		if ctx.Err() != nil {
			return
		}
		rec.add(r[0], time.Since(start), err)
	}
}

func every(ctx context.Context, d time.Duration, fn func(time.Time)) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			fn(now)
		}
	}
}

func run() error {
	base := flag.String("url", "http://localhost:8090", "server address")
	agents := flag.Int("agents", 10, "simulated agents")
	viewers := flag.Int("viewers", 2, "simulated open dashboards")
	interval := flag.Duration("interval", 5*time.Second, "collection and refresh interval")
	duration := flag.Duration("duration", time.Minute, "length of the run")
	burst := flag.Bool("burst", false, "send without pauses, to find the maximum rate")
	prefix := flag.String("prefix", "load", "host name prefix")
	flag.Parse()

	setup, cancelSetup := context.WithTimeout(context.Background(), time.Minute)
	defer cancelSetup()
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = *agents + *viewers
	admin := &client{*base, &http.Client{Transport: tr, Jar: jar, Timeout: 30 * time.Second}, http.Header{}}
	var session struct {
		CSRF string `json:"csrf_token"`
	}
	if err := admin.call(setup, http.MethodPost, "/auth/login",
		map[string]string{"email": os.Getenv("LOADGEN_EMAIL"), "password": os.Getenv("LOADGEN_PASSWORD")}, &session); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	admin.headers.Set("X-CSRF-Token", session.CSRF)

	fleet := make([]*agent, *agents)
	for i := range fleet {
		name := fmt.Sprintf("%s-%02d", *prefix, i+1)
		var e struct {
			Token string `json:"agent_token"`
		}
		if err := admin.call(setup, http.MethodPost, "/hosts/enroll", map[string]string{"display_name": name}, &e); err != nil {
			return fmt.Errorf("enroll: %w", err)
		}
		a := &agent{client: &client{*base, &http.Client{Transport: tr, Timeout: 30 * time.Second}, http.Header{"Authorization": {"Bearer " + e.Token}}}, n: i}
		var reg struct {
			HostID string `json:"host_id"`
		}
		if err := a.call(setup, http.MethodPost, "/agent/register", map[string]any{
			"machine_id": "loadgen-" + name, "hostname": name, "operating_system": "linux", "platform_version": "simulated",
			"architecture": "amd64", "cpu_cores": 16, "agent_version": "loadgen"}, &reg); err != nil {
			return fmt.Errorf("register: %w", err)
		}
		a.hostID = reg.HostID
		fleet[i] = a
	}

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	rec := &recorder{samples: map[string][]float64{}, errors: map[string]int{}}
	start := time.Now()
	var wg sync.WaitGroup
	for _, a := range fleet {
		wg.Go(func() {
			if *burst {
				// Distinct past timestamps, since the present cannot hold them all.
				for t := time.Now().Add(-55 * time.Minute); ctx.Err() == nil; t = t.Add(100 * time.Millisecond) {
					a.send(ctx, rec, t)
				}
				return
			}
			// Agents start at different moments, so theirs do too.
			time.Sleep(*interval * time.Duration(a.n) / time.Duration(len(fleet)))
			every(ctx, *interval, func(t time.Time) { a.send(ctx, rec, t) })
		})
	}
	for range *viewers {
		wg.Go(func() { every(ctx, *interval, func(time.Time) { dashboard(ctx, admin, rec, time.Hour) }) })
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()

	latency := map[string]summary{}
	for k, v := range rec.samples {
		latency[k] = summarize(v)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{
		"agents": *agents, "viewers": *viewers, "interval_seconds": interval.Seconds(), "burst": *burst,
		"duration_seconds": math.Round(elapsed), "metrics_per_batch": len(sample(0, time.Now())),
		"points_accepted": rec.points, "points_rejected": rec.rejects, "points_per_second": math.Round(float64(rec.points) / elapsed),
		"latency": latency, "errors": rec.errors,
	})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(1)
	}
}
