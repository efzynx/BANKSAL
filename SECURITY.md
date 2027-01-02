# Security Policy

## Supported versions

Security fixes are made on `main` and apply to the current v2 line. Older
major versions are not maintained; if you self-host, upgrade to the latest
`main` (or the latest v2 release, once tagged) before reporting an issue that
may already be fixed.

## Reporting a vulnerability

Please report vulnerabilities **privately** — do not open a public issue with
exploit details, credentials, tokens, or other sensitive material.

1. If GitHub Security Advisories are enabled for this repository, use
   **Security → Report a vulnerability** on the repository page. This is the
   preferred channel.
2. If that option is not available, open a public issue that contains **no
   sensitive details** — only that you have a security report and a request
   for a private contact channel. The maintainer will reply with a way to
   share the details privately.

A useful report includes: the affected version or commit, the component
(backend API, OpenSubsonic, external addon listener, web console, or
deployment tooling), steps to reproduce, and the impact you observed. Please
do not test against the hosted instance at banksal.my.id or any other
operator's deployment without their permission; reproduce against your own
instance.

## Operator notes

- `BANKSAL_ENCRYPTION_KEY` decrypts stored BYO R2 credentials and OpenSubsonic
  App Passwords. Back it up separately from database backups, never commit it
  to Git, and do not rotate it after secrets have been stored (see
  [`docs/DEPLOY.md`](docs/DEPLOY.md) §4 and §8). A database backup without the
  key cannot decrypt those secrets; a backup leaked together with the key
  exposes them.
- Keep `.env` at mode `0600`, keep the backend bound to localhost behind your
  reverse proxy or tunnel, and set `TRUSTED_PROXIES` to only the proxies you
  actually run.
