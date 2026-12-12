package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

// IngestStats reports what happened to a batch.
type IngestStats struct {
	Inserted  int `json:"inserted"`
	Duplicate int `json:"duplicate"`
}

// Ingest stores a validated batch in a single transaction and refreshes the
// node's presence metadata. Duplicate (node_id, ts) rows are ignored, which
// makes agent retries idempotent.
func (s *Store) Ingest(ctx context.Context, nodeID string, batch *ingest.Batch, now int64) (IngestStats, error) {
	var stats IngestStats

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return stats, fmt.Errorf("begin ingest: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE nodes
		 SET hostname = ?, os = ?, arch = ?, agent_version = ?,
		     status = ?, last_seen_at = ?, updated_at = ?
		 WHERE id = ? AND status != ?`,
		batch.Node.Hostname, batch.Node.OS, batch.Node.Arch, batch.Node.AgentVersion,
		NodeOnline, now, now, nodeID, NodeDisabled,
	)
	if err != nil {
		return stats, fmt.Errorf("update node presence: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return stats, fmt.Errorf("update node presence: %w", err)
	}
	if affected == 0 {
		return stats, ErrNotFound
	}

	insertHost, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO samples(
			node_id, ts, cpu_pct, load1, load5, load15,
			mem_total, mem_used, mem_available, swap_total, swap_used, uptime_secs
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return stats, fmt.Errorf("prepare sample insert: %w", err)
	}
	defer func() { _ = insertHost.Close() }()

	insertDisk, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO disk_samples(
			node_id, ts, mount, device, fs_type, total, used, free, used_pct
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return stats, fmt.Errorf("prepare disk insert: %w", err)
	}
	defer func() { _ = insertDisk.Close() }()

	insertNet, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO net_samples(
			node_id, ts, iface, rx_bytes, tx_bytes, rx_packets, tx_packets,
			rx_errors, tx_errors, rx_drops, tx_drops, rx_bps, tx_bps
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return stats, fmt.Errorf("prepare network insert: %w", err)
	}
	defer func() { _ = insertNet.Close() }()

	insertDiskIO, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO disk_io_samples(
			node_id, ts, device, read_bytes, write_bytes, read_ops, write_ops,
			read_bps, write_bps, read_iops, write_iops
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return stats, fmt.Errorf("prepare disk io insert: %w", err)
	}
	defer func() { _ = insertDiskIO.Close() }()

	for i := range batch.Samples {
		sample := &batch.Samples[i]

		res, err := insertHost.ExecContext(ctx,
			nodeID, sample.TS, sample.CPUPercent, sample.Load1, sample.Load5, sample.Load15,
			int64(sample.MemTotal), int64(sample.MemUsed), int64(sample.MemAvailable),
			int64(sample.SwapTotal), int64(sample.SwapUsed), int64(sample.UptimeSeconds),
		)
		if err != nil {
			return stats, fmt.Errorf("insert sample %d: %w", sample.TS, err)
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return stats, fmt.Errorf("sample rows affected: %w", err)
		}
		if inserted == 1 {
			stats.Inserted++
		} else {
			stats.Duplicate++
		}

		for j := range sample.Disks {
			d := &sample.Disks[j]
			if _, err := insertDisk.ExecContext(ctx,
				nodeID, sample.TS, d.Mount, d.Device, d.FSType,
				int64(d.Total), int64(d.Used), int64(d.Free), d.UsedPct,
			); err != nil {
				return stats, fmt.Errorf("insert disk sample %d/%s: %w", sample.TS, d.Mount, err)
			}
		}
		for j := range sample.Networks {
			n := &sample.Networks[j]
			if _, err := insertNet.ExecContext(ctx,
				nodeID, sample.TS, n.Interface,
				int64(n.RxBytes), int64(n.TxBytes), int64(n.RxPackets), int64(n.TxPackets),
				int64(n.RxErrors), int64(n.TxErrors), int64(n.RxDrops), int64(n.TxDrops),
				n.RxBps, n.TxBps,
			); err != nil {
				return stats, fmt.Errorf("insert network sample %d/%s: %w", sample.TS, n.Interface, err)
			}
		}
		for j := range sample.DiskIOs {
			d := &sample.DiskIOs[j]
			if _, err := insertDiskIO.ExecContext(ctx,
				nodeID, sample.TS, d.Device,
				int64(d.ReadBytes), int64(d.WriteBytes), int64(d.ReadCount), int64(d.WriteCount),
				d.ReadBps, d.WriteBps, d.ReadIOPS, d.WriteIOPS,
			); err != nil {
				return stats, fmt.Errorf("insert disk io sample %d/%s: %w", sample.TS, d.Device, err)
			}
		}
	}

	if err := replaceNodeProcesses(ctx, tx, nodeID, batch.Samples); err != nil {
		return stats, err
	}

	if err := tx.Commit(); err != nil {
		return stats, fmt.Errorf("commit ingest: %w", err)
	}
	return stats, nil
}

// replaceNodeProcesses keeps the latest top-process snapshot for incident
// context. Older replay batches must not overwrite a newer snapshot.
func replaceNodeProcesses(ctx context.Context, tx *sql.Tx, nodeID string, samples []ingest.Sample) error {
	var latest *ingest.Sample
	for i := range samples {
		if latest == nil || samples[i].TS >= latest.TS {
			latest = &samples[i]
		}
	}
	if latest == nil || len(latest.Processes) == 0 {
		return nil
	}

	var existing int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(collected_at), 0) FROM node_processes WHERE node_id = ?`,
		nodeID).Scan(&existing); err != nil {
		return fmt.Errorf("read process snapshot time: %w", err)
	}
	if latest.TS < existing {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_processes WHERE node_id = ?`, nodeID); err != nil {
		return fmt.Errorf("clear process snapshot: %w", err)
	}
	for i, p := range latest.Processes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO node_processes(node_id, pid, name, cpu_pct, mem_bytes, rank, collected_at)
			 VALUES(?, ?, ?, ?, ?, ?, ?)`,
			nodeID, p.PID, p.Name, p.CPUPercent, int64(p.MemBytes), i, latest.TS,
		); err != nil {
			return fmt.Errorf("insert process snapshot %d: %w", p.PID, err)
		}
	}
	return nil
}

