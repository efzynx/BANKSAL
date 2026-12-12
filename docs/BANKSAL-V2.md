# BANKSAL v2 — Cetak Biru Arsitektur & Roadmap Kemandirian

Dokumen ini merangkum seluruh keputusan desain, arsitektur, identitas visual, keamanan, dan rencana pengerjaan bertahap untuk membawa **BANKSAL** menjadi platform *personal lossless FLAC cloud & player* yang sepenuhnya mandiri (lepas dari identitas, tema, dan kode warisan BitChord).

---

## 1. Visi Produk & Prinsip Inti

**Masalah yang diselesaikan**: Banyak penikmat audio lossless (FLAC/ALAC) ingin memutar koleksi pribadinya kapan saja tanpa mengorbankan puluhan hingga ratusan GB penyimpanan lokal di ponsel maupun laptop.

**Solusi BANKSAL v2**:
1. **Self-Hosted & Cloud-Flexible**: Koleksi dapat disimpan di disk VPS pribadi, bucket Cloudflare R2 utama, maupun bucket R2 pribadi masing-masing pengguna (*Bring Your Own Storage / BYO R2*).
2. **Hemat Resource & Biaya**:
   - Backend Go biner tunggal statis (`CGO_ENABLED=0`, RAM ~15 MB).
   - Streaming audio **100% direct presigned URL** dari R2 ke perangkat pengguna (0% beban CPU & bandwidth audio di VPS, tanpa transcoding server di v1).
   - Indeksasi hemat operasi R2 (1 file = 1 streaming `GET` Class B).
3. **Privasi Koleksi Pembelian Pribadi**: Model pustaka **Hybrid (Global + Vault Pribadi Terisolasi)** memastikan file asli hasil beli pengguna tidak terlihat, tidak bisa diputar, dan tidak bisa diunduh oleh pengguna lain.
4. **Ringan di Semua Perangkat**: Web Player + PWA super ringan (Svelte 5) untuk akses instan, dukungan **OpenSubsonic** sejak awal untuk player mobile/desktop pihak ketiga, dan repo khusus **Full Rust** (`banksal-player`) untuk aplikasi Desktop & Mobile native.

---

## 2. Ringkasan Keputusan Terkunci

| Area | Keputusan Final |
| :--- | :--- |
| **Kode Warisan `upstream`** | **Dihapus total** (`internal/upstream`, Monochrome, Turnstile, block cache, `LIBRARY_MODE=upstream`). |
| **BitChord Addon (`:8081`)** | **Dipertahankan permanen** sebagai antarmuka opsional/tambahan agar tetap kompatibel dengan player eksternal tanpa membatasi evolusi BANKSAL. |
| **Pembersihan Prefix & Cookie** | Migrasi *graceful*: API key baru `bks_live_` (key lama `bd_live_` tetap terbaca), cookie `banksal_session` & `banksal_csrf`, env `BITCHORD_*` -> `ADDON_*` (dengan fallback sementara). |
| **Struktur Repositori** | **2 Repo**: `banksal` (Backend Go + Web Player/PWA + Admin Console dalam 1 SPA Svelte 5) dan `banksal-player` (repo terpisah khusus Desktop & Mobile Full Rust). |
| **Model Pustaka** | **Hybrid**: Katalog Global (dikelola Admin) + Vault Pribadi Terisolasi per akun + Kuota GB per Tier (`free`, `pro`, `vvip`) + **BYO R2** terenkripsi. |
| **Protokol API** | 3 antarmuka: **BANKSAL Native REST API (`/api/v1/*`)**, **OpenSubsonic (`/rest/*`)** sejak awal, dan **BitChord Addon (`:8081`)**. |
| **Fitur MVP v1 Web/PWA** | Browse Artis/Album/Track, Filter Global/Pribadi, Persistent Lossless Player + Queue + MediaSession, Playlist/Favorit/Riwayat, Upload & Kelola Vault Pribadi + Meteran Kuota, Lirik Sinkron (embedded + `.lrc`), Offline Cache PWA. *(Tanpa transcoding server di v1)*. |
| **Identitas Visual & UI/UX** | **Tactile Retro-Modern Hi-Fi** (Dual Theme: default *Dark Matte Warm Hi-Fi Hardware* + toggle *Light Retro Sage/Silver Hardware*), layout *Spatial Icon Rail* di desktop + *Tactile Hardware DAP* di Now Playing/Mobile. |
| **Pengelolaan Tier & Billing** | **Bertahap**: Di v2.0 dikelola manual lewat Panel Admin (tier, kuota GB, toggle unlock BYO R2); integrasi pembayaran otomatis (Mayar + webhook untuk upgrade tier & donasi BYO Rp 5.000/bln) masuk fase lanjutan. |

