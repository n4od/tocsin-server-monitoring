// Package agent runs the collection loop on a monitored host.
//
// In agent mode the collector buffers samples on disk and uploads them to a
// hub. In all-in-one mode the same collector can deliver samples directly to
// the shared store through LocalIngest, which avoids an HTTP round trip.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/collector"
	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

// ErrNoSample is returned when no snapshot has been collected yet.
var ErrNoSample = errors.New("no sample collected yet")

// LocalIngest receives samples directly instead of uploading them. It is used
// by all-in-one mode, where the agent and the hub share a store.
type LocalIngest func(ctx context.Context, node ingest.NodeInfo, samples []ingest.Sample) error

// Options configures an Agent.
type Options struct {
	Interval           time.Duration
	RequestTimeout     time.Duration
	BufferDir          string
	BufferMaxSamples   int
	HubURL             string
	Token              string
	InsecureSkipVerify bool
	Version            string

	// LocalIngest, when set, receives samples directly and no uploader is
	// created. HubURL is ignored in that case.
	LocalIngest LocalIngest
}

// Agent periodically gathers host metrics.
type Agent struct {
	log       *slog.Logger
	collector *collector.Collector
	interval  time.Duration
	version   string
	uploader  *uploader
	local     LocalIngest

	mu      sync.RWMutex
	latest  *collector.Snapshot
	lastErr error
}

// New creates an agent. A non-positive interval falls back to 10s. When HubURL
// is set (and LocalIngest is not), the agent opens its on-disk spool, so an
// error here usually means the buffer directory is unusable.
func New(log *slog.Logger, opts Options) (*Agent, error) {
	if opts.Interval <= 0 {
		opts.Interval = 10 * time.Second
	}
	a := &Agent{
		log:       log,
		collector: collector.New(),
		interval:  opts.Interval,
		version:   opts.Version,
		local:     opts.LocalIngest,
	}
	if a.local == nil && opts.HubURL != "" {
		u, err := newUploader(opts, log, opts.Version)
		if err != nil {
			return nil, err
		}
		a.uploader = u
	}
	return a, nil
}

// Run collects once immediately and then on every interval until ctx is done.
func (a *Agent) Run(ctx context.Context) error {
	switch {
	case a.uploader != nil:
		a.log.Info("agent collector started",
			"interval", a.interval.String(), "mode", "upload")
		go func() {
			if err := a.uploader.Run(ctx); err != nil {
				a.log.Error("agent uploader stopped", "error", err)
			}
		}()
	case a.local != nil:
		a.log.Info("agent collector started",
			"interval", a.interval.String(), "mode", "local")
	default:
		a.log.Info("agent collector started",
			"interval", a.interval.String(), "mode", "collect-only")
	}

	a.collect(ctx)

	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.log.Info("agent collector stopped")
			return nil
		case <-ticker.C:
			a.collect(ctx)
		}
	}
}

func (a *Agent) collect(ctx context.Context) {
	snap, err := a.collector.Collect(ctx)
	a.mu.Lock()
	if err != nil {
		a.lastErr = err
	} else {
		a.latest = snap
		a.lastErr = nil
	}
	a.mu.Unlock()

	if err != nil {
		a.log.Error("collect failed", "error", err)
		return
	}

	node, sample := encode(snap, a.version)
	switch {
	case a.uploader != nil:
		if err := a.uploader.Enqueue(node, sample); err != nil {
			a.log.Error("buffer sample failed", "error", err)
			return
		}
	case a.local != nil:
		if err := a.local(ctx, node, []ingest.Sample{sample}); err != nil {
			a.log.Error("store sample failed", "error", err)
			return
		}
	}

	a.log.Debug("collected host snapshot",
		"hostname", snap.Host.Hostname,
		"cpu_pct", round(snap.CPU.TotalPercent, 2),
		"mem_pct", round(snap.Memory.UsedPercent, 2),
		"disks", len(snap.Disks),
		"warnings", len(snap.Warnings),
	)
}

// Latest returns the most recent snapshot.
func (a *Agent) Latest() (*collector.Snapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.latest == nil {
		if a.lastErr != nil {
			return nil, a.lastErr
		}
		return nil, ErrNoSample
	}
	return a.latest, nil
}

// Pending returns the number of buffered samples awaiting upload. It is zero
// in local and collect-only modes.
func (a *Agent) Pending() int {
	if a.uploader == nil {
		return 0
	}
	return a.uploader.spool.Len()
}

// encode converts a collector snapshot to the wire format.
func encode(snap *collector.Snapshot, agentVersion string) (ingest.NodeInfo, ingest.Sample) {
	node := ingest.NodeInfo{
		Hostname:        snap.Host.Hostname,
		OS:              snap.Host.OS,
		Platform:        snap.Host.Platform,
		PlatformVersion: snap.Host.PlatformVersion,
		Arch:            snap.Host.Arch,
		AgentVersion:    agentVersion,
	}

	sample := ingest.Sample{
		TS:            snap.CollectedAt.Unix(),
		CPUPercent:    snap.CPU.TotalPercent,
		Load1:         snap.Load.Load1,
		Load5:         snap.Load.Load5,
		Load15:        snap.Load.Load15,
		MemTotal:      snap.Memory.Total,
		MemUsed:       snap.Memory.Used,
		MemAvailable:  snap.Memory.Available,
		SwapTotal:     snap.Memory.SwapTotal,
		SwapUsed:      snap.Memory.SwapUsed,
		UptimeSeconds: snap.UptimeSeconds,
	}
	for _, d := range snap.Disks {
		sample.Disks = append(sample.Disks, ingest.Disk{
			Mount:   d.Mount,
			Device:  d.Device,
			FSType:  d.FSType,
			Total:   d.Total,
			Used:    d.Used,
			Free:    d.Free,
			UsedPct: d.UsedPct,
		})
	}
	for _, n := range snap.Networks {
		sample.Networks = append(sample.Networks, ingest.Network{
			Interface: n.Interface,
			RxBytes:   n.RxBytes,
			TxBytes:   n.TxBytes,
			RxPackets: n.RxPackets,
			TxPackets: n.TxPackets,
			RxErrors:  n.RxErrors,
			TxErrors:  n.TxErrors,
			RxDrops:   n.RxDrops,
			TxDrops:   n.TxDrops,
			RxBps:     n.RxBps,
			TxBps:     n.TxBps,
		})
	}
	for _, d := range snap.DiskIO {
		sample.DiskIOs = append(sample.DiskIOs, ingest.DiskIO{
			Device:     d.Device,
			ReadBytes:  d.ReadBytes,
			WriteBytes: d.WriteBytes,
			ReadCount:  d.ReadCount,
			WriteCount: d.WriteCount,
			ReadBps:    d.ReadBps,
			WriteBps:   d.WriteBps,
			ReadIOPS:   d.ReadIOPS,
			WriteIOPS:  d.WriteIOPS,
		})
	}
	for _, p := range snap.Processes {
		sample.Processes = append(sample.Processes, ingest.Process{
			PID:        p.PID,
			Name:       p.Name,
			CPUPercent: p.CPUPercent,
			MemBytes:   p.MemBytes,
		})
	}
	return node, sample
}

func round(v float64, places int) float64 {
	pow := 1.0
	for range places {
		pow *= 10
	}
	return float64(int64(v*pow+0.5)) / pow
}
