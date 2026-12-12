# Upgrades, rollback and compatibility

Tocsin is pre-1.0, so interfaces can still change. This page is the contract for
a safe upgrade: what is stable, how to move between versions, and how to get
back if something goes wrong.

## Compatibility policy

| Surface | Guarantee |
|---|---|
| HTTP wire protocol | The hub accepts agent batches from protocol v1 through the current version (v2). Upgrade hubs before agents. |
| Dashboard API | Unversioned `/api/v1/...` responses may add fields in a minor release; existing fields keep their meaning until a major version. |
| Configuration | YAML keys are strict: an unknown key is an error, not a silent typo. New keys are optional with documented defaults. |
| Database schema | Migrations run forward only. A database that records a migration newer than the binary is refused rather than downgraded. |
| Restore | `tocsin restore` accepts any snapshot whose schema is not newer than the binary, and migrates older snapshots forward. |
| CLI | Commands and flags shown in `tocsin help` are stable within a minor release. |

Pre-1.0 releases may still break these rules when necessary; the changelog
calls it out. Pin a version in production and upgrade deliberately.

## Before every upgrade

1. Read the `CHANGELOG.md` entry for the target version.
2. Take an online backup while the hub keeps running:

   ```bash
   sudo -u tocsin tocsin backup --data-dir /var/lib/tocsin
   ```

   The default destination is `/var/lib/tocsin/backups/`, named with a UTC
   timestamp. Copy it off the host if the upgrade is significant.
3. Check the current database:

   ```bash
   sudo -u tocsin tocsin check --data-dir /var/lib/tocsin
   ```

   It runs `PRAGMA integrity_check` read-only and prints the schema version,
   node count and sample count.
4. Keep the previous binary. The installer writes to a fixed path, so copy it
   aside (`cp /usr/local/bin/tocsin /usr/local/bin/tocsin.prev`) or note the
   release tag you can reinstall.

## Upgrading

Hub first, then agents — the current hub accepts older agent protocol
versions, but an older hub rejects a newer agent.

```bash
# Hub
sudo systemctl stop tocsin
sudo /path/to/install.sh          # or replace /usr/local/bin/tocsin
sudo systemctl start tocsin
sudo tocsin health

# Each agent, one at a time
sudo systemctl stop tocsin-agent
sudo /path/to/install.sh
sudo systemctl start tocsin-agent
```

On startup the hub:

1. Opens the database and reads the highest applied migration.
2. Refuses to start if that migration is unknown to the binary (a downgrade).
3. If migrations are pending, writes `backups/pre-migration-*.db` before
   touching the schema. The newest five snapshots are kept.
4. Aborts the upgrade if the snapshot cannot be written.
5. Applies migrations in a transaction and starts serving.

Watch `journalctl -u tocsin -f` during the first start. A successful start logs
the schema version; a failed migration leaves the pre-migration snapshot in
place and exits non-zero.

`tocsin check` after the upgrade should report the new schema version.

## Rolling back

Rollback means restoring the pre-upgrade database, not just the old binary:
the previous binary cannot open a schema it does not know.

```bash
sudo systemctl stop tocsin

# Reinstall the previous binary first.
sudo cp /usr/local/bin/tocsin.prev /usr/local/bin/tocsin

# Then restore the snapshot taken before the upgrade.
sudo -u tocsin tocsin restore --force /var/lib/tocsin/backups/pre-migration-20261207T030000Z.db

sudo systemctl start tocsin
sudo tocsin health
```

`restore` verifies the snapshot with `PRAGMA integrity_check`, refuses to run
while WAL/SHM files indicate the database is in use, snapshots the database it
replaces to `backups/pre-restore-*.db` unless `--no-backup` is passed, and swaps
the file atomically before applying any migrations the snapshot predates.

If the hub will not start after a rollback, run:

```bash
sudo -u tocsin tocsin check --data-dir /var/lib/tocsin
```

It prints the schema version the binary sees without modifying anything.

## Verifying release artifacts

Every release publishes:

- `tocsin_<version>_<os>_<arch>.tar.gz` archives
- `tocsin_<version>_checksums.txt` (SHA-256)
- `tocsin_<version>_checksums.txt.sigstore.json` (cosign keyless signature)
- `*.sbom.json` SPDX documents (one per archive)

Checksum:

```bash
sha256sum -c tocsin_0.6.0_checksums.txt
```

