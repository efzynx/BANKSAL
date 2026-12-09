# Deploy bd-addon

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

1. `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"` → `bin/bd-addon`, lalu
   disalin ke `~/.local/bin/bd-addon`. Skrip menyuntik
   `-X ...internal/console.Version=<pkgver PKGBUILD>` supaya healthz melaporkan
   versi yang sama dengan paket (`dev` bila PKGBUILD tidak terbaca).
2. Memasang `~/.config/systemd/user/bd-addon.service` dari `packaging/` +
   `systemctl --user daemon-reload`.
3. Membuat `~/.config/bd-addon/env` (0600) dari `.env.example` bila belum ada:
   **`BD_ADMIN_PASSWORD` diisi acak 24 heksadesimal** (nilainya tidak pernah
   dicetak skrip), `PORTAL_ADDR=:8080`, `ADDON_ADDR=:8081`, dan
   `BD_DB_PATH`/`BD_CACHE_DIR` absolut di `~/.local/share/bd-addon/`.
4. `loginctl enable-linger` bila belum aktif, lalu
   `systemctl --user enable --now bd-addon`.
5. Menunggu `GET /healthz` menjawab 200 (maks 30 detik), lalu mencetak URL
   portal, URL addon, path env, dan cara melihat log.

Perintah lain:

```bash
./run.sh status     # status unit + MainPID + /healthz
./run.sh logs       # journalctl --user -u bd-addon -f
./run.sh restart    # setelah ganti biner atau mengubah env
./run.sh stop
./run.sh doctor     # cek go, curl, systemd, linger, port, izin env
./run.sh uninstall  # stop + disable + hapus unit; data TIDAK dihapus
```

Kata sandi admin dibuat acak. Lihat nilainya (dan ganti bila mau) di
`~/.config/bd-addon/env`, lalu `./run.sh restart`:

```bash
grep ^BD_ADMIN_PASSWORD= "$HOME/.config/bd-addon/env"
```

Mesin tanpa systemd user: `./run.sh --foreground` (alias `dev`) menjalankan
biner di latar depan dengan loop auto-restart (jeda 2 detik, PID di
`~/.local/share/bd-addon/run.pid`, log ke `~/.local/share/bd-addon/run.log`).
`start` otomatis jatuh ke mode ini bila systemd user tidak tersedia.

---

## 1. Ringkasan tata letak

| Hal | Nilai |
|---|---|
| Binary | `~/.local/bin/bd-addon` (manual) / `/usr/bin/bd-addon` (paket) |
| Direktori kerja | `~/.local/share/bd-addon` |
| Env systemd | `~/.config/bd-addon/env` |
| Database | `~/.local/share/bd-addon/data/bd-addon.db` |
| Cache media | `~/.local/share/bd-addon/.cache` (atau `~/.cache/bd-addon`) |
| Secret signed URL | `~/.local/share/bd-addon/.media-secret` (0600) |
| Unit | `~/.config/systemd/user/bd-addon.service` |
| PID mode latar depan | `~/.local/share/bd-addon/run.pid` |
| Log mode latar depan | `~/.local/share/bd-addon/run.log` |
| Listener konsol/admin | `:8080` (`PORTAL_ADDR`) |
| Listener addon | `:8081` (`ADDON_ADDR`) |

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
  -ldflags "-s -w -X github.com/efzynx/bd-addon/internal/console.Version=$VERSION" \
  -o bd-addon ./cmd/bd-addon

install -Dm755 bd-addon "$HOME/.local/bin/bd-addon"

