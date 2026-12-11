# BANKSAL — pustaka & pemutar audio lossless pribadi

BANKSAL adalah **cloud musik FLAC pribadi dengan pemutar sendiri**: simpan
koleksi lossless di server pribadi atau Cloudflare R2 (tanpa memenuhi
penyimpanan perangkat), lalu putar dari Web Player/PWA, klien OpenSubsonic,
atau (segera) aplikasi native `banksal-player`.

- **Web Player + PWA** (Svelte 5): pustaka Global + Vault Pribadi, Now Playing
  bergaya DAP, lirik sinkron LRC, antrean, playlist, favorit, riwayat, simpan
  offline, tema gelap *Warm Hi-Fi* dan terang *Retro Sage*.
- **Vault Pribadi**: unggah drag & drop, kuota GB per akun, terisolasi per user.
- **BYO R2**: hubungkan bucket Cloudflare R2 milikmu sendiri (kredensial
  terenkripsi AES-256-GCM, anti-SSRF), indeks dengan progres realtime.
- **OpenSubsonic 1.16.1** (`/rest/*`): Symfonium, Feishin, Amperfy, Tempo, dll.
  Stream 302 langsung ke presigned R2.
- **Native API** (`/api/v1/*` + token `bks_pat_*`): kontrak di
  [`docs/openapi.yaml`](docs/openapi.yaml).
- **Panel Admin**: katalog Global, penyimpanan R2, pengguna, tier/kuota/unlock
  BYO R2, statistik, API key addon.
- **Addon BitChord** (opsional, `:8081`): tetap tersedia untuk katalog Global.

Satu binary Go statis (SQLite di dalamnya) menjalankan semua layanan backend.
Audio tidak diproksi VPS dan tidak ditranscode.

## Mulai cepat

```bash
git clone https://github.com/efzynx/BANKSAL ~/BANKSAL && cd ~/BANKSAL
cp .env.example .env && chmod 600 .env     # isi minimal BANKSAL_ADMIN_PASSWORD,
                                           # BANKSAL_ENCRYPTION_KEY, R2_* / LIBRARY_DIR
./run.sh doctor
./run.sh start                             # systemd --user, auto-restart 24/7
```

Frontend: `cd frontend && npm ci && npm run dev` (proxy ke `127.0.0.1:8080`),
produksi lewat Vercel (`VITE_API_BASE=https://api.<domain>`).

Mengindeks koleksi lokal: `./bin/banksal import --dir ~/Music [--upload]`.
Backup: `./run.sh backup` · Restore: `./run.sh restore <berkas.db>`.

Panduan produksi lengkap (domain mandiri, Cloudflare Tunnel, CORS R2,
OpenSubsonic, backup/restore, upgrade): [`docs/DEPLOY.md`](docs/DEPLOY.md).

## Dokumen

| Berkas | Isi |
|---|---|
| [`docs/DEPLOY.md`](docs/DEPLOY.md) | deploy & operasi produksi |
| [`docs/BANKSAL-V2.md`](docs/BANKSAL-V2.md) | blueprint & roadmap v2 |
| [`docs/openapi.yaml`](docs/openapi.yaml) | kontrak API `/api/v1/*` |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | arsitektur & keputusan desain |
| [`CHANGELOG.md`](CHANGELOG.md) | riwayat perubahan & panduan upgrade |

## Pengembangan

```bash
gofmt -l cmd internal && go vet ./... && go test -race ./...
cd frontend && npm run check && npm test && npm run build
```

## Lisensi

GPL-3.0-only (lihat [`LICENSE`](LICENSE)). Font berlisensi OFL.