---

## 3. Arsitektur Sistem (2 Repositori)

```mermaid
flowchart TB
    subgraph Clients["Klien Pemutar"]
        PWA["Web Player + PWA + Admin\n(Svelte 5 · Repo: banksal)"]
        RustApp["Desktop & Mobile Native\n(Full Rust: banksal-core + Slint)\nRepo: banksal-player"]
        SubClients["Player OpenSubsonic\n(Symfonium, Amperfy, Feishin)"]
        ExtAddon["Player Addon Eksternal\n(Opsional)"]
    end

    subgraph Server["BANKSAL Backend (Go Single Binary · Repo: banksal)"]
        API["REST API /api/v1/*\n(Session + Bearer Token)"]
        SubAPI["OpenSubsonic /rest/*\n(Subsonic App Token)"]
        AddonAPI["Addon API :8081/{key}/*"]
        VaultSvc["Vault, Quota & BYO Manager\n(AES-256-GCM + SSRF Guard)"]
        DB[("SQLite WAL + FTS5\nCatalog, Vault, Playlists,\nLyrics, Covers, Users")]
    end

    subgraph Storage["Penyimpanan Audio (Direct Presigned Stream)"]
        MainR2["Cloudflare R2 Utama / Disk Lokal\n• global/<Artis>/<Album>/*\n• vault/<user_id>/<Artis>/<Album>/*"]
        UserR2["BYO Cloudflare R2\n(Bucket Pribadi User)"]
    end

    PWA --> API
    RustApp --> API
    SubClients --> SubAPI
    ExtAddon --> AddonAPI

    API --> DB
    SubAPI --> DB
    AddonAPI --> DB
    API --> VaultSvc
    SubAPI --> VaultSvc
    VaultSvc --> DB

    VaultSvc -. "Presign / Index / Upload" .-> MainR2
    VaultSvc -. "Presign / Index / Upload" .-> UserR2

    PWA == "Direct Lossless FLAC Stream" ==> MainR2
    PWA == "Direct Lossless FLAC Stream" ==> UserR2
    RustApp == "Direct Lossless FLAC Stream" ==> MainR2
    RustApp == "Direct Lossless FLAC Stream" ==> UserR2
    SubClients == "302 Redirect Presigned" ==> MainR2
    SubClients == "302 Redirect Presigned" ==> UserR2
```

### Detail Arsitektur Repo Kedua (`banksal-player` — Full Rust)
Dipisah agar siklus rilis desktop/mobile (installer Windows/macOS/Linux, APK/AAB Android, IPA iOS, signing, toolchain Cargo/NDK/Xcode) tidak membebani repo server Go.
- **`banksal-core` (Shared Rust Crate)**:
  - Audio engine murni Rust: **`symphonia`** (decoder FLAC, ALAC, WAV, MP3, Opus, AAC tanpa ketergantungan FFmpeg) + **`cpal`** (output audio low-level lintas OS termasuk Android/iOS).
  - Gapless playback queue, cache offline lokal (SQLite/file terkelola), HTTP client untuk `/api/v1/*` (berkontrak OpenAPI).
- **Lapisan UI Native**:
  - **Rekomendasi utama: Slint** — renderer native ringan (tanpa WebView), hemat RAM, mendukung Desktop (Linux/macOS/Windows) sekaligus Mobile (Android/iOS) dalam 1 codebase. *(Catatan: perhatikan syarat lisensi GPLv3 / Royalty-Free Slint jika suatu saat rilis closed-source berbayar).*
  - **Alternatif Desktop-first: Iced** — 100% pure Rust berlisensi MIT (sangat matang di Desktop, namun dukungan mobile masih terbatas).

---

## 4. Desain Basis Data (Evolusi SQLite v6 -> v7)

Seluruh perubahan skema bersifat **aditif** agar data produksi yang sudah ada tetap aman saat upgrade.

