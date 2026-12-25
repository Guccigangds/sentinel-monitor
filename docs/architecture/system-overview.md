# System overview

Sentinel is a modular monolith with one database. Agents push metrics over HTTP; browsers read through the same API.

```mermaid
flowchart LR
  subgraph host["Monitored host (many)"]
    OS[Operating system] --> A[Agent]
    A --> Q[(Memory buffer)]
  end
  subgraph server["Sentinel server (Docker Compose)"]
    N[nginx<br/>dashboard files, proxy]
    subgraph B["Backend process"]
      API[HTTP API]
      J[Background jobs<br/>alerts · host status<br/>notifier · retention]
      HUB[Event hub]
    end
    P[(PostgreSQL)]
  end
  Q -- "HTTPS, bearer token" --> T[TLS proxy]
  U[Browser] -- "HTTPS, session cookie" --> T
  T --> N --> API
  API <--> P
  J <--> P
  API --> HUB
  J --> HUB
  HUB -- "Server-Sent Events" --> N
  J -- HTTPS --> D[Discord]
```

The TLS proxy is yours to provide in production; see [production.md](../deployment/production.md).

## Components

| Component | Does | Does not |
|---|---|---|
| Agent | Reads the operating system, buffers, retries | Listen on a port, run commands, store anything on disk |
| nginx | Serves the dashboard, proxies `/api`, sets browser security headers | Terminate TLS |
| HTTP API | Authenticates, validates, stores and queries | Evaluate alerts |
| Background jobs | Evaluate rules every 10 s, detect silent hosts, deliver notifications, delete old data | Depend on a browser being open |
| PostgreSQL | Holds all state, and enforces uniqueness and deduplication | Accept connections from outside the Compose network |

## Data flow

**From reading to chart.** Every 5 s the agent takes one reading and queues it as a batch. The API authenticates the token, checks that it belongs to the `host_id` in the batch, compares every sample with a closed metric catalogue, resolves series IDs from a cache, and inserts the samples in one statement. It then marks the host as seen and tells the hub that metrics changed. The hub merges such hints and sends browsers at most a few per second; each browser refetches only what it displays.

**From threshold to message.** The evaluator reads stored samples, never the live request stream, so a restart loses nothing.

```mermaid
stateDiagram-v2
  [*] --> OK
  OK --> Pending: condition holds
  Pending --> OK: condition fails, or data stops
  Pending --> Firing: held for the whole window
  OK --> Firing: window is 0
  Firing --> Resolved: healthy sample
  Firing --> Resolved: rule edited, disabled or deleted
  Resolved --> OK
```

- The window is measured on sample timestamps. A single healthy sample, or a gap longer than 2 minutes, restarts it.
- When data stops, a pending alert is dropped and a firing one stays open, because silence is not recovery. Use a rule on `sentinel.host.heartbeat_age`, or the built-in host notifications, to hear about silence itself.
- Event, state and outgoing messages are written in one transaction. The database allows one open event per rule and host.
- The notifier works through the message table with up to 8 attempts and growing delays. Delivery is *at least once*: a crash between Discord's answer and our commit can repeat a message.

## Trust boundaries

| Boundary | Protection |
|---|---|
| Agent → API | A 256-bit token per host, stored as SHA-256. It can only write to its own host. Limits on body, batch, rate, series count and timestamps. |
| Browser → API | Opaque session cookie (HttpOnly, SameSite=Strict, Secure in production), CSRF token on every change, roles checked by the server, login rate limit |
| API → PostgreSQL | Parameterised SQL only; private network |
| API → Discord | Only allowlisted HTTPS hosts, no redirects, timeouts. The URL is encrypted at rest with AES-256-GCM and never returned or logged. |
| Host and metric names → browser | Treated as untrusted: length-limited, and rendered as text by Vue and in chart tooltips |

## When things fail

| Failure | Behaviour |
|---|---|
| Server or network down | Agents keep about 30 minutes in memory and send it later in order. Samples keep their original time. |
| Same batch sent twice | Ignored through the primary key on series and time |
| PostgreSQL down | `/health/ready` turns 503, requests answer 503, agents buffer, jobs retry at their next run |
| Overload | At most 64 batches are processed at once; more get 503 with `Retry-After` |
| Backend restart | Shutdown finishes current requests. Hosts are not declared offline until they have had time to reconnect. |
| Event stream down | The dashboard polls every 15 s and reconnects by itself |
| Discord down | Messages wait in the database; the last error is shown in Settings |
| A job panics | It is logged and the job runs again at its next turn |

## Limits of this design

One backend instance: the event hub, series cache and rate limits live in its memory. One database without rollups: long ranges over many series read every sample ([measurements](../performance.md)). Scaling further is discussed in [schema.md](../database/schema.md#growing-beyond-one-table).
