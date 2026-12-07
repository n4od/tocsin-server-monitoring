// Package ingest defines the agent-to-hub wire format and its validation.
package ingest

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Version is the current wire protocol version. Bump it for breaking changes.
// The hub accepts older agent versions so a fleet can be upgraded gradually.
const Version = 2

// Limits protect the hub from oversized or malformed batches.
const (
	MaxSamplesPerBatch    = 1000
	MaxDisksPerSample     = 128
	MaxNetsPerSample      = 128
	MaxDiskIOsPerSample   = 128
	MaxProcessesPerSample = 16
)

// Batch is the JSON body posted to /api/v1/ingest.
type Batch struct {
	Version int      `json:"version"`
	Node    NodeInfo `json:"node"`
	Samples []Sample `json:"samples"`
}

// NodeInfo describes the machine reporting the samples.
type NodeInfo struct {
	Hostname        string `json:"hostname"`
	OS              string `json:"os"`
	Platform        string `json:"platform"`
	PlatformVersion string `json:"platform_version"`
	Arch            string `json:"arch"`
	AgentVersion    string `json:"agent_version"`
}

// Sample is one point-in-time host measurement.
type Sample struct {
	TS            int64     `json:"ts"`
	CPUPercent    float64   `json:"cpu_pct"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	MemTotal      uint64    `json:"mem_total"`
	MemUsed       uint64    `json:"mem_used"`
	MemAvailable  uint64    `json:"mem_available"`
	SwapTotal     uint64    `json:"swap_total"`
	SwapUsed      uint64    `json:"swap_used"`
	UptimeSeconds uint64    `json:"uptime_seconds"`
	Disks         []Disk    `json:"disks,omitempty"`
	DiskIOs       []DiskIO  `json:"disk_io,omitempty"`
	Networks      []Network `json:"networks,omitempty"`
	Processes     []Process `json:"processes,omitempty"`
}

// Disk is one mounted filesystem.
type Disk struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	FSType  string  `json:"fs_type"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Free    uint64  `json:"free"`
	UsedPct float64 `json:"used_pct"`
}

// DiskIO holds cumulative counters and rates for one block device.
type DiskIO struct {
	Device     string  `json:"device"`
	ReadBytes  uint64  `json:"read_bytes"`
	WriteBytes uint64  `json:"write_bytes"`
	ReadCount  uint64  `json:"read_count"`
	WriteCount uint64  `json:"write_count"`
	ReadBps    float64 `json:"read_bps"`
	WriteBps   float64 `json:"write_bps"`
	ReadIOPS   float64 `json:"read_iops"`
	WriteIOPS  float64 `json:"write_iops"`
}

// Network holds cumulative counters and rates for one interface.
type Network struct {
	Interface string  `json:"interface"`
	RxBytes   uint64  `json:"rx_bytes"`
	TxBytes   uint64  `json:"tx_bytes"`
	RxPackets uint64  `json:"rx_packets"`
	TxPackets uint64  `json:"tx_packets"`
	RxErrors  uint64  `json:"rx_errors"`
	TxErrors  uint64  `json:"tx_errors"`
	RxDrops   uint64  `json:"rx_drops"`
	TxDrops   uint64  `json:"tx_drops"`
	RxBps     float64 `json:"rx_bps"`
	TxBps     float64 `json:"tx_bps"`
}

// Process is one of the busiest processes at sample time.
type Process struct {
	PID        int32   `json:"pid"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpu_pct"`
	MemBytes   uint64  `json:"mem_bytes"`
}

// Sanitize truncates untrusted strings to safe lengths.
func (n *NodeInfo) Sanitize() {
	n.Hostname = clip(n.Hostname, 255)
	n.OS = clip(n.OS, 64)
	n.Platform = clip(n.Platform, 64)
	n.PlatformVersion = clip(n.PlatformVersion, 64)
	n.Arch = clip(n.Arch, 32)
	n.AgentVersion = clip(n.AgentVersion, 64)
}

// EnvelopeError reports whether the batch as a whole can be processed. Sample
// level problems are handled by Validate.
func (b *Batch) EnvelopeError() error {
	if b.Version < 1 || b.Version > Version {
		return fmt.Errorf("unsupported version %d (want 1-%d)", b.Version, Version)
	}
	if len(b.Samples) == 0 {
		return errors.New("batch contains no samples")
	}
	if len(b.Samples) > MaxSamplesPerBatch {
		return fmt.Errorf("too many samples: %d (max %d)", len(b.Samples), MaxSamplesPerBatch)
	}
	return nil
}

