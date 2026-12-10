# Paritas: BitChord-Addon-efzyn (Node) → banksal (Go)

Dokumen ini adalah bukti Fase 6 (tiket `t_16efc34c`). Isinya **hanya** yang
sudah dijalankan dan keluarannya ditempel di sini. Yang belum bisa dibuktikan
ditulis `belum`, bukan "sama".

Lingkungan uji:

- `go version go1.27.4 linux/amd64`, `CGO_ENABLED=0`, binary `bin/banksal`
- `node v22.23.5` untuk sistem lama (port terpisah, `KEYS_DB`/`CACHE_DIR` di
  `/tmp`, `MEDIA_SECRET` dari env — `data/`, `.env`, dan `.cache` repo lama tidak
  disentuh)
- Katalog palsu deterministik (`fake_upstream.py`, 127.0.0.1:18099) untuk uji
  kuota/stream/eviction; katalog **asli** `tracks.monochrome.st` untuk smoke
  `/search` dan manifest
- Tanggal uji 2026-12-09 (WIB), DB sementara per instance
- Transkrip mentah: `/home/efzyn/.hermes/profiles/sentry/cache/scratch/fase6/`
  (`quota-e2e.log`, `stream-e2e.log`, `stream-live.log`, `eviction-e2e.log`,
  `smoke-port.log`, `lifecycle.log`, `bukti-tambahan.log`)

Status: **sama** = perilaku & bentuk respons setara · **sengaja beda** = berbeda
karena `docs/ARCHITECTURE.md` memang memutuskan begitu (disebut §-nya) ·
**belum** = tidak/belum terbukti.

> **Catatan rename (2026-12-10).** Proyek ini bernama **banksal**; sebelumnya
> addon Go ini memakai nama lama yang sekarang hanya muncul di `CHANGELOG.md`,
> dan sebelum itu `BitChord-Addon-«redacted:secret-source»` versi Node. Nama di
> tabel paritas di bawah dibiarkan apa adanya sebagai catatan sejarah: kolom
> "sistem lama" memang menyebut nama lama, dan menggantinya akan membuat
> paritas tidak lagi bisa dibaca sebagai perbandingan. Yang berubah hanya nama
> hal-hal yang dilihat pengguna: module Go, biner, unit systemd, path data,
> `manifestID`, `manifestName`. Prefix key `bd_live_` **tetap** (lihat
> `CHANGELOG.md`).
>
> Arah produk setelah rename: banksal menjadi **bank musik pribadi** — FLAC/ALAC
> milik operator di Cloudflare R2, pencarian SQLite FTS5, `/stream` menjawab
> presigned URL. Arsitektur tujuan itu didokumentasikan di
> `docs/ARCHITECTURE.md`; tabel di bawah tetap mendokumentasikan mode
> `LIBRARY_MODE=upstream` yang masih didukung.
>
> **Portal publik dihapus (Fase 3).** Baris yang menyebut `POST /`, `/buat`,
> `/cek`, atau `/hapus` di bawah adalah catatan sejarah paritas, bukan perilaku
> yang masih ada: rute itu sudah tidak terdaftar di mux (`POST /buat` → 404).
> Alasannya bank privat: key hanya diterbitkan untuk akun yang dibuat owner di
> `/admin/pengguna`, dan member mengelola key-nya sendiri di `/saya`. Aturan
> CSRF anonim yang tersisa hanya dipakai form `/masuk`.

---

## 1. Tabel paritas

