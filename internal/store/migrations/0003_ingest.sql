-- 0003_ingest: token lookup index and history rollups.

CREATE UNIQUE INDEX IF NOT EXISTS idx_nodes_token_hash ON nodes(token_hash);

CREATE TABLE IF NOT EXISTS samples_1m (
    node_id       TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket        INTEGER NOT NULL, -- unix seconds, aligned to 60
    cpu_avg       REAL NOT NULL,
    cpu_max       REAL NOT NULL,
    load1_avg     REAL NOT NULL DEFAULT 0,
    load5_avg     REAL NOT NULL DEFAULT 0,
    load15_avg    REAL NOT NULL DEFAULT 0,
    mem_used_avg  INTEGER NOT NULL DEFAULT 0,
    mem_total_max INTEGER NOT NULL DEFAULT 0,
    swap_used_avg INTEGER NOT NULL DEFAULT 0,
    swap_total_max INTEGER NOT NULL DEFAULT 0,
    sample_count  INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_samples_1m_bucket ON samples_1m(bucket);

CREATE TABLE IF NOT EXISTS samples_1h (
    node_id       TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket        INTEGER NOT NULL, -- unix seconds, aligned to 3600
    cpu_avg       REAL NOT NULL,
    cpu_max       REAL NOT NULL,
    load1_avg     REAL NOT NULL DEFAULT 0,
    load5_avg     REAL NOT NULL DEFAULT 0,
    load15_avg    REAL NOT NULL DEFAULT 0,
    mem_used_avg  INTEGER NOT NULL DEFAULT 0,
    mem_total_max INTEGER NOT NULL DEFAULT 0,
    swap_used_avg INTEGER NOT NULL DEFAULT 0,
    swap_total_max INTEGER NOT NULL DEFAULT 0,
    sample_count  INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_samples_1h_bucket ON samples_1h(bucket);

CREATE TABLE IF NOT EXISTS disk_samples_1m (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket       INTEGER NOT NULL,
    mount        TEXT NOT NULL,
    used_pct_avg REAL NOT NULL,
    used_pct_max REAL NOT NULL,
    used_avg     INTEGER NOT NULL DEFAULT 0,
    total_max    INTEGER NOT NULL DEFAULT 0,
    sample_count INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, mount)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_disk_1m_bucket ON disk_samples_1m(bucket);

CREATE TABLE IF NOT EXISTS disk_samples_1h (
    node_id      TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    bucket       INTEGER NOT NULL,
    mount        TEXT NOT NULL,
    used_pct_avg REAL NOT NULL,
    used_pct_max REAL NOT NULL,
    used_avg     INTEGER NOT NULL DEFAULT 0,
    total_max    INTEGER NOT NULL DEFAULT 0,
    sample_count INTEGER NOT NULL,
    PRIMARY KEY (node_id, bucket, mount)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_disk_1h_bucket ON disk_samples_1h(bucket);
