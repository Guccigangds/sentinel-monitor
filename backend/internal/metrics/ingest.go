package metrics

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// Sample is one observation in an agent payload.
type Sample struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Value      *float64          `json:"value"`
	Unit       string            `json:"unit"`
	Attributes map[string]string `json:"attributes"`
}

// Batch is the body of an ingestion request.
type Batch struct {
	HostID       uuid.UUID `json:"host_id"`
	AgentVersion string    `json:"agent_version"`
	CollectedAt  time.Time `json:"collected_at"`
	Metrics      []Sample  `json:"metrics"`
}

// Rejection explains why one sample was refused.
type Rejection struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Result summarises an ingestion request. Duplicates are samples that were
// already stored, normally because the agent retried; they count as accepted.
type Result struct {
	Success    bool        `json:"success"`
	Accepted   int         `json:"accepted"`
	Rejected   int         `json:"rejected"`
	Duplicates int         `json:"duplicates"`
	ServerTime time.Time   `json:"server_time"`
	Errors     []Rejection `json:"errors,omitempty"`
}

const maxReportedRejections = 20

// Limits bound what a single agent can submit.
type Limits struct {
	MaxBatch      int
	MaxSeries     int
	MaxAge        time.Duration
	MaxFutureSkew time.Duration
}

// Ingestor validates and stores agent batches.
type Ingestor struct {
	pool   *pgxpool.Pool
	limits Limits
	now    func() time.Time

	mu    sync.Mutex
	hosts map[uuid.UUID]*seriesCache
}

// seriesCache maps series keys to IDs for one host. Its size is capped by
// Limits.MaxSeries.
type seriesCache struct {
	mu     sync.Mutex
	loaded bool
	ids    map[string]int64
}

// NewIngestor creates an ingestor.
func NewIngestor(pool *pgxpool.Pool, l Limits) *Ingestor {
	return &Ingestor{pool: pool, limits: l, now: time.Now, hosts: map[uuid.UUID]*seriesCache{}}
}

func seriesKey(name string, attrs map[string]string) string {
	b, _ := json.Marshal(attrs) // sorts keys; cannot fail for string maps
	return name + "\x00" + string(b)
}

type point struct {
	index int
	key   string
	def   Definition
	attrs map[string]string
	value float64
}

// validate splits a batch into storable points and rejections. An error means
// the whole batch is unusable and must not be retried unchanged.
func (in *Ingestor) validate(b *Batch) ([]point, []Rejection, error) {
	now := in.now()
	switch {
	case len(b.Metrics) == 0:
		return nil, nil, apierr.Invalid("The batch contains no metrics.")
	case len(b.Metrics) > in.limits.MaxBatch:
		return nil, nil, apierr.New(413, "batch_too_large", "A batch may contain at most %d metrics.", in.limits.MaxBatch)
	case len(b.AgentVersion) > 50 || strings.ContainsFunc(b.AgentVersion, func(r rune) bool { return r < 0x20 }):
		return nil, nil, apierr.Invalid("agent_version must be at most 50 printable characters.")
	case b.CollectedAt.IsZero():
		return nil, nil, apierr.Invalid("collected_at is required.")
	case b.CollectedAt.After(now.Add(in.limits.MaxFutureSkew)):
		return nil, nil, apierr.New(422, "timestamp_in_future", "collected_at is more than %s ahead of the server clock.", in.limits.MaxFutureSkew)
	case b.CollectedAt.Before(now.Add(-in.limits.MaxAge)):
		return nil, nil, apierr.New(422, "timestamp_too_old", "collected_at is more than %s old.", in.limits.MaxAge)
	}
	points := make([]point, 0, len(b.Metrics))
	seen := make(map[string]struct{}, len(b.Metrics))
	var rejected []Rejection
	for i, m := range b.Metrics {
		if m.Attributes == nil {
			m.Attributes = map[string]string{}
		}
		d, reason := checkSample(m)
		key := seriesKey(m.Name, m.Attributes)
		if _, dup := seen[key]; reason == "" && dup {
			reason = "duplicate series in batch"
		}
		if reason != "" {
			name := m.Name
			if len(name) > 100 {
				name = name[:100]
			}
			rejected = append(rejected, Rejection{Index: i, Name: strings.ToValidUTF8(name, ""), Reason: reason})
			continue
		}
		seen[key] = struct{}{}
		points = append(points, point{index: i, key: key, def: d, attrs: m.Attributes, value: *m.Value})
	}
	return points, rejected, nil
}

func checkSample(m Sample) (Definition, string) {
	d, ok := Lookup(m.Name)
	switch {
	case !ok || d.AlertOnly:
		return d, "unknown metric"
	case m.Type != d.Type:
		return d, "type must be " + d.Type
	case m.Unit != d.Unit:
		return d, "unit must be " + d.Unit
	case m.Value == nil:
		return d, "value is required"
	case math.IsNaN(*m.Value) || math.IsInf(*m.Value, 0) || *m.Value < 0 || *m.Value > d.Max:
		return d, "value out of range"
	case len(m.Attributes) != len(d.Attributes):
		return d, "attributes do not match the metric definition"
	}
	for k, v := range m.Attributes {
		if p := d.checkAttribute(k, v); p != "" {
			return d, p
		}
	}
	return d, ""
}

