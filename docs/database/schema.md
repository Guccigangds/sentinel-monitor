# Database schema

PostgreSQL 17. Migrations are in `backend/migrations`, embedded in the server and applied at startup under a lock; each has a down script.

```mermaid
erDiagram
  users ||--o{ sessions : has
  users |o--o{ audit_logs : "acted in"
  users |o--o{ alert_events : acknowledged
  hosts ||--o{ agents : "credentials of"
  hosts ||--o{ metric_series : has
  metric_series ||--o{ metric_points : contains
  hosts |o--o{ alert_rules : "limits scope of"
  alert_rules ||--o{ alert_states : "live state"
  hosts ||--o{ alert_states : ""
  alert_rules |o--o{ alert_events : produced
  hosts ||--o{ alert_events : ""
  notification_channels ||--o{ notification_deliveries : queues
  metric_series { bigint id PK
    uuid host_id FK
    text metric_name
    text metric_type
    text unit
    jsonb attributes }
  metric_points { bigint series_id PK, FK
    timestamptz timestamp PK
    float8 value }
```

| Table | Purpose |
|---|---|
| `users`, `sessions` | Accounts with Argon2id hashes; sessions stored as hashes of their tokens |
| `audit_logs` | Who did what from where. Never contains secrets. |
| `settings` | Values changed at runtime, currently retention |
| `hosts` | Identity and status. `deleted_at` hides a host at once while its samples are purged in the background. |
| `agents` | Hashed credentials, at most one active per host |
| `metric_series` | One row per host, metric and attribute set |
| `metric_points` | The samples: 8 + 8 + 8 bytes of data per row |
| `alert_rules`, `alert_states`, `alert_events` | Definition, current pending or firing state, and history. Events copy the rule's name and threshold, so history stays true after edits. |
| `notification_channels`, `notification_deliveries` | Encrypted destinations and the outgoing message queue |

## Why these indexes

| Index | Serves |
|---|---|
| `metric_points (series_id, timestamp)`, primary key | Range queries, latest value, and duplicate detection. It is the only index on this table, since every further one would slow each insert. |
| `metric_series (host_id, metric_name, attributes)`, unique | Finding or creating a series on ingestion; "all series of a host" |
| `metric_series (metric_name)` | Queries across hosts |
| `alert_events (alert_rule_id, host_id) WHERE firing`, unique | Deduplication guaranteed by the database |
| `alert_events (status, started_at)`, `(host_id, started_at)` | Alert lists and host pages |
| `notification_deliveries (next_attempt_at) WHERE pending` | The notifier's search for due messages; stays small |
| `hosts (lower(display_name))`, `(machine_id)`, unique among existing hosts | No machine registered twice |
| `sessions (expires_at)`, `audit_logs (occurred_at)` | Expiry and listing |

## Retention

Samples are kept for 7 days by default (Settings → Retention, 1 to 365). A job deletes old samples series by series in small batches with pauses, using the primary key. PostgreSQL reuses the space for new samples; the files do not shrink. Autovacuum on `metric_points` is set to start at 5 % changed rows.

Storage: see the measured bytes per sample in [performance.md](../performance.md). As a rule of thumb, a host with 50 series reporting every 5 s writes 864,000 samples per day.

## Query rules

At most 31 days, 1500 buckets and 200 output series per query, with a 10 s timeout. Gauges are averaged per series and bucket first, then combined, so a host that reports more often does not weigh more. Counters can only be read as a rate; a falling counter counts as a restart, and gaps over 5 minutes are skipped.

## Growing beyond one table

The current table suits tens of hosts. In order of effort:

1. **Longer interval or no per-core CPU** (`AGENT_COLLECTION_INTERVAL`, `AGENT_PER_CORE_CPU=false`).
2. **Hourly rollups** (min, max, sum, count per series) for ranges beyond a day, and shorter raw retention.
3. **Daily partitions** of `metric_points`, so that retention drops a partition instead of deleting rows. The foreign key and primary key already fit: `timestamp` is part of the key.
4. **TimescaleDB**: `metric_points` can become a hypertable as it is, adding compression and continuous aggregates. Only the SQL in `internal/metrics` would change.
