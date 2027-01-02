# Deploying BANKSAL

Guide for deploying BANKSAL on a Linux VPS (single Go binary + embedded SQLite), hosting the Svelte 5 + Vite frontend (a static SPA) on Vercel (or any static host with equivalent rewrites; see [`frontend/vercel.json`](../frontend/vercel.json)), and exposing endpoints securely through Cloudflare Tunnel or Caddy. All server commands use `./run.sh` from the repository root.

## 1. Architecture Overview

```text
Browser / PWA ──► https://banksal.<domain>   (Vercel / static host, frontend/)
                       │  fetch + session cookie (SameSite=Strict)
                       ▼
                  https://api.<domain>  ──► VPS 127.0.0.1:8080   /api/v1/*, /rest/*, /healthz
OpenSubsonic Clients ────────────────────►  (same, /rest/*)
External Addon (optional) ──► https://addon.<domain> ──► VPS 127.0.0.1:8081

Audio: the server issues presigned R2 URLs (302) or HMAC-signed Stream Worker URLs
so audio bytes stream directly from Cloudflare R2 to clients without transcoding.
```

| Component | Location | Notes |
| --- | --- | --- |
| Backend (1 binary, 2 listeners) | VPS | `:8080` console/API/OpenSubsonic, `:8081` optional external addon |
| Database | `~/.local/share/banksal/data/banksal.db` | SQLite WAL with automatic transactional migrations |
| Frontend SPA + PWA | Vercel | `frontend/`, built via `npm run build` |
| Global Audio | Primary R2 (`R2_*`) or local disk | Managed by owner at `/admin/storage` |
| Personal Vault | Primary R2 (`vault/<user_id>/`) | Per-account storage quota and isolation |
| BYO R2 | User-owned R2 bucket | Credentials encrypted with `AES-256-GCM` |

**Same-site rule:** the web portal and API must share the same registrable domain (for example `banksal.example.com` and `api.banksal.example.com`) because session cookies use `SameSite=Strict`.

## 2. Prerequisites

- Linux host with `systemd --user` (Ubuntu/Debian/Arch), `curl`, and `git`.
- Go 1.27+ on the VPS for building the static binary (`./run.sh` handles builds automatically).
- Node.js 20+ if building `frontend/` locally (Vercel handles production builds).
- Cloudflare account (R2 bucket + Tunnel; optional Stream Worker) and Vercel account.
- Your own domain name.

## 3. Quick Backend Setup

```bash
git clone https://github.com/efzynx/BANKSAL ~/BANKSAL && cd ~/BANKSAL
cp .env.example .env && chmod 600 .env
$EDITOR .env          # fill in required production variables (§4)
./run.sh doctor       # verify prerequisites and configuration
./run.sh start        # build + install systemd --user unit + enable --now
./run.sh status
```

Other lifecycle commands: `./run.sh logs | restart | stop | uninstall | backup | restore`. After modifying `.env`, run `./run.sh restart`.

Without systemd, run `./run.sh --foreground` for a supervised foreground loop.

## 4. Required Production `.env` Variables

```env
BANKSAL_ADMIN_PASSWORD=<initial owner password, used only when users table is empty>
BANKSAL_INSECURE=0
TRUSTED_PROXIES=127.0.0.1/32,::1/128

# Generate with: openssl rand -base64 32
# Back this up separately and NEVER rotate it after storing BYO R2 / Subsonic secrets.
BANKSAL_ENCRYPTION_KEY=

# Exact SPA origin(s) without trailing slash, comma-separated
BANKSAL_WEB_ORIGINS=https://banksal.example.com
BANKSAL_PUBLIC_BASE_URL=https://api.example.com

# Global audio storage (choose either R2 or local disk)
R2_ACCOUNT_ID=
R2_ACCESS_KEY_ID=
R2_SECRET_ACCESS_KEY=
R2_BUCKET=
# or: BANKSAL_LIBRARY_DIR=/path/to/music
```

Optional integrations in `.env.example`:

