# AGENTS.md

Tocsin is a Go 1.27 single-binary Linux monitoring hub/agent. Product and
milestone context lives in `README.md`, `ROADMAP.md`, `docs/architecture.md`
and `docs/configuration.md`; this file records the working rules that are easy
to get wrong.

## Commands

- If `go` is missing from `PATH` in this container: `export PATH=/usr/local/go/bin:$PATH`.
- Full local gate before handing work back:
  `make fmt-check && make vet && make lint && make test-race`.
- `make build` → `bin/tocsin` (version/commit/date injected with ldflags).
- `make run` → all-in-one on `127.0.0.1:8080`, database in `./tmp/data`.
- Focused test: `go test -run TestName ./internal/store` (or `go test ./internal/server -run TestIngest`).
- `make lint` requires `golangci-lint` installed; CI uses the latest v2 build.
- `make fmt` is `gofmt -w .`; CI fails on any unformatted file.

## Architecture boundaries

- Entrypoint/wiring: `cmd/tocsin/main.go`. Modes: `hub`, `agent`, `all-in-one`,
  plus `run` (uses config `mode`), `node`, `health`, `version`.
- `hub` runs HTTP + SQLite + maintenance. `agent` runs collector → on-disk
  spool → HTTP upload. `all-in-one` auto-registers the local host and writes
  samples directly through `store.Ingest` (no loopback HTTP).
- Agent wire format and validation live in `internal/ingest`; bump
  `ingest.Version` for breaking payload changes.
- `POST /api/v1/ingest` uses bearer tokens (`tok_…`, only SHA-256 hashes are
  stored), optional gzip, and 8 MiB compressed/decompressed caps.
- SQLite uses WAL and intentionally **one connection**
  (`SetMaxOpenConns(1)`). Do not add code that assumes concurrent writers.
- Migrations are embedded from `internal/store/migrations/NNNN_name.sql`,
  sorted lexically and applied at startup. Never edit an applied migration;
  add a new file.
- History is unix seconds; bytes for sizes. Raw samples plus `samples_1m` and
  `samples_1h` rollups. Retention defaults: raw 48h, minute 30d, hour 1y.
- `internal/maintenance` runs presence, rollup and retention jobs. Rollups
  backfill from the last completed bucket, so samples uploaded after hub
  downtime must still land in history.
- The dashboard is a Svelte 5 + Vite + Tailwind app in `web/src`; `make web`
  (or `npm ci && npm run build` in `web/`) regenerates the embedded assets in
  `internal/web/dist`. Do not hand-edit `dist`. The CSP allows no inline
  `<script>`, so keep JavaScript in the bundle.

## Invariants and gotchas

- Config precedence: defaults → YAML → `TOCSIN_*` → flags. Unknown YAML keys
  are rejected. An integer duration is seconds. `config.Load("")` checks
  `/etc/tocsin/config.yaml` then `tocsin.yaml`.
- Agent mode validation requires `agent.hub_url` and `agent.token`.
- The dashboard and read APIs require a session (M3); ingest keeps bearer
  tokens. Keep the default listener on loopback unless TLS is terminated in
  front, and never describe plain HTTP as safe to expose.
- Dashboard auth lives in `internal/server/auth.go` (handlers, middleware,
  cookies, CSRF) and `internal/server/admin.go` (enrollment, rotation,
  audit). Session tokens and agent tokens are stored as SHA-256 hashes only.
  CSRF is a synchronizer token per session (`X-CSRF-Token`), required on
  unsafe methods; login and setup also enforce a same-origin `Origin` check.
- `tocsin node add|list|token|remove` opens SQLite directly. On a real install
  run these as `sudo -u tocsin …` so root-owned WAL/SHM files do not break the
  service. Tokens are printed once; `node token` rotates them.
- Route registration uses Go 1.22 `ServeMux` patterns. Keep the `/api/`
  catch-all method-scoped (`GET /api/`); an all-method `/api/` conflicts with
  `GET /` and panics at startup.
- The canonical module path is `github.com/n4od/tocsin-server-monitoring` and
  the repo/image slug is `n4od/tocsin-server-monitoring`; the product/binary
  name stays `tocsin`. Renaming again touches `go.mod`, Makefile,
  `.goreleaser.yaml`, `deploy/Dockerfile`, `deploy/install.sh`, workflows and
  docs — follow `CONTRIBUTING.md` rather than editing one file.
- Release archives must stay `tocsin_<ver>_linux_<arch>.tar.gz` with
  `tocsin_<ver>_checksums.txt`; `deploy/install.sh` depends on those exact
  names. Tags matching `v*` trigger goreleaser + GHCR publishing.
- Docker image is distroless/non-root, config baked at
  `/etc/tocsin/config.yaml`, healthcheck uses `tocsin health`.
- Tests use `t.TempDir()` and `httptest`; never touch `/var/lib/tocsin` or bind
  fixed ports. Config tests must keep clearing inherited `TOCSIN_*` vars.
- The collector test is Linux-only and skips elsewhere, but `CGO_ENABLED=0
  GOOS=darwin GOARCH=arm64 go build ./cmd/tocsin` must still compile.
- Do not stop test servers with `pkill -f`: it can match and kill the invoking
  shell. Record the PID and `kill` it.
