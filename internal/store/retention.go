package store

import (
	"context"
	"fmt"
	"time"
)

// RetentionStats reports how many rows each retention pass removed.
type RetentionStats struct {
	RawSamples     int64 `json:"raw_samples"`
	RawDisks       int64 `json:"raw_disks"`
	RawNetworks    int64 `json:"raw_networks"`
	RawDiskIO      int64 `json:"raw_disk_io"`
	Checks         int64 `json:"checks"`
	Minute         int64 `json:"minute"`
	Hour           int64 `json:"hour"`
	MinuteDisks    int64 `json:"minute_disks"`
	HourDisks      int64 `json:"hour_disks"`
	MinuteNetworks int64 `json:"minute_networks"`
	HourNetworks   int64 `json:"hour_networks"`
	MinuteDiskIO   int64 `json:"minute_disk_io"`
	HourDiskIO     int64 `json:"hour_disk_io"`
}

// Total returns the number of deleted rows.
func (s RetentionStats) Total() int64 {
	return s.RawSamples + s.RawDisks + s.RawNetworks + s.RawDiskIO + s.Checks +
		s.Minute + s.Hour + s.MinuteDisks + s.HourDisks +
		s.MinuteNetworks + s.HourNetworks + s.MinuteDiskIO + s.HourDiskIO
}

// ApplyRetention removes data outside its retention window.
//
// Deletion is intentionally simple: SQLite handles tens of millions of rows
// comfortably, and the hub's target fleet is small. If a deployment grows
// beyond that, chunked deletion can be added without changing the interface.
func (s *Store) ApplyRetention(ctx context.Context, now int64, raw, minute, hour time.Duration) (RetentionStats, error) {
	var stats RetentionStats

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return stats, fmt.Errorf("begin retention: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	type deletion struct {
		dst *int64
		sql string
		arg int64
	}
	rawCutoff := now - int64(raw.Seconds())
	minuteCutoff := now - int64(minute.Seconds())
	hourCutoff := now - int64(hour.Seconds())

	// Rollups are deleted first so a crash between statements cannot leave
	// rollups referencing data that no longer exists (there is no FK between
	// them, only a semantic link).
	deletions := []deletion{
		{&stats.Minute, `DELETE FROM samples_1m WHERE bucket < ?`, minuteCutoff},
		{&stats.MinuteDisks, `DELETE FROM disk_samples_1m WHERE bucket < ?`, minuteCutoff},
		{&stats.MinuteNetworks, `DELETE FROM net_samples_1m WHERE bucket < ?`, minuteCutoff},
		{&stats.MinuteDiskIO, `DELETE FROM disk_io_samples_1m WHERE bucket < ?`, minuteCutoff},
		{&stats.Hour, `DELETE FROM samples_1h WHERE bucket < ?`, hourCutoff},
		{&stats.HourDisks, `DELETE FROM disk_samples_1h WHERE bucket < ?`, hourCutoff},
		{&stats.HourNetworks, `DELETE FROM net_samples_1h WHERE bucket < ?`, hourCutoff},
		{&stats.HourDiskIO, `DELETE FROM disk_io_samples_1h WHERE bucket < ?`, hourCutoff},
		{&stats.RawSamples, `DELETE FROM samples WHERE ts < ?`, rawCutoff},
		{&stats.RawDisks, `DELETE FROM disk_samples WHERE ts < ?`, rawCutoff},
		{&stats.RawNetworks, `DELETE FROM net_samples WHERE ts < ?`, rawCutoff},
		{&stats.RawDiskIO, `DELETE FROM disk_io_samples WHERE ts < ?`, rawCutoff},
		{&stats.Checks, `DELETE FROM check_results WHERE ts < ?`, rawCutoff},
	}
	for _, d := range deletions {
		res, err := tx.ExecContext(ctx, d.sql, d.arg)
		if err != nil {
			return stats, fmt.Errorf("retention delete: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return stats, fmt.Errorf("retention rows affected: %w", err)
		}
		*d.dst = n
	}

	if err := tx.Commit(); err != nil {
		return stats, fmt.Errorf("commit retention: %w", err)
	}

	// Let SQLite refresh query planning statistics after a large delete.
	if _, err := s.db.ExecContext(ctx, `PRAGMA optimize`); err != nil {
		return stats, fmt.Errorf("optimize: %w", err)
	}
	return stats, nil
}
