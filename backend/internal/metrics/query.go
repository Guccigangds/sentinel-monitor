package metrics

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
)

// Query bounds.
const (
	MaxRange       = 31 * 24 * time.Hour
	MaxBuckets     = 1500
	targetBuckets  = 300
	maxSeriesOut   = 200
	maxSeriesInput = 5000
	// Counter deltas across a longer gap say little about the rate at any
	// moment inside it, so they are discarded.
	maxCounterGap = 5 * time.Minute
)

// Groupings.
const (
	GroupSeries = "series"
	GroupHost   = "host"
	GroupNone   = "none"
)

// Query is a controlled range query.
type Query struct {
	Metric     string
	HostID     *uuid.UUID
	Attributes map[string]string
	Start, End time.Time
	Step       time.Duration // zero selects one automatically
	Agg        string        // avg, min, max, sum or rate; empty selects the natural one
	GroupBy    string
}

// Point is one bucket. T is the start of the bucket.
type Point struct {
	T time.Time `json:"t"`
	V float64   `json:"v"`
}

// Stats summarises the returned points.
type Stats struct {
	Current float64 `json:"current"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Avg     float64 `json:"avg"`
}

// Series is one line on a chart.
type Series struct {
	HostID     *uuid.UUID        `json:"host_id"`
	HostName   string            `json:"host_name"`
	Attributes map[string]string `json:"attributes"`
	Points     []Point           `json:"points"`
	Stats      Stats             `json:"stats"`
}

// QueryResult is the response to a range query.
type QueryResult struct {
	Metric      string    `json:"metric"`
	Unit        string    `json:"unit"`
	Aggregation string    `json:"aggregation"`
	GroupBy     string    `json:"group_by"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	StepSeconds int       `json:"step_seconds"`
	Series      []Series  `json:"series"`
}

// Reader answers metric queries.
type Reader struct{ pool *pgxpool.Pool }

// NewReader creates a reader.
func NewReader(pool *pgxpool.Pool) *Reader { return &Reader{pool: pool} }

var niceSteps = []int{5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600}

// AutoStep picks a readable resolution for a time range.
func AutoStep(r time.Duration) time.Duration {
	for _, s := range niceSteps {
		if step := time.Duration(s) * time.Second; r/step <= targetBuckets {
			return step
		}
	}
	return 6 * time.Hour
}

func checkRange(start, end time.Time, step *time.Duration) error {
	switch r := end.Sub(start); {
	case r <= 0:
		return apierr.Invalid("start must be before end.")
	case r > MaxRange:
		return apierr.Invalid("The time range may span at most %d days.", int(MaxRange.Hours()/24))
	case *step == 0:
		*step = AutoStep(r)
	case *step < time.Second || *step%time.Second != 0:
		return apierr.Invalid("step must be a whole number of seconds.")
	case r / *step > MaxBuckets:
		return apierr.Invalid("The query would return more than %d points per series. Increase step or shorten the range.", MaxBuckets)
	}
	return nil
}

// Normalize validates a query and fills in defaults.
func (q *Query) Normalize() (Definition, error) {
	d, ok := Lookup(q.Metric)
	if !ok || d.AlertOnly {
		return d, apierr.Invalid("Unknown metric %q.", q.Metric)
	}
	if err := checkRange(q.Start, q.End, &q.Step); err != nil {
		return d, err
	}
	if q.GroupBy == "" {
		q.GroupBy = GroupSeries
	}
	if !slices.Contains([]string{GroupSeries, GroupHost, GroupNone}, q.GroupBy) {
		return d, apierr.Invalid("group_by must be series, host or none.")
	}
	allowed := []string{"avg", "min", "max", "sum"}
	if d.Type == Counter {
		// Averaging or summing a cumulative counter yields a number that
		// looks like throughput and is not, so it is refused.
		allowed = []string{"rate"}
	}
	if q.Agg == "" {
		q.Agg = allowed[0]
	}
	if !slices.Contains(allowed, q.Agg) {
		return d, apierr.New(400, "invalid_aggregation", "Aggregation %q is not valid for %s metric %s. Use one of %v.", q.Agg, d.Type, d.Name, allowed)
	}
	for k, v := range q.Attributes {
		if p := d.checkAttribute(k, v); p != "" {
			return d, apierr.Invalid("Invalid attribute filter: %s.", p)
		}
	}
	if len(q.Attributes) == 0 {
		q.Attributes = map[string]string{}
		if q.GroupBy != GroupSeries {
			q.Attributes = d.DefaultFilter
		}
	}
	return d, nil
}