| # | Perilaku | Sistem lama (`BitChord-Addon-efzyn`) | banksal | Status | Bukti |
|---|---|---|---|---|---|
| 1 | Model key: tiket akses, hash, hint, tampil sekali | 32 char dari `23456789ABCDEFGHJKMNPQRSTUVWXYZ`, `hint` = 4 depan + `…` + 4 belakang, token manajemen 32 char terpisah, plaintext hanya sekali | `bd_live_` + 26 char base32 huruf kecil (34 total), disimpan `sha256` hex + `hint` 6 char setelah prefix (tampil `bd_live_xxxxxx…`), Password Key argon2id, plaintext sekali (200 tanpa redirect) | sengaja beda (§2, §15.1) | §5 di bawah: `hash_len=64`, `hint` 6 char, `pw_prefix=$argon2id$`, key muncul di HTML `POST /buat` |
| 2 | Masa berlaku 30 hari dipaksa, tanpa input tanggal | `key_ttl_days` default 30, portal tidak punya input tanggal; **tapi** `ADDON_KEYS` menerima `key@YYYY-MM-DD`, admin mengisi `ttl_days` bebas, dan `unlimited` = `expires_at 0` (tidak pernah kedaluwarsa) | `expires_at = created_at + durasi_maksimal_key`, tidak ada input tanggal dari klien mana pun, admin hanya boleh memperpendek (1..30, dari `created_at`), `unlimited` **tidak** mengubah kedaluwarsa | sengaja beda (§2, §14) | `/api/status` → `days_left: 30`; DB `(expires_at-created_at)/86400 = 30`; form portal hanya `nama`+`password`; `store.CreateKey` menolak `days > durasi_maksimal_key` |
| 3 | Password Key portal vs key admin tanpa password | Kredensial cabut = **token manajemen acak** yang diberikan saat key dibuat (bukan password pilihan); key admin juga tanpa password | Password Key dipilih pembuat (min 8, argon2id) dan wajib untuk mencabut lewat portal; key buatan admin `password_hash` NULL, dicabut dari tabel | sengaja beda (§2) | DB: key portal `pw_prefix=$argon2id$`, key admin (`note=Operator`) `pw_prefix` kosong; `lifecycle.log` |
| 4 | Cabut (soft, bisa dipulihkan) vs hapus permanen | Portal `/hapus` = **hapus permanen** (`deleteKey`, baris + usage); admin punya `revoke`/`restore`/`delete` | Cabut portal = **soft** (`revoked_at`), bisa dipulihkan admin; hapus permanen hanya admin dan ikut menghapus `usage` | sengaja beda (§2) | `lifecycle.log`: cabut → manifest 404, `revoked_at` terisi; pulihkan → manifest 200, `revoked_at` NULL; hapus → `key=0 usage=0` |
| 5 | Per-IP 120 track distinct/hari, replay gratis, track tidak ada tidak dihitung | `DAILY_TRACKS_PER_IP=120`, `Set(trackId)` per IP, booking hanya saat track playable (404 tidak memakan kuota) | `settings.kuota_per_ip` (seed 120), `map[trackID]` per `ip_hash`, `Book()` hanya dipanggil tepat sebelum 200 | sama | §3: cap 2 → track ke-3 `403 daily-tracks`; replay 200; `TestStreamUnknownTrack` (track 404 tidak menambah `CachedTracks`); `internal/limits` test |
| 6 | Budget 20 GB/hari dari byte terkirim, unlimited tidak menambah | `DAILY_BUDGET_GB=20`, byte **benar-benar dikirim** (`spendBytes`), key `@unlimited` dilewati; counter memori, restart memaafkan hari | `settings.budget_harian` × 1024³, byte yang ditulis ke klien, key `unlimited` tidak menambah usage/usage_ip/budget global; **saat boot di-seed dari DB** sehingga restart tidak mengembalikan kuota | sengaja beda (§7.6: semantik restart) + sama (semantik byte) | §3: 70 × 16 MiB = 1 174 405 120 byte → `/api/status budget_used` sama; `/stream` berikutnya `403 daily-budget`; read unlimited 16 MiB → `budget_used` tidak berubah |
| 7 | 403 `daily-tracks`/`daily-budget` + `Retry-After` (bukan 429), reset 00:00 WIB | Status 403 + header `retry-after`, tetapi body **JSON** `{error, message, retryAfter}` (dan alasan per key `key-daily-tracks`/`key-daily-bytes`) | 403 + `Retry-After: <detik ke 00:00 WIB>` + `Cache-Control: no-store`, body **teks polos persis** `daily-tracks` / `daily-budget`; tidak ada varian per-key | sengaja beda (§6.4, §15.3) | §3: `HTTP/1.1 403`, `Content-Type: text/plain`, `Retry-After: 44019`, body 12 byte `daily-tracks`; `TestRolloverAtWIBMidnight` |
| 8 | Slot stream 3/IP, range untuk track sama gratis | Env key: `MEDIA_CONCURRENCY=3` per IP **plus** `RANGES_PER_TRACK=8` per track; key DB punya `slots`; slot hanya diambil di `/media` | `settings.stream_bersamaan` (seed 3) per `ip_hash` dengan refcount (tanpa batas range per track), override `slots` per key; slot diambil di `/media` **dan** `/stream` | sengaja beda (§7.4; `RANGES_PER_TRACK` tidak diport; titik penolakan pindah ke `/stream`) | §4: selagi track A dibaca, track B → `429 rate-limit` + `Retry-After: 5`; range track A saat slot penuh → 206; `TestMediaSameTrackRangeFreeUnderSlotCap`, `TestMediaSlotFullIs429` |
| 9 | 5 key/jam/IP; login 5 gagal → jeda 15 menit | Buat key: 6 per 3 menit **plus** nonce sekali pakai, Turnstile, `signup_per_ip_per_day=1`, `max_active_keys=25`; login: 6 per 4 menit, tanpa jeda | Buat key: sliding window `buat_key_per_jam` (seed 5) per IP; login: 5 kegagalan beruntun → jeda 15 menit per IP, pesan memuat sisa percobaan | sengaja beda (§7.5, §14) | §3: create ke-3 dengan cap 2 → `429` + copy "Batas 2 key per jam tercapai"; §5: 401 "Sisa 4..1 percobaan" lalu `429` "Batas 5 percobaan tercapai. Coba lagi dalam 15 menit" |
| 10 | Endpoint addon (manifest/healthz/search/stream/media), 404 selain itu | `/<key>/manifest.json` (+ `/manifest.json` di mode terbuka), `/health` & `/healthz`, `/search`, `/stream/:id`, `/media/:id` (GET/HEAD; method lain 405) | `/<key>/manifest.json`, `/<key>/healthz`, `/<key>/search`, `/<key>/stream/<id>`, `/<key>/media/<id>` (GET/HEAD), selain pola itu `404 {"error":"not found"}` untuk **semua** method | sama (bentuk) / sengaja beda (detail: tanpa mode terbuka, tanpa 405) | §6 smoke port: manifest & `/search` sama bentuk; key/path tak dikenal `404 {"error":"not found"}` di kedua sistem; `TestNotFoundForUnknownPath` (POST → 404) |
| 11 | Signed URL HMAC path+exp, TTL 6 jam | `HMAC(id + "." + exp)`, base64url, `STREAM_TTL_SECONDS=21600` | `HMAC(EscapedPath() + "." + exp)` di mana path = `/<key>/media/<id>`, base64url tanpa padding, TTL `STREAM_TTL_SECONDS=21600` | sengaja beda (bahan HMAC §8.4) / sama (TTL) | §4a: `exp - now = 21600` detik, `HMAC(path+"."+exp) cocok = True`; `TestMediaSignature` |
| 12 | Cache blok: sparse + bitmap, 6 koneksi, blok pertama 64 KiB, window 45 s/48 MB, idle 20 s, prune 60 s/2048 MB tanpa evict pembaca, stall 15 s resume | `.cache/<id>.audio` sparse + `<id>.blocks.json` (`total/firstKB/blockKB/done`), `DOWNLOAD_CONNECTIONS=6`, `DOWNLOAD_FIRST_KB=64`, `DOWNLOAD_BLOCK_KB=256`, `DOWNLOAD_AHEAD_SECONDS=45`/`_MAX_MB=48`, `DOWNLOAD_IDLE_MS=20000`, `UPSTREAM_STALL_MS=15000` (timer reset per chunk), maks 4 percobaan, resume dari `have`, `CACHE_MAX_MB=2048`, `CACHE_PRUNE_MS=60000` | Sama: layout `<id>.audio` sparse + `<id>.blocks.json` (`total/firstKB/blockKB/done`), default env di ARCHITECTURE §4 identik (6 koneksi, 64 KiB, 256 KiB, 45 s/48 MB, idle 20 s, stall 15 s, maks 4 percobaan, backoff 300 ms × attempt, prune LRU 60 s/2048 MB, job dengan pembaca aktif tidak pernah dibuang) | sama | §4b: `blocks.json` = `{"total":4194304,"firstKB":64,"blockKB":256,"done":[0..16]}`; `ls -ls` → 16 MiB logis / 8 MiB dialokasikan (sparse); `eviction-e2e.log`: cap 1 MB → track idle dihapus pada prune pertama, track yang sedang dibaca tetap ada, pembaca selesai utuh 4 194 304 byte; test `cache` (bitmap, resume, idle, prune) |
| 13 | mime/codec dari 1 KiB pertama | Probe membaca byte awal track (`parseStreamInfo` FLAC) + `magicMime` dari byte awal; `/stream` menunggu probe ≤2500 ms lalu memakai hint | `Probe()` membaca 64 byte pertama (STREAMINFO FLAC) → `sampleRate/bitDepth/channels/bitrate`; `Content-Type` dari 8 byte pertama; `/stream` menunggu ≤2500 ms lalu hint dari cache pencarian | sama | §3/§4: `/stream` → `codec=flac container=flac mimeType=audio/flac sampleRate=96000 bitDepth=24 bitrate=4608000`; `/media` `Content-Type: audio/flac`; `TestProbeReadsFlacStreamInfo`, `TestStreamUsesHintWhenProbeSlow`; **live belum** (lihat §4c, §9) |
| 14 | Manifest `bitchordAuth` hanya mode `enforce` | `...(AUTH_MODE === 'enforce' ? { bitchordAuth: true } : {})` | `BitchordAuth: authMode == "enforce"` (`omitempty`) | sama | §6 smoke port: manifest mode `log` tanpa `bitchordAuth` di kedua sistem; `TestManifestAuthModes` (off/log tanpa flag, enforce `true`) |
| 15 | Sesi admin 12 jam, cookie HttpOnly/SameSite=Strict/Secure, CSRF + Origin | Sesi `bl_admin` 12 jam: `httpOnly`, `sameSite=lax`, `secure` kecuali `COOKIE_SECURE=0`; CSRF = **nonce sekali pakai** 15 menit; tidak ada cek `Origin`/`Sec-Fetch-Site`; password dibandingkan `sha256` | Sesi `bd_session` 12 jam: `HttpOnly`, `SameSite=Strict`, `Secure` kecuali `BANKSAL_INSECURE=1`, `Path=/`, `Max-Age=43200`; CSRF token 32 byte per sesi + `Origin`==`Host` + `Sec-Fetch-Site ∈ {same-origin,none,''}`; password argon2id. Form **publik** (portal, cabut, `/masuk`) memakai token CSRF anonim double-submit: cookie `bd_csrf` 32 byte base64url, `SameSite=Strict`, `Path=/`, `Secure` kecuali `BANKSAL_INSECURE=1`, `Max-Age=7200`, dirender server ke `<input name="csrf">` (jalan tanpa JS) dan dibandingkan `subtle.ConstantTimeCompare`; `Host` wajib cocok `BANKSAL_PUBLIC_BASE_URL` bila diisi (anti DNS rebinding) | sengaja beda (§9) | §5: `Set-Cookie` sesi → `Path=/`, `Max-Age=43200`, `HttpOnly`, `SameSite=Strict` (tanpa `Secure` karena `BANKSAL_INSECURE=1`); `Set-Cookie` anonim → `Path=/`, `Max-Age=7200`, `SameSite=Strict`; `POST / csrf=` kosong → `403` + `keys` tetap 0; GET `/` → token HTML == cookie; `POST /masuk` tanpa token → 403, dengan token → 303 `/admin`; `internal/auth` test CSRF/Origin (`TestAnonymousCSRFSetsCookie`, `TestCheckAnonymousCSRF`, `TestHostMatchesBaseURL`), `internal/console` (`TestPublicPOSTRequiresAnonCSRF`, `TestPublicFormSetsAnonCSRFCookie`, `TestPortalFormTanpaJavaScript`, `TestLoginPOSTRequiresAnonCSRF`, `TestPublicPOSTRejectsForeignHost`) |
| 16 | `/api/status` (JSON) | tidak ada; status hanya halaman HTML `/?k=` | `GET /api/status?key=` JSON §6.3 tanpa password | sengaja beda (endpoint baru, §6.3) | §3: `tracks_today:2 tracks_cap:2 budget_used:1174405120 budget_cap:1073741824`; key asing → `{"valid":false,"status":"tidak-valid"}` |
| 17 | `/healthz` addon | flat `usedBytes/usedGb/budgetGb`, `keyDaily.usedMb/capMb` | `daily.used_bytes/budget_bytes/tracks_per_ip/addresses`, `keyDaily.used_bytes/cap_bytes/tracks/tracks_cap/slots` (§6.3) | sengaja beda (bentuk field §6.3) | §5 `healthz` JSON |
| 18 | Manifest: id stabil | `id: st.efzyn.monochrome`, `name: BitChord Desktop Addon (Monochrome)`, `version: 1.0.1` | `id` sama, `name: BANKSAL — Bank Musik`, `version` = `console.Version` (default build lokal `dev`; rilis menyuntik `pkgver` lewat `-ldflags`), `resources`/`settings`/`allowDownloads`/`checkValidLossless` identik | sengaja beda (§15.4, §4.3 audit) | §6 smoke port `diff` manifest: hanya `name` + `version`; `TestManifestVersionFromDeps` |
| 19 | `/search` mapping | buang `playable === false`, maks 15, ambil judul album ≤8 release paralel 4, `duration` = `ms/1000` (float, mis. `238.64`), `format` default `flac`, `audioQuality` LOSSLESS kecuali mp4 | sama, tetapi `duration` **integer detik** (`math.Round(ms/1000)` → `239`), cache 10 menit case-insensitive, `X-Cache: HIT/MISS` | sengaja beda (pembulatan; §8.2 "detik") + sama (sisanya) | §6: bentuk `search` live identik kunci-per-kunci; nilai `duration` 238.64 vs 239; 7 track di kedua sistem |
| 20 | Admin CRUD tanpa JavaScript | portal lama: form POST biasa di setiap halaman | portal/cek/cabut **dan** admin berfungsi tanpa JS: `partials/keys_panel.html` merender `<noscript>{{template "nojs_key_actions" .}}</noscript>`, `admin_key_edit.html` memuat `<noscript>` form status, dan `partials/fallback.html` menyediakan 5 `<form>` POST biasa untuk Tambah/Edit/Hapus/Cabut | sama (§10) | `grep -c "<form" web/templates/partials/fallback.html` → 5; `grep nojs_key_actions` → `keys_panel.html:87`; `TestPortalFormTanpaJavaScript`, `TestAdminKeyNoJSFallback` |
| 21 | Verifikasi attestation BitChord per request | `bitchord-addon-auth.mjs`, mode `off|log|enforce` memverifikasi header attestation tiap request `/search` & `/stream` | **tidak diport**: mode hanya mengatur flag manifest + dicatat di log/healthz | sengaja beda (§8.1, §14) | `TestManifestAuthModes`; grep `BitchordAuthMode` hanya di manifest/healthz; konsekuensi §7 |
| 22 | `MEDIA_MODE=direct` | memungkinkan `/stream` mengembalikan URL upstream apa adanya (permanen, tanpa tanda tangan) | dihapus: selalu proxy bertanda tangan | sengaja beda (§14) | `/stream` selalu `url` ke `/<key>/media/<id>?exp=…&sig=…` (§3, §5) |
| 23 | `ADDON_KEYS`/`ADDON_PATH` | key dari env, otoritatif, mendukung `@YYYY-MM-DD`/`@unlimited` | hanya tabel `keys` (portal/admin) | sengaja beda (§14) | grep `ADDON_KEYS`/`ADDON_PATH` di `internal/`,`cmd/` → tidak ada |
| 24 | `RATE_LIMIT_PER_MIN`/burst per IP | token bucket 120/menit + burst 40 di **setiap** route ber-key | tidak ada; yang ada hanya slot stream, buat key, login | sengaja beda (§7.5, §14) | grep → tidak ada; `internal/auth/ratelimit.go` |
| 25 | `max_active_keys`, `signup_per_ip_per_day`, Turnstile | 25 key aktif, 1 key/hari/IP, Turnstile di form buat | diganti 5 key/jam/IP | sengaja beda (§14) | §3: create ke-3 ditolak 429; grep → tidak ada |

