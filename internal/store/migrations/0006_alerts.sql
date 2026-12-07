-- 0006_alerts: rule engine, incidents, notifications and maintenance windows.
--
-- Rules are evaluated against the latest raw sample. rule_state stores the
-- pending/firing state machine so `for:` windows survive restarts. Incidents
-- keep an immutable timeline; notification_log deduplicates delivery per
-- incident, channel and event so retries and restarts cannot double-send.

CREATE TABLE IF NOT EXISTS alert_rules (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE,
    metric           TEXT NOT NULL,
    operator         TEXT NOT NULL,
    threshold        REAL NOT NULL,
    for_seconds      INTEGER NOT NULL DEFAULT 0,
    severity         TEXT NOT NULL DEFAULT 'warning',
    scope            TEXT NOT NULL DEFAULT 'global',
    node_id          TEXT REFERENCES nodes(id) ON DELETE CASCADE,
    labels_json      TEXT NOT NULL DEFAULT '{}',
    hysteresis       REAL NOT NULL DEFAULT 0,
    cooldown_seconds INTEGER NOT NULL DEFAULT 300,
    enabled          INTEGER NOT NULL DEFAULT 1,
    builtin          INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS rule_state (
    rule_id          TEXT NOT NULL REFERENCES alert_rules(id) ON DELETE CASCADE,
    node_id          TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    status           TEXT NOT NULL DEFAULT 'ok',
    pending_since    INTEGER NOT NULL DEFAULT 0,
    firing_since     INTEGER NOT NULL DEFAULT 0,
    last_value       REAL NOT NULL DEFAULT 0,
    last_eval_at     INTEGER NOT NULL DEFAULT 0,
    last_resolved_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (rule_id, node_id)
);

CREATE TABLE IF NOT EXISTS incidents (
    id              TEXT PRIMARY KEY,
    rule_id         TEXT NOT NULL REFERENCES alert_rules(id) ON DELETE CASCADE,
    node_id         TEXT REFERENCES nodes(id) ON DELETE CASCADE,
    severity        TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'open',
    title           TEXT NOT NULL,
    summary         TEXT NOT NULL DEFAULT '',
    value           REAL NOT NULL DEFAULT 0,
    snapshot_json   TEXT NOT NULL DEFAULT '{}',
    started_at      INTEGER NOT NULL,
    acknowledged_at INTEGER,
    acknowledged_by TEXT NOT NULL DEFAULT '',
    resolved_at     INTEGER,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_incidents_active
    ON incidents(rule_id, node_id) WHERE status != 'resolved';
CREATE INDEX IF NOT EXISTS idx_incidents_status ON incidents(status, started_at DESC);

CREATE TABLE IF NOT EXISTS incident_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id TEXT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    actor       TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_incident_events ON incident_events(incident_id, id);

CREATE TABLE IF NOT EXISTS notification_channels (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    kind        TEXT NOT NULL,
    config_json TEXT NOT NULL DEFAULT '{}',
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS notification_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    incident_id TEXT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    channel_id  TEXT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    event       TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending',
    attempts    INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE(incident_id, channel_id, event)
);

CREATE TABLE IF NOT EXISTS maintenance_windows (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    starts_at   INTEGER NOT NULL,
    ends_at     INTEGER NOT NULL,
    scope       TEXT NOT NULL DEFAULT 'global',
    node_id     TEXT REFERENCES nodes(id) ON DELETE CASCADE,
    labels_json TEXT NOT NULL DEFAULT '{}',
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maintenance_window ON maintenance_windows(starts_at, ends_at);

CREATE TABLE IF NOT EXISTS node_processes (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    pid          INTEGER NOT NULL,
    name         TEXT NOT NULL,
    cpu_pct      REAL NOT NULL DEFAULT 0,
    mem_bytes    INTEGER NOT NULL DEFAULT 0,
    rank         INTEGER NOT NULL DEFAULT 0,
    collected_at INTEGER NOT NULL,
    PRIMARY KEY (node_id, pid)
);

-- Offline detection is always available; operators can disable it but not
-- delete it. Its value is computed from the node's presence state, not from
-- the samples table.
INSERT OR IGNORE INTO alert_rules(
    id, name, metric, operator, threshold, for_seconds, severity, scope,
    labels_json, hysteresis, cooldown_seconds, enabled, builtin, created_at, updated_at
) VALUES(
    'rule_builtin_node_offline', 'Node offline', 'node_offline', '>', 0, 0,
    'critical', 'global', '{}', 0, 300, 1, 1, strftime('%s','now'), strftime('%s','now')
);
