package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Rollup aggregates recent raw samples into minute and hour buckets.
//
// It is idempotent: every run recomputes a trailing window with UPSERTs, so
// late samples and hub restarts are handled without bookkeeping. Hour buckets
// are built from minute buckets (weighted by sample count) so long-term
// history survives raw retention.
func (s *Store) Rollup(ctx context.Context, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rollup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Aggregate a trailing window so partial buckets are refreshed. When the
	// hub was offline, or rollups have never run, start from the oldest data
	// still present instead of the trailing window: agents may have uploaded
	// hours of buffered samples after reconnecting. Each target table has its
	// own watermark, so a newly introduced rollup table backfills on its own.
	minuteStart := func(table string) int64 {
		return oldestUnrolled(ctx, tx, table, now-15*60, 60)
	}
	hourStart := func(table string) int64 {
		return oldestUnrolled(ctx, tx, table, now-6*3600, 3600)
	}

	statements := []struct {
		name string
		sql  string
		args []any
	}{
		{
			name: "host minute",
			sql: `INSERT INTO samples_1m(
					node_id, bucket, cpu_avg, cpu_max, load1_avg, load5_avg, load15_avg,
					mem_used_avg, mem_total_max, swap_used_avg, swap_total_max, sample_count
				)
				SELECT node_id, ts - (ts % 60),
					AVG(cpu_pct), MAX(cpu_pct),
					AVG(load1), AVG(load5), AVG(load15),
					CAST(AVG(mem_used) AS INTEGER), MAX(mem_total),
					CAST(AVG(swap_used) AS INTEGER), MAX(swap_total),
					COUNT(*)
				FROM samples
				WHERE ts >= ? AND ts <= ?
				GROUP BY node_id, ts - (ts % 60)
				ON CONFLICT(node_id, bucket) DO UPDATE SET
					cpu_avg = excluded.cpu_avg,
					cpu_max = excluded.cpu_max,
					load1_avg = excluded.load1_avg,
					load5_avg = excluded.load5_avg,
					load15_avg = excluded.load15_avg,
					mem_used_avg = excluded.mem_used_avg,
					mem_total_max = excluded.mem_total_max,
					swap_used_avg = excluded.swap_used_avg,
					swap_total_max = excluded.swap_total_max,
					sample_count = excluded.sample_count`,
			args: []any{minuteStart("samples_1m"), now},
		},
		{
			name: "host hour",
			sql: `INSERT INTO samples_1h(
					node_id, bucket, cpu_avg, cpu_max, load1_avg, load5_avg, load15_avg,
					mem_used_avg, mem_total_max, swap_used_avg, swap_total_max, sample_count
				)
				SELECT node_id, bucket - (bucket % 3600),
					SUM(cpu_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(cpu_max),
					SUM(load1_avg * sample_count) * 1.0 / SUM(sample_count),
					SUM(load5_avg * sample_count) * 1.0 / SUM(sample_count),
					SUM(load15_avg * sample_count) * 1.0 / SUM(sample_count),
					CAST(SUM(mem_used_avg * sample_count) * 1.0 / SUM(sample_count) AS INTEGER),
					MAX(mem_total_max),
					CAST(SUM(swap_used_avg * sample_count) * 1.0 / SUM(sample_count) AS INTEGER),
					MAX(swap_total_max),
					SUM(sample_count)
				FROM samples_1m
				WHERE bucket >= ? AND bucket <= ?
				GROUP BY node_id, bucket - (bucket % 3600)
				ON CONFLICT(node_id, bucket) DO UPDATE SET
					cpu_avg = excluded.cpu_avg,
					cpu_max = excluded.cpu_max,
					load1_avg = excluded.load1_avg,
					load5_avg = excluded.load5_avg,
					load15_avg = excluded.load15_avg,
					mem_used_avg = excluded.mem_used_avg,
					mem_total_max = excluded.mem_total_max,
					swap_used_avg = excluded.swap_used_avg,
					swap_total_max = excluded.swap_total_max,
					sample_count = excluded.sample_count`,
			args: []any{hourStart("samples_1h"), now},
		},
		{
			name: "disk minute",
			sql: `INSERT INTO disk_samples_1m(
					node_id, bucket, mount, used_pct_avg, used_pct_max, used_avg, total_max, sample_count
				)
				SELECT node_id, ts - (ts % 60), mount,
					AVG(used_pct), MAX(used_pct),
					CAST(AVG(used) AS INTEGER), MAX(total), COUNT(*)
				FROM disk_samples
				WHERE ts >= ? AND ts <= ?
				GROUP BY node_id, ts - (ts % 60), mount
				ON CONFLICT(node_id, bucket, mount) DO UPDATE SET
					used_pct_avg = excluded.used_pct_avg,
					used_pct_max = excluded.used_pct_max,
					used_avg = excluded.used_avg,
					total_max = excluded.total_max,
					sample_count = excluded.sample_count`,
			args: []any{minuteStart("disk_samples_1m"), now},
		},
		{
			name: "disk hour",
			sql: `INSERT INTO disk_samples_1h(
					node_id, bucket, mount, used_pct_avg, used_pct_max, used_avg, total_max, sample_count
				)
				SELECT node_id, bucket - (bucket % 3600), mount,
					SUM(used_pct_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(used_pct_max),
					CAST(SUM(used_avg * sample_count) * 1.0 / SUM(sample_count) AS INTEGER),
					MAX(total_max),
					SUM(sample_count)
				FROM disk_samples_1m
				WHERE bucket >= ? AND bucket <= ?
				GROUP BY node_id, bucket - (bucket % 3600), mount
				ON CONFLICT(node_id, bucket, mount) DO UPDATE SET
					used_pct_avg = excluded.used_pct_avg,
					used_pct_max = excluded.used_pct_max,
					used_avg = excluded.used_avg,
					total_max = excluded.total_max,
					sample_count = excluded.sample_count`,
			args: []any{hourStart("disk_samples_1h"), now},
		},
		{
			name: "network minute",
			sql: `INSERT INTO net_samples_1m(
					node_id, bucket, iface, rx_bps_avg, rx_bps_max, tx_bps_avg, tx_bps_max, sample_count
				)
				SELECT node_id, ts - (ts % 60), iface,
					AVG(rx_bps), MAX(rx_bps), AVG(tx_bps), MAX(tx_bps), COUNT(*)
				FROM net_samples
				WHERE ts >= ? AND ts <= ?
				GROUP BY node_id, ts - (ts % 60), iface
				ON CONFLICT(node_id, bucket, iface) DO UPDATE SET
					rx_bps_avg = excluded.rx_bps_avg,
					rx_bps_max = excluded.rx_bps_max,
					tx_bps_avg = excluded.tx_bps_avg,
					tx_bps_max = excluded.tx_bps_max,
					sample_count = excluded.sample_count`,
			args: []any{minuteStart("net_samples_1m"), now},
		},
		{
			name: "network hour",
			sql: `INSERT INTO net_samples_1h(
					node_id, bucket, iface, rx_bps_avg, rx_bps_max, tx_bps_avg, tx_bps_max, sample_count
				)
				SELECT node_id, bucket - (bucket % 3600), iface,
					SUM(rx_bps_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(rx_bps_max),
					SUM(tx_bps_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(tx_bps_max),
					SUM(sample_count)
				FROM net_samples_1m
				WHERE bucket >= ? AND bucket <= ?
				GROUP BY node_id, bucket - (bucket % 3600), iface
				ON CONFLICT(node_id, bucket, iface) DO UPDATE SET
					rx_bps_avg = excluded.rx_bps_avg,
					rx_bps_max = excluded.rx_bps_max,
					tx_bps_avg = excluded.tx_bps_avg,
					tx_bps_max = excluded.tx_bps_max,
					sample_count = excluded.sample_count`,
			args: []any{hourStart("net_samples_1h"), now},
		},
		{
			name: "disk io minute",
			sql: `INSERT INTO disk_io_samples_1m(
					node_id, bucket, device, read_bps_avg, read_bps_max, write_bps_avg, write_bps_max,
					read_iops_avg, write_iops_avg, sample_count
				)
				SELECT node_id, ts - (ts % 60), device,
					AVG(read_bps), MAX(read_bps), AVG(write_bps), MAX(write_bps),
					AVG(read_iops), AVG(write_iops), COUNT(*)
				FROM disk_io_samples
				WHERE ts >= ? AND ts <= ?
				GROUP BY node_id, ts - (ts % 60), device
				ON CONFLICT(node_id, bucket, device) DO UPDATE SET
					read_bps_avg = excluded.read_bps_avg,
					read_bps_max = excluded.read_bps_max,
					write_bps_avg = excluded.write_bps_avg,
					write_bps_max = excluded.write_bps_max,
					read_iops_avg = excluded.read_iops_avg,
					write_iops_avg = excluded.write_iops_avg,
					sample_count = excluded.sample_count`,
			args: []any{minuteStart("disk_io_samples_1m"), now},
		},
		{
			name: "disk io hour",
			sql: `INSERT INTO disk_io_samples_1h(
					node_id, bucket, device, read_bps_avg, read_bps_max, write_bps_avg, write_bps_max,
					read_iops_avg, write_iops_avg, sample_count
				)
				SELECT node_id, bucket - (bucket % 3600), device,
					SUM(read_bps_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(read_bps_max),
					SUM(write_bps_avg * sample_count) * 1.0 / SUM(sample_count),
					MAX(write_bps_max),
					SUM(read_iops_avg * sample_count) * 1.0 / SUM(sample_count),
					SUM(write_iops_avg * sample_count) * 1.0 / SUM(sample_count),
					SUM(sample_count)
				FROM disk_io_samples_1m
				WHERE bucket >= ? AND bucket <= ?
				GROUP BY node_id, bucket - (bucket % 3600), device
				ON CONFLICT(node_id, bucket, device) DO UPDATE SET
					read_bps_avg = excluded.read_bps_avg,
					read_bps_max = excluded.read_bps_max,
					write_bps_avg = excluded.write_bps_avg,
					write_bps_max = excluded.write_bps_max,
					read_iops_avg = excluded.read_iops_avg,
					write_iops_avg = excluded.write_iops_avg,
					sample_count = excluded.sample_count`,
			args: []any{hourStart("disk_io_samples_1h"), now},
		},
	}

	for _, st := range statements {
		if _, err := tx.ExecContext(ctx, st.sql, st.args...); err != nil {
			return fmt.Errorf("rollup %s: %w", st.name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit rollup: %w", err)
	}
	return nil
}

// oldestUnrolled returns the start of the aggregation window for a rollup
// table. No rows means "process everything still in raw storage", which also
// makes an upgrade from a pre-rollup schema backfill history. Otherwise the
// last completed bucket is recomputed to absorb partial and late data.
func oldestUnrolled(ctx context.Context, tx *sql.Tx, table string, trailing, bucketSize int64) int64 {
	var maxBucket int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(bucket), 0) FROM `+table).Scan(&maxBucket); err != nil {
		return trailing
	}
	if maxBucket == 0 {
		return 0
	}
	if start := maxBucket - bucketSize; start < trailing && start > 0 {
		return start
	}
	return trailing
}
