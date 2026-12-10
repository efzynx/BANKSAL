# AUDIT — review kode & uji end-to-end

Hasil review menyeluruh atas `banksal` sebagai penerus (rewrite) dari
`BitChord-Addon-efzyn` (Node/Fastify). Dokumen ini **tidak mengubah kode
produksi**; semua temuan adalah usulan + bukti reproduksi.

| | |
|---|---|
| Tanggal | 2026-12-09 |
| Commit yang direview | `226ec9f` (HEAD, working tree bersih) |
| Go | `go1.27.4 linux/amd64`, `CGO_ENABLED=0` |
| Metode | baca seluruh paket + uji HTTP nyata terhadap katalog palsu deterministik (127.0.0.1:18099), DB & cache di `/tmp`, tanpa menyentuh `data/`, `.env`, `bin/` |
| Lingkup | 16 406 LOC Go (47 file, 14 file test), 63 file template, `docs/*`, `packaging/*` |

Ringkasan satu baris: **arsitektur dan lapisan datanya sehat; lapisan form
admin punya dua bug perusak data yang tidak tertangkap test suite.**

---

## 1. Verdict

| Aspek | Nilai | Catatan |
|---|---|---|
| Struktur & pemisahan paket | **A** | `addon` dan `console` benar-benar tidak saling impor; bertemu hanya lewat `store`/`limits`/`upstream` |
| Kualitas data plane (stream, cache, signed URL) | **A** | bit-exact terhadap upstream, range/seek/HEAD/416 benar, tidak ada kebocoran fd/goroutine |
| Model limit (per-IP + budget + override) | **A−** | logika benar & `-race` bersih, tapi input IP-nya bisa dipalsukan (§3.3) |
| Lapisan auth | **A−** | CSRF tiga lapis, argon2id, sesi 12 jam; celah di `/api/status` dan rate limit (§3.5, §3.9) |
| Lapisan form/template | **D** | dua bug kritis yang merusak data, satu bug yang mengosongkan override (§3.1, §3.2, §3.4) |
| Dokumentasi | **B−** | sangat detail, tapi angka dan statusnya sudah basi di titik-titik yang paling diklaim (§4) |
| Operasional (packaging, systemd) | **B+** | unit hardened dengan benar; tidak ada CI, tidak ada LICENSE (§4) |

Kualitas keseluruhan: **jauh di atas** sistem lama (3 446 LOC `.mjs` + 25 MB
`node_modules` + `run.sh` 272 baris) dan di atas rata-rata proyek solo. Dua bug
kritisnya bukan masalah desain — keduanya murni salah sambung template↔handler.

---

## 2. Bukti bahwa fondasinya bersih

Dijalankan pada working tree apa adanya:

```
$ CGO_ENABLED=0 go build ./...        # 6.9 s, tanpa keluaran
$ go vet ./...                        # bersih
$ gofmt -l .                          # kosong
$ go test ./... -count=1              # 133 fungsi test, 194 assertion, 34 subtest
ok  internal/addon        4.8s
ok  internal/addon/cache  1.7s
ok  internal/auth         9.0s
ok  internal/console     21.9s
ok  internal/config       0.1s
ok  internal/limits       0.8s
ok  internal/store        6.2s
ok  internal/upstream     0.3s
$ go test -race ./... -count=1        # hijau, 288 s
```

Coverage per paket (`go test ./... -cover`):

| Paket | Coverage |
|---|---|
| `internal/limits` | 86.7% |
| `internal/auth` | 84.6% |
| `internal/store` | 81.2% |
| `internal/addon` | 78.5% |
| `internal/upstream` | 73.6% |
| `internal/console` | 73.0% |
| `internal/addon/cache` | 70.4% |
| `internal/config` | 23.8% |

Perilaku yang **saya buktikan bekerja** lewat HTTP nyata (bukan hanya unit test):

- **Kuota per-IP**: cap 2 → track ke-3 `403 daily-tracks` + `Retry-After` detik ke 00:00 WIB; replay track yang sama tetap `200`; track tak dikenal `404` tidak memakan kuota.
- **Slot stream**: cap 1 → track B `429 rate-limit`, tapi range untuk track A yang sedang dibaca tetap `206`.
- **Signed URL**: `sig` salah → `403 {"error":"link expired or invalid"}`; `exp` lampau → `403`; URL sah **tidak** bisa dipakai dari IP lain; URL sah **mati** setelah key dicabut (manifest & media sama-sama `404`).
- **Range**: `206` untuk `bytes=0-1023`, seek ke 4 MiB benar, `416` + `Content-Range: bytes */…` untuk range rusak, `HEAD` tanpa body, `Content-Type: audio/flac` dari 8 byte pertama.
- **Manifest**: `resources`, `settings`, `allowDownloads`, `checkValidLossless` identik dengan sistem lama; `bitchordAuth` hanya muncul di mode `enforce`.
- **Search**: `playable:false` dibuang, maks 15 track, judul album terisi, `X-Cache: MISS` lalu `HIT` untuk query beda kapital.
- **CSRF**: `POST /` tanpa token → `403` dan tabel `keys` tidak bertambah; `POST /masuk` tanpa token → `403`; `POST /admin/buat` tanpa token sesi → `403`; token HTML == cookie `bd_csrf`.
- **Rate limit buat key**: cap 3/jam → percobaan ke-3 `429`.
- **Ketahanan**: 300 pembacaan penuh paralel pada satu track → VmRSS 14.5 MB → 14.5 MB, thread 11 → 11, fd 13 → 13. Tidak ada kebocoran.
- **Performa**: 0.89–1.12 ms/request pada listener addon; `/admin/key` 20 ms dengan **50 029 key** di tabel (COUNT + ORDER BY tetap wajar); `/admin/pengaturan` 2 ms.
- **Paginasi**: 20 key → 10 baris + pager, `Halaman` tampil.
- **UI**: render Chromium headless 1440 & 390 — tidak ada overflow horizontal, dock bawah benar, target sentuh ≥44 px, kontras baik.
- **Static assets**: CSP ketat aktif (`default-src 'self'`, `frame-ancestors 'none'`), `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: same-origin`.

