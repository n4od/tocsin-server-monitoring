package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

func sampleBatch(now int64) *ingest.Batch {
	sample := func(ts int64, cpu float64) ingest.Sample {
		return ingest.Sample{
			TS:            ts,
			CPUPercent:    cpu,
			Load1:         0.5,
			Load5:         0.4,
			Load15:        0.3,
			MemTotal:      8 << 30,
			MemUsed:       2 << 30,
			MemAvailable:  6 << 30,
			SwapTotal:     1 << 30,
			SwapUsed:      128 << 20,
			UptimeSeconds: 86400,
			Disks: []ingest.Disk{{
				Mount: "/", Device: "/dev/vda1", FSType: "ext4",
				Total: 100 << 30, Used: 25 << 30, Free: 75 << 30, UsedPct: 25,
			}},
			Networks: []ingest.Network{{
				Interface: "eth0", RxBytes: 100, TxBytes: 200, RxPackets: 1, TxPackets: 2,
				RxBps: 1024, TxBps: 2048,
			}},
			DiskIOs: []ingest.DiskIO{{
				Device: "vda", ReadBytes: 1000, WriteBytes: 2000, ReadCount: 10, WriteCount: 20,
				ReadBps: 4096, WriteBps: 8192, ReadIOPS: 4, WriteIOPS: 8,
			}},
		}
	}
	return &ingest.Batch{
		Version: ingest.Version,
		Node: ingest.NodeInfo{
			Hostname: "web-1", OS: "linux", Arch: "amd64",
			Platform: "debian", PlatformVersion: "12", AgentVersion: "dev",
		},
		Samples: []ingest.Sample{
			sample(now-120, 10),
			sample(now-60, 20),
			sample(now, 30),
		},
	}
}

