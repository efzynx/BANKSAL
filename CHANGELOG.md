# Changelog

All notable operator-visible changes to BANKSAL are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [1.0.0] - 2027-01-02

First stable release of BANKSAL — a self-hosted private lossless audio cloud, web console, OpenSubsonic 1.16.1 server, and native REST API in a single static Go binary.

### Added
- **Bilingual Web Console & Public Site (EN/ID):** Svelte 5 + Vite SPA with English default and Indonesian toggle across public pages, Web Player, User Dashboard, User Settings, Personal Vault, and Admin Console, normalized English routes (`/login`, `/register`, `/app/*`) with permanent redirects from legacy routes, and `Accept-Language` localization on API responses.
- **Web Player & PWA:** Global and Personal Vault libraries, DAP-style full-screen Main Player with click-wheel mobile layout, companion queue/lyrics sheet, synchronized LRC lyrics (with Enhanced LRC inline tag normalization), playlists, favorites, play history, offline caching, and *Hi-Fi Dark* / *Retro Sage* themes.
- **Personal Vault & BYO Cloudflare R2:** 16 MiB chunked uploads with per-account quotas, server-side metadata editing (`PATCH /api/v1/me/vault/tracks/{id}`), per-track visibility, `AES-256-GCM` encrypted BYO R2 credentials, anti-SSRF protection, standalone one-time lifetime BYO R2 unlock (`byo_unlock`), and realtime async indexing with cancellation.
- **User Dashboard & Admin Live Statistics:** listening statistics with time-period breakdowns, tier validity, Vault quota, concurrent active device and credential monitoring (without cross-device overwrite), OpenSubsonic App Password management, and admin aggregated live listener timeline across all client types.
- **OpenSubsonic 1.16.1 (`/rest/*`) & Native REST API (`/api/v1/*`):** JSON/XML OpenSubsonic endpoints (`1` All, `2` Global, `3` Vault), session cookies (`banksal_session` + `X-CSRF-Token`) and `bks_pat_*` Bearer tokens documented in `docs/openapi.yaml`, persisted `playlist_position` in playlist detail responses, and strict lossless/Hi-Res classification.
- **Resilient Range Streaming & Edge Proxy:** single-GET proxied R2 range streaming (`storage.RangeStreamer`, `r2.Client.StreamRange`) with premature-EOF resume and `Last-Modified` headers, plus optional Cloudflare Stream Worker (`stream-worker/`) for clamped `206 Partial Content` streaming of `streamOnly` tracks.
- **SQLite FTS5, Multi-User Accounts & Billing:** single static Go `1.27+` binary (`CGO_ENABLED=0`) with transactional schema migrations, argon2id auth, optional SMTP email verification & OTP password reset, configurable tiers & dynamic free plan exposure, Mayar V2 / QRIS Direct billing and donations, unified sticky `UnsavedChangesBar` in Admin Settings, and `VACUUM INTO` backups (`./run.sh backup` / `restore`).
- **External Addon Listener (`:8081`):** optional isolated Global-catalog-only listener with customizable API key expiry, masked copy, and permanent deletion.
- **Release & Operator Tooling:** automated stable GitHub Release workflow (`.github/workflows/release.yml`) building static Linux `amd64`/`arm64` archives with `INSTALL.md`, systemd user units, and `SHA256SUMS.txt`, alongside `./run.sh doctor` and `packaging/PKGBUILD`.
