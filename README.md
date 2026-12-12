# Tocsin

**Know when your servers are in trouble — and why.**

Tocsin is a lightweight, self-hosted monitoring hub for your Linux fleet. One
Go binary, SQLite, no YAML labyrinth. Agents on each server push metrics; the
hub stores history, raises alerts to Telegram, Discord or a webhook, and
captures the context around an incident instead of just drawing a line on a
chart.

[![CI](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/ci.yml/badge.svg)](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/ci.yml)
[![Release](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/release.yml/badge.svg)](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/release.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](go.mod)

> **Status: v0.6.0 — production hardening (M5).**
> Agents report to the hub over HTTP(S) with per-node bearer tokens and an
> on-disk buffer that survives outages. Samples are stored in SQLite with raw,
> minute and hour history plus retention. A Svelte dashboard shows the fleet
> overview, live SSE-updated charts, CPU/memory/load/network/disk I/O per node,
> and incident context — "what happened at 03:12?". The dashboard is protected
> by argon2id passwords, cookie sessions, CSRF tokens, optional TOTP and login
> lockout. Threshold rules open incidents with a timeline and a captured
> snapshot, notify Telegram, Discord or a webhook, and respect quiet hours and
> maintenance windows. M5 adds online backups and restore, migration safety,
> an opt-in public status page, fuzz and load harnesses, WAL tuning, and
> signed release artifacts. Tocsin is not yet ready to be your only monitoring
> system.
>
> ⚠️ **Use TLS before exposing the dashboard.** Sign-in is protected, but the
> default listener is still `127.0.0.1:8080`. Terminate TLS with the built-in
> ACME support or a reverse proxy, and keep the listener loopback-only until
> then.

---

## Why another monitor?

There are excellent tools in this space — Netdata, Beszel, Uptime Kuma,
Zabbix, and the Prometheus/Grafana stack. Tocsin is not trying to beat them on
metric cardinality or query language. It optimises for three things:

1. **One binary, one command.** No external database, no JVM, no agent
   package repository. `curl | sh` and you have a service.
2. **Incident context, not just graphs.** When a rule fires, Tocsin keeps the
   top processes, disk growth and network spike that were happening around
   the event, so you can answer *"what happened at 03:12?"* in one click.
3. **A fleet view that is pleasant to use.** Multi-node from day one, with a
   dashboard that stays readable at 3am on a phone.

If you need PromQL, histograms, or thousands of nodes, use Prometheus. Tocsin
is for the person who owns five to fifty VPSes and wants a fast, honest answer
to "is anything on fire?"

## Features

**Working in v0.6.0 (M0–M5)**

- `hub`, `agent` and `all-in-one` modes in a single ~13 MB static binary
- YAML + environment + flag configuration with strict validation
- Embedded SQLite (WAL, pure Go driver) and versioned migrations
- Host collector: CPU (total/per-core), load, RAM/swap, disks, disk I/O,
  network counters, uptime, top processes
- Agent → hub ingestion: gzip batches, per-node bearer tokens stored hashed,
  idempotent retries and a bounded on-disk spool for outages
- History API with raw (10s), minute and hour resolutions, plus background
  rollups and retention (48h raw, 30d minute, 1y hour)
- Node management: `tocsin node add|list|token|remove`
- Offline detection from `last_seen_at`
- Online-consistent `tocsin backup` / `tocsin restore`, integrity checks with
  `tocsin check`, and automatic pre-migration snapshots
- Optional public status page at `/status` and a cacheable JSON snapshot at
  `/api/v1/status`
- Svelte dashboard with fleet overview, live SSE-updated charts, CPU/memory/
  load, network rates, disk throughput and filesystem usage per node
- Dashboard authentication: one-time administrator bootstrap, argon2id
  passwords, rotating cookie sessions, CSRF tokens, optional TOTP, login
  rate limiting/lockout and an audit log
- Node enrollment, token rotation and removal from the dashboard, with a
  copy-paste agent config shown once
- Threshold rules scoped fleet-wide, per node or by label; `for` windows,
  hysteresis, cooldown and a built-in node-offline rule
- Incidents with acknowledge/resolve, an immutable timeline and a snapshot of
  top processes, disks, network and recent history
- Telegram, Discord and generic webhook delivery with templates, test sends,
  retry backoff, quiet hours, maintenance windows and a dead-man's-switch
  heartbeat
- `/healthz` probe, `tocsin health`, graceful shutdown, structured logs
- Online `tocsin backup` / `tocsin check` / `tocsin restore`, migration safety
  with pre-migration snapshots, and WAL checkpoint tuning