# direktori data & konfigurasi (WAJIB ada sebelum unit dinyalakan, lihat §6)
mkdir -p "$HOME/.local/share/bd-addon/data"
mkdir -p "$HOME/.config/bd-addon"
chmod 700 "$HOME/.local/share/bd-addon"
```

Tanpa `BD_ADMIN_PASSWORD` binary menolak boot (exit 1) — ini pengaman, bukan
bug:

```console
$ ./bd-addon
{"level":"ERROR","msg":"berhenti karena error","error":"config tidak valid:\n  - BD_ADMIN_PASSWORD: wajib diisi (tidak boleh kosong)"}
$ echo $?
1
```

Uji cepat tanpa systemd (http lokal):

```bash
cd "$HOME/.local/share/bd-addon"
BD_ADMIN_PASSWORD='ganti-ini' BD_INSECURE=1 "$HOME/.local/bin/bd-addon" &
curl -sS http://127.0.0.1:8080/healthz
# {"ok":true,"version":"1.0.0","db":"ok","day":"2026-12-09"}
# "version" = nilai -X internal/console.Version (PKGBUILD: pkgver); build
# lokal tanpa ldflags menjawab "dev".
kill %1
```

---

## 4. Struktur direktori data

```
~/.local/share/bd-addon/
├── data/
│   ├── bd-addon.db        # SQLite WAL: keys, usage, settings, events
│   ├── bd-addon.db-wal
│   └── bd-addon.db-shm
├── .cache/                # blok media + bitmap (boleh dibuang kapan saja)
└── .media-secret          # 0600, kunci HMAC signed URL
```

Semua path di konfigurasi relatif terhadap **direktori kerja** proses, bukan
terhadap lokasi binary. Karena unit memakai
`WorkingDirectory=%h/.local/share/bd-addon`, nilai default
`BD_DB_PATH=data/bd-addon.db` dan `BD_CACHE_DIR=.cache` otomatis benar.

Cache alternatif di XDG (`BD_CACHE_DIR=/home/<user>/.cache/bd-addon`) juga
diizinkan unit, **tapi direktorinya harus dibuat dulu** — `ProtectHome=read-only`
membuat aplikasi tidak bisa `mkdir` di `$HOME/.cache`:

```bash
mkdir -p "$HOME/.cache/bd-addon"
```

---

## 5. Berkas env

Unit membaca **`~/.config/bd-addon/env`** (bukan `.env`). Formatnya `KEY=VALUE`,
komentar `#`, tanpa `export`, tanpa ekspansi `$HOME`/`~` — pakai path absolut.

```bash
# ~/.config/bd-addon/env
# chmod 600: berkas ini memuat kata sandi operator.

# ── Listener ──────────────────────────────────────────────────────────────
# :8080 = konsol portal/admin. Di belakang Caddy, biarkan 127.0.0.1 saja.
PORTAL_ADDR=127.0.0.1:8080
# :8081 = addon (manifest/search/stream/media). Ini yang diakses BitChord.
# 0.0.0.0 hanya aman di belakang Tailscale atau Caddy (§8).
ADDON_ADDR=0.0.0.0:8081

# ── Keamanan ──────────────────────────────────────────────────────────────
# WAJIB. Kata sandi operator tunggal (argon2id saat boot, tidak disimpan).
BD_ADMIN_PASSWORD=ganti-dengan-kata-sandi-panjang
# 0 = cookie sesi pakai Secure. Set 1 HANYA untuk http lokal (dev/LAN polos):
# dengan https, BD_INSECURE=1 membuat login tidak bisa dipertahankan browser.
BD_INSECURE=0
# Proxy tepercaya, dipisah koma (CIDR atau IP tunggal). Isi HANYA alamat proxy
# (Caddy/Tailscale di host ini = loopback). Di luar daftar, header
# CF-Connecting-IP / X-Forwarded-For diabaikan total. Kosong = tidak percaya
# header apa pun (default aman untuk instance telanjang). Lihat §8.2.
# TRUSTED_PROXIES=127.0.0.1/32,::1/128
TRUSTED_PROXIES=
# Kosong = pakai .media-secret di direktori kerja (dibuat 0600 bila tidak ada).
# Mengisi nilai baru = semua signed URL lama tidak valid.
BD_MEDIA_SECRET=
# Kosong = skema+Host diambil dari request (X-Forwarded-Proto dihormati).
# Isi eksplisit di belakang reverse proxy supaya link absolut pasti https.
BD_PUBLIC_BASE_URL=https://addon.example.com

# ── BitChord addon ────────────────────────────────────────────────────────
# off  = manifest tanpa flag auth
# log  = flag auth dilaporkan, request tetap dilayani (default, aman)
# enforce = manifest menyatakan bitchordAuth; client wajib attestation
BITCHORD_AUTH_MODE=log
BITCHORD_HOSTS=addon.example.com

# ── Penyimpanan (default sudah benar bila WorkingDirectory = data) ────────
BD_DB_PATH=data/bd-addon.db
BD_CACHE_DIR=.cache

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
chmod 600 "$HOME/.config/bd-addon/env"
```

