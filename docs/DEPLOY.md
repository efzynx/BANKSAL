# Deploy banksal

Satu binary Go, dua listener HTTP, tanpa Node, tanpa dependensi sistem (SQLite
sudah di dalam binary lewat `modernc.org/sqlite`). Dokumen ini adalah jalur
operasional yang dipakai Fase 7: build, systemd **user** unit, paket Arch,
akses dari HP, backup, dan troubleshooting.

Referensi desain: `docs/ARCHITECTURE.md` §4 (konfigurasi), §13 (operasional).
Semua perintah di bawah sudah dijalankan pada Arch Linux, systemd 262, Go 1.27.

---

## 0. Cara tercepat (satu perintah)

Dari root repo, satu perintah membangun, memasang, dan menjalankan layanan yang
hidup terus (auto-restart saat crash, dan saat reboot berkat `enable-linger`):

```bash
./run.sh start
```

Perintah itu melakukan, berurutan dan idempoten:

1. `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"` → `bin/banksal`, lalu
   disalin ke `~/.local/bin/banksal`. Skrip menyuntik
   `-X ...internal/console.Version=<pkgver PKGBUILD>` supaya healthz melaporkan
   versi yang sama dengan paket (`dev` bila PKGBUILD tidak terbaca).
2. Memasang `~/.config/systemd/user/banksal.service` dari `packaging/` +
   `systemctl --user daemon-reload`.
3. **Tidak membuat berkas env.** Sumber tunggal adalah `.env` di root repo
   (sudah ada isinya: kata sandi, kredensial R2, mode pustaka). Skrip hanya
   mengecek bahwa berkas itu ada, `BANKSAL_ADMIN_PASSWORD` tidak kosong, dan
   izinnya 600. Unit systemd membaca berkas yang sama lewat symlink
   `~/.config/banksal/env -> <repo>/.env`, jadi mengedit `.env` + `./run.sh
   restart` sudah cukup. Kalau `.env` belum ada, skrip berhenti dan menyuruh
   `cp .env.example .env`.
4. `loginctl enable-linger` bila belum aktif, lalu
   `systemctl --user enable --now banksal`.
5. Menunggu `GET /healthz` menjawab 200 (maks 30 detik), lalu mencetak URL
   portal, URL addon, path env, dan cara melihat log.

Perintah lain:

```bash
./run.sh status     # status unit + MainPID + /healthz
./run.sh logs       # journalctl --user -u banksal -f
./run.sh restart    # setelah ganti biner atau mengubah env
./run.sh stop
./run.sh doctor     # cek go, curl, systemd, linger, port, izin env
./run.sh uninstall  # stop + disable + hapus unit; data TIDAK dihapus
```

Kata sandi admin diambil dari `.env` repo (bukan dibuat acak skrip). Lihat
nilainya, lalu `./run.sh restart`:

```bash
grep ^BANKSAL_ADMIN_PASSWORD= .env
```

Mesin tanpa systemd user: `./run.sh --foreground` (alias `dev`) menjalankan
biner di latar depan dengan loop auto-restart (jeda 2 detik, PID di
`~/.local/share/banksal/run.pid`, log ke `~/.local/share/banksal/run.log`).
`start` otomatis jatuh ke mode ini bila systemd user tidak tersedia.

---

## 1. Ringkasan tata letak

| Hal | Nilai |
|---|---|
| Binary | `~/.local/bin/banksal` (manual) / `/usr/bin/banksal` (paket) |
| Direktori kerja | `~/.local/share/banksal` |
| Env | `<repo>/.env` (sumber tunggal); unit membacanya lewat symlink `~/.config/banksal/env` |
| Database | `~/.local/share/banksal/data/banksal.db` |
| Cache media | `~/.local/share/banksal/.cache` (atau `~/.cache/banksal`) |
| Secret signed URL | `~/.local/share/banksal/.media-secret` (0600) |
| Unit | `~/.config/systemd/user/banksal.service` |
| PID mode latar depan | `~/.local/share/banksal/run.pid` |
| Log mode latar depan | `~/.local/share/banksal/run.log` |
| Listener konsol/admin | `:8080` (`BANKSAL_PORTAL_ADDR`) |
| Listener addon | `:8081` (`BANKSAL_ADDON_ADDR`) |

Direktori kerja **sengaja** bukan root repo: `data/`, `.cache/`, dan
`.media-secret` tidak boleh mendarat di source tree (alasan yang sama membuat
ketiganya ada di `.gitignore`).

---

## 2. Prasyarat

- **Go 1.27** untuk membangun (`go.mod` menulis `go 1.27`). Hanya dibutuhkan
  saat build; binary hasilnya statis (`CGO_ENABLED=0`).
- **Tidak perlu** SQLite, Node, npm, atau Python. Tidak ada `libsqlite3` yang
  ditautkan — driver-nya pure Go.
- Dua port bebas: **8080** (konsol) dan **8081** (addon).
- systemd user manager (standar di distro systemd). Untuk unit yang hidup tanpa
  sesi login: `loginctl enable-linger "$USER"`.
- Untuk paket Arch: `base-devel`, `go`, `pacman` (standar).

Cek cepat:

```bash
go version                      # harus >= go1.27
ss -lntp | grep -E ':808[01]'   # harus kosong
curl -sS https://tracks.monochrome.st/ -o /dev/null -w '%{http_code}\n'  # upstream katalog
```

---

## 3. Build dan pasang binary (manual)

```bash
# dari root repo — versi ditanamkan lewat -ldflags (tanpa ini healthz = "dev")
VERSION=$(git describe --tags --always 2>/dev/null || echo dev)
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/efzynx/banksal/internal/console.Version=$VERSION" \
  -o banksal ./cmd/banksal

install -Dm755 banksal "$HOME/.local/bin/banksal"

# direktori data & konfigurasi (WAJIB ada sebelum unit dinyalakan, lihat §6)
mkdir -p "$HOME/.local/share/banksal/data"
mkdir -p "$HOME/.config/banksal"
chmod 700 "$HOME/.local/share/banksal"
```

