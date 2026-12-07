# Roadmap

Tocsin ships in small, verifiable milestones. Each milestone has a version, a
theme and acceptance criteria. A box is only checked when the behaviour is
tested and documented.

**Status legend:** ✅ done · 🔄 in progress · ⬜ planned

---

## v0.1.0 — Foundation (M0) ✅

Theme: a runnable, installable skeleton that is safe to build on.

- [x] Go module, CLI with `hub`, `agent`, `all-in-one`, `run`, `health`,
      `version` commands
- [x] YAML + `TOCSIN_*` env + flag configuration with strict validation
- [x] Structured logging (`text`/`json`), graceful shutdown, request IDs
- [x] Embedded SQLite with WAL, foreign keys and versioned migrations
- [x] Initial schema: nodes, users, sessions, settings, audit log, metrics
      tables, checks
- [x] Host collector: CPU total/per-core, load, RAM/swap, disks, disk I/O,
      network counters, uptime, OS info
- [x] Embedded status dashboard with live health and host snapshot
- [x] `/healthz` and `tocsin health` for Docker/systemd probes
- [x] Security headers, panic recovery, request logging
- [x] Hardened systemd unit and idempotent installer with checksum
      verification
- [x] Multi-stage Dockerfile (distroless, non-root) and Compose file
- [x] GitHub Actions CI (fmt, vet, race tests, lint, cross-build matrix)
- [x] goreleaser config and release workflow (binaries + GHCR image)
- [x] README, ROADMAP, CHANGELOG, CONTRIBUTING, SECURITY, architecture and
      configuration docs

**Exit criteria:** `make test` passes; `tocsin all-in-one` serves a dashboard;
`--help`, `version` and `health` work; a tagged release produces linux/amd64,
linux/arm64 and linux/armv7 archives with checksums.

---

## v0.2.0 — Ingestion and history (M1) ✅

Theme: agents actually report to a hub, and data survives restarts.

- [x] Hub endpoint `POST /api/v1/ingest` with gzip JSON batches and strict
      payload limits
- [x] Per-node bearer tokens stored as SHA-256 hashes and looked up by hash;
      tokens are shown once and can be rotated
- [x] Node enrollment and management with `tocsin node add|list|token|remove`
- [x] Agent spool (bounded, on disk, one file per sample) for hub outages
- [x] Batched inserts inside a single transaction; retry with exponential
      backoff and jitter
- [x] Clock-skew detection and rejection of absurd timestamps
- [x] History API: `GET /api/v1/nodes`, `GET /api/v1/nodes/{id}`,
      `GET /api/v1/nodes/{id}/series`
- [x] Retention work done by a background job (raw 48h, 1m 30d, 1h 1y)
- [x] Rollup job: raw → minute → hour, idempotent and backfills samples that
      arrive after a hub restart
- [x] Offline detection from `last_seen_at`; node status transitions
- [x] Integration tests: two agents isolated on one hub, idempotent replay,
      and data surviving a store reopen

**Exit criteria:** tests verify two agents report to one hub without
cross-contamination; replaying a batch does not duplicate rows; buffered
samples survive a restart and are backfilled into rollups; retention deletes
only expired rows. Manual verification: a live agent on a 2s interval produced
raw points and minute rollups through the public API.

---

## v0.3.0 — Dashboard (M2) ✅

Theme: the UI people will actually screenshot.

- [x] Svelte + Vite + Tailwind app embedded into the binary via `embed.FS`
- [x] Fleet overview: node cards, status, sparklines
- [x] Node detail: CPU, memory, load, disk usage and I/O, network rates
- [x] uPlot time-series with shared cursor and zoom
- [x] SSE live stream from hub to browser (`GET /api/v1/events`)
- [x] Time-range picker wired to rollups (1h raw, 24h/7d minute, 30d hour)
- [x] Empty, loading and error states; mobile layout; keyboard navigation
- [x] Frontend build step in CI and Makefile (`make web`)

**Exit criteria:** Lighthouse performance ≥ 90 on the dashboard; 10-second
live updates; no layout shift; bundle ≤ 250 KB gzipped. Verified end-to-end:
a hub serves the dashboard, SSE pushes fleet updates, and `/api/v1/nodes/{id}/series`
returns I/O (disk and network) rollups.

