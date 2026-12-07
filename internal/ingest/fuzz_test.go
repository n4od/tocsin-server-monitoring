package ingest

import (
	"encoding/json"
	"testing"
	"time"
)

// FuzzBatchValidate checks that arbitrary JSON decoded into a Batch never
// makes Validate panic and never accepts a sample that breaks the documented
// limits. The HTTP handler rejects unknown fields before this point; that is
// covered by the server tests.
func FuzzBatchValidate(f *testing.F) {
	seeds := []string{
		`{}`,
		`{"version":1,"samples":[]}`,
		`{"version":2,"node":{"hostname":"web-1"},"samples":[{"ts":1700000000,"cpu_pct":12.5}]}`,
		`{"version":2,"samples":[{"ts":0}]}`,
		`{"version":2,"samples":[{"ts":1,"cpu_pct":1000}]}`,
		`{"version":2,"samples":[{"ts":1700000000,"disks":[{"mount":"/"}]}]}`,
		`{"version":99,"samples":[{}]}`,
		`{"version":2,"samples":[{"ts":1700000000,"load1":1e308,"cpu_pct":-1}]}`,
		`{"version":2,"samples":[{"ts":1700000000,"processes":[{"pid":1,"name":"x","cpu_pct":99}]}]}`,
		`not json`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		var b Batch
		if err := json.Unmarshal(data, &b); err != nil {
			return
		}
		accepted, rejected, _ := b.Validate(time.Now().Unix(), 48*time.Hour)
		if len(accepted)+rejected > len(b.Samples) {
			t.Fatalf("accepted(%d) + rejected(%d) > samples(%d)", len(accepted), rejected, len(b.Samples))
		}
		for _, s := range accepted {
			if s.TS <= 0 {
				t.Fatalf("accepted sample with timestamp %d", s.TS)
			}
			if s.CPUPercent < 0 || s.CPUPercent > 100 {
				t.Fatalf("accepted cpu_pct %v", s.CPUPercent)
			}
			if len(s.Disks) > MaxDisksPerSample ||
				len(s.Networks) > MaxNetsPerSample ||
				len(s.DiskIOs) > MaxDiskIOsPerSample ||
				len(s.Processes) > MaxProcessesPerSample {
				t.Fatalf("accepted sample exceeds a device limit: %+v", s)
			}
		}
	})
}