---

## 3. Bug

Semua di bawah **direproduksi**, bukan dugaan. Urutan berdasarkan dampak.

### 3.1 KRITIS — `daily_mb`: MB dirender di field berlabel GB, lalu dikali 1024 lagi

**Dampak:** override batas data per key rusak total, dan setiap edit nama pada
key yang punya override akan **ditolak** dengan pesan generik.

**Root:**

| File | Baris | Isi |
|---|---|---|
| `web/templates/partials/dialog_edit.html` | 67 | `name="daily_mb" … value="{{with .DailyMB}}{{.}}{{end}}"` + unit `GB/hari` |
| `web/templates/admin_key_edit.html` | 80 | sama, `value="{{with .KeyEdit.Row.DailyMB}}{{.}}{{end}}"` + `GB/hari` |
| `internal/console/handlers_admin.go` | 275 | `mb := gb * 1024 // GB/hari di form → MB/hari di DB` |
| `internal/console/handlers_admin.go` | 358 | `mb := gb * 1024` (jalur Edit) |

`store.Key.DailyMB` menyimpan **MB** (`healthz` mengalikannya `<< 20`), handler
menganggap input form **GB**. Template mengirim nilai mentah MB ke field GB.

**Reproduksi (jalur normal, tanpa trik):**

```
# key dengan 1 GB/hari
POST /admin/buat  daily_mb=1     → DB daily_mb = 1024 MB   (benar)

# buka halaman Edit
GET  /admin/key/22
     → <input name="daily_mb" value="1024">  ← label "GB/hari"
```

Dua akibat, tergantung budget global:

- **Budget default 20 GB** → `1024 GB > 20 GB` → validasi menolak. Jadi **mengubah
  nama saja** pada key ber-`daily_mb` selalu gagal dengan banner
  "Nilai tidak valid" (tidak menyebut field mana).
- **Budget dinaikkan ke 10 000 GB** → POST lolos dan tersimpan **1 048 576 MB**,
  yaitu **1 GB → 1024 GB**. Data rusak.

```
sebelum: daily_mb = 1024 MB  (1.0 GB)
POST /admin/ubah dengan value="1024" (persis seperti yang dirender)
sesudah: daily_mb = 1048576 MB (1024.0 GB)
DATA CORRUPTED: True
```

**Perbaikan:** kirim GB ke form (`{{div .DailyMB 1024}}` atau field baru
`DailyGB` di `view.go`), atau ubah label menjadi `MB/hari` dan buang `*1024` di
handler. Pilih satu sumber satuan; jangan biarkan template dan handler berbeda
pendapat.

---

### 3.2 KRITIS — `hari` diisi sisa hari, disimpan sebagai total hari dari `created_at`

**Dampak:** menyimpan form Edit tanpa mengubah apa pun **memperpendek masa
berlaku key** — dan bisa membuatnya langsung kedaluwarsa.

**Root:**

| File | Baris | Isi |
|---|---|---|
| `web/templates/admin_key_edit.html` | 56 | `name="hari" … value="{{.KeyEdit.Row.DaysLeft}}"` |
| `web/templates/partials/dialog_edit.html` | 43 | `name="hari" … value="{{.DaysLeft}}"` |
| `internal/console/view.go` | 656 | `DaysLeft: daysLeft(k.ExpiresAt)` — sisa hari |
| `internal/store/keys.go` | 549 | `args = append(args, k.CreatedAt+int64(days)*DaySeconds)` — total hari |

`hari` berarti **total durasi dari `created_at`**, tapi form menampilkan **sisa**.

**Reproduksi:**

```
key dibuat 20 hari lalu, TTL 30 hari → sisa 10 hari
GET /admin/key/27  → <input name="hari" value="10">
POST /admin/ubah { hari: "10" }        # tanpa perubahan lain

expires_at = created_at + 10 hari → -10 hari dari sekarang
manifest → 404
```

Key mati seketika. Ini juga berarti admin **tidak bisa** memperpanjang key yang
sedang berjalan tanpa menghitung manual.

