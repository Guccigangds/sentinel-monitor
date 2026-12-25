// Package audit records security-relevant actions.
package audit

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// Actor identifies who performed an action.
type Actor struct {
	UserID uuid.UUID
	Label  string
	IP     string
}

// Entry is one audit record. Details must never contain secrets.
type Entry struct {
	Action     string
	TargetType string
	TargetID   string
	Details    map[string]any
}

// Record writes an entry. Passing a transaction makes the entry atomic with the
// change it describes.
func Record(ctx context.Context, q storage.Querier, a Actor, e Entry) error {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	var uid *uuid.UUID
	if a.UserID != uuid.Nil {
		uid = &a.UserID
	}
	_, err := q.Exec(ctx, `
		INSERT INTO audit_logs (actor_user_id, actor_label, action, target_type, target_id, ip_address, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uid, a.Label, e.Action, e.TargetType, e.TargetID, a.IP, e.Details)
	return err
}

// Log is an audit record as returned by the API.
type Log struct {
	ID         int64          `json:"id" db:"id"`
	OccurredAt time.Time      `json:"occurred_at" db:"occurred_at"`
	Actor      string         `json:"actor" db:"actor_label"`
	Action     string         `json:"action" db:"action"`
	TargetType string         `json:"target_type" db:"target_type"`
	TargetID   string         `json:"target_id" db:"target_id"`
	IP         string         `json:"ip_address" db:"ip_address"`
	Details    map[string]any `json:"details" db:"details"`
}

// List returns the newest entries first.
func List(ctx context.Context, pool *pgxpool.Pool, limit, offset int) ([]Log, int, error) {
	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := pool.Query(ctx, `
		SELECT id, occurred_at, actor_label, action, target_type, target_id, ip_address, details
		FROM audit_logs ORDER BY occurred_at DESC, id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Log])
	return out, total, err
}
