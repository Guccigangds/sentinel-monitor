// Package alert manages alert rules and evaluates them in the background.
package alert

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/notification"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

const (
	maxRules  = 200
	maxWindow = 3600
)

// Severities and Operators are the accepted enumerations.
var (
	Severities = []string{"info", "warning", "critical"}
	Operators  = []string{"gt", "gte", "lt", "lte", "eq"}
	symbols    = map[string]string{"gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "eq": "="}
)

// Rule is a stored alert rule.
type Rule struct {
	ID            uuid.UUID  `json:"id" db:"id"`
	Name          string     `json:"name" db:"name"`
	Description   string     `json:"description" db:"description"`
	MetricName    string     `json:"metric_name" db:"metric_name"`
	Operator      string     `json:"condition_operator" db:"condition_operator"`
	Threshold     float64    `json:"threshold" db:"threshold"`
	WindowSeconds int        `json:"evaluation_window_seconds" db:"evaluation_window_seconds"`
	Severity      string     `json:"severity" db:"severity"`
	Enabled       bool       `json:"enabled" db:"enabled"`
	HostID        *uuid.UUID `json:"host_id" db:"host_id"`
	CreatedAt     time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at" db:"updated_at"`
	FiringCount   int        `json:"firing_count" db:"firing_count"`
	PendingCount  int        `json:"pending_count" db:"pending_count"`
}

// RuleInput is the writable part of a rule.
type RuleInput struct {
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	MetricName    string     `json:"metric_name"`
	Operator      string     `json:"condition_operator"`
	Threshold     *float64   `json:"threshold"`
	WindowSeconds *int       `json:"evaluation_window_seconds"`
	Severity      string     `json:"severity"`
	Enabled       bool       `json:"enabled"`
	HostID        *uuid.UUID `json:"host_id"`
}

func (r *RuleInput) validate() error {
	f := map[string]string{}
	r.Name, r.Description = strings.TrimSpace(r.Name), strings.TrimSpace(r.Description)
	if n := utf8.RuneCountInString(r.Name); n < 1 || n > 100 {
		f["name"] = "Enter a name of 1 to 100 characters."
	}
	if utf8.RuneCountInString(r.Description) > 1000 {
		f["description"] = "Use at most 1000 characters."
	}
	d, ok := metrics.Lookup(r.MetricName)
	if !ok || !d.Alertable {
		f["metric_name"] = "Choose a metric that supports alerting."
	}
	if !slices.Contains(Operators, r.Operator) {
		f["condition_operator"] = "Choose a comparison."
	}
	switch {
	case r.Threshold == nil || math.IsNaN(*r.Threshold) || math.IsInf(*r.Threshold, 0):
		f["threshold"] = "Enter a number."
	case ok && (*r.Threshold < 0 || *r.Threshold > d.Max):
		f["threshold"] = "The threshold is outside the metric's range."
	}
	if r.WindowSeconds == nil || *r.WindowSeconds < 0 || *r.WindowSeconds > maxWindow {
		f["evaluation_window_seconds"] = "Choose a duration from 0 to 3600 seconds."
	}
	if !slices.Contains(Severities, r.Severity) {
		f["severity"] = "Choose a severity."
	}
	return apierr.Validation(f)
}

// Service implements rule management, event queries and evaluation.
type Service struct {
	pool       *pgxpool.Pool
	hub        *events.Hub
	notify     *notification.Service
	staleAfter time.Duration
	graceUntil time.Time
}

// NewService wires the service. Samples older than staleAfter count as missing.
func NewService(pool *pgxpool.Pool, hub *events.Hub, n *notification.Service, staleAfter time.Duration) *Service {
	return &Service{pool: pool, hub: hub, notify: n, staleAfter: staleAfter}
}

// IgnoreSilenceUntil postpones heartbeat rules, which would otherwise fire for
// every host right after a server restart. Call it before evaluation starts.
func (s *Service) IgnoreSilenceUntil(t time.Time) { s.graceUntil = t }

const selectRules = `SELECT r.id, r.name, r.description, r.metric_name, r.condition_operator, r.threshold,
	r.evaluation_window_seconds, r.severity, r.enabled, r.host_id, r.created_at, r.updated_at,
	(SELECT count(*) FROM alert_states s WHERE s.alert_rule_id = r.id AND s.state = 'firing')::int AS firing_count,
	(SELECT count(*) FROM alert_states s WHERE s.alert_rule_id = r.id AND s.state = 'pending')::int AS pending_count
	FROM alert_rules r`

func queryRules(ctx context.Context, q storage.Querier, suffix string, args ...any) ([]Rule, error) {
	rows, err := q.Query(ctx, selectRules+suffix, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Rule])
}

// ListRules returns every rule.
func (s *Service) ListRules(ctx context.Context) ([]Rule, error) {
	return queryRules(ctx, s.pool, ` ORDER BY lower(r.name)`)
}

func getRule(ctx context.Context, q storage.Querier, id uuid.UUID) (Rule, error) {
	rules, err := queryRules(ctx, q, ` WHERE r.id = $1`, id)
	if err != nil {
		return Rule{}, err
	}
	if len(rules) == 0 {
		return Rule{}, apierr.NotFound("Alert rule")
	}
	return rules[0], nil
}

