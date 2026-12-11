# BANKSAL — Arsitektur

Rewrite **BitChord Desktop Addon** dari Node/Fastify (`BitChord-Addon-efzyn`) menjadi
satu binary Go. Dokumen ini adalah acuan tunggal untuk semua fase: skema, endpoint,
semantik limit, layout paket, dan batas kepemilikan file per tiket Kanban.
Desain UI tidak diubah; sumber visual tetap `design/banksal-ui.figcraft` +
`design/preview/*.png`, aturan token di `design/README.md`.

Status: disetujui untuk implementasi (Fase 0–7 di §11).

---

## 1. Batasan yang mengikat

- Go 1.27, satu module `github.com/efzynx/banksal`.
- HTTP: `net/http` + `ServeMux` pattern (Go 1.22+). Tanpa framework/router eksternal.
- DB: SQLite `modernc.org/sqlite` (pure Go, `CGO_ENABLED=0`), `database/sql`.
  `journal_mode=WAL`, `busy_timeout=5000`, `synchronous=NORMAL`, migrasi
  forward-only via `PRAGMA user_version`.
- Password hashing: `golang.org/x/crypto/argon2` (argon2id) — satu-satunya
  dependency non-stdlib selain driver SQLite.
- UI: `html/template` SSR + HTMX (satu file, di-embed). CSS ditulis tangan dari
  token desain. Tanpa Tailwind, tanpa Node/npm/bundler, tanpa CDN saat runtime.
- Satu binary, dua listener: konsol `BANKSAL_PORTAL_ADDR` (default `:8080`) dan addon
  `BANKSAL_ADDON_ADDR` (default `:8081`). Semua aset lewat `go:embed`.
- Log: `log/slog` JSON ke stdout. Config: `.env` (parser minimal buatan sendiri)
  lalu env asli menang; satu struct tervalidasi saat boot.
- `design/` hanya dibaca. Tidak ada file di sana yang boleh berubah.
- Tanpa Node/Next.js di runtime. Tanpa secret di repo.

---

## 2. Model produk (ringkas, mengikat)

- **Key = tiket akses, bukan pemegang kuota.** Kuota melekat pada IP dan pada
  budget server, bukan pada key.
- Format key: `bd_live_` + 26 karakter base32 huruf kecil (alphabet RFC 4648
  `abcdefghijklmnopqrstuvwxyz234567`), total 34 karakter. 16 byte acak
  (`crypto/rand`) → 26 karakter base32 tanpa padding.
- Disimpan: `sha256(key)` hex + `hint` = 6 karakter pertama setelah prefix
  (ditampilkan sebagai `bd_live_xxxxxx…`).
- Masa berlaku: **30 hari, default dan maksimum**, dipaksa server
  (`expires_at = created_at + durasi_maksimal_key hari`). Tidak ada input tanggal
  dari klien mana pun. Admin boleh memperpendek lewat dialog Edit (jumlah hari
  1..durasi maksimal, dihitung dari `created_at`), tidak boleh memperpanjang
  melewati durasi maksimal.
- Password Key: **dihapus bersama portal.** Pencabutan key kini lewat sesi akun
  (`/saya/key`) atau panel admin; tidak ada lagi kata sandi per key yang diketik
  di form publik. Key buatan admin `password_hash` NULL.
- Status turunan: `revoked_at != NULL` → **Dicabut**; `expires_at <= now` →
  **Kedaluwarsa**; selain itu **Aktif**. `unlimited=1` ditandai **Tanpa Kuota**
  dan tidak mengubah aturan kedaluwarsa.
- Cabut = soft: set `revoked_at`. Pulihkan = `revoked_at = NULL`.
  Hapus (admin) = hard delete baris + usage-nya.
- Hari dihitung di Go pada zona `Asia/Jakarta` (`time.FixedZone("WIB", 7*3600)`),
  disimpan `YYYY-MM-DD`. Bukan `date('now')` SQLite.
- **Akun menggantikan portal.** Setiap orang punya baris `users` dengan peran
  `owner`/`member`; key selalu terikat `user_id`. Tanpa email, tanpa pendaftaran
  publik: akun dibuat owner di `/admin/pengguna`, member masuk lewat `/masuk`.

---

## 3. Struktur repo & kepemilikan

```
cmd/banksal/main.go              config → store → dua listener → graceful shutdown
internal/config/config.go         .env + env, validasi, default
internal/store/store.go           Open, PRAGMA, migrasi user_version
internal/store/keys.go            CRUD key, status, password argon2id
internal/store/usage.go           usage, usage_ip, agregat 7 hari, top IP
internal/store/settings.go        settings + cache 1 detik + seed dari env
internal/store/events.go          audit event
internal/auth/password.go         argon2id hash/verify (key & operator)
internal/auth/session.go          sesi 12 jam, cookie, CSRF, Origin check
internal/limits/limits.go         counter harian, slot stream, flush 5 detik
internal/upstream/client.go       HTTP client katalog (search, release, track)
internal/addon/server.go          mux listener addon + manifest + healthz
internal/addon/search.go          proxy /search
internal/addon/stream.go          metadata track + signed URL + booking kuota
internal/addon/media.go           range proxy, mime dari byte, byte accounting
internal/addon/cache/job.go       job per track, layout blok, bitmap
internal/addon/cache/fetch.go     fetch paralel, singleflight, retry/resume
internal/addon/cache/prune.go     LRU prune, stop idle
internal/console/server.go        mux konsol + render + template funcs
internal/console/handlers_public.go   portal: /, /buat, /cek, /hapus
internal/console/handlers_admin.go    admin: CRUD, pengaturan, /admin/key
internal/console/handlers_api.go      /api/status, /healthz
web/templates/*.html              layout, portal, masuk, admin, partial, dialog
web/static/app.css                token desain → CSS tangan
web/static/htmx.min.js            HTMX satu file (vendored, versi dipin)
web/static/icons/*.svg            ikon Material Symbols (inline via template)
docs/ARCHITECTURE.md              dokumen ini
docs/PARITY.md                    (Fase 6) tabel paritas vs sistem lama
docs/DEPLOY.md                    (Fase 7) systemd, PKGBUILD, akses HP
packaging/banksal.service        (Fase 7) systemd user unit
packaging/PKGBUILD                (Fase 7)
```

Kepemilikan per fase ada di §11. Satu penulis per file: fase yang tidak
disebut pemilik file tidak boleh mengeditnya.

---

## 4. Konfigurasi

`.env` di root repo (tidak di-commit) dibaca lebih dulu, lalu env asli menimpa.
Semua nilai divalidasi saat boot; gagal validasi = keluar dengan pesan jelas.

