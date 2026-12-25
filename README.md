# Sentinel Observability

**A self-hosted infrastructure monitoring and observability platform.**

Sentinel is an open-source platform for watching servers through lightweight agents and one central dashboard: CPU, memory, disk and network, live and over time, with alerts to Discord.

![Overview](docs/screenshots/dashboard.png)

<details>
<summary>More screenshots</summary>

| Host | Alerts |
|---|---|
| ![Host](docs/screenshots/host.png) | ![Alerts](docs/screenshots/alerts.png) |
| **Metrics explorer** | **Light theme** |
| ![Metrics](docs/screenshots/metrics.png) | ![Light](docs/screenshots/dashboard-light.png) |

</details>

The screenshots show a real machine, taken by the end-to-end test.

## Features

- [x] System metrics collection (CPU, memory, disk, network) on Linux and Windows
- [x] Multi-server monitoring with a separate revocable token per host
- [x] Real-time dashboard through Server-Sent Events, with polling as fallback
- [x] Historical metrics with minimum, maximum, average and rate, up to 31 days per query
- [x] Alert rules with threshold, duration and severity, evaluated in the background
- [x] Discord notifications for alerts and for hosts going offline or returning
- [x] Agent health monitoring; agents buffer about 30 minutes while the server is unreachable
- [x] Administrator and viewer roles, audit log, configurable retention

## Quick start

You need [Docker](https://docs.docker.com/get-docker/) with Compose 2.24 or later. Nothing has to be configured.

```sh
git clone https://github.com/Guccigangds/sentinel-monitor.git
cd sentinel-monitor
docker compose up --build -d --wait
docker compose logs backend        # shows the one-time setup token
```

1. Open <http://localhost:8090>, enter the setup token and create the administrator.
2. **Hosts → Add host**, and copy the token.
3. Start the agent on the machine to be monitored. This needs [Go](https://go.dev/dl/) 1.26 or later to build it once:

   ```sh
   cd agent
   go build -o sentinel-agent ./cmd/agent        # on Windows: -o sentinel-agent.exe
   export AGENT_SERVER_URL=http://localhost:8090
   export AGENT_TOKEN=snt_...
   ./sentinel-agent
   ```

   The dialog in the dashboard shows the matching commands for Linux and Windows. To run the agent as a service, see [agent/README.md](agent/README.md).
4. **Alerts → Alert rules → New rule**, and **Settings → Notifications** for a Discord webhook.

The port accepts connections from this computer only. To monitor other machines, follow the [production guide](docs/deployment/production.md).

Stop with `docker compose down`. Adding `-v` **deletes all data**.

## Architecture

```mermaid
flowchart LR
  A[Agents] -- "HTTP batches" --> N[nginx]
  B[Browser] <-- "API and live events" --> N
  N <--> S[Go backend<br/>API and background jobs]
  S <--> P[(PostgreSQL)]
  S --> D[Discord]
```

- **Agent:** collects system metrics, buffers them and sends them in batches.
- **Backend:** ingests, stores and queries metrics, evaluates alerts and delivers notifications.
- **Frontend:** the dashboard.

| Component | Technology |
|---|---|
| Frontend | Vue 3, TypeScript, Vite, Pinia, PrimeVue 4, Tailwind CSS, ECharts |
| Backend | Go, Gin, pgx |
| Agent | Go, gopsutil |
| Database | PostgreSQL 17 |
| Deployment | Docker Compose, GitHub Actions |

| Documentation | |
|---|---|
| [System overview](docs/architecture/system-overview.md) | Data flow, trust boundaries, behaviour on failures |
| [API](docs/api/openapi.yaml) | OpenAPI 3.1 |
| [Database](docs/database/schema.md) | Tables, indexes, retention, growth |
| [Decisions](docs/decisions) | Why things are as they are |
| [Production](docs/deployment/production.md) | TLS, backup, updates |
| [Performance](docs/performance.md) | Measurements and how to repeat them |
| [Dependencies](docs/dependencies.md) | Versions, licences and reasons |

## Configuration

The defaults work. To change the port, retention or log level, copy [`.env.example`](.env.example) to `.env`. The database password and encryption key are generated on first start and kept in a Docker volume. All options: [backend](backend/README.md#configuration), [agent](agent/README.md#configuration).

## Development

You need Go 1.26, Node.js 24 and Docker.

```text
agent/        monitoring agent (Go module)
backend/      API, background jobs, migrations (Go module)
frontend/     dashboard
deployments/  Dockerfiles, Compose files, nginx
docs/         documentation
scripts/      end-to-end test and benchmark
```

[backend/README.md](backend/README.md) and [frontend/README.md](frontend/README.md) explain how to run each part locally. With `make`, `make help` lists shortcuts.

### Tests

```sh
make test-db                                    # disposable PostgreSQL
(cd backend && SENTINEL_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable' go test ./...)
(cd agent && go test ./...)
(cd frontend && npm ci && npm test)
node scripts/e2e.mjs                            # the whole product, about 2 minutes
```

The end-to-end test starts a separate Compose stack, builds and runs the real agent on your computer, drives the dashboard in Edge or Chrome, loads the CPU for about 20 seconds to trigger a real alert, interrupts the backend and removes everything again.

## Limits

- One backend instance; no high availability.
- No monitoring of applications, logs or traces yet, only of hosts.
- Discord is the only notification channel.
- Agents hold their buffer in memory, so restarting an agent during an outage loses it.

## Roadmap

- [ ] Hourly rollups for faster long-range charts
- [ ] More notification channels (e-mail, generic webhook)
- [ ] Prebuilt agent packages
- [ ] Alert silencing and maintenance windows
- [ ] Application metrics (OTLP)

## License

[MIT](LICENSE)
