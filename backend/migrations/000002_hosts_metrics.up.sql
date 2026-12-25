-- Monitored hosts, their agent credentials and time-series storage.

CREATE TABLE hosts (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    display_name     TEXT        NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 100),
    -- Reported by the agent on registration; empty until it first connects.
    machine_id       TEXT CHECK (char_length(machine_id) BETWEEN 1 AND 128),
    hostname         TEXT        NOT NULL DEFAULT '',
    operating_system TEXT        NOT NULL DEFAULT '',
    platform_version TEXT        NOT NULL DEFAULT '',
    architecture     TEXT        NOT NULL DEFAULT '',
    cpu_cores        INTEGER     NOT NULL DEFAULT 0 CHECK (cpu_cores >= 0),
    agent_version    TEXT        NOT NULL DEFAULT '',
    boot_time        TIMESTAMPTZ,
    status           TEXT        NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'online', 'offline')),
    last_seen_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Removed hosts disappear at once; their points are purged in the background.
    deleted_at       TIMESTAMPTZ
);
-- Both prevent the same machine from being registered twice.
CREATE UNIQUE INDEX hosts_display_name_key ON hosts (lower(display_name)) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX hosts_machine_id_key ON hosts (machine_id) WHERE deleted_at IS NULL;

CREATE TABLE agents (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    host_id               UUID        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    token_hash            BYTEA       NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    token_prefix          TEXT        NOT NULL,
    status                TEXT        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_authenticated_at TIMESTAMPTZ,
    revoked_at            TIMESTAMPTZ,
    CHECK ((status = 'revoked') = (revoked_at IS NOT NULL))
);
-- At most one live credential per host.
CREATE UNIQUE INDEX agents_active_host_key ON agents (host_id) WHERE status = 'active';
CREATE INDEX agents_host_id_idx ON agents (host_id);

-- One row per unique (host, metric, attribute set). Points reference it by a
-- compact key, which keeps the hot table narrow. See ADR 003.
CREATE TABLE metric_series (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    host_id     UUID        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    metric_name TEXT        NOT NULL CHECK (char_length(metric_name) <= 100),
    metric_type TEXT        NOT NULL CHECK (metric_type IN ('gauge', 'counter')),
    unit        TEXT        NOT NULL,
    attributes  JSONB       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(attributes) = 'object'),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (host_id, metric_name, attributes)
);
CREATE INDEX metric_series_metric_name_idx ON metric_series (metric_name);

-- The primary key is both the idempotency guard for retried batches and the
-- index behind every range query.
CREATE TABLE metric_points (
    series_id   BIGINT           NOT NULL REFERENCES metric_series (id) ON DELETE CASCADE,
    "timestamp" TIMESTAMPTZ      NOT NULL,
    value       DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (series_id, "timestamp")
) WITH (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.05);
