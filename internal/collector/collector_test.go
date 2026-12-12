package collector_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/n4od/tocsin-server-monitoring/internal/collector"
)

func TestCollect(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("collector assertions are Linux-specific")
	}

	c := collector.New()
	snap, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if snap == nil {
		t.Fatal("nil snapshot")
	}
	if snap.CollectedAt.IsZero() {
		t.Error("missing collection timestamp")
	}
	if snap.Host.Hostname == "" {
		t.Error("missing hostname")
	}
	if snap.Memory.Total == 0 {
		t.Error("missing memory total")
	}
	if snap.CPU.Cores == 0 {
		t.Error("missing CPU core count")
	}
	if snap.CPU.TotalPercent < 0 || snap.CPU.TotalPercent > 100 {
		t.Errorf("cpu percent out of range: %v", snap.CPU.TotalPercent)
	}
	for i, v := range snap.CPU.PerCore {
		if v < 0 || v > 100 {
			t.Errorf("core %d percent out of range: %v", i, v)
		}
	}
	for _, d := range snap.Disks {
		if d.UsedPct < 0 || d.UsedPct > 100 {
			t.Errorf("disk %s used percent out of range: %v", d.Mount, d.UsedPct)
		}
	}
}

func TestCollectHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := collector.New()
	if _, err := c.Collect(ctx); err == nil {
		t.Fatal("expected context cancellation error")
	}
}