---

## 2. Uji otomatis (wajib)

```
$ cd /home/efzyn/Project/banksal
$ CGO_ENABLED=0 go build -o bin/banksal ./cmd/banksal
BUILD_OK
$ go vet ./...
VET_CLEAN
$ go test -race ./... -count=1
ok  	github.com/efzynx/banksal/internal/addon	9.852s
ok  	github.com/efzynx/banksal/internal/addon/cache	2.901s
ok  	github.com/efzynx/banksal/internal/auth	18.076s
ok  	github.com/efzynx/banksal/internal/console	35.941s
ok  	github.com/efzynx/banksal/internal/limits	4.322s
ok  	github.com/efzynx/banksal/internal/store	14.677s
ok  	github.com/efzynx/banksal/internal/upstream	1.778s
$ gofmt -l .
(kosong)
```

Test regresi yang ditambahkan Fase 6 (celah acceptance yang belum tertutup):

- `TestMediaSameTrackRangeFreeUnderSlotCap` — §7.4: dengan `stream_bersamaan=1`
  dan satu response track masih berjalan, range request untuk **track yang sama**
  tetap 206 (seek pemutar tidak boleh ditolak 429).
- `TestMediaUnknownTrack404` — jalur `/media` untuk track yang tidak ada di
  katalog menjawab 404 `{"error":"unknown track"}`, bukan 503.