func TestIngestStoresSamplesIdempotently(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, err := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if err != nil {
		t.Fatal(err)
	}

	stats, err := st.Ingest(ctx, node.ID, sampleBatch(now), now)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Inserted != 3 || stats.Duplicate != 0 {
		t.Fatalf("stats = %+v", stats)
	}

	// A retry must not duplicate rows.
	stats, err = st.Ingest(ctx, node.ID, sampleBatch(now), now)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Inserted != 0 || stats.Duplicate != 3 {
		t.Fatalf("retry stats = %+v", stats)
	}

	count, err := st.CountSamples(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}

	updated, err := st.NodeByID(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != store.NodeOnline {
		t.Fatalf("status = %q, want online", updated.Status)
	}
	if updated.Hostname != "web-1" || updated.Arch != "amd64" {
		t.Fatalf("node metadata not updated: %+v", updated)
	}
	if updated.LastSeenAt == nil || *updated.LastSeenAt != now {
		t.Fatalf("last_seen_at = %v", updated.LastSeenAt)
	}
}

func TestIngestRejectsDisabledNode(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, err := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `UPDATE nodes SET status = ? WHERE id = ?`, store.NodeDisabled, node.ID); err != nil {
		t.Fatal(err)
	}

	_, err = st.Ingest(ctx, node.ID, sampleBatch(now), now)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSeriesRaw(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if _, err := st.Ingest(ctx, node.ID, sampleBatch(now), now); err != nil {
		t.Fatal(err)
	}

	series, err := st.Series(ctx, store.SeriesQuery{
		NodeID: node.ID, From: now - 300, To: now + 1, Resolution: "raw",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Points) != 3 {
		t.Fatalf("points = %d, want 3", len(series.Points))
	}
	if series.Points[2].CPU != 30 {
		t.Fatalf("last cpu = %v, want 30", series.Points[2].CPU)
	}
	if len(series.Disks) != 1 || len(series.Disks[0].Points) != 3 {
		t.Fatalf("disks = %+v", series.Disks)
	}
	if len(series.Networks) != 1 || len(series.Networks[0].Points) != 3 {
		t.Fatalf("networks = %+v", series.Networks)
	}
	if series.Networks[0].Points[0].RxBps != 1024 || series.Networks[0].Points[0].TxBps != 2048 {
		t.Fatalf("network rates = %+v", series.Networks[0].Points[0])
	}
	if len(series.DiskIO) != 1 || len(series.DiskIO[0].Points) != 3 {
		t.Fatalf("disk io = %+v", series.DiskIO)
	}
	if series.DiskIO[0].Points[0].ReadBps != 4096 || series.DiskIO[0].Points[0].WriteBps != 8192 {
		t.Fatalf("disk io rates = %+v", series.DiskIO[0].Points[0])
	}
}

func TestRollupAndSeries(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if _, err := st.Ingest(ctx, node.ID, sampleBatch(now), now); err != nil {
		t.Fatal(err)
	}
	if err := st.Rollup(ctx, now+1); err != nil {
		t.Fatal(err)
	}

	series, err := st.Series(ctx, store.SeriesQuery{
		NodeID: node.ID, From: now - 3600, To: now + 60, Resolution: "1m",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Points) == 0 {
		t.Fatal("expected at least one minute rollup point")
	}
	for _, p := range series.Points {
		if p.SampleCount < 1 {
			t.Fatalf("sample_count = %d", p.SampleCount)
		}
		if p.TS%60 != 0 {
			t.Fatalf("bucket not aligned to a minute: %d", p.TS)
		}
	}
	if len(series.Disks) != 1 || len(series.Disks[0].Points) == 0 {
		t.Fatalf("expected disk rollups, got %+v", series.Disks)
	}
	if len(series.Networks) != 1 || len(series.Networks[0].Points) == 0 {
		t.Fatalf("expected network rollups, got %+v", series.Networks)
	}
	if len(series.DiskIO) != 1 || len(series.DiskIO[0].Points) == 0 {
		t.Fatalf("expected disk io rollups, got %+v", series.DiskIO)
	}
	if got := series.DiskIO[0].Points[0].ReadBps; got != 4096 {
		t.Fatalf("disk io read rollup = %v, want 4096", got)
	}

	// Rolling up again must be idempotent.
	if err := st.Rollup(ctx, now+1); err != nil {
		t.Fatal(err)
	}
	again, err := st.Series(ctx, store.SeriesQuery{
		NodeID: node.ID, From: now - 3600, To: now + 60, Resolution: "1m",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Points) != len(series.Points) {
		t.Fatalf("rollup not idempotent: %d vs %d points", len(again.Points), len(series.Points))
	}
}

func TestRollupBackfillsSamplesUploadedAfterDowntime(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))

	// A sample that was rolled up before the hub went offline.
	old := sampleBatch(now)
	old.Samples = []ingest.Sample{old.Samples[0]}
	old.Samples[0].TS = now - 3*3600
	if _, err := st.Ingest(ctx, node.ID, old, now-3*3600); err != nil {
		t.Fatal(err)
	}
	if err := st.Rollup(ctx, now-3*3600+1); err != nil {
		t.Fatal(err)
	}

	// A buffered sample uploaded after reconnecting, long after the trailing
	// rollup window.
	buffered := sampleBatch(now)
	buffered.Samples = []ingest.Sample{buffered.Samples[0]}
	buffered.Samples[0].TS = now - 2*3600
	if _, err := st.Ingest(ctx, node.ID, buffered, now); err != nil {
		t.Fatal(err)
	}
	if err := st.Rollup(ctx, now); err != nil {
		t.Fatal(err)
	}

	series, err := st.Series(ctx, store.SeriesQuery{
		NodeID: node.ID, From: now - 4*3600, To: now + 60, Resolution: "1m",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Points) != 2 {
		t.Fatalf("points = %d, want 2 (backfill missed)", len(series.Points))
	}
}

func TestRetentionDeletesOldRows(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if _, err := st.Ingest(ctx, node.ID, sampleBatch(now), now); err != nil {
		t.Fatal(err)
	}
	if err := st.Rollup(ctx, now+1); err != nil {
		t.Fatal(err)
	}

	stats, err := st.ApplyRetention(ctx, now+1, 30*time.Second, time.Hour, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if stats.RawSamples != 2 {
		t.Fatalf("raw deleted = %d, want 2", stats.RawSamples)
	}
	if stats.RawDiskIO != 2 || stats.RawNetworks != 2 {
		t.Fatalf("io raw deleted = %+v, want 2 each", stats)
	}
	count, _ := st.CountSamples(ctx, node.ID)
	if count != 1 {
		t.Fatalf("remaining raw samples = %d, want 1", count)
	}
}

func TestDataSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tocsin.db")
	ctx := context.Background()
	now := time.Now().Unix()

	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	node, err := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Ingest(ctx, node.ID, sampleBatch(now), now); err != nil {
		t.Fatal(err)
	}
	if err := st.Rollup(ctx, now+1); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	count, err := st.CountSamples(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("samples after reopen = %d, want 3", count)
	}
	series, err := st.Series(ctx, store.SeriesQuery{
		NodeID: node.ID, From: now - 3600, To: now + 60, Resolution: "1m",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Points) == 0 {
		t.Fatal("rollups did not survive reopen")
	}
}

func TestMarkOffline(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if _, err := st.Ingest(ctx, node.ID, sampleBatch(now), now); err != nil {
		t.Fatal(err)
	}

	n, err := st.MarkOffline(ctx, now+1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("marked offline = %d, want 1", n)
	}
	got, _ := st.NodeByID(ctx, node.ID)
	if got.Status != store.NodeOffline {
		t.Fatalf("status = %q", got.Status)
	}
}

func TestUpdateNodeToken(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	node, _ := st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if _, err := st.NodeByTokenHash(ctx, []byte("hash-1")); err != nil {
		t.Fatal(err)
	}

	if err := st.UpdateNodeToken(ctx, node.Name, []byte("hash-2")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NodeByTokenHash(ctx, []byte("hash-1")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old token err = %v, want ErrNotFound", err)
	}
	got, err := st.NodeByTokenHash(ctx, []byte("hash-2"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != node.ID {
		t.Fatalf("node id = %q, want %q", got.ID, node.ID)
	}
	if err := st.UpdateNodeToken(ctx, "missing", []byte("x")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}