Tanpa `BANKSAL_ADMIN_PASSWORD` binary menolak boot (exit 1) — ini pengaman, bukan
bug:

```console
$ ./banksal
{"level":"ERROR","msg":"berhenti karena error","error":"config tidak valid:\n  - BANKSAL_ADMIN_PASSWORD: wajib diisi (tidak boleh kosong)"}
$ echo $?
1
```

Uji cepat tanpa systemd (http lokal):

```bash
cd "$HOME/.local/share/banksal"
BANKSAL_ADMIN_PASSWORD='ganti-ini' BANKSAL_INSECURE=1 "$HOME/.local/bin/banksal" &
curl -sS http://127.0.0.1:8080/healthz
# {"ok":true,"version":"1.0.0","db":"ok","day":"2026-12-09"}
# "version" = nilai -X internal/console.Version (PKGBUILD: pkgver); build
# lokal tanpa ldflags menjawab "dev".
kill %1
```

---

## 4. Struktur direktori data

```
~/.local/share/banksal/
├── data/
│   ├── banksal.db        # SQLite WAL: keys, usage, settings, events
│   ├── banksal.db-wal
│   └── banksal.db-shm
├── .cache/                # blok media + bitmap (boleh dibuang kapan saja)
└── .media-secret          # 0600, kunci HMAC signed URL
```

Semua path di konfigurasi relatif terhadap **direktori kerja** proses, bukan
terhadap lokasi binary. Karena unit memakai
`WorkingDirectory=%h/.local/share/banksal`, nilai default
`BANKSAL_DB_PATH=data/banksal.db` dan `BANKSAL_CACHE_DIR=.cache` otomatis benar.

Cache alternatif di XDG (`BANKSAL_CACHE_DIR=/home/<user>/.cache/banksal`) juga
diizinkan unit, **tapi direktorinya harus dibuat dulu** — `ProtectHome=read-only`
membuat aplikasi tidak bisa `mkdir` di `$HOME/.cache`:

```bash
mkdir -p "$HOME/.cache/banksal"
```

---

## 5. Berkas env

Unit membaca `EnvironmentFile=%h/.config/banksal/env`, dan `run.sh` membuat path
itu sebagai **symlink ke `<repo>/.env`** — satu sumber, bukan salinan. Formatnya
`KEY=VALUE`; komentar `#` hanya boleh di awal baris (systemd EnvironmentFile
tidak membuang komentar di belakang nilai); tanpa `export`; tanpa ekspansi
`$HOME`/`~` — pakai path absolut.

```bash
# <repo>/.env   — chmod 600: berkas ini memuat kata sandi operator.

# ── Listener ──────────────────────────────────────────────────────────────
# :8080 = konsol portal/admin. Di belakang Caddy, biarkan 127.0.0.1 saja.
BANKSAL_PORTAL_ADDR=127.0.0.1:8080
# :8081 = addon (manifest/search/stream/media). Ini yang diakses BitChord.
# 0.0.0.0 hanya aman di belakang Tailscale atau Caddy (§8).
BANKSAL_ADDON_ADDR=0.0.0.0:8081

# ── Keamanan ──────────────────────────────────────────────────────────────
# WAJIB. Kata sandi operator tunggal (argon2id saat boot, tidak disimpan).
BANKSAL_ADMIN_PASSWORD=ganti-dengan-kata-sandi-panjang
# 0 = cookie sesi pakai Secure. Set 1 HANYA untuk http lokal (dev/LAN polos):
# dengan https, BANKSAL_INSECURE=1 membuat login tidak bisa dipertahankan browser.
BANKSAL_INSECURE=0
# Proxy tepercaya, dipisah koma (CIDR atau IP tunggal). Isi HANYA alamat proxy
# (Caddy/Tailscale di host ini = loopback). Di luar daftar, header
# CF-Connecting-IP / X-Forwarded-For diabaikan total. Kosong = tidak percaya
# header apa pun (default aman untuk instance telanjang). Lihat §8.2.
# TRUSTED_PROXIES=127.0.0.1/32,::1/128
TRUSTED_PROXIES=
# Kosong = pakai .media-secret di direktori kerja (dibuat 0600 bila tidak ada).
# Mengisi nilai baru = semua signed URL lama tidak valid.
BANKSAL_MEDIA_SECRET=
# Kosong = skema+Host diambil dari request (X-Forwarded-Proto dihormati).
# Isi eksplisit di belakang reverse proxy supaya link absolut pasti https.
BANKSAL_PUBLIC_BASE_URL=https://addon.example.com

# ── BitChord addon ────────────────────────────────────────────────────────
# off  = manifest tanpa flag auth
# log  = flag auth dilaporkan, request tetap dilayani (default, aman)
# enforce = manifest menyatakan bitchordAuth; client wajib attestation
BITCHORD_AUTH_MODE=log
BITCHORD_HOSTS=addon.example.com

# ── Penyimpanan (default sudah benar bila WorkingDirectory = data) ────────
BANKSAL_DB_PATH=data/banksal.db
BANKSAL_CACHE_DIR=.cache

# ── Upstream katalog ──────────────────────────────────────────────────────
CATALOG_BASE=https://tracks.monochrome.st
# UPSTREAM_FALLBACKS=https://cadangan.example.com
# STREAM_BASE=            # kosong = host audio ikut katalog

# ── Seed setelan produk — opsional, hanya saat DB baru ────────────────────
# Tidak perlu diisi. Default di kode sama dengan nilai di bawah, dan baris
# `settings` yang sudah ada TIDAK PERNAH ditimpa env. Setelah instalasi ubah
# lewat /admin/pengaturan, bukan file ini.
# DAILY_TRACKS_PER_IP=120
# DAILY_BUDGET_GB=20
# MEDIA_CONCURRENCY=3
# KEY_TTL_DAYS=30
# KEY_MAX_DAILY_TRACKS=60
# KEY_CREATE_PER_HOUR=5
# Umur signed URL — operasional, bukan setelan admin.
STREAM_TTL_SECONDS=21600

# ── Cache media ───────────────────────────────────────────────────────────
CACHE_MAX_MB=2048
CACHE_PRUNE_MS=60000

# ── Log (JSON ke stdout → journald) ───────────────────────────────────────
LOG_LEVEL=info
```