Semua variabel bootstrap memakai prefix `BANKSAL_`. Selama satu rilis nama lama
masih dibaca sebagai alias — `PORTAL_ADDR`, `ADDON_ADDR`, `BD_DB_PATH`,
`BD_CACHE_DIR`, `BD_ADMIN_PASSWORD`, `BD_MEDIA_SECRET`, `BD_INSECURE`,
`BD_PUBLIC_BASE_URL` — dan nama `BANKSAL_*` menang bila keduanya diisi
(`TestEnvAliases`). Alias ini jalur migrasi, bukan fitur: hapus setelah operator
memindahkan berkas env-nya.

| Env | Default | Catatan |
|---|---|---|
| `BANKSAL_PORTAL_ADDR` | `:8080` | listener konsol |
| `BANKSAL_ADDON_ADDR` | `:8081` | listener addon |
| `BANKSAL_DB_PATH` | `data/banksal.db` | direktori dibuat otomatis |
| `BANKSAL_CACHE_DIR` | `.cache` | blok media + bitmap |
| `BANKSAL_ADMIN_PASSWORD` | — | **wajib**; kata sandi operator tunggal |
| `BANKSAL_INSECURE` | `0` | `1` = cookie tanpa `Secure` (hanya dev/http) |
| `BANKSAL_MEDIA_SECRET` | — | kosong → dibaca/dibuat di `.media-secret` (0600) |
| `BANKSAL_PUBLIC_BASE_URL` | — | kosong → skema+Host dari request |
| `BITCHORD_AUTH_MODE` | `log` | `off` \| `log` \| `enforce` (lihat §8.1) |
| `BITCHORD_HOSTS` | — | hostname publik, dipakai log/healthz saja |
| `CATALOG_BASE` | `https://tracks.monochrome.st` | katalog |
| `UPSTREAM_FALLBACKS` | — | koma, dicoba setelah `CATALOG_BASE` |
| `STREAM_BASE` | — | koma, host audio; default = katalog |
| `UPSTREAM_SESSION_FILE` | — | file token `?s=` audio; dibaca ulang tiap detik |
| `UPSTREAM_SESSION` | — | token `?s=` statis (butuh restart); kalah dari file |
| `UPSTREAM_USER_AGENT` | UA Chrome desktop | override |
| `LIBRARY_MODE` | `upstream` | `upstream` = katalog Monochrome · `local` = koleksi sendiri (§16) |
| `BANKSAL_LIBRARY_DIR` | — | akar berkas audio mode `local`; dipakai importer, wajib bila R2 kosong |
| `BANKSAL_PRESIGN_TTL` | `900` | umur presigned URL R2 (detik), maksimal 604800 |
| `R2_ACCOUNT_ID` | — | akun Cloudflare; boleh diganti `R2_ENDPOINT` |
| `R2_ACCESS_KEY_ID` | — | token akses R2 (S3 API) |
| `R2_SECRET_ACCESS_KEY` | — | secret token akses R2 |
| `R2_BUCKET` | — | bucket tujuan/asal byte audio (mis. `bank-music-flac`) |
| `R2_ENDPOINT` | — | kosong → `https://<R2_ACCOUNT_ID>.r2.cloudflarestorage.com` |
| `R2_PREFIX` | — | awalan key objek di bucket, opsional |
| `BANKSAL_WEB_ORIGINS` | — | origin frontend SPA untuk `/api/v1/*` (koma), harus same-site |
| `DAILY_TRACKS_PER_IP` | `120` | seed `kuota_per_ip` |
| `DAILY_BUDGET_GB` | `20` | seed `budget_harian` |
| `MEDIA_CONCURRENCY` | `3` | seed `stream_bersamaan` |
| `KEY_TTL_DAYS` | `30` | seed `durasi_maksimal_key` |
| `KEY_MAX_DAILY_TRACKS` | `60` | seed `kuota_maks_per_key` |
| `KEY_CREATE_PER_HOUR` | `5` | seed `buat_key_per_jam` |
| `STREAM_TTL_SECONDS` | `21600` | umur signed URL (6 jam) |
| `DOWNLOAD_CONNECTIONS` | `6` | fetch paralel per track |
| `DOWNLOAD_BLOCK_KB` | `256` | ukuran blok |
| `DOWNLOAD_FIRST_KB` | `64` | blok pertama |
| `DOWNLOAD_AHEAD_SECONDS` | `45` | window baca ke depan |
| `DOWNLOAD_AHEAD_MAX_MB` | `48` | plafon window |
| `DOWNLOAD_IDLE_MS` | `20000` | stop fetch tanpa pembaca |
| `UPSTREAM_STALL_MS` | `15000` | abort koneksi diam |
| `CACHE_MAX_MB` | `2048` | plafon disk cache |
| `CACHE_PRUNE_MS` | `60000` | interval prune |
| `LOG_LEVEL` | `info` | `debug\|info\|warn\|error` |

**Settings runtime** (tabel `settings`) adalah sumber kebenaran untuk enam angka
yang bisa diubah admin. Env hanya **nilai awal** saat DB pertama kali dibuat
(`INSERT OR IGNORE`); tidak ada penimpaan setelahnya, jadi mengubah env pada
instalasi yang sudah berjalan tidak berefek dan bisa menyesatkan. Karena itu
`.env.example` mengomentari keenam variabel tersebut dan mengarahkan ke
`/admin/pengaturan`. Kunci: `durasi_maksimal_key`, `kuota_per_ip`,
`kuota_maks_per_key`, `budget_harian`, `stream_bersamaan`, `buat_key_per_jam`.
Perubahan berlaku untuk request berikutnya (cache settings 1 detik); key yang
sudah terbit tidak berubah.

Yang tetap wajib env karena harus ada sebelum web/DB hidup: listener, path DB
dan cache, kata sandi operator, secret media, dan daftar proxy tepercaya.
Sisanya (upstream, tuning cache, log) adalah operasional dan butuh restart.

---

## 5. Database

`PRAGMA user_version` = 1 setelah migrasi pertama. Migrasi berikutnya hanya
menambah (`ALTER TABLE`/`CREATE`), tidak pernah merusak data.