**Perbaikan:** render `hari` sebagai total durasi (`(expires_at-created_at)/86400`),
atau ubah semantik store menjadi "sisa hari dari sekarang" dan sinkronkan
dokumentasi §2. Yang penting: satu arti, di dua tempat.

---

### 3.3 TINGGI — `X-Forwarded-For[0]` dipercaya tanpa syarat

**Dampak:** kuota per-IP (adil) dan slot stream bisa dilewati dengan satu header;
`daily.addresses` di `healthz` jadi sampah.

**Root:** `internal/addon/server.go:230-246`

```go
func clientIP(r *http.Request) string {
    if v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); v != "" {
        return v
    }
    if v := r.Header.Get("X-Forwarded-For"); v != "" { … return v }   // tanpa cek proxy
    …
}
```

`RemoteAddr` **tidak pernah** dibandingkan dengan daftar proxy tepercaya.

**Reproduksi** (cap = 2 distinct track/IP/hari):

```
IP sama, tanpa spoof:
  tr-01 → 200, tr-02 → 200, tr-03 → 403        ← benar

klien yang sama, spoof satu IP per track:
  tr-01 dari 198.51.100.60 → 200
  tr-02 dari 198.51.100.61 → 200
  tr-03 dari 198.51.100.62 → 200               ← kuota hilang

healthz daily.addresses = 59  → satu klien dihitung 59 alamat
```

Penting: **Caddy menambahkan** ke `X-Forwarded-For`, tidak menggantinya, jadi
entri `[0]` tetap milik klien. Artinya skenario deploy di `docs/DEPLOY.md` §8.2
memang rentan, bukan hanya BANKSAL_ADDON_ADDR telanjang.

**Perbaikan:** tambah `TRUSTED_PROXIES` (daftar CIDR). Hanya baca
`CF-Connecting-IP`/`XFF` bila `RemoteAddr` ada di daftar; selain itu pakai
`RemoteAddr`. Satu fungsi, dipakai **kedua** listener (lihat §3.6).

---

### 3.4 SEDANG — POST parsial menghapus override

**Dampak:** klien mana pun yang mengirim subset field akan mengosongkan
`daily_tracks`/`daily_mb`/`slots` — `updatePatch` menyetel semua field numerik
tanpa syarat (`internal/console/handlers_admin.go:350-372`); field yang absen
di-parse sebagai `0` lalu `nullableInt(0)` → `NULL`.

**Reproduksi:**

```
sebelum: daily_tracks=25, slots=2, daily_mb=NULL
POST /admin/ubah { csrf, id, nama:"OnlyName" }      # hanya nama
sesudah: daily_tracks=NULL, slots=NULL, daily_mb=NULL
```

**Perbaikan:** bungkus tiap field dengan `r.PostForm.Has(...)` seperti yang sudah
dilakukan untuk `nama`, `status`, `unlimited`.

---

### 3.5 SEDANG — rate limit menghitung validasi yang gagal

**Dampak:** pengguna sah terkunci satu jam karena salah ketik.

**Root:** `internal/console/handlers_public.go:71` — `s.keys.Allow(...)` dipanggil
sebelum validasi `nama`/`password`.

**Reproduksi** (cap 5/jam):

```
5× POST / dengan password "pendek"  → 400 (tidak ada key terbit)
POST / dengan password benar        → 429, key TIDAK terbit
```

**Perbaikan:** pindahkan `Allow()` ke setelah validasi bentuk input, atau hitung
hanya percobaan yang benar-benar sampai ke `store.CreateKey`.

---

### 3.6 SEDANG — dua definisi "IP klien" yang berbeda antar listener

**Dampak:** key yang dibuat lewat portal tidak bisa dipakai kalau portal di
belakang reverse proxy tapi addon diakses langsung — `404` tanpa penjelasan.

- `internal/console/view.go:996` → `RemoteAddr` saja (IP proxy).
- `internal/addon/server.go:230` → `CF` → `XFF` → `RemoteAddr`.

`ip_hash` key portal diisi dari definisi konsol (`handlers_public.go:115-120`),
lalu diperiksa dengan definisi addon (`store.MatchesIP`).

**Reproduksi:**

```
portal lewat proxy (XFF diabaikan)      → key terikat ip_hash = IP proxy
addon diakses langsung                  → 200
addon lewat proxy dengan XFF=38.1.2.3   → 404
```

UI tidak pernah memberi tahu bahwa key terikat ke alamat pembuatnya — tidak ada
satu kata pun soal IP di `web/templates/portal.html` maupun
`partials/dialog_key_terbit.html`.

**Perbaikan:** satu `clientIP` bersama (§3.3) **dan** tampilkan keterangan
"key ini hanya sah dari jaringan tempat ia dibuat" di dialog Key Terbit, plus
tombol lepas ikatan di Edit (atau jangan ikat sama sekali untuk key portal).

---

### 3.7 RENDAH — path tak dikenal di konsol menjawab `405`, bukan `404`

`mux.Handle("POST /", …)` menangkap semua path untuk POST, sehingga
`ServeMux` menyimpulkan "path ada, method salah".