---

## 3. Uji kuota end-to-end (lewat HTTP, DB sementara)

Instance: `BANKSAL_PORTAL_ADDR=127.0.0.1:18081`, `BANKSAL_ADDON_ADDR=127.0.0.1:18082`,
`BANKSAL_DB_PATH=<tmp>/data/banksal.db`, `BANKSAL_CACHE_DIR=<tmp>/cache`,
`BANKSAL_INSECURE=1`, `BITCHORD_AUTH_MODE=log`, `CATALOG_BASE=STREAM_BASE=http://127.0.0.1:18099`,
`DAILY_TRACKS_PER_IP=2`, `DAILY_BUDGET_GB=1`, `MEDIA_CONCURRENCY=1`,
`KEY_CREATE_PER_HOUR=2`, `STREAM_TTL_SECONDS=21600`, `CACHE_MAX_MB=128`.

> Catatan metode: `ip_hash` key portal diikat ke IP **socket** pembuatnya
> (`RemoteAddr`), jadi "IP lain" disimulasikan dengan `curl --interface 127.0.0.x`
> — bukan `X-Forwarded-For`, yang memang hanya dipercaya listener addon (§6.2).

**1) Buat key portal (password ≥ 8) → key dari HTML**

```
$ curl -si -X POST http://127.0.0.1:18081/buat \
    --data-urlencode 'nama=Uji Kuota' --data-urlencode 'password=rahasia123'
HTTP/1.1 200 OK
Content-Type: text/html; charset=utf-8
...
$ grep -o 'bd_live_[a-z2-7]\{26\}' k1.html | head -1
bd_live_xxxxxxxxxxxxxxxxxxxxxxxxxx
```

> Nilai key di transkrip paritas ini diredaksi. Instance ujinya memakai DB
> sementara yang sudah dihapus, jadi key tersebut tidak berlaku; panjang dan
> bentuknya (``bd_live_`` + 26 karakter base32) tetap seperti aslinya.

Key kedua dari IP lain (`--interface 127.0.0.2`) → `200`, key
`bd_live_xxxxxxxxxxxxxxxxxxxxxxxxxx`. Key ketiga dari 127.0.0.1:

```
$ curl -si -X POST http://127.0.0.1:18081/buat --data-urlencode 'nama=Uji Keempat' ...
HTTP/1.1 429 Too Many Requests
...
Batas 2 key per jam tercapai. Coba lagi dalam 60 menit.
```

**2) `/stream` track 1 → 200, track 1 lagi → 200 (replay gratis)**

```
$ curl -si http://127.0.0.1:18082/<k1>/stream/tr-01
HTTP/1.1 200 OK
Cache-Control: no-store
Content-Type: application/json; charset=utf-8
{"url":"http://127.0.0.1:18082/<k1>/media/tr-01?exp=1796813179&sig=7jrv…","format":"flac",
 "quality":"LOSSLESS","codec":"flac","container":"flac","mimeType":"audio/flac",
 "manifest":"none","encrypted":false,"sampleRate":96000,"bitDepth":24,"bitrate":4608000,"channels":2}

$ curl -si http://127.0.0.1:18082/<k1>/stream/tr-01     # replay
HTTP/1.1 200 OK        (JSON identik, URL sama)
```

**3) Track 2 → 200, track 3 → 403 body persis `daily-tracks` + `Retry-After`**

```
$ curl -si http://127.0.0.1:18082/<k1>/stream/tr-02
HTTP/1.1 200 OK

$ curl -si http://127.0.0.1:18082/<k1>/stream/tr-03
HTTP/1.1 403 Forbidden
Cache-Control: no-store
Content-Type: text/plain; charset=utf-8
Retry-After: 44019
Content-Length: 12

daily-tracks
```

