package ingest

import (
	"math"
	"strings"
	"testing"
	"time"
)

func validBatch(now int64) *Batch {
	return &Batch{
		Version: Version,
		Node: NodeInfo{
			Hostname: "web-1",
			OS:       "linux",
			Arch:     "amd64",
		},
		Samples: []Sample{
			{
				TS:            now - 10,
				CPUPercent:    12.5,
				MemUsed:       100,
				MemTotal:      1000,
				UptimeSeconds: 500,
				Disks: []Disk{{
					Mount: "/", Device: "/dev/vda1", FSType: "ext4",
					Total: 1000, Used: 250, Free: 750, UsedPct: 25,
				}},
				Networks: []Network{{Interface: "eth0", RxBytes: 10, TxBytes: 20, RxBps: 100, TxBps: 200}},
				DiskIOs: []DiskIO{{
					Device: "vda", ReadBytes: 100, WriteBytes: 200,
					ReadBps: 1000, WriteBps: 2000, ReadIOPS: 2, WriteIOPS: 4,
				}},
			},
		},
	}
}

func TestValidateAcceptsGoodBatch(t *testing.T) {
	now := time.Now().Unix()
	b := validBatch(now)

	accepted, rejected, reason := b.Validate(now, 48*time.Hour)
	if reason != "" {
		t.Fatalf("reason = %q", reason)
	}
	if rejected != 0 {
		t.Fatalf("rejected = %d", rejected)
	}
	if len(accepted) != 1 {
		t.Fatalf("accepted = %d", len(accepted))
	}
}

func TestValidateRejectsEnvelopeProblems(t *testing.T) {
	now := time.Now().Unix()

	cases := []struct {
		name  string
		batch *Batch
		want  string
	}{
		{
			name:  "version",
			batch: &Batch{Version: 99, Samples: []Sample{{TS: now}}},
			want:  "unsupported version",
		},
		{
			name:  "empty",
			batch: &Batch{Version: Version},
			want:  "no samples",
		},
		{
			name:  "too many",
			batch: &Batch{Version: Version, Samples: make([]Sample, MaxSamplesPerBatch+1)},
			want:  "too many samples",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, reason := c.batch.Validate(now, 48*time.Hour)
			if !strings.Contains(reason, c.want) {
				t.Fatalf("reason = %q, want substring %q", reason, c.want)
			}
		})
	}
}

func TestValidateDropsIndividualBadSamplesOnly(t *testing.T) {
	now := time.Now().Unix()
	b := validBatch(now)
	good := b.Samples[0]
	b.Samples = []Sample{
		good,
		{TS: 0},
		{TS: now + 3600},
		{TS: now - 10, CPUPercent: 101},
		{TS: now - 10, MemTotal: 100, MemUsed: 200},
		{TS: now - 10, MemTotal: math.MaxUint64},
	}

	accepted, rejected, reason := b.Validate(now, 48*time.Hour)
	if len(accepted) != 1 {
		t.Fatalf("accepted = %d, want 1", len(accepted))
	}
	if rejected != 5 {
		t.Fatalf("rejected = %d, want 5", rejected)
	}
	if reason == "" {
		t.Fatal("expected a rejection reason")
	}
}

func TestValidateAcceptsClockSkewWithinGrace(t *testing.T) {
	now := time.Now().Unix()
	b := validBatch(now)
	b.Samples[0].TS = now + 120

	accepted, rejected, _ := b.Validate(now, 48*time.Hour)
	if len(accepted) != 1 || rejected != 0 {
		t.Fatalf("accepted = %d, rejected = %d", len(accepted), rejected)
	}
}

func TestValidateClipsLongStrings(t *testing.T) {
	now := time.Now().Unix()
	b := validBatch(now)
	b.Node.Hostname = strings.Repeat("h", 1000)
	b.Samples[0].Disks[0].Mount = strings.Repeat("m", 1000)
	b.Samples[0].Networks[0].Interface = strings.Repeat("i", 1000)
	b.Samples[0].DiskIOs[0].Device = strings.Repeat("d", 1000)

	accepted, _, reason := b.Validate(now, 48*time.Hour)
	if reason != "" {
		t.Fatal(reason)
	}
	if len(b.Node.Hostname) != 255 {
		t.Fatalf("hostname length = %d, want 255", len(b.Node.Hostname))
	}
	if len(accepted[0].Disks[0].Mount) != 255 {
		t.Fatalf("mount length = %d, want 255", len(accepted[0].Disks[0].Mount))
	}
	if len(accepted[0].Networks[0].Interface) != 128 {
		t.Fatalf("interface length = %d, want 128", len(accepted[0].Networks[0].Interface))
	}
	if len(accepted[0].DiskIOs[0].Device) != 128 {
		t.Fatalf("device length = %d, want 128", len(accepted[0].DiskIOs[0].Device))
	}
}

func TestValidateRejectsBadIORates(t *testing.T) {
	now := time.Now().Unix()

	negativeNet := validBatch(now)
	negativeNet.Samples[0].Networks[0].RxBps = -1

	negativeDisk := validBatch(now)
	negativeDisk.Samples[0].DiskIOs[0].WriteBps = -1

	nanDisk := validBatch(now)
	nanDisk.Samples[0].DiskIOs[0].ReadIOPS = math.NaN()

	emptyDevice := validBatch(now)
	emptyDevice.Samples[0].DiskIOs[0].Device = ""

	for name, b := range map[string]*Batch{
		"negative network rate": negativeNet,
		"negative disk rate":    negativeDisk,
		"nan disk rate":         nanDisk,
		"empty device":          emptyDevice,
	} {
		t.Run(name, func(t *testing.T) {
			accepted, rejected, reason := b.Validate(now, 48*time.Hour)
			if len(accepted) != 0 || rejected != 1 || reason == "" {
				t.Fatalf("accepted = %d, rejected = %d, reason = %q", len(accepted), rejected, reason)
			}
		})
	}
}