```bash
chmod 600 .env
```

Urutan prioritas konfigurasi: **env proses (termasuk `EnvironmentFile`) >
`.env` di direktori kerja > default**. Konsekuensinya: jangan menaruh `.env` di
`~/.local/share/banksal` — berkas itu akan terbaca dan bisa membingungkan saat
nilainya berbeda dengan berkas env systemd. Satu sumber kebenaran: berkas env
systemd.

Untuk menjalankan **manual tanpa systemd**, contoh yang sama boleh disimpan
sebagai `~/.local/share/banksal/.env` (dibaca dari direktori kerja, bukan dari
lokasi binary). Pilih salah satu: `.env` untuk uji manual, berkas env systemd
untuk operasi normal — jangan keduanya sekaligus.

Berkas env yang dibuat `./run.sh start` memakai `BANKSAL_INSECURE=1` karena layanan
diakses lewat `http://` di mesin ini (localhost/LAN). Kalau nanti dipasang di
belakang HTTPS (Caddy/Tailscale), ubah menjadi `BANKSAL_INSECURE=0` lalu
`./run.sh restart` — dengan `1`, cookie sesi kehilangan flag `Secure`.

Setelah mengubah berkas env: `systemctl --user restart banksal` (nilai dibaca
saat proses start; `daemon-reload` tidak cukup).

---

## 6. systemd user unit

Unit ada di repo: `packaging/banksal.service`. Isinya ringkas:

| Setelan | Nilai | Kenapa |
|---|---|---|
| `ExecStart` | `%h/.local/bin/banksal` | instalasi manual; paket memakai drop-in (§7) |
| `WorkingDirectory` | `%h/.local/share/banksal` | data tidak di source tree |
| `EnvironmentFile` | `%h/.config/banksal/env` | symlink ke `<repo>/.env` (dibuat `run.sh`) |
| `Restart` / `RestartSec` | `always` / `2` | crash loop terkendali |
| `StartLimitIntervalSec` | `0` | tidak pernah menyerah setelah crash berulang |
| `TimeoutStopSec` | `20` | app drain 15 s (stream aktif diselesaikan) |
| `NoNewPrivileges` dkk. | aktif | hanya opsi prctl/seccomp — aman untuk user unit |
| `UMask` | `0077` | DB berisi hash key/kata sandi → 0600 |
| `User=`/`Group=` | **tidak ada** | user unit sudah berjalan sebagai pemiliknya |

Pasang dan jalankan:

```bash
install -Dm644 packaging/banksal.service "$HOME/.config/systemd/user/banksal.service"
systemctl --user daemon-reload
systemctl --user enable --now banksal

systemctl --user status banksal --no-pager
curl -sS http://127.0.0.1:8080/healthz
journalctl --user -u banksal -f         # log JSON realtime
journalctl --user -u banksal -n 100 --no-pager
```

Cara tercepat tetap `./run.sh start` (§0): perintah itu yang melakukan ketiga
langkah di atas sekaligus, plus membuat direktori data dan berkas env, plus
menyalakan `loginctl enable-linger` bila belum aktif. Langkah manual di atas
berguna bila ingin memasang sendiri tanpa skrip.

Hidup tanpa sesi login (mis. server yang hanya diakses lewat SSH/Tailscale):

```bash
loginctl enable-linger "$USER"
loginctl show-user "$USER" -p Linger     # Linger=yes
```

Catatan yang sudah diverifikasi dan mudah menjebak:

1. **Direktori kerja harus ada sebelum start.** `WorkingDirectory=` dan
   `ReadWritePaths=` (tanpa `-`) bersifat wajib. Kalau belum dibuat, unit gagal
   dengan:

   ```console
   banksal.service: Failed to set up mount namespacing: /home/<user>/.local/share/banksal: No such file or directory
   banksal.service: Main process exited, code=exited, status=226/NAMESPACE
   ```

   Karena itu `mkdir -p` di §3 bukan formalitas.
2. **`EnvironmentFile` wajib ada.** File yang hilang = unit gagal start. Isi
   minimalnya `BANKSAL_ADMIN_PASSWORD=...`.
3. `ReadWritePaths=-%h/.cache/banksal` boleh tidak ada; pakai `BANKSAL_CACHE_DIR`
   default (`.cache` di dalam direktori data) bila malas mengurus dua lokasi.
4. Perubahan unit: `systemctl --user daemon-reload`, lalu `restart`.
5. Unit berjalan sebagai user, jadi **port < 1024 tidak bisa** dipakai — di
   belakang Caddy ini tidak masalah.
