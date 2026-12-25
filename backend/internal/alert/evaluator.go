package alert

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
)

// reading is the evaluation input for one series of one host.
type reading struct {
	HostID      uuid.UUID
	Attributes  map[string]string
	Value       float64
	Latest      time.Time
	Breached    bool
	BreachStart *time.Time
}

const breaches = `CASE $%[1]d::text WHEN 'gt' THEN %[2]s > $%[3]d WHEN 'gte' THEN %[2]s >= $%[3]d
	WHEN 'lt' THEN %[2]s < $%[3]d WHEN 'lte' THEN %[2]s <= $%[3]d ELSE %[2]s = $%[3]d END`

// For every series: the newest sample and the start of the newest run of
// breaching samples. A run restarts after a healthy sample or after a gap
// longer than the staleness limit. State is derived from stored samples rather
// than kept in memory, so restarts lose nothing and dips between two
// evaluations are still seen.
var evaluateSQL = `WITH pts AS (
	SELECT s.id, s.host_id, s.attributes, p."timestamp" AS ts, p.value,
		` + fmt.Sprintf(breaches, 5, "p.value", 6) + ` AS bad
	FROM metric_series s JOIN hosts h ON h.id = s.host_id AND h.deleted_at IS NULL
	JOIN metric_points p ON p.series_id = s.id
	WHERE s.metric_name = $1 AND s.attributes @> $2::jsonb AND ($3::uuid IS NULL OR s.host_id = $3)
		AND p."timestamp" > now() - $4::interval AND p."timestamp" <= now() + interval '5 minutes'
), marked AS (
	SELECT *, bad AND (lag(bad) OVER w IS NOT TRUE OR ts - lag(ts) OVER w > $7::interval) AS starts
	FROM pts WINDOW w AS (PARTITION BY id ORDER BY ts)
), last AS (
	SELECT DISTINCT ON (id) id, host_id, attributes, value, ts, bad FROM marked ORDER BY id, ts DESC
)
SELECT last.host_id, last.attributes, last.value, last.ts, last.bad,
	(SELECT max(m.ts) FROM marked m WHERE m.id = last.id AND m.starts)
FROM last WHERE last.ts > now() - $7::interval`

// Heartbeat age grows on its own, so its sustained duration is measured from
// the moment the threshold was crossed.
var heartbeatSQL = `SELECT id, '{}'::jsonb, age, now(), ` + fmt.Sprintf(breaches, 1, "age", 2) + `,
	CASE WHEN $1 IN ('gt', 'gte') THEN last_seen_at + make_interval(secs => $2) ELSE last_seen_at END
	FROM (SELECT id, last_seen_at, greatest(extract(epoch FROM now() - last_seen_at)::float8, 0) AS age FROM hosts
		WHERE deleted_at IS NULL AND last_seen_at IS NOT NULL AND ($3::uuid IS NULL OR id = $3)) h`

// verdict is the combined reading of all series of a host.
type verdict struct {
	Observation
	value float64
	attrs map[string]string
}

// combine folds a host's series into one verdict. The host is in breach while
// any series is; the longest-running breach is the one reported.
func combine(readings []reading, op string) map[uuid.UUID]verdict {
	out := map[uuid.UUID]verdict{}
	for _, r := range readings {
		v := verdict{
			Observation: Observation{HasData: true, Breached: r.Breached && r.BreachStart != nil, Latest: r.Latest},
			value:       r.Value, attrs: r.Attributes,
		}
		if v.Breached {
			v.BreachStart = *r.BreachStart
		}
		cur, ok := out[r.HostID]
		replace := !ok
		switch {
		case !ok:
		case v.Breached != cur.Breached:
			replace = v.Breached
		case v.Breached && !v.BreachStart.Equal(cur.BreachStart):
			replace = v.BreachStart.Before(cur.BreachStart)
		case op == "lt" || op == "lte":
			replace = v.value < cur.value
		default:
			replace = v.value > cur.value
		}
		if replace {
			out[r.HostID] = v
		}
	}
	return out
}

func (s *Service) read(ctx context.Context, r Rule) (map[uuid.UUID]verdict, error) {
	var rows pgx.Rows
	var err error
	if r.MetricName == metrics.HeartbeatAge {
		rows, err = s.pool.Query(ctx, heartbeatSQL, r.Operator, r.Threshold, r.HostID)
	} else {
		d, ok := metrics.Lookup(r.MetricName)
		if !ok {
			return nil, fmt.Errorf("rule %s uses unknown metric %q", r.ID, r.MetricName)
		}
		lookback := time.Duration(r.WindowSeconds)*time.Second + s.staleAfter
		rows, err = s.pool.Query(ctx, evaluateSQL, r.MetricName, d.DefaultFilter, r.HostID, lookback, r.Operator, r.Threshold, s.staleAfter)
	}
	if err != nil {
		return nil, err
	}
	readings, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reading])
	if err != nil {
		return nil, err
	}
	return combine(readings, r.Operator), nil
}

