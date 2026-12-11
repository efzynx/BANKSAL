# Deploy BANKSAL v2

Panduan memasang BANKSAL di VPS (backend Go + SQLite), frontend SPA di Vercel
(atau static host lain), dan menghubungkannya lewat Cloudflare Tunnel atau
Caddy. Semua perintah memakai `./run.sh` dari root repo.

## 1. Arsitektur singkat

```
Browser / PWA ──► https://banksal.<domain>   (Vercel, folder frontend/)
                       │  fetch + cookie sesi (SameSite=Strict)
                       ▼
                  https://api.<domain>  ──► VPS 127.0.0.1:8080   /api/v1/*, /rest/*, /healthz
Klien OpenSubsonic ──────────────────────►  (sama, /rest/*)
Addon BitChord (opsional) ──► https://addon.<domain> ──► VPS 127.0.0.1:8081

Audio: server hanya memberi presigned URL / redirect 302 → byte mengalir
langsung Cloudflare R2 → klien. VPS tidak memproksi audio (tanpa transcode).
```

| Komponen | Lokasi | Catatan |
|---|---|---|
| Backend (1 binary, 2 listener) | VPS | `:8080` konsol+API+OpenSubsonic, `:8081` addon BitChord |
| Database | `~/.local/share/banksal/data/banksal.db` | SQLite WAL, migrasi otomatis saat boot |
| Frontend SPA + PWA | Vercel | `frontend/`, build `npm run build` |
| Audio Global | R2 utama (`R2_*`) atau disk lokal | dikelola owner di `/admin/storage` |
| Vault Pribadi | R2 utama prefix `vault/<user_id>/` | kuota per akun |
| BYO R2 | bucket R2 milik pengguna | kredensial terenkripsi AES-256-GCM |

**Aturan domain:** web dan API harus **same-site** (satu registrable domain,
mis. `banksal.example.com` dan `api.banksal.example.com`) karena cookie sesi
`SameSite=Strict`.

## 2. Prasyarat

- Linux dengan systemd user (Ubuntu/Debian/Arch), `curl`, `git`.
- Go 1.27+ di VPS hanya untuk build (`./run.sh` membangun biner statis).
- Node 20+ hanya untuk build frontend (Vercel melakukannya sendiri).
- Akun Cloudflare (R2 + Tunnel) dan akun Vercel.
- Domain milikmu sendiri.

## 3. Instal backend (cara cepat)

```bash
git clone https://github.com/efzynx/BANKSAL ~/BANKSAL && cd ~/BANKSAL
cp .env.example .env && chmod 600 .env
$EDITOR .env          # isi variabel di §4
./run.sh doctor       # periksa prasyarat & konfigurasi
./run.sh start        # build + pasang unit systemd --user + enable --now
./run.sh status
```

Perintah lain: `./run.sh logs | restart | stop | uninstall | backup | restore`.
Setelah mengedit `.env` cukup `./run.sh restart`.

Tanpa systemd: `./run.sh --foreground` (loop auto-restart di latar depan).

## 4. Variabel `.env` wajib untuk produksi

```env
BANKSAL_ADMIN_PASSWORD=<sandi owner awal, hanya dipakai saat tabel users kosong>
BANKSAL_INSECURE=0
TRUSTED_PROXIES=127.0.0.1/32,::1/128

# openssl rand -base64 32   — SIMPAN & JANGAN GANTI setelah dipakai
BANKSAL_ENCRYPTION_KEY=

# Origin SPA persis (tanpa slash akhir), dipisah koma
BANKSAL_WEB_ORIGINS=https://banksal.example.com
BANKSAL_PUBLIC_BASE_URL=https://api.example.com

# Storage audio Global (pilih R2 atau disk)
R2_ACCOUNT_ID=
R2_ACCESS_KEY_ID=
R2_SECRET_ACCESS_KEY=
R2_BUCKET=
# atau: BANKSAL_LIBRARY_DIR=/path/musik
```