// SeriesQuery selects a history slice.
type SeriesQuery struct {
	NodeID     string
	From       int64
	To         int64
	Resolution string // raw, 1m or 1h
}

// Series is a history response for one node.
type Series struct {
	Node       *Node           `json:"node"`
	Resolution string          `json:"resolution"`
	From       int64           `json:"from"`
	To         int64           `json:"to"`
	Points     []SeriesPoint   `json:"points"`
	Disks      []DiskSeries    `json:"disks"`
	Networks   []NetworkSeries `json:"networks"`
	DiskIO     []DiskIOSeries  `json:"disk_io"`
}

// SeriesPoint is one host metric sample at the selected resolution.
type SeriesPoint struct {
	TS          int64   `json:"ts"`
	CPU         float64 `json:"cpu_pct"`
	CPUMax      float64 `json:"cpu_pct_max,omitempty"`
	Load1       float64 `json:"load1"`
	Load5       float64 `json:"load5"`
	Load15      float64 `json:"load15"`
	MemUsed     uint64  `json:"mem_used"`
	MemTotal    uint64  `json:"mem_total"`
	SwapUsed    uint64  `json:"swap_used"`
	SwapTotal   uint64  `json:"swap_total"`
	SampleCount int     `json:"sample_count"`
}

// DiskSeries is one mount's utilisation over time.
type DiskSeries struct {
	Mount  string      `json:"mount"`
	Points []DiskPoint `json:"points"`
}

// DiskPoint is one disk utilisation sample.
type DiskPoint struct {
	TS         int64   `json:"ts"`
	UsedPct    float64 `json:"used_pct"`
	UsedPctMax float64 `json:"used_pct_max,omitempty"`
	Used       uint64  `json:"used"`
	Total      uint64  `json:"total"`
}