```
GET  /tidak-ada        → 405
HEAD /tidak-ada        → 405
GET  /favicon.ico      → 405
GET  /.well-known/x    → 405
POST /tidak-ada (csrf) → 400 "Formulir tidak dikenal."
```

**Perbaikan:** daftarkan `GET /{path...}` fallback yang merender 404, atau
ganti dispatcher `POST /` dengan route eksplisit (`/`, `/buat`, `/cek`, `/hapus`
sudah ada).

---

### 3.8 RENDAH — manifest di URL berisi rahasia dikirim dengan `public, max-age=600`

`internal/addon/manifest.go:15` → `Cache-Control: public, max-age=600`.
Path-nya memuat API key; cache bersama (proxy sekolah, CDN, warnet) bisa
menyimpannya. Sistem lama berperilaku sama, jadi ini warisan — tapi murah
diperbaiki: `private, max-age=600`.

---

### 3.9 RENDAH — `/api/status` publik tanpa pembatas

`internal/console/handlers_api.go` — endpoint menerima `?key=` tanpa auth dan
tanpa rate limit: 200 probe acak terukur **0.91 ms/request**, tidak ada `429`.
Key 34 karakter base32 (≈2^80) membuat brute-force tidak realistis, jadi ini
bukan lubang, hanya permukaan tambahan yang tidak perlu. Layak dibatasi
(10/menit/IP) atau dihapus kalau tidak dipakai klien.

---

## 4. Yang kurang

### 4.1 Tidak ada CI

Tidak ada `.github/`. Semua jaminan hijau hari ini bergantung pada disiplin
manual. Satu file 25 baris (`go vet`, `gofmt -l`, `go test -race`) menjaga 194
assertion dari regresi — ini item termurah di seluruh §4.

### 4.2 Tidak ada LICENSE

`packaging/PKGBUILD:20` menulis `license=('custom')` dengan TODO. Tidak ada
berkas lisensi di repo. Tiga font di `web/static/fonts/` berlisensi OFL dan
`LICENSE.md`-nya sudah ada — ironis kalau kode utamanya sendiri tanpa lisensi.

### 4.3 Versi bercabang empat

| Tempat | Nilai |
|---|---|
| `internal/console/server.go:26` (`Version`) | `1.0.0` |
| `internal/addon/manifest.go:12` | `2.0.0` |
| `packaging/PKGBUILD:15` | `0.1.0` |
| `docs/DEPLOY.md:84` (contoh healthz) | `0.1.0` |

Tidak ada injeksi `-ldflags -X`; versi dipatok di dua tempat kode. `Version`
adalah `const` sehingga tidak bisa di-override saat build. Akibatnya `healthz`
melaporkan `1.0.0` sementara paket Arch bernama `0.1.0`.

**Perbaikan:** `var Version = "dev"` + `-ldflags "-X …/console.Version=$(git describe)"`
di README, PKGBUILD, dan DEPLOY.

### 4.4 Dokumentasi basi di titik yang justru paling diklaim

| Klaim | Kenyataan |
|---|---|
| README §6 "105 test, ±50 detik" | **133 fungsi / 194 assertion**, ~46 s tanpa `-race` |
| README §6 "binary statis, ±15 MB" | **23 MB** (`23 340 667` byte) |
| README §9 butir 3 "QA visual admin belum dibandingkan" | `docs/AUDIT-ADMIN.md` sudah ada, lengkap dengan 6 screenshot |
| `docs/PARITY.md` baris 20 "admin tanpa JS: **belum**" | Sudah berfungsi — `<noscript>` berisi form Tambah penuh, `nojs_key_actions` tersedia, `partials/dialog/*` bisa diakses tanpa header HTMX |
| `docs/PARITY.md` butir 8.2 "kartu tindak lanjut `t_e529d8c9`" | Perbaikan sudah mendarat |

Ini penting karena README §9 adalah bagian yang dibaca orang sebelum
mengekspos portal ke internet — dan sekarang ia meremehkan kesiapan proyek
sekaligus menyebut backlog yang sudah selesai.

### 4.5 Tabel `events` menulis tanpa pembaca

10 tempat memanggil `LogEvent`; `store.RecentEvents` hanya dipakai test. Tidak
ada halaman admin yang menampilkannya, tidak ada retensi, tidak ada prune.
Konsekuensi: tumbuh selamanya (satu baris per create/revoke/restore/delete/
update/pengaturan), dan nilainya tidak pernah berguna. Pilih: tampilkan di
Ringkasan (50 baris terakhir), atau berhenti menulis.

### 4.6 Repo hygiene

- `design/__pycache__/build.cpython-314.pyc` dan `lib.cpython-314.pyc` **di-commit** (194 file terlacak).
- `design/preview/` 58 PNG, **24 MB** di dalam git; `.git` 20 MB.
- `.gitignore` tidak punya `__pycache__/`.

### 4.7 Tidak ada kompresi & tidak ada validasi cache

```
app.css       45 453 B → gzip  8 226 B
htmx.min.js   51 940 B → gzip 17 009 B
```