### 4.1 Perubahan pada Tabel Eksisting
- **`users`**:
  - `tier TEXT NOT NULL DEFAULT 'free'` (`free` | `pro` | `vvip`)
  - `storage_quota_bytes INTEGER NOT NULL DEFAULT 1073741824` (misal default 1 GB, dapat dikonfigurasi global di `settings` & dioverride per user)
  - `storage_used_bytes INTEGER NOT NULL DEFAULT 0` (terjaga konsisten saat upload/hapus/sinkronisasi)
  - `byo_storage_enabled INTEGER NOT NULL DEFAULT 0` (0/1, di-unlock via Admin atau billing)
  - `byo_expires_at INTEGER` (opsional, epoch detik untuk masa aktif langganan/donasi)
- **`tracks`**:
  - `scope TEXT NOT NULL DEFAULT 'global'` (`global` | `personal`)
  - `owner_user_id TEXT` (`NULL` untuk Global; `users.id` untuk Vault Pribadi)
  - `storage_id TEXT` (`NULL` untuk storage utama server; `user_storages.id` untuk BYO R2)
  - `lyrics_text TEXT` (lirik polos atau format LRC dengan timestamp `[mm:ss.xx]`)
  - `lyrics_synced INTEGER NOT NULL DEFAULT 0` (1 jika berisi timestamp LRC)
  - *Constraint path unik berubah dari `UNIQUE(path)` menjadi unik per `(COALESCE(storage_id, ''), path)` agar path antar bucket BYO tidak saling bertabrakan.*
- **Indeks & Isolasi Query**:
  - Setiap query katalog/pencarian/stream WAJIB menerapkan klausa isolasi:
    - Mode `all`: `(scope = 'global' OR owner_user_id = ?)`
    - Mode `global`: `scope = 'global'`
    - Mode `personal`: `scope = 'personal' AND owner_user_id = ?`
  - Endpoint stream, cover, dan lirik WAJIB memverifikasi `track.scope == 'global' || track.owner_user_id == currentUser.ID` (kembalikan `404 Not Found` bila bukan pemiliknya agar keberadaan file pribadi tidak bocor).

### 4.2 Tabel Baru
1. **`user_storages`** (BYO R2 per akun):
   - `id`, `user_id`, `label`, `provider` (`r2` | `s3`), `endpoint`, `bucket`, `region`, `prefix`, `access_key_enc` (BLOB), `secret_key_enc` (BLOB), `status`, `last_verified_at`, `created_at`, `updated_at`.
2. **`playlists`** & **`playlist_tracks`**:
   - `playlists`: `id`, `user_id`, `name`, `description`, `cover_hash`, `created_at`, `updated_at`.
   - `playlist_tracks`: `playlist_id`, `track_id`, `position`, `added_at` (bisa mencampur track Global + Vault Pribadi milik user tersebut).
3. **`favorites`**:
   - `user_id`, `track_id`, `created_at` (Primary Key `(user_id, track_id)`).
4. **`play_history`**:
   - `id`, `user_id`, `track_id`, `played_at`, `duration_played_ms`, `source_client` (`web` | `pwa` | `opensubsonic` | `rust`).
5. **`subsonic_tokens`**:
   - `user_id` (PK), `username`, `secret_enc` (BLOB, terenkripsi AES-256-GCM agar server bisa memverifikasi `t = md5(secret + salt)` milik protokol Subsonic tanpa pernah menyimpan password utama user dalam plaintext), `created_at`, `last_used_at`.
6. **`api_tokens`** (untuk klien Native Rust `banksal-player` di masa depan):
   - `id`, `user_id`, `name`, `token_hash` (SHA-256), `scopes`, `created_at`, `last_used_at`, `revoked_at`.

---

## 5. Keamanan & Perlindungan Operasional

1. **Enkripsi Kredensial BYO R2 & Subsonic Token**:
   - Wajib memiliki master key `BANKSAL_ENCRYPTION_KEY` (32-byte base64/hex di `.env`).
   - Enkripsi **AES-256-GCM** dengan nonce acak per record + AAD (`user_id` + nama kolom) sehingga ciphertext tidak bisa dipindah antar akun.
   - Kredensial BYO R2 **tidak pernah** dikirim kembali ke frontend setelah disimpan (hanya tampilkan status tersambung, nama bucket, dan endpoint terpotong).
