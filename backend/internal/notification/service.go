// Package notification manages channels and delivers messages through a
// transactional outbox.
package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/host"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

const (
	maxAttempts   = 8
	claimBatch    = 10
	claimLease    = time.Minute
	maxChannels   = 50
	deliveryKeeps = 30 * 24 * time.Hour
)

// Channel is the API view of a channel. The webhook URL is write-only.
type Channel struct {
	ID               uuid.UUID  `json:"id" db:"id"`
	Name             string     `json:"name" db:"name"`
	Type             string     `json:"type" db:"type"`
	NotifyHostStatus bool       `json:"notify_host_status" db:"notify_host_status"`
	Enabled          bool       `json:"enabled" db:"enabled"`
	CreatedAt        time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at" db:"updated_at"`
	LastStatus       *string    `json:"last_delivery_status" db:"last_status"`
	LastError        *string    `json:"last_delivery_error" db:"last_error"`
	LastAt           *time.Time `json:"last_delivery_at" db:"last_at"`
}

// Input creates or updates a channel. An empty webhook URL on update keeps the
// stored one.
type Input struct {
	Name             string `json:"name"`
	Type             string `json:"type"`
	WebhookURL       string `json:"webhook_url"`
	NotifyHostStatus bool   `json:"notify_host_status"`
	Enabled          bool   `json:"enabled"`
}

type secretConfig struct {
	WebhookURL string `json:"webhook_url"`
}

// Service implements channel management and delivery.
type Service struct {
	pool    *pgxpool.Pool
	vault   *Vault
	discord *Discord
	log     *slog.Logger
	backoff func(attempt int) time.Duration
}

// NewService wires the service.
func NewService(pool *pgxpool.Pool, v *Vault, d *Discord, log *slog.Logger) *Service {
	return &Service{pool: pool, vault: v, discord: d, log: log, backoff: backoff}
}

// backoff grows from about 5 seconds to at most 10 minutes, with jitter.
func backoff(attempt int) time.Duration {
	d := min(5*time.Second<<min(attempt-1, 10), 10*time.Minute)
	return d/2 + rand.N(d/2+1) // #nosec G404 -- jitter
}

const selectChannels = `SELECT c.id, c.name, c.type, c.notify_host_status, c.enabled, c.created_at, c.updated_at,
	d.status AS last_status, d.last_error, d.at AS last_at
	FROM notification_channels c LEFT JOIN LATERAL (
		SELECT status, last_error, coalesce(sent_at, created_at) AS at FROM notification_deliveries
		WHERE channel_id = c.id ORDER BY id DESC LIMIT 1) d ON true`

// List returns all channels.
func (s *Service) List(ctx context.Context) ([]Channel, error) {
	rows, err := s.pool.Query(ctx, selectChannels+` ORDER BY lower(c.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Channel])
}

func (s *Service) get(ctx context.Context, q storage.Querier, id uuid.UUID) (Channel, error) {
	rows, err := q.Query(ctx, selectChannels+` WHERE c.id = $1`, id)
	if err != nil {
		return Channel{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Channel])
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apierr.NotFound("Notification channel")
	}
	return c, err
}

func (s *Service) validate(in *Input, urlRequired bool) error {
	f := map[string]string{}
	in.Name, in.WebhookURL = strings.TrimSpace(in.Name), strings.TrimSpace(in.WebhookURL)
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > 100 {
		f["name"] = "Enter a name of 1 to 100 characters."
	}
	if in.Type != "discord" {
		f["type"] = "Only discord is supported."
	}
	if in.WebhookURL != "" || urlRequired {
		if p := s.discord.ValidateURL(in.WebhookURL); p != "" {
			f["webhook_url"] = p
		}
	}
	return apierr.Validation(f)
}

func (s *Service) seal(id uuid.UUID, in Input) ([]byte, error) {
	b, err := json.Marshal(secretConfig{WebhookURL: in.WebhookURL})
	if err != nil {
		return nil, err
	}
	return s.vault.Seal(b, id[:])
}

// Create adds a channel.
func (s *Service) Create(ctx context.Context, in Input, actor audit.Actor) (Channel, error) {
	if err := s.validate(&in, true); err != nil {
		return Channel{}, err
	}
	id := uuid.New()
	sealed, err := s.seal(id, in)
	if err != nil {
		return Channel{}, err
	}
	var c Channel
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO notification_channels (id, name, type, configuration, notify_host_status, enabled)
			SELECT $1, $2, $3, $4, $5, $6 WHERE (SELECT count(*) FROM notification_channels) < $7`,
			id, in.Name, in.Type, sealed, in.NotifyHostStatus, in.Enabled, maxChannels)
		if storage.UniqueViolation(err) != "" {
			return apierr.Conflict("channel_exists", "A channel named %q already exists.", in.Name)
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apierr.Conflict("too_many_channels", "At most %d channels are supported.", maxChannels)
		}
		if err := audit.Record(ctx, tx, actor, audit.Entry{
			Action: "notification_channel.created", TargetType: "notification_channel", TargetID: id.String(),
			Details: map[string]any{"name": in.Name, "type": in.Type},
		}); err != nil {
			return err
		}
		c, err = s.get(ctx, tx, id)
		return err
	})
	return c, err
}