```sql
CREATE TABLE keys (
  id            INTEGER PRIMARY KEY,
  hash          TEXT NOT NULL UNIQUE,      -- sha256 hex dari key
  hint          TEXT NOT NULL,             -- 6 char setelah prefix
  password_hash TEXT,                      -- argon2id PHC; NULL = key admin
  note          TEXT,                      -- nama addon, <= 40 char
  created_at    INTEGER NOT NULL,          -- unix detik
  expires_at    INTEGER NOT NULL,          -- unix detik, = created_at + durasi
  revoked_at    INTEGER,
  unlimited     INTEGER NOT NULL DEFAULT 0,
  daily_mb      INTEGER,                   -- override, NULL = global
  daily_tracks  INTEGER,                   -- override, NULL = global
  slots         INTEGER,                   -- override, NULL = global
  ip_hash       TEXT                       -- override, NULL = bebas
);

CREATE TABLE usage (
  key_id INTEGER NOT NULL,
  day    TEXT NOT NULL,                    -- YYYY-MM-DD WIB
  bytes  INTEGER NOT NULL DEFAULT 0,
  tracks INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (key_id, day)
);

CREATE TABLE usage_ip (
  day     TEXT NOT NULL,
  ip_hash TEXT NOT NULL,
  tracks  INTEGER NOT NULL DEFAULT 0,
  bytes   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, ip_hash)
);

CREATE TABLE settings (k TEXT PRIMARY KEY, v TEXT NOT NULL);

CREATE TABLE events (
  id      INTEGER PRIMARY KEY,
  at      INTEGER NOT NULL,
  kind    TEXT NOT NULL,
  key_id  INTEGER,
  ip_hash TEXT,
  detail  TEXT
);
CREATE INDEX events_at    ON events(at DESC);
CREATE INDEX usage_ip_day ON usage_ip(day, ip_hash);
```

`ip_hash` = `sha256(ip_salt + "|" + ip)[:32]`; `ip_salt` acak per instalasi,
disimpan di `settings` (`ip_salt`) dan dibuat saat pertama dipakai.

### 5.1 Akun operator (SchemaVersion 5)

Portal publik dihapus, jadi tiap orang punya akun. Migrasi v3→v4 aditif:

```sql
CREATE TABLE users (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name  TEXT NOT NULL,
  password_hash TEXT NOT NULL,          -- argon2id PHC (internal/auth)
  role          TEXT NOT NULL,          -- 'owner' | 'member'
  created_at    INTEGER NOT NULL,
  disabled_at   INTEGER,                -- NULL = aktif
  last_login_at INTEGER
);

ALTER TABLE keys ADD COLUMN user_id INTEGER REFERENCES users(id);
CREATE INDEX keys_user ON keys(user_id);
```

v4→v5 menambahkan kolom audit (aditif, event lama tetap `NULL`):

```sql
ALTER TABLE events ADD COLUMN user_id INTEGER REFERENCES users(id);
CREATE INDEX events_user ON events(user_id, at DESC);
```

`COLLATE NOCASE` membuat login dan keunikan username tidak peka kapitalisasi.
`keys.user_id` nullable: baris lama tetap `NULL`, key-nya tetap berfungsi (deploy
lama tidak mati) tetapi tidak tampil di panel member (§6.3). Akun owner pertama
dibuat saat boot dari `BANKSAL_ADMIN_PASSWORD` **hanya bila tabel `users`
kosong**; sesudah itu env tidak pernah menimpa user yang ada.

`events.user_id` diisi saat pelakunya diketahui: pembuatan key member, cabut
mandiri (`detail='mandiri'`), dan siklus akun (`user_create`, `user_disable`,
`user_password`). Jalur sistem (importer, cabut oleh admin lewat id) tetap
`NULL`/`detail='admin'`, jadi audit tidak berpura-pura tahu siapa yang menekan
tombol.

---

## 6. Permukaan HTTP

### 6.1 Konsol — `BANKSAL_PORTAL_ADDR`

| Method | Path | Auth | Hasil |
|---|---|---|---|
| GET | `/` | publik | halaman login (sama dengan `/masuk`); sesi aktif → beranda peran |
| GET | `/masuk` | publik | form login username + kata sandi |
| POST | `/masuk` | publik + CSRF anonim | verifikasi akun; sukses → cookie sesi 12 jam + beranda peran |
| POST | `/keluar` | sesi | hapus sesi, redirect `/masuk` |
| GET | `/saya` | sesi | ringkasan akun: key sendiri + pemakaian hari ini |
| GET | `/saya/key` | sesi | daftar key milik akun yang masuk |
| POST | `/saya/key` | sesi + CSRF | terbitkan key milik sendiri (`user_id` dari sesi, bukan form) |
| POST | `/saya/key/cabut` | sesi + CSRF | cabut key sendiri; id milik akun lain → **404** |
| GET | `/admin` | owner | Ringkasan admin |
| GET | `/admin/key?id=` | owner | halaman/dialog Edit Key (fallback non-HTMX) |
| POST | `/admin/buat` | owner + CSRF | buat key (tanpa Password Key) |
| POST | `/admin/ubah` | owner + CSRF | ubah nama, status, masa berlaku, slots, daily_tracks, daily_mb, unlimited |
| POST | `/admin/cabut` | owner + CSRF | set `revoked_at = now` |
| POST | `/admin/pulihkan` | owner + CSRF | `revoked_at = NULL` |
| POST | `/admin/hapus` | owner + CSRF | hapus permanen + usage |
| POST | `/admin/cabut-semua` | owner + CSRF | cabut semua key aktif |
| GET | `/admin/pengaturan` | owner | form 6 setelan |
| POST | `/admin/pengaturan` | owner + CSRF | simpan; validasi; gagal → nilai lama dipakai + pesan |
| GET | `/admin/pengguna` | owner | daftar akun + form buat/ubah |
| GET | `/admin/storage` | owner | penjelajah bucket R2 (folder, objek, unduh) |
| POST | `/admin/storage/indeks` | owner + CSRF | indeks satu objek R2 ke tabel `tracks` |
| POST | `/admin/pengguna/buat` | owner + CSRF | buat akun (username, display, role, password) |
| POST | `/admin/pengguna/ubah` | owner + CSRF | nonaktifkan akun atau reset kata sandi |
| GET | `/api/status?key=` | publik | JSON status/kuota (lihat §6.3) |
| GET/POST/DELETE | `/api/v1/session` | publik + CORS allowlist | sesi JSON untuk frontend SPA (docs/FRONTEND-MIGRATION.md) |
| GET | `/healthz` | publik | JSON `{ok, version, db, day}` |

Rute portal publik lama (`POST /`, `/buat`, `/cek`, `/hapus`) **tidak terdaftar
lagi di mux** — bukan sekadar disembunyikan di template, jadi `POST /buat`
menjawab 404. Semua POST memakai token CSRF (hidden input `csrf`) dan wajib
lolos cek `Origin`/`Sec-Fetch-Site` (§9); form login anonim memakai token
double-submit. Pola Post/Redirect/Get dipakai di semua POST, kecuali
`/saya/key` sukses (kode key harus tampil sekali tanpa redirect).

Otorisasi peran ditegakkan middleware (`ownerOnly`/`ownerPOST` untuk rute
admin, `userOnly`/`userPOST` untuk rute member): member yang memanggil rute
owner mendapat 403, dan key milik akun lain dijawab 404 — sama seperti pola
"key tidak dikenal = 404" di listener addon, supaya keberadaan key tidak bocor.