2. **Proteksi SSRF pada Endpoint BYO Storage**:
   - Hanya izinkan skema `https://`.
   - Default whitelist domain `*.r2.cloudflarestorage.com` (opsional dapat mengaktifkan S3 HTTPS publik terverifikasi), dan **tolak mutlak** IP privat/loopback/link-local/metadata (`127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.169.254`, `::1`, `fc00::/7`) pada level DNS dialer (`net.Dialer.Control`).
3. **Isolasi Kuota & Anti-Abuse Upload**:
   - Validasi kuota `storage_used_bytes + upload_size <= storage_quota_bytes` sebelum memulai sesi upload chunked maupun saat finalisasi commit ke R2.
   - BYO R2 tidak mengurangi kuota storage server utama (tetap dibatasi rate limit indexing & jumlah track wajar agar SQLite tetap kencang).
4. **Hemat Biaya Cloudflare R2**:
   - Tetap pertahankan single-request streaming `GET` saat indexing (`storage.Streamer`).
   - Streaming playback selalu menggunakan **presigned URL langsung** (termasuk `302 Found` di OpenSubsonic `/rest/stream`) sehingga trafik audio tidak membebani VPS dan tetap 0 egress di R2.

---

## 6. Kontrak API

### 6.1 BANKSAL Native REST API (`/api/v1/*`)
- **Pustaka & Jelajah**:
  - `GET /api/v1/library/albums?scope=all|global|personal&q=&sort=&limit=&offset=`
  - `GET /api/v1/library/albums/{artist}/{album}` (detail album + daftar track)
  - `GET /api/v1/library/artists?scope=...`
  - `GET /api/v1/library/tracks?scope=...&q=&limit=&offset=`
  - `GET /api/v1/library/tracks/{id}/stream` (kembalikan presigned URL + metadata audio + TTL)
  - `GET /api/v1/library/tracks/{id}/lyrics` (lirik polos atau array baris LRC terparsing)
  - `GET /api/v1/covers/{hash}` (immutable cacheable cover art)
- **Personal (Per Akun)**:
  - `GET/POST /api/v1/playlists`, `GET/PATCH/DELETE /api/v1/playlists/{id}`, `POST/DELETE /api/v1/playlists/{id}/tracks`
  - `GET /api/v1/favorites`, `PUT/DELETE /api/v1/favorites/{trackId}`
  - `GET/POST /api/v1/history` (catat & ambil riwayat putar)
  - `GET/POST/DELETE /api/v1/me/subsonic-token` (buat/reset App Password khusus OpenSubsonic)
- **Vault Pribadi & BYO R2**:
  - `GET /api/v1/me/vault/quota` (tier, dipakai, batas, status BYO)
  - `GET /api/v1/me/vault/objects`, `POST/PUT/DELETE /api/v1/me/vault/uploads/*` (chunked upload 16 MiB ke `vault/<user_id>/...` atau ke BYO R2 user)
  - `POST /api/v1/me/vault/delete` (hapus file pribadi + kurangi `storage_used_bytes` + `PruneOrphanCovers`)
  - `GET/PUT/DELETE /api/v1/me/byo-storage`, `POST /api/v1/me/byo-storage/test`, `POST /api/v1/me/byo-storage/sync` (indeks ulang bucket R2 pribadi dengan progres realtime + cancel)
- **Panel Admin**:
  - Semua manajemen katalog global, penyimpanan utama, API key addon, statistik, aktivitas, ditambah manajemen **Tier, Kuota GB, & Toggle Unlock BYO R2** per akun di `/api/v1/users/{id}/quota`.

### 6.2 OpenSubsonic API (`/rest/*`)
Endpoint prioritas agar langsung lancar di Symfonium, Tempo, Amperfy, Arpeggi, Feishin, dan Supersonic:
- Sistem & Auth: `ping`, `getLicense`, `getOpenSubsonicExtensions`, `tokenInfo` (mendukung `u` + `t`/`s` MD5, `p`, dan ekstensi `apiKey` berbasis `subsonic_tokens`).
- Browse & Search: `getMusicFolders` (Folder 1: *Semua*, Folder 2: *Katalog Global*, Folder 3: *Vault Pribadi*), `getArtists`, `getArtist`, `getAlbum`, `getSong`, `getAlbumList2`, `search3`.
- Media & Lirik: `stream` (302 redirect ke presigned R2 URL, atau langsung serve jika disk lokal), `download` (hanya diizinkan jika track milik user sendiri atau kebijakan server mengizinkan), `getCoverArt`, `getLyricsBySongId`.
- Personal: `getPlaylists`, `getPlaylist`, `createPlaylist`, `updatePlaylist`, `deletePlaylist`, `getStarred2`, `star`, `unstar`, `scrobble`.

