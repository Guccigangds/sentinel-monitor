# Dependencies

Direct dependencies only. Exact versions, including indirect ones, are fixed in `go.sum` and `package-lock.json`.

## Backend

| Module | Version | Licence | Why |
|---|---|---|---|
| gin-gonic/gin | 1.12.0 | MIT | HTTP routing |
| jackc/pgx | 5.13.0 | MIT | PostgreSQL driver and pool |
| golang-migrate/migrate | 4.20.1 | MIT | Versioned migrations with locking |
| google/uuid | 1.6.0 | BSD-3-Clause | Identifiers |
| golang.org/x/crypto | 0.62.0 | BSD-3-Clause | Argon2id |
| golang.org/x/time | 0.16.0 | BSD-3-Clause | Token-bucket rate limits |

## Agent

| Module | Version | Licence | Why |
|---|---|---|---|
| shirou/gopsutil | 4.26.11 | BSD-3-Clause | Readings on Linux and Windows |
| go.yaml.in/yaml | 3.0.6 | MIT, Apache-2.0 | Optional configuration file |

## Frontend

| Package | Version | Licence | Why |
|---|---|---|---|
| vue, vue-router, pinia | 3.5.48, 5.7.7, 4.1.1 | MIT | Framework, routing, state |
| primevue, @primeuix/themes, primeicons | 4.5.5, 2.0.3, 7.0.0 | MIT | Accessible components; pinned, see [ADR 008](decisions/008-primevue-4.md) |
| echarts, vue-echarts | 6.1.0, 8.4.0 | Apache-2.0, MIT | Charts, loaded on demand |
| tailwindcss | 4.3.5 | MIT | Styles, build time only |

Build and test only: Vite, TypeScript 6.0, Vitest, Vue Test Utils, jsdom, ESLint, Prettier, playwright-core.

## Images

`postgres:17-alpine`, `nginxinc/nginx-unprivileged:1.31.7-alpine`, `alpine:3.24`, `gcr.io/distroless/static-debian12:nonroot`; for building, `golang:1.26.12-alpine` and `node:24-alpine`.