### 6.2 Addon — `BANKSAL_ADDON_ADDR`

Semua route di bawah prefix `/<key>/`; key dicocokkan lewat `sha256` dan harus
**Aktif** (tidak dicabut, belum kedaluwarsa, dan cocok `ip_hash` bila di-set).
Key tidak dikenal/dicabut/kedaluwarsa → `404 {"error":"not found"}`.

| Method | Path | Hasil |
|---|---|---|
| GET | `/<key>/manifest.json` | manifest BitChord |
| GET | `/<key>/healthz` | diagnostik JSON |
| GET | `/<key>/search?q=` | proxy katalog, bentuk respons seperti sistem lama |
| GET | `/<key>/stream/<id>` | JSON metadata track + URL bertanda tangan |
| GET/HEAD | `/<key>/media/<id>?exp=&sig=` | byte range audio (signed) |
| lain | apa pun | `404 {"error":"not found"}` |

`/stream` dan `/media` **tidak** memeriksa attestation per request (§8.1).

### 6.3 Bentuk JSON penting

`GET /api/status?key=` (tanpa password):

```json
{ "valid": true, "status": "aktif|dicabut|kedaluwarsa", "note": "AudioBridge Pro",
  "expires_at": 1798761600, "days_left": 26,
  "tracks_today": 14, "tracks_cap": 120,
  "budget_used": 9019431321, "budget_cap": 21474836480,
  "day": "2026-12-09", "reset_at": "00:00 WIB" }
```

`GET /<key>/healthz`:

```json
{ "ok": true, "auth": "log", "hosts": [], "catalogue": "https://tracks.monochrome.st",
  "cached": 3, "key": "am94f8", "unlimited": false,
  "daily": { "day": "2026-12-09", "used_bytes": 9019431321, "budget_bytes": 21474836480,
             "tracks_per_ip": 120, "addresses": 96 },
  "keyDaily": { "used_bytes": 0, "cap_bytes": null, "tracks": 0, "tracks_cap": 60, "slots": 3 } }
```

`GET /<key>/stream/<id>`:

```json
{ "url": "https://host/<key>/media/<id>?exp=1798761600&sig=...",
  "format": "flac", "quality": "LOSSLESS", "codec": "flac", "container": "flac",
  "mimeType": "audio/flac", "manifest": "none", "encrypted": false,
  "sampleRate": 96000, "bitDepth": 24, "bitrate": 4608000, "channels": 2 }
```

Field `sampleRate`/`bitDepth`/`bitrate`/`channels` hanya dikirim bila berhasil
dibaca dari 1 KiB pertama (FLAC STREAMINFO). `format` = container atau codec.

### 6.4 Kode status & header

- Kuota harian habis: **403** (bukan 429), body teks polos persis
  `daily-tracks` atau `daily-budget`, plus `Retry-After: <detik ke 00:00 WIB>`
  dan `Cache-Control: no-store`.
- Rate limit (slot stream, buat key, login): **429** untuk addon
  (body `rate-limit` + `Retry-After`); untuk konsol dirender sebagai halaman
  dengan copy dari States.
- Track tidak ada di katalog: `404`. Upstream 502/timeout saat track valid:
  `503` + `Retry-After: 3`.
- Sesi audio upstream ditolak (token `?s=` kosong/kedaluwarsa):
  `502 {"error":"upstream session expired"}` + `Retry-After: 60`. Sengaja bukan
  503: retry tidak akan pernah berhasil sampai operator mengganti token.
- Signed URL salah/kedaluwarsa: `403 {"error":"link expired or invalid"}`.
- Range tidak bisa diparse: `416` + `Content-Range: bytes */<total|*>`.
- Manifest: `Cache-Control: public, max-age=600`. Media: `private, max-age=3600`.
  JSON lain: `no-store`.

---

## 7. Meteran & rate limit

Semua counter hidup di `internal/limits`, aman `-race`, di-*flush* ke DB tiap
**5 detik** dan saat shutdown. DB adalah catatan; memori adalah hot path.

### 7.1 Per-IP per hari (fairness)

- Set `trackID` distinct per `ip_hash` per hari; cap `settings.kuota_per_ip`.
- Replay/seek/reconnect gratis: track yang sudah ada di set tidak menambah.
- Track yang tidak ada (404) tidak pernah dibooking.
- Booking terjadi saat `/stream` **akan** menjawab 200 (setelah metadata siap).

### 7.2 Budget byte global per hari (tagihan)

- Jumlah byte yang benar-benar ditulis ke klien (bukan `Content-Length`).
- Cap `settings.budget_harian` × 1024³.
- Habis → request track baru ditolak `403 daily-budget`; stream yang sedang
  berjalan dibiarkan selesai.
- Byte dari key `unlimited=1` **tidak** masuk total ini.

### 7.3 Override per key (hanya memperketat)

`daily_tracks` (distinct track key itu per hari), `daily_mb` (byte key itu per
hari), `slots` (track bersamaan key itu), `ip_hash` (key hanya sah dari satu
alamat). NULL/0 = ikut global. Override di atas nilai global diabaikan
(di-clamp ke global) — label "memperketat" harus benar.

### 7.4 Slot stream

- Distinct track bersamaan per IP ≤ `settings.stream_bersamaan`
  (override `slots` per key bila lebih kecil).
- Range request untuk track yang sama tidak menambah slot.
- Slot dilepas saat response selesai/klien memutus.

### 7.5 Rate limit lain

- Buat key (portal): 5 per jam per IP (`buat_key_per_jam`), jendela bergulir.
- Login admin: 5 kegagalan beruntun → jeda 15 menit per IP; pesan memuat sisa
  percobaan.
- Tidak ada token bucket request/min (sengaja tidak dibawa dari sistem lama).

### 7.6 Restart

Saat boot, counter hari ini di-seed dari `usage`/`usage_ip` (jumlah, bukan
daftar track). Konsekuensi yang diterima: setelah restart, replay track yang
sudah dibooking bisa terhitung sekali lagi sampai cap. Tidak ada tabel track
per hari; jangan menambahkannya tanpa keputusan produk baru.

---

## 8. Data plane

### 8.1 Manifest

```json
{ "id": "st.efzyn.monochrome",
  "name": "BANKSAL — Bank Musik",
  "version": "2.0.0",
  "description": "BitChord bridge to the Monochrome catalogue. Codec and bit depth are read from the real stream.",
  "resources": ["search", "stream"],
  "allowDownloads": 0,
  "checkValidLossless": 0,
  "settings": [{ "key": "quality", "type": "select", "label": "Audio quality",
                 "default": "max",
                 "options": [{ "label": "Best available (as stored upstream)", "value": "max" }] }] }
```