---

## v0.4.0 — Auth and enrollment (M3) ✅

Theme: safe to expose on the internet.

- [x] First-run admin bootstrap (one-time token printed to the journal)
- [x] argon2id password hashing with tuned parameters
- [x] Session cookies (`HttpOnly`, `Secure`, `SameSite=Lax`) and rotation
- [x] Optional TOTP two-factor authentication
- [x] CSRF tokens on state-changing requests
- [x] Login rate limiting and lockout with audit entries
- [x] Node enrollment UI: name, labels, one-time token, copy-paste installer
- [x] Token rotation and revocation
- [x] Authorization tests, session expiry tests, audit log coverage

**Exit criteria:** a fresh install cannot be administered without completing
bootstrap; tokens are shown once and never logged; brute-force login attempts
are throttled.

---

## v0.5.0 — Alerts and incidents (M4) ✅

Theme: the reason you installed it.

- [x] Rule engine: metric, operator, threshold, `for` duration, severity
- [x] Rules scoped globally, per node, or by label selector
- [x] Hysteresis, cooldown and auto-resolve to prevent flapping
- [x] Incidents with timeline; acknowledge and resolve actions
- [x] Incident snapshots: top processes, disk delta, network spike
- [x] Notification channels: Telegram, Discord, generic webhook
- [x] Test-send button, templated messages, retry with backoff
- [x] Quiet hours and maintenance windows
- [x] Dead-man's-switch heartbeat to an external endpoint

**Exit criteria:** stopping a test agent raises a "node offline" alert within
two intervals and auto-resolves on return; a CPU rule fires only after its
`for` window; duplicate notifications are suppressed.

---

## v0.6.0 — Production hardening (M5) 🔄

Theme: the boring work that makes it trustworthy.

- [x] ACME staging mode, domain validation and proxy-mode docs
- [x] Backup/restore commands for SQLite (`tocsin backup`)
- [x] Migration safety checks and a pre-migration backup
- [x] Public status page at `/status` (read-only, cacheable)
- [x] Load test at 50 nodes × 10s resolution; document the ceiling
- [x] Fuzz tests for ingest payloads and config parsing
- [x] SQLite corruption detection and WAL checkpoint tuning
- [x] SBOM and signed checksums in releases
- [x] Upgrade and rollback guide; compatibility policy

**Exit criteria:** a 24-hour soak test at 50 simulated nodes passes with flat
memory; restore from backup reproduces the dashboard; documented limits match
measurements.

**Before tagging:** run the 24-hour soak (`TOCSIN_LOADTEST_DURATION=24h make
loadtest`) and complete one real-domain ACME issuance via `tls.acme_staging`.

---

## v1.0.0 — Release (M6) ⬜

Theme: something a stranger can adopt in five minutes.

- [ ] Demo mode with synthetic fleet data (`--demo`)
- [ ] Screenshots and a short animated GIF in the README
- [ ] Hosted documentation site (or a polished `docs/` index)
- [ ] Installer tested on Debian, Ubuntu, Rocky and Alma
- [ ] Upgrade path from every 0.x release
- [ ] Security review checklist completed
- [ ] `v1.0.0` tag, release notes, Homebrew formula (optional)

**Exit criteria:** a new user goes from a clean VPS to a working dashboard in
under two minutes; every install path in the README is tested in CI.

---

## Post-1.0 ideas

- Docker container stats per node
- Process explorer with guarded actions and audit trail
- Log tailing and basic search
- HTTP/TCP/systemd check editor in the UI
- Prometheus remote-write and `/metrics` exposition
- Multi-user roles and per-team node visibility
- Mobile push (ntfy, Pushover) templates
- Plugin system for custom collectors

## Explicit non-goals

Tocsin is not an APM, a log aggregation platform, a Kubernetes operator, or a
Prometheus replacement. Keeping the binary small and the setup short is a
feature; proposals that require a second service are usually out of scope.

## How milestones are accepted

1. Behaviour is covered by tests, including one integration test per
   milestone.
2. The change is documented (README, docs, or config reference).
3. `CHANGELOG.md` has an entry under `[Unreleased]`.
4. CI is green on linux/amd64 and linux/arm64.
5. The roadmap checkboxes and status are updated in the same PR.