// Ingest validates and stores a batch for the authenticated host. Storing the
// same batch twice is harmless: (series, timestamp) is unique.
func (in *Ingestor) Ingest(ctx context.Context, hostID uuid.UUID, b *Batch) (Result, error) {
	if b.HostID != hostID {
		return Result{}, apierr.Forbidden("host_mismatch", "The agent is not allowed to report for this host.")
	}
	points, rejected, err := in.validate(b)
	if err != nil {
		return Result{}, err
	}
	// Millisecond precision keeps timestamps identical across a JSON round trip.
	at := b.CollectedAt.UTC().Truncate(time.Millisecond)

	stored, extra, err := in.store(ctx, hostID, at, points)
	if storage.ForeignKeyViolation(err) != "" {
		// A cached series was purged by retention; reload once.
		in.Forget(hostID)
		stored, extra, err = in.store(ctx, hostID, at, points)
	}
	if err != nil {
		return Result{}, err
	}
	rejected = append(rejected, extra...)
	res := Result{
		Accepted: len(points) - len(extra), Rejected: len(rejected),
		ServerTime: in.now().UTC(), Errors: rejected[:min(len(rejected), maxReportedRejections)],
	}
	res.Duplicates = res.Accepted - stored
	res.Success = res.Accepted > 0
	return res, nil
}

func (in *Ingestor) store(ctx context.Context, hostID uuid.UUID, at time.Time, points []point) (int, []Rejection, error) {
	ids, rejected, err := in.resolve(ctx, hostID, points)
	if err != nil || len(ids) == 0 {
		return 0, rejected, err
	}
	series, values := make([]int64, 0, len(ids)), make([]float64, 0, len(ids))
	for i, p := range points {
		if id, ok := ids[i]; ok {
			series, values = append(series, id), append(values, p.value)
		}
	}
	tag, err := in.pool.Exec(ctx, `INSERT INTO metric_points (series_id, "timestamp", value)
		SELECT s, $2, v FROM unnest($1::bigint[], $3::float8[]) AS t(s, v) ORDER BY s
		ON CONFLICT DO NOTHING`, series, at, values)
	return int(tag.RowsAffected()), rejected, err
}

// resolve maps point positions to series IDs, creating missing series up to
// the per-host cap.
func (in *Ingestor) resolve(ctx context.Context, hostID uuid.UUID, points []point) (map[int]int64, []Rejection, error) {
	in.mu.Lock()
	c := in.hosts[hostID]
	if c == nil {
		c = &seriesCache{ids: map[string]int64{}}
		in.hosts[hostID] = c
	}
	in.mu.Unlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		if err := in.load(ctx, hostID, c); err != nil {
			return nil, nil, err
		}
	}
	out := make(map[int]int64, len(points))
	var missing []int
	var rejected []Rejection
	for i, p := range points {
		if id, ok := c.ids[p.key]; ok {
			out[i] = id
		} else if len(c.ids)+len(missing) < in.limits.MaxSeries {
			missing = append(missing, i)
		} else {
			rejected = append(rejected, Rejection{Index: p.index, Name: p.def.Name, Reason: "series limit for this host reached"})
		}
	}
	if len(missing) == 0 {
		return out, rejected, nil
	}
	names, types, units, attrs := make([]string, len(missing)), make([]string, len(missing)), make([]string, len(missing)), make([]string, len(missing))
	for j, i := range missing {
		p := points[i]
		b, err := json.Marshal(p.attrs)
		if err != nil {
			return nil, nil, err
		}
		names[j], types[j], units[j], attrs[j] = p.def.Name, p.def.Type, p.def.Unit, string(b)
	}
	if _, err := in.pool.Exec(ctx, `INSERT INTO metric_series (host_id, metric_name, metric_type, unit, attributes)
		SELECT $1, n, t, u, a::jsonb FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) AS x(n, t, u, a)
		ON CONFLICT DO NOTHING`, hostID, names, types, units, attrs); err != nil {
		return nil, nil, err
	}
	if err := in.load(ctx, hostID, c); err != nil {
		return nil, nil, err
	}
	for _, i := range missing {
		if id, ok := c.ids[points[i].key]; ok {
			out[i] = id
		}
	}
	return out, rejected, nil
}

func (in *Ingestor) load(ctx context.Context, hostID uuid.UUID, c *seriesCache) error {
	rows, err := in.pool.Query(ctx, `SELECT id, metric_name, attributes FROM metric_series WHERE host_id = $1`, hostID)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := map[string]int64{}
	for rows.Next() {
		var id int64
		var name string
		var attrs map[string]string
		if err := rows.Scan(&id, &name, &attrs); err != nil {
			return err
		}
		ids[seriesKey(name, attrs)] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.ids, c.loaded = ids, true
	return nil
}

// Forget drops cached series for a host.
func (in *Ingestor) Forget(hostID uuid.UUID) {
	in.mu.Lock()
	defer in.mu.Unlock()
	delete(in.hosts, hostID)
}