`bitchordAuth: true` **hanya** bila `BITCHORD_AUTH_MODE=enforce`. Verifikasi
attestation per request **tidak** diport pada rewrite ini (lihat §14); mode
hanya mengatur flag manifest dan dicatat di log/healthz. `resources` selalu
`["search","stream"]`.

### 8.2 Search

`GET /<key>/search?q=` → proxy `CATALOG_BASE/search?q=`, lalu:

- buang `playable === false`, ambil maksimal 15 track;
- ambil judul album untuk maksimal 8 `releaseId`, paralel 4;
- bentuk track: `id,title,artist,album,duration,artworkURL,format,audioQuality,isrc`;
- `duration` dalam detik; `format` default `flac`; `audioQuality` `LOSSLESS`
  kecuali container `mp4` (`HIGH`);
- cache hasil 10 menit per query (case-insensitive), `X-Cache: HIT|MISS`;
- upstream 429 → teruskan `Retry-After` dan 429; upstream mati → 502.

### 8.3 Stream metadata

1. Cari key; kalau tidak aktif → 404.
2. Ambil slot stream (429 bila penuh).
3. Cek kuota (403 bila habis).
4. Pastikan job cache untuk track dimulai; tunggu metadata maksimal 2500 ms
   (mime/codec dari 1 KiB pertama, total byte, bitrate).
5. Unknown track → 404; upstream gagal → 503 + `Retry-After: 3`.
6. Booking unit track, lalu kirim JSON + signed URL. Slot dilepas setelah
   response selesai.

### 8.4 Signed URL

- `exp` = unix detik sekarang + `STREAM_TTL_SECONDS` (21600).
- `sig` = `base64url_raw(HMAC-SHA256(MEDIA_SECRET, path + "." + exp))`,
  `path` = `EscapedPath()` request (`/<key>/media/<id>`).
- Verifikasi: `exp` numerik & belum lewat, lalu bandingkan HMAC dengan
  `hmac.Equal`.
- Secret dari `BANKSAL_MEDIA_SECRET`; bila kosong baca `.media-secret`, bila tidak
  ada/`<32` char buat baru 32 byte hex mode 0600.

### 8.5 Media (range proxy)

- Layout: `.cache/<id>.audio` (sparse) + `.cache/<id>.blocks.json`
  (`{total, firstKB, blockKB, done:[index]}`). Tanpa bitmap = fetch ulang.
- Ukuran total: `Range: bytes=0-0` ke `STREAM_BASE/track/<id>`; baca
  `Content-Range`/`Content-Length`. Gagal di semua base → error.
- Blok: pertama 64 KiB, sisanya 256 KiB. Fetch paralel
  `DOWNLOAD_CONNECTIONS=6`; satu fetch per `(track, blok)` (singleflight).
- Fetch blok: `Range: bytes=<start+have>-<end>`, tulis dengan `WriteAt`,
  resume dari `have` bila putus; maksimal 4 percobaan, backoff 300 ms × attempt;
  abort bila tidak ada byte selama `UPSTREAM_STALL_MS` (15 s).
- Window: `DOWNLOAD_AHEAD_SECONDS × bitrate/8`, plafon
  `DOWNLOAD_AHEAD_MAX_MB`; bila bitrate tidak diketahui pakai 24 blok.
- Pembaca menunggu blok yang diminta (timeout 90 s); blok yang gagal dicoba
  sekali lagi sebelum error.
- Job berhenti fetch setelah `DOWNLOAD_IDLE_MS` tanpa pembaca; file + bitmap
  tetap untuk request berikutnya.
- Prune tiap `CACHE_PRUNE_MS`: total > `CACHE_MAX_MB` → hapus LRU (mtime
  terakhir dipakai); jangan evict file yang punya pembaca aktif.
- Range diteruskan apa adanya: `200` untuk tanpa Range, `206` untuk Range sah,
  `416` untuk Range tidak sah, dukung `HEAD`.
- Content-Type ditentukan dari 8 byte pertama: `fLaC`→audio/flac,
  `OggS`→audio/ogg, `ID3`/MPEG sync→audio/mpeg, `RIFF`/`FORM`→audio/wav,
  `ftyp`→audio/mp4; fallback `application/octet-stream`.
- Byte accounting hanya untuk byte yang benar-benar ditulis; `HEAD` = 0;
  unlimited tidak menambah budget global.

### 8.6 Upstream

- Search: `GET <CATALOG_BASE>/search?q=`.
- Judul album: `GET <CATALOG_BASE>/release/<id>` (baca field judul; cache 10 mnt).
- Audio: `GET <STREAM_BASE atau CATALOG_BASE>/track/<id>` dengan `Range`.
- Sesi audio: katalog menolak `/track/` tanpa `?s=<session>` (`401
  SESSION_REQUIRED`). banksal menempelkan token dari `UPSTREAM_SESSION_FILE`
  (dibaca ulang tiap detik; menang atas env) atau `UPSTREAM_SESSION` (statis).
  File menerima token mentah atau JSON `{"session":"…","expires":…}` — bentuk
  isi localStorage `playback-session` klien resmi. Tanpa token, URL dikirim apa
  adanya dan handler menjawab `502 upstream session expired`.
- 401/403 dari endpoint audio = `ErrSessionRejected`: fatal, tidak dicoba ke
  base lain, dan job cache ditandai gagal (bukan retry 4×).
- UA dari `UPSTREAM_USER_AGENT`; timeout 15 s; fallback base berurutan.
- Jangan mengubah/menambah endpoint upstream di luar ini.

---

## 9. Auth admin, sesi, CSRF

- Kata sandi operator: `BANKSAL_ADMIN_PASSWORD`, di-hash argon2id (m=64 MiB, t=3,
  p=2, salt 16 B) saat boot, disimpan di memori sebagai string PHC. Login
  memverifikasi dengan `argon2.IDKey` + `subtle.ConstantTimeCompare`.
- Sesi: token 32 byte acak (base64url) → `map[token]{expires, csrf}` di memori.
  TTL 12 jam. Restart = semua sesi keluar (satu operator, dapat diterima).
- Cookie `bd_session`: `HttpOnly`, `SameSite=Strict`, `Secure` kecuali
  `BANKSAL_INSECURE=1`, `Path=/`, `Max-Age=43200`.
- CSRF: token 32 byte per sesi, dikirim sebagai hidden `csrf`; semua POST wajib
  cocok (`subtle.ConstantTimeCompare`). Selain itu: bila `Origin` ada, host-nya
  harus sama dengan `Host` request; bila `Sec-Fetch-Site` ada, nilainya harus
  `same-origin` atau `none`. Gagal → 403.
