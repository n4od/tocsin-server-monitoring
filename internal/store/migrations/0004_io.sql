-- 0004_io: per-sample I/O rates and their rollups.
--
-- Rates are computed by the agent from cumulative counters, so they are
-- independent of the sampling interval and can be averaged by the rollup job.
-- The cumulative counters stay in net_samples for diagnostics.

ALTER TABLE net_samples ADD COLUMN rx_bps REAL NOT NULL DEFAULT 0;
ALTER TABLE net_samples ADD COLUMN tx_bps REAL NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS disk_io_samples (
    node_id    TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    device     TEXT NOT NULL,
    read_bytes INTEGER NOT NULL DEFAULT 0,
    write_bytes INTEGER NOT NULL DEFAULT 0,
    read_ops   INTEGER NOT NULL DEFAULT 0,
    write_ops  INTEGER NOT NULL DEFAULT 0,
    read_bps   REAL NOT NULL DEFAULT 0,
    write_bps  REAL NOT NULL DEFAULT 0,
    read_iops  REAL NOT NULL DEFAULT 0,
    write_iops REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, ts, device)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_disk_io_ts ON disk_io_samples(ts);

CREATE TABLE IF NOT EXISTS net_samples_1m (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket       INTEGER NOT NULL,
    iface        TEXT NOT NULL,
    rx_bps_avg   REAL NOT NULL,
    rx_bps_max   REAL NOT NULL,
    tx_bps_avg   REAL NOT NULL,
    tx_bps_max   REAL NOT NULL,
    sample_count INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, iface)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_net_1m_bucket ON net_samples_1m(bucket);

CREATE TABLE IF NOT EXISTS net_samples_1h (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket       INTEGER NOT NULL,
    iface        TEXT NOT NULL,
    rx_bps_avg   REAL NOT NULL,
    rx_bps_max   REAL NOT NULL,
    tx_bps_avg   REAL NOT NULL,
    tx_bps_max   REAL NOT NULL,
    sample_count INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, iface)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_net_1h_bucket ON net_samples_1h(bucket);

CREATE TABLE IF NOT EXISTS disk_io_samples_1m (
    node_id       TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket        INTEGER NOT NULL,
    device        TEXT NOT NULL,
    read_bps_avg  REAL NOT NULL,
    read_bps_max  REAL NOT NULL,
    write_bps_avg REAL NOT NULL,
    write_bps_max REAL NOT NULL,
    read_iops_avg REAL NOT NULL,
    write_iops_avg REAL NOT NULL,
    sample_count  INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, device)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_disk_io_1m_bucket ON disk_io_samples_1m(bucket);

CREATE TABLE IF NOT EXISTS disk_io_samples_1h (
    node_id       TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket        INTEGER NOT NULL,
    device        TEXT NOT NULL,
    read_bps_avg  REAL NOT NULL,
    read_bps_max  REAL NOT NULL,
    write_bps_avg REAL NOT NULL,
    write_bps_max REAL NOT NULL,
    read_iops_avg REAL NOT NULL,
    write_iops_avg REAL NOT NULL,
    sample_count  INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, device)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_disk_io_1h_bucket ON disk_io_samples_1h(bucket);