`handleStatic` (`internal/console/server.go:223`) hanya menyetel `Cache-Control`.
`Accept-Encoding: gzip` diabaikan (45 453 byte terkirim), `Last-Modified`/
`ETag` tidak dikirim, dan `If-Modified-Since` tetap `200` penuh. Satu middleware
gzip + `http.ServeContent` (yang memberi `Last-Modified`/`304` gratis) menutup
keduanya.

### 4.8 Timeout server tidak lengkap

`cmd/banksal/main.go:133` — hanya `ReadHeaderTimeout` (10 s) dan `IdleTimeout`.
`ReadTimeout` dan `MaxHeaderBytes` tidak diset. `WriteTimeout=0` **benar** untuk
`/media` (streaming panjang), tapi `ReadTimeout` untuk header+body request kecil
tetap layak dipasang, dan `MaxHeaderBytes` membatasi header raksasa.

---

## 5. Optimasi

Diurutkan berdasarkan rasio manfaat/usaha.

### 5.1 Satu kebijakan `clientIP`, bukan dua

Menutup §3.3 dan §3.6 sekaligus. `TRUSTED_PROXIES` (CIDR) → satu fungsi di
paket kecil bersama, dipakai konsol **dan** addon. Dua bug hilang, satu konsep
baru masuk.

### 5.2 Cache resolusi key — buang SQL dari jalur terpanas

`authorize()` memanggil `store.FindByKey` (sha256 + `SELECT`) **setiap request**,
termasuk setiap blok 256 KiB di `/media`. Dengan 3 stream paralel ≈ 4 query/detik
per track. `manifest` 0.89 ms/req hari ini; itu masih didominasi SQL.

`map[hash]*store.Key` dengan invalidasi saat admin mengubah/mencabut/menghapus
(atau TTL 5 detik) menghapus SQL dari hot path sepenuhnya.

### 5.3 `IPSalt` dan `Cached()` adalah jebakan per-request

- `internal/console/handlers_common.go:180` → `store.IPSalt(s.db)` = satu `SELECT` **setiap** request konsol.
- `internal/addon/healthz.go:88` → `s.cache.Cached()` = `os.ReadDir` penuh pada direktori cache **setiap** `healthz`.

Keduanya konstan selama proses hidup (salt) atau cukup di-cache beberapa detik
(`Cached`). Simpan di field `Server` saat konstruksi.

### 5.4 Seed per-IP berjalan sambil memegang lock shard

`internal/limits/limits.go:461-486` — `store.UsageIPToday` dipanggil **di dalam**
`sh.mu.Lock()`. Satu query SQL per IP per hari; dengan klien yang memutar XFF
(§3.3) ini menjadi jalur tulis DB tak terbatas dari sumber anonim. Perbaiki
§3.3 dulu, lalu pindahkan seed ke luar lock.

### 5.5 `hintFor` memindai linear 256 × 15 track

`internal/addon/search.go:218` — setiap `/stream` yang probe-nya belum siap
memindai seluruh cache pencarian. `searchPut` juga melakukan pemindaian penuh
untuk eviction (`evictSearchLocked`). Sebuah `map[trackID]format` (~20 baris)
membuat keduanya O(1).

### 5.6 Satu middleware gzip

~70% pengurangan pada dua aset yang benar-benar dikirim, dan CSP yang ada sudah
mengizinkannya. Tidak perlu menyentuh HTML yang sudah `no-store`.

### 5.7 API mati

`store.Created` (alias `Credential`), `addon.New`, `cache.New` — pembungkus yang
tidak dipanggil siapa pun di produksi. Hapus atau pakai.

### 5.8 Indeks yang belum ada

Skema punya `events_at(day)` dan `usage_ip_day(day, ip_hash)`, tapi
`SELECT SUM(tracks) FROM usage_ip WHERE day BETWEEN ? AND ?` (grafik 7 hari,
`store.usage.go:163`) tidak punya indeks yang menutup `day` saja — `usage_ip_day`
cukup karena `day` adalah kolom pertama. Tambah `CREATE INDEX usage_day ON usage(day)`
kalau `/api/status` per key mulai sering dipanggil.

---

## 6. Perbandingan dengan sistem lama

| | `BitChord-Addon-efzyn` (Node) | `banksal` (Go) |
|---|---|---|
| Ukuran runtime | 3 446 LOC `.mjs` + 272 LOC `run.sh` + 25 MB `node_modules` | 23 MB binary statis, **2 dependency langsung** |
| Proses | pm2 / ecosystem.config.cjs | systemd user unit, `Restart=always`, `TimeoutStopSec=20` |
| DB | berkas JSON (`KEYS_DB`) | SQLite WAL, migrasi `user_version` |
| Kuota | per key + `Set(trackId)` per IP | per IP + budget global + override per key |
| Auth admin | sha256, `sameSite=lax`, nonce 15 menit, tanpa cek `Origin` | argon2id, `SameSite=Strict`, CSRF sesi + anonim double-submit, `Origin` + `Sec-Fetch-Site` + `Host` |
| Key | dari env (`ADDON_KEYS`) | diterbitkan portal/admin, disimpan `sha256`, plaintext sekali |
| Test | 3 skrip smoke `.mjs` (~1 319 LOC) | **133 fungsi test**, 194 assertion, `-race` bersih |
| Hardening | — | `ProtectSystem=strict`, `ProtectHome=read-only`, `UMask=0077`, `RestrictAddressFamilies` |

