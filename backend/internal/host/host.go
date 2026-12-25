// Package host manages monitored machines and their agent credentials.
package host

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/auth"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// Host statuses. Pending hosts were enrolled but have never reported.
const (
	StatusPending = "pending"
	StatusOnline  = "online"
	StatusOffline = "offline"
)

// Host is a monitored machine with its latest resource readings.
type Host struct {
	ID              uuid.UUID  `json:"id" db:"id"`
	DisplayName     string     `json:"display_name" db:"display_name"`
	Hostname        string     `json:"hostname" db:"hostname"`
	OperatingSystem string     `json:"operating_system" db:"operating_system"`
	PlatformVersion string     `json:"platform_version" db:"platform_version"`
	Architecture    string     `json:"architecture" db:"architecture"`
	CPUCores        int        `json:"cpu_cores" db:"cpu_cores"`
	AgentVersion    string     `json:"agent_version" db:"agent_version"`
	BootTime        *time.Time `json:"boot_time" db:"boot_time"`
	Status          string     `json:"status" db:"status"`
	LastSeenAt      *time.Time `json:"last_seen_at" db:"last_seen_at"`
	CreatedAt       time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at" db:"updated_at"`
	// Null when the host has no recent sample; never reported as zero.
	CPU          *float64 `json:"cpu_percent" db:"cpu"`
	Memory       *float64 `json:"memory_percent" db:"memory"`
	Disk         *float64 `json:"disk_percent" db:"disk"`
	AgentStatus  string   `json:"agent_status" db:"agent_status"`
	AgentPrefix  string   `json:"agent_token_prefix" db:"token_prefix"`
	FiringAlerts int      `json:"firing_alerts" db:"firing_alerts"`
}

// StatusView is the lightweight status document.
type StatusView struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	ServerTime time.Time  `json:"server_time"`
}

// Enrollment is returned once, when a credential is issued.
type Enrollment struct {
	HostID      uuid.UUID `json:"host_id"`
	DisplayName string    `json:"display_name"`
	AgentToken  string    `json:"agent_token"`
	TokenPrefix string    `json:"token_prefix"`
}

// Agent is an authenticated agent principal.
type Agent struct {
	ID     uuid.UUID
	HostID uuid.UUID
}

// Info is what an agent reports about its machine.
type Info struct {
	MachineID       string     `json:"machine_id"`
	Hostname        string     `json:"hostname"`
	OperatingSystem string     `json:"operating_system"`
	PlatformVersion string     `json:"platform_version"`
	Architecture    string     `json:"architecture"`
	CPUCores        int        `json:"cpu_cores"`
	AgentVersion    string     `json:"agent_version"`
	BootTime        *time.Time `json:"boot_time"`
}

// Service implements host management.
type Service struct {
	pool     *pgxpool.Pool
	hub      *events.Hub
	announce Announcer
}

// StatusChange describes a host going offline or coming back.
type StatusChange struct {
	HostID uuid.UUID
	Name   string
	Status string
	At     time.Time
}

// Announcer queues notifications inside the transaction that changes status.
type Announcer func(ctx context.Context, q storage.Querier, c StatusChange) error

// NewService wires the service.
func NewService(pool *pgxpool.Pool, hub *events.Hub, announce Announcer) *Service {
	return &Service{pool: pool, hub: hub, announce: announce}
}

// latest reads the newest sample of a metric through the primary key: one index
// probe per series. Samples older than five minutes before the host was last
// seen (an unmounted disk, say) are ignored.
const latest = `(SELECT max(p.value) FROM metric_series s CROSS JOIN LATERAL (
	SELECT value FROM metric_points WHERE series_id = s.id AND "timestamp" > h.last_seen_at - interval '5 minutes'
	ORDER BY "timestamp" DESC LIMIT 1) p WHERE s.host_id = h.id AND s.metric_name = '%s'%s)`

