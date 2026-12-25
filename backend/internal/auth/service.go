// Package auth manages users, browser sessions and first-run setup.
package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// Roles.
const (
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// maxSessionsPerUser bounds session growth; the oldest are dropped first.
const maxSessionsPerUser = 20

// User is the API representation of an account. It never carries the hash.
type User struct {
	ID          uuid.UUID  `json:"id" db:"id"`
	Email       string     `json:"email" db:"email"`
	DisplayName string     `json:"display_name" db:"display_name"`
	Role        string     `json:"role" db:"role"`
	CreatedAt   time.Time  `json:"created_at" db:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at" db:"last_login_at"`
}

// Session is an authenticated browser session.
type Session struct {
	ID        uuid.UUID
	User      User
	CSRFToken string
	ExpiresAt time.Time
}

// Actor converts a session into an audit actor.
func (s *Session) Actor(ip string) audit.Actor {
	return audit.Actor{UserID: s.User.ID, Label: s.User.Email, IP: ip}
}

// Service implements authentication.
type Service struct {
	pool       *pgxpool.Pool
	ttl        time.Duration
	setupToken string
	dummyHash  string
}

// NewService prepares the service. An empty setupToken is replaced by a random
// one, retrievable through SetupToken.
func NewService(ctx context.Context, pool *pgxpool.Pool, ttl time.Duration, setupToken string) (*Service, error) {
	if setupToken == "" {
		setupToken = randomHex(16)
	}
	// Verified against when an email is unknown, so timing does not reveal
	// which accounts exist.
	dummy, err := HashPassword(ctx, randomHex(16))
	if err != nil {
		return nil, err
	}
	return &Service{pool: pool, ttl: ttl, setupToken: setupToken, dummyHash: dummy}, nil
}

// SetupToken returns the token that authorises first-run setup.
func (s *Service) SetupToken() string { return s.setupToken }

// SetupRequired reports whether no user exists yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists)
	return !exists, err
}

// NewUser describes an account to create.
type NewUser struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
	Role        string `json:"role"`
}

func (n *NewUser) validate() error {
	f := map[string]string{}
	n.Email, n.DisplayName = strings.TrimSpace(n.Email), strings.TrimSpace(n.DisplayName)
	if a, err := mail.ParseAddress(n.Email); err != nil || a.Address != n.Email || len(n.Email) > 254 {
		f["email"] = "Enter a valid email address."
	}
	if p := validateDisplayName(n.DisplayName); p != "" {
		f["display_name"] = p
	}
	if p := ValidatePassword(n.Password); p != "" {
		f["password"] = p
	}
	if n.Role != RoleAdmin && n.Role != RoleViewer {
		f["role"] = "Role must be admin or viewer."
	}
	return apierr.Validation(f)
}

func validateDisplayName(name string) string {
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return "Enter a name of 1 to 100 characters."
	}
	return ""
}

const userColumns = `id, email, display_name, role, created_at, last_login_at`

func insertUser(ctx context.Context, q storage.Querier, n NewUser, hash string) (User, error) {
	rows, err := q.Query(ctx, `INSERT INTO users (email, display_name, role, password_hash)
		VALUES ($1, $2, $3, $4) RETURNING `+userColumns, n.Email, n.DisplayName, n.Role, hash)
	if err != nil {
		return User{}, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[User])
	if storage.UniqueViolation(err) != "" {
		return User{}, apierr.Conflict("email_taken", "An account with this email already exists.")
	}
	return u, err
}

// Setup creates the first administrator. It works exactly once.
func (s *Service) Setup(ctx context.Context, token string, n NewUser, ip string) (User, error) {
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(s.setupToken)) != 1 {
		return User{}, apierr.Forbidden("invalid_setup_token", "The setup token is incorrect. It is printed in the backend log at startup.")
	}
	n.Role = RoleAdmin
	if err := n.validate(); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(ctx, n.Password)
	if err != nil {
		return User{}, err
	}
	var u User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialises concurrent setup attempts.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('sentinel.setup'))`); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return apierr.Conflict("setup_complete", "Setup has already been completed.")
		}
		if u, err = insertUser(ctx, tx, n, hash); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Actor{UserID: u.ID, Label: u.Email, IP: ip},
			audit.Entry{Action: "setup.completed", TargetType: "user", TargetID: u.ID.String()})
	})
	return u, err
}

var errBadCredentials = apierr.New(401, "invalid_credentials", "Email or password is incorrect.")

// Login verifies credentials and opens a session. The returned token is the
// cookie value; only its hash is stored.
func (s *Service) Login(ctx context.Context, email, password, ip string) (string, *Session, error) {
	var id uuid.UUID
	hash := s.dummyHash
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash FROM users WHERE lower(email) = lower($1)`,
		strings.TrimSpace(email)).Scan(&id, &hash)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	if len(password) > MaxPasswordLength*4 {
		password = "" // cannot match; avoids hashing oversized input
	}
	ok, err := VerifyPassword(ctx, password, hash)
	if err != nil {
		return "", nil, err
	}
	if !ok || !known {
		entry := audit.Entry{Action: "user.login_failed", TargetType: "user"}
		if known {
			entry.TargetID = id.String()
		}
		if err := audit.Record(ctx, s.pool, audit.Actor{IP: ip}, entry); err != nil {
			return "", nil, err
		}
		return "", nil, errBadCredentials
	}

	token := randomHex(32)
	sess := &Session{CSRFToken: randomHex(32), ExpiresAt: time.Now().UTC().Add(s.ttl)}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1 RETURNING `+userColumns, id)
		if err != nil {
			return err
		}
		if sess.User, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[User]); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO sessions (user_id, token_hash, csrf_token, expires_at)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			id, HashToken(token), sess.CSRFToken, sess.ExpiresAt).Scan(&sess.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE id IN (
			SELECT id FROM sessions WHERE user_id = $1 ORDER BY created_at DESC OFFSET $2)`, id, maxSessionsPerUser); err != nil {
			return err
		}
		return audit.Record(ctx, tx, sess.Actor(ip), audit.Entry{Action: "user.login", TargetType: "user", TargetID: id.String()})
	})
	if err != nil {
		return "", nil, err
	}
	return token, sess, nil
}