const selectSeries = `WITH sel AS MATERIALIZED (
	SELECT s.id, s.host_id, h.display_name, s.attributes,
		CASE $4::text WHEN 'series' THEN s.id::text WHEN 'host' THEN s.host_id::text ELSE '' END AS grp
	FROM metric_series s JOIN hosts h ON h.id = s.host_id
	WHERE h.deleted_at IS NULL AND s.metric_name = $1 AND ($2::uuid IS NULL OR s.host_id = $2) AND s.attributes @> $3::jsonb
)`

// Gauges: reduce each series per bucket, then combine series in a group. "sum"
// adds the per-series averages, so it does not depend on the sampling rate.
const gaugeQuery = selectSeries + `, per_series AS (
	SELECT sel.id, sel.grp, date_bin($7::interval, p."timestamp", 'epoch') AS bucket,
		avg(p.value) AS a, min(p.value) AS lo, max(p.value) AS hi
	FROM sel JOIN metric_points p ON p.series_id = sel.id
	WHERE p."timestamp" >= $5 AND p."timestamp" < $6
	GROUP BY sel.id, sel.grp, bucket)
SELECT grp, bucket, CASE $8::text WHEN 'min' THEN min(lo) WHEN 'max' THEN max(hi) WHEN 'sum' THEN sum(a) ELSE avg(a) END
FROM per_series GROUP BY grp, bucket ORDER BY grp, bucket`

// Counters: per-series increase over elapsed time, then summed. A decrease
// means the counter restarted from zero, so the new value is the increase.
const rateQuery = selectSeries + `, steps AS (
	SELECT sel.id, sel.grp, p."timestamp" AS ts, p.value AS v,
		lag(p.value) OVER w AS pv, extract(epoch FROM p."timestamp" - lag(p."timestamp") OVER w) AS dt
	FROM sel JOIN metric_points p ON p.series_id = sel.id
	WHERE p."timestamp" >= $5::timestamptz - $9::interval AND p."timestamp" < $6
	WINDOW w AS (PARTITION BY sel.id ORDER BY p."timestamp")
), per_series AS (
	SELECT id, grp, date_bin($7::interval, ts, 'epoch') AS bucket,
		(sum(CASE WHEN v >= pv THEN v - pv ELSE v END) / sum(dt))::float8 AS r
	FROM steps WHERE ts >= $5 AND dt > 0 AND dt <= extract(epoch FROM $9::interval)
	GROUP BY id, grp, bucket)
SELECT grp, bucket, sum(r) FROM per_series WHERE $8::text = 'rate' GROUP BY grp, bucket ORDER BY grp, bucket`

// Query runs a range query.
func (r *Reader) Query(ctx context.Context, q Query) (QueryResult, error) {
	d, err := q.Normalize()
	if err != nil {
		return QueryResult{}, err
	}
	res := QueryResult{
		Metric: d.Name, Unit: d.Unit, Aggregation: q.Agg, GroupBy: q.GroupBy,
		Start: q.Start.UTC(), End: q.End.UTC(), StepSeconds: int(q.Step.Seconds()), Series: []Series{},
	}
	if q.Agg == "rate" {
		res.Unit += "/s"
	}
	index, err := r.describe(ctx, q, &res)
	if err != nil || len(index) == 0 {
		return res, err
	}
	args := []any{q.Metric, q.HostID, q.Attributes, q.GroupBy, q.Start, q.End, q.Step, q.Agg}
	sql := gaugeQuery
	if d.Type == Counter {
		sql, args = rateQuery, append(args, maxCounterGap)
	}
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return res, err
	}
	var grp string
	var p Point
	if _, err := pgx.ForEachRow(rows, []any{&grp, &p.T, &p.V}, func() error {
		if i, ok := index[grp]; ok {
			res.Series[i].Points = append(res.Series[i].Points, Point{T: p.T.UTC(), V: p.V})
		}
		return nil
	}); err != nil {
		return res, err
	}
	res.Series = slices.DeleteFunc(res.Series, func(s Series) bool { return len(s.Points) == 0 })
	for i := range res.Series {
		res.Series[i].Stats = summarize(res.Series[i].Points)
	}
	return res, nil
}

