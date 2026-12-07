// Package collector gathers Linux host metrics.
//
// Collection is best-effort: a failure in one subsystem (say, disk I/O) is
// reported as a warning and the rest of the snapshot is still returned. CPU
// percentages are computed from deltas between consecutive calls, so the first
// snapshot reports 0% CPU and subsequent ones are accurate.
package collector

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	psnet "github.com/shirou/gopsutil/v4/net"
	psprocess "github.com/shirou/gopsutil/v4/process"
)

// Process limit for incident snapshots. Enough to answer "what was eating the
// box at 03:12?" without turning the wire format into a process table.
const (
	maxProcesses   = 10
	maxProcessScan = 2000
)

// Collector keeps the previous CPU counters needed for delta calculation.
// It is safe for concurrent use.
type Collector struct {
	mu          sync.Mutex
	prevTotal   *cpu.TimesStat
	prevPerCore []cpu.TimesStat
	prevNet     map[string]psnet.IOCountersStat
	prevDiskIO  map[string]disk.IOCountersStat
	prevRateAt  time.Time
	prevProc    map[int32]float64
	prevProcAt  time.Time
}

// New returns a ready Collector.
func New() *Collector { return &Collector{} }

// Snapshot is one point-in-time view of the host.
type Snapshot struct {
	CollectedAt   time.Time `json:"collected_at"`
	Host          Host      `json:"host"`
	CPU           CPU       `json:"cpu"`
	Load          Load      `json:"load"`
	Memory        Memory    `json:"memory"`
	Disks         []Disk    `json:"disks"`
	DiskIO        []DiskIO  `json:"disk_io"`
	Networks      []Network `json:"networks"`
	Processes     []Process `json:"processes,omitempty"`
	UptimeSeconds uint64    `json:"uptime_seconds"`
	Warnings      []string  `json:"warnings,omitempty"`
}

// Host identifies the machine.
type Host struct {
	Hostname        string `json:"hostname"`
	OS              string `json:"os"`
	Platform        string `json:"platform"`
	PlatformVersion string `json:"platform_version"`
	KernelVersion   string `json:"kernel_version"`
	Arch            string `json:"arch"`
}

// CPU holds utilisation percentages.
type CPU struct {
	TotalPercent float64   `json:"total_percent"`
	PerCore      []float64 `json:"per_core"`
	Cores        int       `json:"cores"`
}

// Load holds the 1/5/15 minute load averages.
type Load struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// Memory holds RAM and swap usage in bytes.
type Memory struct {
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Available   uint64  `json:"available"`
	UsedPercent float64 `json:"used_percent"`
	SwapTotal   uint64  `json:"swap_total"`
	SwapUsed    uint64  `json:"swap_used"`
	SwapPercent float64 `json:"swap_percent"`
}

// Disk is one mounted filesystem.
type Disk struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	FSType  string  `json:"fs_type"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Free    uint64  `json:"free"`
	UsedPct float64 `json:"used_percent"`
}

// DiskIO holds cumulative I/O counters and the rate derived from the previous
// sample for one block device.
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

// Network holds cumulative counters and the rate derived from the previous
// sample for one interface.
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

// Process is one of the busiest processes at collection time. CPU percentages
// are relative to a single core, so a multithreaded process can exceed 100.
type Process struct {
	PID        int32   `json:"pid"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpu_pct"`
	MemBytes   uint64  `json:"mem_bytes"`
}

// pseudoFilesystems are not worth storing or charting.
var pseudoFilesystems = map[string]struct{}{
	"autofs": {}, "binfmt_misc": {}, "bpf": {}, "cgroup": {}, "cgroup2": {},
	"configfs": {}, "debugfs": {}, "devpts": {}, "devtmpfs": {}, "efivarfs": {},
	"fusectl": {}, "hugetlbfs": {}, "mqueue": {}, "nsfs": {}, "proc": {},
	"pstore": {}, "ramfs": {}, "securityfs": {}, "squashfs": {}, "sysfs": {},
	"tmpfs": {}, "tracefs": {},
}

// pseudoMounts are virtual trees even when the filesystem type is unusual.
var pseudoMounts = []string{"/proc", "/sys", "/dev"}

func isPseudoMount(mount string) bool {
	for _, prefix := range pseudoMounts {
		if mount == prefix || strings.HasPrefix(mount, prefix+"/") {
			return true
		}
	}
	return false
}

