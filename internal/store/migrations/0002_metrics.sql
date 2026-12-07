-- 0002_metrics: time-series samples and health checks.

CREATE TABLE IF NOT EXISTS samples (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts           INTEGER NOT NULL, -- unix seconds
    cpu_pct      REAL NOT NULL,
    load1        REAL NOT NULL DEFAULT 0,
    load5        REAL NOT NULL DEFAULT 0,
    load15       REAL NOT NULL DEFAULT 0,
    mem_total    INTEGER NOT NULL DEFAULT 0,
    mem_used     INTEGER NOT NULL DEFAULT 0,
    mem_available INTEGER NOT NULL DEFAULT 0,
    swap_total   INTEGER NOT NULL DEFAULT 0,
    swap_used    INTEGER NOT NULL DEFAULT 0,
    uptime_secs  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, ts)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_samples_ts ON samples(ts);

CREATE TABLE IF NOT EXISTS disk_samples (
    node_id   TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts        INTEGER NOT NULL,
    mount     TEXT NOT NULL,
    device    TEXT NOT NULL DEFAULT '',
    fs_type   TEXT NOT NULL DEFAULT '',
    total     INTEGER NOT NULL DEFAULT 0,
    used      INTEGER NOT NULL DEFAULT 0,
    free      INTEGER NOT NULL DEFAULT 0,
    used_pct  REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, ts, mount)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS net_samples (
    node_id    TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    iface      TEXT NOT NULL,
    rx_bytes   INTEGER NOT NULL DEFAULT 0,
    tx_bytes   INTEGER NOT NULL DEFAULT 0,
    rx_packets INTEGER NOT NULL DEFAULT 0,
    tx_packets INTEGER NOT NULL DEFAULT 0,
    rx_errors  INTEGER NOT NULL DEFAULT 0,
    tx_errors  INTEGER NOT NULL DEFAULT 0,
    rx_drops   INTEGER NOT NULL DEFAULT 0,
    tx_drops   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, ts, iface)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS checks (
    id         TEXT PRIMARY KEY,
    node_id    TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL, -- systemd, tcp, http
    target     TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    config_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_checks_node ON checks(node_id);

CREATE TABLE IF NOT EXISTS check_results (
    check_id  TEXT NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    ts        INTEGER NOT NULL,
    ok        INTEGER NOT NULL,
    latency_ms INTEGER NOT NULL DEFAULT 0,
    message   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (check_id, ts)
) WITHOUT ROWID;