// describe lists the output groups and enforces series limits before any
// points are read.
func (r *Reader) describe(ctx context.Context, q Query, res *QueryResult) (map[string]int, error) {
	rows, err := r.pool.Query(ctx, selectSeries+` SELECT grp, host_id, display_name, attributes FROM sel
		ORDER BY lower(display_name), attributes, id LIMIT $5`, q.Metric, q.HostID, q.Attributes, q.GroupBy, maxSeriesInput+1)
	if err != nil {
		return nil, err
	}
	index := map[string]int{}
	var grp, name string
	var hostID uuid.UUID
	var attrs map[string]string
	n := 0
	_, err = pgx.ForEachRow(rows, []any{&grp, &hostID, &name, &attrs}, func() error {
		n++
		if _, ok := index[grp]; ok {
			return nil
		}
		index[grp] = len(res.Series)
		s := Series{Attributes: map[string]string{}, Points: []Point{}}
		if q.GroupBy != GroupNone {
			id := hostID
			s.HostID, s.HostName = &id, name
		}
		if q.GroupBy == GroupSeries {
			s.Attributes = attrs
		}
		attrs = nil // the next row must not write into this map
		res.Series = append(res.Series, s)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(res.Series) > maxSeriesOut || n > maxSeriesInput {
		return nil, apierr.New(400, "too_many_series", "The query matches more than %d series. Select a host or group the results.", maxSeriesOut)
	}
	return index, nil
}

func summarize(points []Point) Stats {
	s := Stats{Min: points[0].V, Max: points[0].V, Current: points[len(points)-1].V}
	for _, p := range points {
		s.Min, s.Max, s.Avg = min(s.Min, p.V), max(s.Max, p.V), s.Avg+p.V
	}
	s.Avg /= float64(len(points))
	return s
}

// Latest is the newest sample of one series.
type Latest struct {
	Metric     string            `json:"metric" db:"metric_name"`
	Type       string            `json:"type" db:"metric_type"`
	Unit       string            `json:"unit" db:"unit"`
	Attributes map[string]string `json:"attributes" db:"attributes"`
	Value      float64           `json:"value" db:"value"`
	Timestamp  time.Time         `json:"timestamp" db:"timestamp"`
}

// HostSnapshot returns the newest sample of every series the host still
// reports.
func (r *Reader) HostSnapshot(ctx context.Context, hostID uuid.UUID) ([]Latest, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT s.metric_name, s.metric_type, s.unit, s.attributes, p.value, p."timestamp"
		FROM metric_series s JOIN hosts h ON h.id = s.host_id AND h.deleted_at IS NULL
		CROSS JOIN LATERAL (SELECT value, "timestamp" FROM metric_points
			WHERE series_id = s.id AND "timestamp" > h.last_seen_at - interval '5 minutes'
			ORDER BY "timestamp" DESC LIMIT 1) p
		WHERE s.host_id = $1 ORDER BY s.metric_name, s.attributes LIMIT $2`, hostID, maxSeriesInput)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Latest])
}

// Summary is the fleet overview. Averages are null when no online host has a
// recent sample.
type Summary struct {
	HostsTotal       int            `json:"hosts_total"`
	HostsOnline      int            `json:"hosts_online"`
	HostsOffline     int            `json:"hosts_offline"`
	HostsPending     int            `json:"hosts_pending"`
	ActiveAlerts     int            `json:"active_alerts"`
	AlertsBySeverity map[string]int `json:"alerts_by_severity"`
	AvgCPU           *float64       `json:"avg_cpu_percent"`
	AvgMemory        *float64       `json:"avg_memory_percent"`
	DiskTotalBytes   *float64       `json:"disk_total_bytes"`
	DiskUsedBytes    *float64       `json:"disk_used_bytes"`
	NetReceive       *float64       `json:"network_receive_bytes_per_second"`
	NetTransmit      *float64       `json:"network_transmit_bytes_per_second"`
	ServerTime       time.Time      `json:"server_time"`
}

// Summary computes the fleet overview.
func (r *Reader) Summary(ctx context.Context) (Summary, error) {
	s := Summary{AlertsBySeverity: map[string]int{"critical": 0, "warning": 0, "info": 0}}
	err := r.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'online'),
		count(*) FILTER (WHERE status = 'offline'), count(*) FILTER (WHERE status = 'pending'), now()
		FROM hosts WHERE deleted_at IS NULL`).
		Scan(&s.HostsTotal, &s.HostsOnline, &s.HostsOffline, &s.HostsPending, &s.ServerTime)
	if err != nil {
		return s, err
	}
	rows, err := r.pool.Query(ctx, `SELECT severity, count(*) FROM alert_events WHERE status = 'firing' GROUP BY severity`)
	if err != nil {
		return s, err
	}
	var sev string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&sev, &n}, func() error {
		s.AlertsBySeverity[sev] = n
		s.ActiveAlerts += n
		return nil
	}); err != nil {
		return s, err
	}
	// Capacity covers every host; live readings only those online.
	err = r.pool.QueryRow(ctx, `
		SELECT avg(p.value) FILTER (WHERE online AND name = 'system.cpu.utilization'),
			avg(p.value) FILTER (WHERE online AND name = 'system.memory.utilization'),
			sum(p.value) FILTER (WHERE name = 'system.filesystem.limit'),
			sum(p.value) FILTER (WHERE name = 'system.filesystem.usage'),
			sum(p.value) FILTER (WHERE online AND name = 'system.network.throughput' AND attrs->>'direction' = 'receive'),
			sum(p.value) FILTER (WHERE online AND name = 'system.network.throughput' AND attrs->>'direction' = 'transmit')
		FROM (SELECT s.id, s.metric_name AS name, s.attributes AS attrs, h.status = 'online' AS online, h.last_seen_at
			FROM metric_series s JOIN hosts h ON h.id = s.host_id
			WHERE h.deleted_at IS NULL AND (
				s.metric_name IN ('system.memory.utilization', 'system.filesystem.limit', 'system.network.throughput')
				OR (s.metric_name = 'system.cpu.utilization' AND s.attributes = '{"cpu":"total"}')
				OR (s.metric_name = 'system.filesystem.usage' AND s.attributes @> '{"state":"used"}'))) s
		CROSS JOIN LATERAL (SELECT value FROM metric_points
			WHERE series_id = s.id AND "timestamp" > s.last_seen_at - interval '5 minutes'
			ORDER BY "timestamp" DESC LIMIT 1) p`).
		Scan(&s.AvgCPU, &s.AvgMemory, &s.DiskTotalBytes, &s.DiskUsedBytes, &s.NetReceive, &s.NetTransmit)
	if err != nil {
		return s, fmt.Errorf("resource summary: %w", err)
	}
	s.ServerTime = s.ServerTime.UTC()
	return s, nil
}