// NetworkSeries is one interface's throughput over time.
type NetworkSeries struct {
	Interface string         `json:"interface"`
	Points    []NetworkPoint `json:"points"`
}

// NetworkPoint is one network throughput sample. Counters are retained for raw
// resolution and diagnostics; rates are what the charts use.
type NetworkPoint struct {
	TS        int64   `json:"ts"`
	RxBytes   uint64  `json:"rx_bytes"`
	TxBytes   uint64  `json:"tx_bytes"`
	RxPackets uint64  `json:"rx_packets"`
	TxPackets uint64  `json:"tx_packets"`
	RxBps     float64 `json:"rx_bps"`
	TxBps     float64 `json:"tx_bps"`
	RxBpsMax  float64 `json:"rx_bps_max,omitempty"`
	TxBpsMax  float64 `json:"tx_bps_max,omitempty"`
}

// DiskIOSeries is one block device's throughput over time.
type DiskIOSeries struct {
	Device string        `json:"device"`
	Points []DiskIOPoint `json:"points"`
}

// DiskIOPoint is one block-device throughput sample.
type DiskIOPoint struct {
	TS          int64   `json:"ts"`
	ReadBps     float64 `json:"read_bps"`
	WriteBps    float64 `json:"write_bps"`
	ReadIOPS    float64 `json:"read_iops"`
	WriteIOPS   float64 `json:"write_iops"`
	ReadBpsMax  float64 `json:"read_bps_max,omitempty"`
	WriteBpsMax float64 `json:"write_bps_max,omitempty"`
}