**4) Budget: baca media sampai habis → `/stream` berikutnya 403 `daily-budget`**

```
$ curl -s --interface 127.0.0.2 http://127.0.0.1:18082/<k2>/stream/big-01   → 200
$ for i in $(seq 1 70); do curl -s --interface 127.0.0.2 -o /dev/null -w '%{size_download}' "$URL"; done
70 x 16 MiB = 1174405120 byte ditulis ke klien

$ curl -si --interface 127.0.0.2 http://127.0.0.1:18082/<k2>/stream/big-01
HTTP/1.1 403 Forbidden
Content-Type: text/plain; charset=utf-8
Retry-After: 43995

daily-budget

$ curl -si --interface 127.0.0.2 http://127.0.0.1:18082/<k2>/stream/tr-04   # track baru
HTTP/1.1 403 Forbidden
daily-budget          (bukan daily-tracks: budget dicek setelah per-IP lolos)
```

Key `unlimited` (dibuat lewat `POST /admin/key` + CSRF) tetap 200 saat budget
global habis, dan **tidak menambah** hitungan:

```
/stream/big-02 (key unlimited) → 200 ; GET /media → 16777216 byte
budget_used sebelum=1174405120 sesudah=1174405120
```

**5) `/api/status?key=` mencerminkan angka yang sama** (flusher 5 detik)

```
$ curl -s 'http://127.0.0.1:18081/api/status?key=<k1>'
{"valid":true,"status":"aktif","note":"Uji Kuota","expires_at":1799383579,"days_left":30,
 "tracks_today":2,"tracks_cap":2,"budget_used":0,"budget_cap":1073741824,
 "day":"2026-12-09","reset_at":"00:00 WIB"}

$ curl -s --interface 127.0.0.2 'http://127.0.0.1:18081/api/status?key=<k2>'
{"valid":true,"status":"aktif","note":"Uji Budget","days_left":30,
 "tracks_today":1,"tracks_cap":2,"budget_used":1174405120,"budget_cap":1073741824,
 "day":"2026-12-09","reset_at":"00:00 WIB"}

$ curl -s 'http://127.0.0.1:18081/api/status?key=bd_live_tidakada'
{"valid":false,"status":"tidak-valid"}
```

`budget_cap` mengikuti settings yang diubah admin saat uji
(`POST /admin/pengaturan` → `budget_harian=20` → `21474836480`), membuktikan
perubahan settings berlaku untuk request berikutnya (§4).

---

## 4. Uji stream (range, seek, dua pembaca, eviction)

### 4a. Katalog palsu deterministik (online, bukan `httptest`)

Track 4 MiB; byte acuan diambil langsung dari upstream palsu.

```
upstream tr-05 = 4194304 byte sha256=d8352c51…
upstream tr-06 = 4194304 byte sha256=90e26c7b…

== 1) Range: bytes=0-1023 ==
status=206 Content-Range=bytes 0-1023/4194304 Content-Length=1024
byte cocok dengan upstream[0:1024] = True

== 2) seek ke tengah file (offset 2 MiB) ==
request #1 status=206 Content-Range=bytes 2097152-2098175/4194304 sha=5e313e9c…
request #2 status=206 Content-Range=bytes 2097152-2098175/4194304 sha=5e313e9c…
dua request identik = True ; sama dengan upstream[2097152:2098176] = True

== 3) dua pembaca paralel pada track yang sama ==
pembaca A status=200 byte=4194304 sha=d8352c51… utuh=True
pembaca B status=200 byte=4194304 sha=d8352c51… utuh=True

== 4) slot stream (stream_bersamaan=1) ==
selagi tr-05 dipegang: GET tr-06 Range 0-1023 -> 429 body=b'rate-limit' Retry-After=5
range untuk track yang SAMA saat slot penuh -> 206 (gratis, bukan 429)
pembaca lambat selesai: status=206 byte=4194304 utuh=True

== 5) HEAD tanpa body ==
HEAD status=200 Content-Length=4194304 body=0 byte

== 6) Range rusak -> 416 ==
status=416 Content-Range=bytes */4194304

== 7) signed URL ==
sig salah -> 403 {"error":"link expired or invalid"}
exp lampau -> 403 {"error":"link expired or invalid"}
```

Signed URL dari instance yang sama:

```
path = /bd_live_xxxxxxxxxxxxxxxxxxxxxxxxxx/media/tr-09
exp - now (detik) = 21600
HMAC(path + "." + exp) cocok dengan sig = True
```

### 4b. Eviction: `CACHE_MAX_MB=1`, `CACHE_PRUNE_MS=400`

Instance terpisah (127.0.0.1:18083/18084), track 4 MiB, pembaca "panas" membaca
dengan jeda 50 ms per 32 KiB sehingga tetap memegang file.

```
pembaca panas mulai, 32768 byte pertama tiba
== sebelum eviction: ['tr-07.audio', 'tr-07.blocks.json'] ; 0.26 MB terpakai
/stream/tr-08 -> 200 ; track dingin dibaca penuh 4194304 byte (utuh=True)

== setelah track dingin masuk cache (pembaca panas masih aktif) ==
t+0.5s: hot(tr-07) ada=True ; cold(tr-08) ada=False ; total=4.00 MB ; pembaca panas masih jalan=True
t+1.0s: hot(tr-07) ada=True ; cold(tr-08) ada=False ; total=4.00 MB ; pembaca panas masih jalan=True
t+1.5s: hot(tr-07) ada=True ; cold(tr-08) ada=False ; total=4.00 MB ; pembaca panas masih jalan=True
pembaca panas selesai: status=200 byte=4194304 utuh=True

== setelah pembaca selesai (prune berikutnya) ==
file cache: [] ; total=0.00 MB
```

Artinya: file lama benar-benar hilang saat total > cap, pembaca aktif tidak
diputus dan filenya tidak dibuang; setelah tidak ada pembaca, prune memangkas
sampai kosong.

Layout blok & sparse (instance kuota):

```
$ ls -ls cache/ | head
16384 -rw-r--r-- big-01.audio      (16 MiB logis, 8 MiB dialokasikan → sparse)
    4 -rw-r--r-- big-01.blocks.json
$ cat cache/tr-05.blocks.json
{"total":4194304,"firstKB":64,"blockKB":256,"done":[0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]}
```

