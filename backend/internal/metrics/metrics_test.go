package metrics

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/testutil"
)

var limits = Limits{MaxBatch: 100, MaxSeries: 8, MaxAge: time.Hour, MaxFutureSkew: time.Minute}

func val(v float64) *float64 { return &v }

func cpu(v float64) Sample {
	return Sample{Name: "system.cpu.utilization", Type: Gauge, Unit: "%", Value: val(v), Attributes: map[string]string{"cpu": "total"}}
}

func netIO(device, dir string, v float64) Sample {
	return Sample{Name: "system.network.io", Type: Counter, Unit: "By", Value: val(v), Attributes: map[string]string{"device": device, "direction": dir}}
}

func TestCheckSample(t *testing.T) {
	mut := func(f func(*Sample)) Sample { s := cpu(50); f(&s); return s }
	for name, tc := range map[string]struct {
		s    Sample
		want string
	}{
		"valid":             {cpu(50), ""},
		"zero is valid":     {cpu(0), ""},
		"unknown metric":    {mut(func(s *Sample) { s.Name = "my.metric" }), "unknown metric"},
		"synthetic metric":  {Sample{Name: HeartbeatAge, Type: Gauge, Unit: "s", Value: val(1)}, "unknown metric"},
		"wrong type":        {mut(func(s *Sample) { s.Type = Counter }), "type must be"},
		"wrong unit":        {mut(func(s *Sample) { s.Unit = "1" }), "unit must be"},
		"missing value":     {mut(func(s *Sample) { s.Value = nil }), "value is required"},
		"NaN":               {cpu(math.NaN()), "out of range"},
		"infinite":          {cpu(math.Inf(1)), "out of range"},
		"negative":          {cpu(-1), "out of range"},
		"above 100 percent": {cpu(100.1), "out of range"},
		"missing attribute": {mut(func(s *Sample) { s.Attributes = nil }), "attributes do not match"},
		"extra attribute":   {mut(func(s *Sample) { s.Attributes = map[string]string{"cpu": "0", "url": "/x"} }), "attributes do not match"},
		"wrong attribute":   {mut(func(s *Sample) { s.Attributes = map[string]string{"request_id": "x"} }), "unknown attribute"},
		"unbounded cpu":     {mut(func(s *Sample) { s.Attributes = map[string]string{"cpu": "abc"} }), "core index"},
		"bad enum":          {netIO("eth0", "sideways", 1), "unsupported value"},
		"long attribute":    {netIO(strings.Repeat("x", 201), "receive", 1), "printable"},
		"control character": {netIO("a\nb", "receive", 1), "printable"},
	} {
		if _, got := checkSample(tc.s); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestValidateBatch(t *testing.T) {
	in, now := NewIngestor(nil, limits), time.Now()
	for name, tc := range map[string]struct {
		b    Batch
		code string
	}{
		"empty":     {Batch{CollectedAt: now}, "invalid_request"},
		"no time":   {Batch{Metrics: []Sample{cpu(1)}}, "invalid_request"},
		"future":    {Batch{CollectedAt: now.Add(2 * time.Minute), Metrics: []Sample{cpu(1)}}, "timestamp_in_future"},
		"too old":   {Batch{CollectedAt: now.Add(-2 * time.Hour), Metrics: []Sample{cpu(1)}}, "timestamp_too_old"},
		"too large": {Batch{CollectedAt: now, Metrics: make([]Sample, 101)}, "batch_too_large"},
	} {
		_, _, err := in.validate(&tc.b)
		var e *apierr.Error
		if !errors.As(err, &e) || e.Code != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	pts, rej, err := in.validate(&Batch{CollectedAt: now, Metrics: []Sample{cpu(1), cpu(2), {Name: "nope"}}})
	if err != nil || len(pts) != 1 || len(rej) != 2 || rej[0].Index != 1 {
		t.Errorf("points %v rejected %v err %v", pts, rej, err)
	}
}

func TestNormalizeQuery(t *testing.T) {
	end := time.Now()
	base := func(f func(*Query)) Query {
		q := Query{Metric: "system.cpu.utilization", Start: end.Add(-time.Hour), End: end}
		f(&q)
		return q
	}
	for name, tc := range map[string]struct {
		q  Query
		ok bool
	}{
		"defaults":            {base(func(*Query) {}), true},
		"counter rate":        {base(func(q *Query) { q.Metric, q.Agg = "system.network.io", "rate" }), true},
		"counter average":     {base(func(q *Query) { q.Metric, q.Agg = "system.network.io", "avg" }), false},
		"gauge rate":          {base(func(q *Query) { q.Agg = "rate" }), false},
		"unknown metric":      {base(func(q *Query) { q.Metric = "x" }), false},
		"unknown aggregation": {base(func(q *Query) { q.Agg = "p99; DROP TABLE hosts" }), false},
		"unknown grouping":    {base(func(q *Query) { q.GroupBy = "x" }), false},
		"unknown attribute":   {base(func(q *Query) { q.Attributes = map[string]string{"x": "y"} }), false},
		"reversed":            {base(func(q *Query) { q.Start, q.End = q.End, q.Start }), false},
		"range too long":      {base(func(q *Query) { q.Start = end.Add(-32 * 24 * time.Hour) }), false},
		"too many points":     {base(func(q *Query) { q.Step = time.Second }), false},
	} {
		if _, err := tc.q.Normalize(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	q := base(func(q *Query) { q.GroupBy = GroupHost })
	if _, err := q.Normalize(); err != nil || q.Attributes["cpu"] != "total" {
		t.Errorf("grouped CPU must default to the total: %v %v", q.Attributes, err)
	}
	for _, r := range []time.Duration{time.Minute, time.Hour, 24 * time.Hour, MaxRange} {
		if n := r / AutoStep(r); n > targetBuckets {
			t.Errorf("AutoStep(%s) gives %d buckets", r, n)
		}
	}
}

func newHost(t *testing.T, pool *pgxpool.Pool, name string) (id uuid.UUID) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `INSERT INTO hosts (display_name, status, last_seen_at, created_at)
		VALUES ($1, 'online', now(), now() - interval '1 day') RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func ingest(t *testing.T, in *Ingestor, host uuid.UUID, at time.Time, s ...Sample) Result {
	t.Helper()
	r, err := in.Ingest(context.Background(), host, &Batch{HostID: host, CollectedAt: at, Metrics: s})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestIngestIsIdempotentAndCapped(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	in, h, at := NewIngestor(pool, limits), newHost(t, pool, "a"), time.Now()

	if r := ingest(t, in, h, at, cpu(1), netIO("eth0", "receive", 5)); r.Accepted != 2 || r.Duplicates != 0 {
		t.Errorf("first: %+v", r)
	}
	if r := ingest(t, in, h, at, cpu(1), netIO("eth0", "receive", 5)); r.Accepted != 2 || r.Duplicates != 2 {
		t.Errorf("retry: %+v", r)
	}
	// A restarted server has a cold cache but finds the same series.
	if r := ingest(t, NewIngestor(pool, limits), h, at, cpu(1)); r.Duplicates != 1 {
		t.Errorf("after restart: %+v", r)
	}
	var many []Sample
	for i := range 20 {
		many = append(many, netIO("veth"+strconv.Itoa(i), "receive", 1))
	}
	if r := ingest(t, in, h, at, many...); r.Accepted != 6 || r.Rejected != 14 {
		t.Errorf("series cap: %+v", r)
	}
	if _, err := in.Ingest(ctx, h, &Batch{HostID: uuid.New(), CollectedAt: at, Metrics: []Sample{cpu(1)}}); err == nil {
		t.Error("an agent reported for a foreign host")
	}
	// Series purged behind the cache's back are recreated transparently.
	if _, err := pool.Exec(ctx, `DELETE FROM metric_series`); err != nil {
		t.Fatal(err)
	}
	if r := ingest(t, in, h, at.Add(time.Second), cpu(3)); r.Accepted != 1 || r.Duplicates != 0 {
		t.Errorf("after purge: %+v", r)
	}
}

func TestQueryAggregations(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	in, rd := NewIngestor(pool, limits), NewReader(pool)
	a, b := newHost(t, pool, "a"), newHost(t, pool, "b")
	t0 := time.Now().Add(-10 * time.Minute).Truncate(time.Minute)
	for i, v := range []float64{10, 20, 60} { // one bucket on a
		ingest(t, in, a, t0.Add(time.Duration(i)*10*time.Second), cpu(v))
	}
	ingest(t, in, b, t0, cpu(50))
	ingest(t, in, a, t0.Add(time.Minute), cpu(40)) // second bucket, a only

	q := Query{Metric: "system.cpu.utilization", Start: t0, End: t0.Add(2 * time.Minute), Step: time.Minute}
	for _, tc := range []struct {
		agg, group string
		want       []float64
	}{
		{"avg", GroupNone, []float64{40, 40}}, {"min", GroupNone, []float64{10, 40}},
		{"max", GroupNone, []float64{60, 40}}, {"sum", GroupNone, []float64{80, 40}},
	} {
		q.Agg, q.GroupBy = tc.agg, tc.group
		r, err := rd.Query(ctx, q)
		if err != nil || len(r.Series) != 1 || len(r.Series[0].Points) != 2 {
			t.Fatalf("%s: %+v %v", tc.agg, r, err)
		}
		for i, p := range r.Series[0].Points {
			if math.Abs(p.V-tc.want[i]) > 1e-9 || !p.T.Equal(t0.Add(time.Duration(i)*time.Minute)) {
				t.Errorf("%s bucket %d = %v at %s, want %v", tc.agg, i, p.V, p.T, tc.want[i])
			}
		}
	}
	q.Agg, q.GroupBy = "avg", GroupHost
	r, err := rd.Query(ctx, q)
	if err != nil || len(r.Series) != 2 || r.Series[0].HostName != "a" || r.Series[0].Points[0].V != 30 || r.Series[1].Points[0].V != 50 {
		t.Errorf("by host: %+v %v", r.Series, err)
	}
	if s := r.Series[0].Stats; s.Min != 30 || s.Max != 40 || s.Avg != 35 || s.Current != 40 {
		t.Errorf("stats: %+v", s)
	}
	q.HostID = &b
	if r, err = rd.Query(ctx, q); err != nil || len(r.Series) != 1 || r.Series[0].HostName != "b" {
		t.Errorf("host filter: %+v %v", r.Series, err)
	}
}

func TestCounterRate(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	in, h := NewIngestor(pool, limits), newHost(t, pool, "a")
	t0 := time.Now().Add(-30 * time.Minute).Truncate(time.Minute)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	// 100 B/s, then a reboot resets the counter to 300 ten seconds later.
	ingest(t, in, h, at(0), netIO("eth0", "receive", 10000), netIO("eth1", "receive", 0))
	ingest(t, in, h, at(10), netIO("eth0", "receive", 11000), netIO("eth1", "receive", 500))
	ingest(t, in, h, at(20), netIO("eth0", "receive", 12000), netIO("eth1", "receive", 1000))
	ingest(t, in, h, at(60), netIO("eth0", "receive", 300))
	// A gap beyond the limit yields no rate at all.
	ingest(t, in, h, at(1200), netIO("eth0", "receive", 9e9))

	r, err := NewReader(pool).Query(ctx, Query{Metric: "system.network.io", Attributes: map[string]string{"direction": "receive"},
		Start: t0, End: at(1260), Step: time.Minute, GroupBy: GroupHost})
	if err != nil || len(r.Series) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	p := r.Series[0].Points
	if r.Unit != "By/s" || r.Aggregation != "rate" || len(p) != 2 {
		t.Fatalf("%+v", r)
	}
	if p[0].V != 150 { // 100 on eth0 plus 50 on eth1
		t.Errorf("rate = %v, want 150", p[0].V)
	}
	if p[1].V != 300.0/40 {
		t.Errorf("rate after reset = %v, want %v", p[1].V, 300.0/40)
	}
}

func TestSummaryIgnoresMissingData(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	in, rd := NewIngestor(pool, limits), NewReader(pool)
	s, err := rd.Summary(ctx)
	if err != nil || s.AvgCPU != nil || s.DiskTotalBytes != nil {
		t.Errorf("no data must be null, got %+v %v", s, err)
	}
	a, off := newHost(t, pool, "a"), newHost(t, pool, "off")
	ingest(t, in, a, time.Now(), cpu(20), Sample{Name: "system.filesystem.limit", Type: Gauge, Unit: "By", Value: val(1000), Attributes: map[string]string{"mountpoint": "/"}})
	ingest(t, in, off, time.Now(), cpu(90))
	if _, err := pool.Exec(ctx, `UPDATE hosts SET status = 'offline' WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}
	s, err = rd.Summary(ctx)
	if err != nil || s.HostsTotal != 2 || s.HostsOffline != 1 || *s.AvgCPU != 20 || *s.DiskTotalBytes != 1000 {
		t.Errorf("%+v %v", s, err)
	}
}

func TestRetention(t *testing.T) {
	pool, ctx := testutil.Pool(t), context.Background()
	in := NewIngestor(pool, limits)
	h, gone := newHost(t, pool, "a"), newHost(t, pool, "gone")
	now := time.Now()
	ingest(t, in, h, now, cpu(1))
	ingest(t, in, gone, now, cpu(1))
	// More rows than one batch removes per series.
	if _, err := pool.Exec(ctx, `INSERT INTO metric_points SELECT id, now() - interval '8 days' - n * interval '1 minute', 1
		FROM metric_series, generate_series(1, 450) n`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO metric_series (host_id, metric_name, metric_type, unit, created_at)
		VALUES ($1, 'system.uptime', 'gauge', 's', now() - interval '30 days')`, h); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE hosts SET deleted_at = now() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	res, err := NewCleaner(pool, in).Run(ctx, now.Add(-7*24*time.Hour))
	if err != nil || res != (CleanupResult{Points: 901, Series: 1, Hosts: 1}) {
		t.Errorf("%+v %v", res, err)
	}
	var points, hosts int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM metric_points), (SELECT count(*) FROM hosts)`).Scan(&points, &hosts); err != nil || points != 1 || hosts != 1 {
		t.Errorf("left %d points, %d hosts, %v", points, hosts, err)
	}
	if r := ingest(t, in, h, now.Add(time.Second), cpu(2)); r.Accepted != 1 {
		t.Errorf("ingestion after cleanup: %+v", r)
	}
}