// Authenticate resolves a cookie value to a live session.
func (s *Service) Authenticate(ctx context.Context, token string) (*Session, error) {
	if len(token) != 64 {
		return nil, apierr.Unauthorized("Sign in to continue.")
	}
	var x Session
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.csrf_token, s.expires_at, u.id, u.email, u.display_name, u.role, u.created_at, u.last_login_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, HashToken(token)).
		Scan(&x.ID, &x.CSRFToken, &x.ExpiresAt, &x.User.ID, &x.User.Email, &x.User.DisplayName, &x.User.Role,
			&x.User.CreatedAt, &x.User.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.Unauthorized("Your session has expired. Sign in again.")
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// SessionActive reports whether a session is still valid; long-lived streams
// use it to notice logout.
func (s *Service) SessionActive(ctx context.Context, id uuid.UUID) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id = $1 AND expires_at > now())`, id).Scan(&ok)
	return ok, err
}

// Logout invalidates a session server-side.
func (s *Service) Logout(ctx context.Context, sess *Session, ip string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sess.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, sess.Actor(ip), audit.Entry{Action: "user.logout", TargetType: "user", TargetID: sess.User.ID.String()})
	})
}

// UpdateProfile changes the caller's display name.
func (s *Service) UpdateProfile(ctx context.Context, id uuid.UUID, name string) (User, error) {
	name = strings.TrimSpace(name)
	if p := validateDisplayName(name); p != "" {
		return User{}, apierr.Validation(map[string]string{"display_name": p})
	}
	rows, err := s.pool.Query(ctx, `UPDATE users SET display_name = $2, updated_at = now() WHERE id = $1 RETURNING `+userColumns, id, name)
	if err != nil {
		return User{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[User])
}

// ChangePassword verifies the current password and signs out other sessions.
func (s *Service) ChangePassword(ctx context.Context, sess *Session, current, next, ip string) error {
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, sess.User.ID).Scan(&hash); err != nil {
		return err
	}
	if len(current) > MaxPasswordLength*4 {
		current = ""
	}
	ok, err := VerifyPassword(ctx, current, hash)
	if err != nil {
		return err
	}
	if !ok {
		return apierr.Validation(map[string]string{"current_password": "Current password is incorrect."})
	}
	if p := ValidatePassword(next); p != "" {
		return apierr.Validation(map[string]string{"new_password": p})
	}
	if hash, err = HashPassword(ctx, next); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, sess.User.ID, hash); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id <> $2`, sess.User.ID, sess.ID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, sess.Actor(ip), audit.Entry{Action: "user.password_changed", TargetType: "user", TargetID: sess.User.ID.String()})
	})
}

// ListUsers returns all accounts.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+` FROM users ORDER BY created_at LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[User])
}

// CreateUser adds an account on behalf of an administrator.
func (s *Service) CreateUser(ctx context.Context, n NewUser, actor audit.Actor) (User, error) {
	if err := n.validate(); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(ctx, n.Password)
	if err != nil {
		return User{}, err
	}
	var u User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if u, err = insertUser(ctx, tx, n, hash); err != nil {
			return err
		}
		return audit.Record(ctx, tx, actor, audit.Entry{
			Action: "user.created", TargetType: "user", TargetID: u.ID.String(), Details: map[string]any{"role": u.Role},
		})
	})
	return u, err
}

// DeleteUser removes an account. Self-deletion is refused, which also
// guarantees at least one administrator always remains.
func (s *Service) DeleteUser(ctx context.Context, id uuid.UUID, actor audit.Actor) error {
	if id == actor.UserID {
		return apierr.Conflict("cannot_delete_self", "You cannot delete your own account.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apierr.NotFound("User")
		}
		return audit.Record(ctx, tx, actor, audit.Entry{Action: "user.deleted", TargetType: "user", TargetID: id.String()})
	})
}

// PurgeExpired removes expired sessions.
func (s *Service) PurgeExpired(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return tag.RowsAffected(), err
}
