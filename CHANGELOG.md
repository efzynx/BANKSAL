# Changelog

All notable operator-visible changes to BANKSAL are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

> Entries in this section are merged on `main` but are **not yet part of a
> tagged release**. They will move under a version heading when the next
> release is cut.

### Added
- **Bilingual Web Console & Public Site (EN/ID):** English default with Indonesian toggle across public pages, Web Player, User Dashboard, User Settings, and Admin Console, plus `Accept-Language` header localization on API responses.
- **User Dashboard & Settings (`/app/dashboard`, `/app/pengaturan`):** listening statistics with time-period breakdowns, tier validity, Personal Vault quota, concurrent active devices and credentials monitor, OpenSubsonic App Password management, and theme/aura preferences.
- **Admin Live Global Statistics:** aggregated playback metrics across all client types (Desktop, Android, Web, OpenSubsonic, and External Addon) with auto-refreshing concurrent listener timeline.
- **One-Time Lifetime BYO R2 Unlock:** standalone lifetime BYO R2 add-on (`byo_unlock`) independent of monthly/yearly tiers, protected across tier changes and subscription expiry, with admin configuration and manual override controls.
- **Personal Vault Metadata Editing (`PATCH /api/v1/me/vault/tracks/{id}`):** server-side editing for title, artist, album, `album_artist`, and nullable `track_no`.
- **Cloudflare Stream Worker (`stream-worker/`):** optional HMAC-signed edge proxy for clamped `206 Partial Content` range streaming of `streamOnly` tracks directly from R2.
- **Persisted `playlist_position` in Playlist Detail Responses:** `GET /api/v1/playlists/{id}` includes persisted row positions so multi-select removals remain accurate even when hidden private Vault tracks exist in a playlist.
- **Email Verification & OTP Password Reset:** optional SMTP relay support (e.g. Brevo) for email linking, 6-digit OTP verification, and self-service password reset.
- **Billing Providers:** Mayar V2 invoice/webhook integration alongside QRIS Direct manual verification and voluntary donations.

### Changed
- **Single-GET Proxied R2 Range Streaming:** `storage.RangeStreamer` and `r2.Client.StreamRange` stream range responses in a single upstream GET with premature-EOF resume and `Last-Modified` headers for faster Hi-Res seeking and throughput.
- **Admin Settings & Payments Save Flow:** unified sticky bottom `UnsavedChangesBar` (`Discard` / `Save`) across General Settings and Payments, removing duplicate per-card and header Save buttons, with retryable load-error states and unsaved-tab switch confirmation.
- **Addon API Keys Experience:** supports custom expiry or no-expiration keys, masked key copy, and permanent key deletion.
- **Full-Screen Web Main Player:** click-wheel mobile layout, companion queue/lyrics sheet, and synchronized active track metadata updates.
- **Go Toolchain:** requires Go `1.27.0+`.

### Fixed
- Strict Hi-Res classification excludes lossy codecs (`aac`, `mp4`, `mp3`, `opus`, `ogg`) from Hi-Res statistics across server and clients.
- Tracks without an album tag (including `.m4a` singles) remain visible across library listings.
- Enhanced LRC inline word-timing tags are stripped cleanly when normalizing plain lyric text.
- Concurrent playback across multiple devices for the same account no longer overwrites another device's active status.

## [2.0.0] - 2026-12-11

Major standalone release turning BANKSAL into a self-hosted private lossless audio cloud, web player, and API server.

### Added
- **Web Player & PWA (Svelte 5):** Global and Personal Vault libraries, DAP-style Now Playing, synchronized LRC lyrics, queue, playlists, favorites, play history, offline caching, and *Hi-Fi Dark* / *Retro Sage* themes.
- **Personal Vault & BYO Cloudflare R2:** 16 MiB chunked uploads with per-account quotas, per-track visibility, `AES-256-GCM` encrypted BYO R2 credentials, anti-SSRF protection, and realtime async indexing with cancellation.
- **OpenSubsonic 1.16.1 (`/rest/*`):** JSON/XML endpoints, App Password and `apiKey` auth, virtual folders (`1` All, `2` Global, `3` Vault), and direct `302` presigned R2 streaming.
- **Native REST API (`/api/v1/*`):** session cookies (`banksal_session` + `X-CSRF-Token`) and `bks_pat_*` Bearer tokens documented in `docs/openapi.yaml`.
- **SQLite FTS5 & Embedded Storage:** single static Go binary with transactional schema migrations, R2 SigV4 client without external SDKs, `banksal import`, and `VACUUM INTO` backups (`./run.sh backup` / `restore`).
- **Multi-User Accounts & Admin Console:** argon2id authentication, owner/member roles, tier templates, quota management, R2 bucket explorer/indexer, and audit events.
- **External Addon Listener (`:8081`):** optional isolated listener serving the Global catalog only (`bks_live_*` keys).
- **Operator Tooling:** `./run.sh doctor`, `systemd --user` unit without privileged namespace requirements, and `scripts/set-domain.sh` for custom domain setup.