Urutan prioritas konfigurasi: **env proses (termasuk `EnvironmentFile`) >
`.env` di direktori kerja > default**. Konsekuensinya: jangan menaruh `.env` di
`~/.local/share/bd-addon` — berkas itu akan terbaca dan bisa membingungkan saat
nilainya berbeda dengan berkas env systemd. Satu sumber kebenaran: berkas env
systemd.

Untuk menjalankan **manual tanpa systemd**, contoh yang sama boleh disimpan
sebagai `~/.local/share/bd-addon/.env` (dibaca dari direktori kerja, bukan dari
lokasi binary). Pilih salah satu: `.env` untuk uji manual, berkas env systemd
untuk operasi normal — jangan keduanya sekaligus.

Berkas env yang dibuat `./run.sh start` memakai `BD_INSECURE=1` karena layanan
diakses lewat `http://` di mesin ini (localhost/LAN). Kalau nanti dipasang di
belakang HTTPS (Caddy/Tailscale), ubah menjadi `BD_INSECURE=0` lalu
`./run.sh restart` — dengan `1`, cookie sesi kehilangan flag `Secure`.

Setelah mengubah berkas env: `systemctl --user restart bd-addon` (nilai dibaca
saat proses start; `daemon-reload` tidak cukup).

---

## 6. systemd user unit

Unit ada di repo: `packaging/bd-addon.service`. Isinya ringkas:

| Setelan | Nilai | Kenapa |
|---|---|---|
| `ExecStart` | `%h/.local/bin/bd-addon` | instalasi manual; paket memakai drop-in (§7) |
| `WorkingDirectory` | `%h/.local/share/bd-addon` | data tidak di source tree |
| `EnvironmentFile` | `%h/.config/bd-addon/env` | rahasia di luar repo |
| `Restart` / `RestartSec` | `always` / `2` | crash loop terkendali |
| `StartLimitIntervalSec` | `0` | tidak pernah menyerah setelah crash berulang |
| `TimeoutStopSec` | `20` | app drain 15 s (stream aktif diselesaikan) |
| `ProtectSystem`/`ProtectHome` | `strict` / `read-only` | hanya direktori data yang bisa ditulis |
| `ReadWritePaths` | `%h/.local/share/bd-addon`, `-%h/.cache/bd-addon` | awalan `-` = opsional |
| `UMask` | `0077` | DB berisi hash key/kata sandi → 0600 |
| `User=`/`Group=` | **tidak ada** | user unit sudah berjalan sebagai pemiliknya |

Pasang dan jalankan:

```bash
install -Dm644 packaging/bd-addon.service "$HOME/.config/systemd/user/bd-addon.service"
systemctl --user daemon-reload
systemctl --user enable --now bd-addon

systemctl --user status bd-addon --no-pager
curl -sS http://127.0.0.1:8080/healthz
journalctl --user -u bd-addon -f         # log JSON realtime
journalctl --user -u bd-addon -n 100 --no-pager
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
   bd-addon.service: Failed to set up mount namespacing: /home/<user>/.local/share/bd-addon: No such file or directory
   bd-addon.service: Main process exited, code=exited, status=226/NAMESPACE
   ```

   Karena itu `mkdir -p` di §3 bukan formalitas.
2. **`EnvironmentFile` wajib ada.** File yang hilang = unit gagal start. Isi
   minimalnya `BD_ADMIN_PASSWORD=...`.
3. `ReadWritePaths=-%h/.cache/bd-addon` boleh tidak ada; pakai `BD_CACHE_DIR`
   default (`.cache` di dalam direktori data) bila malas mengurus dua lokasi.
4. Perubahan unit: `systemctl --user daemon-reload`, lalu `restart`.
5. Unit berjalan sebagai user, jadi **port < 1024 tidak bisa** dipakai — di
   belakang Caddy ini tidak masalah.

---

## 7. Paket Arch (`PKGBUILD`)

`packaging/PKGBUILD` membangun paket `bd-addon` (`x86_64`/`aarch64`,
`depends=()`, `makedepends=('go')`). Sumbernya arsip lokal
`bd-addon-$pkgver.tar.gz` — **tidak di-commit**, dibuat ulang dari repo:

