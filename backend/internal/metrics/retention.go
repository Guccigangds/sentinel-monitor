package metrics

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batches are small and paced so cleanup never holds locks or I/O long enough
// to disturb ingestion. Inserts touch the newest end of the index, deletes the
// oldest, so the two do not contend for rows.
const (
	cleanSeriesPerBatch = 50
	cleanRowsPerSeries  = 200
	cleanPause          = 20 * time.Millisecond
)

// Cleaner enforces retention.
type Cleaner struct {
	pool     *pgxpool.Pool
	ingestor *Ingestor
}

// NewCleaner creates a cleaner.
func NewCleaner(pool *pgxpool.Pool, in *Ingestor) *Cleaner { return &Cleaner{pool: pool, ingestor: in} }

// CleanupResult reports what a run removed.
type CleanupResult struct {
	Points int64
	Series int64
	Hosts  int64
}

// Run deletes samples older than cutoff, then series left empty, then hosts
// removed by an administrator.
func (c *Cleaner) Run(ctx context.Context, cutoff time.Time) (CleanupResult, error) {
	var res CleanupResult
	n, err := c.deletePoints(ctx, `SELECT id FROM metric_series ORDER BY id`, nil, cutoff)
	if res.Points = n; err != nil {
		return res, err
	}
	tag, err := c.pool.Exec(ctx, `DELETE FROM metric_series s WHERE s.created_at < $1
		AND NOT EXISTS (SELECT 1 FROM metric_points p WHERE p.series_id = s.id)`, cutoff)
	if res.Series = tag.RowsAffected(); err != nil {
		return res, err
	}
	rows, err := c.pool.Query(ctx, `SELECT id FROM hosts WHERE deleted_at IS NOT NULL LIMIT 100`)
	if err != nil {
		return res, err
	}
	hosts, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return res, err
	}
	for _, id := range hosts {
		n, err := c.deletePoints(ctx, `SELECT id FROM metric_series WHERE host_id = $1`, []any{id}, time.Now().Add(24*time.Hour))
		if res.Points += n; err != nil {
			return res, err
		}
		if _, err := c.pool.Exec(ctx, `DELETE FROM hosts WHERE id = $1 AND deleted_at IS NOT NULL`, id); err != nil {
			return res, err
		}
		c.ingestor.Forget(id)
		res.Hosts++
	}
	return res, nil
}

func (c *Cleaner) deletePoints(ctx context.Context, seriesSQL string, args []any, cutoff time.Time) (int64, error) {
	rows, err := c.pool.Query(ctx, seriesSQL, args...)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	var total int64
	for len(ids) > 0 {
		batch := ids[:min(len(ids), cleanSeriesPerBatch)]
		ids = ids[len(batch):]
		for {
			tag, err := c.pool.Exec(ctx, `DELETE FROM metric_points p USING (
				SELECT x.series_id, x."timestamp" FROM unnest($1::bigint[]) AS sid CROSS JOIN LATERAL (
					SELECT series_id, "timestamp" FROM metric_points
					WHERE series_id = sid AND "timestamp" < $2 ORDER BY "timestamp" LIMIT $3) x) d
				WHERE p.series_id = d.series_id AND p."timestamp" = d."timestamp"`, batch, cutoff, cleanRowsPerSeries)
			if err != nil {
				return total, err
			}
			if tag.RowsAffected() == 0 {
				break
			}
			total += tag.RowsAffected()
			select {
			case <-ctx.Done():
				return total, ctx.Err()
			case <-time.After(cleanPause):
			}
		}
	}
	return total, nil
}
