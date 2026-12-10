# Migrasi frontend ke SPA (Svelte 5 + Vite)

Status: **fondasi API** sudah ada; UI lama (SSR + HTMX) tetap jalan. Dokumen ini
mengikat supaya migrasi tidak berhenti di tengah dengan dua UI setengah jadi.

## Keputusan

| Hal | Keputusan |
|---|---|
| Framework | Svelte 5 + Vite (SPA, TypeScript) |
| Penyajian | Host terpisah (Cloudflare Pages / Vercel) memanggil API Go |
| Cakupan | Semua halaman diganti sekaligus setelah semuanya siap |
| Addon BitChord | Tidak tersentuh — listener terpisah, tanpa frontend |

## Topologi (diputuskan)

```
banksal.bitchord-desktop.my.id   → Vercel (SPA Svelte 5, custom domain)
api.bitchord-desktop.my.id       → VPS, Caddy → 127.0.0.1:8080 (Go console + /api/v1)
addon1.bitchord-desktop.my.id    → VPS, Caddy → 127.0.0.1:8081 (BitChord, tidak berubah)
```

Ketiganya satu site (`bitchord-desktop.my.id`), jadi cookie `SameSite=Strict`
tetap terkirim dari halaman Vercel ke API walau beda origin.

### Env server

```bash
BANKSAL_WEB_ORIGINS=https://banksal.bitchord-desktop.my.id
TRUSTED_PROXIES=127.0.0.1/32,::1/128   # Caddy di host yang sama
BANKSAL_INSECURE=0                     # cookie Secure; API wajib HTTPS
```

Caddy:

```caddyfile
api.bitchord-desktop.my.id {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8080
}
```

### Vercel (frontend)

- Framework preset: **Vite**; build `npm run build`; output `dist`.
- Custom domain `banksal.bitchord-desktop.my.id` (DNS CNAME ke Vercel). **Jangan**
  pakai `*.vercel.app` untuk produksi: itu site berbeda dan cookie sesi akan
  diblokir sebagai third-party.
- `frontend/vercel.json`:

  ```json
  {
    "rewrites": [{ "source": "/(.*)", "destination": "/index.html" }],
    "headers": [
      {
        "source": "/(.*)",
        "headers": [
          { "key": "X-Content-Type-Options", "value": "nosniff" },
          { "key": "Referrer-Policy", "value": "same-origin" },
          { "key": "X-Frame-Options", "value": "DENY" },
          {
            "key": "Content-Security-Policy",
            "value": "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; connect-src 'self' https://api.bitchord-desktop.my.id; frame-ancestors 'none'"
          }
        ]
      }
    ]
  }
  ```

  `connect-src` wajib memuat origin API; tanpa itu browser memblokir `fetch`
  sebelum CORS sempat berlaku.
- Env build Vercel: `VITE_API_BASE=https://api.bitchord-desktop.my.id`.
- Fetch selalu `credentials: "include"`, dan setiap mutasi mengirim
  `X-CSRF-Token` dari `GET /api/v1/session`.
- **Preview deployment** (`*.vercel.app`) tidak bisa login: cookie diblokir.
  Preview hanya untuk cek tampilan dengan data mock.

## Batasan yang harus dihormati: cookie lintas-host

Autentikasi tetap memakai **cookie sesi** yang sudah ada (`HttpOnly`,
`SameSite=Strict`, `Secure`). Konsekuensinya:

- Frontend **wajib berada di site yang sama** dengan API. Subdomain berbeda
  masih same-site (`app.contoh.id` ↔ `api.contoh.id`), jadi `SameSite=Strict`
  tetap terkirim.
- Kalau frontend ditaruh di domain lain (`*.pages.dev`, `*.vercel.app`),
  browser memperlakukannya sebagai third-party cookie dan memblokirnya
  (Safari ITP, Firefox ETP, Chrome phase-out). Login akan tampak "berhasil
  lalu langsung logout". Solusi: pasang custom domain subdomain, atau pindah ke
  token bearer (pekerjaan terpisah).
- `BANKSAL_WEB_ORIGINS` berisi origin frontend (dipisah koma). Origin asing
  tidak mendapat header CORS; preflight dijawab 204 tanpa menjalankan handler.

## Kontrak API (fase 1)

Semua endpoint JSON, tanpa redirect, `Cache-Control: no-store` untuk sesi.

| Method | Path | Keterangan |
|---|---|---|
| GET | `/api/v1/session` | `{authenticated, csrf?, user?, server{version,library_mode,storage}}` |
| POST | `/api/v1/session` | `{username,password}` → 200 sesi / 401 `invalid credentials` / 429 |
| DELETE | `/api/v1/session` | akhiri sesi |

Mutasi berikutnya (key, user, pengaturan, storage) memakai header
`X-CSRF-Token` yang nilainya sama dengan `csrf` pada respons sesi. Aturan
otorisasi tidak berubah: member → 404 untuk key orang lain, owner-only → 403,
dan pesan login tetap seragam.

## Urutan pekerjaan

1. **API** (sedang berjalan): session ✅, lalu `keys`, `users`, `settings`,
   `stats`, `storage` (list + indeks massal sebagai *job* dengan progres).
2. **Frontend**: scaffold `frontend/` (Vite + Svelte 5), halaman login →
   `/saya` → admin keys → pengguna → pengaturan → storage.
3. **Job storage**: `POST /api/v1/storage/index` mengembalikan `job_id`;
   `GET /api/v1/jobs/{id}` (SSE atau polling 1 s) melaporkan per-berkas.
   Ini yang menggantikan request HTTP menggantung pada indeks massal.
4. **Switch**: satu rilis menukar `BANKSAL_PORTAL_ADDR` root ke SPA; UI SSR
   tetap tersedia lewat flag sampai paritas terbukti.
5. **Bersih-bersih**: hapus template HTMX, `web/static/app.js`, dan test
   render HTML; ganti dengan test API + test komponen.

## Yang hilang dan harus diterima

- Panel admin tidak lagi berfungsi tanpa JavaScript.
- Binary tidak lagi memuat UI (kecuali fallback); build butuh Node **saat
  build**, bukan di produksi.
- Semua test konsol SSR (≈87 detik) harus diganti test API; jangan menghapus
  test sebelum penggantinya ada.

## Definisi selesai migrasi

- Semua rute panel di SPA; `/api/v1/*` punya test untuk auth, CSRF, dan
  otorisasi per peran.
- Tidak ada halaman yang membutuhkan reload penuh untuk operasi normal.
- Indeks massal menampilkan progres per berkas, bukan request menggantung.
- README/DEPLOY menyebut cara build frontend dan origin yang diizinkan.