Yang **sengaja tidak dibawa** dan konsekuensinya sudah didokumentasikan dengan
jujur di `docs/PARITY.md` §14: attestation per-request, `MEDIA_MODE=direct`,
`RATE_LIMIT_PER_MIN`, Turnstile, `max_active_keys`, input tanggal kedaluwarsa.
Itu keputusan produk yang benar — dan dokumennya berani menuliskan akibatnya,
bukan menyembunyikannya.

Satu regresi yang perlu disadari: sistem lama punya `RATE_LIMIT_PER_MIN` 120/menit
+ burst 40 di setiap route ber-key; sekarang tidak ada sama sekali, sehingga
`/search` dan `/manifest.json` bisa dipanggil sesering apa pun oleh pemegang key.
Untuk pemakaian pribadi ini wajar; untuk key yang dibagikan, ini titik lemah.

---

## 7. Daftar kerja yang diusulkan

| Prioritas | Item | Alasan |
|---|---|---|
| **P0** | Perbaiki §3.1 (satuan `daily_mb`) | merusak data, form tak terpakai |
| **P0** | Perbaiki §3.2 (`hari` = total vs sisa) | membuat key mati tanpa peringatan |
| **P0** | Test regresi: render template Edit → POST nilai yang dirender apa adanya → assert baris DB identik | satu test ini menangkap §3.1 **dan** §3.2; ini celah yang meloloskan keduanya melewati 194 assertion |
| **P1** | §3.3 `TRUSTED_PROXIES` + satu `clientIP` | menutup pemalsuan IP dan §3.6 |
| **P1** | §3.4 `PostForm.Has` per field | hentikan penghapusan override |
| **P1** | CI: `vet` + `gofmt` + `test -race` | menjaga semua di atas |
| **P2** | §3.5 pindahkan `Allow()` setelah validasi | UX + tidak ada lockout palsu |
| **P2** | Cache key & salt (§5.2, §5.3) | latency jalur terpanas |
| **P2** | Sinkronkan versi + `-ldflags -X` (§4.3) | empat angka berbeda hari ini |
| **P2** | Perbarui README §6/§9 dan PARITY baris 20 | dokumen keamanan tidak boleh basi |
| **P3** | gzip + `ServeContent` (§4.7) | 45 KB → 8 KB, 304 gratis |
| **P3** | Tampilkan atau hentikan `events` (§4.5) | tabel yang menulis tanpa pembaca |
| **P3** | `.gitignore __pycache__`, keluarkan PNG preview dari git (§4.6) | 24 MB di `.git` |
| **P3** | LICENSE (§4.2) | `license=('custom')` bukan lisensi |
| **P3** | Index `usage(day)` (§5.8) | grafik 7 hari |

---

## 8. Catatan metode

- Katalog palsu deterministik (`fake_upstream.py`, 127.0.0.1:18099): `/search`
  mengembalikan 4 track (1 `playable:false`), `/release/*` memberi judul album,
  `/track/*` menyajikan 8 MiB dengan header `fLaC` + `Range`/`206`/`416`, sehingga
  kuota, slot, signed URL, dan byte-level accounting bisa diuji tanpa jaringan.
- Semua instance uji memakai `BANKSAL_DB_PATH` dan `BANKSAL_CACHE_DIR` di
  `/home/<user>/.hermes/cache/scratch/bdtest/`, `BANKSAL_INSECURE=1`, port 1808x/1809x.
  `data/`, `.cache/`, `.env`, `.media-secret`, dan `bin/` repo **tidak disentuh**;
  `git status` bersih setelah audit.
- Untuk menguji perbedaan IP tanpa banyak antarmuka jaringan, header
  `X-Forwarded-For` dipakai — yang justru menjadi subjek temuan §3.3.
- Render UI: Chromium headless `--window-size=1440,1100` dan `390,900`,
  `--screenshot`, dilanjutkan pembacaan visual citra.
- Angka "key 20 hari lalu" dibuat dengan menyisipkan baris langsung ke SQLite
  (bukan lewat API), karena API memang tidak mengizinkan `created_at` di masa lalu.

---

## 9. Status tindak lanjut

Bagian ini **ditambahkan setelah perbaikan**; temuan di §1–§8 tidak diubah.
Verifikasi dijalankan ulang dari working tree yang sama (tanpa commit) pada
instance hidup: `BANKSAL_PORTAL_ADDR=127.0.0.1:18080`, `BANKSAL_ADDON_ADDR=127.0.0.1:18081`,
DB/cache di `~/.hermes/profiles/sentry/cache/scratch/reauth-*/`, katalog palsu
deterministik di `127.0.0.1:18099`, `DAILY_TRACKS_PER_IP=2`, `TRUSTED_PROXIES`
kosong kecuali disebut lain. Binary dibangun dengan
`-X ...console.Version=1.0.0-reaudit`.

