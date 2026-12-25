-- Alert rules, evaluation state, events and the notification outbox.

CREATE TABLE alert_rules (
    id                        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                      TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    description               TEXT        NOT NULL DEFAULT '' CHECK (char_length(description) <= 1000),
    metric_name               TEXT        NOT NULL,
    condition_operator        TEXT        NOT NULL CHECK (condition_operator IN ('gt', 'gte', 'lt', 'lte', 'eq')),
    threshold                 DOUBLE PRECISION NOT NULL,
    evaluation_window_seconds INTEGER     NOT NULL CHECK (evaluation_window_seconds BETWEEN 0 AND 3600),
    severity                  TEXT        NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
    enabled                   BOOLEAN     NOT NULL DEFAULT TRUE,
    -- NULL applies the rule to every host.
    host_id                   UUID REFERENCES hosts (id) ON DELETE CASCADE,
    created_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX alert_rules_name_key ON alert_rules (lower(name));

-- Live state per rule and host. Absence of a row means OK.
CREATE TABLE alert_states (
    alert_rule_id     UUID        NOT NULL REFERENCES alert_rules (id) ON DELETE CASCADE,
    host_id           UUID        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    state             TEXT        NOT NULL CHECK (state IN ('pending', 'firing')),
    since             TIMESTAMPTZ NOT NULL,
    observed_value    DOUBLE PRECISION NOT NULL,
    last_evaluated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (alert_rule_id, host_id)
);

CREATE TABLE alert_events (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    alert_rule_id      UUID REFERENCES alert_rules (id) ON DELETE SET NULL,
    host_id            UUID        NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    -- Snapshot of the rule, so history stays truthful after edits or deletion.
    rule_name          TEXT        NOT NULL,
    metric_name        TEXT        NOT NULL,
    condition_operator TEXT        NOT NULL,
    severity           TEXT        NOT NULL,
    attributes         JSONB       NOT NULL DEFAULT '{}',
    status             TEXT        NOT NULL CHECK (status IN ('firing', 'resolved')),
    observed_value     DOUBLE PRECISION NOT NULL,
    threshold_value    DOUBLE PRECISION NOT NULL,
    started_at         TIMESTAMPTZ NOT NULL,
    resolved_at        TIMESTAMPTZ,
    resolution_reason  TEXT        NOT NULL DEFAULT ''
                       CHECK (resolution_reason IN ('', 'recovered', 'rule_changed', 'rule_disabled', 'rule_deleted')),
    last_evaluated_at  TIMESTAMPTZ NOT NULL,
    acknowledged_at    TIMESTAMPTZ,
    acknowledged_by    UUID REFERENCES users (id) ON DELETE SET NULL,
    CHECK ((status = 'resolved') = (resolved_at IS NOT NULL))
);
-- Deduplication enforced by the database: one open event per rule and host.
CREATE UNIQUE INDEX alert_events_open_key ON alert_events (alert_rule_id, host_id) WHERE status = 'firing';
CREATE INDEX alert_events_status_started_idx ON alert_events (status, started_at DESC);
CREATE INDEX alert_events_host_started_idx ON alert_events (host_id, started_at DESC);

CREATE TABLE notification_channels (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name               TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    type               TEXT        NOT NULL CHECK (type IN ('discord')),
    -- AES-256-GCM ciphertext of the channel's secret configuration.
    configuration      BYTEA       NOT NULL,
    notify_host_status BOOLEAN     NOT NULL DEFAULT TRUE,
    enabled            BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX notification_channels_name_key ON notification_channels (lower(name));

-- Transactional outbox: rows are written in the same transaction as the state
-- change they announce, then delivered with retries.
CREATE TABLE notification_deliveries (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    channel_id      UUID        NOT NULL REFERENCES notification_channels (id) ON DELETE CASCADE,
    dedupe_key      TEXT        NOT NULL,
    payload         JSONB       NOT NULL,
    status          TEXT        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed')),
    attempts        INTEGER     NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at         TIMESTAMPTZ,
    UNIQUE (channel_id, dedupe_key)
);
CREATE INDEX notification_deliveries_due_idx ON notification_deliveries (next_attempt_at) WHERE status = 'pending';
