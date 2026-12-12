# Security Policy

## Supported versions

Tocsin is pre-1.0. Security fixes land on the latest release only.

| Version | Supported |
|---|---|
| 0.2.x | ✅ |
| 0.1.x | ❌ |

## Reporting a vulnerability

**Do not open a public issue for a security problem.**

Use GitHub's private vulnerability reporting on the repository:

<https://github.com/n4od/tocsin-server-monitoring/security/advisories/new>

Please include:

- affected version and commit
- a description of the issue and its impact
- reproduction steps or a proof of concept
- any suggested mitigation

You can expect an acknowledgement within 72 hours and a status update within
seven days. Please give us a reasonable window to ship a fix before public
disclosure; coordinated disclosure is appreciated.

## Threat model

Tocsin is a self-hosted tool. Its main trust boundaries are:

1. **Browser → hub.** Authentication, sessions, CSRF and authorization.
2. **Agent → hub.** Agent authenticity, replay protection, payload limits.
3. **Hub → host.** The collector reads `/proc`, `/sys` and filesystem
   metadata; it must never execute user-controlled commands.
4. **Hub → notification providers.** Outbound HTTPS only to configured
   endpoints.

## Known limitations (v0.2.0)

- **The dashboard and read APIs have no interactive authentication yet.**
  Auth is milestone M3 (v0.4.0). Until then, bind to `127.0.0.1` (the
  default) and do not expose the port to the internet. Put it behind a
  reverse proxy with authentication if you must reach it remotely. The agent
  ingest endpoint is authenticated, but the rest of the API is not.
- TLS is optional. Use built-in ACME or a reverse proxy for any non-loopback
  deployment; agent tokens travel in a bearer header and must not cross plain
  HTTP.
- The service runs as a dedicated unprivileged user. It needs read access to
  host metrics but no write access outside its state directory.
- Ingest batch size is capped, but there is no global per-token rate limit.
  A leaked token can fill the raw retention window until it is rotated with
  `tocsin node token NAME`.

## Hardening checklist for operators

- Run behind TLS; never expose plain HTTP beyond loopback.
- Keep `ProtectSystem=strict` and the other sandboxing directives enabled.
- Restrict the config file to `root:tocsin` with mode `0640`.
- Give the data directory `0750` and back it up (`/var/lib/tocsin`).
- Subscribe to release notifications and read `CHANGELOG.md` before upgrading.
- Verify release checksums; the installer does this automatically.
- Use a dedicated monitoring host for the hub so a compromised or dead
  monitored VPS cannot take monitoring with it.

## Scope

In scope:

- authentication or authorization bypass
- remote code execution, command injection, path traversal
- SQL injection
- cross-site scripting or request forgery
- SSRF via notification or check configuration
- cryptographic weaknesses in tokens, sessions or password hashing
- denial of service caused by a single unauthenticated request

Out of scope:

- vulnerabilities requiring an already-compromised host or root access
- missing security headers on non-HTML endpoints
- reports from automated scanners without a demonstrated impact
- social engineering
