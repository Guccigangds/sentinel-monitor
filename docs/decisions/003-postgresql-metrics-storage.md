# 003: Metrics in PostgreSQL, as series and points

**Status:** accepted

**Context.** Alerts, hosts and users need a relational database. Metrics are many, small and append-only. Operating a second database costs self-hosters more than it gives them at tens of hosts.

**Decision.** Plain PostgreSQL. Names and attributes are stored once in `metric_series`; samples go into the narrow `metric_points (series_id, timestamp, value)` with that pair as primary key.

**Alternatives.** One wide table repeating name and JSON attributes per sample: simpler, but several times larger, with larger indexes. TimescaleDB: better compression, but an extension under a different licence that managed databases often lack; it remains a possible later step. Prometheus or InfluxDB: a second system to secure and back up.

**Consequences.** Repeated batches are harmless thanks to the key. The number of series must be limited, which the closed catalogue and a cap per host do. Long ranges over many series read many rows until rollups exist.
