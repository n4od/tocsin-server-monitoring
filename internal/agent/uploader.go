package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

const (
	uploadBatchSize    = 100
	maxBatchesPerFlush = 20
	minBackoff         = time.Second
	maxBackoff         = time.Minute
)

// uploader ships buffered samples to the hub with retry and backoff.
type uploader struct {
	endpoint string
	token    string
	client   *http.Client
	log      *slog.Logger
	spool    *spool
	interval time.Duration
	version  string

	nodeMu sync.RWMutex
	node   ingest.NodeInfo
}

func newUploader(opts Options, log *slog.Logger, buildVersion string) (*uploader, error) {
	endpoint := strings.TrimRight(opts.HubURL, "/") + "/api/v1/ingest"

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: opts.InsecureSkipVerify, //nolint:gosec // explicit opt-in for test setups
	}
	transport.MaxIdleConnsPerHost = 2

	spoolDir := opts.BufferDir
	buffered, dropped, err := openSpool(spoolDir, opts.BufferMaxSamples)
	if err != nil {
		return nil, err
	}
	if dropped > 0 {
		log.Warn("agent buffer exceeded its bound; dropped oldest samples",
			"dropped", dropped, "max", opts.BufferMaxSamples)
	}

	return &uploader{
		endpoint: endpoint,
		token:    opts.Token,
		client: &http.Client{
			Timeout:   opts.RequestTimeout,
			Transport: transport,
		},
		log:      log,
		spool:    buffered,
		interval: opts.Interval,
		version:  buildVersion,
	}, nil
}

// Enqueue records the node's current metadata and buffers one sample.
func (u *uploader) Enqueue(node ingest.NodeInfo, sample ingest.Sample) error {
	u.nodeMu.Lock()
	u.node = node
	u.nodeMu.Unlock()

	if err := u.spool.Add(sample); err != nil {
		return err
	}
	return nil
}

func (u *uploader) nodeInfo() ingest.NodeInfo {
	u.nodeMu.RLock()
	defer u.nodeMu.RUnlock()
	return u.node
}

// Run drains the spool until ctx is cancelled. Failed uploads are retried with
// exponential backoff; samples stay on disk and survive a restart.
func (u *uploader) Run(ctx context.Context) error {
	u.log.Info("agent uploader started",
		"hub", u.endpoint, "interval", u.interval.String(), "pending", u.spool.Len())

	backoff := minBackoff
	for {
		err := u.flush(ctx)
		wait := u.interval
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			u.log.Warn("upload failed; samples are buffered",
				"error", err, "pending", u.spool.Len(), "retry_in", backoff.String())
			wait = withJitter(backoff)
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		} else {
			backoff = minBackoff
			if u.spool.Len() > 0 {
				wait = minBackoff // drain a backlog promptly
			}
		}

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			u.log.Info("agent uploader stopped", "pending", u.spool.Len())
			return nil
		case <-timer.C:
		}
	}
}

// flush sends up to maxBatchesPerFlush batches. It stops at the first failure
// so ordering is preserved and a failing hub is not hammered.
func (u *uploader) flush(ctx context.Context) error {
	for range maxBatchesPerFlush {
		entries, corrupt, err := u.spool.Take(uploadBatchSize)
		if err != nil {
			return err
		}
		if len(corrupt) > 0 {
			u.log.Warn("discarding unreadable buffered samples", "count", len(corrupt))
			u.spool.Remove(corrupt)
		}
		if len(entries) == 0 {
			return nil
		}

		samples := make([]ingest.Sample, 0, len(entries))
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			samples = append(samples, entry.Sample)
			names = append(names, entry.Name)
		}

		if err := u.send(ctx, samples); err != nil {
			return err
		}
		u.spool.Remove(names)
	}
	return nil
}

func (u *uploader) send(ctx context.Context, samples []ingest.Sample) error {
	batch := ingest.Batch{
		Version: ingest.Version,
		Node:    u.nodeInfo(),
		Samples: samples,
	}
	payload, err := json.Marshal(batch)
	if err != nil {
		return fmt.Errorf("encode batch: %w", err)
	}

	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(payload); err != nil {
		return fmt.Errorf("compress batch: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("compress batch: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.endpoint, &compressed)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+u.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("User-Agent", "tocsin-agent/"+u.version)

	resp, err := u.client.Do(req)
	if err != nil {
		return fmt.Errorf("post batch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("hub returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

// withJitter spreads retries so a fleet of agents does not reconnect in
// lockstep after a hub restart. The result stays within ±10% of d.
func withJitter(d time.Duration) time.Duration {
	if d < 10*time.Millisecond {
		return d
	}
	span := int64(d / 5) // 20% total, then centred
	offset := rand.Int64N(span+1) - span/2
	return d + time.Duration(offset)
}
