# BANKSAL — bank musik pribadi (BitChord addon)

> **Baru upgrade dari nama lama?** Biner, unit systemd, path data, dan
> `manifestID` berubah. Langkah pindahnya ada di [`CHANGELOG.md`](CHANGELOG.md);
> env lama (`BD_*`) masih terbaca selama satu rilis.

BANKSAL adalah **bank musik pribadi**: koleksi FLAC/ALAC milikmu sendiri,
diputar di BitChord sebagai addon. Satu binary Go menjalankan dua listener —
API konsol (`/api/v1/*`, `/api/status`, `/healthz`) dan endpoint addon — tanpa
dependensi sistem di server (SQLite sudah di dalam binary). Antarmuka panel
admin berupa SPA Svelte 5 + Vite di folder `frontend/` (di-host di Vercel atau
static host lain). Setiap orang punya akun sendiri; tidak ada portal publik
yang menerbitkan key tanpa login.

Yang kamu butuhkan: **VPS kecil** (server hanya mengirim katalog dan URL
bertanda tangan, byte audio tidak diproksi), **bucket Cloudflare R2** untuk
menyimpan file audio, dan **BitChord** di perangkat pemutar. Pencarian memakai
SQLite FTS5; `/stream` mengembalikan presigned URL sehingga audio mengalir
langsung BitChord → R2 dengan byte asli, tanpa transcode.

Memasang: `cp .env.example .env`, isi `BANKSAL_ADMIN_PASSWORD` dan kredensial
`R2_*`, jalankan `./run.sh start`, impor koleksi
(`./bin/banksal import --dir ~/Music --upload`), lalu masuk sebagai `owner` di
`/masuk`, buat akun anggota di `/admin/pengguna`, dan ambil key per orang di
`/saya`. Lengkapnya di [`docs/DEPLOY.md`](docs/DEPLOY.md).