6. **Jangan menambah `ProtectSystem=`, `ProtectHome=`, `PrivateTmp=`, atau
   `ProtectKernel*=` pada user unit di host yang melarang unprivileged user
   namespace** (Ubuntu 24.04+ dengan AppArmor, sebagian image container/WSL).
   systemd lalu gagal menurunkan capability bounding set **sebelum exec** dan
   unit berulang mati dengan:

   ```console
   banksal.service: Failed to drop capabilities: Operation not permitted
   banksal.service: Main process exited, code=exited, status=218/CAPABILITIES
   ```

   Itu bukan bug aplikasi: `ExecStart` belum pernah dijalankan. Unit di repo
   sengaja hanya memakai hardening berbasis prctl/seccomp. Kalau host Anda
   memang mendukung user namespace, tambahkan lewat drop-in terpisah:

   ```bash
   systemctl --user edit banksal
   # [Service]
   # PrivateTmp=true
   # ProtectSystem=strict
   # ProtectHome=read-only
   # ReadWritePaths=%h/.local/share/banksal
   # ReadWritePaths=-%h/.cache/banksal
   ```

---

## 7. Paket Arch (`PKGBUILD`)

`packaging/PKGBUILD` membangun paket `banksal` (`x86_64`/`aarch64`,
`depends=()`, `makedepends=('go')`). Sumbernya arsip lokal
`banksal-$pkgver.tar.gz` — **tidak di-commit**, dibuat ulang dari repo:

```bash
cd /home/efzyn/Project/banksal
mkdir -p /tmp/pkgbuild-bd
cp packaging/PKGBUILD packaging/banksal.service packaging/10-execstart.conf /tmp/pkgbuild-bd/
tar --exclude=./.git --exclude=./bin --exclude=./data --exclude=./.cache \
    --exclude=./design --exclude='./*.db' --exclude=./.env --exclude=./.media-secret \
    --exclude='*.pkg.tar.*' \
    --transform 's,^\.,banksal-1.0.0,' -czf /tmp/pkgbuild-bd/banksal-1.0.0.tar.gz .

cd /tmp/pkgbuild-bd
makepkg -f --nodeps
bsdtar -tf banksal-1.0.0-1-x86_64.pkg.tar.zst
```

Isi paket yang diharapkan:

```
usr/bin/banksal
usr/lib/systemd/user/banksal.service
usr/lib/systemd/user/banksal.service.d/10-execstart.conf
usr/share/doc/banksal/DEPLOY.md
```

`sha256sums=('SKIP')` karena arsip dibuat ulang tiap verifikasi; untuk rilis
sungguhan ganti dengan `sha256sum` arsip yang diunggah.

### Memakai paket

```bash
sudo pacman -U banksal-1.0.0-1-x86_64.pkg.tar.zst   # (tidak dijalankan di fase ini)
mkdir -p "$HOME/.local/share/banksal/data" "$HOME/.config/banksal"
ln -sfn "$PWD/.env" "$HOME/.config/banksal/env"   # sumber tunggal (§5)
systemctl --user daemon-reload
systemctl --user enable --now banksal
```

Drop-in `10-execstart.conf` disediakan paket karena unitnya menunjuk
`%h/.local/bin/banksal` (jalur instalasi manual) sementara paket memasang
binary di `/usr/bin/banksal`. Tanpa drop-in itu unit hasil paket akan gagal
dengan `203/EXEC`. Data, env, dan secret tetap milik pengguna di `$HOME`.

Kalau ingin memakai binary manual padahal unit berasal dari paket:

```bash
mkdir -p "$HOME/.config/systemd/user/banksal.service.d"
printf '[Service]\nExecStart=\nExecStart=%%h/.local/bin/banksal\n' \
  > "$HOME/.config/systemd/user/banksal.service.d/20-manual.conf"
systemctl --user daemon-reload && systemctl --user restart banksal
```

---

## 8. Akses dari HP

Aturan tunggal: **jangan pernah** membuka 8080/8081 ke internet publik tanpa
lapisan auth/transport. Konsol hanya punya satu kata sandi operator dan sesi
12 jam; addon dirancang untuk diakses lewat key di URL, bukan untuk telanjang di
internet.

### 8.1 Lewat Tailscale (paling sederhana, tanpa DNS publik)

Tailscale sudah login di server dan di HP; tailnet sudah terenkripsi (WireGuard),
jadi tidak ada port yang perlu dibuka ke internet.

Dua pilihan (sintaks `tailscale serve` 1.104):

```bash
# A. akses langsung IP tailnet (http di dalam tailnet → BANKSAL_INSECURE=1)
tailscale ip -4                      # mis. 100.101.102.103
# buka http://100.101.102.103:8080

# B. HTTPS tailnet (disarankan; cookie tetap Secure, BANKSAL_INSECURE=0)
tailscale serve --bg --https=443  http://127.0.0.1:8080   # portal
tailscale serve --bg --https=8443 http://127.0.0.1:8081   # addon (BitChord)
tailscale serve status
# portal https://<host>.<tailnet>.ts.net/
# addon  https://<host>.<tailnet>.ts.net:8443/
```

Untuk addon di HP (BitChord), pakai alamat `:8443` dari baris B: BitChord
membutuhkan URL berakhiran `/<key>/manifest.json`, jadi addon di-serve di root
port-nya sendiri, bukan di sub-path.

Batasi siapa yang boleh: Tailscale ACL (`tailscale.com/cap/...`) — jangan
`autogroup:internet` untuk port ini.

### 8.2 Lewat Caddy (HTTPS publik, port tetap lokal)

`Caddyfile` — **subdomain terpisah** (disarankan; path konsol dan addon
bertabrakan karena keduanya menangani `/`):

