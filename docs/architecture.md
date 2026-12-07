# Architecture

This document explains how Tocsin is put together and why. It is the place to
look before changing the storage layer, adding an endpoint or implementing a
roadmap milestone.

## Goals

1. **One binary.** Hub, agent and all-in-one modes ship in the same static
   executable. No runtime, no external database, no package repository.
2. **Boring operations.** SQLite with WAL, systemd, graceful shutdown,
   checksum-verified upgrades.
3. **A small, honest footprint.** Tens of megabytes of RAM and a few hundred
   megabytes of disk per node per year at the default retention.
4. **Fleet first.** The hub models many nodes from the beginning, even though
   the first release runs them in one process.

Non-goals are listed in [ROADMAP.md](../ROADMAP.md).

## Process model

```
tocsin hub        ── HTTP server + storage + (later) alert engine
tocsin agent      ── collector loop + uploader
tocsin all-in-one ── both, in one process, sharing the store
tocsin run        ── reads `mode` from the config file (systemd entrypoint)
tocsin health     ── loopback probe against /healthz
```

The mode is chosen by the subcommand, except `run`, which uses the config.
Overriding the mode on the command line prints a notice to stderr so operators
are not surprised.

### Startup sequence

1. Resolve configuration (defaults → file → env → flags) and validate.
2. Create the data directory (`0750`).
3. Open SQLite, apply pending migrations in a transaction each.
4. Start the collector goroutine (agent/all-in-one).
5. Start the HTTP server (hub/all-in-one).
6. Block until `SIGINT`/`SIGTERM`, then shut the server down with a 10-second
   grace period.

## Packages

| Package | Responsibility |
|---|---|
| `internal/config` | Load, merge, validate configuration |
| `internal/collector` | Read host metrics, compute CPU deltas |
| `internal/agent` | Collection loop, on-disk spool and uploader |
| `internal/auth` | Agent tokens, argon2id, TOTP, sessions, bootstrap tokens |
| `internal/ingest` | Agent-to-hub wire format and validation |
| `internal/store` | SQLite handle, migrations, queries, rollups, retention |
| `internal/maintenance` | Presence, rollup and retention background jobs |
| `internal/server` | HTTP routes, middleware, TLS, JSON |
| `internal/web` | Embedded dashboard assets |
| `internal/version` | Build metadata injected by ldflags |
| `internal/logging` | `slog` handler construction |

Dependencies point inward: `server` depends on `store` and `agent`; `agent`
depends on `collector` and `ingest`; `store` depends on `ingest` for the wire
type but not on HTTP; `maintenance` depends only on `store`. There are no
import cycles and no global mutable state apart from the default logger.

## Data flow (target design)

```
collector ──snapshot──► agent ──batch (gzip JSON)──► hub ingest
                                                       │
                                          ┌────────────┴───────────┐
                                          ▼                        ▼
                                    SQLite samples           in-memory fan-out
                                          │                        │
                                    rollup jobs               SSE subscribers
                                          │                        │
                                          ▼                        ▼
                                    history API  ◄──────────  dashboard
```

The agent samples every `agent.interval` (default 10s). Samples are buffered as
individual files, batched, compressed and posted to the hub with a per-node
bearer token. On failure the agent keeps a bounded on-disk spool and retries
with exponential backoff and jitter. The hub assigns `(node_id, ts)` as the
primary key, so retries are naturally idempotent.

The hub writes each batch in a single transaction. A background job
aggregates raw samples into minute and hour rollups and deletes rows outside
their retention window: raw 48h, minute 30d, hour 1y. The rollup window starts
at the last completed bucket, so samples uploaded after a hub outage are
backfilled rather than lost.

## Storage

SQLite in WAL mode with one connection. One writer avoids `SQLITE_BUSY`
storms; at the target fleet size (tens of nodes at 10s resolution) the write
volume is tiny. The schema uses narrow, indexed tables and `WITHOUT ROWID`
for composite-key sample tables.

Core tables:

| Table | Purpose |
|---|---|
| `nodes` | Registered agents, token hash, status, last seen |
| `samples` | Per-node CPU/load/memory/uptime point |
| `disk_samples` | Per-mount usage point |
| `net_samples` | Per-interface cumulative counters and throughput |
| `disk_io_samples` | Per-device read/write bytes, ops, IOPS and throughput |
| `checks` / `check_results` | HTTP/TCP/systemd checks |
| `users`, `sessions` | Dashboard identity |
| `settings`, `audit_log` | Runtime settings, operator actions |
| `schema_migrations` | Applied migration versions |
| `samples_1m`, `samples_1h` | CPU/load/memory rollups |
| `disk_samples_1m`, `disk_samples_1h` | Filesystem usage rollups |
| `net_samples_1m`, `net_samples_1h` | Network throughput rollups |
| `disk_io_samples_1m`, `disk_io_samples_1h` | Block-device throughput rollups |

