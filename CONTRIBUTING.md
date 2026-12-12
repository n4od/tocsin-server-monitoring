# Contributing to Tocsin

Thanks for taking the time to contribute. This project is intentionally small
and opinionated; the fastest way to get a change merged is to keep it focused
and tested.

## Before you start

- Read [ROADMAP.md](ROADMAP.md) to see what is in scope for the current
  milestone. Features outside the roadmap are usually better as an issue
  first.
- For anything larger than a bug fix, open an issue describing the problem
  and your proposed approach before writing code.
- By contributing you agree that your changes are licensed under the
  [MIT License](LICENSE).

## Development setup

Requirements:

- Go 1.27 or newer
- `make` (optional, but the targets are convenient)
- Linux for collector integration testing (other platforms compile, but host
  metrics are Linux-first)

```bash
git clone https://github.com/n4od/tocsin-server-monitoring.git
cd tocsin-server-monitoring
make test
make run
```

Useful targets:

| Command | What it does |
|---|---|
| `make test` | Unit tests |
| `make test-race` | Unit tests with the race detector |
| `make cover` | Coverage summary |
| `make vet` | `go vet` |
| `make fmt` | Format the tree |
| `make build` | Build `bin/tocsin` |
| `make run` | Hub + collector on `127.0.0.1:8080` |

The dashboard is embedded from `internal/web/dist`, so a plain `go build`
works without Node. When the Svelte app lands (M2), `make build` will build it
first.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat(ingest): accept gzip batches
fix(config): reject negative retention windows
docs(roadmap): mark M0 complete
test(store): cover migration idempotency
```

Keep the subject under 72 characters, use the imperative mood, and explain
*why* in the body when the change is not obvious.

## Pull request checklist

- [ ] `make fmt-check`, `make vet` and `make test-race` pass
- [ ] New behaviour has tests, including an error path
- [ ] Public behaviour is documented (README, `docs/`, or config reference)
- [ ] `CHANGELOG.md` has an entry under `[Unreleased]`
- [ ] `ROADMAP.md` is updated if a milestone item is completed
- [ ] No secrets, tokens, hostnames or personal data in code, tests or logs
- [ ] The diff is limited to the stated change

Small, reviewable PRs are merged faster than large ones. If a refactor is
needed to make a feature clean, split it into its own PR.

## Code style

- Follow standard Go style; run `gofmt` (the CI enforces it).
- Prefer the standard library. New dependencies need a clear justification in
  the PR description.
- Wrap errors with context: `fmt.Errorf("collect disks: %w", err)`.
- Log at the appropriate level: `Debug` for per-sample detail, `Info` for
  lifecycle events, `Warn` for recoverable degradation, `Error` for something
  an operator must act on.
- Never log tokens, passwords, session IDs or full request bodies.
- Keep functions small enough to test without a running server.

## Testing notes

- Use `t.TempDir()` for SQLite databases; never touch `/var/lib`.
- Tests must not depend on the host's `TOCSIN_*` environment; clear it when
  testing configuration.
- The collector tests skip on non-Linux platforms.
- Prefer table-driven tests for validation and parsing logic.
- Integration tests should use `httptest` rather than binding fixed ports.

## Renaming the module

The canonical import path is `github.com/n4od/tocsin-server-monitoring`.
If you fork or publish under a different account, update it everywhere:

```bash
go mod edit -module github.com/<you>/<repo>
grep -rl 'github.com/n4od/tocsin-server-monitoring' --include='*.go' . \
  | xargs sed -i 's#github.com/n4od/tocsin-server-monitoring#github.com/<you>/<repo>#g'
```

Also update `deploy/install.sh` (`TOCSIN_REPO` default), `.goreleaser.yaml`,
the Docker image name in `docker-compose.yml`, and the release workflow.

## Reporting bugs

Open an issue with:

- Tocsin version (`tocsin version`) and installation method
- OS and architecture (`uname -a`)
- The config file with secrets redacted
- Relevant journal lines (`journalctl -u tocsin --since "1 hour ago"`)
- What you expected and what happened

Security issues must not be filed publicly — see [SECURITY.md](SECURITY.md).
