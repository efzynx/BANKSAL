# Migrasi frontend BANKSAL — peta fase

Dokumen kerja. Detail teknis ada di [`docs/FRONTEND-MIGRATION.md`](docs/FRONTEND-MIGRATION.md);
berkas ini yang dipakai untuk menjawab "sedang di fase mana, berikutnya apa".

**Keputusan yang sudah dikunci**

| Hal | Nilai |
|---|---|
| Framework | Svelte 5 + Vite (TypeScript), SPA |
| Host frontend | Vercel, custom domain `banksal.bitchord-desktop.my.id` |
| API | `api.bitchord-desktop.my.id` → Cloudflare Tunnel / Caddy → Go konsol `:8080` |
| Addon BitChord | `addon1.bitchord-desktop.my.id`, **tidak berubah** |
| Auth | Cookie sesi yang sudah ada (`HttpOnly`, `SameSite=Strict`, `Secure`) + `X-CSRF-Token` |
| Strategi rilis | Semua halaman diganti sekaligus setelah paritas; UI SSR tetap hidup sampai itu |
| UI tanpa JS | Dilepas (panel admin keluarga, bukan publik) |

Aturan main: **API dulu, UI belakangan.** Frontend tidak boleh punya logika bisnis
sendiri; semua keputusan (kuota, peran, 404 lintas user, presign) tetap di Go.

---

## Status ringkas

