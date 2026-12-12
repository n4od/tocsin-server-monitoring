# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Project foundation (milestone M0): single Go binary with `hub`, `agent`,
  `all-in-one`, `run`, `health` and `version` commands.
- Configuration loader with YAML, `TOCSIN_*` environment variables, CLI
  overrides, strict unknown-field rejection and validation.
- Embedded SQLite (WAL, foreign keys) with a versioned migration runner and
  the initial identity, audit and metrics schema.
- Linux host collector: CPU total/per-core, load average, RAM/swap, mounted
  filesystems, disk I/O, network counters, uptime and OS information.
- Embedded status dashboard with live health, host snapshot and roadmap.
- JSON API: `/healthz`, `/api/v1/meta`, `/api/v1/host`.
- HTTP hardening: security headers, CSP, request IDs, panic recovery, access
  logs, graceful shutdown and configurable TLS (files or ACME).
- Hardened systemd unit and idempotent installer with SHA-256 checksum
  verification.
- Multi-stage distroless Dockerfile, Compose file and `tocsin health` probe.
- GitHub Actions CI (format, vet, race tests, lint, cross-build matrix),
  goreleaser configuration and release workflow.
- Documentation: README, ROADMAP, CONTRIBUTING, SECURITY, architecture and
  configuration reference.
- Agent-to-hub ingestion (milestone M1): `POST /api/v1/ingest` accepts gzip
  batches authenticated with per-node bearer tokens (SHA-256 hashes at rest).
- Durable agent spool: samples are written one file at a time, bounded by
  `agent.buffer_max_samples`, and retried with exponential backoff and jitter.
- History API: `GET /api/v1/nodes`, `GET /api/v1/nodes/{id}` and
  `GET /api/v1/nodes/{id}/series` with `raw`, `1m` and `1h` resolutions.
- Background maintenance: minute/hour rollups (idempotent and backfilled after
  downtime), retention of raw/minute/hour data, and offline status transitions.
- Node management CLI: `tocsin node add`, `list`, `token` and `remove`.
- All-in-one mode registers the local host automatically and writes samples
  directly to the shared store.
- Integration tests covering token auth, two-node isolation, idempotent replay,
  binary spool recovery, rollup backfill and persistence across a store reopen.
- New configuration keys: `agent.buffer_max_samples` and `hub.offline_after`.

### Dashboard (milestone M2)

- Svelte + Vite + Tailwind dashboard embedded into the binary via `embed.FS`.
- Fleet overview with per-node status cards and live SSE updates
  (`GET /api/v1/events`).
- Node detail pages: CPU, memory, load, filesystem usage, disk I/O and network
  rate charts (uPlot), with raw/1m/1h resolution and a time-range picker.
- Host collector now measures disk and network throughput and IOPS for I/O
  charts.
- Migration `0004_io` adds network rate and block-device rollup tables.
- Frontend build step in CI (`make web`) and Makefile.

### Authentication and enrollment (milestone M3)

- One-time administrator bootstrap: the hub prints a `setup_…` token to the
  journal on every start until the first account exists; the token is stored
  as a hash, expires, and is burned on use.
- argon2id password hashing (64 MiB, 3 iterations, 2 lanes) with a 10-character
  minimum and constant-time verification.
- Cookie sessions with HttpOnly, SameSite=Lax, Secure behind TLS, absolute
  expiry, token rotation on login and password change, and expired-session
  cleanup by the maintenance loop.
- Optional TOTP two-factor enrollment with replay protection.
- CSRF synchronizer tokens on all state-changing dashboard APIs, plus
  same-origin checks on login and setup.
- Failed-login rate limiting per account/IP pair and per client address, with
  lockout, `Retry-After`, and audit entries.
- Audit log for bootstrap, sign-in/out, password changes, TOTP changes and node
  enrollment/token rotation/removal.
- Node enrollment from the dashboard, with labels and a one-time copy-paste
  agent config; token rotation and node removal APIs.
- Dashboard login, first-run setup and account pages (password, TOTP, audit).
- New configuration keys: `auth.session_ttl`, `auth.bootstrap_ttl`,
  `auth.login_max_attempts`, `auth.login_window` and `auth.lockout`.
- Migration `0005_auth` adds session CSRF tokens and TOTP replay state.

### Security

- Dashboard sign-in is required for fleet, host, history, SSE and audit APIs.
- Agent ingest still authenticates with per-node bearer tokens, independent of
  dashboard sessions.
