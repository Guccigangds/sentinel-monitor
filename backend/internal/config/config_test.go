package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const key = "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="

func load(env map[string]string) (*Config, error) {
	return Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestDefaults(t *testing.T) {
	c, err := load(map[string]string{"SENTINEL_DATABASE_URL": "postgres://x", "SENTINEL_ENCRYPTION_KEY": key})
	if err != nil {
		t.Fatal(err)
	}
	if !c.CookieSecure || c.RetentionDays != 7 || c.SessionTTL != 12*time.Hour || len(c.AllowedOrigins) != 0 {
		t.Errorf("unexpected defaults: %+v", c)
	}
}

func TestSecretsFromFiles(t *testing.T) {
	dir := t.TempDir()
	pw, kf := filepath.Join(dir, "pw"), filepath.Join(dir, "key")
	for f, v := range map[string]string{pw: "p@ss/word\n", kf: key + "\n"} {
		if err := os.WriteFile(f, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := load(map[string]string{"SENTINEL_DB_HOST": "db", "SENTINEL_DB_PASSWORD_FILE": pw, "SENTINEL_ENCRYPTION_KEY_FILE": kf})
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://sentinel:p%40ss%2Fword@db:5432/sentinel?sslmode=prefer" {
		t.Errorf("url = %s", c.DatabaseURL)
	}
}

func TestInvalidValuesAreAllReported(t *testing.T) {
	_, err := load(map[string]string{
		"SENTINEL_ENCRYPTION_KEY": "do-not-echo-me", "SENTINEL_RETENTION_DAYS": "0", "SENTINEL_LOG_LEVEL": "loud",
		"SENTINEL_ALLOWED_ORIGINS": "*", "SENTINEL_TRUSTED_PROXIES": "nginx", "SENTINEL_SETUP_TOKEN": "short", "SENTINEL_COOKIE_SECURE": "maybe",
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"database is not configured", "SENTINEL_ENCRYPTION_KEY", "RETENTION_DAYS", "LOG_LEVEL", "ALLOWED_ORIGINS", "TRUSTED_PROXIES", "SETUP_TOKEN", "COOKIE_SECURE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %s in:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "do-not-echo-me") {
		t.Error("error echoes the secret")
	}
}
