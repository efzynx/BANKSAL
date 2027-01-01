<div align="center">

<img src="frontend/public/favicon.svg" alt="BANKSAL Logo" width="76" />

# BANKSAL

Self-hosted private lossless music cloud, web player, and API backend.<br/>
Store FLAC, ALAC, WAV, and M4A libraries on local disk or Cloudflare R2, and stream without transcoding across the web console, OpenSubsonic clients, or [banksal-player](https://github.com/efzynx/banksal-player).

[Features](#features) · [Architecture](#architecture) · [Endpoints](#services--endpoints) · [Quick Start](#quick-start) · [Deployment](#deployment--operations) · [Docs](#documentation)

</div>

---

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/main-player.webp" />
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/light/main-player.webp" />
    <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/main-player.webp" alt="BANKSAL Player and Queue" width="100%" />
  </picture>
</p>

<table>
  <tr>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/browse.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/light/browse.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/browse.webp" alt="Library Browser" width="100%" />
      </picture>
      <sub><strong>Library Browser</strong> — Filter across All, Local, Global, Vault, and Collections with lossless and Hi-Res filters.</sub>
    </td>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/vault.webp" />
        <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/light/vault.webp" />
        <img src="https://raw.githubusercontent.com/efzynx/BANKSAL/media/desktop/dark/vault.webp" alt="Personal Vault and Uploads" width="100%" />
      </picture>
      <sub><strong>Personal Vault &amp; BYO R2</strong> — Chunked uploads, per-track visibility, metadata editing, and account quota tracking.</sub>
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

Requires Go 1.27+ (to build the static binary) and Linux with `systemd --user` (or run directly with `./run.sh --foreground`).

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

## License

Copyright (C) 2026–2027 Ahmad Fauzan Adiman.

Licensed under the [GNU General Public License v3.0](LICENSE) (`GPL-3.0-only`). Bundled fonts in `frontend/` are licensed under the SIL Open Font License (OFL).