```caddyfile
# addon: ini yang ditempel ke BitChord
addon.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8081
}

# konsol/admin: hanya untuk Anda. Bisa juga dikunci ke tailnet.
admin.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Satu host untuk keduanya — route berdasarkan bentuk key (26 karakter base32
huruf kecil, §15.1):

```caddyfile
bd.example.com {
    @addon path_regexp ^/[a-z2-7]{26}/(manifest\.json|healthz|search|stream|media)(/|$)
    reverse_proxy @addon 127.0.0.1:8081
    reverse_proxy 127.0.0.1:8080
}
```

Lalu di `.env` repo (dibaca unit lewat symlink):

```
BANKSAL_PORTAL_ADDR=127.0.0.1:8080
BANKSAL_ADDON_ADDR=127.0.0.1:8081
BANKSAL_INSECURE=0
BANKSAL_PUBLIC_BASE_URL=https://addon.example.com
# Caddy berjalan di host yang sama: hanya loopback yang boleh mengirim
# CF-Connecting-IP / X-Forwarded-For. Kosong = header proxy tidak dipercaya.
TRUSTED_PROXIES=127.0.0.1/32,::1/128
```

`TRUSTED_PROXIES` adalah daftar CIDR (atau IP tunggal), dipisah koma, dari
**alamat proxy itu sendiri** — bukan alamat klien. Bila `RemoteAddr` request
tidak ada di daftar, `CF-Connecting-IP` dan `X-Forwarded-For` diabaikan
sepenuhnya, jadi klien tidak bisa memalsukan IP-nya sendiri. Divalidasi saat
boot: entri salah menghentikan proses dengan pesan yang menyebut entrinya.

**Jangan** mengisi rentang publik, rentang LAN klien, atau `0.0.0.0/0` di sini.
Begitu rentangnya terlalu lebar, siapa pun di dalamnya bisa mengirim
`X-Forwarded-For` sendiri dan melewati kuota per-IP, jeda login, serta batas
`/api/status` (audit §3.3). Kalau Caddy ada di host lain, isi alamat host itu
persis (`/32` atau `/128`), dan batasi juga di firewall supaya hanya ia yang bisa
menghubungi 8080/8081.

Peringatan:

- **HTTPS wajib** kalau `BANKSAL_INSECURE=0`. Cookie `bd_session` memakai `Secure`,
  jadi login lewat `http://` akan tampak berhasil lalu langsung logout.
- `BANKSAL_INSECURE=1` hanya untuk http lokal/LAN polos. Di belakang HTTPS,
  membiarkannya `1` melemahkan cookie tanpa alasan.
- Caddy meneruskan `X-Forwarded-Proto`, jadi signed URL tetap `https`; mengisi
  `BANKSAL_PUBLIC_BASE_URL` eksplisit menghilangkan ketergantungan itu.
- Jangan `reverse_proxy` ke `0.0.0.0:` dan jangan buka firewall 8080/8081 ke
  publik. Cukup 443/80 milik Caddy.
- Kalau Caddy berada di host lain, isi `TRUSTED_PROXIES` dengan alamat host itu
  (`/32` atau `/128`) dan batasi firewall, supaya header `X-Forwarded-*` tidak
  bisa dipalsukan.

---

## 9. URL untuk BitChord

Setelah key diterbitkan lewat portal (`/buat`) atau admin (`/admin/key`):

```
https://<host>/<key>/manifest.json
```

Contoh nyata:

```
https://addon.example.com/k3x9m2q7v4t1b8n6d5r0s2ajcz/manifest.json
```

- `<key>` = 26 karakter base32 huruf kecil (dari portal; rahasia — jangan
  ditempel di tempat umum).
- Yang ditempel ke BitChord adalah URL **manifest**, bukan `.../search`.
- Cek cepat: `curl -sS https://<host>/<key>/manifest.json | jq .id` →
  `"st.efzyn.monochrome"`; `/<key>/healthz` untuk kuota key itu.
- Key dicabut/dihapus → manifest 404 (bukan 403), sesuai §8.1.
- `BITCHORD_HOSTS` hanya dipakai untuk log/healthz; mengisinya tidak membatasi
  akses.

---

## 10. Operasi harian

```bash
systemctl --user restart banksal        # setelah ganti binary / env
systemctl --user status banksal
journalctl --user -u banksal -f
journalctl --user -u banksal --since '1 hour ago' | grep '"level":"ERROR"'

curl -sS http://127.0.0.1:8080/healthz          # konsol: db + versi
curl -sS http://127.0.0.1:8081/<key>/healthz    # addon: kuota key itu
```

- **Restart = semua sesi admin logout** (sesi disimpan di memori, §9). Ini
  perilaku yang disengaja untuk satu operator.
- Log JSON ke stdout → journald. Log tidak pernah memuat key/password/sig
  mentah (§13).
- Setelan runtime (kuota, budget, slot, TTL key, key/jam) diubah dari
  `/admin/pengaturan`; nilai env hanya seed saat baris belum ada, jadi
  mengubah env setelah DB terisi **tidak** menimpa setelan admin.

---

## 11. Backup dan restore

Yang wajib:

| Path | Wajib? | Isi |
|---|---|---|
| `data/` | **wajib** | keys, usage, settings, events (satu-satunya sumber kebenaran) |
| `.media-secret` | **wajib** bila ingin signed URL lama tetap sah | kunci HMAC |
| `.cache/` | boleh dibuang | blok media, akan diisi ulang |

Backup (paling aman: hentikan dulu supaya WAL tidak bergerak):

```bash
systemctl --user stop banksal
cd "$HOME/.local/share/banksal"
tar -czf "$HOME/banksal-backup-$(date +%F).tar.gz" data .media-secret
stat -c '%a %n' .media-secret          # 600

# tanpa downtime (WAL aman di-copy apa adanya: .db + .db-wal + .db-shm)
cp -a data .media-secret "$HOME/banksal-snapshot-$(date +%F)/"
systemctl --user start banksal
```

Restore:

```bash
systemctl --user stop banksal
cd "$HOME/.local/share/banksal"
mv data data.rusak.$(date +%s)              # simpan yang lama, jangan dihapus
tar -xzf "$HOME/banksal-backup-YYYY-MM-DD.tar.gz"   # mengembalikan data/ + .media-secret
chmod 600 .media-secret
systemctl --user start banksal
curl -sS http://127.0.0.1:8080/healthz
```

