<div align="center">

<img src="frontend/public/favicon.svg" alt="BANKSAL Logo" width="76" />

# BANKSAL

Self-hosted private lossless music cloud, web player, and API backend.<br/>
Store FLAC, ALAC, WAV, and M4A libraries on local disk or Cloudflare R2, and stream without transcoding across the web console, OpenSubsonic clients, or [banksal-player](https://github.com/efzynx/banksal-player).

[Features](#features) · [Architecture](#architecture) · [Endpoints](#services--endpoints) · [Quick Start](#quick-start) · [Deployment](#deployment--operations) · [Limitations & FAQ](#limitations--faq) · [Docs](#documentation)

</div>

> **Hosted or self-hosted.** A hosted instance runs at
> [banksal.my.id](https://banksal.my.id) (API at `api.banksal.my.id`) from this
> same codebase. You can also self-host it for a private, single-user library;
> in that setup the subscription tiers, billing (Mayar / QRIS), and donation
> features are optional and can be left unconfigured — they only matter for
> operators running a multi-user service.
>
> **Project status.** This is the `1.x` release line. Tagged stable releases
> are published under GitHub Releases (starting with `v1.0.0`), while
> [`[Unreleased]`](CHANGELOG.md) tracks changes merged on `main` ahead of the
> next tag.

---

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/browse.webp" />
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/light/browse.webp" />
    <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/browse.webp" alt="BANKSAL Web Console library management" width="100%" />
  </picture>
</p>
<p align="center"><sub><strong>Library management</strong> — Global catalog, Personal Vault, and Collections with lossless and Hi-Res filters.</sub></p>

<table>
  <tr>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/vault.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/light/vault.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/vault.webp" alt="BANKSAL Web Console Personal Vault and uploads" width="100%" />
      </picture>
      <sub><strong>Personal Vault &amp; BYO R2</strong> — Chunked uploads, per-track visibility, metadata editing, and account quota tracking.</sub>
    </td>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/dashboard.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/light/dashboard.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/dashboard.webp" alt="BANKSAL Web Console user dashboard and listening statistics" width="100%" />
      </picture>
      <sub><strong>User dashboard</strong> — Listening statistics, tier validity, Vault quota, and active devices.</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/admin.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/light/admin.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/admin.webp" alt="BANKSAL Admin Console" width="100%" />
      </picture>
      <sub><strong>Admin Console</strong> — Live playback statistics, R2 storage explorer, tiers, quotas, and payments.</sub>
    </td>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/settings.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/light/settings.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/web/dark/settings.webp" alt="BANKSAL Web Console user settings" width="100%" />
      </picture>
      <sub><strong>Settings &amp; credentials</strong> — OpenSubsonic App Passwords, native access tokens, and account preferences.</sub>
    </td>
  </tr>
</table>

---

## Why BANKSAL

Lossless libraries quickly outgrow phone and laptop storage, while server-side transcoding degrades audio quality and proxying large files through a small VPS burns egress bandwidth.

BANKSAL runs as a **single static Go binary** with embedded SQLite (FTS5). Audio files stay untouched in their original format. During playback, the backend issues short-lived presigned Cloudflare R2 URLs (or HMAC-signed clamped `206 Partial Content` URLs via an optional Cloudflare Stream Worker) so audio bytes stream directly to the client with minimal VPS load.

## Features

- **Web Console & PWA (Svelte 5):** bilingual English/Indonesian interface (`Accept-Language` synced), Global catalog and Personal Vault browsing, DAP-inspired full-screen Now Playing, synchronized LRC lyrics, queue, playlists, favorites, offline caching, instant multi-account switching, and *Hi-Fi Dark* / *Retro Sage* themes.
- **User Dashboard & Settings:** daily-to-all-time listening statistics (uncapped SQL aggregation), tier validity, Personal Vault quota, concurrent active devices and credentials monitor, OpenSubsonic App Passwords, and native Bearer tokens (`bks_pat_*`).
- **Personal Vault:** 16 MiB chunked uploads with per-account storage quotas, per-track visibility (`private`, `public_stream`, `public_download`), server-side metadata editing (including `album_artist`), and strict per-user data isolation.
- **BYO Cloudflare R2:** eligible accounts can attach their own Cloudflare R2 bucket. Credentials are encrypted at rest with `AES-256-GCM`, validated with anti-SSRF protections, and indexed asynchronously with realtime progress and cancellation.
- **Admin Console:** live global playback statistics across all clients, R2 storage explorer and organizer, custom tier templates, user quota/BYO overrides, and unified bottom save bars for Settings and Payments.
- **Billing & Donations (optional):** monthly/yearly subscription tiers, standalone one-time lifetime BYO R2 unlock add-on, and voluntary donations via Mayar V2 and QRIS Direct.
- **OpenSubsonic 1.16.1 (`/rest/*`):** compatible with Symfonium, Feishin, Amperfy, Tempo, and other OpenSubsonic clients.
- **External Addon Listener (optional, `:8081`):** isolated HTTP listener serving the Global catalog only; Personal Vault and BYO R2 tracks are never exposed on this port.

## Architecture

```mermaid
flowchart LR
    Web["Web Console / PWA (Svelte 5)"] --> API["BANKSAL Server (:8080)<br/>Go + SQLite FTS5"]
    Native["banksal-player (Desktop & Android)"] --> API
    Sub["OpenSubsonic Clients"] --> API
    Ext["External Addon Clients"] --> A81["External Addon Listener (:8081)<br/>Global catalog only"]
    A81 --> API
    API -->|302 presigned URL| R2["Cloudflare R2 / BYO R2"]
    API -->|HMAC-signed 206 Range| Worker["Cloudflare Stream Worker (optional)"]
    Worker --> R2
    API -->|local files| Disk["BANKSAL_LIBRARY_DIR"]
```

## Services & Endpoints

| Service / Path | Port / Host | Purpose |
| --- | --- | --- |
| Web Console & PWA (`frontend/`) | Separate static host / Vercel | Svelte 5 web player, User Dashboard, Vault, and Admin Console (configured via `VITE_API_BASE`) |
| `/api/v1/*` | `:8080` | Native REST API (`banksal_session` cookies or `bks_pat_*` Bearer tokens) — see [`docs/openapi.yaml`](docs/openapi.yaml) |
| `/rest/*` | `:8080` | OpenSubsonic 1.16.1 API |
| `/api/status`, `/healthz` | `:8080` | Public status and health/database ping endpoints |
| `/{key}/*` | `:8081` | Optional external addon listener (`manifest.json`, `healthz`, `search`, `cover`, `stream`, `media`), Global catalog only |

Typical production topology splits domains across the same registrable domain: web portal at `banksal.example.com`, API at `api.banksal.example.com`, optional Stream Worker at `stream.banksal.example.com`, and optional addon listener at `addon.banksal.example.com`.

## Quick Start

Prebuilt static Linux archives (`amd64` and `arm64`, with `INSTALL.md`, `LICENSE`, `.env.example`, systemd user units, and `SHA256SUMS.txt`) are published on [GitHub Releases](https://github.com/efzynx/BANKSAL/releases) for every stable `vX.Y.Z` tag. To build from source instead, you need Go 1.27+ and Linux with `systemd --user` (or run directly with `./run.sh --foreground`). On Arch Linux, [`packaging/PKGBUILD`](packaging/PKGBUILD) builds a package from a locally created source tarball and installs the systemd user unit from [`packaging/banksal.service`](packaging/banksal.service).

```bash
git clone https://github.com/efzynx/BANKSAL ~/BANKSAL && cd ~/BANKSAL
cp .env.example .env && chmod 600 .env
```

Set at minimum `BANKSAL_ADMIN_PASSWORD`, `BANKSAL_ENCRYPTION_KEY` (`openssl rand -base64 32`), and either Cloudflare R2 (`R2_*`) or local disk (`BANKSAL_LIBRARY_DIR`). Then validate and start:

```bash
./run.sh doctor
./run.sh start
```

`./run.sh start` builds the static binary and installs a `systemd --user` unit that restarts automatically.

### Common Operations

```bash
./bin/banksal import --dir ~/Music --upload   # index local library into SQLite / R2
./run.sh backup                               # consistent SQLite backup (VACUUM INTO)
./run.sh restore <backup.db>                  # restore from backup while stopped
./run.sh restart                              # rebuild and restart after updates
```

### Local Frontend Development

```bash
cd frontend
npm ci
npm run dev
```

The dev server proxies API calls to `127.0.0.1:8080`. For separate frontend hosting (such as Vercel), set `VITE_API_BASE=https://api.<your-domain>` and configure `BANKSAL_WEB_ORIGINS` on the backend.

## Deployment & Operations

See [`docs/DEPLOY.md`](docs/DEPLOY.md) for full production instructions: custom domains, Cloudflare Tunnel and Caddy, R2 CORS policy, Stream Worker edge proxy, OpenSubsonic clients, backups, and upgrades.

## Development & Verification

```bash
gofmt -l internal/ cmd/ && go vet ./... && go test -race ./... && go build ./...
cd frontend && npm run check && npm test && npm run build
```

See [`AGENTS.md`](AGENTS.md) for repository invariants, Vault/addon isolation rules, and contribution guidelines.

## Documentation

| File | Description |
| --- | --- |
| [`docs/DEPLOY.md`](docs/DEPLOY.md) | Production deployment and operations guide |
| [`docs/openapi.yaml`](docs/openapi.yaml) | `/api/v1/*` REST API specification |
| [`stream-worker/README.md`](stream-worker/README.md) | Optional Cloudflare Stream Worker edge proxy setup |
| [`CHANGELOG.md`](CHANGELOG.md) | Release history and operator notes |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | Contribution workflow and verification commands |
| [`SECURITY.md`](SECURITY.md) | Vulnerability reporting policy |
| [`docs/RELEASE_CHECKLIST.md`](docs/RELEASE_CHECKLIST.md) | Maintainer release checklist (BANKSAL + Banksal Player) |

## Limitations & FAQ

- **Same-site domains are required for the web console.** Session cookies use `SameSite=Strict`, so the web portal and API must share a registrable domain (for example `banksal.example.com` and `api.example.com`). See [`docs/DEPLOY.md`](docs/DEPLOY.md) §1 and §5.
- **Storage is Cloudflare R2 or local disk.** Global audio comes from a primary R2 bucket (`R2_*`) or a local directory (`BANKSAL_LIBRARY_DIR`); there is no generic S3 endpoint option documented for the primary library. Personal Vault files live in the primary R2 bucket, and eligible accounts may additionally attach their own R2 bucket (BYO R2).
- **Prebuilt Linux archives or Go 1.27+ source builds.** Stable tags publish static Linux `amd64`/`arm64` `.tar.gz` archives on GitHub Releases (no official Docker image is published; see [Quick Start](#quick-start)).
- **The frontend is hosted separately.** The Svelte 5 + Vite web console in `frontend/` is built and deployed as static files (for example on Vercel) and talks to the API via `VITE_API_BASE`; the Go binary does not serve the web console.
- **Billing is optional.** Tiers, Mayar / QRIS checkout, and donations only apply to multi-user operators. A private single-user instance can ignore them entirely.

## Contributing & Security

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for branch naming, commit style, and verification commands, and [`SECURITY.md`](SECURITY.md) for how to report vulnerabilities privately.

## License

Copyright (C) 2026–2027 Ahmad Fauzan Adiman.

Licensed under the [GNU General Public License v3.0 or later](LICENSE) (`GPL-3.0-or-later`). Bundled fonts in `frontend/` are licensed under the SIL Open Font License (OFL).
