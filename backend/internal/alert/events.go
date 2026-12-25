package alert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/notification"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// Event is one firing episode of a rule on a host.
type Event struct {
	ID               uuid.UUID         `json:"id" db:"id"`
	RuleID           *uuid.UUID        `json:"alert_rule_id" db:"alert_rule_id"`
	HostID           uuid.UUID         `json:"host_id" db:"host_id"`
	HostName         string            `json:"host_name" db:"host_name"`
	RuleName         string            `json:"rule_name" db:"rule_name"`
	MetricName       string            `json:"metric_name" db:"metric_name"`
	Operator         string            `json:"condition_operator" db:"condition_operator"`
	Severity         string            `json:"severity" db:"severity"`
	Attributes       map[string]string `json:"attributes" db:"attributes"`
	Status           string            `json:"status" db:"status"`
	ObservedValue    float64           `json:"observed_value" db:"observed_value"`
	ThresholdValue   float64           `json:"threshold_value" db:"threshold_value"`
	StartedAt        time.Time         `json:"started_at" db:"started_at"`
	ResolvedAt       *time.Time        `json:"resolved_at" db:"resolved_at"`
	ResolutionReason string            `json:"resolution_reason" db:"resolution_reason"`
	LastEvaluatedAt  time.Time         `json:"last_evaluated_at" db:"last_evaluated_at"`
	AcknowledgedAt   *time.Time        `json:"acknowledged_at" db:"acknowledged_at"`
	AcknowledgedBy   *string           `json:"acknowledged_by" db:"acknowledged_by"`
}

// eventColumns expects alert_events as e and hosts as h.
const eventColumns = `e.id, e.alert_rule_id, e.host_id, h.display_name AS host_name, e.rule_name, e.metric_name,
	e.condition_operator, e.severity, e.attributes, e.status, e.observed_value, e.threshold_value, e.started_at,
	e.resolved_at, e.resolution_reason, e.last_evaluated_at, e.acknowledged_at,
	(SELECT u.display_name FROM users u WHERE u.id = e.acknowledged_by) AS acknowledged_by`

// EventFilter selects events. Zero fields match everything.
type EventFilter struct {
	Status, Severity string
	HostID           *uuid.UUID
	Start, End       *time.Time
	Limit, Offset    int
}

// ListEvents returns matching events, newest first, and the total count.
func (s *Service) ListEvents(ctx context.Context, f EventFilter) ([]Event, int, error) {
	if f.Status != "" && f.Status != "firing" && f.Status != "resolved" {
		return nil, 0, apierr.Invalid("status must be firing or resolved.")
	}
	if f.Severity != "" && !slices.Contains(Severities, f.Severity) {
		return nil, 0, apierr.Invalid("Unknown severity.")
	}
	// An event matches a time range when it was active at any point in it.
	const where = ` FROM alert_events e JOIN hosts h ON h.id = e.host_id AND h.deleted_at IS NULL
		WHERE ($1 = '' OR e.status = $1) AND ($2 = '' OR e.severity = $2) AND ($3::uuid IS NULL OR e.host_id = $3)
		AND ($4::timestamptz IS NULL OR coalesce(e.resolved_at, 'infinity') >= $4) AND ($5::timestamptz IS NULL OR e.started_at < $5)`
	args := []any{f.Status, f.Severity, f.HostID, f.Start, f.End}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+eventColumns+where+` ORDER BY e.started_at DESC, e.id LIMIT $6 OFFSET $7`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Event])
	return out, total, err
}

// Acknowledge records that someone is looking at a firing alert.
func (s *Service) Acknowledge(ctx context.Context, id uuid.UUID, actor audit.Actor) (Event, error) {
	var e Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE alert_events e SET acknowledged_at = coalesce(e.acknowledged_at, now()),
			acknowledged_by = coalesce(e.acknowledged_by, $2) FROM hosts h
			WHERE h.id = e.host_id AND h.deleted_at IS NULL AND e.id = $1 AND e.status = 'firing' RETURNING `+eventColumns, id, actor.UserID)
		if err != nil {
			return err
		}
		if e, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Event]); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM alert_events WHERE id = $1)`, id).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return apierr.Conflict("already_resolved", "This alert has already been resolved.")
			}
			return apierr.NotFound("Alert event")
		}
		return audit.Record(ctx, tx, actor, audit.Entry{Action: "alert_event.acknowledged", TargetType: "alert_event", TargetID: id.String()})
	})
	if err == nil {
		s.hub.Publish(events.AlertChanged, map[string]any{"event_id": id, "status": "acknowledged"})
	}
	return e, err
}

func (s *Service) announce(ctx context.Context, q storage.Querier, e Event) error {
	return s.notify.Enqueue(ctx, q, "alert:"+e.ID.String()+":"+e.Status, false, message(e))
}

func message(e Event) notification.Message {
	d, _ := metrics.Lookup(e.MetricName)
	m := notification.Message{
		Title: "Alert firing: " + e.RuleName, Level: e.Severity, At: e.StartedAt,
		Body: fmt.Sprintf("%s on %s is %s (threshold %s %s).", e.MetricName, e.HostName,
			formatValue(e.ObservedValue, d.Unit), symbols[e.Operator], formatValue(e.ThresholdValue, d.Unit)),
		Fields: []notification.Field{{Name: "Host", Value: e.HostName}, {Name: "Severity", Value: e.Severity}},
	}
	keys := make([]string, 0, len(e.Attributes))
	for k := range e.Attributes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		m.Fields = append(m.Fields, notification.Field{Name: k, Value: e.Attributes[k]})
	}
	if e.Status == "resolved" && e.ResolvedAt != nil {
		m.Title, m.Level, m.At = "Alert resolved: "+e.RuleName, "good", *e.ResolvedAt
		m.Body = fmt.Sprintf("%s on %s is back to normal at %s.", e.MetricName, e.HostName, formatValue(e.ObservedValue, d.Unit))
		if e.ResolutionReason != "recovered" {
			m.Level = "info"
			m.Body = fmt.Sprintf("Closed for %s: %s.", e.HostName, strings.ReplaceAll(e.ResolutionReason, "_", " "))
		}
		m.Fields = append(m.Fields, notification.Field{Name: "Duration", Value: e.ResolvedAt.Sub(e.StartedAt).Round(time.Second).String()})
	}
	return m
}

func formatValue(v float64, unit string) string {
	switch unit {
	case "%":
		return fmt.Sprintf("%.1f%%", v)
	case "s":
		return (time.Duration(v) * time.Second).String()
	case "By", "By/s":
		suffix := strings.TrimPrefix(unit, "By")
		for _, u := range []string{"B", "KiB", "MiB", "GiB", "TiB"} {
			if v < 1024 || u == "TiB" {
				return fmt.Sprintf("%.1f %s%s", v, u, suffix)
			}
			v /= 1024
		}
	}
	return fmt.Sprintf("%g %s", v, unit)
}