// EvaluateAll evaluates every enabled rule once and returns the number of
// alerts that fired or resolved. One failing rule does not stop the others.
func (s *Service) EvaluateAll(ctx context.Context) (int, error) {
	rules, err := queryRules(ctx, s.pool, ` WHERE r.enabled ORDER BY r.id`)
	if err != nil {
		return 0, err
	}
	changed := 0
	var errs []error
	for _, r := range rules {
		if r.MetricName == metrics.HeartbeatAge && time.Now().Before(s.graceUntil) {
			continue
		}
		n, err := s.evaluate(ctx, r)
		if changed += n; err != nil {
			if ctx.Err() != nil {
				return changed, ctx.Err()
			}
			errs = append(errs, fmt.Errorf("rule %s: %w", r.ID, err))
		}
	}
	return changed, errors.Join(errs...)
}

type liveState struct {
	HostID uuid.UUID
	State  State
}

func (s *Service) evaluate(ctx context.Context, r Rule) (int, error) {
	verdicts, err := s.read(ctx, r)
	if err != nil {
		return 0, err
	}
	var changed []Event
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The rule may have been edited since it was loaded; if so, skip this
		// round rather than act on an outdated definition.
		var current bool
		err := tx.QueryRow(ctx, `SELECT enabled AND updated_at = $2 FROM alert_rules WHERE id = $1 FOR UPDATE`, r.ID, r.UpdatedAt).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !current) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT host_id, state FROM alert_states WHERE alert_rule_id = $1`, r.ID)
		if err != nil {
			return err
		}
		live, err := pgx.CollectRows(rows, pgx.RowToStructByPos[liveState])
		if err != nil {
			return err
		}
		states := map[uuid.UUID]State{}
		for _, l := range live {
			states[l.HostID] = l.State
			if _, ok := verdicts[l.HostID]; !ok {
				verdicts[l.HostID] = verdict{} // no data
			}
		}
		for hostID, v := range verdicts {
			from, ok := states[hostID]
			if !ok {
				from = OK
			}
			e, err := s.apply(ctx, tx, r, hostID, from, v)
			if err != nil {
				return err
			}
			if e != nil {
				changed = append(changed, *e)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, e := range changed {
		s.hub.Publish(events.AlertChanged, map[string]any{"event_id": e.ID, "host_id": e.HostID, "status": e.Status})
	}
	return len(changed), nil
}

// apply moves one host to its next state and returns the event that fired or
// resolved, if any.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, r Rule, hostID uuid.UUID, from State, v verdict) (*Event, error) {
	to := Next(from, v.Observation, time.Duration(r.WindowSeconds)*time.Second)
	if to == OK {
		if from == OK {
			return nil, nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM alert_states WHERE alert_rule_id = $1 AND host_id = $2`, r.ID, hostID); err != nil {
			return nil, err
		}
		if from != Firing {
			return nil, nil
		}
		return s.transition(ctx, tx, `UPDATE alert_events e SET status = 'resolved', resolved_at = now(),
			resolution_reason = 'recovered', observed_value = $3, last_evaluated_at = now()
			FROM hosts h WHERE h.id = e.host_id AND e.alert_rule_id = $1 AND e.host_id = $2 AND e.status = 'firing'
			RETURNING `+eventColumns, r.ID, hostID, v.value)
	}
	if !v.HasData {
		return nil, nil // firing without data: hold, and leave last_evaluated_at truthful
	}
	if _, err := tx.Exec(ctx, `INSERT INTO alert_states (alert_rule_id, host_id, state, since, observed_value, last_evaluated_at)
		SELECT $1, id, $3, now(), $4, now() FROM hosts WHERE id = $2 AND deleted_at IS NULL
		ON CONFLICT (alert_rule_id, host_id) DO UPDATE SET state = excluded.state, observed_value = excluded.observed_value,
			last_evaluated_at = excluded.last_evaluated_at,
			since = CASE WHEN alert_states.state = excluded.state THEN alert_states.since ELSE excluded.since END`,
		r.ID, hostID, string(to), v.value); err != nil {
		return nil, err
	}
	switch {
	case to != Firing:
		return nil, nil
	case from == Firing: // same episode: refresh it, never open a second one
		_, err := tx.Exec(ctx, `UPDATE alert_events SET observed_value = $3, attributes = $4, last_evaluated_at = now()
			WHERE alert_rule_id = $1 AND host_id = $2 AND status = 'firing'`, r.ID, hostID, v.value, v.attrs)
		return nil, err
	}
	return s.transition(ctx, tx, `WITH e AS (
			INSERT INTO alert_events (alert_rule_id, host_id, rule_name, metric_name, condition_operator, severity, attributes,
				status, observed_value, threshold_value, started_at, last_evaluated_at)
			SELECT $1, id, $3, $4, $5, $6, $7, 'firing', $8, $9, now(), now() FROM hosts WHERE id = $2 AND deleted_at IS NULL
			ON CONFLICT DO NOTHING RETURNING *)
		SELECT `+eventColumns+` FROM e JOIN hosts h ON h.id = e.host_id`,
		r.ID, hostID, r.Name, r.MetricName, r.Operator, r.Severity, v.attrs, v.value, r.Threshold)
}

// transition runs a statement returning at most one event and queues its
// notification in the same transaction.
func (s *Service) transition(ctx context.Context, tx pgx.Tx, sql string, args ...any) (*Event, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Event])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, s.announce(ctx, tx, e)
}
