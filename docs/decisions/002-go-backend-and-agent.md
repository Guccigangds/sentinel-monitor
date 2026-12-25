# 002: Go for the backend and the agent

**Status:** accepted

**Context.** The agent must run unattended on many kinds of machines with little overhead. The backend handles many small concurrent requests and several background jobs.

**Decision.** Go for both; Gin for HTTP, pgx with plain SQL for the database, gopsutil for operating system readings.

**Alternatives.** Rust would use less memory but slow development down. Node or Python would need a runtime on every host. An ORM was rejected because the important queries are window functions and batched upserts, which it would obscure.

**Consequences.** The agent is one static file. SQL is visible and can be explained, but is checked only by tests, which therefore run against a real PostgreSQL.
