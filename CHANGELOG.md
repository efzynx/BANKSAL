# Changelog

Semua perubahan yang terlihat operator. Format mengikuti Keep a Changelog,
versi mengikuti `packaging/PKGBUILD`.

## [Unreleased]

### Diubah
- Main Player Web/PWA jadi overlay layar penuh dengan tata letak Click-Wheel di
  mobile, companion sheet antrean/lirik, dan kunci scroll halaman di belakangnya.
- Seluruh permukaan Web Player, Main Player, dan Panel Admin diselaraskan ke
  spesifikasi desain FigCraft v2 (spacing, kartu, rail, dan dock mobile).
- Kartu profil di mockup native N04 kini memuat statistik dengar (KPI, top
  artis, top lagu, top album) menggantikan daftar riwayat.

## [2.0.0] — BANKSAL v2 (Mandiri)

Rilis besar: BANKSAL lepas dari BitChord dan menjadi pustaka + pemutar lossless
mandiri. Panduan upgrade dari v1.x ada di `docs/DEPLOY.md` §9.

### Ditambahkan
- Web Player + PWA (Svelte 5): pustaka Global/Vault, Now Playing, lirik LRC,
  antrean, playlist, favorit, riwayat, simpan offline, dua tema.
- Vault Pribadi (kuota per akun) dan BYO Cloudflare R2 (terenkripsi AES-256-GCM,
  anti-SSRF) dengan sinkronisasi berprogres dan pembatalan.
- OpenSubsonic 1.16.1 (`/rest/*`, JSON/XML, App Password & `apiKey`).
- Native API `/api/v1/library|playlists|favorites|history|me/*`, token `bks_pat_*`,
  kontrak `docs/openapi.yaml`.
- Admin: tier, kuota GB, dan unlock BYO R2 per akun.
- `banksal backup --out`, `./run.sh backup|restore`, `banksal version`.
- `scripts/set-domain.sh` untuk pindah ke domain mandiri (CSP Vercel + panduan).
- `./run.sh doctor` memeriksa `BANKSAL_ENCRYPTION_KEY`, `BANKSAL_WEB_ORIGINS`,
  URL publik, dan mode pustaka.

### Diubah
- Skema SQLite v7 (migrasi otomatis & transaksional).
- Awalan key addon baru `bks_live_` (`bd_live_` lama tetap berlaku); cookie
  `banksal_session`/`banksal_csrf` (cookie lama dibuang otomatis).
- Env `BITCHORD_*` → `ADDON_*` (alias lama masih terbaca dengan peringatan).
- Beranda pasca-login kini `/player`; Panel Admin di `/admin/*`.

### Dihapus
- Mode `LIBRARY_MODE=upstream`, `internal/upstream`, dan block cache.

### Operator perlu tahu
- Isi `BANKSAL_ENCRYPTION_KEY` (`openssl rand -base64 32`) dan simpan terpisah.
- Pasang CORS pada bucket R2 agar simpan offline berfungsi (`docs/DEPLOY.md` §6).
- Pengguna perlu login ulang setelah upgrade/ganti domain.

### Rename: `bd-addon` → `banksal`

Proyek pindah nama. Ini satu-satunya berkas di repo yang sengaja masih memuat
nama lama, supaya operator bisa mencarinya saat upgrade.

| Hal | Lama | Baru |
|---|---|---|
| direktori kerja | `bd-addon` | `banksal` |
| module Go | `github.com/efzynx/bd-addon` | `github.com/efzynx/banksal` |
| repo GitHub | `BD-Addon` | `BANKSAL` |
| biner | `bd-addon` | `banksal` |
| unit systemd | `bd-addon.service` | `banksal.service` |
| DB default | `data/bd-addon.db` | `data/banksal.db` |
| data runner | `~/.local/share/bd-addon` | `~/.local/share/banksal` |
| env runner | `~/.config/bd-addon/env` | `~/.config/banksal/env` |
| `manifestID` | `st.efzynx.monochrome` | `st.efzynx.banksal` |
| `manifestName` | `BD Addon (Monochrome)` | `BANKSAL — Bank Musik` |