### 6.3 BitChord Addon API (`:8081/{key}/*`)
Dipertahankan tetap bekerja tanpa perubahan breaking bagi klien lama (`manifest.json`, `/search`, `/cover/{hash}`, `/stream/{id}`, `/media/{id}`), menyajikan katalog Global secara murni dari SQLite tanpa jalur `upstream`.

---

## 7. Identitas Visual & Sistem Desain Baru ("Tactile Retro-Modern Hi-Fi")

Lepas sepenuhnya dari gaya dark-glass merah/pink BitChord. BANKSAL v2 mengusung bahasa desain **Tactile Hardware / Soft-Neumorphic DAP** yang memadukan presisi perangkat audio Hi-Fi modern dengan sentuhan retro yang bersih.

### 7.1 Dual Theme (Toggle Gelap & Terang)
1. **Default — Dark Matte Warm Hi-Fi Hardware**:
   - Permukaan gelap matte hangat (`#0c0c0e`, `#131317`, `#1b1a20`), aksen kuningan/amber (`#e0a75e`), indikator Vault Pribadi sage-mint (`#7cd4b7`), *ambient color aura* halus dari sampul album yang sedang diputar.
   - Bayangan dual-elevation halus khas perangkat Hi-Fi matte gelap (terinspirasi Sony Walkman NW-ZX / Braun gelap).
2. **Mode Terang — Retro Sage/Silver Hardware**:
   - Terinspirasi langsung dari gaya portable DAP retro-modern (permukaan *pale sage/silver* matte `#d7e0dc` / `#e2e9e6`, tinta arang tegas `#242a28`, bayangan highlight putih-kiri-atas & bayangan lembut kanan-bawah).

### 7.2 Karakter Komponen & Tata Letak
- **Desktop Shell**: **Spatial Icon Rail** ramping (72px di kiri) untuk navigasi utama (Jelajah, Global, Vault Pribadi, Playlist/Favorit, Offline PWA, Upload/BYO, Panel Admin) + cincin indikator kuota Vault. Ruang katalog lega dengan kartu album *frameless* (hover memunculkan tombol putar & pill resolusi `24/96`).
- **Tactile Now Playing & Mobile PWA Player**:
  - **Piringan sampul bundar terbenam (*recessed circular disc window*)** yang dapat berputar halus saat audio diputar, dengan badge geometris (equalizer balok retro-modern & tombol lirik/info di tepinya).
  - **Tombol kontrol transport fisik bundar** (Prev / Play-Pause / Next) dengan efek timbul (*extruded*) dan tertekan (*pressed inset*).
  - **Progress bar beralur fisik (*recessed groove*)** + tampilan waktu tabular monospace (`01:26 / 03:25`).
  - **Navigasi bawah mobile bergaya keycap/dock fisik** (Player / Beranda / Vault & Akun).
- **Mode Lirik Penuh (*Immersive Synced Lyrics*)**: Overlay layar penuh dengan *ambient aura* sampul album dan baris lirik LRC berukuran besar yang menyorot baris aktif secara sinkron.
- **Standar Implementasi UI**:
  - 100% ikon SVG kustom (dilarang memakai emoji/karakter unicode dekoratif).
  - Tipografi geometris bersih (`Inter` / `Plus Jakarta Sans`) + monospace tabular (`JetBrains Mono`) khusus metadata teknis lossless (`FLAC · 24-BIT / 96 KHZ · 2,840 KBPS`).
  - Mematuhi `prefers-reduced-motion` (menghentikan rotasi piringan & animasi bila user memilih gerak minimal).

---

## 8. Roadmap Eksekusi Bertahap