```bash
cd /home/efzyn/Project/bd-addon
mkdir -p /tmp/pkgbuild-bd
cp packaging/PKGBUILD packaging/bd-addon.service packaging/10-execstart.conf /tmp/pkgbuild-bd/
tar --exclude=./.git --exclude=./bin --exclude=./data --exclude=./.cache \
    --exclude=./design --exclude='./*.db' --exclude=./.env --exclude=./.media-secret \
    --exclude='*.pkg.tar.*' \
    --transform 's,^\.,bd-addon-1.0.0,' -czf /tmp/pkgbuild-bd/bd-addon-1.0.0.tar.gz .

cd /tmp/pkgbuild-bd
makepkg -f --nodeps
bsdtar -tf bd-addon-1.0.0-1-x86_64.pkg.tar.zst
```

Isi paket yang diharapkan:

```
usr/bin/bd-addon
usr/lib/systemd/user/bd-addon.service
usr/lib/systemd/user/bd-addon.service.d/10-execstart.conf
usr/share/doc/bd-addon/DEPLOY.md
```

`sha256sums=('SKIP')` karena arsip dibuat ulang tiap verifikasi; untuk rilis
sungguhan ganti dengan `sha256sum` arsip yang diunggah.

### Memakai paket

```bash
sudo pacman -U bd-addon-1.0.0-1-x86_64.pkg.tar.zst   # (tidak dijalankan di fase ini)
mkdir -p "$HOME/.local/share/bd-addon/data" "$HOME/.config/bd-addon"
install -m600 /dev/null "$HOME/.config/bd-addon/env"   # lalu isi (§5)
systemctl --user daemon-reload
systemctl --user enable --now bd-addon
```

Drop-in `10-execstart.conf` disediakan paket karena unitnya menunjuk
`%h/.local/bin/bd-addon` (jalur instalasi manual) sementara paket memasang
binary di `/usr/bin/bd-addon`. Tanpa drop-in itu unit hasil paket akan gagal
dengan `203/EXEC`. Data, env, dan secret tetap milik pengguna di `$HOME`.

Kalau ingin memakai binary manual padahal unit berasal dari paket:

```bash
mkdir -p "$HOME/.config/systemd/user/bd-addon.service.d"
printf '[Service]\nExecStart=\nExecStart=%%h/.local/bin/bd-addon\n' \
  > "$HOME/.config/systemd/user/bd-addon.service.d/20-manual.conf"
systemctl --user daemon-reload && systemctl --user restart bd-addon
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
# A. akses langsung IP tailnet (http di dalam tailnet → BD_INSECURE=1)
tailscale ip -4                      # mis. 100.101.102.103
# buka http://100.101.102.103:8080

# B. HTTPS tailnet (disarankan; cookie tetap Secure, BD_INSECURE=0)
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

Lalu di `~/.config/bd-addon/env`:

```
PORTAL_ADDR=127.0.0.1:8080
ADDON_ADDR=127.0.0.1:8081
BD_INSECURE=0
BD_PUBLIC_BASE_URL=https://addon.example.com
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

- **HTTPS wajib** kalau `BD_INSECURE=0`. Cookie `bd_session` memakai `Secure`,
  jadi login lewat `http://` akan tampak berhasil lalu langsung logout.
- `BD_INSECURE=1` hanya untuk http lokal/LAN polos. Di belakang HTTPS,
  membiarkannya `1` melemahkan cookie tanpa alasan.
- Caddy meneruskan `X-Forwarded-Proto`, jadi signed URL tetap `https`; mengisi
  `BD_PUBLIC_BASE_URL` eksplisit menghilangkan ketergantungan itu.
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
systemctl --user restart bd-addon        # setelah ganti binary / env
systemctl --user status bd-addon
journalctl --user -u bd-addon -f
journalctl --user -u bd-addon --since '1 hour ago' | grep '"level":"ERROR"'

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
systemctl --user stop bd-addon
cd "$HOME/.local/share/bd-addon"
tar -czf "$HOME/bd-addon-backup-$(date +%F).tar.gz" data .media-secret
stat -c '%a %n' .media-secret          # 600