Langkah upgrade untuk instalasi yang sudah jalan:

```bash
# 1. hentikan layanan lama, lalu pindahkan data (DB TIDAK di-rename otomatis)
systemctl --user disable --now bd-addon
mv ~/.local/share/bd-addon ~/.local/share/banksal
mv ~/.config/bd-addon ~/.config/banksal
mv ~/.local/bin/bd-addon ~/.local/bin/banksal

# 2. sesuaikan nilai di berkas env baru: BD_* -> BANKSAL_*
$EDITOR ~/.config/banksal/env

# 3. pasang unit baru dari checkout yang sudah di-rename
./run.sh start
```

`BD_DB_PATH` di berkas env lama menunjuk `…/data/bd-addon.db`; biarkan apa adanya
kalau berkas DB-nya tidak dipindahkan, atau ubah path-nya setelah memindahkan
berkas. banksal **tidak** memindahkan atau me-rename berkas basis data yang
sedang dipakai.

### Perubahan lain dari rename

- Env baru berprefix `BANKSAL_*`. Nama lama (`PORTAL_ADDR`, `ADDON_ADDR`,
  `BD_DB_PATH`, `BD_CACHE_DIR`, `BD_ADMIN_PASSWORD`, `BD_MEDIA_SECRET`,
  `BD_INSECURE`, `BD_PUBLIC_BASE_URL`) masih dibaca selama satu rilis; nama baru
  menang bila keduanya diisi.
- **`manifestID` berubah.** BitChord menyimpan sumber per `id`, jadi entri addon
  yang lama di klien menjadi yatim dan perlu ditambahkan ulang dengan key yang
  sama. Ini konsekuensi keputusan rename, bukan bug; dicatat di sini supaya
  operator tidak mencari-cari sumber yang "hilang".
- Setelan `quality` di manifest kini hanya punya satu nilai, `original`: byte
  dikirim apa adanya, tanpa transcode. Label kualitas bertingkat dihapus karena
  tidak ada transcode yang bisa membuatnya benar.
- `bin/` dan `__pycache__/` tidak lagi ikut ter-commit (sudah ada di
  `.gitignore`).

### Pustaka sendiri (`LIBRARY_MODE=local`)

Mode baru yang menyajikan koleksi FLAC/ALAC milik operator, bukan katalog pihak
ketiga. `LIBRARY_MODE` default tetap `upstream`, jadi deploy lama tidak berubah
perilakunya sampai operator memilih `local`.

- Tabel `tracks` + indeks FTS5 (`tracks_fts`, external content) untuk pencarian.
  Migrasi v2→v3 aditif: baris `keys`, `usage`, dan `settings` tidak disentuh.
- Importer baru: `banksal import --dir <folder> [--dry-run] [--prune] [--upload]`.
  Membaca tag FLAC (`STREAMINFO` + `VORBIS_COMMENT`) dan ALAC/AAC (`.m4a`), tanpa
  membaca seluruh berkas dan tanpa menambah dependensi.
- `/{key}/search` dan `/{key}/stream/{id}` membaca SQLite; bentuk JSON-nya sama
  persis dengan mode upstream, termasuk `duration` dalam detik.

### Byte dari Cloudflare R2

- `internal/storage/r2`: klien S3 SigV4 tanpa SDK (repo tetap hanya bergantung
  pada `golang.org/x/crypto` dan `modernc.org/sqlite`). Diuji terhadap vektor
  resmi `aws4_testsuite` dan contoh presigned URL dokumentasi S3.
- `/{key}/stream/{id}` mengembalikan presigned URL; byte mengalir BitChord → R2
  langsung, server hanya menandatangani. Masa berlaku `BANKSAL_PRESIGN_TTL`
  (default 900 detik).
