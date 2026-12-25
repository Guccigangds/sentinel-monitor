# Sentinel backend

A modular monolith in Go: HTTP API (Gin), PostgreSQL access (pgx, plain SQL), and background jobs for alert evaluation, host status, notifications and retention.

| Package | Responsibility |
|---|---|
| `cmd/server` | Commands: serve (default), `migrate up`, `migrate down N`, `healthcheck`, `version` |
| `cmd/loadgen` | Simulated agents and dashboards for `scripts/bench.mjs` |
| `internal/api` | Routes, middleware (authentication, CSRF, limits, logging), handlers |
| `internal/auth` | Users, Argon2id passwords, sessions |
| `internal/host` | Hosts and agent credentials |
| `internal/metrics` | Metric catalogue, ingestion, queries, retention |
| `internal/alert` | Rules, state machine, events |
| `internal/notification` | Encrypted channels, outbox, Discord |
| `internal/events` | Server-Sent Events hub |
| `internal/service` | Wires everything together and runs the background jobs |
| `migrations` | SQL migrations, embedded in the binary |

## Run locally

```sh
docker run -d --name sentinel-dev-pg -e POSTGRES_PASSWORD=dev -p 127.0.0.1:55433:5432 postgres:17-alpine
export SENTINEL_DATABASE_URL='postgres://postgres:dev@127.0.0.1:55433/postgres?sslmode=disable'
export SENTINEL_ENCRYPTION_KEY="$(openssl rand -base64 32)"   # keep it: channels are encrypted with it
export SENTINEL_COOKIE_SECURE=false SENTINEL_LISTEN_ADDR=:18080
go run ./cmd/server
```

Migrations run at startup (`SENTINEL_AUTO_MIGRATE=false` disables this). On a new database the log prints a one-time setup token.

## Test

```sh
make -C .. test-db        # disposable PostgreSQL on 127.0.0.1:55432
SENTINEL_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable' go test ./...
```

Each test creates its own database. Without the variable, database tests are skipped, except in CI, where that is an error. Add `-race` where a C compiler is available.

## Configuration

All settings are environment variables. `DB_PASSWORD`, `DATABASE_URL`, `ENCRYPTION_KEY` and `SETUP_TOKEN` can also be read from a file by appending `_FILE`.

| `SENTINEL_…` | Default | Meaning |
|---|---|---|
| `DATABASE_URL` | | Full connection URL, or use `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_NAME`, `DB_PASSWORD`, `DB_SSLMODE` |
| `ENCRYPTION_KEY` | required | 32 bytes, base64. Protects webhook URLs. |
| `LISTEN_ADDR` | `:8080` | |
| `SETUP_TOKEN` | random | At least 16 characters; printed to the log when generated |
| `COOKIE_SECURE` | `true` | Set to `false` only for plain HTTP on a trusted machine |
| `SESSION_TTL` | `12h` | Absolute session lifetime |
| `ALLOWED_ORIGINS` | | Other origins allowed to use the API (normally none) |
| `TRUSTED_PROXIES` | | Networks whose `X-Forwarded-For` is believed |
| `LOG_LEVEL`, `LOG_FORMAT` | `info`, `json` | |
| `DB_MAX_CONNS` | `20` | |
| `QUERY_TIMEOUT`, `SHUTDOWN_TIMEOUT` | `10s`, `15s` | |
| `AUTO_MIGRATE` | `true` | |
| `API_RATE`, `API_BURST` | `50`, `150` | Requests per second and burst, per address |
| `LOGIN_RATE_PER_MINUTE` | `10` | Per address |
| `AGENT_RATE`, `AGENT_BURST` | `10`, `60` | Per agent |
| `MAX_BODY_BYTES`, `MAX_BATCH_SIZE` | 1 MiB, `1000` | Per ingestion request |
| `MAX_SERIES_PER_HOST` | `1000` | Cardinality limit |
| `MAX_SAMPLE_AGE`, `MAX_FUTURE_SKEW` | `1h`, `2m` | Accepted sample timestamps |
| `MAX_CONCURRENT_INGEST` | `64` | Beyond it: 503 with `Retry-After` |
| `HOST_OFFLINE_AFTER` | `45s` | |
| `RETENTION_DAYS`, `CLEANUP_INTERVAL` | `7`, `15m` | Initial retention; later changed in Settings |
| `ALERT_INTERVAL`, `ALERT_STALE_AFTER` | `10s`, `2m` | |
| `MAX_SSE_CLIENTS` | `100` | |
| `DISCORD_HOSTS` | Discord's | Hosts allowed in webhook URLs |
| `WEBHOOK_INSECURE_HOSTS` | | `host:port` allowed over plain HTTP. Tests only. |
