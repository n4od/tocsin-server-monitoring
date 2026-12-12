# Configuration reference

Tocsin reads configuration from, in order of precedence:

1. built-in defaults
2. a YAML file (`--config`, `/etc/tocsin/config.yaml`, then `./tocsin.yaml`)
3. `TOCSIN_*` environment variables
4. command-line flags (`--listen`, `--data-dir`, `--log-level`, ...)

Unknown YAML keys are rejected. That is deliberate: a typo should fail at
startup, not silently do nothing.

The subcommand normally decides the mode. `tocsin run` uses the `mode` key,
which is what the systemd unit invokes.

## Keys

| Key | Env | Default | Notes |
|---|---|---|---|
| `mode` | `TOCSIN_MODE` | `all-in-one` | `hub`, `agent`, `all-in-one` |
| `data_dir` | `TOCSIN_DATA_DIR` | `/var/lib/tocsin` | Created with mode `0750` |
| `listen` | `TOCSIN_LISTEN` | `127.0.0.1:8080` | Required outside agent mode |
| `public_url` | `TOCSIN_PUBLIC_URL` | empty | Used in generated install commands |
| `log_level` | `TOCSIN_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `log_format` | `TOCSIN_LOG_FORMAT` | `text` | `text` or `json` |
| `tls.enabled` | `TOCSIN_TLS_ENABLED` | `false` | Serve HTTPS |
| `tls.acme` | `TOCSIN_TLS_ACME` | `false` | Obtain a certificate automatically |
| `tls.acme_staging` | `TOCSIN_TLS_ACME_STAGING` | `false` | Use Let's Encrypt staging (verification only) |
| `tls.domain` | `TOCSIN_TLS_DOMAIN` | empty | Required with ACME |
| `tls.email` | `TOCSIN_TLS_EMAIL` | empty | Optional ACME account email |
| `tls.cert_file` | `TOCSIN_TLS_CERT_FILE` | empty | Required without ACME |
| `tls.key_file` | `TOCSIN_TLS_KEY_FILE` | empty | Required without ACME |
| `tls.min_version` | `TOCSIN_TLS_MIN_VERSION` | `1.2` | `1.2` or `1.3` |
| `agent.hub_url` | `TOCSIN_AGENT_HUB_URL` | empty | Required in agent mode |
| `agent.token` | `TOCSIN_AGENT_TOKEN` | empty | Created by `tocsin node add` |
| `agent.interval` | `TOCSIN_AGENT_INTERVAL` | `10s` | Minimum `1s` |
| `agent.request_timeout` | `TOCSIN_AGENT_REQUEST_TIMEOUT` | `15s` | Minimum `1s` |
| `agent.insecure_skip_verify` | `TOCSIN_AGENT_INSECURE_SKIP_VERIFY` | `false` | Testing only |
| `agent.buffer_max_samples` | `TOCSIN_AGENT_BUFFER_MAX_SAMPLES` | `8640` | On-disk outage buffer (24h at 10s) |
| `hub.offline_after` | `TOCSIN_HUB_OFFLINE_AFTER` | `60s` | Silence before a node is marked offline |
| `alerts.evaluate_every` | `TOCSIN_ALERTS_EVALUATE_EVERY` | `15s` | Rule evaluation cadence (5s–1h) |
| `alerts.quiet_hours` | `TOCSIN_ALERTS_QUIET_HOURS` | empty | Local-time window such as `22:00-07:00` |
| `alerts.deadman_url` | `TOCSIN_ALERTS_DEADMAN_URL` | empty | External heartbeat endpoint |
| `alerts.deadman_every` | `TOCSIN_ALERTS_DEADMAN_EVERY` | `60s` | Heartbeat interval (10s–24h) |
| `auth.session_ttl` | `TOCSIN_AUTH_SESSION_TTL` | `168h` (7d) | Absolute browser session lifetime |
| `auth.bootstrap_ttl` | `TOCSIN_AUTH_BOOTSTRAP_TTL` | `24h` | First-run setup token lifetime |
| `auth.login_max_attempts` | `TOCSIN_AUTH_LOGIN_MAX_ATTEMPTS` | `5` | Failures before lockout; `0` disables |
| `auth.login_window` | `TOCSIN_AUTH_LOGIN_WINDOW` | `15m` | Window in which failures are counted |
| `auth.lockout` | `TOCSIN_AUTH_LOCKOUT` | `15m` | How long a locked account/IP waits |
| `retention.raw` | `TOCSIN_RETENTION_RAW` | `48h` | Must be < `retention.minute` |
| `retention.minute` | `TOCSIN_RETENTION_MINUTE` | `720h` (30d) | Must be < `retention.hour` |
| `retention.hour` | `TOCSIN_RETENTION_HOUR` | `8760h` (1y) | Long-term history |
| `status.enabled` | `TOCSIN_STATUS_ENABLED` | `false` | Public read-only `/status` page |
| `status.title` | `TOCSIN_STATUS_TITLE` | `Service status` | Page heading (max 120 characters) |

Durations accept Go syntax (`30s`, `15m`, `48h`, `720h`) or a bare integer,
which is interpreted as seconds. Negative durations are rejected.

Relative paths are resolved against the process working directory; systemd
runs with `/` as the working directory, so use absolute paths there.

## Examples

### Single VPS

```yaml
mode: all-in-one
data_dir: /var/lib/tocsin
listen: 127.0.0.1:8080
log_level: info
log_format: json
```

Reach it through a reverse proxy, or enable built-in TLS:

```yaml
tls:
  enabled: true
  acme: true
  domain: monitor.example.com
  email: admin@example.com