- `/{key}/media/{id}` pada mode R2 menjawab 302 ke presigned URL yang sama.
- `banksal import --upload` mengunggah objek yang belum ada (cek `HEAD`),
  `Content-Type` dari codec, hash body dari `content_hash` importer.
- Env baru `R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`,
  `R2_BUCKET`, `R2_ENDPOINT`, `R2_PREFIX`. Kosong semua = byte dari disk; terisi
  sebagian = boot ditolak dengan pesan yang menyebut variabelnya.
- **Perbaikan penting:** path objek yang sudah ter-encode tidak boleh di-escape
  ulang menjadi `%2520`; signature menandatangani `%20`, dan versi yang salah
  membuat R2 menjawab 403 tanpa penjelasan.

### Akun operator (skema v4)

Fondasi multi-user: migrasi v3→v4 aditif (tabel `keys`, `usage`, `settings`,
`events`, `tracks` tidak disentuh) yang menambah tabel `users` dan kolom
nullable `keys.user_id`.

- `users`: `username` unik `COLLATE NOCASE`, `password_hash` argon2id PHC dari
  `internal/auth`, `role` (`owner`/`member`), `disabled_at`, `last_login_at`.
- `keys.user_id` NULL untuk baris lama: key lama tetap berfungsi, tapi tidak
  punya pemilik.
- Saat boot, bila tabel `users` masih kosong, akun `owner` (display "Owner")
  dibuat dari `BANKSAL_ADMIN_PASSWORD` — ini yang menjaga instalasi lama tetap
  bisa masuk setelah portal publik dimatikan. Env hanya dipakai sekali: user
  yang sudah ada tidak pernah ditimpa, dan password kosong saat tabel masih
  kosong menggagalkan boot dengan pesan yang menyebut env-nya.
- API `internal/store`: `CreateUser`, `UserByName`, `UserByID`, `ListUsers`,
  `SetUserPassword`, `DisableUser`, `TouchUserLogin`, `CountUsers`,
  `KeysByUser`; `CreateOpts.UserID` menautkan key baru ke akun.
- Login per user, rute `/saya`, dan panel pengguna ditambahkan di bagian
  berikutnya.

### Multi-user: portal publik dihapus

Akses sekarang per akun. Tidak ada jalur anonim yang menerbitkan key.

- Tabel `users` (v4) + `keys.user_id`, dan `events.user_id` (v5); semuanya
  aditif, key lama tanpa pemilik tetap berfungsi tetapi tidak tampil di panel
  member.
- Login `/masuk` memakai username + kata sandi (argon2id). Username tak dikenal
  tetap melewati satu verifikasi terhadap hash tiruan, jadi keberadaan akun
  tidak bocor lewat waktu respons.
- Rute portal publik `POST /`, `/buat`, `/cek`, `/hapus` **dihapus dari mux**:
  `POST /buat` menjawab 404. `GET /` kini halaman login.
- Panel member `/saya` + `/saya/key`: key hanya milik sendiri, `user_id` diambil
  dari sesi. Key akun lain → 404.
- Panel owner `/admin/pengguna`: buat akun, nonaktifkan, reset sandi. Member yang
  memanggil rute owner → 403.
- `BANKSAL_ADMIN_PASSWORD` kini **bootstrap**: hanya dipakai bila tabel `users`
  kosong, untuk membuat akun `owner`. Setelah itu sandi dikelola di panel.
- `events.user_id` (v5): audit mencatat pelaku pembuatan/cabut key dan siklus
  akun bila diketahui.
- Password Key per key dihapus bersama portal; pencabutan lewat sesi.

### Penjelajah bucket R2 di panel admin

- `/admin/storage` (owner): daftar folder/objek per prefix, ukuran, waktu,
  status `Terindeks`/`Belum`, tautan unduh presigned 5 menit.
