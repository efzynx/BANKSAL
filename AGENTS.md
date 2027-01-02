# AGENTS.md

Guidelines, architecture notes, and workflow constraints for contributors and automated agents working on **BANKSAL** (`efzynx/BANKSAL`), a public open-source Go backend and Svelte 5 + Vite web console (static SPA) for lossless music streaming and Personal Vault management.

## Public Repository Standards

- **Professional communication only:** This repository is public. Branch names, commit messages, pull request titles/descriptions, code comments, and documentation must be written in a neutral, objective engineering tone. Never write conversational replies or reference private chats.
- **Branch names:** Do not use template prefixes with slashes such as `feat/`, `fix/`, `chore/`, `docs/`, or `improve/`. Use short, natural lowercase hyphenated English names describing the change directly (e.g., `fix-cover-audio`, `stream-worker-csp`).
- **Commit messages:** Do not use template prefixes such as `feat:`, `fix:`, `improve:`, `chore:`, or `docs:`. Write short, technical, natural human English messages describing what changed (e.g., `Strip inline word timings when normalizing lyrics`, `Enforce addon Global catalog isolation`).
- **Code comments:** Keep comments minimal, brief, and limited to important or non-obvious logic (invariants, security boundaries, edge cases). Do not add redundant comments that restate the code.
- **No secrets in Git:** Never commit `.env`, API keys, bearer tokens, encryption keys (`BANKSAL_ENCRYPTION_KEY`), R2 credentials, TLS private keys, or SQLite database files. Only `.env.example` templates may be tracked. Verify GitGuardian passes on every PR.
- **Versioning discipline:** Do not bump version tags or release metadata unless explicitly requested by a maintainer.

## Architecture Overview

Single Go binary exposing two HTTP listeners alongside a Svelte 5 + Vite frontend:

- **Console, Native API & OpenSubsonic (`:8080`):**
  - Native REST API: `/api/v1/*` (`internal/console/`)
  - OpenSubsonic API: `/rest/*` (`internal/subsonic/`)
  - Web frontend: `frontend/` (Svelte 5 + Vite + TypeScript static SPA, built/deployed independently via `frontend/vercel.json`; there is no SvelteKit / `@sveltejs/kit` dependency)
- **External Addon Listener (`:8081`):**
  - `internal/addon/` serves `/{key}/manifest.json`, `/{key}/healthz`, `/{key}/search`, `/{key}/cover/{hash}`, `/{key}/stream/{id}`, and `/{key}/media/{id}`.
  - **Strict isolation invariant:** The addon listener serves the **Global** catalog only. Personal Vault tracks must never be exposed through addon endpoints.
- **Storage & Database:**
  - SQLite (`internal/store/`) with FTS5 search, multi-user accounts, playlists, favorites, play history, API tokens (`bks_pat_*`), Subsonic tokens, and BYO-R2 configurations.
  - S3/R2 blob storage (`internal/storage/`) supporting primary server R2 and per-user BYO R2 buckets.

## Domain & Runtime Conventions

- **Web portal:** `https://banksal.example.com` (placeholder; production uses the operator's own domain)
- **API / native client origin:** `https://api.example.com`
- **External addon origin:** `https://addon.example.com/<key>/manifest.json` (`bks_live_*` keys)
- The web portal and API must share a registrable domain (same-site session cookies); see `docs/DEPLOY.md` §1.
- **Server deployment:** Operated via `run.sh` on the host VPS. Do not assume container orchestration unless added to the repository.

## Domain Invariants & Completed Features

- **Streaming quotas & limits (`internal/limits/`):**
  - Daily track/bandwidth quotas and active stream concurrency limits apply to **Global** catalog streams for non-VVIP accounts (covering both `/api/v1/library/tracks/{id}/stream` and OpenSubsonic `/rest/stream.view`).
  - **Personal Vault** tracks and **VVIP / Owner** accounts bypass Global streaming quotas.
- **Personal Vault API (`internal/console/api_vault.go`):**
  - Existing routes: `GET /api/v1/me/vault/quota`, `GET /api/v1/me/vault/tracks`, `PATCH /api/v1/me/vault/tracks/{id}` (title, artist, album, `album_artist`, nullable `track_no`), `PATCH /api/v1/me/vault/visibility`, chunked uploads (`POST /api/v1/me/vault/uploads`, `PUT /api/v1/me/vault/uploads/{id}`, `POST .../complete`, `DELETE .../uploads/{id}`), and `POST /api/v1/me/vault/delete` (`{"track_ids": [...], "delete_file": true}`).
- **Listening statistics (`GET /api/v1/me/stats`):**
  - `GET /api/v1/history` intentionally caps `limit` at `200`.
  - `GET /api/v1/me/stats` (`store.GetUserListeningStats`) performs uncapped SQL aggregation directly over `play_history JOIN tracks` (respecting `scopeWhereClause`), returning `total_plays`, `unique_tracks`, `total_listen_ms`, `unique_artists`, `hires_pct`, `top_album`, `top_album_artist`, `top_album_plays`, `top_artists`, `top_songs`, and `history_capped: false`.
  - **Hi-Res ratio rule:** Only true lossless codecs (`""`, `flac`, `alac`, `wav`, `aiff`, `aif`, `dsd`, `dsf`, `dff`, `pcm`) with `bit_depth > 16` or `sample_rate > 48000` count as Hi-Res. Lossy codecs (`aac`, `mp4`, `mp3`, `opus`, `ogg`) must never be counted as Hi-Res even if `bit_depth` or `sample_rate` metadata is high.
- **Library indexing & lyrics (`internal/library/`, `internal/store/`):**
  - Tracks without an album tag (including `.m4a` singles) must remain visible in library listings.
  - Enhanced LRC inline word-timing tags are stripped when normalizing lyrics output.

## Git Workflow

1. Sync `main` (`git fetch origin main && git checkout main && git pull --ff-only origin main`).
2. Create a focused branch with a short, natural hyphenated name and no slash prefix (e.g., `fix-cover-audio`, `stream-worker-csp`). Do not use `feat/`, `fix/`, `docs/`, or `chore/`.
3. Keep changes scoped to the task; do not mix unrelated refactors.
4. Run local verification before pushing and opening a pull request against `main`.

## Verification Commands

```bash
# Formatting check
gofmt -l internal/ cmd/

# Static analysis
go vet ./...

# Unit & integration tests with race detector
go test -race ./...

# Full build check
go build ./...
```

If `frontend/` is modified, also run the frontend test/build scripts defined in `frontend/package.json`.

## Testing Expectations

- Add or update focused unit/integration tests for any new API route, SQL query, quota rule, or bug fix.
- Verify tenant/vault isolation whenever modifying library queries, search, stats, or addon handlers.
- Do not bypass or disable failing tests, race checks, or security checks.