- Opt-in public status page at `/status` plus a cacheable JSON snapshot
- Fuzz targets for config and ingest, an opt-in 50-node load harness, and
  documented capacity limits
- Hardened systemd unit, one-line installer, multi-arch release pipeline,
  Docker image + Compose
- Race-tested unit tests and GitHub Actions CI, including fuzzing
- SBOMs, signed checksums and verified release artifacts

**Next** — see [ROADMAP.md](ROADMAP.md)

- ACME verification against a real domain and next-milestone work

## Quick start

### From source (development)

Requires Go 1.27+.

```bash
git clone https://github.com/n4od/tocsin-server-monitoring.git
cd tocsin-server-monitoring
make run
# open http://127.0.0.1:8080
```

On first run the hub prints a one-time setup token to the journal. Paste it
into the dashboard to create the administrator account, then sign in.

Or build a binary and run it anywhere:

```bash
make build
./bin/tocsin all-in-one --data-dir ./tmp/data
```

### First sign-in

```bash
# find the one-time setup token printed at startup
journalctl -u tocsin | grep "setup token"
```

Open the dashboard, paste the `setup_…` token, choose a username and a password
of at least 10 characters. The token is valid until used or the hub restarts;
each restart prints a fresh one while no administrator exists.

### Installer (Linux, systemd)

```bash
curl -fsSL https://raw.githubusercontent.com/n4od/tocsin-server-monitoring/main/deploy/install.sh \
  | sudo bash
```

The installer verifies the SHA-256 checksum, creates a `tocsin` system user,
writes `/etc/tocsin/config.yaml`, installs a hardened systemd unit and starts
the service on `127.0.0.1:8080`. It is idempotent, so re-running upgrades the
binary.

```bash
sudo systemctl status tocsin
sudo journalctl -u tocsin -f
```

### Add a monitored server (hub + agent)

Enrol the node from the dashboard: **+ enrol node**, give it a name and
optional labels, and copy the generated agent config. The token is shown
**once**. From a shell on the hub you can do the same:

```bash
sudo -u tocsin tocsin node add web-1
```

Copy the printed token to the monitored server, install Tocsin, and set
`/etc/tocsin/config.yaml`:

```yaml
mode: agent
data_dir: /var/lib/tocsin

agent:
  hub_url: https://monitor.example.com
  token: "tok_..."
  interval: 10s
```

Restart the service. The node appears in `GET /api/v1/nodes` (and in the
dashboard), and history is available from
`GET /api/v1/nodes/web-1/series`. If the hub is unreachable, the agent keeps
up to `agent.buffer_max_samples` samples on disk and retries with backoff.

### Docker

```bash
docker compose up -d
# or
docker run -d --name tocsin \
  -p 127.0.0.1:8080:8080 \
  -v tocsin-data:/var/lib/tocsin \
  ghcr.io/n4od/tocsin-server-monitoring:latest
```

The container runs as a non-root user. Container metrics describe the
container; for real host monitoring run the agent on the host via systemd.

### Backup and restore

`tocsin backup` takes an online-consistent snapshot with SQLite `VACUUM INTO`,
so it is safe while the hub is serving traffic and never copies a half-written
WAL file:

```bash
sudo -u tocsin tocsin backup --data-dir /var/lib/tocsin
# /var/lib/tocsin/backups/tocsin-20261207T211357Z.db

sudo -u tocsin tocsin check --data-dir /var/lib/tocsin
```

`tocsin check` runs `PRAGMA integrity_check` read-only and prints the schema
version, node count and sample count.

Restoring replaces the database, so stop the hub first:

```bash
sudo systemctl stop tocsin
sudo -u tocsin tocsin restore --force /path/to/backup.db
sudo systemctl start tocsin
```

Restore validates the snapshot, keeps the database it replaced in
`backups/pre-restore-*.db` unless `--no-backup` is passed, and applies any
migrations the snapshot predates. Upgrades that have pending migrations also
write `backups/pre-migration-*.db` before touching the schema (the newest five
are kept).

### Public status page

The unauthenticated status page is **off by default** because it publishes node
names. Enable it when you want a read-only page for users or an external
monitor:

```yaml
status:
  enabled: true
  title: Acme status
```

`/status` is a self-contained, JavaScript-free page that refreshes every 30
seconds. `/api/v1/status` returns the same snapshot as JSON. Both carry
`Cache-Control: public, max-age=15, stale-while-revalidate=60`.