Setelah restore: semua sesi admin hilang (wajar), key dan usage kembali seperti
saat backup, dan signed URL yang dibuat dengan `.media-secret` lama tetap sah.

---

## 12. Upgrade

```bash
# 1. backup dulu (data/)
# 2. ganti binary
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/efzynx/banksal/internal/console.Version=$(git describe --tags --always 2>/dev/null || echo dev)" \
  -o /tmp/banksal ./cmd/banksal
systemctl --user stop banksal
install -Dm755 /tmp/banksal "$HOME/.local/bin/banksal"
systemctl --user start banksal
# atau via paket:
# sudo pacman -U banksal-<versi>-1-x86_64.pkg.tar.zst && systemctl --user restart banksal

# 3. verifikasi
curl -sS http://127.0.0.1:8080/healthz          # "ok":true + versi baru
journalctl --user -u banksal -n 30 --no-pager   # cari "store siap" & "schema_version"
```

Migrasi skema berjalan otomatis saat boot lewat `PRAGMA user_version`
(forward-only: hanya `CREATE`/`ALTER`, tidak pernah menurunkan versi). Karena
itu:

- **Jangan downgrade binary** setelah DB naik versi — kode lama tidak mengenal
  kolom/tabel baru dan bisa menolak start. Kalau harus mundur, restore `data/`
  dari backup yang dibuat sebelum upgrade.
- `schema_version` terlihat di log `store siap` dan di `/healthz` (`db":"ok"`).
- Upgrade tidak mengubah key yang sudah terbit maupun usage hari itu.

---

## 13. Troubleshooting

**Port bentrok** — unit restart berulang, log `listen tcp :8080: bind: address
already in use`:

```bash
ss -lntp | grep -E ':808[01]'
systemctl --user status banksal --no-pager | head -5
# ganti BANKSAL_PORTAL_ADDR/BANKSAL_ADDON_ADDR di .env repo, lalu restart
```

Pastikan tidak ada instance kedua (mis. binary lama yang masih jalan manual
atau unit sistem lain).

**`database is locked`** — SQLite WAL dengan `busy_timeout=5000` sudah menangani
kontensi normal. Kalau muncul terus:

- dua proses memakai DB yang sama (cek `pgrep -af banksal`);
- direktori DB di filesystem jaringan/NFS (jangan);
- backup menyalin `data/` saat proses hidup tanpa ikut `-wal`/`-shm` →
  salin ketiganya atau stop dulu.

**Upstream lambat / 502 / 503** — pemetaan yang benar dan bukan bug:

| Gejala | Arti |
|---|---|
| `/search` 502 `{"tracks":[],"error":"catalogue unreachable"}` | katalog (`CATALOG_BASE`) menolak/timeout |
| `/search` 429 `upstream rate limited` + `Retry-After` | upstream membalas 429; teruskan jeda ke client |
| `/stream` 503 `upstream unavailable` + `Retry-After: 3` | metadata track gagal diambil |
| `/media` gagal di tengah stream | koneksi upstream putus; client akan retry range |

Cek: `curl -sS -o /dev/null -w '%{http_code}\n' https://tracks.monochrome.st/search?q=test`.
Kalau upstream mengubah syarat (mis. butuh sesi/401), naikkan `LOG_LEVEL=debug`
dan lihat log; jangan mengubah endpoint upstream (§8.6).

**403 vs 429 — beda arti, jangan tertukar:**

| Status | Body | Arti | Tindakan |
|---|---|---|---|
| `403` | `daily-tracks` | kuota track per IP hari ini habis | tunggu `Retry-After` (detik ke tengah malam WIB) / naikkan setelan |
| `403` | `daily-budget` | budget byte global habis | tunggu reset harian atau naikkan `budget_harian` |
| `429` | `rate-limit` | slot stream penuh / batas buat key per jam / login | ulangi setelah `Retry-After` |
| `403` | `link expired or invalid` | sig/exp signed URL salah atau kedaluwarsa | minta client ambil `/stream` baru |

Semua respons itu menyertakan `Retry-After` dalam detik. Kalau BitChord
menampilkan "gagal" tanpa detail, cek header di `journalctl`.

**Sesi admin habis / logout sendiri** — sesi 12 jam dan **hilang saat restart**
(disimpan di memori). Login ulang di `/masuk`. Setelah 5 percobaan salah ada
jeda 15 menit (429) — tunggu saja. Restart memang menghapus jeda itu (state di
memori), tetapi sekaligus menghapus semua sesi; tidak perlu kalau hanya salah
ketik.

**Login "berhasil" tapi langsung terlempar ke `/masuk`** — cookie `Secure` di
atas `http://`. Set `BANKSAL_INSECURE=1` untuk http lokal, atau akses lewat https.

**Unit gagal `status=226/NAMESPACE`** — `~/.local/share/banksal` belum ada
(§6 catatan 1).

**`status=203/EXEC`** — `ExecStart` menunjuk binary yang tidak ada: paket
memasang `/usr/bin/banksal`, unit manual menunjuk `%h/.local/bin/banksal`.
Lihat §7 untuk drop-in.

**`status=1/FAILURE` + log `config tidak valid`** — env kurang/ salah;
`BANKSAL_ADMIN_PASSWORD` wajib tidak kosong.

**Unit restart terus-menerus** — perilaku yang diharapkan setelah crash adalah
dicoba ulang terus (`Restart=always`, `RestartSec=2`, `StartLimitIntervalSec=0`),
jadi restart berulang berarti penyebabnya persisten:

