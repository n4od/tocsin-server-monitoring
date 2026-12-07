# Performance and capacity

Tocsin is designed for the person who owns five to fifty VPSes, not a fleet of
thousands. This page records how the hub was measured, what the numbers mean,
and where the first bottleneck appears.

## Load harness

`internal/server/load_test.go` runs real agents against a real hub over HTTP.
Each virtual node enrols once, then posts a representative gzip batch
(CPU, memory, three filesystems, two network interfaces, disk I/O and three
processes) every interval.

It is opt-in so normal test runs stay fast:

```bash
make loadtest
# or, without the Makefile:
TOCSIN_LOADTEST=1 go test ./internal/server -run TestLoadFiftyNodes -v -timeout 30m
```

Environment knobs:

| Variable | Default | Meaning |
|---|---|---|
| `TOCSIN_LOADTEST` | unset | Must be set; otherwise the test skips |
| `TOCSIN_LOADTEST_NODES` | `50` | Number of simulated agents |
| `TOCSIN_LOADTEST_INTERVAL` | `10s` | Per-agent report interval |
| `TOCSIN_LOADTEST_DURATION` | `2m` | How long to generate load |

A 24-hour soak is the same command with
`TOCSIN_LOADTEST_DURATION=24h`. Run it on hardware comparable to production,
with the data directory on the disk you plan to use, and watch RSS and the
database file size. The harness fails the run if any request fails or if RSS
grows by more than 128 MiB.

## Measured results

These numbers come from a Linux container with a shared CPU, SQLite in WAL mode,
one sample per batch and the full HTTP stack (TLS was off). They are a sanity
check, not a benchmark of your hardware.

| Scenario | Requests | Failures | p50 | p95 | p99 | RSS change |
|---|---:|---:|---:|---:|---:|---:|
| 50 nodes × 10s, 2 min | 600 | 0 | 48.5 ms | 114.6 ms | 133.5 ms | +13.8 MiB |
| 50 nodes × 1s, 1 min | 3,000 | 0 | 37.0 ms | 96.9 ms | 113.1 ms | +15.2 MiB |
| 50 nodes × 100ms, 20s | 9,987 | 0 | 33.0 ms | 91.3 ms | 141.8 ms | +14.3 MiB |

The target workload — 50 nodes at 10 seconds — is **5 requests per second**.
The 1-second run is 50 requests per second, and the burst run is roughly
**500 requests per second** sustained for 20 seconds. All three left memory
flat within the harness tolerance and inserted every unique sample.

The burst run's `inserted` count is lower than its request count because the
harness stamps samples with `time.Now().Unix()`: at 100 ms intervals many
requests carry the same second, so they are correctly deduplicated by the
`(node, ts)` uniqueness constraint. That is idempotency working, not dropped
data. Real agents report at 10s by default, where timestamps do not collide.

## The ceiling

The first limit is the single SQLite writer, not the HTTP layer. The hub
serialises writes through one connection; reads and SSE keep running. At
500 requests per second with this batch size the database is the busy part of
the request, and p99 is around 140 ms. Above roughly that rate, queueing grows
and the disk's fsync latency dominates.

Practical guidance:

- **Up to 50 nodes at 10s** is the validated envelope. It uses about 5% of the
  measured burst capacity.
- **Hundreds of nodes at 10s** (tens of requests per second) should be fine on
  a local SSD, but run the harness with your real device count before relying
  on it.
- **Sub-second intervals or thousands of nodes** are out of scope. Batch more
  samples per request if you need higher ingest rates, and expect a single
  SQLite writer to be the ceiling. A future milestone may shard or replace the
  storage layer.

Batch size matters more than node count: one request with 10 samples is much
cheaper than 10 requests with one sample each. The agent already batches
samples across ticks when the hub is unreachable.

## SQLite tuning

The DSN sets these pragmas on every connection:

| Pragma | Value | Why |
|---|---|---|
| `journal_mode` | `WAL` | Readers never block the writer |
| `synchronous` | `NORMAL` | Durable against process crashes, fsync per checkpoint |
| `busy_timeout` | `5000` | Absorb short write contention |
| `wal_autocheckpoint` | `1000` pages | Keep the WAL near 4 MiB |
| `journal_size_limit` | `16 MiB` | Truncate the WAL after checkpoints |
| `temp_store` | `MEMORY` | Small sorts stay off disk |

The hourly maintenance pass runs `PRAGMA wal_checkpoint(TRUNCATE)`, so a quiet
hub does not leave a large WAL file behind. `tocsin backup` uses `VACUUM INTO`,
which produces a consistent snapshot without stopping the hub.

## Reading the metrics

The harness logs:

```
nodes=50 interval=10s duration=2m0s requests=600 failures=0 inserted=600
latency p50=48.5ms p95=114.6ms p99=133.5ms heap=1.2MiB rss_start=19.1MiB rss_end=32.9MiB db=460.0KiB
```

- `failures` must be zero. A non-zero value points at the hub or the network.
- `inserted` should equal the number of unique samples; duplicates are a sign
  of clock or timestamp problems.
- `heap` is the live Go heap. `rss` includes the runtime and SQLite page cache.
- `db` is `page_count × page_size`; compare it across runs to estimate growth.

For a long soak, sample `tocsin health`, `ps -o rss`, and the size of
`tocsin.db-wal` periodically. Flat memory and predictable WAL size are the pass
condition.