### 9.1 Tabel status

| § | Temuan | Status | Bukti (output baru) |
|---|---|---|---|
| 3.1 | `daily_mb` dirender MB di field GB lalu dikali 1024 lagi | **tertutup** | `daily_gb=1.5` → `daily_mb=1536`; GET Edit → `value='1.5'`; POST balik nilai render → `daily_mb=1536` (tidak berlipat). Template memakai `DailyGB` (`admin_key_edit.html:80`, `dialog_edit.html:67`) |
| 3.2 | `hari` diisi sisa, disimpan sebagai total | **tertutup** | baris 20 hari lalu/30 hari: Edit → `value='30'`; POST `hari=30` → `expires_at` tetap `1797680440`, selisih 30,0 hari. Template memakai `DaysTotal` |
| 3.3 | `X-Forwarded-For[0]` dipercaya tanpa syarat | **tertutup** | `TRUSTED_PROXIES` kosong + XFF palsu per track 198.51.100.61/.62/.63 → `200, 200, 403 daily-tracks`. Dengan `TRUSTED_PROXIES=127.0.0.1/32`: XFF `.60` → `200, 200, 403`, XFF `.61` → `200`; `healthz daily.addresses=2`. `TestClientIPTrustedProxyPolicy` + `TestClientIP` (9 subtest) lulus |
| 3.4 | POST parsial menghapus override | **tertutup** | sebelum `daily_tracks=25 slots=2 daily_mb=NULL`; POST `{csrf,id,nama}` → sesudah `daily_tracks=25 slots=2 daily_mb=NULL`; `updatePatch` memakai `r.PostForm.Has(...)` per field |
| 3.5 | rate limit menghitung validasi gagal | **tertutup** | 5× POST `/` password `pendek` → `400` (tidak ada key); POST valid ke-6 → `200`, key terbit. `Allow()` dipindah setelah validasi bentuk |
| 3.6 | dua definisi IP klien / key portal terikat IP | **tertutup** | Satu `httpx.ClientIP` dipakai konsol+addon; key portal baru: `ip_hash=None` di DB; `TestKeyIPBindingOnlyWhenSet` lulus. Perilaku didokumentasikan di `docs/PARITY.md` §8.3/§8.3.1 |
| 3.7 | path tak dikenal menjawab 405 | **tertutup** | `GET /tidak-ada` → `404`; `/favicon.ico` → `404`; `/.well-known/x` → `404` |
| 3.8 | manifest rahasia `public, max-age=600` | **tertutup** | `GET /{key}/manifest.json` → `Cache-Control: private, max-age=600` |
| 3.9 | `/api/status` publik tanpa pembatas | **tertutup** | probe 1–10 → `200`; probe ke-11 → `429`, `Retry-After: 60`, body `{"valid":false,"status":"rate-limit"}` (10/menit/IP) |
| 4.1 | tidak ada CI | **tertutup** | `.github/workflows/ci.yml` ada: `go vet`, `gofmt` gagal-bila-output, `CGO_ENABLED=0 go build`, `go test -race`. Perintah yang sama dijalankan lokal dan hijau; **CI GitHub tidak diklaim hijau** (belum dieksekusi di runner) |
| 4.2 | tidak ada LICENSE | **sengaja tidak** | Pemilik repo belum menetapkan lisensi; menulis SPDX id tanpa keputusan pemilik bukan perbaikan. README §13 dan `packaging/PKGBUILD` (`license=('custom')`) sekarang menyatakan status ini terang-terangan |
| 4.3 | versi bercabang empat | **tertutup** | `console.Version` jadi `var Version = "dev"`; `-X` di PKGBUILD/`run.sh`/DEPLOY; live `healthz` dan `manifest.json` sama-sama `1.0.0-reaudit` |
| 4.4 | dokumentasi basi | **tertutup** | README §6 → `154 fungsi test`, `15 696 032 byte`; §9 butir 3 → QA visual sudah; PARITY #20 → admin tanpa JS `sama`; catatan `t_e529d8c9` historis |
| 4.5 | `events` menulis tanpa pembaca | **tertutup** | Ringkasan memuat kartu "Aktivitas terakhir" (50 baris; `eventsLimit=50`); DB uji punya 7 event (`create`, `update`); `PruneEvents` >90 hari saat boot + `TestPruneEvents` |
| 4.6 | repo hygiene (`__pycache__`, PNG preview 24 MB) | **tertutup sebagian** | `__pycache__/` + `*.pyc` masuk `.gitignore`, `git ls-files \| grep __pycache__` kosong (2 file di-`git rm --cached`). PNG `design/preview/` (59 berkas, 24 MB) **sengaja tidak** dikeluarkan dari git: kartu ini melarang menyentuh `design/` dan aset itu masih dipakai sebagai rujukan visual |
| 4.7 | tanpa kompresi & tanpa validasi cache | **tertutup** | `app.css`: identity 45 453 B vs gzip 8 090 B (−82,2%), `Content-Encoding: gzip`; `htmx.min.js` −67,2%; `If-None-Match` → `304`, 0 byte body. `TestStaticGzipAndConditional` lulus |
| 4.8 | timeout server tidak lengkap | **tertutup** | `newServer` memasang `ReadHeaderTimeout=10s`, `ReadTimeout=15s`, `MaxHeaderBytes=1<<20` (1 MiB), `WriteTimeout=0`, `IdleTimeout=120s`; `TestNewServerTimeouts` lulus |
| 5.1 | satu kebijakan `clientIP` | **tertutup** | `internal/httpx/clientip.go` dipakai kedua listener (bukti yang sama dengan §3.3/§3.6) |
| 5.2 | cache resolusi key | **tertutup** | `BenchmarkResolveKeySQL` 92 911 ns/op vs `BenchmarkResolveKeyCached` 1 619 ns/op (≈57×); `TestKeyCacheServesFromMemory`, `TestKeyCacheInvalidatedOnRevoke`, `TestKeyCacheNegativeEntry` lulus |
| 5.3 | `IPSalt`/`Cached()` per request | **tertutup** | salt dibaca saat konstruksi; `cachedTracks()` di-cache `cachedTTL=2s`; test §5.2/`TestIPSaltAndHashIP` lulus |
| 5.4 | seed per-IP di dalam lock shard | **tertutup** | seed `usage_ip`/`usage` di luar `sh.mu` (double-checked); `TestConcurrentMixedPaths` + `TestRestartSeedsFromDB` lulus; seluruh `go test -race ./...` hijau |
| 5.5 | `hintFor` memindai linear | **tertutup** | `map[trackID]format` ber-refcount; `TestHintForUsesIndex` lulus |
| 5.6 | satu middleware gzip | **tertutup** | lihat §4.7 (hanya `/static/*`; HTML `no-store` tidak digzip) |
| 5.7 | API mati | **tertutup sebagian** | `store.Created` dan `addon.New` dihapus; `cache.New` **sengaja dipertahankan** karena dipakai test paket `cache` (bukan jalur produksi) |
| 5.8 | indeks `usage(day)` | **tertutup** | migrasi `user_version=2` membuat `CREATE INDEX usage_day ON usage(day)`; `TestMigrateV1ToV2UsageDay` lulus dan `EXPLAIN QUERY PLAN` memakai `usage_day`; live `PRAGMA user_version=2` |
| §6 | `RATE_LIMIT_PER_MIN` (120/menit + burst 40) tidak dibawa | **sengaja tidak** | Keputusan produk yang sudah didokumentasikan di `docs/PARITY.md` §14/§9; dampaknya ditulis jujur di §6 (key yang dibagikan bisa memanggil `/search` & `/manifest.json` sesering apa pun). Tidak ditambahkan di kartu ini karena mengubah perilaku produk |