# tanpa downtime (WAL aman di-copy apa adanya: .db + .db-wal + .db-shm)
cp -a data .media-secret "$HOME/bd-addon-snapshot-$(date +%F)/"
systemctl --user start bd-addon
```

Restore:

```bash
systemctl --user stop bd-addon
cd "$HOME/.local/share/bd-addon"
mv data data.rusak.$(date +%s)              # simpan yang lama, jangan dihapus
tar -xzf "$HOME/bd-addon-backup-YYYY-MM-DD.tar.gz"   # mengembalikan data/ + .media-secret
chmod 600 .media-secret
systemctl --user start bd-addon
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
  -ldflags "-s -w -X github.com/efzynx/bd-addon/internal/console.Version=$(git describe --tags --always 2>/dev/null || echo dev)" \
  -o /tmp/bd-addon ./cmd/bd-addon
systemctl --user stop bd-addon
install -Dm755 /tmp/bd-addon "$HOME/.local/bin/bd-addon"
systemctl --user start bd-addon
# atau via paket:
# sudo pacman -U bd-addon-<versi>-1-x86_64.pkg.tar.zst && systemctl --user restart bd-addon

# 3. verifikasi
curl -sS http://127.0.0.1:8080/healthz          # "ok":true + versi baru
journalctl --user -u bd-addon -n 30 --no-pager   # cari "store siap" & "schema_version"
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
systemctl --user status bd-addon --no-pager | head -5
# ganti PORTAL_ADDR/ADDON_ADDR di ~/.config/bd-addon/env, lalu restart
```

Pastikan tidak ada instance kedua (mis. binary lama yang masih jalan manual
atau unit sistem lain).

**`database is locked`** — SQLite WAL dengan `busy_timeout=5000` sudah menangani
kontensi normal. Kalau muncul terus:

- dua proses memakai DB yang sama (cek `pgrep -af bd-addon`);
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
atas `http://`. Set `BD_INSECURE=1` untuk http lokal, atau akses lewat https.

**Unit gagal `status=226/NAMESPACE`** — `~/.local/share/bd-addon` belum ada
(§6 catatan 1).

**`status=203/EXEC`** — `ExecStart` menunjuk binary yang tidak ada: paket
memasang `/usr/bin/bd-addon`, unit manual menunjuk `%h/.local/bin/bd-addon`.
Lihat §7 untuk drop-in.

**`status=1/FAILURE` + log `config tidak valid`** — env kurang/ salah;
`BD_ADMIN_PASSWORD` wajib tidak kosong.

**Unit restart terus-menerus** — perilaku yang diharapkan setelah crash adalah
dicoba ulang terus (`Restart=always`, `RestartSec=2`, `StartLimitIntervalSec=0`),
jadi restart berulang berarti penyebabnya persisten:

```bash
./run.sh doctor                                  # port, env, izin, versi
journalctl --user -u bd-addon -n 50 --no-pager   # cari "berhenti karena error"
systemctl --user show -p NRestarts --value bd-addon
```

Penyebab paling sering: port 8080/8081 dipakai proses lain, atau
`BD_ADMIN_PASSWORD` kosong di berkas env (lihat §5).

**`./run.sh` bilang healthz belum 200 padahal unit aktif** — tunggu beberapa
detik (`RestartSec=2` + migrasi DB), lalu `./run.sh status`. Kalau tetap,
`./run.sh logs` dan lihat baris `berhenti karena error`.

---

## 14. Checklist go-live

- [ ] `BD_ADMIN_PASSWORD` diisi dan berkas env `chmod 600`.
- [ ] `BD_INSECURE=0` bila diakses lewat https.
- [ ] `PORTAL_ADDR`/`ADDON_ADDR` hanya `127.0.0.1` (Caddy) atau di belakang
      Tailscale; tidak ada port terbuka ke publik.
- [ ] `~/.local/share/bd-addon/data` ada, `data/` + `.media-secret` masuk backup.
- [ ] `systemctl --user enable --now bd-addon` + `loginctl enable-linger`.
- [ ] `curl /healthz` → `{"ok":true,...}`.
- [ ] Key diterbitkan, `manifest.json` 200, URL ditempel ke BitChord.
- [ ] `journalctl --user -u bd-addon -f` dipantau saat pemakaian pertama.