Setiap fase dirancang agar menghasilkan *deliverable* yang teruji (`go test -race`, `npm test`, `npm run build`) dan dapat di-merge per PR secara rapi.

### Fase 0 — Pembersihan Warisan BitChord & `upstream`
- [x] Hapus `internal/upstream/` beserta seluruh jalur `LIBRARY_MODE=upstream`, Turnstile, dan block cache dari `cmd/banksal`, `internal/config`, `internal/console`, dan `internal/addon`.
- [x] Ganti prefix key baru ke `bks_live_` (tetap terima `bd_live_` eksisting), cookie ke `banksal_session` & `banksal_csrf`, dan env `BITCHORD_*` ke `ADDON_*` (dengan fallback sementara + peringatan log).
- [x] Pastikan seluruh tes Go & endpoint kompatibilitas BitChord Addon (`:8081`) tetap hijau.

### Fase 1 — Fondasi Skema Hybrid, Lirik & Keamanan Enkripsi
- [x] Migrasi SQLite ke skema v7: tambah kolom `tier`, `storage_quota_bytes`, `storage_used_bytes`, `byo_storage_enabled`, `byo_expires_at` pada `users`; `scope`, `owner_user_id`, `storage_id`, `lyrics_text`, `lyrics_synced` pada `tracks`; buat tabel `user_storages`, `playlists`, `playlist_tracks`, `favorites`, `play_history`, `subsonic_tokens`, `api_tokens`.
- [x] Tambah paket enkripsi `internal/secretbox` (AES-256-GCM dengan AAD berbasis `BANKSAL_ENCRYPTION_KEY`) dan validasi endpoint anti-SSRF untuk BYO R2.
- [x] Perluas ekstraktor metadata (`internal/library`) untuk membaca tag lirik tertanam (`LYRICS`/`UNSYNCEDLYRICS`/`SYNCEDLYRICS` FLAC & `©lyr` MP4) serta file `.lrc` pendamping.
- [x] Tambah unit test menyeluruh untuk isolasi query Global vs Personal (memastikan user A tidak pernah bisa melihat/memutar track milik user B).

### Fase 2 — Backend API Player Mandiri, Vault Pribadi & BYO R2
- [x] Implementasi endpoint `/api/v1/library/*` (albums, artists, tracks, stream presigned, lyrics) dengan filter `scope=all|global|personal`.
- [x] Implementasi `/api/v1/playlists/*`, `/api/v1/favorites/*`, `/api/v1/history`, dan `/api/v1/me/subsonic-token` (plus `/api/v1/me/tokens` Bearer token native).
- [x] Implementasi `/api/v1/me/vault/*` (kuota GB, upload chunked 16 MiB ke prefix terisolasi `vault/<user_id>/...`, auto-organize, hapus + sinkron kuota).
- [x] Implementasi `/api/v1/me/byo-storage/*` (simpan terenkripsi, uji koneksi, sync/indeks dengan progres realtime + cancel, cache `r2.Client` per user).
- [x] Tambah kontrol Admin di `/api/v1/users/{id}/quota` untuk mengatur Tier (`free`/`pro`/`vvip`), kuota GB, dan toggle unlock BYO R2.
- [x] Dokumentasikan kontrak API dalam `docs/openapi.yaml` (sebagai fondasi repo `banksal-player`).

### Fase 3 — Kompatibilitas OpenSubsonic (`/rest/*`)
- [x] Bangun paket `internal/subsonic` dengan dukungan respons JSON & XML (`f=json|xml`), autentikasi via `subsonic_tokens` (`u`+`t`/`s`, `p`, `apiKey`).
- [x] Implementasi endpoint inti (`ping`, `getLicense`, `getOpenSubsonicExtensions`, `getMusicFolders`, `getArtists`, `getArtist`, `getAlbum`, `getSong`, `getAlbumList2`, `search3`, `stream` 302 presigned, `getCoverArt`, `getLyricsBySongId`, `getPlaylists` CRUD, `getStarred2`/`star`/`unstar`, `scrobble`).
- [ ] Uji langsung menggunakan klien nyata (Symfonium / Feishin / Amperfy) dengan kombinasi katalog Global + Vault Pribadi + BYO R2.

