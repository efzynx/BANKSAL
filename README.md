# BANKSAL — bank musik pribadi (BitChord addon)

> **Baru upgrade dari nama lama?** Biner, unit systemd, path data, dan
> `manifestID` berubah. Langkah pindahnya ada di [`CHANGELOG.md`](CHANGELOG.md);
> env lama (`BD_*`) masih terbaca selama satu rilis.

Satu binary Go: **konsol web** (portal publik + admin) dan **add-on BitChord** di
dalam satu proses, dua listener. Tanpa Node, tanpa dependensi sistem — SQLite
sudah di dalam binary (`modernc.org/sqlite`, pure Go).

Tiga hal yang menentukan perilakunya:

- **Key = tiket akses, bukan pemegang kuota.** Batasnya dua, seperti addon lama:
  **120 track per alamat IP per hari** (keadilan) dan **20 GiB budget byte per
  hari** untuk seluruh server (batas tagihan).
- **Umur key 30 hari**, default *dan* maksimum, ditentukan server.
- **Password Key** dipilih pembuat key di portal dan wajib untuk mencabut. Key
  yang dibuat admin tidak punya Password Key — pencabutan lewat tabel admin.

Status: fase 0–8 selesai, `go build`/`vet`/`gofmt` bersih, 154 fungsi test hijau,
termasuk `go test -race ./...`. CI (`.github/workflows/ci.yml`) menjalankan
perintah yang sama. Batasan yang masih terbuka ada di
[§9](#9-status--batasan) — baca sebelum mengekspos portal ke internet.

---

## 1. Prasyarat

| Hal | Keterangan |
|---|---|
| Go **1.27** | hanya untuk build; binary hasilnya statis (`CGO_ENABLED=0`) |
| Dua port bebas | `8080` konsol, `8081` addon (bisa diubah) |
| SQLite / Node / npm / Python | **tidak perlu** |
| systemd (opsional) | untuk menjalankan sebagai service |

## 2. Menjalankan

### Cara tercepat — satu perintah (24/7, auto-restart)

```bash
git clone <repo> ~/Project/banksal && cd ~/Project/banksal
./run.sh start
# buka http://localhost:8080/  (portal) — admin: http://localhost:8080/masuk
```

`./run.sh start` membangun biner, memasang unit `systemd --user` bernama
`banksal`, menyalakan linger, dan menjalankannya sekarang juga: crash
dihidupkan ulang otomatis (`Restart=always`, jeda 2 detik), reboot pun ikut
(`WantedBy=default.target` + `loginctl enable-linger`). Perintah lain:
`./run.sh status`, `./run.sh logs`, `./run.sh restart`, `./run.sh stop`,
`./run.sh doctor`, `./run.sh uninstall`.

> **Peringatan:** `BANKSAL_ADMIN_PASSWORD` **dibuat acak** oleh `run.sh` (24
> heksadesimal) dan disimpan di `~/.config/banksal/env` (0600) — skrip tidak
> pernah mencetaknya. Lihat atau ganti nilainya di berkas itu, lalu
> `./run.sh restart`. Tanpa systemd? `./run.sh --foreground` menjalankan loop
> auto-restart di latar depan. Detail: `docs/DEPLOY.md` §0.

### Dev manual

```bash
cd ~/Project/banksal
cp .env.example .env
$EDITOR .env          # WAJIB: isi BANKSAL_ADMIN_PASSWORD
go run ./cmd/banksal
```

Log yang benar terlihat seperti ini:

```json
{"level":"INFO","msg":"store siap","schema_version":1}
{"level":"INFO","msg":"listening","listener":"addon","addr":":8081"}
{"level":"INFO","msg":"listening","listener":"console","addr":":8080"}
```

Lalu buka:

| URL | Isi |
|---|---|
| <http://localhost:8080/> | portal publik: buat key, cek status, cabut key |
| <http://localhost:8080/masuk> | login admin (kata sandi = `BANKSAL_ADMIN_PASSWORD`) |
| <http://localhost:8080/admin> | ringkasan: KPI, tren 7 hari, IP paling aktif |
| <http://localhost:8080/admin/key> | tabel CRUD key |
| <http://localhost:8080/admin/pengaturan> | durasi key, kuota, budget, batas teknis |

Saat pertama jalan, binary membuat sendiri: `data/banksal.db`, `.cache/` (blok
media), dan `.media-secret` (0600, kunci HMAC untuk URL bertanda tangan).
Ketiganya ada di `.gitignore` — jangan commit.

> Untuk dev lewat HTTP biasa, set `BANKSAL_INSECURE=1`, kalau tidak cookie sesi
> bertanda `Secure` dan tidak akan dikirim browser di `http://`.

## 3. Alur pertama (5 menit)

1. Buka portal, isi **Nama Addon** + **Password Key** (minimal 8 karakter), klik
   **Buat API Key**. Kredensial hanya tampil sekali — salin `bd_live_…` sekarang.
2. Login admin, cek key itu muncul di **API Key**.
3. Tempel URL manifest ke BitChord:

   ```
   http://<host>:8081/<api-key>/manifest.json
   ```

4. Pantau pemakaian:

   ```bash
   curl -s http://localhost:8081/<api-key>/healthz | jq .daily
   ```

   ```json
   {"day":"2026-12-09","used_bytes":0,"budget_bytes":21474836480,
    "tracks_per_ip":120,"addresses":0}
   ```

5. Ubah batas kapan saja di **Pengaturan** (berlaku untuk request berikutnya;
   key yang sudah terbit tidak berubah umurnya).

## 4. Endpoint

**Konsol — `BANKSAL_PORTAL_ADDR` (default `:8080`)**

| Method | Path | Fungsi |
|---|---|---|
| GET | `/` | portal: form buat / cek / cabut |
| POST | `/` | **dispatcher** form portal: field `nama` = buat, `key` = cabut, `cek` = periksa |
| POST | `/buat`, `/cek`, `/hapus` | jalur eksplisit untuk aksi yang sama (dipakai tanpa JS) |
| GET | `/?cek=<key>` | hasil pengecekan key |
| GET/POST | `/masuk`, POST `/keluar` | sesi admin |
| GET | `/admin`, `/admin/key`, `/admin/pengaturan` | panel |
| GET | `/admin/key/{id}` | halaman edit key (fallback tanpa JS) |
| GET | `/partials/dialog/{tambah\|edit\|hapus\|cabut}` | isi dialog (HTMX; `?dialog=` untuk tanpa JS) |
| POST | `/admin/buat`, `/admin/ubah`, `/admin/cabut`, `/admin/pulihkan`, `/admin/hapus` | CRUD key |
| GET | `/api/status?key=` | JSON meter (dipakai HTMX) |
| GET | `/healthz` | probe konsol |

**Addon — `BANKSAL_ADDON_ADDR` (default `:8081`)** — semua di bawah segmen key; path lain 404.

| Method | Path | Fungsi |
|---|---|---|
| GET | `/<key>/manifest.json` | manifest BitChord |
| GET | `/<key>/healthz` | status + `daily` + `keyDaily` |
| GET | `/<key>/search?q=` | pencarian katalog |
| GET | `/<key>/media/{id}` | metadata track + URL stream bertanda tangan |
| GET | `/<key>/stream/{id}?exp=&sig=` | audio range-proxy |

Bentuk route addon dan field `healthz` mengikuti tabel paritas
([`docs/PARITY.md`](docs/PARITY.md) baris 10, 17, 11): HMAC dihitung atas
`EscapedPath() + "." + exp`, jadi `sig` terikat ke path lengkap termasuk key.

Contoh nyata:

```bash
KEY=<api-key-dari-portal>          # contoh: bd_live_xxxxxxxxxxxxxxxxxxxxxxxxxx
curl -s "http://localhost:8081/$KEY/manifest.json" | head -c 120
# {"id":"…","name":"BANKSAL — Bank Musik","version":"dev","allowDownloads":0,…}
# "version" = console.Version: "dev" pada build lokal, pkgver/git describe pada
# build rilis (audit §4.3).
curl -s "http://localhost:8081/$KEY/healthz" | jq '{day: .daily.day, used: .daily.used_bytes}'
```

Signed URL berlaku 6 jam (`STREAM_TTL_SECONDS`); kalau kedaluwarsa, minta
`/media/{id}` lagi.

## 5. Konfigurasi

Semua lewat environment atau `.env` di direktori kerja. **Env asli menang** atas
`.env`, dan `.env` menang atas default. Daftar lengkap dengan komentar ada di
[`.env.example`](.env.example).

File itu hanya memuat dua jenis nilai: **bootstrap** (listener, path DB, kata
sandi operator — harus ada sebelum web hidup) dan **operasional** (proxy,
upstream, tuning cache, log — butuh restart). Setelan produk seperti durasi key,
kuota per IP, budget harian, dan stream bersamaan **tidak** diatur di sini:
semuanya di `/admin/pengaturan`. Env hanya dipakai sebagai nilai awal saat DB
dibuat pertama kali; setelah itu tabel `settings` yang menang dan mengubah env
tidak berefek.

Wajib:

| Variabel | Arti |
|---|---|
| `BANKSAL_ADMIN_PASSWORD` | kata sandi admin tunggal; kosong = proses menolak start |

Sering diubah:

| Variabel | Default | Arti |
|---|---|---|
| `BANKSAL_PORTAL_ADDR` | `:8080` | listener konsol |
| `BANKSAL_ADDON_ADDR` | `:8081` | listener addon |
| `BANKSAL_DB_PATH` | `data/banksal.db` | direktori dibuat otomatis |
| `BANKSAL_CACHE_DIR` | `.cache` | blok media + bitmap (satu proses per direktori) |
| `BANKSAL_INSECURE` | `0` | `1` = cookie tanpa `Secure` (hanya dev HTTP) |
| `BANKSAL_PUBLIC_BASE_URL` | dari request | dasar URL publik (signed link) **dan** hostname yang wajib cocok dengan `Host` form publik (anti DNS rebinding) |
| `BITCHORD_AUTH_MODE` | `log` | `off` / `log` / `enforce` (attestation) |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

Seed batas produk (opsional; **default di kode sudah sama**, dan hanya dipakai
saat baris `settings` belum ada — setelah itu menu **Pengaturan** yang menang,
mengubah env tidak berefek):

| Variabel | Default | Setelan web |
|---|---|---|
| `KEY_TTL_DAYS` | 30 | durasi maksimal key (hari) |
| `DAILY_TRACKS_PER_IP` | 120 | kuota track distinct per IP/hari |
| `KEY_MAX_DAILY_TRACKS` | 60 | batas atas override kuota satu key |
| `DAILY_BUDGET_GB` | 20 | budget byte global/hari (GiB) |
| `MEDIA_CONCURRENCY` | 3 | stream bersamaan per IP |
| `KEY_CREATE_PER_HOUR` | 5 | pembuatan key per jam per IP |

Baris-baris ini sengaja dikomentari di `.env.example`; uncomment hanya bila
ingin nilai awal berbeda untuk DB yang benar-benar baru.

Tuning cache/upstream (`DOWNLOAD_*`, `CACHE_*`, `UPSTREAM_STALL_MS`) jarang perlu
disentuh — default-nya sudah hasil pengukuran addon lama. Catatan satuan:
angka "GB" di sini adalah **GiB** (`20 × 1024³ = 21474836480` byte).

## 6. Build & test

```bash
# binary statis, ±15 MB (15 696 032 byte dengan -s -w)
# versi ditanamkan lewat -ldflags; tanpa itu healthz/manifest menjawab "dev"
VERSION=$(git describe --tags --always 2>/dev/null || echo dev)
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/efzynx/banksal/internal/console.Version=$VERSION" \
  -o bin/banksal ./cmd/banksal

go vet ./...
gofmt -l .                         # harus kosong
go test ./...                      # 154 fungsi test, ±70 detik
go test -race ./...                # wajib hijau (dipakai CI)
```

Build lokal tanpa `-ldflags` tetap sah dan melaporkan versi `dev`; build rilis
(PKGBUILD, `run.sh`) menyuntik versi yang sama dengan `pkgver`.

Hasil build bisa dicoba langsung: `./bin/banksal` (butuh env seperti §2).

## 7. Deploy

Ringkas; langkah lengkap ada di [`docs/DEPLOY.md`](docs/DEPLOY.md).

```bash
install -Dm755 bin/banksal ~/.local/bin/banksal
install -d ~/.local/share/banksal ~/.config/banksal
install -Dm600 .env ~/.config/banksal/env        # berisi BANKSAL_ADMIN_PASSWORD
install -Dm644 packaging/banksal.service ~/.config/systemd/user/banksal.service
systemctl --user daemon-reload
systemctl --user enable --now banksal
loginctl enable-linger "$USER"                    # tetap hidup tanpa login
systemctl --user status banksal
curl -fsS localhost:8080/healthz
```

Untuk Arch/CachyOS ada `packaging/PKGBUILD` (`makepkg -si`).

**Akses dari HP di jaringan yang sama:**

```bash
# di ~/.config/banksal/env
BANKSAL_PORTAL_ADDR=0.0.0.0:8080
BANKSAL_ADDON_ADDR=0.0.0.0:8081
BANKSAL_ADMIN_PASSWORD=<kata sandi>
# BANKSAL_INSECURE jangan diisi kalau sudah pakai HTTPS
```

Lalu buka `http://<ip-lan>:8080`. Untuk HTTPS tanpa membuka port: `tailscale serve
https / http://127.0.0.1:8080` (dan `:8081` untuk addon) — detail di DEPLOY.md §5.

## 8. Struktur repo

```
cmd/banksal/          # main: config → store → dua http.Server → shutdown
internal/config/       # .env + env asli, validasi saat boot
internal/store/        # SQLite: keys, usage, usage_ip, settings, events; migrasi user_version
internal/store/        # termasuk NewKey(), hash SHA-256, hint, Password Key (argon2id)
internal/auth/         # sesi, CSRF, argon2id, rate limit
internal/limits/       # per-IP harian, budget byte global, override key, WIB
internal/addon/        # data plane: manifest, search, media, stream, cache blok, signed URL
internal/console/      # kontrol plane: SSR + HTMX, handler publik & admin
internal/upstream/     # klien katalog (fallback, user-agent, stall)
web/static/            # app.css, app.js, htmx.min.js, ikon SVG (go:embed)
web/templates/         # SSR: portal, admin, login + partials/ (dialog, fallback tanpa JS)
docs/                  # ARCHITECTURE.md, PARITY.md, DEPLOY.md
design/                # sumber desain FigCraft + preview + prototype (jangan diubah dari sini)
packaging/             # systemd unit, PKGBUILD
```

Batas yang dijaga: `internal/addon` dan `internal/console` tidak saling impor —
keduanya hanya bertemu lewat `store`, `keys`, `limits`.

## 9. Status & batasan

Sudah berjalan: dua listener, migrasi SQLite, key 30 hari, Password Key, kuota
per-IP + budget byte, override per key (track/data/stream), status aktif–dicabut–
dipulihkan, pengaturan runtime, rate limit pembuatan key (terbukti 429 pada
percobaan ke-4 berturut-turut), CSRF + sesi admin (POST admin tanpa token → 403),
tabel CRUD, empty state, dan UI responsif 390/768/1024/1440 (diukur di Chromium).

Belum, dan ini penting sebelum portal diekspos ke internet (butir 1–2 sudah
ditutup; dicatat tetap di sini supaya jejak auditnya tidak hilang):

1. **CSRF form publik — sudah ditutup.** `POST /` dengan `csrf=` kosong kini
   dijawab `403` dan tabel `keys` tidak bertambah (sebelumnya key terbit).
   Portal memakai token CSRF anonim double-submit: cookie `bd_csrf` 32 byte
   acak base64url (`SameSite=Strict`, `Path=/`, `Max-Age=7200`, `Secure` kecuali
   `BANKSAL_INSECURE=1`) yang nilainya dirender server ke `<input name="csrf">`, lalu
   dibandingkan dengan `subtle.ConstantTimeCompare`. `Origin`/`Sec-Fetch-Site`
   tetap diperiksa lebih dulu, dan bila `BANKSAL_PUBLIC_BASE_URL` diisi, `Host` yang
   tidak cocok ditolak — jadi DNS rebinding tidak lagi lolos. Rate limit
   5 key/jam per IP tetap menjadi pembatas kedua.
2. **Token CSRF terisi di HTML publik — sudah ditutup.**
   `<input name="csrf" value="…">` tidak kosong lagi di portal, form cabut, dan
   `/masuk`; nilainya sama dengan cookie `bd_csrf`. Token diisi oleh server,
   bukan `app.js`, jadi alur tanpa JavaScript tetap jalan: GET halaman → token
   di HTML + cookie → POST 200 (kredensial tampil sekali) atau 303 ke `/admin`.
   Jalur admin tidak berubah: `POST /admin/*` tetap `RequireSession` +
   `RequireCSRF` → `403` tanpa token sesi.
3. **QA visual admin — sudah dilakukan.** `docs/AUDIT-ADMIN.md` memuat 6
   screenshot (1440 dan 390) untuk Ringkasan, API Key, dan Pengaturan, lengkap
   dengan temuan yang sudah diperbaiki di commit `226ec9f`. Halaman admin juga
   berfungsi tanpa JavaScript: `<noscript>` menyediakan form Tambah penuh,
   `?dialog=` + `partials/fallback.html` menutup alur Edit/Hapus.

Catatan yang bukan bug, supaya tidak dikejar:

- Listener addon hanya punya `/<key>/healthz` (bentuk field mengikuti PARITY #17).
  Probe systemd/uptime pakai `http://127.0.0.1:8080/healthz`.
- Route publik punya dua jalur (`POST /` dispatcher dan `/buat`,`/cek`,`/hapus`);
  `/admin/key` memakai HTMX, dengan fallback tanpa JS lewat `?dialog=` dan
  `partials/fallback.html`.
- Angka "GB" adalah GiB (20 × 1024³).

## 10. Troubleshooting

| Gejala | Sebab / solusi |
|---|---|
| proses keluar, log `BANKSAL_ADMIN_PASSWORD: wajib diisi` | isi kata sandi admin |
| login berhasil tapi langsung kembali ke `/masuk` | cookie `Secure` di HTTP → `BANKSAL_INSECURE=1` (dev saja) |
| `403 daily-tracks` / `daily-budget` | kuota hari itu habis; lihat `/<key>/healthz` → `daily`; pulih 00:00 WIB |
| `429` saat buat key | batas `KEY_CREATE_PER_HOUR` (5/jam per IP) |
| port dipakai | ubah `BANKSAL_PORTAL_ADDR` / `BANKSAL_ADDON_ADDR` |
| cache membengkak | `CACHE_MAX_MB` + `CACHE_PRUNE_MS`; cek dengan `du`, bukan `ls` (file sparse) |
| dua instance, data kacau | satu proses per `BANKSAL_CACHE_DIR`, dan jangan dua proses memakai DB sama |
| `database is locked` | WAL + `busy_timeout` sudah di-set; pastikan tidak ada proses kedua |

## 11. Dokumen lain

| Berkas | Isi |
|---|---|
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | skema DB, endpoint, pembagian paket, fase |
| [`docs/PARITY.md`](docs/PARITY.md) | tabel paritas dengan addon Node lama (env, route, kode status) |
| [`docs/DEPLOY.md`](docs/DEPLOY.md) | jalur operasional lengkap: systemd, paket, Tailscale, backup |
| [`design/README.md`](design/README.md) | token desain, daftar layar, aturan responsif, cara memutar prototype |

Desain adalah sumber kebenaran visual: `design/banksal-ui.figcraft` (22 layar,
40 komponen, 18 state) plus `design/preview/banksal-prototype.html` untuk
klik-tembus. Copy yang dipakai UI berasal dari halaman **States** di file itu —
jangan dikarang ulang saat mengubah handler.

## 12. Privasi

Proyek privat. Tidak ada akun pengguna, email, atau identitas: key adalah tiket
tanpa nama, dan IP disimpan sebagai hash (`sha256(salt + ip)`), bukan alamat
mentah.

## 13. Lisensi

BANKSAL dilisensikan di bawah **GNU General Public License versi 3**
(`GPL-3.0-only`). Teks lengkap ada di `LICENSE`; pemegang hak cipta
Ahmad Fauzan Adiman, 2026. Karena tidak ada klausa "or later" pada notice,
lisensinya versi 3 saja, bukan "3 atau lebih baru".

`packaging/PKGBUILD` memakai `license=('GPL-3.0-only')`. Tiga font di
`web/static/fonts/` berlisensi SIL OFL dan lisensinya disertakan terpisah
(`web/static/fonts/LICENSE.md`); berkas font itu tetap di bawah OFL, bukan GPL.