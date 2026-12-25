# 004: Agents push batches over HTTP

**Status:** accepted

**Context.** Monitored hosts are often behind NAT or firewalls. Data should survive short outages.

**Decision.** Each collection cycle is one JSON `POST`. Batches wait in a bounded memory queue and are retried with exponential backoff and jitter. The server deduplicates by series and time.

**Alternatives.** Pull, as in Prometheus, needs an open port on every host. gRPC or OTLP would add dependencies and tooling for little gain at about 50 samples per 5 s; metric names follow OpenTelemetry conventions where possible, to keep a later OTLP endpoint simple. A message broker would be a further system to run.

**Consequences.** Ordinary proxies and TLS setups work. JSON is larger than a binary format. Long outages lose the oldest data once the queue is full.