// Series returns history for a node. Raw data is retained for the raw
// retention window; 1m and 1h resolutions come from the rollup tables.
func (s *Store) Series(ctx context.Context, q SeriesQuery) (*Series, error) {
	if q.Resolution != "raw" && q.Resolution != "1m" && q.Resolution != "1h" {
		return nil, fmt.Errorf("invalid resolution %q", q.Resolution)
	}
	if q.From >= q.To {
		return nil, errors.New("from must be before to")
	}

	node, err := s.NodeByID(ctx, q.NodeID)
	if err != nil {
		return nil, err
	}

	out := &Series{
		Node:       node,
		Resolution: q.Resolution,
		From:       q.From,
		To:         q.To,
		Points:     make([]SeriesPoint, 0),
		Disks:      make([]DiskSeries, 0),
		Networks:   make([]NetworkSeries, 0),
		DiskIO:     make([]DiskIOSeries, 0),
	}

	switch q.Resolution {
	case "raw":
		if err := s.rawSeries(ctx, out); err != nil {
			return nil, err
		}
	case "1m", "1h":
		if err := s.rollupSeries(ctx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) rawSeries(ctx context.Context, out *Series) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, cpu_pct, load1, load5, load15, mem_used, mem_total, swap_used, swap_total
		 FROM samples WHERE node_id = ? AND ts >= ? AND ts <= ? ORDER BY ts`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query samples: %w", err)
	}
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.TS, &p.CPU, &p.Load1, &p.Load5, &p.Load15,
			&p.MemUsed, &p.MemTotal, &p.SwapUsed, &p.SwapTotal); err != nil {
			rows.Close()
			return fmt.Errorf("scan sample: %w", err)
		}
		p.SampleCount = 1
		out.Points = append(out.Points, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate samples: %w", err)
	}
	_ = rows.Close()

	if err := s.rawDisks(ctx, out); err != nil {
		return err
	}
	if err := s.rawNetworks(ctx, out); err != nil {
		return err
	}
	return s.rawDiskIO(ctx, out)
}

func (s *Store) rawDisks(ctx context.Context, out *Series) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, mount, used_pct, used, total
		 FROM disk_samples WHERE node_id = ? AND ts >= ? AND ts <= ?
		 ORDER BY mount, ts`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query disk samples: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byMount := map[string]int{}
	for rows.Next() {
		var (
			p     DiskPoint
			mount string
		)
		if err := rows.Scan(&p.TS, &mount, &p.UsedPct, &p.Used, &p.Total); err != nil {
			return fmt.Errorf("scan disk sample: %w", err)
		}
		idx, ok := byMount[mount]
		if !ok {
			out.Disks = append(out.Disks, DiskSeries{Mount: mount, Points: make([]DiskPoint, 0)})
			idx = len(out.Disks) - 1
			byMount[mount] = idx
		}
		out.Disks[idx].Points = append(out.Disks[idx].Points, p)
	}
	return rows.Err()
}

func (s *Store) rawNetworks(ctx context.Context, out *Series) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, iface, rx_bytes, tx_bytes, rx_packets, tx_packets, rx_bps, tx_bps
		 FROM net_samples WHERE node_id = ? AND ts >= ? AND ts <= ?
		 ORDER BY iface, ts`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query network samples: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byIface := map[string]int{}
	for rows.Next() {
		var (
			p     NetworkPoint
			iface string
		)
		if err := rows.Scan(&p.TS, &iface, &p.RxBytes, &p.TxBytes, &p.RxPackets, &p.TxPackets,
			&p.RxBps, &p.TxBps); err != nil {
			return fmt.Errorf("scan network sample: %w", err)
		}
		idx, ok := byIface[iface]
		if !ok {
			out.Networks = append(out.Networks, NetworkSeries{
				Interface: iface,
				Points:    make([]NetworkPoint, 0),
			})
			idx = len(out.Networks) - 1
			byIface[iface] = idx
		}
		out.Networks[idx].Points = append(out.Networks[idx].Points, p)
	}
	return rows.Err()
}

func (s *Store) rawDiskIO(ctx context.Context, out *Series) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, device, read_bps, write_bps, read_iops, write_iops
		 FROM disk_io_samples WHERE node_id = ? AND ts >= ? AND ts <= ?
		 ORDER BY device, ts`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query disk io samples: %w", err)
	}
	defer func() { _ = rows.Close() }()

	byDevice := map[string]int{}
	for rows.Next() {
		var (
			p      DiskIOPoint
			device string
		)
		if err := rows.Scan(&p.TS, &device, &p.ReadBps, &p.WriteBps,
			&p.ReadIOPS, &p.WriteIOPS); err != nil {
			return fmt.Errorf("scan disk io sample: %w", err)
		}
		idx, ok := byDevice[device]
		if !ok {
			out.DiskIO = append(out.DiskIO, DiskIOSeries{
				Device: device,
				Points: make([]DiskIOPoint, 0),
			})
			idx = len(out.DiskIO) - 1
			byDevice[device] = idx
		}
		out.DiskIO[idx].Points = append(out.DiskIO[idx].Points, p)
	}
	return rows.Err()
}