var selectHosts = `SELECT h.id, h.display_name, h.hostname, h.operating_system, h.platform_version, h.architecture,
	h.cpu_cores, h.agent_version, h.boot_time, h.status, h.last_seen_at, h.created_at, h.updated_at,
	` + fmt.Sprintf(latest, "system.cpu.utilization", ` AND s.attributes = '{"cpu":"total"}'`) + ` AS cpu,
	` + fmt.Sprintf(latest, "system.memory.utilization", "") + ` AS memory,
	` + fmt.Sprintf(latest, "system.filesystem.utilization", "") + ` AS disk,
	CASE WHEN a.id IS NULL THEN 'revoked' ELSE 'active' END AS agent_status,
	coalesce(a.token_prefix, '') AS token_prefix,
	(SELECT count(*) FROM alert_events e WHERE e.host_id = h.id AND e.status = 'firing')::int AS firing_alerts
	FROM hosts h LEFT JOIN agents a ON a.host_id = h.id AND a.status = 'active'
	WHERE h.deleted_at IS NULL`

// Sort keys map to fixed SQL; client input never reaches the query text.
var sortColumns = map[string]string{
	"name": "lower(display_name)", "hostname": "lower(hostname)", "operating_system": "lower(operating_system)",
	"status": "status", "last_seen_at": "last_seen_at", "created_at": "created_at",
	"cpu": "cpu", "memory": "memory", "disk": "disk",
}

// Filter selects and orders hosts.
type Filter struct {
	Search, Status, Sort string
	Desc                 bool
	Limit, Offset        int
}

// List returns one page of hosts and the total match count.
func (s *Service) List(ctx context.Context, f Filter) ([]Host, int, error) {
	col, ok := sortColumns[f.Sort]
	if !ok {
		return nil, 0, apierr.Invalid("Unknown sort field %q.", f.Sort)
	}
	switch f.Status {
	case "", StatusPending, StatusOnline, StatusOffline:
	default:
		return nil, 0, apierr.Invalid("Unknown status %q.", f.Status)
	}
	dir := "ASC"
	if f.Desc {
		dir = "DESC"
	}
	search := ""
	if f.Search != "" {
		search = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Search) + "%"
	}
	const where = ` AND ($1 = '' OR h.status = $1)
		AND ($2 = '' OR h.display_name ILIKE $2 OR h.hostname ILIKE $2 OR h.operating_system ILIKE $2)`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM hosts h WHERE h.deleted_at IS NULL`+where, f.Status, search).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT * FROM (`+selectHosts+where+`) x ORDER BY `+col+` `+dir+` NULLS LAST, id LIMIT $3 OFFSET $4`,
		f.Status, search, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Host])
	return out, total, err
}

// Get returns one host.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Host, error) {
	rows, err := s.pool.Query(ctx, selectHosts+` AND h.id = $1`, id)
	if err != nil {
		return Host{}, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Host])
	if errors.Is(err, pgx.ErrNoRows) {
		return Host{}, apierr.NotFound("Host")
	}
	return h, err
}

// Status returns the host's connectivity only.
func (s *Service) Status(ctx context.Context, id uuid.UUID) (StatusView, error) {
	v := StatusView{ID: id}
	err := s.pool.QueryRow(ctx, `SELECT status, last_seen_at, now() FROM hosts WHERE id = $1 AND deleted_at IS NULL`, id).
		Scan(&v.Status, &v.LastSeenAt, &v.ServerTime)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, apierr.NotFound("Host")
	}
	return v, err
}