### 4c. Upstream asli (jaringan) — `belum` untuk audio

`/search` asli berhasil (lihat §6). `/media` asli **tidak bisa** diuji tanpa
sesi pengguna:

```
$ curl -s -D- -H 'Range: bytes=0-0' https://tracks.monochrome.st/track/154049681742106624
HTTP/2 401
content-type: application/json
{"error":"SESSION_REQUIRED"}
```

Gerbangnya bukan gangguan dan bukan host yang mati: katalog menjawab `200` untuk
`/`, `/search`, `/health`, dan `/proxy/mi/*`; hanya `/track/` yang menuntut sesi.
Sesi itu didapat klien resmi lewat Turnstile lalu dipakai sebagai query `?s=`:

```
$ curl -s -o /dev/null -w '%{http_code}\n' \
  https://tracks.monochrome.st/track/158706561220710400?s=bogus
401
$ curl -s -X POST https://search-api.monochrome.st/session \
  -H 'Content-Type: application/json' -d '{"token":"x"}'
{"error":"CHALLENGE_FAILED"}
```

Bentuk kontraknya (dibaca dari bundle `monochrome.st`): `POST
https://search-api.monochrome.st/session` body `{"token": <Turnstile>}` →
`{session, expires}`; URL audio lalu diberi `e.searchParams.set("s", session)`
untuk host `search-api`/`tracks`/`senl.monochrome.st`. Sesi ±30 menit. Turnstile
tidak bisa diselesaikan server (diuji Chromium headless **dan** headful: token
tetap `null`), jadi banksal tidak memintanya sendiri.

Karena itu banksal memakai token yang dititipkan operator
(`UPSTREAM_SESSION_FILE` atau `UPSTREAM_SESSION`, §8.6). Tanpa token, semua
audio berakhir `502 {"error":"upstream session expired"}` — bukan 503, supaya
tidak mengundang retry yang sia-sia. Dengan token sah, seluruh alur
`stream → media → byte` terbukti terhadap upstream palsu ber-gerbang (401 tanpa
`s`, 206 dengan `s`):

```
$ curl -s http://127.0.0.1:18081/<k>/stream/158706561220710400
{"url":"http://127.0.0.1:18081/<k>/media/158706561220710400?exp=…&sig=…",
 "format":"flac","codec":"flac","container":"flac","mimeType":"audio/flac",
 "sampleRate":96000,"bitDepth":24,"bitrate":4608000,"channels":2}
$ curl -s -o /dev/null -w '%{http_code} %{size_download}\n' '<url>' -H 'Range: bytes=200000-200255'
206 256
```

Byte audio dari katalog **asli** tetap `belum`: butuh sesi pengguna yang sah,
bukan sesuatu yang bisa dibuat server. Semua bukti byte-level di §4a/§4b
memakai katalog palsu deterministik (dicatat sebagai "online + upstream palsu",
bukan live audio).

---

## 5. Bukti model key, sesi, dan healthz

```
$ sqlite3 -header -column data/banksal.db \
  "select id,hint,length(hash) hash_len,substr(password_hash,1,10) pw_prefix,note,
          (expires_at-created_at)/86400 ttl_days,unlimited from keys;"
id  hint    hash_len  pw_prefix    note            ttl_days  unlimited
1   zx77cz  64        $argon2id$   Uji Kuota       30        0
2   pdaley  64        $argon2id$   Uji Budget      30        0
4   gckslb  64                     Operator        30        1     ← key admin, tanpa password
7   odzvos  64        $argon2id$   Uji Stream IP4  30        0

$ sqlite3 data/banksal.db 'PRAGMA user_version; PRAGMA journal_mode;'
1
wal
```

Cookie sesi (login admin benar, `BANKSAL_INSECURE=1`):

```
Set-Cookie: bd_session=<token>; Path=/; Max-Age=43200; HttpOnly; SameSite=Strict
```

Token CSRF anonim untuk form publik (double-submit, `BANKSAL_INSECURE=1`, `:8099`):

```
$ curl -s -D - -c jar.txt http://127.0.0.1:8099/ | grep -i '^set-cookie: bd_csrf' | tr ';' '\n'
Set-Cookie: bd_csrf=rD73dCRiBu0XOmZ3TmGF0Tn02j2xdweo_7wZFD1JyaM
Path=/
Max-Age=7200
SameSite=Strict
$ grep -o 'name="csrf" value="[^"]*"' portal.html | head -1
name="csrf" value="rD73dCRiBu0XOmZ3TmGF0Tn02j2xdweo_7wZFD1JyaM"   ← sama dengan cookie

$ curl -s -X POST -d "csrf=&nama=Celah&password=rahasia123" http://127.0.0.1:8099/
HTTP 403  →  <h1 class="t-display-lg">Akses ditolak</h1>
$ sqlite3 run2/bd.db "select count(*) from keys;"  →  0             ← tidak ada baris baru

$ curl -s -b jar.txt -X POST -d "csrf=$TOKEN&nama=Tanpa+JS&password=rahasia123" http://127.0.0.1:8099/
HTTP 200  →  "Kredensial baru" + bd_live_wveicxk6nvthem6emzkhwf6opi  ← alur tanpa JS
$ sqlite3 run2/bd.db "select id,note from keys;"  →  1|Tanpa JS

$ curl -s -X POST -d "password=x" http://127.0.0.1:8099/masuk            →  HTTP 403
$ curl -s -b jar2.txt -X POST -d "csrf=$T4&password=x" http://127.0.0.1:8099/masuk
HTTP 303 ; Location: /admin
Set-Cookie: bd_session=…; Path=/; Max-Age=43200; HttpOnly; SameSite=Strict

$ curl -s -b jar2.txt -X POST -d "nama=TanpaCSRFSesi" http://127.0.0.1:8099/admin/key  →  HTTP 403

Host rebinding (BANKSAL_PUBLIC_BASE_URL=http://127.0.0.1:8097, token + cookie sah):
$ curl -H 'Host: evil.test' -X POST -d "csrf=$T&…" http://127.0.0.1:8097/  →  HTTP 403
$ curl                      -X POST -d "csrf=$T&…" http://127.0.0.1:8097/  →  HTTP 200 ; keys → 1|Host Cocok
```

`https://…/healthz` addon (bentuk §6.3):