```

ACME needs a DNS A/AAAA record pointing at the host and inbound TCP 80 and
443. The systemd unit grants `CAP_NET_BIND_SERVICE` so it can bind 443 without
running as root.

While validating DNS and firewall rules, set `tls.acme_staging: true` to use
Let's Encrypt's staging CA. Its certificates are not browser-trusted, but the
protocol path is identical and there are no production rate limits. Staging
certificates are cached in `<data_dir>/acme-staging/`, separate from production
certificates. See [upgrades.md](upgrades.md#acme-verification) for the full
checklist and proxy configuration.

### Hub and agents

Hub:

```yaml
mode: hub
data_dir: /var/lib/tocsin
listen: 0.0.0.0:8080
public_url: https://monitor.example.com
tls:
  enabled: true
  acme: true
  domain: monitor.example.com
```

Agent on each monitored server:

```yaml
mode: agent
data_dir: /var/lib/tocsin-agent
agent:
  hub_url: https://monitor.example.com
  token: "tok_..."        # from: tocsin node add NAME
  interval: 10s
```

Run the agent under systemd with the same hardened unit, or as a container
with host mounts. The agent does not need to listen on a port.

### Managing nodes and tokens

Agent tokens live in the hub database, not in the config file. Register a node
on the hub host:

```bash
# Use the service account so SQLite files stay owned by tocsin.
sudo -u tocsin tocsin node add web-1
sudo -u tocsin tocsin node add db-1 --label role=postgres
sudo -u tocsin tocsin node list
```

`node add` prints the token exactly once. Put it in the agent's config as
`agent.token` (or `TOCSIN_AGENT_TOKEN`). To replace a leaked token:

```bash
sudo -u tocsin tocsin node token web-1   # prints a new token, invalidates the old one
```

Remove a node and all of its history:

```bash
sudo -u tocsin tocsin node remove web-1
```

The commands read `/etc/tocsin/config.yaml` for `data_dir`; pass `--config` or
`--data-dir` to use another database. Stop the service first if your filesystem
does not allow concurrent SQLite writers.

### Ingest API

Agents post to `POST /api/v1/ingest` with `Authorization: Bearer tok_...` and,
optionally, `Content-Encoding: gzip`. The body is a batch:

```json
{
  "version": 1,
  "node": {"hostname": "web-1", "os": "linux", "arch": "amd64", "agent_version": "0.2.0"},
  "samples": [{"ts": 1770000000, "cpu_pct": 12.5, "load1": 0.4, "mem_total": 8589934592, "mem_used": 2147483648}]
}
```

Samples with bad timestamps or out-of-range values are rejected individually;
the response reports `inserted`, `duplicate` and `rejected` counts. Retrying a
batch is safe because `(node_id, ts)` is the primary key.

### Behind Caddy or nginx

Keep Tocsin on loopback and let the proxy terminate TLS:

```yaml
mode: all-in-one
listen: 127.0.0.1:8080
tls:
  enabled: false
public_url: https://monitor.example.com
```

Caddy:

```
monitor.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

When running behind a proxy, make sure the proxy forwards `X-Forwarded-For`
or `X-Real-IP`. The login rate limiter trusts the first forwarded hop only
when the direct peer is loopback or a private address, so a same-host or
Docker-network proxy works without letting public clients spoof their address.