// Enroll registers a host and issues its agent credential.
func (s *Service) Enroll(ctx context.Context, name string, actor audit.Actor) (Enrollment, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return Enrollment{}, apierr.Validation(map[string]string{"display_name": "Enter a name of 1 to 100 characters."})
	}
	out := Enrollment{DisplayName: name}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO hosts (display_name) VALUES ($1) RETURNING id`, name).Scan(&out.HostID)
		if storage.UniqueViolation(err) != "" {
			return apierr.Conflict("host_exists", "A host named %q is already registered.", name)
		}
		if err != nil {
			return err
		}
		if out.AgentToken, out.TokenPrefix, err = issueToken(ctx, tx, out.HostID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "agent.enrolled", TargetType: "host", TargetID: out.HostID.String(),
			Details: map[string]any{"display_name": name, "token_prefix": out.TokenPrefix},
		})
	})
	if err != nil {
		return Enrollment{}, err
	}
	s.hub.Publish(events.HostsChanged, map[string]any{"host_id": out.HostID})
	return out, nil
}

func issueToken(ctx context.Context, tx pgx.Tx, hostID uuid.UUID) (token, prefix string, err error) {
	token, prefix = auth.NewAgentToken()
	_, err = tx.Exec(ctx, `INSERT INTO agents (host_id, token_hash, token_prefix) VALUES ($1, $2, $3)`,
		hostID, auth.HashToken(token), prefix)
	return token, prefix, err
}

func lockHost(ctx context.Context, tx pgx.Tx, id uuid.UUID) (name string, err error) {
	err = tx.QueryRow(ctx, `SELECT display_name FROM hosts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		err = apierr.NotFound("Host")
	}
	return name, err
}

const revokeActive = `UPDATE agents SET status = 'revoked', revoked_at = now() WHERE host_id = $1 AND status = 'active'`

// RotateToken revokes the current credential and issues a new one atomically.
// It also restores access to a host whose agent was revoked.
func (s *Service) RotateToken(ctx context.Context, id uuid.UUID, actor audit.Actor) (Enrollment, error) {
	out := Enrollment{HostID: id}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if out.DisplayName, err = lockHost(ctx, tx, id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, revokeActive, id); err != nil {
			return err
		}
		if out.AgentToken, out.TokenPrefix, err = issueToken(ctx, tx, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "agent.token_rotated", TargetType: "host", TargetID: id.String(),
			Details: map[string]any{"token_prefix": out.TokenPrefix},
		})
	})
	if err != nil {
		return Enrollment{}, err
	}
	s.hub.Publish(events.HostsChanged, map[string]any{"host_id": id})
	return out, nil
}

// Revoke disables the host's credential but keeps the host and its history.
func (s *Service) Revoke(ctx context.Context, id uuid.UUID, actor audit.Actor) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := lockHost(ctx, tx, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, revokeActive, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apierr.Conflict("already_revoked", "This host has no active agent credential.")
		}
		return audit.Record(ctx, tx, actor, audit.Entry{Action: "agent.revoked", TargetType: "host", TargetID: id.String()})
	})
	if err == nil {
		s.hub.Publish(events.HostsChanged, map[string]any{"host_id": id})
	}
	return err
}

// Delete hides the host and revokes its agent immediately. Its samples can
// number in the millions, so the background cleaner removes them in batches.
func (s *Service) Delete(ctx context.Context, id uuid.UUID, actor audit.Actor) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		name, err := lockHost(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, q := range []string{
			`UPDATE hosts SET deleted_at = now(), updated_at = now() WHERE id = $1`,
			revokeActive,
			`DELETE FROM alert_states WHERE host_id = $1`,
			`DELETE FROM alert_events WHERE host_id = $1`,
			`DELETE FROM alert_rules WHERE host_id = $1`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "host.deleted", TargetType: "host", TargetID: id.String(), Details: map[string]any{"display_name": name},
		})
	})
	if err == nil {
		s.hub.Publish(events.HostsChanged, map[string]any{"host_id": id})
		s.hub.Publish(events.AlertChanged, map[string]any{"host_id": id})
	}
	return err
}

