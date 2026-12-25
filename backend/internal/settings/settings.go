// Package settings stores runtime-adjustable configuration.
package settings

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
)

const retentionKey = "retention_days"

// Store reads and writes settings.
type Store struct {
	pool             *pgxpool.Pool
	defaultRetention int
}

// NewStore uses defaultRetention until an administrator overrides it.
func NewStore(pool *pgxpool.Pool, defaultRetention int) *Store {
	return &Store{pool: pool, defaultRetention: defaultRetention}
}

// RetentionDays returns the effective raw-metric retention.
func (s *Store) RetentionDays(ctx context.Context) (int, error) {
	var days int
	err := s.pool.QueryRow(ctx, `SELECT value::int FROM settings WHERE key = $1`, retentionKey).Scan(&days)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.defaultRetention, nil
	}
	return days, err
}

// SetRetentionDays changes retention; the next cleanup run applies it.
func (s *Store) SetRetentionDays(ctx context.Context, days int, actor audit.Actor) error {
	if days < 1 || days > 365 {
		return apierr.Validation(map[string]string{"raw_days": "Choose between 1 and 365 days."})
	}
	previous, err := s.RetentionDays(ctx)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, to_jsonb($2::int))
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now()`, retentionKey, days); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "settings.retention_changed", TargetType: "settings", TargetID: retentionKey,
			Details: map[string]any{"from": previous, "to": days},
		})
	})
}