// Collect takes a snapshot. It never blocks longer than the caller's context
// allows between subsystem reads.
func (c *Collector) Collect(ctx context.Context) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now().UTC()
	elapsed := 0.0
	if !c.prevRateAt.IsZero() {
		elapsed = now.Sub(c.prevRateAt).Seconds()
	}

	snap := &Snapshot{CollectedAt: now}
	var warnings []string
	warn := func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}

	if info, err := host.Info(); err != nil {
		warn("host info: %v", err)
	} else {
		snap.Host = Host{
			Hostname:        info.Hostname,
			OS:              info.OS,
			Platform:        info.Platform,
			PlatformVersion: info.PlatformVersion,
			KernelVersion:   info.KernelVersion,
			Arch:            info.KernelArch,
		}
		snap.UptimeSeconds = info.Uptime
	}

	if times, err := cpu.Times(false); err != nil {
		warn("cpu times: %v", err)
	} else if len(times) > 0 {
		if c.prevTotal != nil {
			snap.CPU.TotalPercent = busyPercent(*c.prevTotal, times[0])
		}
		prev := times[0]
		c.prevTotal = &prev

		if per, err := cpu.Times(true); err != nil {
			warn("cpu per-core times: %v", err)
		} else {
			snap.CPU.Cores = len(per)
			snap.CPU.PerCore = make([]float64, len(per))
			for i := range per {
				if i < len(c.prevPerCore) {
					snap.CPU.PerCore[i] = busyPercent(c.prevPerCore[i], per[i])
				}
			}
			c.prevPerCore = append(c.prevPerCore[:0], per...)
		}
	}

	if avg, err := load.Avg(); err != nil {
		warn("load average: %v", err)
	} else {
		snap.Load = Load{Load1: avg.Load1, Load5: avg.Load5, Load15: avg.Load15}
	}

	if vm, err := mem.VirtualMemory(); err != nil {
		warn("virtual memory: %v", err)
	} else {
		snap.Memory.Total = vm.Total
		snap.Memory.Used = vm.Used
		snap.Memory.Available = vm.Available
		snap.Memory.UsedPercent = vm.UsedPercent
	}
	if sw, err := mem.SwapMemory(); err != nil {
		warn("swap memory: %v", err)
	} else {
		snap.Memory.SwapTotal = sw.Total
		snap.Memory.SwapUsed = sw.Used
		snap.Memory.SwapPercent = sw.UsedPercent
	}

	parts, err := disk.Partitions(true)
	if err != nil {
		warn("disk partitions: %v", err)
	} else {
		seen := make(map[string]struct{}, len(parts))
		for _, p := range parts {
			if _, skip := pseudoFilesystems[p.Fstype]; skip {
				continue
			}
			if p.Mountpoint == "" || isPseudoMount(p.Mountpoint) {
				continue
			}
			// Bind-mounted files (/etc/hosts in containers) are not
			// filesystems worth charting.
			if info, err := os.Stat(p.Mountpoint); err != nil || !info.IsDir() {
				continue
			}
			key := p.Device + "\x00" + p.Mountpoint
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}

			usage, err := disk.Usage(p.Mountpoint)
			if err != nil {
				warn("disk usage %s: %v", p.Mountpoint, err)
				continue
			}
			if usage.Total == 0 {
				continue
			}
			snap.Disks = append(snap.Disks, Disk{
				Mount:   p.Mountpoint,
				Device:  p.Device,
				FSType:  p.Fstype,
				Total:   usage.Total,
				Used:    usage.Used,
				Free:    usage.Free,
				UsedPct: usage.UsedPercent,
			})
		}
		sort.Slice(snap.Disks, func(i, j int) bool { return snap.Disks[i].Mount < snap.Disks[j].Mount })
	}

	if counters, err := disk.IOCounters(); err != nil {
		warn("disk io: %v", err)
	} else {
		names := make([]string, 0, len(counters))
		for name := range counters {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			io := counters[name]
			entry := DiskIO{
				Device:     name,
				ReadBytes:  io.ReadBytes,
				WriteBytes: io.WriteBytes,
				ReadCount:  io.ReadCount,
				WriteCount: io.WriteCount,
			}
			if prev, ok := c.prevDiskIO[name]; ok {
				entry.ReadBps = rate(io.ReadBytes, prev.ReadBytes, elapsed)
				entry.WriteBps = rate(io.WriteBytes, prev.WriteBytes, elapsed)
				entry.ReadIOPS = rate(io.ReadCount, prev.ReadCount, elapsed)
				entry.WriteIOPS = rate(io.WriteCount, prev.WriteCount, elapsed)
			}
			snap.DiskIO = append(snap.DiskIO, entry)
		}
		c.prevDiskIO = counters
	}

	if counters, err := psnet.IOCounters(true); err != nil {
		warn("network io: %v", err)
	} else {
		prev := make(map[string]psnet.IOCountersStat, len(counters))
		for _, io := range counters {
			if io.Name == "" {
				continue
			}
			entry := Network{
				Interface: io.Name,
				RxBytes:   io.BytesRecv,
				TxBytes:   io.BytesSent,
				RxPackets: io.PacketsRecv,
				TxPackets: io.PacketsSent,
				RxErrors:  io.Errin,
				TxErrors:  io.Errout,
				RxDrops:   io.Dropin,
				TxDrops:   io.Dropout,
			}
			if old, ok := c.prevNet[io.Name]; ok {
				entry.RxBps = rate(io.BytesRecv, old.BytesRecv, elapsed)
				entry.TxBps = rate(io.BytesSent, old.BytesSent, elapsed)
			}
			prev[io.Name] = io
			snap.Networks = append(snap.Networks, entry)
		}
		c.prevNet = prev
		sort.Slice(snap.Networks, func(i, j int) bool {
			return snap.Networks[i].Interface < snap.Networks[j].Interface
		})
	}

	c.prevRateAt = now
	if procs := c.collectProcesses(now); len(procs) > 0 {
		snap.Processes = procs
	}
	snap.Warnings = warnings
	return snap, nil
}

