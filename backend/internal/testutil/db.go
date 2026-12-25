// Package testutil provides an isolated, migrated PostgreSQL database per test.
package testutil

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

// EnvDatabaseURL names the variable holding an admin URL to a disposable server.
const EnvDatabaseURL = "SENTINEL_TEST_DATABASE_URL"

// EmptyDatabase creates a database without schema and returns its URL.
func EmptyDatabase(t testing.TB) string {
	t.Helper()
	admin := os.Getenv(EnvDatabaseURL)
	if admin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal(EnvDatabaseURL + " must be set in CI")
		}
		t.Skip(EnvDatabaseURL + " is not set; skipping database test")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	name := "sentinel_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
		_ = conn.Close(ctx)
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// Pool returns a pool on a fresh, fully migrated database.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	u := EmptyDatabase(t)
	if _, err := storage.Migrate(u, 0); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := storage.Open(context.Background(), u, 8, 10*time.Second, 10*time.Second)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