```
{"ok":true,"auth":"log","hosts":["addon.test"],"catalogue":"http://127.0.0.1:18099",
 "cached":7,"key":"gckslb","unlimited":true,
 "daily":{"day":"2026-12-09","used_bytes":1199579136,"budget_bytes":21474836480,
          "tracks_per_ip":2,"addresses":4},
 "keyDaily":{"used_bytes":0,"cap_bytes":null,"tracks":0,"tracks_cap":60,"slots":1}}
```

Siklus cabut/pulihkan/hapus (HTTP, satu sesi admin):

```
POST /hapus password salah  → 303 /?flash=cabut-gagal ; manifest tetap 200
POST /hapus password benar  → 303 /?flash=cabut      ; manifest 404 ; revoked_at terisi
POST /admin/pulihkan id=1   → 303 /admin/key?flash=pulihkan ; manifest 200 ; revoked_at NULL
POST /admin/hapus id=2      → 303 /admin/key?flash=hapus
   sebelum: key=1 usage=1 ; sesudah: key=0 usage=0
POST /admin/pulihkan id=2 (sudah hilang) → 303 /admin/key?flash=gagal
```

Jeda login (dari 127.0.0.7):

```
percobaan 1 → 401 "Kata sandi salah. Sisa 4 percobaan sebelum jeda 15 menit."
percobaan 4 → 401 "… Sisa 1 percobaan …"
percobaan 5 → 429 "Batas 5 percobaan tercapai. Coba lagi dalam 15 menit."
percobaan 6 → 429 (masih dijeda)
```

---

## 6. Smoke port: sistem lama vs banksal

Sistem lama dijalankan **port terpisah** tanpa menyentuh data lama:

```
$ cd /home/efzyn/Project/BitChord-Addon-efzyn
$ PORT=18090 HOST=127.0.0.1 ADDON_KEYS=testkey BITCHORD_AUTH_MODE=off \
  KEYS_DB=/tmp/fase6-old-keys.db CACHE_DIR=/tmp/fase6-old-cache \
  MEDIA_SECRET=… node src/addon/server.mjs
[keys] 1 active (98483c6e)
[limit] 120/min per IP, burst 40, 3 media streams per IP
[limit] daily: 120 tracks per IP, 20 GB budget, reset 00:00 WIB
BitChord addon listening on http://127.0.0.1:18090
```

`/stream` sengaja **tidak** dijalankan di sistem lama (menulis cache/probe).
Yang dibandingkan hanya manifest, bentuk `/search`, dan 404.

```
--- kunci tingkat atas manifest:
lama: allowDownloads,checkValidLossless,description,id,name,resources,settings,version
baru: allowDownloads,checkValidLossless,description,id,name,resources,settings,version

--- diff nilai:
<   "name": "BitChord Desktop Addon (Monochrome)",
>   "name": "BANKSAL — Bank Musik",
<   "version": "1.0.1",
>   "version": "2.0.0"   (saat itu; sekarang version = console.Version: "dev" lokal / pkgver rilis)

--- resources + settings[0].options: identik

--- 404:
lama /salahkey/manifest.json -> 404 {"error":"not found"}
baru /salahkey/manifest.json -> 404 {"error":"not found"}
lama /testkey/tidak-ada      -> 404 {"error":"not found"}
baru /<key>/tidak-ada        -> 404 {"error":"not found"}

--- bentuk /search (katalog asli, q=radiohead creep):
lama=200  baru=200
kunci track[0] lama: id,title,artist,album,duration,artworkURL,format,audioQuality,isrc
kunci track[0] baru: id,title,artist,album,duration,artworkURL,format,audioQuality,isrc
jumlah track: lama=7  baru=7
lama {"id":"154049681742106624","title":"Creep",…,"duration":238.64,…}
baru {"id":"154049681742106624","title":"Creep",…,"duration":239,…}

--- cache header manifest: public, max-age=600 (keduanya)
```

---

## 7. Konsekuensi item yang tidak diport (§14)

| Item lama | Konsekuensi di banksal |
|---|---|
| Verifikasi attestation per request | Siapa pun yang memegang key bisa memakai addon dari klien apa pun; `BITCHORD_AUTH_MODE=enforce` hanya menyalakan `bitchordAuth` di manifest (BitChord yang menolak perangkat tak terattestasi di sisinya) dan tidak menambah pemeriksaan di server. Mode `log`/`off` tidak menyimpan klaim apa pun. |
| `MEDIA_MODE=direct` | Tidak ada jalan pintas ke URL upstream: setiap byte audio lewat proxy bertanda tangan, jadi kuota per IP/budget tetap berlaku dan URL upstream tidak bocor ke klien. Konsekuensi: semua trafik audio melewati host ini. |
| `ADDON_KEYS`/`ADDON_PATH` | Tidak ada key dari env: kalau DB hilang/portal mati, tidak ada key operator cadangan. Satu-satunya jalan adalah portal/admin. |
| `RATE_LIMIT_PER_MIN`/burst | Tidak ada batas request/menit: `/search` dan `/manifest.json` bisa dipanggil sesering apa pun oleh pemegang key (tidak ada token bucket). Pembatas yang tersisa: slot stream, kuota track/hari, budget byte, 5 key/jam, jeda login. |
| `max_active_keys`, `signup_per_ip_per_day`, Turnstile | Tidak ada batas jumlah key aktif dan tidak ada verifikasi manusia di form portal: penjagaannya hanya 5 key/jam/IP. Siapa pun yang bisa mencapai portal dapat menerbitkan sampai 120 key/hari per IP. |
| Input tanggal kedaluwarsa | Admin tidak bisa memberi masa berlaku lebih dari `durasi_maksimal_key` (≤30 hari), termasuk untuk key `unlimited` — `unlimited` hanya melepas kuota, bukan kedaluwarsa. |
| Quota per key sebagai pemegang kuota | Kuota melekat pada IP + budget server; key hanya bisa **memperketat** (`daily_tracks`, `daily_mb`, `slots`, `ip_hash`), tidak bisa melonggarkan. |

---

## 8. Temuan, deviasi, dan bug

### 8.1 Tidak ada bug produk yang perlu diperbaiki

Seluruh acceptance Fase 6 lulus pada kode apa adanya. Yang ditambahkan hanya
dua test regresi (lihat §2) untuk dua celah acceptance yang belum tertutup.

### 8.2 Deviasi dari `docs/ARCHITECTURE.md` (dilaporkan, tidak diubah sendiri)