Status: fase 0–3 selesai, `go build`/`vet`/`gofmt` bersih, `go test ./...` hijau
(termasuk `-race` untuk paket konkurensi). Batasan yang masih terbuka ada di
[§9](#9-status--batasan).

---

## 1. Prasyarat

| Hal | Keterangan |
|---|---|
| Go **1.27** | hanya untuk build server; binary hasilnya statis (`CGO_ENABLED=0`) |
| Node **20+** | hanya saat build/dev SPA di `frontend/` (tidak perlu di VPS produksi) |
| Dua port bebas | `8080` API konsol, `8081` addon (bisa diubah) |
| SQLite / Python | **tidak perlu** |
| systemd (opsional) | untuk menjalankan sebagai service |

## 2. Menjalankan

### Cara tercepat — satu perintah (24/7, auto-restart)

```bash
git clone <repo> ~/Project/banksal && cd ~/Project/banksal
./run.sh start
# buka http://localhost:8080/masuk  (konsol; tidak ada portal publik)
```

`./run.sh start` membangun biner, memasang unit `systemd --user` bernama
`banksal`, menyalakan linger, dan menjalankannya sekarang juga: crash
dihidupkan ulang otomatis (`Restart=always`, jeda 2 detik), reboot pun ikut
(`WantedBy=default.target` + `loginctl enable-linger`). Perintah lain:
`./run.sh status`, `./run.sh logs`, `./run.sh restart`, `./run.sh stop`,
`./run.sh doctor`, `./run.sh uninstall`.

> **Env:** sumber tunggalnya adalah `.env` di root repo. `run.sh` **tidak**
> membuat berkas env sendiri — ia mengecek `.env` ada, `BANKSAL_ADMIN_PASSWORD`
> terisi, izin 600, lalu menyambungkan `~/.config/banksal/env` sebagai symlink
> ke berkas itu supaya unit systemd membaca sumber yang sama. Tanpa systemd?
> `./run.sh --foreground` menjalankan loop auto-restart di latar depan.
> Detail: `docs/DEPLOY.md` §0 dan §5.

### Dev frontend SPA (`frontend/`)

```bash
cd frontend
npm install
npm run dev           # http://localhost:5173 (otomatis proxy /api -> 127.0.0.1:8080)
npm run check         # svelte-check + TypeScript
npm test              # Vitest
npm run build         # output statis ke frontend/dist/
```

Untuk produksi di Vercel, lihat [`docs/DEPLOY.md`](docs/DEPLOY.md#16-frontend-spa-vercel--api)
dan [`docs/FRONTEND-MIGRATION.md`](docs/FRONTEND-MIGRATION.md).

### Dev manual backend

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
| <http://localhost:8080/> | halaman login (tidak ada portal publik) |
| <http://localhost:8080/masuk> | login akun (owner pertama: `owner` + `BANKSAL_ADMIN_PASSWORD`) |
| <http://localhost:8080/saya> | panel member: key sendiri + pemakaian hari ini |
| <http://localhost:8080/admin> | ringkasan: KPI, tren 7 hari, IP paling aktif |
| <http://localhost:8080/admin/key> | tabel CRUD key |
| <http://localhost:8080/admin/pengguna> | daftar akun: buat, nonaktifkan, reset sandi |
| <http://localhost:8080/admin/pengaturan> | durasi key, kuota, budget, batas teknis |

Saat pertama jalan, binary membuat sendiri: `data/banksal.db`, `.cache/` (blok
media), dan `.media-secret` (0600, kunci HMAC untuk URL bertanda tangan).
Ketiganya ada di `.gitignore` — jangan commit.

> Untuk dev lewat HTTP biasa, set `BANKSAL_INSECURE=1`, kalau tidak cookie sesi
> bertanda `Secure` dan tidak akan dikirim browser di `http://`.

## 3. Alur pertama (5 menit)

1. Masuk `/masuk` sebagai `owner` (kata sandi = `BANKSAL_ADMIN_PASSWORD` yang
   diisi saat boot pertama).
2. Buka `/admin/pengguna`, buat akun anggota (mis. `bunda`) dengan kata sandi.
3. Anggota masuk `/masuk`, lalu membuat key sendiri di `/saya/key`. Kode
   `bd_live_…` hanya tampil sekali — salin sekarang.
4. Tempel URL manifest ke BitChord:

   ```
   http://<host>:8081/<api-key>/manifest.json
   ```

5. Pantau pemakaian:

   ```bash
   curl -s http://localhost:8081/<api-key>/healthz | jq .daily
   ```

   ```json
   {"day":"2026-12-09","used_bytes":0,"budget_bytes":21474836480,
    "tracks_per_ip":120,"addresses":0}
   ```

6. Ubah batas kapan saja di **Pengaturan** (berlaku untuk request berikutnya;
   key yang sudah terbit tidak berubah umurnya).

## 4. Endpoint

**Konsol — `BANKSAL_PORTAL_ADDR` (default `:8080`)**

| Method | Path | Fungsi |
|---|---|---|
| GET | `/`, `/masuk` | halaman login (sesi aktif → beranda peran) |
| POST | `/masuk`, `/keluar` | mulai / akhiri sesi |
| GET | `/saya`, `/saya/key` | panel member: ringkasan dan daftar key sendiri |
| POST | `/saya/key`, `/saya/key/cabut` | terbitkan / cabut key sendiri |
| GET | `/admin`, `/admin/key`, `/admin/pengaturan` | panel owner |
| GET | `/admin/key/{id}` | halaman edit key (fallback tanpa JS) |
| GET | `/admin/pengguna` | daftar akun + form buat/ubah |
| GET | `/admin/storage` | penjelajah bucket R2: folder, objek, unduh, indeks |
| POST | `/admin/pengguna/buat`, `/admin/pengguna/ubah` | buat akun / nonaktifkan / reset sandi |
| GET | `/partials/dialog/{tambah\|edit\|hapus\|cabut}` | isi dialog (HTMX; `?dialog=` untuk tanpa JS) |
| POST | `/admin/buat`, `/admin/ubah`, `/admin/cabut`, `/admin/pulihkan`, `/admin/hapus` | CRUD key |
| GET | `/api/status?key=` | JSON meter (dipakai HTMX) |
| GET | `/healthz` | probe konsol |

Rute portal publik lama (`POST /`, `/buat`, `/cek`, `/hapus`) sudah dihapus dari
mux: `POST /buat` menjawab 404, bukan sekadar disembunyikan.

**Addon — `BANKSAL_ADDON_ADDR` (default `:8081`)** — semua di bawah segmen key; path lain 404.

| Method | Path | Fungsi |
|---|---|---|
| GET | `/<key>/manifest.json` | manifest BitChord |
| GET | `/<key>/healthz` | status + `daily` + `keyDaily` |
| GET | `/<key>/search?q=` | pencarian (katalog upstream atau SQLite FTS5) |
| GET | `/<key>/stream/{id}` | JSON metadata + `url` audio (presigned R2 / signed `/media`) |
| GET/HEAD | `/<key>/media/{id}?exp=&sig=` | byte audio ber-Range; mode R2 → 302 ke presigned URL |

Bentuk route addon dan field `healthz` mengikuti tabel paritas
([`docs/PARITY.md`](docs/PARITY.md) baris 10, 17, 11): HMAC dihitung atas
`EscapedPath() + "." + exp`, jadi `sig` terikat ke path lengkap termasuk key.

Contoh nyata:

```bash
KEY=<api-key-dari-/saya>           # contoh: bd_live_xxxxxxxxxxxxxxxxxxxxxxxxxx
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
ln -sfn "$PWD/.env" ~/.config/banksal/env         # sumber tunggal, bukan salinan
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
# di .env repo
BANKSAL_PORTAL_ADDR=0.0.0.0:8080
BANKSAL_ADDON_ADDR=0.0.0.0:8081
BANKSAL_ADMIN_PASSWORD=<kata sandi>
# BANKSAL_INSECURE jangan diisi kalau sudah pakai HTTPS
```

Lalu buka `http://<ip-lan>:8080`. Untuk HTTPS tanpa membuka port: `tailscale serve
https / http://127.0.0.1:8080` (dan `:8081` untuk addon) — detail di DEPLOY.md §5.

## 8. Struktur repo

```
cmd/banksal/          # main: config → store → dua http.Server → shutdown; import
internal/config/       # .env + env asli, validasi saat boot (termasuk R2)
internal/store/        # SQLite: keys, users, usage, settings, events, tracks; migrasi v5
internal/auth/         # sesi, CSRF, argon2id, rate limit
internal/limits/       # per-IP harian, budget byte global, override key, WIB
internal/library/      # parser tag FLAC/ALAC, importer, katalog lokal
internal/storage/      # abstraksi byte: disk lokal + klien R2 SigV4 (r2/)
internal/addon/        # data plane: manifest, search, media, stream, cache blok, signed URL
internal/console/      # kontrol plane: SSR + HTMX, handler member (/saya) & owner (/admin)
internal/upstream/     # klien katalog (mode upstream, fallback, user-agent, stall)
web/static/            # app.css, app.js, htmx.min.js, ikon SVG (go:embed)
web/templates/         # SSR: masuk, saya, admin, partials/ (dialog, fallback tanpa JS)
docs/                  # ARCHITECTURE.md, PARITY.md, DEPLOY.md
design/                # sumber desain FigCraft + preview + prototype (jangan diubah dari sini)
packaging/             # systemd unit, PKGBUILD
```

Batas yang dijaga: `internal/addon` dan `internal/console` tidak saling impor —
keduanya hanya bertemu lewat `store`, `keys`, `limits`.

## 9. Status & batasan

Sudah berjalan: dua listener, migrasi SQLite v5, akun owner/member dengan sesi
argon2id, portal publik dihapus dari mux (`POST /buat` → 404), panel member
`/saya`, panel owner `/admin/pengguna`, otorisasi peran di server (member → 403,
key akun lain → 404), kuota per-IP + budget byte, override per key, pengaturan
runtime, dan UI responsif tanpa JavaScript (form + CSRF di server).

Pustaka sendiri: `LIBRARY_MODE=local` membaca tag FLAC/ALAC, indeks FTS5,
importer idempoten, dan byte dari Cloudflare R2 lewat presigned URL (Range/206
sudah diuji terhadap bucket nyata: `206 1024`, `206 256` di tengah berkas,
`403` setelah TTL, magic `fLaC`).

Belum:

1. **Multi-akun belum diuji end-to-end di VPS produksi** — yang terbukti baru
   test paket (`go test -race ./internal/console`) dan uji manual lokal.
2. **Jurisdiction bucket R2** (EU/FedRAMP/US) belum diuji; endpoint-nya beda dan
   harus diisi manual di `R2_ENDPOINT`.
3. **Prefix key `bd_live_`** sengaja belum diganti; mengganti berarti semua key
   beredar harus diterbitkan ulang (`CHANGELOG.md`).

Catatan yang bukan bug, supaya tidak dikejar:

- Listener addon hanya punya `/<key>/healthz` (bentuk field mengikuti PARITY #17).
  Probe systemd/uptime pakai `http://127.0.0.1:8080/healthz`.
- Panel web di `frontend/` membutuhkan JavaScript (Svelte 5 SPA); UI SSR/HTMX
  lama telah dihapus pada Fase 6 migrasi (`MIGRATION.md`).
- Angka "GB" adalah GiB (20 × 1024³).

## 10. Troubleshooting

| Gejala | Sebab / solusi |
|---|---|
| proses keluar, log `BANKSAL_ADMIN_PASSWORD: wajib diisi` | isi kata sandi admin |
| login berhasil tapi langsung kembali ke `/masuk` | cookie `Secure` di HTTP → `BANKSAL_INSECURE=1` (dev saja), atau produksi memakai `*.vercel.app` (beda *site* → browser blokir cookie `SameSite=Strict`; wajib custom domain same-site mis. `banksal.…` ↔ `api.…`) |
| Firefox `CORS request did not succeed. Status code: (null)` | request gagal sebelum sampai ke server (biasanya negative DNS cache `NXDOMAIN` untuk subdomain `api.…` atau Cloudflare Access aktif di `api.…`) |
| preflight `OPTIONS` ditolak browser | pastikan `BANKSAL_WEB_ORIGINS` memuat origin frontend persis (tanpa path/trailing slash), lalu restart server |
| `403 daily-tracks` / `daily-budget` | kuota hari itu habis; lihat `/<key>/healthz` → `daily`; pulih 00:00 WIB |
| `429` saat buat key | batas pembuatan key per akun (`buat_key_per_jam`) |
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

Proyek privat. Akun hanya untuk operator dan keluarganya — tidak ada
pendaftaran publik, email, atau verifikasi pihak ketiga. Username dan nama
tampilan disimpan apa adanya; IP disimpan sebagai hash (`sha256(salt + ip)`),
bukan alamat mentah. Password di-hash argon2id; kode key hanya tersimpan sebagai
`sha256`.

## 13. Lisensi

BANKSAL dilisensikan di bawah **GNU General Public License versi 3**
(`GPL-3.0-only`). Teks lengkap ada di `LICENSE`; pemegang hak cipta
Ahmad Fauzan Adiman, 2026. Karena tidak ada klausa "or later" pada notice,
lisensinya versi 3 saja, bukan "3 atau lebih baru".

`packaging/PKGBUILD` memakai `license=('GPL-3.0-only')`. Tiga font di
`frontend/public/fonts/` berlisensi SIL OFL dan lisensinya disertakan terpisah
(`frontend/public/fonts/LICENSE.md`); berkas font itu tetap di bawah OFL, bukan GPL.