// Update changes a channel.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in Input, actor audit.Actor) (Channel, error) {
	if err := s.validate(&in, false); err != nil {
		return Channel{}, err
	}
	var sealed []byte
	var err error
	if in.WebhookURL != "" {
		if sealed, err = s.seal(id, in); err != nil {
			return Channel{}, err
		}
	}
	var c Channel
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE notification_channels SET name = $2, configuration = coalesce($3, configuration),
			notify_host_status = $4, enabled = $5, updated_at = now() WHERE id = $1`,
			id, in.Name, sealed, in.NotifyHostStatus, in.Enabled)
		if storage.UniqueViolation(err) != "" {
			return apierr.Conflict("channel_exists", "A channel named %q already exists.", in.Name)
		}
		if err != nil {
			return err
		}
		if c, err = s.get(ctx, tx, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "notification_channel.updated", TargetType: "notification_channel", TargetID: id.String(),
			Details: map[string]any{"name": in.Name, "enabled": in.Enabled, "webhook_changed": sealed != nil},
		})
	})
	return c, err
}

// Delete removes a channel and its queued deliveries.
func (s *Service) Delete(ctx context.Context, id uuid.UUID, actor audit.Actor) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apierr.NotFound("Notification channel")
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "notification_channel.deleted", TargetType: "notification_channel", TargetID: id.String(),
		})
	})
}

// Test sends a message immediately and reports the outcome.
func (s *Service) Test(ctx context.Context, id uuid.UUID) error {
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT configuration FROM notification_channels WHERE id = $1`, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierr.NotFound("Notification channel")
	}
	if err != nil {
		return err
	}
	if err := s.send(ctx, id, sealed, Message{
		Title: "Test notification", Body: "This channel is configured correctly.", Level: "info", At: time.Now(),
	}); err != nil {
		s.log.Warn("test notification failed", "channel_id", id, "error", err)
		return apierr.New(502, "delivery_failed", "The test message could not be delivered: %s.", err)
	}
	return nil
}

// Enqueue writes a message to the outbox of every enabled channel. Run it in
// the transaction that changes state: the message then exists exactly when the
// change does, and dedupeKey makes a repeat a no-op.
func (s *Service) Enqueue(ctx context.Context, q storage.Querier, dedupeKey string, hostStatusOnly bool, m Message) error {
	_, err := q.Exec(ctx, `INSERT INTO notification_deliveries (channel_id, dedupe_key, payload)
		SELECT id, $1, $2 FROM notification_channels WHERE enabled AND (NOT $3 OR notify_host_status)
		ON CONFLICT DO NOTHING`, dedupeKey, m, hostStatusOnly)
	return err
}