```bash
./run.sh doctor                                  # port, env, izin, versi
journalctl --user -u banksal -n 50 --no-pager   # cari "berhenti karena error"
systemctl --user show -p NRestarts --value banksal
```

Penyebab paling sering: port 8080/8081 dipakai proses lain, atau
`BANKSAL_ADMIN_PASSWORD` kosong di berkas env (lihat §5).

**`./run.sh` bilang healthz belum 200 padahal unit aktif** — tunggu beberapa
detik (`RestartSec=2` + migrasi DB), lalu `./run.sh status`. Kalau tetap,
`./run.sh logs` dan lihat baris `berhenti karena error`.

---

## 14. Checklist go-live

- [ ] `BANKSAL_ADMIN_PASSWORD` diisi dan berkas env `chmod 600`.
- [ ] Login `/masuk` sebagai `owner` berhasil; ganti sandi lewat panel setelah itu.
- [ ] Akun anggota dibuat di `/admin/pengguna`; anggota bisa masuk `/masuk`.
- [ ] Anggota membuat key sendiri di `/saya/key`, key itu dipakai BitChord dan
      memutar satu lagu.
- [ ] `POST /buat` menjawab **404** (portal publik benar-benar mati).
- [ ] `BANKSAL_INSECURE=0` bila diakses lewat https.
- [ ] `BANKSAL_PORTAL_ADDR`/`BANKSAL_ADDON_ADDR` hanya `127.0.0.1` (Caddy) atau di belakang
      Tailscale; tidak ada port terbuka ke publik.
- [ ] `~/.local/share/banksal/data` ada, `data/` + `.media-secret` masuk backup.
- [ ] `systemctl --user enable --now banksal` + `loginctl enable-linger`.
- [ ] `curl /healthz` → `{"ok":true,...}`.
- [ ] Key diterbitkan, `manifest.json` 200, URL ditempel ke BitChord.
- [ ] Bila memakai R2: keempat `R2_*` terisi, `GET /stream/{id}` mengembalikan
      `url` ber-`X-Amz-Signature`, dan `curl -H 'Range: bytes=0-1023' <url>`
      menjawab `206 1024`.
- [ ] `journalctl --user -u banksal -f` dipantau saat pemakaian pertama.
---

## 15. Akun dan anggota keluarga

Portal publik sudah dihapus. Urutan pemasangan akun:

1. Boot pertama membuat akun `owner` dari `BANKSAL_ADMIN_PASSWORD` (hanya bila
   tabel `users` masih kosong). Login di `/masuk` dengan username `owner`.
2. Owner membuka `/admin/pengguna`, membuat satu akun per orang (username,
   nama tampilan, role `member`, kata sandi minimal 8 karakter). Serahkan
   sandi lewat jalur pribadi, bukan chat grup.
3. Tiap anggota masuk `/masuk`, lalu membuat key sendiri di `/saya/key`. Kode
   `bd_live_…` hanya tampil sekali; kalau hilang, cabut dan buat baru.
4. Owner bisa menonaktifkan akun atau mereset sandi di `/admin/pengguna`.
   Nonaktifkan langsung membuang sesi akun itu dan key-nya berhenti dipakai
   addon (key tidak dihapus, hanya tidak bisa dipakai).

Yang tidak ada lagi: pendaftaran sendiri, cek key tanpa login, dan Password Key
per key. Kalau ada dokumentasi lama yang menyebut `POST /buat`, itu sudah tidak
berlaku — rutenya tidak terdaftar dan menjawab 404.

### 15.1 Mode pustaka sendiri (`LIBRARY_MODE=local`)

Byte audio bisa dibaca dari disk atau dialirkan langsung dari Cloudflare
R2; yang menentukan adalah `R2_*` di berkas env.

```bash
# 1. taruh musik di mana saja, lalu impor ke katalog
./bin/banksal import --dir ~/Music --dry-run   # lihat dulu, tidak menulis
./bin/banksal import --dir ~/Music

# 2. aktifkan mode lokal di berkas env
$EDITOR .env
#   LIBRARY_MODE=local
#   BANKSAL_LIBRARY_DIR=/home/<user>/Music
#   BANKSAL_PRESIGN_TTL=900

./run.sh restart
```

### 15.2 R2 (byte langsung dari bucket)

Isi keempat nilai inti. Kosongkan **semua** untuk tetap memakai disk; mengisi
sebagian membuat boot ditolak dengan pesan yang menyebut variabelnya.

```bash
#   R2_ACCOUNT_ID=<account id Cloudflare>
#   R2_ACCESS_KEY_ID=<token akses R2>
#   R2_SECRET_ACCESS_KEY=<secret token>
#   R2_BUCKET=bank-music-flac
#   R2_ENDPOINT=            # kosong = https://<account>.r2.cloudflarestorage.com
#   R2_PREFIX=              # opsional
```

Buat token di dashboard R2 dengan izin **Object Read & Write** pada satu bucket
saja. Lalu unggah koleksi:

```bash
./bin/banksal import --dir ~/Music --upload   # HEAD dulu, unggah yang belum ada
./run.sh restart
```

Verifikasi bahwa byte benar-benar keluar dari R2 dan Range bekerja:

```bash
KEY=$(...); ID=$(...)
URL=$(curl -s "http://127.0.0.1:8081/$KEY/stream/$ID" | jq -r .url)
curl -s -o /dev/null -w '%{http_code} %{size_download}\n' -H 'Range: bytes=0-1023' "$URL"
# harapan: 206 1024
curl -s -H 'Range: bytes=0-3' "$URL" | xxd -p   # harapan: 664c6143 (fLaC)
```

Kalau hasilnya 403, signature tidak cocok: periksa `R2_SECRET_ACCESS_KEY` dan
bahwa jam host benar (SigV4 menandatangani waktu). Kalau 404, kunci objek di DB
tidak sama dengan path di bucket — jalankan `import --upload` dari `--dir` yang
sama seperti saat impor.