Rough sizing: one sample row is ~80 bytes, plus one disk, one network and one
block-device row. At 10s resolution that is about 8,640 samples/node/day, or
roughly 1 GB/node/year before rollups; retention keeps raw data at 48h and
long-term data in minute/hour rollups. The exact figure is measured in M5 and
documented.

### Migrations

Migrations are embedded SQL files named `NNNN_description.sql`, sorted
lexically, applied once inside a transaction and recorded in
`schema_migrations`. Never edit an applied migration; add a new one. A
pre-migration backup is on the M5 roadmap.

## HTTP surface

Current:

| Method | Path | Notes |
|---|---|---|
| GET | `/healthz` | DB ping, version, uptime, schema |
| GET | `/api/v1/meta` | Build and runtime metadata |
| GET | `/api/v1/host` | Latest local snapshot (agent modes); session auth |
| POST | `/api/v1/ingest` | Agent batches, bearer token, optional gzip |
| GET | `/api/v1/nodes` | Fleet list with latest sample; session auth |
| POST | `/api/v1/nodes` | Enrol a node, return a one-time token; session + CSRF |
| GET | `/api/v1/nodes/{id}` | One node and its latest sample; session auth |
| GET | `/api/v1/nodes/{id}/series` | Raw/1m/1h history for a time range; session auth |
| POST | `/api/v1/nodes/{id}/token` | Rotate the agent token; session + CSRF |
| DELETE | `/api/v1/nodes/{id}` | Remove a node and its history; session + CSRF |
| GET | `/api/v1/events` | SSE fleet updates (live stream); session auth |
| GET | `/api/v1/audit` | Recent security audit entries; session auth |
| GET | `/api/v1/auth/status` | Setup/session state and CSRF token |
| POST | `/api/v1/auth/setup` | First-run administrator bootstrap |
| POST | `/api/v1/auth/login` | Password (+ optional TOTP) sign-in |
| POST | `/api/v1/auth/logout` | Destroy the current session; session + CSRF |
| POST | `/api/v1/auth/password` | Change password, rotate session; session + CSRF |
| POST | `/api/v1/auth/totp/start` | Begin TOTP enrollment; session + CSRF |
| POST | `/api/v1/auth/totp/enable` | Confirm and enable TOTP; session + CSRF |
| POST | `/api/v1/auth/totp/disable` | Disable TOTP; session + CSRF |
| GET | `/` | Embedded dashboard (public shell; APIs are protected) |

Planned: rules, incidents, channels.

Middleware order is recover → access log → security headers → routes.
Security headers include a strict CSP that only allows same-origin scripts and
styles; inline scripts are not used. Every response carries a request ID that
also appears in the log line, which makes correlating a browser error with a
journal entry trivial.

## Alert engine (design)

The evaluator runs on a ticker (default 15s), independent of ingestion. Each
rule keeps a small state machine:

```
inactive ──threshold crossed──► pending (for N)
pending  ──still crossed──────► firing ──notify──► incident open
pending  ──recovered──────────► inactive
firing   ──recovered──────────► resolved ──notify──► incident closed
```

Hysteresis and cooldowns prevent flapping. Notification delivery is retried
with backoff and recorded per channel. On firing, the hub captures an incident
snapshot: top processes, disk utilisation deltas and a short window of
network/CPU samples. That snapshot is what makes the incident view useful
after the fact.

A dead-man's switch sends a periodic heartbeat to an external endpoint so the
absence of Tocsin is itself detectable.

## Security model

- Agents authenticate with a random token; only its SHA-256 hash is stored.
- Tokens are shown once at enrollment and can be rotated or revoked.
- Dashboard auth uses argon2id and server-side sessions. Cookies are
  `HttpOnly`, `Secure` (when TLS is on) and `SameSite=Lax`; state-changing
  requests require a CSRF token.
- Login attempts are rate limited per IP and per account.
- The collector never shells out; it only reads `/proc`, `/sys` and
  filesystem metadata.
- The systemd unit runs unprivileged with a read-only filesystem apart from
  its state directory, a syscall filter and only `CAP_NET_BIND_SERVICE`.

## Failure modes and decisions

| Failure | Behaviour |
|---|---|
| Hub restarts | WAL survives; agents retry; batches are idempotent |
| Agent offline | Buffer grows to a bounded limit, then oldest samples drop |
| Database locked | 5s busy timeout; a single writer prevents contention |
| Disk full | Inserts fail; the hub logs an actionable error and keeps serving |
| Certificate expiry | Built-in ACME renews; proxy mode is the operator's job |
| Hub host dies | External heartbeat detects silence (M4) |

Key trade-offs:

- **SQLite over Postgres** keeps the install to one binary. It caps write
  throughput; the measured ceiling and a migration path are documented in M5.
- **SSE over WebSockets** is simpler, proxies well and is sufficient for
  one-way live updates.
- **Pure Go SQLite** makes cross-compilation trivial at a small CPU cost.
- **Server-rendered README/dashboard assets** keep the first release simple;
  the Svelte app arrives in M2 with a real build pipeline.