- `/admin*` tanpa sesi → redirect `/masuk` (GET) atau 403 (POST non-form).
- Pesan gagal login memakai copy States: "Kata sandi salah. Sisa N percobaan
  sebelum jeda 15 menit."

---

## 10. UI (SSR + HTMX)

- Sumber copy: halaman **01 Screens** + **03 States** di
  `design/banksal-ui.figcraft`. Copy di States **final**; jangan dikarang.
  Ekstraksi teks dari file desain boleh memakai skrip baca-saja; hasilnya tidak
  di-commit sebagai sumber baru.
- Token (dari `design/README.md`): canvas `#050507`, surface `#08090D`, kaca
  `#FFFFFF0B` + border `#FFFFFF17`, radius 26/18/999, shadow
  `0 20 50 #00000080`; ink `#F5F5F7`, soft `#B4B4BC`; accent `#FF2D55`, primary
  `#D81139`; success `#22C55E`, warning `#F59E0B`, error `#FF6B7B`.
  Font: Alata (display), Instrument Sans (UI), Spline Sans Mono (angka/key).
  Di-*self-host*: salin TTF dari
  `~/.var/app/ai.storyteller.figcraft/data/fonts/{Alata-Regular,InstrumentSans,SplineSansMono}.ttf`
  ke `web/static/fonts/` (ketiga font OFL; sertakan catatan lisensi singkat),
  lalu `@font-face` lokal — tanpa CDN. Fallback sistem bila file tidak ada.
- Grid: ≥1024 px 12 kolom, lebar maks 1240 px (portal 7/5); 640–1023 px dua
  kolom KPI dan **tabel wajib jadi kartu** (bukan scroll horizontal);
  <640 px satu kolom + dock bawah (Beranda / Admin).
- Target sentuh ≥44 px di mobile; kontras teks ≥4.5:1.
- Ikon: SVG inline (Material Symbols, path 24-grid dari `design/icons24.json`).
  Tanpa emoji.
- HTMX untuk dialog (Tambah/Edit/Hapus/Key Terbit), toast, dan filter tabel;
  semua alur tetap berfungsi tanpa JS (form POST + halaman penuh).
- State yang wajib ada: cek valid/tidak valid/kedaluwarsa/kuota habis, rate
  limit buat key, gagal simpan, tabel kosong, filter kosong, traffic kosong,
  feedback pengaturan (tersimpan/invalid/belum disimpan), toast
  sukses/disalin/error, sesi habis, akses ditolak.
- Format angka `id-ID`: ribuan `.`, desimal `,`, GB satu desimal
  (`8,4 / 20 GB`), tanggal `4 Jan 2027`, "sisa N hari".
- Halaman wajib: Portal, Login, Admin Ringkasan, Admin API Key, Admin
  Pengaturan, dialog Tambah/Edit/Hapus/Key Terbit, dialog Cabut portal.

---

## 11. Fase & tiket Kanban

Board `banksal`, workspace `dir:/home/efzyn/Project/banksal`, urutan ketat.
Fase 3 dan 4 boleh paralel setelah Fase 2; Fase 5 menunggu keduanya.

| Fase | Owner | Isi | File yang dimiliki | Depends |
|---|---|---|---|---|
| 0 | helm | scaffold: git init, go.mod, config, store+migrasi, main dua listener, `/healthz`, graceful shutdown, `CGO_ENABLED=0` build | `go.mod`, `go.sum`, `cmd/`, `internal/config/`, `internal/store/store.go`, `.gitignore`, stub `internal/addon/server.go`, stub `internal/console/server.go` | — |
| 1 | forge | store + keys: generate/hint/sha256, argon2id password, status, revoke/restore/delete, override fields, settings + seed | `internal/store/keys.go`, `internal/store/events.go`, `internal/store/settings.go`, `internal/auth/password.go` | 0 |
| 2 | forge | limits: counter per-IP/budget/per-key, WIB, snapshot 5 s, slot, lock, `-race` | `internal/limits/`, `internal/store/usage.go` | 1 |
| 3 | forge | data plane: upstream client, manifest, search, stream, media, cache blok, signed URL | `internal/upstream/`, `internal/addon/**` | 2 |
| 4 | pixel | konsol SSR: semua layar + state, HTMX, responsif, CSS token | `web/**`, `internal/console/server.go`, `internal/console/*_view.go` | 2 |
| 5 | forge | wiring: sesi+CSRF, CRUD admin, pengaturan, `/api/status`, form portal | `internal/auth/session.go`, `internal/console/handlers_*.go`, `cmd/banksal/main.go` | 3, 4 |
| 6 | sentry | verifikasi: `docs/PARITY.md`, smoke test port, uji kuota e2e, uji stream (range, seek, 2 pembaca, eviction) | `docs/PARITY.md`, `*_test.go`, perbaikan bug minimal | 5 |
| 7 | helm | packaging: systemd user unit, PKGBUILD, `docs/DEPLOY.md`, akses HP | `packaging/`, `docs/DEPLOY.md` | 6 |

Aturan per tiket:

- Baca `docs/ARCHITECTURE.md` lebih dulu; dokumen itu menang atas tebakan.
- Baca hanya file sistem lama yang relevan:
  `/home/efzyn/Project/BitChord-Addon-efzyn/src/addon/server.mjs`,
  `src/shared/store.mjs`, `src/portal/routes/*.mjs`.
- Jangan mengedit file milik fase lain; jangan menyentuh `design/`.
- Jangan commit/push kecuali diminta. Tanpa remote.
- Bukti = perintah + output asli (exit code), bukan klaim. Kalau gagal,
  laporkan apa adanya dan blokir dengan alasan konkret.

---

## 12. Verifikasi (definisi selesai)

Semua fase: `CGO_ENABLED=0 go build ./...` dan `go vet ./...` bersih; `go test
-race ./...` untuk paket yang punya test.

Fase 0:
```bash
CGO_ENABLED=0 go build -o bin/banksal ./cmd/banksal && ./bin/banksal &   # gagal tanpa BANKSAL_ADMIN_PASSWORD
curl -s localhost:8080/healthz          # {"ok":true,...}
kill %1
sqlite3 data/banksal.db 'PRAGMA user_version; PRAGMA journal_mode;'   # 1|wal
```

Fase 1: unit test status key (aktif/dicabut/kedaluwarsa), expiry dipaksa 30
hari, argon2id verify/tolak, revoke portal salah password ditolak, delete
menghapus usage.

Fase 2: unit test batas per-IP (track ke-121 ditolak), replay gratis, budget
habis, unlimited tidak menambah budget, override memperketat, hari WIB, dan
`go test -race`.

