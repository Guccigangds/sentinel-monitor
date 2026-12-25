// Package config loads and validates server configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the complete, validated server configuration.
type Config struct {
	ListenAddr      string
	LogLevel        slog.Level
	LogFormat       string
	DatabaseURL     string
	DBMaxConns      int
	QueryTimeout    time.Duration
	ShutdownTimeout time.Duration
	AutoMigrate     bool

	EncryptionKey  []byte
	SetupToken     string
	CookieSecure   bool
	SessionTTL     time.Duration
	AllowedOrigins []string
	TrustedProxies []string

	APIRatePerSecond   float64
	APIRateBurst       int
	LoginRatePerMinute float64
	AgentRatePerSecond float64
	AgentRateBurst     int

	MaxBodyBytes     int64
	MaxBatchSize     int
	MaxSeriesPerHost int
	MaxSampleAge     time.Duration
	MaxFutureSkew    time.Duration
	MaxIngestWorkers int

	HostOfflineAfter  time.Duration
	RetentionDays     int
	CleanupInterval   time.Duration
	AlertEvalInterval time.Duration
	AlertStaleAfter   time.Duration
	MaxSSEClients     int
	WebhookHosts      []string
	WebhookInsecure   []string
}

type loader struct {
	lookup func(string) (string, bool)
	errs   []error
}

func (l *loader) str(key, def string) string {
	if v, ok := l.lookup(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

// secret reads KEY, or the file named by KEY_FILE.
func (l *loader) secret(key string) string {
	if v := l.str(key, ""); v != "" {
		return v
	}
	path := l.str(key+"_FILE", "")
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path) // #nosec G304 -- operator-supplied path
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s_FILE: %w", key, err))
		return ""
	}
	return strings.TrimSpace(string(b))
}

func parse[T any](l *loader, key string, def T, conv func(string) (T, error), valid func(T) bool, want string) T {
	raw := l.str(key, "")
	if raw == "" {
		return def
	}
	v, err := conv(raw)
	if err != nil || !valid(v) {
		l.errs = append(l.errs, fmt.Errorf("%s=%q is invalid: want %s", key, raw, want))
		return def
	}
	return v
}

func (l *loader) dur(key string, def, lo, hi time.Duration) time.Duration {
	return parse(l, key, def, time.ParseDuration,
		func(d time.Duration) bool { return d >= lo && d <= hi }, fmt.Sprintf("a duration from %s to %s", lo, hi))
}

func (l *loader) int(key string, def, lo, hi int) int {
	return parse(l, key, def, strconv.Atoi,
		func(n int) bool { return n >= lo && n <= hi }, fmt.Sprintf("an integer from %d to %d", lo, hi))
}

func (l *loader) float(key string, def float64) float64 {
	return parse(l, key, def, func(s string) (float64, error) { return strconv.ParseFloat(s, 64) },
		func(f float64) bool { return f > 0 && f <= 1e6 }, "a number above 0")
}

func (l *loader) bool(key string, def bool) bool {
	return parse(l, key, def, strconv.ParseBool, func(bool) bool { return true }, "true or false")
}