// AnnounceHost queues a host connectivity notification.
func (s *Service) AnnounceHost(ctx context.Context, q storage.Querier, c host.StatusChange) error {
	m := Message{
		Title: "Host offline: " + c.Name, Body: "The monitoring agent has stopped reporting.", Level: "critical", At: c.At,
		Fields: []Field{{"Host", c.Name}},
	}
	if c.Status == host.StatusOnline {
		m.Title, m.Body, m.Level = "Host online: "+c.Name, "The monitoring agent is reporting again.", "good"
	}
	return s.Enqueue(ctx, q, fmt.Sprintf("host:%s:%s:%d", c.HostID, c.Status, c.At.UnixMicro()), true, m)
}

func (s *Service) send(ctx context.Context, channelID uuid.UUID, sealed []byte, m Message) error {
	plain, err := s.vault.Open(sealed, channelID[:])
	if err != nil {
		return &deliveryError{msg: err.Error(), permanent: true}
	}
	var cfg secretConfig
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return &deliveryError{msg: "stored channel configuration is malformed", permanent: true}
	}
	return s.discord.Send(ctx, cfg.WebhookURL, m)
}

type delivery struct {
	ID        int64
	ChannelID uuid.UUID
	Payload   Message
	Attempts  int
	Config    []byte
}

// DeliverDue sends queued messages and returns how many were attempted. Rows
// are leased before sending, so a crash delays a message instead of losing it.
// Delivery is therefore at-least-once: a crash between Discord accepting a
// message and the row being marked sent repeats that one message.
func (s *Service) DeliverDue(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE notification_deliveries d SET attempts = attempts + 1, next_attempt_at = now() + $2::interval
		FROM notification_channels c
		WHERE c.id = d.channel_id AND d.id IN (
			SELECT id FROM notification_deliveries WHERE status = 'pending' AND next_attempt_at <= now()
			ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING d.id, d.channel_id, d.payload, d.attempts, c.configuration`, claimBatch, claimLease)
	if err != nil {
		return 0, err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[delivery])
	if err != nil {
		return 0, err
	}
	for i, d := range due {
		if err := s.deliver(ctx, d); err != nil {
			return i, err
		}
	}
	return len(due), nil
}

func (s *Service) deliver(ctx context.Context, d delivery) error {
	sendErr := s.send(ctx, d.ChannelID, d.Config, d.Payload)
	if ctx.Err() != nil {
		return ctx.Err() // shutting down; the lease expires and it is retried
	}
	if sendErr == nil {
		_, err := s.pool.Exec(ctx, `UPDATE notification_deliveries SET status = 'sent', sent_at = now(), last_error = '' WHERE id = $1`, d.ID)
		return err
	}
	var de *deliveryError
	permanent, wait := false, s.backoff(d.Attempts)
	if errors.As(sendErr, &de) {
		permanent, wait = de.permanent, max(wait, de.retryAfter)
	}
	if permanent || d.Attempts >= maxAttempts {
		s.log.Error("notification failed permanently", "delivery_id", d.ID, "channel_id", d.ChannelID, "attempts", d.Attempts, "error", sendErr)
		_, err := s.pool.Exec(ctx, `UPDATE notification_deliveries SET status = 'failed', last_error = $2 WHERE id = $1`, d.ID, sendErr.Error())
		return err
	}
	s.log.Warn("notification failed, will retry", "delivery_id", d.ID, "channel_id", d.ChannelID, "attempt", d.Attempts, "retry_in", wait.String(), "error", sendErr)
	_, err := s.pool.Exec(ctx, `UPDATE notification_deliveries SET next_attempt_at = now() + $2::interval, last_error = $3 WHERE id = $1`, d.ID, wait, sendErr.Error())
	return err
}

// Purge removes finished deliveries once they are too old to matter.
func (s *Service) Purge(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM notification_deliveries WHERE status <> 'pending' AND created_at < now() - $1::interval`, deliveryKeeps)
	return tag.RowsAffected(), err
}