func (s *Store) rollupSeries(ctx context.Context, out *Series) error {
	table := "samples_1m"
	if out.Resolution == "1h" {
		table = "samples_1h"
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT bucket, cpu_avg, cpu_max, load1_avg, load5_avg, load15_avg,
		        mem_used_avg, mem_total_max, swap_used_avg, swap_total_max, sample_count
		 FROM `+table+` WHERE node_id = ? AND bucket >= ? AND bucket <= ? ORDER BY bucket`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query %s: %w", table, err)
	}
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.TS, &p.CPU, &p.CPUMax, &p.Load1, &p.Load5, &p.Load15,
			&p.MemUsed, &p.MemTotal, &p.SwapUsed, &p.SwapTotal, &p.SampleCount); err != nil {
			rows.Close()
			return fmt.Errorf("scan %s: %w", table, err)
		}
		out.Points = append(out.Points, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate %s: %w", table, err)
	}
	_ = rows.Close()

	diskTable := "disk_samples_1m"
	if out.Resolution == "1h" {
		diskTable = "disk_samples_1h"
	}
	drows, err := s.db.QueryContext(ctx,
		`SELECT bucket, mount, used_pct_avg, used_pct_max, used_avg, total_max
		 FROM `+diskTable+` WHERE node_id = ? AND bucket >= ? AND bucket <= ?
		 ORDER BY mount, bucket`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query %s: %w", diskTable, err)
	}
	defer func() { _ = drows.Close() }()

	byMount := map[string]int{}
	for drows.Next() {
		var (
			p     DiskPoint
			mount string
		)
		if err := drows.Scan(&p.TS, &mount, &p.UsedPct, &p.UsedPctMax, &p.Used, &p.Total); err != nil {
			return fmt.Errorf("scan %s: %w", diskTable, err)
		}
		idx, ok := byMount[mount]
		if !ok {
			out.Disks = append(out.Disks, DiskSeries{Mount: mount, Points: make([]DiskPoint, 0)})
			idx = len(out.Disks) - 1
			byMount[mount] = idx
		}
		out.Disks[idx].Points = append(out.Disks[idx].Points, p)
	}
	if err := drows.Err(); err != nil {
		return err
	}

	netTable := "net_samples_1m"
	diskIOTable := "disk_io_samples_1m"
	if out.Resolution == "1h" {
		netTable = "net_samples_1h"
		diskIOTable = "disk_io_samples_1h"
	}

	nrows, err := s.db.QueryContext(ctx,
		`SELECT bucket, iface, rx_bps_avg, rx_bps_max, tx_bps_avg, tx_bps_max
		 FROM `+netTable+` WHERE node_id = ? AND bucket >= ? AND bucket <= ?
		 ORDER BY iface, bucket`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query %s: %w", netTable, err)
	}
	defer func() { _ = nrows.Close() }()

	byIface := map[string]int{}
	for nrows.Next() {
		var (
			p     NetworkPoint
			iface string
		)
		if err := nrows.Scan(&p.TS, &iface, &p.RxBps, &p.RxBpsMax, &p.TxBps, &p.TxBpsMax); err != nil {
			return fmt.Errorf("scan %s: %w", netTable, err)
		}
		idx, ok := byIface[iface]
		if !ok {
			out.Networks = append(out.Networks, NetworkSeries{
				Interface: iface,
				Points:    make([]NetworkPoint, 0),
			})
			idx = len(out.Networks) - 1
			byIface[iface] = idx
		}
		out.Networks[idx].Points = append(out.Networks[idx].Points, p)
	}
	if err := nrows.Err(); err != nil {
		return err
	}

	irows, err := s.db.QueryContext(ctx,
		`SELECT bucket, device, read_bps_avg, read_bps_max, write_bps_avg, write_bps_max,
		        read_iops_avg, write_iops_avg
		 FROM `+diskIOTable+` WHERE node_id = ? AND bucket >= ? AND bucket <= ?
		 ORDER BY device, bucket`,
		out.Node.ID, out.From, out.To,
	)
	if err != nil {
		return fmt.Errorf("query %s: %w", diskIOTable, err)
	}
	defer func() { _ = irows.Close() }()

	byDevice := map[string]int{}
	for irows.Next() {
		var (
			p      DiskIOPoint
			device string
		)
		if err := irows.Scan(&p.TS, &device, &p.ReadBps, &p.ReadBpsMax,
			&p.WriteBps, &p.WriteBpsMax, &p.ReadIOPS, &p.WriteIOPS); err != nil {
			return fmt.Errorf("scan %s: %w", diskIOTable, err)
		}
		idx, ok := byDevice[device]
		if !ok {
			out.DiskIO = append(out.DiskIO, DiskIOSeries{
				Device: device,
				Points: make([]DiskIOPoint, 0),
			})
			idx = len(out.DiskIO) - 1
			byDevice[device] = idx
		}
		out.DiskIO[idx].Points = append(out.DiskIO[idx].Points, p)
	}
	return irows.Err()
}

// CountSamples is a small helper used by tests and the status page.
func (s *Store) CountSamples(ctx context.Context, nodeID string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM samples WHERE node_id = ?`, nodeID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count samples: %w", err)
	}
	return n, nil
}
