// Package maintenance runs the hub's periodic background jobs: presence
// checks, rollups and retention.
package maintenance

import (
	"context"
	"log/slog"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// Options configures the maintenance loop.
type Options struct {
	OfflineAfter    time.Duration
	Raw             time.Duration
	Minute          time.Duration
	Hour            time.Duration
	RollupEvery     time.Duration
	RetentionEvery  time.Duration
	StatusEvery     time.Duration
	CheckpointEvery time.Duration
}

func (o *Options) defaults() {
	if o.OfflineAfter <= 0 {
		o.OfflineAfter = time.Minute
	}
	if o.Raw <= 0 {
		o.Raw = 48 * time.Hour
	}
	if o.Minute <= 0 {
		o.Minute = 30 * 24 * time.Hour
	}
	if o.Hour <= 0 {
		o.Hour = 365 * 24 * time.Hour
	}
	if o.RollupEvery <= 0 {
		o.RollupEvery = time.Minute
	}
	if o.RetentionEvery <= 0 {
		o.RetentionEvery = time.Hour
	}
	if o.StatusEvery <= 0 {
		o.StatusEvery = 30 * time.Second
	}
	if o.CheckpointEvery <= 0 {
		o.CheckpointEvery = time.Hour
	}
}

// Run executes maintenance until ctx is cancelled. Each job runs once at
// startup, which recovers from a restart that interrupted a pass.
func Run(ctx context.Context, log *slog.Logger, st *store.Store, opts Options) {
	opts.defaults()

	go every(ctx, log, "presence", opts.StatusEvery, func(ctx context.Context) error {
		cutoff := time.Now().Add(-opts.OfflineAfter).Unix()
		n, err := st.MarkOffline(ctx, cutoff)
		if err != nil {
			return err
		}
		if n > 0 {
			log.Info("nodes marked offline", "count", n)
		}
		if sessions, err := st.DeleteExpiredSessions(ctx, time.Now().Unix()); err == nil && sessions > 0 {
			log.Debug("expired sessions pruned", "count", sessions)
		}
		return nil
	})

	go every(ctx, log, "rollup", opts.RollupEvery, func(ctx context.Context) error {
		return st.Rollup(ctx, time.Now().Unix())
	})

	go every(ctx, log, "retention", opts.RetentionEvery, func(ctx context.Context) error {
		stats, err := st.ApplyRetention(ctx, time.Now().Unix(), opts.Raw, opts.Minute, opts.Hour)
		if err == nil && stats.Total() > 0 {
			log.Info("retention pass complete",
				"raw_samples", stats.RawSamples,
				"raw_disks", stats.RawDisks,
				"raw_networks", stats.RawNetworks,
				"raw_disk_io", stats.RawDiskIO,
				"minute", stats.Minute,
				"hour", stats.Hour,
				"deleted", stats.Total(),
			)
		}
		return err
	})

	go every(ctx, log, "checkpoint", opts.CheckpointEvery, func(ctx context.Context) error {
		return st.Checkpoint(ctx)
	})
}

// every runs fn immediately and then on each tick. Panics are not recovered:
// the job functions only touch the store and a panic there is a bug that
// should crash loudly rather than silently stop maintenance.
func every(ctx context.Context, log *slog.Logger, name string, interval time.Duration, fn func(context.Context) error) {
	run := func() {
		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := fn(jobCtx); err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, "maintenance job failed", "job", name, "error", err)
		}
	}

	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