Konsekuensi yang perlu diterima:

- Server hanya mengirim katalog + presign; bandwidth VPS kecil. Byte audio
  mengalir BitChord → R2 langsung.
- Presigned URL bocor hanya membuka satu track selama `BANKSAL_PRESIGN_TTL`
  (default 15 menit). Jangan menaikkannya ke jam-jaman.
- Salinan lokal di klien mungkin terjadi bila `allowDownloads` aktif di manifest;
  itu pilihan sadar untuk bank pribadi, bukan kebocoran.
- Byte tidak ditranscode: file 24/192 dikirim 24/192.

### 15.3 Yang perlu diingat

- `--dir` menentukan **kunci objek**: path relatif terhadap direktori itulah yang
  disimpan di DB dan dipakai sebagai kunci storage. Memindahkan akar pustaka
  setelah impor berarti kuncinya tidak lagi cocok; jalankan `import --prune`
  dari direktori baru.
- `--prune` menghapus baris yang berkasnya sudah tidak ada. Tanpa itu, katalog
  menyimpan track yang byte-nya tidak bisa diambil (`/stream` 404).
- Impor menghitung `sha256` setiap berkas: 100 GB koleksi butuh waktu sekali
  jalan, tetapi impor ulang setelah itu hanya membaca ulang berkas yang berubah
  isinya.
- Berkas dengan tag rusak dilewati dan dilaporkan di ringkasan; importer tidak
  berhenti karena satu berkas buruk.
- `BANKSAL_DB_PATH` harus berkas yang sama dengan yang dipakai layanan, kalau
  tidak katalog yang diimpor tidak terlihat oleh server.
- Backup: `data/` (DB) cukup. Berkas audio ada di luar; ikutkan `~/Music` ke
  skema backup Anda sendiri.


---

## 16. Frontend SPA (Vercel + API)

Antarmuka web BANKSAL berada di `frontend/` (Svelte 5 + Vite + TypeScript) dan
berbicara ke listener `:8080` lewat `/api/v1/*`. Server Go tidak lagi menyajikan
template HTML/HTMX.

### 16.1 Topologi & Domain (wajib same-site)

Cookie sesi memakai `HttpOnly; SameSite=Strict; Secure`. Karena itu frontend
dan API **wajib berbagi root domain (same-site)** dan keduanya memakai HTTPS:

| Subdomain | Tujuan | Cara routing |
|---|---|---|
| `banksal.bitchord-desktop.my.id` | Vercel (`frontend/`) | DNS `CNAME` ke Vercel (DNS only) |
| `api.bitchord-desktop.my.id` | VPS `http://127.0.0.1:8080` | Cloudflare Tunnel (`cloudflared`) **atau** Caddy |
| `addon1.bitchord-desktop.my.id` | VPS `http://127.0.0.1:8081` | Cloudflare Tunnel **atau** Caddy (tidak berubah) |

> **Cloudflare Tunnel** direkomendasikan bila tidak ingin mengekspos IP VPS:
> cukup tambahkan Public Hostname `api.bitchord-desktop.my.id → http://localhost:8080`
> di tunnel yang sama dengan `addon1`. Jangan aktifkan Cloudflare Access pada
> subdomain `api` agar preflight CORS (`OPTIONS`) tidak terhalang halaman login.

### 16.2 Konfigurasi server (`.env`)

```bash
BANKSAL_WEB_ORIGINS=https://banksal.bitchord-desktop.my.id
TRUSTED_PROXIES=127.0.0.1/32,::1/128
BANKSAL_INSECURE=0
```

`internal/httpx` otomatis memprioritaskan `CF-Connecting-IP` selama koneksi
`cloudflared`/Caddy masuk dari alamat di `TRUSTED_PROXIES`.

### 16.3 Konfigurasi Vercel & Build Lokal

Di project Vercel:
- **Root Directory**: `frontend`
- **Framework Preset**: `Vite` (`npm run build`, output `dist`)
- **Environment Variable**: `VITE_API_BASE=https://api.bitchord-desktop.my.id`
- **Custom Domain**: `banksal.bitchord-desktop.my.id`
- `frontend/vercel.json` sudah memuat rewrite SPA dan header CSP `connect-src`.

Build & uji lokal:

```bash
cd frontend
npm install
npm run check
npm test
npm run build
```

### 16.4 Verifikasi & Troubleshooting Cookie/CORS

Uji preflight CORS dari terminal:

```bash
curl -i -X OPTIONS https://api.bitchord-desktop.my.id/api/v1/session \
  -H 'Origin: https://banksal.bitchord-desktop.my.id' \
  -H 'Access-Control-Request-Method: POST'
```

Harus menjawab `204 No Content` dengan `Access-Control-Allow-Origin: https://banksal.bitchord-desktop.my.id`
dan `Access-Control-Allow-Credentials: true`.

- **Login sukses lalu langsung kembali ke `/masuk`**: pastikan mengakses lewat
  custom domain `https://banksal.…` (bukan `*.vercel.app`) dan `BANKSAL_INSECURE=0`
  di HTTPS (atau `BANKSAL_INSECURE=1` khusus dev `http://localhost`).
- **Firefox `CORS request did not succeed. Status code: (null)`**: request
  gagal di lapisan DNS/jaringan sebelum sampai ke server (cek `dig @1.1.1.1 api.…`,
  flush cache DNS lokal/browser, dan pastikan Cloudflare Access tidak dipasang di `api.…`).
- **403 pada mutasi (`POST`/`PUT`/`PATCH`/`DELETE`)**: pastikan frontend
  mengirim header `X-CSRF-Token` dari respons `GET /api/v1/session`.