| Gejala | Penyebab |
|---|---|
| Login: "Server tidak terjangkau" | `BANKSAL_WEB_ORIGINS` kosong/beda dengan origin SPA (CORS), atau `VITE_API_BASE` salah |
| Vault BYO R2 / OpenSubsonic tidak bisa dipakai | `BANKSAL_ENCRYPTION_KEY` kosong |
| Boot gagal `LIBRARY_MODE` | hapus baris `LIBRARY_MODE=upstream` (mode itu sudah dihapus di v2) |
| Cookie tidak tersimpan | web & API beda registrable domain, atau `BANKSAL_INSECURE=1` di https |

`./run.sh doctor` memeriksa semua poin di atas.

## 5. Pindah ke domain mandiri

Gunakan skrip bantu; ia memperbarui CSP `frontend/vercel.json` dan mencetak
nilai yang harus diisi di tiap tempat:

```bash
scripts/set-domain.sh https://banksal.example.com https://api.example.com \
                      https://addon.example.com
```

Lalu:

1. **VPS** `.env`: `BANKSAL_WEB_ORIGINS`, `BANKSAL_PUBLIC_BASE_URL` → `./run.sh restart`.
2. **Cloudflare Tunnel** → Public Hostname:
   - `api.example.com` → `http://localhost:8080`
   - `addon.example.com` → `http://localhost:8081` (hanya jika memakai addon BitChord)
3. **Vercel**: Environment Variable `VITE_API_BASE=https://api.example.com`,
   tambahkan Custom Domain `banksal.example.com`, commit `frontend/vercel.json`
   hasil skrip lalu redeploy.
4. **Verifikasi CORS**:
   ```bash
   curl -i -X OPTIONS https://api.example.com/api/v1/session \
     -H 'Origin: https://banksal.example.com' \
     -H 'Access-Control-Request-Method: POST'
   # harus 204 + Access-Control-Allow-Origin: https://banksal.example.com
   ```

Yang terjadi saat domain berganti:

- Pengguna harus **login ulang** (cookie `banksal_session` terikat domain).
- API token `bks_pat_*`, App Password OpenSubsonic, key addon `bks_live_*`/`bd_live_*`
  tetap valid; klien OpenSubsonic cukup mengganti URL server.
- Key addon BitChord berbasis URL manifest — URL baru perlu ditempel ulang di BitChord.
- Domain lama bisa dibiarkan sebagai alias beberapa waktu: tambahkan kedua origin
  ke `BANKSAL_WEB_ORIGINS` (pisah koma) selama masa transisi.

## 6. CORS bucket R2 (wajib untuk simpan offline PWA)

Pemutaran memakai `<audio>` biasa (tanpa CORS), tetapi **simpan offline** memakai
`fetch()` ke presigned URL R2, sehingga bucket (utama dan BYO) butuh aturan CORS:

```json
[
  {
    "AllowedOrigins": ["https://banksal.example.com"],
    "AllowedMethods": ["GET", "HEAD"],
    "AllowedHeaders": ["Range"],
    "ExposeHeaders": ["Content-Length", "Content-Range", "Accept-Ranges"],
    "MaxAgeSeconds": 3600
  }
]
```

Cloudflare Dashboard → R2 → bucket → Settings → CORS Policy. Pengguna BYO R2
perlu menambahkannya sendiri pada bucket mereka.

## 7. Klien OpenSubsonic

Endpoint: `https://api.example.com/rest/*` (format `.view` didukung).
Pengguna membuat **App Password** di web (`/vault` → OpenSubsonic), lalu mengisi
di Symfonium / Feishin / Amperfy / Tempo:

- Server: `https://api.example.com`
- Username: username BANKSAL
- Password: App Password (bukan sandi login web)
- Alternatif: `apiKey` = token `bks_pat_*` (klien yang mendukung OpenSubsonic apiKey)

Folder virtual: `1` Semua Pustaka, `2` Katalog Global, `3` Vault Pribadi.
`stream` merespons 302 ke presigned R2 (utama maupun BYO).
`download` hanya untuk track Vault milik sendiri atau akun owner.

## 8. Backup & restore

```bash
./run.sh backup                    # → ~/.local/share/banksal/backups/banksal-<waktu>.db
./run.sh backup /mnt/nas/banksal.db
```