func (l *loader) list(key, def string) []string {
	var out []string
	for p := range strings.SplitSeq(l.str(key, def), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Load reads configuration through lookup (normally os.LookupEnv) and reports
// every problem at once.
func Load(lookup func(string) (string, bool)) (*Config, error) {
	l := &loader{lookup: lookup}
	c := &Config{
		ListenAddr:      l.str("SENTINEL_LISTEN_ADDR", ":8080"),
		LogFormat:       l.str("SENTINEL_LOG_FORMAT", "json"),
		DBMaxConns:      l.int("SENTINEL_DB_MAX_CONNS", 20, 4, 500),
		QueryTimeout:    l.dur("SENTINEL_QUERY_TIMEOUT", 10*time.Second, time.Second, 2*time.Minute),
		ShutdownTimeout: l.dur("SENTINEL_SHUTDOWN_TIMEOUT", 15*time.Second, time.Second, 2*time.Minute),
		AutoMigrate:     l.bool("SENTINEL_AUTO_MIGRATE", true),

		SetupToken:     l.secret("SENTINEL_SETUP_TOKEN"),
		CookieSecure:   l.bool("SENTINEL_COOKIE_SECURE", true),
		SessionTTL:     l.dur("SENTINEL_SESSION_TTL", 12*time.Hour, 5*time.Minute, 7*24*time.Hour),
		AllowedOrigins: l.list("SENTINEL_ALLOWED_ORIGINS", ""),
		TrustedProxies: l.list("SENTINEL_TRUSTED_PROXIES", ""),

		APIRatePerSecond:   l.float("SENTINEL_API_RATE", 50),
		APIRateBurst:       l.int("SENTINEL_API_BURST", 150, 1, 100000),
		LoginRatePerMinute: l.float("SENTINEL_LOGIN_RATE_PER_MINUTE", 10),
		AgentRatePerSecond: l.float("SENTINEL_AGENT_RATE", 10),
		AgentRateBurst:     l.int("SENTINEL_AGENT_BURST", 60, 1, 100000),

		MaxBodyBytes:     int64(l.int("SENTINEL_MAX_BODY_BYTES", 1<<20, 1<<10, 64<<20)),
		MaxBatchSize:     l.int("SENTINEL_MAX_BATCH_SIZE", 1000, 1, 10000),
		MaxSeriesPerHost: l.int("SENTINEL_MAX_SERIES_PER_HOST", 1000, 10, 100000),
		MaxSampleAge:     l.dur("SENTINEL_MAX_SAMPLE_AGE", time.Hour, time.Minute, 24*time.Hour),
		MaxFutureSkew:    l.dur("SENTINEL_MAX_FUTURE_SKEW", 2*time.Minute, 0, time.Hour),
		MaxIngestWorkers: l.int("SENTINEL_MAX_CONCURRENT_INGEST", 64, 1, 10000),

		HostOfflineAfter:  l.dur("SENTINEL_HOST_OFFLINE_AFTER", 45*time.Second, 5*time.Second, 24*time.Hour),
		RetentionDays:     l.int("SENTINEL_RETENTION_DAYS", 7, 1, 365),
		CleanupInterval:   l.dur("SENTINEL_CLEANUP_INTERVAL", 15*time.Minute, time.Second, 24*time.Hour),
		AlertEvalInterval: l.dur("SENTINEL_ALERT_INTERVAL", 10*time.Second, time.Second, 5*time.Minute),
		AlertStaleAfter:   l.dur("SENTINEL_ALERT_STALE_AFTER", 2*time.Minute, 5*time.Second, time.Hour),
		MaxSSEClients:     l.int("SENTINEL_MAX_SSE_CLIENTS", 100, 1, 10000),
		WebhookHosts:      l.list("SENTINEL_DISCORD_HOSTS", "discord.com,discordapp.com,ptb.discord.com,canary.discord.com"),
		WebhookInsecure:   l.list("SENTINEL_WEBHOOK_INSECURE_HOSTS", ""),
	}

	if err := c.LogLevel.UnmarshalText([]byte(l.str("SENTINEL_LOG_LEVEL", "info"))); err != nil {
		l.errs = append(l.errs, errors.New("SENTINEL_LOG_LEVEL must be debug, info, warn or error"))
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		l.errs = append(l.errs, errors.New("SENTINEL_LOG_FORMAT must be json or text"))
	}
	c.DatabaseURL = l.databaseURL()
	c.EncryptionKey = l.encryptionKey()
	if c.SetupToken != "" && len(c.SetupToken) < 16 {
		l.errs = append(l.errs, errors.New("SENTINEL_SETUP_TOKEN must be at least 16 characters"))
	}
	for _, o := range c.AllowedOrigins {
		if u, err := url.Parse(o); err != nil || u.Host == "" || u.Path != "" || (u.Scheme != "http" && u.Scheme != "https") {
			l.errs = append(l.errs, fmt.Errorf("SENTINEL_ALLOWED_ORIGINS: %q is not an origin such as https://monitor.example.com", o))
		}
	}
	for _, p := range c.TrustedProxies {
		if _, err := netip.ParsePrefix(p); err != nil {
			if _, err := netip.ParseAddr(p); err != nil {
				l.errs = append(l.errs, fmt.Errorf("SENTINEL_TRUSTED_PROXIES: %q is not an IP or CIDR", p))
			}
		}
	}
	if err := errors.Join(l.errs...); err != nil {
		return nil, err
	}
	return c, nil
}

// databaseURL accepts a full URL or discrete parts, so a password can come
// from a mounted secret file.
func (l *loader) databaseURL() string {
	if u := l.secret("SENTINEL_DATABASE_URL"); u != "" {
		return u
	}
	host, password := l.str("SENTINEL_DB_HOST", ""), l.secret("SENTINEL_DB_PASSWORD")
	if host == "" || password == "" {
		l.errs = append(l.errs, errors.New("database is not configured: set SENTINEL_DATABASE_URL, or SENTINEL_DB_HOST and SENTINEL_DB_PASSWORD (or SENTINEL_DB_PASSWORD_FILE)"))
		return ""
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(l.str("SENTINEL_DB_USER", "sentinel"), password),
		Host:     host + ":" + l.str("SENTINEL_DB_PORT", "5432"),
		Path:     "/" + l.str("SENTINEL_DB_NAME", "sentinel"),
		RawQuery: url.Values{"sslmode": {l.str("SENTINEL_DB_SSLMODE", "prefer")}}.Encode(),
	}
	return u.String()
}

func (l *loader) encryptionKey() []byte {
	raw := l.secret("SENTINEL_ENCRYPTION_KEY")
	if raw == "" {
		l.errs = append(l.errs, errors.New("SENTINEL_ENCRYPTION_KEY (or SENTINEL_ENCRYPTION_KEY_FILE) is required: generate one with `openssl rand -base64 32`"))
		return nil
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		// The value itself is never echoed.
		l.errs = append(l.errs, errors.New("SENTINEL_ENCRYPTION_KEY must be 32 bytes encoded as base64"))
		return nil
	}
	return key
}