func ruleWriteError(err error, name string) error {
	switch {
	case storage.UniqueViolation(err) != "":
		return apierr.Conflict("rule_exists", "A rule named %q already exists.", name)
	case storage.ForeignKeyViolation(err) != "":
		return apierr.Validation(map[string]string{"host_id": "This host does not exist."})
	}
	return err
}

func ruleDetails(in RuleInput) map[string]any {
	return map[string]any{
		"name": in.Name, "metric": in.MetricName, "operator": in.Operator, "threshold": *in.Threshold,
		"window_seconds": *in.WindowSeconds, "severity": in.Severity, "enabled": in.Enabled,
	}
}

// CreateRule adds a rule.
func (s *Service) CreateRule(ctx context.Context, in RuleInput, actor audit.Actor) (Rule, error) {
	if err := in.validate(); err != nil {
		return Rule{}, err
	}
	var out Rule
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO alert_rules (name, description, metric_name, condition_operator, threshold,
			evaluation_window_seconds, severity, enabled, host_id)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9 WHERE (SELECT count(*) FROM alert_rules) < $10 RETURNING id`,
			in.Name, in.Description, in.MetricName, in.Operator, *in.Threshold, *in.WindowSeconds, in.Severity, in.Enabled, in.HostID, maxRules).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.Conflict("too_many_rules", "At most %d rules are supported.", maxRules)
		}
		if err != nil {
			return ruleWriteError(err, in.Name)
		}
		if err := audit.Record(ctx, tx, actor, audit.Entry{Action: "alert_rule.created", TargetType: "alert_rule", TargetID: id.String(), Details: ruleDetails(in)}); err != nil {
			return err
		}
		out, err = getRule(ctx, tx, id)
		return err
	})
	if err == nil {
		s.hub.Publish(events.AlertChanged, map[string]any{"rule_id": out.ID})
	}
	return out, err
}

// UpdateRule replaces a rule. Changing what the rule measures, or disabling it,
// closes its open events: they no longer describe the current rule.
func (s *Service) UpdateRule(ctx context.Context, id uuid.UUID, in RuleInput, actor audit.Actor) (Rule, error) {
	if err := in.validate(); err != nil {
		return Rule{}, err
	}
	var out Rule
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockRule(ctx, tx, id); err != nil {
			return err
		}
		old, err := getRule(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE alert_rules SET name = $2, description = $3, metric_name = $4, condition_operator = $5,
			threshold = $6, evaluation_window_seconds = $7, severity = $8, enabled = $9, host_id = $10, updated_at = now() WHERE id = $1`,
			id, in.Name, in.Description, in.MetricName, in.Operator, *in.Threshold, *in.WindowSeconds, in.Severity, in.Enabled, in.HostID); err != nil {
			return ruleWriteError(err, in.Name)
		}
		sameHost := (old.HostID == nil) == (in.HostID == nil) && (old.HostID == nil || *old.HostID == *in.HostID)
		reason := ""
		if !in.Enabled {
			reason = "rule_disabled"
		} else if old.MetricName != in.MetricName || old.Operator != in.Operator || old.Threshold != *in.Threshold ||
			old.WindowSeconds != *in.WindowSeconds || old.Severity != in.Severity || !sameHost {
			reason = "rule_changed"
		}
		if reason != "" {
			if err := s.closeAll(ctx, tx, id, reason); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, actor, audit.Entry{Action: "alert_rule.updated", TargetType: "alert_rule", TargetID: id.String(), Details: ruleDetails(in)}); err != nil {
			return err
		}
		out, err = getRule(ctx, tx, id)
		return err
	})
	if err == nil {
		s.hub.Publish(events.AlertChanged, map[string]any{"rule_id": id})
	}
	return out, err
}

// DeleteRule removes a rule; its past events remain in the history.
func (s *Service) DeleteRule(ctx context.Context, id uuid.UUID, actor audit.Actor) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockRule(ctx, tx, id); err != nil {
			return err
		}
		r, err := getRule(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.closeAll(ctx, tx, id, "rule_deleted"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM alert_rules WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{Action: "alert_rule.deleted", TargetType: "alert_rule", TargetID: id.String(), Details: map[string]any{"name": r.Name}})
	})
	if err == nil {
		s.hub.Publish(events.AlertChanged, map[string]any{"rule_id": id})
	}
	return err
}

// lockRule serialises edits against the evaluator, which takes the same lock.
func lockRule(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM alert_rules WHERE id = $1 FOR UPDATE`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierr.NotFound("Alert rule")
	}
	return err
}

// closeAll ends every open event of a rule and tells the channels, so nobody
// is left believing an alert is still active.
func (s *Service) closeAll(ctx context.Context, tx pgx.Tx, ruleID uuid.UUID, reason string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM alert_states WHERE alert_rule_id = $1`, ruleID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `UPDATE alert_events e SET status = 'resolved', resolved_at = now(), resolution_reason = $2
		FROM hosts h WHERE h.id = e.host_id AND e.alert_rule_id = $1 AND e.status = 'firing' RETURNING `+eventColumns, ruleID, reason)
	if err != nil {
		return err
	}
	closed, err := pgx.CollectRows(rows, pgx.RowToStructByName[Event])
	if err != nil {
		return err
	}
	for _, e := range closed {
		if err := s.announce(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}