Snapshot memakai `VACUUM INTO` (konsisten, aman saat layanan hidup, izin 0600).
**Amankan juga `.env`**, terutama `BANKSAL_ENCRYPTION_KEY`: tanpa kunci itu,
kredensial BYO R2 dan App Password di backup tidak bisa didekripsi.

Restore (layanan harus berhenti):

```bash
./run.sh stop
./run.sh restore /path/banksal-20261211-120000.db
./run.sh start
```

DB lama otomatis disalin ke `banksal.db.pre-restore-<waktu>` sebelum ditimpa.
Pindah server: salin snapshot + `.env`, jalankan `./run.sh restore` lalu
`./run.sh start`; migrasi skema berjalan sendiri. Berkas audio tidak ikut karena
ada di R2 (atau salin `BANKSAL_LIBRARY_DIR` bila memakai disk lokal).

Jadwalkan harian dengan cron:

```cron
15 3 * * * cd ~/BANKSAL && ./run.sh backup && find ~/.local/share/banksal/backups -name '*.db' -mtime +14 -delete
```

## 9. Upgrade

```bash
cd ~/BANKSAL
./run.sh backup
git pull --ff-only
./run.sh restart          # rebuild bila source berubah, migrasi skema otomatis
./run.sh status
```

Upgrade dari v1.x:

- Skema SQLite naik otomatis ke v7 (transaksional). **Backup dulu.**
- Awalan key baru `bks_live_`; key lama `bd_live_` tetap berlaku.
- Cookie lama `bd_session`/`bd_csrf` dibaca & dibuang otomatis; pengguna login ulang.
- Env `BITCHORD_*` masih terbaca (ada peringatan log); ganti ke `ADDON_*`.
- `LIBRARY_MODE=upstream` ditolak saat boot; hapus barisnya.
- Isi `BANKSAL_ENCRYPTION_KEY` agar fitur Vault BYO R2 dan OpenSubsonic aktif.

Rollback: `./run.sh stop`, `./run.sh restore <backup>`, checkout tag lama,
`./run.sh start`. Jangan menurunkan versi tanpa restore (skema v7 tidak dikenali biner lama).

## 10. Cloudflare Tunnel vs Caddy

Tunnel (disarankan: IP VPS tidak terekspos, tanpa port publik): pasang
`cloudflared`, buat tunnel, tambahkan Public Hostname seperti §5. Biarkan
`BANKSAL_PORTAL_ADDR=127.0.0.1:8080` dan `TRUSTED_PROXIES=127.0.0.1/32,::1/128`.

Caddy:

```caddyfile
api.example.com {
    reverse_proxy 127.0.0.1:8080
}
addon.example.com {
    reverse_proxy 127.0.0.1:8081
}
```

Header `CF-Connecting-IP`/`X-Forwarded-For` hanya dipercaya dari alamat di
`TRUSTED_PROXIES`.

## 11. Admin: kuota, tier, dan BYO R2

`/admin/pengguna` → "Atur Tier, Kuota Vault & Unlock BYO R2": set tier
(`free` 1 GB bawaan, `pro`, `vvip`), kuota GB, dan aktifkan BYO R2 per akun.
Pengguna tanpa unlock tidak bisa menyimpan koneksi BYO.

## 12. Checklist go-live

- [ ] `./run.sh doctor` tanpa `[FAIL]`/`[warn]` yang relevan
- [ ] `BANKSAL_ENCRYPTION_KEY` terisi & tercadang di tempat terpisah
- [ ] `BANKSAL_WEB_ORIGINS` & `VITE_API_BASE` sesuai domain final
- [ ] `curl -i https://api.example.com/healthz` → 200
- [ ] Preflight CORS → 204 (§5)
- [ ] CORS bucket R2 terpasang (§6)
- [ ] Login owner, buat akun anggota, tes unggah ke Vault, putar lagu, tes offline
- [ ] Klien OpenSubsonic berhasil `ping` & memutar (302 R2)
- [ ] Cron backup harian aktif dan satu kali uji `restore` ke mesin lain
- [ ] `BANKSAL_ADMIN_PASSWORD` di `.env` bernilai acak panjang (wajib terisi, tetapi hanya dipakai saat tabel users kosong; sandi owner dikelola di `/admin/pengguna`)