### Fase 4 — Desain Sistem Baru & Web Player + PWA (Svelte 5)
- [x] Rombak design token & CSS di `frontend/` ke sistem **Tactile Retro-Modern Hi-Fi** (Dual Theme: Dark Matte Warm Hi-Fi + Light Retro Sage/Silver) tanpa sisa gaya BitChord.
- [x] Bangun shell **Spatial Icon Rail** (desktop) + **Keycap Dock** (mobile) dan jadikan Player sebagai halaman utama setelah login (Panel Admin tetap rapi di rute `/admin`).
- [x] Bangun **Audio Engine & Persistent Floating Capsule Player** + **Tactile Now Playing Deck** (piringan bundar recessed, tombol fisik, recessed groove, equalizer retro-modern, Queue, Shuffle/Repeat, `MediaSession API`).
- [x] Bangun **Immersive Synced Lyrics Sheet** (scroll otomatis mengikuti timestamp LRC + klik baris untuk lompat waktu).
- [x] Bangun **Halaman Vault Pribadi & BYO R2** (drag & drop upload, meteran kuota GB, form koneksi R2 pribadi, manajemen Subsonic App Password).
- [x] Tambah dukungan **PWA & Offline Cache** (`manifest.webmanifest`, Service Worker, simpan/hapus album & playlist di Cache API/IndexedDB untuk diputar tanpa internet).
- [x] Perbarui Panel Admin untuk mengatur Tier, Kuota GB, dan toggle unlock BYO R2 tiap pengguna.

### Fase 5 — Rilis v2.0 & Transisi Domain Mandiri
- [x] Migrasi ke domain mandiri BANKSAL (di luar `bitchord-desktop.my.id`), pembaruan CORS, CSP Vercel, dan rute Cloudflare Tunnel (`scripts/set-domain.sh` + `docs/DEPLOY.md` §5).
- [x] Perbarui `docs/DEPLOY.md`, `run.sh` (`backup`/`restore`/`doctor`), dan panduan backup/migrasi SQLite (`banksal backup`, `store.BackupTo`).
- [x] Versi 2.0.0 (PKGBUILD, frontend), `CHANGELOG.md`, dan `README.md` v2.

> **Status penutupan (12 Des 2026)**: seluruh item Fase 5 sudah ada di `main`.
> Rilis v2.0.0 masuk lewat PR #26; pekerjaan lanjutan setelahnya — domain
> `api.banksal.my.id` + CSP, overlay Main Player, Click-Wheel mobile, dan
> penyelarasan UI ke spesifikasi FigCraft — masuk lewat PR #29–#34. Fase 5
> dinyatakan selesai; satu-satunya item yang masih terbuka di dokumen ini ada di
> Fase 3 (uji klien OpenSubsonic sungguhan) dan Fase 6 (billing, sengaja
> dikerjakan paling akhir).

### Fase 6 — Monetisasi & Billing Otomatis (Lanjutan)
- [ ] Integrasi payment gateway (misal **Mayar** — QRIS, Virtual Account, langganan) + webhook terverifikasi untuk upgrade otomatis Tier Pro/VVIP (tambahan kuota GB) dan unlock BYO R2 (Rp 5.000/bulan) beserta perpanjangan & masa tenggang (*grace period* read-only jika kedaluwarsa).

### Fase 7 — Repo Terpisah `banksal-player` (Desktop & Mobile Full Rust)
- [ ] Inisiasi repo `banksal-player` dengan workspace Cargo: `banksal-core` (`symphonia` + `cpal` + API client + offline cache FLAC) + UI native (**Slint** atau **Iced**) mengikuti bahasa desain **Tactile Retro-Modern Hi-Fi** yang sama.
- [ ] Pipeline CI/CD build lintas platform (Linux, Windows, macOS, Android, iOS).

---

## 9. Lampiran Referensi Mockup Hasil Diskusi

Prototipe visual yang dibuat selama sesi perancangan tersimpan di direktori sesi lokal (tidak dikomit ke repo):
- Perbandingan tema warna: `banksal-v2-theme-mockups.html`
- Perbandingan 3 struktur tata letak: `banksal-v2-layout-mockups.html`
- Prototipe interaktif Spatial Rail / Bento / Lyrics Sheet / Mobile PWA: `banksal-v2-modern-ui.html`
- Referensi gaya Tactile Retro-Modern DAP: `/home/efzyn/Downloads/musicmainplayermobile.jpeg`