Fase 3: integrasi dengan `httptest` upstream palsu — manifest flag per mode,
search memetakan 15/8, `/stream` menolak kuota dengan 403 + Retry-After,
`/media` 200/206/416/HEAD, signed URL kedaluwarsa 403, cache menulis bitmap,
dua pembaca bersamaan, eviction tidak memutus pembaca. Smoke live ke
`tracks.monochrome.st` hanya bila jaringan tersedia (tandai "live").

Fase 4: render tiap halaman/state tanpa error template; screenshot 390 px dan
1440 px; tabel berubah jadi kartu di 800 px; tidak ada scroll horizontal;
kontras dan target sentuh diperiksa.

Fase 5: login (salah 5× → jeda), sesi 12 jam, CSRF tanpa token → 403, Origin
asing → 403, CRUD admin, pengaturan invalid ditolak, `/api/status` benar.

Fase 6: `docs/PARITY.md` (tabel perilaku lama vs baru, termasuk yang sengaja
tidak dibawa), port smoke test Node lama vs Go pada input sama, uji kuota
end-to-end, uji stream (range, seek, 2 pembaca, eviction).

Fase 7: `systemctl --user` unit terpasang & hidup, build PKGBUILD sukses,
`docs/DEPLOY.md` memuat peringatan `BANKSAL_ADMIN_PASSWORD` wajib saat bind
`0.0.0.0` + Tailscale/Caddy.

---

## 13. Operasional (ringkas)

- Binary tunggal, dijalankan systemd user unit; `Restart=always`,
  `RestartSec=3`; `EnvironmentFile=%h/.config/banksal/env`.
- Data persisten: `data/`, `.cache/`, `.media-secret`. Backup `data/`.
- Bind `0.0.0.0` hanya bila `BANKSAL_ADMIN_PASSWORD` diisi dan akses dibatasi
  Tailscale/Caddy; `BANKSAL_INSECURE=1` hanya untuk http lokal.
- Log JSON; jangan pernah mencetak key/password/sig mentah.

---

## 14. Yang sengaja tidak dibawa dari sistem lama

| Lama | Baru | Alasan |
|---|---|---|
| `ADDON_KEYS`/`ADDON_PATH` env | tabel `keys` | key diterbitkan lewat portal/admin |
| `MEDIA_MODE=direct` | selalu proxy bertanda tangan | melindungi katalog & kuota |
| Verifikasi attestation BitChord (`bitchord-addon-auth.mjs`) | tidak diport; mode hanya mengatur flag manifest | di luar cakupan §6; dicatat di PARITY |
| `RATE_LIMIT_PER_MIN`/burst | tidak ada | tidak diminta §3 |
| `max_active_keys`, `signup_per_ip_per_day`, Turnstile | tidak ada | diganti 5 key/jam/IP |
| Input tanggal kedaluwarsa per key | durasi hari ≤ maksimal | §2 |
| Quota per key sebagai pemegang kuota | kuota per IP + budget server | §2 |

---

## 15. Keputusan implementasi (spesifikasi diam; bisa dikoreksi)

1. Key base32 **huruf kecil** RFC 4648, 26 karakter; `hint` = 6 karakter
   setelah prefix.
2. Signed URL: `HMAC(path + "." + exp)`, base64url tanpa padding, `exp` unix.
3. Body 403/429 teks polos (`daily-tracks`, `daily-budget`, `rate-limit`),
   bukan JSON — sesuai §3 "403 body".
4. Manifest `id` **berubah** menjadi `st.efzynx.banksal` saat rename, meskipun
   biasanya identitas addon dipertahankan: server dan produknya berganti nama,
   dan `id` lama menyebut katalog pihak ketiga yang bukan lagi sumber utamanya.
   Konsekuensi yang diterima: sumber addon di BitChord tersimpan per `id`, jadi
   pengguna menambahkan ulang dengan key yang sama (`CHANGELOG.md`).
   `name` = `BANKSAL — Bank Musik`, `version` dari build.
5. DB default `data/banksal.db`; cache `.cache`.
6. Sesi disimpan di memori (restart = logout), CSRF per sesi.
7. Body request dibatasi 64 KiB; form hanya `application/x-www-form-urlencoded`.
8. `/api/status` tidak butuh password (key itu sendiri rahasianya), tanpa rate
   limit tambahan.
---

## 16. Pustaka sendiri (`LIBRARY_MODE=local`)

Mode `local` mengubah sumber kebenaran tanpa mengubah protokol: BitChord tetap
memanggil `/{key}/search`, `/{key}/stream/{id}`, `/{key}/media/{id}`, dan bentuk
JSON-nya identik dengan mode `upstream`. Yang berbeda hanya dari mana datanya
datang.

```
BitChord ──GET /{key}/search?q=──► BANKSAL ──► SQLite (FTS5)
         ├─GET /{key}/stream/{id}─► BANKSAL ──► metadata baris tracks
         │                                  └► presign SigV4 ──┐
         └──────────── GET (Range) ◄───────────────────────────┴─► R2
```

### 16.1 Skema (SchemaVersion 3)

Tabel `tracks` menyimpan metadata hasil baca tag, ukuran, dan hash isi berkas.
`tracks_fts` adalah indeks FTS5 **external content** (`content='tracks'`), jadi
tidak menyimpan salinan teks: indeks membaca kolom dari `tracks` lewat `rowid`.
Tiga trigger (`tracks_ai`, `tracks_au`, `tracks_ad`) menjaganya sinkron — tanpa
trigger, hasil pencarian tetap "lama" setelah impor ulang, tanpa error apa pun.

Migrasi v2→v3 aditif: instance lama naik tanpa kehilangan baris `keys`,
`usage`, atau `settings` (`TestMigrateV2ToV3IsAdditive`).

### 16.2 Tag

| Format | Kualitas dibaca dari | Tag dibaca dari |
|---|---|---|
| FLAC | blok `STREAMINFO` (tipe 0) | `VORBIS_COMMENT` (tipe 4) |
| ALAC/AAC (`.m4a`, `.alac`) | `stsd` → sample entry + cookie `alac` | `moov/udta/meta/ilst` |

Parser (`internal/library`) hanya membaca header dan blok tag: total byte dibaca
dibatasi 4 MiB per berkas, blok `PICTURE`/`covr` dilewati tanpa dimuat, dan
berkas rusak menghasilkan error bertipe — importer melanjutkan ke berkas
berikutnya. Parsing `STREAMINFO` FLAC memakai `internal/audio` yang juga dipakai
probe cache: satu implementasi, dua pemakai.

Tag yang tidak ada bukan kegagalan: judul diambil dari nama berkas (nomor track
di depan dibuang), artis dari nama folder induk, dan fakta itu dicatat di
`events` sebagai `import_notag`.

