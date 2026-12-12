# Tocsin

**Know when your servers are in trouble — and why.**

Tocsin is a free, open-source way to keep an eye on your servers. It watches
CPU, memory, disk and network, keeps a history of what happened, and messages
you (Telegram, Discord or a webhook) when something looks wrong.

Everything is in **one small program**. There is no database server to install
and nothing else to run. You can be up and running in a couple of minutes.

![Tocsin fleet dashboard](docs/banner.png)

[![CI](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/ci.yml/badge.svg)](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/ci.yml)
[![Release](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/release.yml/badge.svg)](https://github.com/n4od/tocsin-server-monitoring/actions/workflows/release.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](go.mod)

> **Current version: v0.6.0.** Tocsin works well for a handful to a few dozen
> servers. It is not yet mature enough to be your *only* monitoring system.

---

## Features

- **One program, one command.** `hub`, `agent` and `all-in-one` modes ship in a
  single static binary — no database server, no runtime, no agent packages.
- **Watch many servers from one dashboard.** CPU, memory, load, disks, disk I/O,
  network traffic, uptime and the busiest processes.
- **History that lasts.** Raw samples for 48 hours, minute rollups for 30 days,
  hourly rollups for a year — all in an embedded SQLite file.
- **Live charts.** A Svelte dashboard with a fleet overview and per-server
  history for the last hour, day, week or month.
- **Alerts that do something.** Threshold rules with `for` windows, hysteresis
  and cooldowns; incidents with a timeline and captured context; notifications
  to Telegram, Discord or any webhook.
- **Quiet hours and maintenance windows**, so a 3am reboot doesn't page you.
- **Safe by default.** Argon2id passwords, cookie sessions, CSRF protection,
  optional TOTP two-factor, login rate limiting and an audit log. Agent tokens
  are stored only as hashes.
- **Easy operations.** Online backup/restore, integrity checks, automatic
  pre-migration snapshots, a health endpoint and graceful shutdown.
- **Optional public status page** at `/status` for users or external monitors.
- **Ships everywhere.** Docker image, hardened systemd unit, one-line installer,
  multi-arch builds, signed checksums and SBOMs.
- **Tested.** Race-tested unit tests, fuzz targets for config and ingest, and a
  50-node load harness.

---

## What you need

- A server or VPS to run the dashboard — any cheap one works, and it can
  monitor itself.
- An agent on each server you want to watch. Agents run on Linux (Ubuntu,
  Debian, Rocky, Alma, Fedora and similar systemd-based distributions).
- Nothing else. Docker is optional.

You do **not** need to know how to code to use Tocsin.

## Pick how to install

| Your situation | Use |
|---|---|
| Easiest, any system | [Docker](#option-1--docker-easiest) |
| A normal server (Ubuntu, Debian, Rocky…) | [One-line installer](#option-2--one-line-installer-recommended) |
| You want to build it yourself | [From source](#option-3--from-source) |

### Option 1 — Docker (easiest)

Run this on the computer that will show the dashboard:

```bash
docker run -d --name tocsin -p 127.0.0.1:8080:8080 -v tocsin-data:/var/lib/tocsin ghcr.io/n4od/tocsin-server-monitoring:latest
```

Done. Now jump to [Open the dashboard](#open-the-dashboard).

### Option 2 — One-line installer (recommended)

Run this on your server:

```bash
curl -fsSL https://raw.githubusercontent.com/n4od/tocsin-server-monitoring/main/deploy/install.sh | sudo bash
```

The installer downloads the latest release, checks it, creates a `tocsin` user,
writes the config, and starts the service.

![One-command install](docs/install.png)

> **This needs systemd** (the service manager on Ubuntu, Debian, Rocky, Alma…).
> If you instead see *"System has not been booted with systemd"*, see
> [Troubleshooting](#troubleshooting).

Check it is running:

```bash
sudo systemctl status tocsin
```

Now jump to [Open the dashboard](#open-the-dashboard).

### Option 3 — From source

You need **Go 1.27 or newer**.

```bash
git clone https://github.com/n4od/tocsin-server-monitoring.git
cd tocsin-server-monitoring
make run
```

`make run` builds and starts everything on `http://127.0.0.1:8080` using a local
data folder, so nothing is installed system-wide. Press `Ctrl+C` to stop it.

## Open the dashboard

Open this in your browser:

```
http://127.0.0.1:8080
```

The first time, you need a **one-time setup token**. It is printed when Tocsin
starts. Get it like this, depending on how you installed:

```bash
# Docker
docker logs tocsin 2>&1 | grep "setup token"

# One-line installer (systemd)
sudo journalctl -u tocsin | grep "setup token"

# From source
# it is printed in the terminal where you ran "make run"
```

Paste the token (it starts with `setup_`), choose a username, and pick a
password of at least 10 characters. You are now the administrator.

## Watch another server

Your dashboard can monitor many servers. On each server you want to watch, you
install a small "agent" that reports back to the dashboard.

**On the dashboard:**

1. Click **enrol node**.
2. Give the server a name (for example `web-1`).
3. Copy the config it shows you — the token is shown **only once**.

**On the server you want to watch:**

1. Install Tocsin the same way as above.
2. Open the config file and replace it with what you copied:

   ```bash
   sudo nano /etc/tocsin/config.yaml
   ```

   ```yaml
   mode: agent
   data_dir: /var/lib/tocsin

   agent:
     hub_url: https://monitor.example.com   # the address of your dashboard
     token: "tok_..."                        # the token from the dashboard
     interval: 10s
   ```

3. Restart the agent:

   ```bash
   sudo systemctl restart tocsin
   ```

The server appears in the dashboard within a few seconds.

> Prefer the command line? On the dashboard server run
> `sudo -u tocsin tocsin node add web-1` — it prints the token to paste into the
> agent config.

## How it works

Tocsin is two small pieces that ship in the same binary:

- **Agent** — runs on every server you want to watch. It collects CPU, memory,
  disk and network, and sends them to the hub.
- **Hub** — receives the data, stores the history in one SQLite file, runs the
  alert rules, and serves the dashboard.

On a single server, `all-in-one` runs both together. With more servers, run the
hub on one machine and the agent everywhere else.

![How Tocsin works: agents report to the hub, which stores history and sends alerts](docs/architecture.png)

## What's inside the dashboard

- **Fleet** — every server at a glance, with live CPU, memory, load and I/O.
- **A server's page** — history charts for the last hour, day, week or month,
  plus the context behind a spike.
- **Alerts** — rules like "CPU over 90% for 5 minutes"; incidents with a
  timeline; Telegram, Discord and webhook notifications.
- **Account** — password and optional two-factor (TOTP) login.

## Configuration

Tocsin reads its settings from `/etc/tocsin/config.yaml` (or `./tocsin.yaml`,
or the path you pass with `--config`).

Every setting can also be set with a `TOCSIN_*` environment variable, and
command-line flags win over both. A tiny example:

```yaml
mode: all-in-one        # hub | agent | all-in-one
data_dir: /var/lib/tocsin
listen: 127.0.0.1:8080
log_level: info
log_format: text
```

Modes, in plain words:

- `all-in-one` — dashboard **and** collect this machine's metrics (best for one
  server).
- `hub` — dashboard only; other servers send their metrics here.
- `agent` — collect metrics and send them to a hub; no dashboard.

The full list of settings is in
[docs/configuration.md](docs/configuration.md).

## Troubleshooting

**`System has not been booted with systemd as init system`**

The installer needs systemd to start the service, but this machine doesn't use
it (this happens in Docker containers, WSL, and some LXC hosts). The program is
still installed — just start it by hand. This runs it in the background and
writes logs to `/var/lib/tocsin/tocsin.log`:

```bash
sudo -u tocsin nohup /usr/local/bin/tocsin run --config /etc/tocsin/config.yaml >/var/lib/tocsin/tocsin.log 2>&1 &

sudo tail -f /var/lib/tocsin/tocsin.log   # watch it start; the setup token is here
```

**I can't open the dashboard from another computer**

By default Tocsin only listens on the local machine (`127.0.0.1`). To reach it
from elsewhere you must either use a reverse proxy (recommended) or make it
listen on all addresses. Only do this if the network is private, because plain
HTTP is not encrypted:

```bash
sudo sed -i 's/^listen: .*/listen: 0.0.0.0:8080/' /etc/tocsin/config.yaml
# then restart the service (or the manual command above)
```

For anything reachable from the internet, please set up HTTPS — see the
[TLS settings](docs/configuration.md) or put Caddy/nginx in front.

**Where are the logs?**

```bash
sudo journalctl -u tocsin -f         # if you used the installer
docker logs -f tocsin                # if you used Docker
tail -f /var/lib/tocsin/tocsin.log   # if you started it by hand
```

**I lost the setup token**

It is printed again every time Tocsin starts, until you create the first
account. Restart the service and read the logs.

## Security note

Tocsin protects the dashboard with a password (and optional 2FA), but the
default setup talks plain HTTP on `127.0.0.1`. **Do not expose it directly to
the internet without HTTPS.** Terminate TLS with the built-in ACME support or a
reverse proxy like Caddy or nginx.

Found a vulnerability? Please read [SECURITY.md](SECURITY.md).

## Learn more

- [docs/architecture.md](docs/architecture.md) — how it works underneath
- [docs/configuration.md](docs/configuration.md) — every setting
- [docs/upgrades.md](docs/upgrades.md) — upgrading and rollback
- [docs/performance.md](docs/performance.md) — capacity and limits
- [ROADMAP.md](ROADMAP.md) — what is done and what is next
- [CHANGELOG.md](CHANGELOG.md) — what changed
- [CONTRIBUTING.md](CONTRIBUTING.md) — how to help

## Development

```bash
make test        # unit tests
make test-race   # unit tests with the race detector
make fmt         # format the Go code
make build       # build bin/tocsin
make run         # run the hub + collector on :8080
make web         # rebuild the dashboard (needs Node.js)
```

## Author

**Naod Yeshiwas** — [N4od (https://github.com/n4od)](https://github.com/n4od)

## License

[MIT](LICENSE) © 2026 Naod Yeshiwas.