- Release archives are published with SHA-256 checksums; the installer refuses
  to install a binary whose checksum does not match.
- The systemd unit runs as an unprivileged user with `ProtectSystem=strict`,
  `NoNewPrivileges`, a syscall filter and a minimal capability set.

### Alerts and incidents (milestone M4)

- Rule engine evaluated every `alerts.evaluate_every`: metric, operator,
  threshold, `for` window, severity, hysteresis, cooldown and global/node/label
  scope. Supported metrics cover CPU, load, memory, swap, filesystem usage,
  network throughput and block-device throughput/IOPS.
- Built-in `node_offline` rule that fires on silence (before the presence job
  updates status) and auto-resolves on the next report.
- Incidents with an immutable timeline, acknowledge/resolve actions, and a
  captured snapshot: latest sample, disks, networks, block devices, top ten
  processes and fifteen minutes of raw history.
- Notification channels for Telegram, Discord and generic webhooks, with
  server-side secret redaction, per-channel templates, a test-send endpoint,
  and retry with exponential backoff.
- Quiet hours (`alerts.quiet_hours`) and scoped maintenance windows suppress
  delivery without hiding incidents; skipped deliveries are recorded.
- Dead-man's-switch heartbeat to an external URL (`alerts.deadman_url`).
- Dashboard `#/alerts` view for incidents, rules, channels and maintenance,
  with an open-incident badge in the navigation.
- Agent wire format v2 adds the top process snapshot used in incident context;
  the hub still accepts v1 batches during a rolling upgrade.
- Migrations `0006_alerts` (rules, incidents, channels, windows, builtin rule)
  and `0007_alert_delivery` (rule target and notification backoff schedule).
- New configuration keys: `alerts.evaluate_every`, `alerts.quiet_hours`,
  `alerts.deadman_url` and `alerts.deadman_every`.

### Production hardening (milestone M5)

- `tocsin backup` writes an online-consistent SQLite snapshot with
  `VACUUM INTO` to `<data-dir>/backups/tocsin-<timestamp>.db` (or `--out`),
  staging through a temporary file and renaming it into place.
- `tocsin restore FILE` validates the snapshot read-only, refuses to run while
  the database is in use, snapshots the database it replaces unless
  `--no-backup` is given, atomically swaps the file and runs any newer
  migrations.
- `tocsin check` runs `PRAGMA integrity_check` read-only and reports the
  schema version, node count and sample count.
- Migration safety: a database recording migrations unknown to the binary is
  refused instead of downgraded, and pending migrations take a pre-migration
  snapshot first (newest five kept); a failed snapshot aborts the upgrade.
- Optional public status page at `/status` (self-contained HTML, no JavaScript,
  30s meta refresh) and a JSON snapshot at `/api/v1/status`; both are cached
  (`public, max-age=15`). The page publishes node names/status and active
  incident titles only, and is off by default. New configuration keys:
  `status.enabled` and `status.title`.
- `tls.acme_staging` switches automatic TLS to Let's Encrypt staging, with a
  separate certificate cache, so DNS and port-80 challenges can be verified
  without production rate limits. Invalid ACME domains (schemes, ports, IP
  addresses, malformed labels) are rejected at startup.
- Fuzz targets for YAML configuration parsing and ingest batch validation, run
  for 20 seconds each in CI; `make fuzz` runs them locally.
- Opt-in 50-node load harness (`make loadtest`) that posts real gzip batches
  over HTTP and reports p50/p95/p99 latency, RSS and database size. Measured
  limits are documented in `docs/performance.md`.
- SQLite tuning: `wal_autocheckpoint=1000`, `journal_size_limit=16 MiB` and an
  hourly `wal_checkpoint(TRUNCATE)` maintenance job. `tocsin check` now
  detects truncated or corrupt databases via the integrity check.
- Release artifacts now include SPDX SBOMs per archive, keyless cosign
  signatures over the checksum file, and SBOM/provenance attestations for
  container images.
- `docs/upgrades.md`: upgrade order, compatibility policy, rollback,
  artifact verification, ACME staging/proxy verification and troubleshooting.

## [0.1.0] - TBD

First tagged release. Will be cut once milestone M0 is verified on Debian,
Ubuntu and a Red Hat-family distribution.

[Unreleased]: https://github.com/n4od/tocsin-server-monitoring/commits/main
[0.1.0]: https://github.com/n4od/tocsin-server-monitoring/releases/tag/v0.1.0