Signature (requires [cosign](https://docs.sigstore.dev/cosign/installation/)):

```bash
cosign verify-blob \
  --certificate-identity-regexp 'https://github.com/n4od/tocsin-server-monitoring/.github/workflows/release.yml@refs/tags/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle tocsin_0.6.0_checksums.txt.sigstore.json \
  tocsin_0.6.0_checksums.txt
```

SBOM:

```bash
syft convert tocsin_0.6.0_linux_amd64.tar.gz.sbom.json -o table
# or inspect the JSON directly
jq '.packages[] | {name, version}' tocsin_0.6.0_linux_amd64.tar.gz.sbom.json
```

Container images on `ghcr.io/n4od/tocsin-server-monitoring` carry SBOM and provenance
attestations; inspect them with
`docker buildx imagetools inspect ghcr.io/n4od/tocsin-server-monitoring:<version>`.

## ACME verification

Built-in ACME uses Let's Encrypt via Go's `autocert`. It needs:

- a DNS `A`/`AAAA` record for `tls.domain` pointing at this host
- inbound TCP **80** for the HTTP-01 challenge (and **443** for the hub)
- no other process bound to port 80
- the listener reachable from the public internet; a proxy in front of port 80
  must forward `/.well-known/acme-challenge/` to the hub

Validate the setup against Let's Encrypt **staging** first. Staging issues real
certificates from a test CA, so the shape of the request is identical without
production rate limits:

```yaml
tls:
  enabled: true
  acme: true
  acme_staging: true
  domain: monitor.example.com
  email: admin@example.com
```

```bash
sudo systemctl restart tocsin
journalctl -u tocsin -n 50 --no-pager
```

A successful issue logs `automatic TLS enabled` and the certificate appears in
`/var/lib/tocsin/acme-staging/monitor.example.com`. Browsers will warn about the
staging CA — that is expected. Confirm the certificate subject:

```bash
openssl s_client -connect monitor.example.com:443 -servername monitor.example.com </dev/null 2>/dev/null |
  openssl x509 -noout -subject -issuer -dates
```

Then switch back:

```yaml
tls:
  acme_staging: false
```

Restart. The production certificate is cached separately in
`/var/lib/tocsin/acme/`, so a staging certificate is never reused by mistake.

If issuance fails, check in this order:

| Symptom | Likely cause |
|---|---|
| `acme http listener stopped` | Port 80 is taken or blocked; check `ss -ltnp :80` and the firewall |
| `acme: cannot solve challenge` | DNS does not resolve to this host, or a proxy does not forward the challenge path |
| Certificate is for the wrong name | `tls.domain` and the `Host` header disagree; use one bare hostname |
| Repeated rate-limit errors | You are using production while testing; set `acme_staging: true` |

### ACME behind a proxy

If you terminate TLS at Caddy, nginx or a load balancer, leave `tls.enabled:
false` and keep the hub on loopback:

```yaml
listen: 127.0.0.1:8080
public_url: https://monitor.example.com
```

Caddy obtains certificates itself and forwards the original scheme:

```caddyfile
monitor.example.com {
    reverse_proxy 127.0.0.1:8080 {
        header_up X-Forwarded-Proto {scheme}
    }
}
```

nginx:

```nginx
server {
    listen 443 ssl http2;
    server_name monitor.example.com;
    # ssl_certificate ...; ssl_certificate_key ...;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;   # SSE
        proxy_read_timeout 1h;
    }
}
```

The hub trusts `X-Forwarded-For` only when the direct peer is loopback or a
private address, and it marks session cookies `Secure` when
`X-Forwarded-Proto: https` is present. Do not expose the hub's plain HTTP
listener directly to the internet.

## Troubleshooting a failed upgrade

| Symptom | Meaning | Action |
|---|---|---|
| `database schema version N is newer than this binary supports M` | Downgrade attempt | Restore the pre-upgrade snapshot with the older binary |
| `apply migrations: ...` | A migration failed; the transaction rolled back | Keep the pre-migration snapshot, report the error, restore if needed |
| `pre-migration backup: ...` | The snapshot could not be written | Free disk space and fix permissions; the hub refuses to migrate without a backup |
| `database is in use` during restore | WAL/SHM files exist or the hub is running | Stop the service and retry |
| Hub starts but agents fail with 401 | Token rotated or agent config is stale | Re-enrol with `tocsin node add` and update the agent |
| Agents fail with `unsupported version` | Agent is newer than the hub | Upgrade the hub first |