### 9.2 Suite penuh (dijalankan ulang)

```
CGO_ENABLED=0 go build ./...   → OK
go vet ./...                   → OK
gofmt -l .                     → kosong (exit 0)

go test ./... -count=1         → 10/10 paket ok, 44 s
go test -race ./... -count=1   → 10/10 paket ok, 99 s
```

Jumlah fungsi test: **154** (`grep -rhoE '^func Test' --include='*_test.go'`).
Paket: `cmd/banksal`, `internal/addon`, `addon/cache`, `auth`, `config`,
`console`, `httpx`, `limits`, `store`, `upstream` — semuanya `ok`.

### 9.3 `run.sh` (siklus hidup)

Dijalankan dengan `HOME` palsu (semua berkas di bawah scratch, bukan home asli)
dan env uji `BANKSAL_PORTAL_ADDR=127.0.0.1:18090`:

```
./run.sh --foreground   → biner dibangun & dipasang, healthz=200
                        → run.pid=2790749 child.pid=2795626
kill -9 2795626         → child baru 2795732 dalam 3 s, healthz=200
                        → PID lama sudah mati
./run.sh stop           → "banksal berhenti", runner mati, port 18090/18091 bebas
```

### 9.4 Yang masih terbuka / sengaja tidak

- **LICENSE (§4.2)** — sengaja tidak; menunggu keputusan pemilik.
- **PNG `design/preview/` di git (§4.6)** — sengaja tidak; batas kartu melarang
  menyentuh `design/`, dan aset itu masih dipakai sebagai rujukan visual.
- **`RATE_LIMIT_PER_MIN` (§6)** — sengaja tidak dibawa; keputusan produk lama,
  konsekuensinya sudah dinyatakan di §6 dan `docs/PARITY.md` §14.
- **CI GitHub belum dieksekusi** — file dan perintahnya ada serta hijau lokal,
  tetapi kartu ini tidak mengklaim status runner yang belum pernah jalan.
- **`cache.New`** — sengaja dipertahankan karena dipakai test paket `cache`.

Tidak ada regresi baru yang ditemukan: seluruh reproduksi audit berperilaku
sesuai harapan dan suite penuh (termasuk `-race`) tetap hijau.