The snapshot publishes node names, node status, last report time and active
incident severity/title/start time. Hostnames, labels, metrics, incident
summaries and captured snapshots stay behind the dashboard session, and
disabled nodes are omitted.

### Operations

[Upgrades and rollback](docs/upgrades.md) covers the compatibility policy,
pre-migration snapshots, artifact verification (checksums, cosign, SBOM) and
ACME/proxy setup. [Performance and capacity](docs/performance.md) documents the
load harness, measured latency, SQLite tuning and the validated 50-node
envelope.

## Architecture

```
   VPS A ─ agent ─┐
   VPS B ─ agent ─┤  HTTPS + per-node token (batched, gzip)
   VPS C ─ agent ─┘            │
                               ▼
        ┌──────────────── Hub (one Go binary) ────────────────┐
        │  ingest API → SQLite (WAL) → rollups/retention       │
        │       │                                              │
        │       ├── REST API + SSE ──────────────► browser UI  │
        │       └── alert engine ──► Telegram/Discord/Webhook  │
        └──────────────────────────────────────────────────────┘
```

| Mode | What runs | Use case |
|---|---|---|
| `all-in-one` | Hub + local collector | A single VPS, or a quick trial |
| `hub` | API, UI, storage, alerts | Central monitoring server |
| `agent` | Collector that reports to a hub | Every monitored server |

See [docs/architecture.md](docs/architecture.md) for the data model, protocol
sketch and design decisions.

## Configuration

Configuration lives in `/etc/tocsin/config.yaml`, `./tocsin.yaml`, or the path
passed with `--config`. Precedence is **defaults → file → `TOCSIN_*` env →
flags**.

```yaml
mode: all-in-one
data_dir: /var/lib/tocsin
listen: 127.0.0.1:8080

log_level: info
log_format: text

tls:
  enabled: true
  acme: true
  domain: monitor.example.com
  email: admin@example.com

agent:
  hub_url: https://monitor.example.com
  token: "from tocsin node add"
  interval: 10s

auth:
  session_ttl: 168h
  bootstrap_ttl: 24h
  login_max_attempts: 5
  login_window: 15m
  lockout: 15m

retention:
  raw: 48h
  minute: 720h
  hour: 8760h
```

The full reference is in [docs/configuration.md](docs/configuration.md), and
`deploy/config.example.yaml` is a commented starting point.

## Security

- Runs as an unprivileged system user with a hardened systemd sandbox
- Agent tokens are generated with `tocsin node add` (or the enrollment UI) and
  stored only as SHA-256 hashes; rotation revokes the previous token
- Dashboard passwords use argon2id; sessions are HttpOnly, SameSite=Lax and
  Secure behind TLS; state-changing requests require a CSRF token
- Optional TOTP two-factor authentication with replay protection
- Login attempts are rate limited per account and per client address, with
  lockouts and audit entries
- TLS via built-in ACME or behind Caddy/nginx
- Signed releases and published SHA-256 checksums
- No shell execution from the web UI

Self-monitoring has a blind spot: if the VPS dies, its own dashboard cannot
tell you. Run the hub on a separate host, or use the external heartbeat
documented in the roadmap. To report a vulnerability, see
[SECURITY.md](SECURITY.md).

## Development

```bash
make test        # unit tests
make test-race   # race detector
make vet         # go vet
make fmt         # gofmt
make build       # bin/tocsin
make run         # hub + collector on :8080
make loadtest    # opt-in 50-node load harness
make fuzz        # 30s of config and ingest fuzzing
```

Project layout:

```
cmd/tocsin/            CLI entrypoint, node management and health probe
internal/config/       config loading, merging, validation
internal/collector/    host metric collection
internal/agent/        collection loop, spool and uploader
internal/auth/         agent tokens, argon2id, TOTP, sessions, bootstrap
internal/ingest/       wire format and validation
internal/store/        SQLite, migrations, queries, rollups, retention
internal/maintenance/  background presence, rollup and retention jobs
internal/server/       HTTP API, middleware, TLS
internal/web/          embedded dashboard assets
deploy/                installer, systemd unit, Docker files
docs/                  architecture, configuration, upgrades and performance
```

Contributions are welcome — read [CONTRIBUTING.md](CONTRIBUTING.md) first.

## Roadmap

Milestones, acceptance criteria and post-1.0 ideas live in
[ROADMAP.md](ROADMAP.md). Changes are tracked in [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE) © 2026 Tocsin Contributors.