### Docker

The image ships `/etc/tocsin/config.yaml` with `listen: 0.0.0.0:8080` and JSON
logs. Override anything with environment variables:

```yaml
services:
  tocsin:
    image: ghcr.io/n4od/tocsin-server-monitoring:latest
    environment:
      TOCSIN_LOG_LEVEL: debug
      TOCSIN_LISTEN: 0.0.0.0:8080
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - tocsin-data:/var/lib/tocsin
```

## Validation rules

Startup fails with a descriptive error when:

- `mode` is not one of the three known values
- `data_dir` is empty
- `listen` is empty in hub or all-in-one mode
- `log_level` or `log_format` is unknown
- agent mode has no `hub_url`
- `agent.interval` or `agent.request_timeout` is below one second
- `agent.buffer_max_samples` is below 100
- `hub.offline_after` is below 10 seconds
- `auth.session_ttl` is below 5 minutes or `auth.bootstrap_ttl` below 1 minute
- `auth.login_max_attempts` is neither `0` (disabled) nor between 3 and 100
- `auth.login_window` or `auth.lockout` is below 10 seconds
- TLS is enabled without either ACME + domain or a certificate/key pair
- `tls.acme_staging` is set without `tls.acme`
- the ACME domain is an IP address, contains a scheme/port/path, lacks a dot,
  or has a malformed DNS label
- `tls.min_version` is not `1.2` or `1.3`
- retention windows are non-positive or not strictly increasing
  (`raw < minute < hour`)
- `alerts.evaluate_every` is outside 5s–1h
- `alerts.deadman_every` is outside 10s–24h
- `alerts.deadman_url` is set but is not an absolute http(s) URL
- `alerts.quiet_hours` is not a valid `HH:MM-HH:MM` window
- `status.title` is longer than 120 characters

## Public status page

The status page is off by default because it publishes node names. Enable it
when you want an unauthenticated, read-only view for users or an external
monitor:

```yaml
status:
  enabled: true
  title: Acme status
```

`GET /status` is a self-contained HTML page (no JavaScript, inline CSS only,
refreshes every 30 seconds). `GET /api/v1/status` returns the same snapshot as
JSON. Both are cached for 15 seconds with
`Cache-Control: public, max-age=15, stale-while-revalidate=60`.

The snapshot contains node names, node status, last report time, and the
severity/title/node/start time of unresolved incidents. Hostnames, labels, OS
details, metrics, incident summaries and captured snapshots stay behind the
dashboard session. Disabled nodes are omitted.

To keep the page private, leave it disabled and put a reverse proxy or an
authenticating tunnel in front of the hub instead.

## Alerting

Rules, incidents, notification channels and maintenance windows are managed
from the dashboard and stored in SQLite. The same settings are evaluated by the
background `internal/alerts` engine, so the `alerts.*` block only controls the
hub-wide cadence and the external heartbeat:

```yaml
alerts:
  evaluate_every: 15s
  quiet_hours: "22:00-07:00"       # local time; incidents still open
  deadman_url: "https://hc-ping.com/xxxx"
  deadman_every: 60s
```

- Rules compare the latest sample against a threshold. Use `for` to require a
  sustained breach, `hysteresis` to widen the recovery band, and `cooldown`
  to stop a resolved rule from reopening immediately.
- Device metrics (`disk_pct`, `net_rx_bps`, `net_tx_bps`, `disk_read_bps`,
  `disk_write_bps`, `disk_read_iops`, `disk_write_iops`) accept a `target`
  (mount, interface or block device). Without one they aggregate: the worst
  mount or the sum of interfaces/devices.
- The built-in `node_offline` rule is always present. It can be disabled or
  retuned but not deleted.
- Quiet hours and maintenance windows skip delivery, not detection: an
  incident is still visible and resolvable in the dashboard.
- The dead-man's switch is a plain `GET` to `alerts.deadman_url` on every
  `deadman_every` tick. Any 2xx is success; the hub identifies itself with
  `X-Tocsin-Hub` when `public_url` is set.

## Inspecting the effective configuration

`tocsin version` prints build metadata. Runtime metadata is available from the
API:

```bash
curl -s http://127.0.0.1:8080/api/v1/meta | jq
```

The effective config path and data directory are logged at startup. Secrets
are never logged.