### 16.3 Impor

```
banksal import --dir ~/Music            # telusuri, baca tag, tulis tracks
banksal import --dir ~/Music --dry-run  # baca + hash, tidak menulis
banksal import --dir ~/Music --prune    # hapus baris yang berkasnya hilang
```

Idempoten terhadap isi berkas (`content_hash`): path sama + hash sama tidak
menyentuh DB; hash beda memperbarui baris dan **mempertahankan `id`** supaya URL
`/stream` yang sudah beredar tidak menunjuk track yang hilang; audio identik di
path lain dihitung `duplikat` dan tidak ditambahkan.

### 16.4 Byte

| Storage | `/stream` | `/{key}/media/{id}` |
|---|---|---|
| disk lokal | URL `/media` bertanda tangan (HMAC) | menyajikan berkas, Range/206/416/HEAD |
| R2 | presigned URL (klien mengambil langsung) | 302 ke presigned URL |

Pemilihan storage eksplisit saat boot: keempat nilai inti `R2_*` terisi → R2,
semuanya kosong → disk lokal, sebagian terisi → boot ditolak (`TestR2Validation`).
Tidak ada fallback diam-diam dari R2 ke disk: berkasnya mungkin memang tidak ada
di disk, dan kesalahan yang tersamar lebih mahal daripada boot yang gagal.

`/stream` **tidak** memakai 302: responsnya JSON, dan BitChord mengambil `url`
apa adanya. Untuk R2, URL itu presigned SigV4 dengan masa berlaku
`BANKSAL_PRESIGN_TTL` (default 900 detik). `/media` pada mode R2 menjawab 302 ke
presigned URL yang sama dan **tidak** memakai slot stream maupun kuota byte —
byte-nya keluar dari R2, bukan dari server ini. Kuota tetap ditegakkan di
`/stream`, satu hitungan per track (bukan per Range), supaya satu track tidak
terhitung empat kali.

### 16.5 Klien R2 tanpa SDK

`internal/storage/r2` mengimplementasikan SigV4 sendiri (~500 baris) karena repo
ini hanya boleh bergantung pada `golang.org/x/crypto` dan `modernc.org/sqlite`.
Yang dipakai addon cuma tiga operasi: presign GET, `HEAD` (importer melewati
objek yang sudah ada), dan `PUT` (unggahan). `DELETE` dan `GET` ber-Range ada
untuk operasi manual dan jalur cadangan `/media`.

Bukti kebenaran signature bukan "jalan di R2": test memakai vektor resmi
`aws4_testsuite` (canonical request → string to sign → signature) dan contoh
presigned URL dari dokumentasi S3 (`TestPresignMatchesAWSExample`,
`TestSigV4HeaderValueTrim`). Satu jebakan yang sudah ditutup test: path objek
yang sudah ter-encode **tidak boleh** di-escape ulang oleh `url.URL` menjadi
`%2520` — signature menandatangani `%20`, jadi R2 akan menjawab 403 tanpa
menjelaskan sebabnya (`TestPresignPathEncodedOnce`).

Presigned URL **tidak** menandatangani header `Range`: klien boleh mengirim
`Range` apa pun dengan signature yang sama, dan R2 menjawab 206. Ini yang
membuat seek di BitChord bekerja tanpa server memproksi byte.

### 16.6 Unggah

```
banksal import --dir ~/Music --upload   # impor + unggah yang belum ada di bucket
```

Kunci objek = `track.path`, yaitu path relatif terhadap `--dir`
(`<Artist>/<Album>/<NN> - <Title>.<ext>`). Upload idempoten: `HEAD` dulu, dan
objek dengan ukuran sama dilewati; isi yang berubah diunggah ulang. `Put`
menandatangani sha256 body, dan hash itu diambil dari `content_hash` yang sudah
dihitung importer — tidak ada pembacaan berkas kedua. `Content-Type` berasal dari
codec yang tercatat (`audio/flac`, `audio/mp4`), bukan dari ekstensi.

`--upload` menolak `--dry-run`, dan menolak mode disk (`Local.Put` →
`ErrReadOnly`): berkasnya sudah ada di disk, tidak ada yang perlu dikirim.

### 16.7 Penjelajah bucket (`/admin/storage`)

Owner bisa melihat isi bucket tanpa membuka dashboard Cloudflare: daftar objek
per prefix (folder semu dari common prefix), ukuran, waktu, status katalog
(`Terindeks`/`Belum`), tautan **Unduh** presigned 5 menit, dan tombol **Indeks**.

`Indeks` menjalankan `library.IndexObject`: objek dialirkan sekali ke berkas
sementara sambil dihitung sha256-nya, tag dibaca dari berkas itu, lalu baris
`tracks` ditulis dan berkas sementara dihapus.

Indeks bisa massal: checkbox per objek + "Indeks terpilih", atau "Indeks semua
yang belum" yang memperluas sendiri di server (jalan tanpa JavaScript). Satu
permintaan dibatasi `bulkIndexMax` (25) objek, karena tiap objek diunduh penuh
untuk hash — batching besar hanya membuat satu request menggantung tanpa
progres. Filter `status=belum|sudah` dihitung per halaman (200 objek) dan
disebutkan di UI saat halaman terpotong. Audit mencatat satu event
`object_index_bulk` per batch, bukan satu per berkas. Jadi koleksi yang hanya ada di
bucket (folder dibuat di dashboard R2) bisa masuk katalog tanpa salinan lokal
permanen. Kunci objek = key relatif terhadap `R2_PREFIX`, sama dengan
`tracks.path`, sehingga `/stream` langsung menemukan objeknya.

`internal/storage.ListPage`/`Browser` adalah antarmuka opsional: konsol hanya
menampilkan penjelajah bila storage aktif adalah R2. Mode disk tidak punya kunci
objek, dan halaman menjelaskan itu alih-alih menampilkan tabel kosong.

Yang **belum** ada di halaman ini: unggah dan hapus. Unggah butuh presigned PUT
+ UI berbasis JavaScript (byte langsung browser → R2); hapus butuh keputusan
cascade katalog (baris `tracks` ikut dihapus atau ditolak). Keduanya sengaja
tidak dibuat setengah jadi.

### 16.8 Kualitas di manifest

`checkValidLossless: 0` dan setelan `quality` hanya punya satu nilai,
`original`: byte dikirim apa adanya. Menawarkan beberapa tingkat kualitas berarti
menampilkan label yang tidak sesuai isi berkas — kesalahan yang justru ingin
dihindari produk ini. `quality` di `/stream` diturunkan dari `codec` baris
`tracks` (`flac`/`alac` → `LOSSLESS`, `aac` → `HIGH`), bukan dari tebakan.