- **Cloudflare Stream Worker (`BANKSAL_STREAM_WORKER_*`):** serves clamped `206 Partial Content` ranges directly from R2 for `streamOnly` tracks without proxying through the VPS. See [`stream-worker/README.md`](../stream-worker/README.md).
- **Email SMTP (`BANKSAL_SMTP_*`):** enables email verification and OTP password resets (for example via Brevo SMTP relay).
- **Billing (`MAYAR_*`, `APP_URL`, `QRIS_STATIC_PAYLOAD`):** enables Mayar V2 checkout/webhooks and QRIS Direct payment verification for subscription tiers, one-time lifetime BYO R2 unlock, and voluntary donations.

| Symptom | Likely Cause |
| --- | --- |
| Login fails with unreachable server error | `BANKSAL_WEB_ORIGINS` is empty or does not match the SPA origin, or `VITE_API_BASE` is wrong |
| BYO R2 or OpenSubsonic App Password unavailable | `BANKSAL_ENCRYPTION_KEY` is missing |
| Session cookie is not persisted | Web and API are not same-site, or `BANKSAL_INSECURE=1` is set over HTTPS |

Run `./run.sh doctor` to validate all required settings before starting.

## 5. Configuring Custom Domains

Use the helper script to update `frontend/vercel.json` CSP headers and print exact values for each service:

```bash
scripts/set-domain.sh https://banksal.example.com https://api.example.com \
                      https://addon.example.com
```

Then configure:

1. **VPS `.env`:** update `BANKSAL_WEB_ORIGINS` and `BANKSAL_PUBLIC_BASE_URL`, then run `./run.sh restart`.
2. **Cloudflare Tunnel → Public Hostnames:**
   - `api.example.com` → `http://localhost:8080`
   - `addon.example.com` → `http://localhost:8081` (only if using the optional external addon listener)
3. **Vercel (or another static host):** set `VITE_API_BASE=https://api.example.com`, attach Custom Domain `banksal.example.com`, commit updated `frontend/vercel.json`, and redeploy. If hosting outside Vercel (for example Nginx, Caddy, or Cloudflare Pages), configure equivalent rewrite rules from [`frontend/vercel.json`](../frontend/vercel.json): rewrite `/app/*`, `/login`, and `/register` to `/app.html` so direct navigation and reloads do not 404, map `/pricing`, `/terms`, `/privacy`, and `/refund` to their respective `.html` files, and carry over the permanent redirects from legacy routes (`/masuk`, `/daftar`, `/app/koleksi`, `/app/paket`, `/app/saya*`, `/app/admin/pengguna`, `/app/admin/pengaturan`, `/app`, `/player`, `/vault`, `/admin/*`, etc.).
4. **Verify CORS preflight:**
   ```bash
   curl -i -X OPTIONS https://api.example.com/api/v1/session \
     -H 'Origin: https://banksal.example.com' \
     -H 'Access-Control-Request-Method: POST'
   # Expect HTTP 204 + Access-Control-Allow-Origin: https://banksal.example.com
   ```

When migrating domains:

- Web users must sign in again (`banksal_session` cookies are domain-scoped).
- Native Bearer tokens (`bks_pat_*`), OpenSubsonic App Passwords, and addon keys (`bks_live_*`) remain valid; update the server URL in client settings.
- During transition, list both old and new origins in `BANKSAL_WEB_ORIGINS` (comma-separated).

## 6. R2 Bucket CORS Policy (Required for Web Offline Caching)

Browser offline saving fetches presigned R2 URLs via `fetch()`, so both the primary R2 bucket and user BYO R2 buckets require a CORS policy:

```json
[
  {
    "AllowedOrigins": ["https://banksal.example.com"],
    "AllowedMethods": ["GET", "HEAD"],
    "AllowedHeaders": ["Range"],
    "ExposeHeaders": ["Content-Length", "Content-Range", "Accept-Ranges"],
    "MaxAgeSeconds": 3600
  }
]
```

Configure this under **Cloudflare Dashboard → R2 → Bucket → Settings → CORS Policy**.

## 7. OpenSubsonic Clients

Endpoint: `https://api.example.com/rest/*` (`.view` suffix supported). Users generate a dedicated **App Password** in Web Console **Settings → OpenSubsonic** and configure Symfonium, Feishin, Amperfy, or Tempo with:

- **Server:** `https://api.example.com`
- **Username:** BANKSAL username
- **Password:** OpenSubsonic App Password (not the web login password)
- **Alternative:** `apiKey` set to a `bks_pat_*` Bearer token (for clients supporting OpenSubsonic `apiKey`)

Virtual folders: `1` All Libraries, `2` Global Catalog, `3` Personal Vault. `stream` returns a `302` redirect to presigned R2 (primary or BYO). `download` is gated by account download permission and track visibility.

## 8. Backup & Restore

```bash
./run.sh backup                    # writes ~/.local/share/banksal/backups/banksal-<timestamp>.db
./run.sh backup /mnt/nas/banksal.db
```

Snapshots use SQLite `VACUUM INTO` (consistent and safe while live, file mode `0600`). **Back up `.env` separately**, especially `BANKSAL_ENCRYPTION_KEY`: without it, encrypted BYO R2 credentials and OpenSubsonic App Passwords in the backup cannot be decrypted.

Restore while the service is stopped:

```bash
./run.sh stop
./run.sh restore /path/to/banksal-20270101-031500.db
./run.sh start
```

The existing database is saved as `banksal.db.pre-restore-<timestamp>` before replacement.

Example daily cron job (keeps 14 days of snapshots):

```cron
15 3 * * * cd ~/BANKSAL && ./run.sh backup && find ~/.local/share/banksal/backups -name '*.db' -mtime +14 -delete
```

## 9. Upgrading

```bash
cd ~/BANKSAL
./run.sh backup
git pull --ff-only origin main
./run.sh restart          # rebuilds if source changed; runs schema migrations automatically
./run.sh status
```

If upgrading from an older setup that configured `LIBRARY_MODE=upstream`, remove that entry from `.env` before restarting (`upstream` mode is not supported and fails startup validation).

To roll back: run `./run.sh stop`, restore your pre-upgrade database backup with `./run.sh restore <backup.db>`, check out the previous commit/tag, and run `./run.sh start`. Do not downgrade the binary against a newer schema without restoring the matching database snapshot.

## 10. Cloudflare Tunnel vs Caddy

**Cloudflare Tunnel (recommended — no open public ports on the VPS):** install `cloudflared`, map Public Hostnames as in §5, and keep `BANKSAL_PORTAL_ADDR=127.0.0.1:8080` and `TRUSTED_PROXIES=127.0.0.1/32,::1/128`.

**Caddy alternative:**

```caddyfile
api.example.com {
    reverse_proxy 127.0.0.1:8080
}
addon.example.com {
    reverse_proxy 127.0.0.1:8081
}
```

`CF-Connecting-IP` and `X-Forwarded-For` headers are trusted only when received from addresses listed in `TRUSTED_PROXIES`.

## 11. Admin: Tiers, Quotas, and BYO R2

- Manage custom tier templates (monthly/yearly rates, daily stream quotas, Vault GB limits, offline download permission) in **Admin → Settings → Access & Tiers**.
- Enable or price the standalone **BYO R2 One-Time Unlock** add-on and payment providers (QRIS Direct / Mayar V2) in **Admin → Settings → Payments**.
- Grant manual tier or BYO R2 overrides per user in **Admin → Users**.

## 12. Go-Live Checklist

- [ ] `./run.sh doctor` reports no unexpected `[FAIL]` or `[warn]` entries
- [ ] `BANKSAL_ENCRYPTION_KEY` is generated and backed up securely off-server
- [ ] `BANKSAL_WEB_ORIGINS`, `BANKSAL_PUBLIC_BASE_URL`, and `VITE_API_BASE` match production domains
- [ ] `curl -i https://api.example.com/healthz` returns `200`
- [ ] CORS preflight returns `204` (§5) and R2 bucket CORS is applied (§6)
- [ ] Owner login, member account creation, Vault upload, playback, and offline save verified
- [ ] OpenSubsonic client connects and streams (`302` R2 redirect)
- [ ] Daily backup cron job active and restore tested at least once
- [ ] `BANKSAL_ADMIN_PASSWORD` is a long random value (used only on initial bootstrap; manage owner credentials via Admin Console afterward)