1. **§10 "semua alur tetap berfungsi tanpa JS" — sudah ditutup (audit §4.4).**
   `partials/keys_panel.html` merender `<noscript>{{template "nojs_key_actions" .}}</noscript>`
   dan `partials/fallback.html` menyediakan form POST biasa untuk Tambah/Edit/
   Hapus/Cabut; `admin_key_edit.html` juga punya `<noscript>` form status.
   Dibuktikan `TestAdminKeyNoJSFallback` dan `TestPortalFormTanpaJavaScript`.
   Catatan historis: kartu `t_e529d8c9` sudah selesai.
2. **`/stream` sekarang ikut memegang slot stream** (§8.3 langkah 2 + `defer
   release()` di `handleStream`), sedangkan sistem lama hanya memegang slot di
   `/media`. Konsekuensi: dengan `stream_bersamaan` kecil, request `/stream`
   untuk track baru bisa dijawab 429 lebih awal (sebelum metadata) sementara
   `/media` track yang sama tetap boleh. Ini konsisten dengan §7.4/§8.3 yang
   tertulis, tetapi berbeda dari perilaku lama; dicatat sebagai "sengaja beda"
   di baris 8, bukan bug.
3. **`/api/status` dan portal membaca `usage_ip`/`usage` dari DB** (flusher 5
   detik), jadi angka `tracks_today`/`budget_used` bisa tertinggal hingga ~5
   detik dari penegakan limit yang ada di memori. Ini perilaku §7 yang
   didesain (memori = hot path, DB = catatan), bukan bug — tetapi operator yang
   membandingkan angka di layar dengan 403 bisa melihat selisih sesaat.

### 8.3 Catatan lingkungan (bukan deviasi kode)

- Katalog asli menuntut sesi untuk `/track/<id>`: tanpa `?s=<session>` jawabannya
  `401 {"error":"SESSION_REQUIRED"}`, dengan token yang sah `200/206`. Token itu
  didapat dari Turnstile di sisi klien (bukan dari server), jadi banksal
  memakainya sebagai titipan operator — `UPSTREAM_SESSION_FILE` dibaca ulang
  tiap detik tanpa restart, atau `UPSTREAM_SESSION` statis. Detail kontrak dan
  buktinya di §4c; konsekuensi status di §8.6 dan §6.4.
- `/api/status` addon melaporkan `upstream_session: false` bila belum ada token,
  supaya operator tidak menebak apakah gerbang upstream atau katalog yang salah.
- `clientIP` sekarang **satu definisi untuk kedua listener**
  (`internal/httpx/clientIP.go`, audit §3.3/§3.6/§5.1). Urutannya: `RemoteAddr`
  di luar `TRUSTED_PROXIES` → pakai `RemoteAddr` dan **abaikan** `CF-Connecting-IP`
  maupun `X-Forwarded-For`; `RemoteAddr` di dalam daftar → `CF-Connecting-IP`,
  lalu entri pertama `XFF`, lalu `RemoteAddr`. `TRUSTED_PROXIES` kosong (default)
  berarti tidak ada header proxy yang dipercaya. Konsekuensi untuk operator:
  di belakang Caddy, isi `TRUSTED_PROXIES=127.0.0.1/32,::1/128` supaya kuota
  per-IP, jeda login, dan hitungan `/api/status` melihat IP klien, bukan IP
  proxy. Jangan pernah mengisi rentang publik/LAN klien di variabel ini — header
  itu menjadi bisa dipalsukan lagi.
- **Aset statis `/static/*` dikompresi dan divalidasi cache** (audit §4.7,
  §5.6). Isi `web/static` disimpan di memori saat build; `app.css` 45 453 byte
  → 8 090 byte gzip (−82,2%), `htmx.min.js` 51 940 → 17 030 byte (−67,2%).
  `Content-Encoding: gzip` hanya dikirim bila klien meminta; `ETag` berbeda
  antara identitas dan gzip, `If-None-Match`/`If-Modified-Since` dijawab `304`
  tanpa body. Font tidak digzip (sudah terkompresi, `embed` apa adanya).
  Halaman HTML tidak ikut digzip karena seluruhnya `Cache-Control: no-store`.

### 8.3.1 Key portal tidak diikat ke IP pembuatnya

`POST /` (dan `POST /buat`) **tidak mengisi `ip_hash`** lagi (audit §3.6). Key
adalah tiket, bukan identitas; spec §2 tidak mewajibkan binding, dan UI tidak
pernah menjanjikan bahwa key hanya sah dari jaringan pembuatnya. Baris lama yang
sudah punya `ip_hash` **tetap ditegakkan** lewat `store.MatchesIP` — jadi
perilaku lama (404 dari IP lain) masih berlaku untuk key warisan, dan admin bisa
melepas ikatan itu dengan mengosongkan kolom di DB atau membuat key baru lewat
portal. Alternatif "tampilkan keterangan jaringan + tombol lepas ikatan" tidak
dipilih karena menambah konsep yang tidak ada di spec.

### 8.4 Angka `duration` di `/search`

Lama mengirim float (`238.64`), baru integer detik (`239`). §8.2 hanya
menetapkan "detik", jadi pembulatan ini disengaja; kalau BitChord ternyata
butuh presisi sub-detik, ini titik yang harus diubah (satu baris di
`internal/addon/search.go`).

---

## 9. Yang belum dibuktikan

- **Audio dari katalog asli** (range/seek/2 pembaca ke `tracks.monochrome.st`) —
  butuh sesi `?s=` milik pengguna sungguhan (Turnstile tidak bisa diselesaikan
  server), lihat §4c. Dengan token sah, seluruh alur `stream → media → byte`
  terbukti terhadap upstream palsu ber-gerbang: 206 range/seek, HEAD, dua
  pembaca bersamaan, 416, signed URL.
- **Attestation BitChord** — tidak diport (§14), jadi tidak ada yang bisa diuji.
- **Turnstile, `max_active_keys`, `ADDON_KEYS`, `MEDIA_MODE=direct`,
  `RATE_LIMIT_PER_MIN`** — fitur lama yang memang tidak dibawa (§14); hanya
  konsekuensinya yang didokumentasikan di §7.
- **Reboot/restart nyata di tengah hari dengan data produksi** — semantik seed
  `usage`/`usage_ip` diuji unit (`TestRestartSeedsFromDB`) dan terbukti pada
  instance uji (`usage`/`usage_ip` terisi sebelum shutdown), tetapi tidak
  diuji dengan volume produksi.