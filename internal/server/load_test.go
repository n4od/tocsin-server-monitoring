package server_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

// TestLoadFiftyNodes is an opt-in soak/load harness. Normal `go test` runs skip
// it; run it with:
//
//	TOCSIN_LOADTEST=1 go test ./internal/server -run TestLoadFiftyNodes -v -timeout 30m
//
// TOCSIN_LOADTEST_NODES, _INTERVAL and _DURATION override the defaults. A
// 24-hour run is TOCSIN_LOADTEST_DURATION=24h.
func TestLoadFiftyNodes(t *testing.T) {
	if os.Getenv("TOCSIN_LOADTEST") == "" {
		t.Skip("set TOCSIN_LOADTEST=1 to run the 50-node load test")
	}

	nodes := envInt(t, "TOCSIN_LOADTEST_NODES", 50)
	interval := envDuration(t, "TOCSIN_LOADTEST_INTERVAL", 10*time.Second)
	duration := envDuration(t, "TOCSIN_LOADTEST_DURATION", 2*time.Minute)

	e := newBareEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), duration+30*time.Second)
	defer cancel()

	type agent struct {
		token string
		batch ingest.Batch
	}
	agents := make([]agent, 0, nodes)
	for i := 0; i < nodes; i++ {
		token, err := auth.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("load-%02d", i)
		if _, err := e.st.CreateNode(ctx, name, map[string]string{"loadtest": "true"}, auth.HashToken(token)); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		agents = append(agents, agent{token: token, batch: loadBatch(name)})
	}

	transport := &http.Transport{
		MaxIdleConns:        nodes * 2,
		MaxIdleConnsPerHost: nodes * 2,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
	}
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	defer transport.CloseIdleConnections()

	runtime.GC()
	rssStart := rssBytes()
	deadline := time.Now().Add(duration)

	var (
		requests atomic.Int64
		failures atomic.Int64
		inserted atomic.Int64
		mu       sync.Mutex
		latency  []time.Duration
	)
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Add(1)
		go func(a agent) {
			defer wg.Done()
			send := func() {
				// Each tick gets its own timestamp so retries stay idempotent
				// while consecutive samples never collide.
				a.batch.Samples[0].TS = time.Now().Unix()
				body, err := encodeBatch(a.batch)
				if err != nil {
					failures.Add(1)
					return
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.ts.URL+"/api/v1/ingest", bytes.NewReader(body))
				if err != nil {
					failures.Add(1)
					return
				}
				req.Header.Set("Authorization", "Bearer "+a.token)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Content-Encoding", "gzip")
				start := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					failures.Add(1)
					return
				}
				raw, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				requests.Add(1)
				mu.Lock()
				latency = append(latency, time.Since(start))
				mu.Unlock()
				if resp.StatusCode != http.StatusOK {
					failures.Add(1)
					return
				}
				var result struct {
					Inserted int `json:"inserted"`
				}
				if json.Unmarshal(raw, &result) == nil {
					inserted.Add(int64(result.Inserted))
				}
			}

			send()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-ticker.C:
					if now.After(deadline) {
						return
					}
					send()
				}
			}
		}(a)
	}
	wg.Wait()
	client.CloseIdleConnections()
	runtime.GC()
	rssEnd := rssBytes()

	mu.Lock()
	sort.Slice(latency, func(i, j int) bool { return latency[i] < latency[j] })
	p50, p95, p99 := percentile(latency, 0.50), percentile(latency, 0.95), percentile(latency, 0.99)
	mu.Unlock()

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	var pageCount, pageSize int64
	if err := e.st.DB().QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil {
		t.Logf("page_count: %v", err)
	}
	if err := e.st.DB().QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		t.Logf("page_size: %v", err)
	}
	t.Logf("nodes=%d interval=%s duration=%s requests=%d failures=%d inserted=%d",
		nodes, interval, duration, requests.Load(), failures.Load(), inserted.Load())
	t.Logf("latency p50=%s p95=%s p99=%s heap=%s rss_start=%s rss_end=%s db=%s",
		p50, p95, p99, humanBytes(mem.HeapAlloc), humanBytes(rssStart), humanBytes(rssEnd),
		humanBytes(uint64(pageCount*pageSize)))

	if got := failures.Load(); got > 0 {
		t.Errorf("%d/%d requests failed", got, requests.Load())
	}
	if inserted.Load() == 0 {
		t.Error("no samples were inserted")
	}
	if rssStart > 0 && rssEnd > rssStart+(128<<20) {
		t.Errorf("RSS grew by %s during the run (possible leak)", humanBytes(rssEnd-rssStart))
	}
}

func loadBatch(name string) ingest.Batch {
	return ingest.Batch{
		Version: ingest.Version,
		Node: ingest.NodeInfo{
			Hostname: name, OS: "linux", Arch: "amd64", AgentVersion: "loadtest",
		},
		Samples: []ingest.Sample{{
			CPUPercent: 12.5, Load1: 0.4, Load5: 0.3, Load15: 0.2,
			MemTotal: 8 << 30, MemUsed: 2 << 30, MemAvailable: 6 << 30,
			SwapTotal: 2 << 30, SwapUsed: 1 << 28, UptimeSeconds: 86400,
			Disks: []ingest.Disk{
				{Mount: "/", Device: "/dev/vda1", FSType: "ext4", Total: 100 << 30, Used: 42 << 30, Free: 58 << 30, UsedPct: 42},
				{Mount: "/var", Device: "/dev/vda2", FSType: "ext4", Total: 200 << 30, Used: 80 << 30, Free: 120 << 30, UsedPct: 40},
				{Mount: "/data", Device: "/dev/vdb1", FSType: "xfs", Total: 500 << 30, Used: 250 << 30, Free: 250 << 30, UsedPct: 50},
			},
			Networks: []ingest.Network{
				{Interface: "eth0", RxBytes: 1 << 40, TxBytes: 2 << 39, RxPackets: 1 << 30, TxPackets: 1 << 29, RxBps: 125000, TxBps: 64000},
				{Interface: "eth1", RxBytes: 4 << 39, TxBytes: 1 << 39, RxPackets: 1 << 29, TxPackets: 1 << 28, RxBps: 25000, TxBps: 12000},
			},
			DiskIOs: []ingest.DiskIO{
				{Device: "vda", ReadBytes: 1 << 40, WriteBytes: 2 << 39, ReadCount: 1 << 30, WriteCount: 1 << 29, ReadBps: 1048576, WriteBps: 524288, ReadIOPS: 128, WriteIOPS: 64},
			},
			Processes: []ingest.Process{
				{PID: 1, Name: "systemd", CPUPercent: 0.1, MemBytes: 12 << 20},
				{PID: 4242, Name: "postgres", CPUPercent: 8.5, MemBytes: 512 << 20},
				{PID: 5151, Name: "nginx", CPUPercent: 3.2, MemBytes: 64 << 20},
			},
		}},
	}
}

func encodeBatch(batch ingest.Batch) ([]byte, error) {
	raw, err := json.Marshal(batch)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}

func envInt(t *testing.T, key string, def int) int {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		t.Fatalf("%s=%q is not a positive integer", key, v)
	}
	return n
}

func envDuration(t *testing.T, key string, def time.Duration) time.Duration {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		t.Fatalf("%s=%q is not a positive duration", key, v)
	}
	return d
}

func rssBytes() uint64 {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return pages * uint64(os.Getpagesize())
}

func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