// collectProcesses returns the busiest processes by CPU (or memory on the
// first sample, when no CPU delta exists yet). Failures are best-effort: an
// unreadable process is skipped, not an error.
func (c *Collector) collectProcesses(now time.Time) []Process {
	procs, err := psprocess.Processes()
	if err != nil {
		return nil
	}

	elapsed := 0.0
	if !c.prevProcAt.IsZero() {
		elapsed = now.Sub(c.prevProcAt).Seconds()
	}

	current := make(map[int32]float64, len(procs))
	out := make([]Process, 0, len(procs))
	for _, p := range procs {
		if len(current) >= maxProcessScan {
			break
		}
		times, err := p.Times()
		if err != nil {
			continue
		}
		total := times.User + times.System
		current[p.Pid] = total

		name, err := p.Name()
		if err != nil || name == "" {
			continue
		}

		var cpu float64
		if prev, ok := c.prevProc[p.Pid]; ok && elapsed > 0 && total >= prev {
			cpu = (total - prev) / elapsed * 100
		}
		var mem uint64
		if info, err := p.MemoryInfo(); err == nil && info != nil {
			mem = info.RSS
		}
		out = append(out, Process{
			PID:        p.Pid,
			Name:       name,
			CPUPercent: clamp(cpu, 0, 10000),
			MemBytes:   mem,
		})
	}

	c.prevProc = current
	c.prevProcAt = now

	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUPercent != out[j].CPUPercent {
			return out[i].CPUPercent > out[j].CPUPercent
		}
		return out[i].MemBytes > out[j].MemBytes
	})
	if len(out) > maxProcesses {
		out = out[:maxProcesses]
	}
	return out
}

// busyPercent computes non-idle CPU time between two counter readings.
func busyPercent(prev, cur cpu.TimesStat) float64 {
	totalDelta := totalCPUTime(cur) - totalCPUTime(prev)
	if totalDelta <= 0 {
		return 0
	}
	idleDelta := (cur.Idle + cur.Iowait) - (prev.Idle + prev.Iowait)
	pct := (totalDelta - idleDelta) / totalDelta * 100
	return clamp(pct, 0, 100)
}

// totalCPUTime mirrors the (deprecated) TimesStat.Total sum without calling
// the deprecated method.
func totalCPUTime(t cpu.TimesStat) float64 {
	return t.User + t.System + t.Idle + t.Nice + t.Iowait +
		t.Irq + t.Softirq + t.Steal + t.Guest + t.GuestNice
}

// rate converts a cumulative counter delta into a per-second value. A
// counter reset or a non-positive elapsed time yields zero rather than a
// nonsensical spike.
func rate(cur, prev uint64, elapsed float64) float64 {
	if elapsed <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / elapsed
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