// Validate splits a batch into samples that are safe to store and a count of
// rejected ones. A batch is rejected as a whole only when the envelope itself
// is invalid; a single clock-skewed or corrupt sample does not poison the
// other samples collected around it.
//
// now is unix seconds; maxAge is how far in the past a sample may be (the raw
// retention window). The small grace periods absorb clock jitter.
func (b *Batch) Validate(now int64, maxAge time.Duration) (accepted []Sample, rejected int, reason string) {
	if err := b.EnvelopeError(); err != nil {
		return nil, len(b.Samples), err.Error()
	}

	b.Node.Sanitize()

	maxAgeSeconds := int64(maxAge.Seconds())
	futureLimit := now + 300 // 5 minutes of clock skew is tolerated
	oldLimit := now - maxAgeSeconds - 600

	accepted = make([]Sample, 0, len(b.Samples))
	for i := range b.Samples {
		s := &b.Samples[i]
		if err := validateSample(s, futureLimit, oldLimit); err != "" {
			rejected++
			if reason == "" {
				reason = fmt.Sprintf("sample %d: %s", i, err)
			}
			continue
		}
		accepted = append(accepted, *s)
	}
	return accepted, rejected, reason
}

func validateSample(s *Sample, futureLimit, oldLimit int64) string {
	if s.TS <= 0 {
		return "missing timestamp"
	}
	if s.TS > futureLimit {
		return "timestamp too far in the future"
	}
	if s.TS < oldLimit {
		return "timestamp older than the raw retention window"
	}
	if s.CPUPercent < 0 || s.CPUPercent > 100 {
		return "cpu_pct out of range"
	}
	if s.MemUsed > s.MemTotal && s.MemTotal > 0 {
		return "mem_used exceeds mem_total"
	}
	if s.MemTotal > math.MaxInt64 || s.MemUsed > math.MaxInt64 ||
		s.MemAvailable > math.MaxInt64 || s.SwapTotal > math.MaxInt64 || s.SwapUsed > math.MaxInt64 {
		return "memory value out of range"
	}
	if len(s.Disks) > MaxDisksPerSample {
		return "too many disks"
	}
	if len(s.Networks) > MaxNetsPerSample {
		return "too many network interfaces"
	}
	if len(s.DiskIOs) > MaxDiskIOsPerSample {
		return "too many block devices"
	}
	if len(s.Processes) > MaxProcessesPerSample {
		return "too many processes"
	}
	if !finite(s.CPUPercent) || !finite(s.Load1) || !finite(s.Load5) || !finite(s.Load15) {
		return "non-finite host metric"
	}
	for i := range s.Disks {
		d := &s.Disks[i]
		d.Mount = clip(d.Mount, 255)
		d.Device = clip(d.Device, 255)
		d.FSType = clip(d.FSType, 64)
		if d.Mount == "" {
			return "disk mount is empty"
		}
		if d.UsedPct < 0 || d.UsedPct > 100 {
			return "disk used_pct out of range"
		}
		if !finite(d.UsedPct) {
			return "non-finite disk metric"
		}
		if d.Total > math.MaxInt64 || d.Used > math.MaxInt64 || d.Free > math.MaxInt64 {
			return "disk value out of range"
		}
	}
	for i := range s.DiskIOs {
		d := &s.DiskIOs[i]
		d.Device = clip(d.Device, 128)
		if d.Device == "" {
			return "block device name is empty"
		}
		if d.ReadBytes > math.MaxInt64 || d.WriteBytes > math.MaxInt64 ||
			d.ReadCount > math.MaxInt64 || d.WriteCount > math.MaxInt64 {
			return "block device counter out of range"
		}
		if !finite(d.ReadBps) || !finite(d.WriteBps) ||
			!finite(d.ReadIOPS) || !finite(d.WriteIOPS) ||
			d.ReadBps < 0 || d.WriteBps < 0 || d.ReadIOPS < 0 || d.WriteIOPS < 0 {
			return "block device rate out of range"
		}
	}
	for i := range s.Networks {
		n := &s.Networks[i]
		n.Interface = clip(n.Interface, 128)
		if n.Interface == "" {
			return "network interface is empty"
		}
		if n.RxBytes > math.MaxInt64 || n.TxBytes > math.MaxInt64 ||
			n.RxPackets > math.MaxInt64 || n.TxPackets > math.MaxInt64 ||
			n.RxErrors > math.MaxInt64 || n.TxErrors > math.MaxInt64 ||
			n.RxDrops > math.MaxInt64 || n.TxDrops > math.MaxInt64 {
			return "network counter out of range"
		}
		if !finite(n.RxBps) || !finite(n.TxBps) || n.RxBps < 0 || n.TxBps < 0 {
			return "network rate out of range"
		}
	}
	for i := range s.Processes {
		p := &s.Processes[i]
		p.Name = clip(p.Name, 128)
		if p.PID <= 0 {
			return "process pid out of range"
		}
		if p.Name == "" {
			return "process name is empty"
		}
		if p.MemBytes > math.MaxInt64 {
			return "process memory out of range"
		}
		if !finite(p.CPUPercent) || p.CPUPercent < 0 || p.CPUPercent > 10000 {
			return "process cpu out of range"
		}
	}
	return ""
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}