- Tombol **Indeks** memasukkan satu objek bucket ke katalog tanpa berkas lokal:
  objek diunduh sekali ke berkas sementara sambil di-hash, tag dibaca, baris
  `tracks` ditulis, berkas sementara dihapus (`library.IndexObject`).
- `ListObjectsV2` diimplementasikan sendiri di `internal/storage/r2` (tanpa SDK),
  dengan uji query/pagination dan penolakan prefix `..`.
- Indeks massal: checkbox per objek + "Indeks semua yang belum" (memperluas di
  server, tetap jalan tanpa JavaScript), batas 25 objek per permintaan.
- Filter `Belum terindeks` / `Sudah terindeks` per halaman.
- Cache pencarian tidak lagi basi setelah impor/indeks (generasi katalog).
- Belum ada unggah/hapus dari web: unggah butuh presigned PUT + JS, hapus butuh
  keputusan cascade katalog.

### Perbaikan: run.sh memakai `.env` repo, tidak lagi membuat env sendiri

Sebelumnya `run.sh` membuat `~/.config/banksal/env` dengan kata sandi acak saat
berkas itu belum ada, sehingga `.env` yang sudah diisi operator (R2, mode
pustaka, kata sandi) tidak pernah terbaca oleh unit systemd. Sekarang:

- Sumber tunggal adalah `.env` di root repo. Skrip mengecek keberadaannya,
  `BANKSAL_ADMIN_PASSWORD` tidak kosong, dan izin 600 — lalu berhenti dengan
  pesan jelas bila belum ada (tidak ada pembuatan otomatis).
- `~/.config/banksal/env` dibuat sebagai **symlink** ke `.env` repo, jadi unit
  systemd dan `./run.sh --foreground` membaca berkas yang sama.
- Env lama (berkas biasa dari versi sebelumnya, bukan symlink) disimpan sebagai
  `env.lama.<timestamp>` sebelum symlink dipasang; isinya tidak ditimpa.
- Skrip memperingatkan format yang tidak didukung systemd EnvironmentFile:
  `export ` dan komentar di belakang nilai.

### Perbaikan: unit systemd user unit tidak start di host tanpa user namespace

Unit memakai `ProtectSystem=strict`, `ProtectHome=`, `PrivateTmp=`, dan
`ProtectKernel*=` yang butuh unprivileged user namespace. Di host yang
melarangnya (Ubuntu 24.04+ dengan AppArmor, sebagian image container/WSL, VPS
AWS) systemd mati **sebelum exec** dengan
`Failed to drop capabilities: Operation not permitted` (status 218). Unit kini
hanya memakai hardening prctl/seccomp; opsi berbasis namespace bisa ditambahkan
lewat drop-in `systemctl --user edit banksal` (docs/DEPLOY.md §6).

### API sesi untuk frontend SPA

- `/api/v1/session` (GET/POST/DELETE): login/logout JSON, cookie sesi yang sama
  dengan konsol SSR, token CSRF dikirim ke klien untuk header `X-CSRF-Token`.
- CORS hanya untuk origin di `BANKSAL_WEB_ORIGINS` (harus same-site: sesi
  memakai `SameSite=Strict`); preflight 204, origin asing tanpa header.
- Rencana lengkap migrasi Svelte 5 telah diarsipkan di luar repo (`docs/FRONTEND-MIGRATION.md`).

### TODO: prefix key `bd_live_`

Prefix key **belum** diganti dan sengaja dipertahankan. Key tersimpan sebagai
`sha256` saja, jadi mengganti prefix berarti semua key yang beredar tidak bisa
dihitung ulang dan harus diterbitkan ulang. Pekerjaan terpisah, dengan
konsekuensi: setiap pengguna BitChord harus memasukkan key baru.

### Belum dibuktikan

- Byte audio dari Cloudflare R2 (lihat PR fase 2). Tanpa kredensial R2, yang bisa
  dibuktikan hanya tanda tangan SigV4 terhadap test vector resmi AWS.