| Fase | Isi | Status |
|---|---|---|
| 0 | Infra & keputusan (domain, CORS, env) | ✅ selesai |
| 1 | API sesi | ✅ selesai (PR #12) |
| 2 | API katalog & key | ✅ selesai |
| 3 | API pengguna & pengaturan | ✅ selesai |
| 4 | API storage + job progres | ✅ selesai |
| 5 | Scaffold Svelte + halaman | ✅ selesai |
| 6 | Switch, hapus UI lama, dokumentasi | ✅ selesai |

---

## Fase 0 — Infra & keputusan ✅

- [x] Domain diputuskan (Vercel + `api.…` + `addon1.…`)
- [x] `BANKSAL_WEB_ORIGINS` divalidasi saat boot (origin murni, tanpa path)
- [x] CORS `/api/v1/*`: credentials, `Vary: Origin`, `Allow-Headers: X-CSRF-Token`, `Expose-Headers: Retry-After`, preflight 204
- [x] DNS: `api` → Cloudflare Tunnel (VPS `:8080`), `banksal` → CNAME Vercel
- [x] Vercel: custom domain `banksal.bitchord-desktop.my.id` + env `VITE_API_BASE`
- [x] Routing VPS: Cloudflare Tunnel Public Hostname `api.bitchord-desktop.my.id → http://localhost:8080` (Caddy opsional)
- [x] `.env` server: `BANKSAL_WEB_ORIGINS`, `TRUSTED_PROXIES`, `BANKSAL_INSECURE=0`

**Keluar fase:** `curl -i -X OPTIONS https://api.bitchord-desktop.my.id/api/v1/session -H 'Origin: https://banksal.bitchord-desktop.my.id'` → ✅ `HTTP/2 204` dengan ACAO origin itu.

---

## Fase 1 — API sesi ✅

- [x] `GET/POST/DELETE /api/v1/session`
- [x] Login argon2id, pesan seragam, rate limit per IP yang sama dengan SSR
- [x] CSRF dikirim ke klien; cookie sesi sama
- [x] Test: `TestAPISessionLifecycle`, `TestAPICORS`

**Sisa kecil:** `POST /api/v1/session` menerima JSON; pastikan frontend juga mengirim `credentials: "include"`.

---

## Fase 2 — API katalog & key ✅

- [x] `GET /api/v1/tracks?q=&limit=` — mode lokal (FTS5) dan upstream, bentuk field sama dengan `/search` BitChord
- [x] `GET /api/v1/keys` (owner: semua; member: milik sendiri)
- [x] `POST /api/v1/keys` (member/owner, `user_id` dari sesi)
- [x] `POST /api/v1/keys/{id}/revoke` — id milik akun lain → **404**
- [x] `PATCH /api/v1/keys/{id}` (owner: note, status, hari, kuota, slots) + `POST /restore`, `DELETE`, `POST /revoke-all`
- [x] Middleware CSRF header untuk semua mutasi (`X-CSRF-Token`)
- [x] Test: matriks peran (owner/member), 404 lintas user, CSRF wajib (`TestAPITracksLocal`, `TestAPITracksUpstream`, `TestAPIKeysRoleMatrixAndCSRF`)

**Keluar fase:** frontend bisa menampilkan daftar key + membuat/mencabut key tanpa HTML.

---

## Fase 3 — API pengguna & pengaturan ✅

- [x] `GET /api/v1/users`, `POST /api/v1/users`, `PATCH /api/v1/users/{id}` (nonaktifkan/reset sandi)
- [x] `GET /api/v1/settings`, `PUT /api/v1/settings` (validasi sama dengan form)
- [x] `GET /api/v1/stats` — KPI ringkasan + 7 hari + top IP (dari view model yang sudah ada)
- [x] `GET /api/v1/events?limit=` — 50 event terakhir (label manusia, bukan kode mentah)
- [x] Test: owner-only 403, validasi setelan menolak nilai sama seperti SSR (`TestAPIOwnerOnlyEndpoints`, `TestAPIUsersLifecycle`, `TestAPISettingsValidation`, `TestAPIStatsAndEvents`)

---

## Fase 4 — API storage + job progres ✅

Ini fase yang paling mengubah UX: indeks massal tidak lagi request menggantung.

- [x] `GET /api/v1/storage?prefix=&status=&after=` (list objek + status katalog)
- [x] `POST /api/v1/storage/index` → `202 {job_id}`; worker menjalankan `library.IndexObject` berurutan
- [x] `GET /api/v1/storage/jobs` & `GET /api/v1/storage/jobs/{id}` — status per berkas (`queued/running/ok/failed`), bertahan lintas halaman & reload sampai selesai
- [x] SSE opsional; polling 1 s cukup sebagai default
- [x] Retensi job di memori (30 menit) + batas 1 job aktif per sesi (`409 Conflict`)
- [x] Test: job 3 objek, satu gagal → status akhir `partial`, track yang berhasil tetap masuk (`TestAPIStorageListAndAuth`, `TestAPIStorageIndexJobPartialAndRetention`, `TestAPIStorageIndexOneActiveJobPerSession`)

**Keluar fase:** 100 objek bisa diindeks dengan progres yang terlihat dan tanpa timeout browser.

---

## Fase 5 — Scaffold Svelte + halaman ✅

- [x] `frontend/` (Vite + Svelte 5 + TS): router, API client (`credentials: include`, CSRF), store sesi
- [x] `vercel.json`: rewrite SPA + CSP `connect-src` ke origin API
- [x] Halaman: `/masuk` → `/saya` → `/saya/key` → `/admin` → `/admin/key` → `/admin/pengguna` → `/admin/pengaturan` → `/admin/storage`
- [x] Komponen: tabel responsif (tabel ↔ kartu), dialog konfirmasi (`<dialog>`), toast (`popover="manual"`), form validasi
- [x] Tanpa emoji/ikon unicode (SVG), bahasa Indonesia langsung
- [x] Test komponen minimal (Vitest: 6 suite / 9 test) + `svelte-check` (0 error) + `vite build`
- [x] Uji live produksi (`banksal.bitchord-desktop.my.id` ↔ `api.bitchord-desktop.my.id`) + perbaikan layout `.col-12`, `.kpi-row--4`, padding `.card--flush`, tombol ikon tabel penyimpanan, dan store job indeks global lintas halaman

---

## Fase 6 — Switch & bersih-bersih ✅

- [x] Uji paritas per halaman di produksi: aksi SPA memanggil `/api/v1/*` tanpa reload penuh
- [x] Rilis: `banksal.bitchord-desktop.my.id` → SPA Vercel, `api.bitchord-desktop.my.id` → Go `:8080`
- [x] Hapus `web/` (template HTMX, `web/static/app.js`, `htmx.min.js`), handler SSR, dan test render HTML
- [x] Ganti dengan test API lengkap (auth, lockout, peran, 404 lintas user, CSRF, rate limit, `/api/status`, `/healthz`, integrasi addon, job storage)
- [x] `README.md` & `docs/DEPLOY.md`: cara build frontend, domain, Cloudflare Tunnel/Caddy, troubleshooting cookie/CORS/DNS

**Definisi selesai migrasi**

1. Semua halaman panel jalan di SPA; tidak ada reload penuh untuk operasi normal.
2. `/api/v1/*` punya test untuk auth, CSRF, dan otorisasi per peran.
3. Indeks massal menampilkan progres per berkas.
4. UI lama sudah dihapus dari repo (bukan disembunyikan).
5. BitChord tidak berubah: `/search`, `/stream`, `/media` tetap bentuk yang sama.

---

## Risiko yang dipantau

| Risiko | Mitigasi |
|---|---|
| Cookie diblokir karena frontend beda site | Wajib custom domain Vercel; preview `*.vercel.app` hanya untuk tampilan |
| Dua UI setengah jadi | API dulu; switch sekali di akhir; UI SSR tetap sampai paritas |
| Test HTML dihapus sebelum pengganti ada | Larangan eksplisit di fase 6 |
| Agent UI dan migrasi bertabrakan | Migrasi dikerjakan di worktree/branch terpisah (`feat/spa-api`) |
| Login 429 tanpa info | `Retry-After` sudah di-expose lewat CORS |