// AuthenticateAgent resolves a bearer token to its agent.
func (s *Service) AuthenticateAgent(ctx context.Context, token string) (*Agent, error) {
	denied := apierr.Unauthorized("Agent credentials are invalid or have been revoked.")
	if !auth.LooksLikeAgentToken(token) {
		return nil, denied
	}
	var a Agent
	var stale bool
	err := s.pool.QueryRow(ctx, `SELECT id, host_id, last_authenticated_at IS NULL OR last_authenticated_at < now() - interval '1 minute'
		FROM agents WHERE token_hash = $1 AND status = 'active'`, auth.HashToken(token)).Scan(&a.ID, &a.HostID, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	if stale { // at most one write per agent per minute
		if _, err := s.pool.Exec(ctx, `UPDATE agents SET last_authenticated_at = now() WHERE id = $1`, a.ID); err != nil {
			return nil, err
		}
	}
	return &a, nil
}

func (i *Info) validate() error {
	f := map[string]string{}
	check := func(field string, v *string, min, max int) {
		*v = strings.TrimSpace(*v)
		if n := utf8.RuneCountInString(*v); n < min || n > max || strings.ContainsFunc(*v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			f[field] = fmt.Sprintf("Must be %d to %d printable characters.", min, max)
		}
	}
	check("machine_id", &i.MachineID, 1, 128)
	check("hostname", &i.Hostname, 1, 255)
	check("operating_system", &i.OperatingSystem, 0, 100)
	check("platform_version", &i.PlatformVersion, 0, 100)
	check("architecture", &i.Architecture, 0, 50)
	check("agent_version", &i.AgentVersion, 0, 50)
	if i.CPUCores < 0 || i.CPUCores > 65536 {
		f["cpu_cores"] = "Out of range."
	}
	return apierr.Validation(f)
}

// Register records the machine an agent runs on.
func (s *Service) Register(ctx context.Context, a *Agent, i Info) error {
	if err := i.validate(); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE hosts SET machine_id = $2, hostname = $3, operating_system = $4,
		platform_version = $5, architecture = $6, cpu_cores = $7, agent_version = $8, boot_time = $9, updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL`,
		a.HostID, i.MachineID, i.Hostname, i.OperatingSystem, i.PlatformVersion, i.Architecture, i.CPUCores, i.AgentVersion, i.BootTime)
	if storage.UniqueViolation(err) == "hosts_machine_id_key" {
		return apierr.Conflict("machine_already_registered",
			"This machine is already registered as another host. Reuse that host's token, or set AGENT_INSTANCE_ID if the machine ID is cloned.")
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apierr.NotFound("Host")
	}
	return s.Seen(ctx, a.HostID, i.AgentVersion)
}

// Seen marks a host alive and announces the transition to online.
func (s *Service) Seen(ctx context.Context, id uuid.UUID, agentVersion string) error {
	// Fast path: the host is already online, one statement suffices.
	tag, err := s.pool.Exec(ctx, `UPDATE hosts SET last_seen_at = now(),
		agent_version = CASE WHEN $2 = '' THEN agent_version ELSE $2 END
		WHERE id = $1 AND status = 'online' AND deleted_at IS NULL`, id, agentVersion)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	changed := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c := StatusChange{HostID: id, Status: StatusOnline}
		var previous string
		err := tx.QueryRow(ctx, `SELECT status, display_name, now() FROM hosts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id).
			Scan(&previous, &c.Name, &c.At)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.NotFound("Host")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE hosts SET last_seen_at = now(), status = 'online' WHERE id = $1`, id); err != nil {
			return err
		}
		changed = previous != StatusOnline
		if previous == StatusOffline { // a first connection is not a recovery
			return s.announce(ctx, tx, c)
		}
		return nil
	})
	if err == nil && changed {
		s.hub.Publish(events.HostStatus, map[string]any{"host_id": id, "status": StatusOnline})
	}
	return err
}

// MarkOffline flips hosts not heard from within the threshold and returns how
// many changed.
func (s *Service) MarkOffline(ctx context.Context, after time.Duration) (int, error) {
	var changes []StatusChange
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE hosts SET status = 'offline', updated_at = now()
			WHERE status = 'online' AND deleted_at IS NULL AND last_seen_at < now() - $1::interval
			RETURNING id, display_name, now()`, after)
		if err != nil {
			return err
		}
		changes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StatusChange, error) {
			c := StatusChange{Status: StatusOffline}
			err := r.Scan(&c.HostID, &c.Name, &c.At)
			return c, err
		})
		if err != nil {
			return err
		}
		for _, c := range changes {
			if err := s.announce(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, c := range changes {
		s.hub.Publish(events.HostStatus, map[string]any{"host_id": c.HostID, "status": StatusOffline})
	}
	return len(changes), nil
}
