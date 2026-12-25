package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/testutil"
)

func tableCount(t *testing.T, url string) (n int) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name <> 'schema_migrations'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrationsApplyRollBackAndReapply(t *testing.T) {
	url := testutil.EmptyDatabase(t)
	v, err := storage.Migrate(url, 0)
	if err != nil || v != 3 {
		t.Fatalf("up: version %d, err %v", v, err)
	}
	if n := tableCount(t, url); n != 13 {
		t.Errorf("tables after up = %d, want 13", n)
	}
	if v, err = storage.Migrate(url, 0); err != nil || v != 3 {
		t.Errorf("second up must be a no-op: version %d, err %v", v, err)
	}
	if v, err = storage.Migrate(url, -3); err != nil || v != 0 {
		t.Fatalf("down: version %d, err %v", v, err)
	}
	if n := tableCount(t, url); n != 0 {
		t.Errorf("tables after down = %d, want 0", n)
	}
	if v, err = storage.Migrate(url, 0); err != nil || v != 3 {
		t.Errorf("re-up: version %d, err %v", v, err)
	}
}

func TestOpenDoesNotLeakPassword(t *testing.T) {
	_, err := storage.Open(context.Background(), "postgres://u:sup3rsecret@127.0.0.1:1/x?sslmode=disable", 4, time.Second, 0)
	if err == nil || strings.Contains(err.Error(), "sup3rsecret") {
		t.Errorf("err = %v", err)
	}
}

func TestStatementTimeoutIsEnforced(t *testing.T) {
	pool, err := storage.Open(context.Background(), testutil.EmptyDatabase(t), 4, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	start := time.Now()
	if _, err := pool.Exec(context.Background(), `SELECT pg_sleep(20)`); err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("query was not cancelled: err=%v after %s", err, time.Since(start))
	}
}