// AvailabilityPoint counts hosts that delivered samples during a bucket.
type AvailabilityPoint struct {
	T         time.Time `json:"t"`
	Reporting int       `json:"reporting"`
	Total     int       `json:"total"`
}

// Availability derives host availability from actual sample arrival.
func (r *Reader) Availability(ctx context.Context, start, end time.Time) ([]AvailabilityPoint, time.Duration, error) {
	var step time.Duration
	if err := checkRange(start, end, &step); err != nil {
		return nil, 0, err
	}
	// Agents may collect as rarely as once a minute; a shorter bucket would
	// show gaps that are not outages.
	step = max(step, 2*time.Minute)
	rows, err := r.pool.Query(ctx, `
		WITH seen AS (
			SELECT date_bin($3::interval, p."timestamp", 'epoch') AS bucket, count(DISTINCT s.host_id) AS n
			FROM metric_series s JOIN hosts h ON h.id = s.host_id AND h.deleted_at IS NULL
			JOIN metric_points p ON p.series_id = s.id
			WHERE s.metric_name = 'system.memory.utilization' AND p."timestamp" >= $1 AND p."timestamp" < $2
			GROUP BY bucket)
		SELECT b, coalesce(seen.n, 0)::int,
			(SELECT count(*) FROM hosts h WHERE h.deleted_at IS NULL AND h.status <> 'pending' AND h.created_at < b + $3::interval)::int
		FROM generate_series(date_bin($3::interval, $1, 'epoch'), $2::timestamptz - interval '1 microsecond', $3::interval) b
		LEFT JOIN seen ON seen.bucket = b ORDER BY b`, start, end, step)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AvailabilityPoint, error) {
		var p AvailabilityPoint
		err := row.Scan(&p.T, &p.Reporting, &p.Total)
		p.T = p.T.UTC()
		return p, err
	})
	return out, step, err
}
