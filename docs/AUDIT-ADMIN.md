# AUDIT — QA visual halaman Admin vs desain FigCraft

Tiket: `t_832f8df2` · Audit ini **tidak mengubah kode produksi**. Semua temuan di
bawah adalah usulan, bukan tambalan.

| | |
| --- | --- |
| Sumber kebenaran | `design/preview/{admin,keys,settings}-desktop.png` (2× dari 1440), `*-mobile.png` (2× dari 390), `design/README.md` |
| Artefak screenshot | `design/preview/audit-admin-{ringkasan,keys,pengaturan}-{1440,390}.png` (6 file) |
| Tanggal | 2026-12-09 |
| Commit yang diaudit | `fee8328` (pohon `web/` identik byte-per-byte dengan working tree saat audit) |

## Metode (dan mengapa begini)

1. Server QA dijalankan dari snapshot `git archive HEAD` di `/tmp/qa/snap`
   (port **8198/8199**, DB sementara `/tmp/qa/run2/bd.db`) — bukan dari working
   tree, karena worker lain sedang menyunting `internal/console/server.go` dan
   `internal/auth/csrf.go` secara langsung (lihat catatan hotspot di tiket).
   `diff -r` membuktikan `web/` snapshot == working tree, jadi audit visual tetap
   mewakili kode sekarang.
2. Data diisi **lewat alur normal**: 5 key dibuat lewat form portal (POST `/`),
   lalu login `GET /masuk` → `POST /masuk` (sesi `bd_session` asli, tanpa bypass).
   Satu key diubah jadi **Tanpa Kuota**, satu **Dicabut**, satu **Kedaluwarsa**;
   `usage_ip` diisi 7 hari + 4 IP (118/92/61/12 dari cap 120) agar grafik dan
   panel IP terisi.
3. HTML `/admin`, `/admin/key`, `/admin/pengaturan` disimpan, lalu dirender di
   **Chromium 158 headless asli** lewat CDP.
4. **`--window-size` tidak dipakai untuk lebar mobile.** Chromium headless
   mengunci lebar jendela minimum **500 px**; `--window-size=390,…` menghasilkan
   `innerWidth=500` dan pembacaan palsu. Lebar 390 dipaksa dengan
   `Emulation.setDeviceMetricsOverride(width=390, mobile=true)`, dan driver
   meng-`assert` `innerWidth == 390` supaya bacaan palsu tidak lolos.
5. Halaman dirender lewat **HTTP same-origin** (bukan `file://`). Alasannya
   konkret: dengan `file://`, font self-hosted gagal dimuat (blokir cross-origin)
   sehingga `document.fonts.check()` = `false` dan tipografi jatuh ke fallback —
   perbandingan tipografi jadi tidak sah. Setelah dipindah ke same-origin,
   ketiga keluarga font terkonfirmasi `true` di keenam render.
6. Screenshot diambil pada **lebar tepat** 1440 / 390, tinggi viewport = tinggi
   konten, supaya dock (`position: fixed`) duduk di dasar halaman dan tidak
   tampak "menumpuk" di tengah — itu artefak tangkapan full-page, bukan bug.

Tinggi halaman hasil render: **937 / 909 / 1059** px (desain 947 / 884 / 1058),
mobile **1342 / 1438 / 1732** px (desain 823 / 913 / 1471).

## Ringkasan eksekutif

- **Tidak ada blocker.** Tidak ada overflow horizontal di satu pun halaman.
- Kerangka desktop **sangat akurat**: grid 1240, split 713+24+503, KPI 397/24,
  token warna dan keluarga font persis sesuai desain.
- Selisih terbesar ada di **lapisan mobile**: desain memakai **copy mobile yang
  lebih pendek** (judul, subjudul, hint, label tombol) sementara implementasi
  memakai satu set copy desktop untuk semua lebar. Ini akar dari sebagian besar
  temuan major. Struktur mobile juga menyimpang: **3 kartu KPI** (desain 2) dan
  **CTA `Simpan Perubahan` di atas** (desain: di bawah kartu terakhir).
- Ada 3 temuan major yang sifatnya fungsi/struktur, bukan kosmetik: footer kanan
  `Uptime API` hilang di semua halaman, key di tabel desktop terpotong sehingga
  tombol salin mati, dan CTA simpan mobile berpindah tempat.

## Overflow horizontal (`document.documentElement.scrollWidth`)

Kriteria lulus: `scrollWidth <= innerWidth + 1`.

| Halaman | Lebar | innerWidth | scrollWidth | Selisih | Status |
| --- | --- | --- | --- | --- | --- |
| Ringkasan | 1440 | 1440 | 1440 | 0 | LULUS |
| Ringkasan | 390 | 390 | 390 | 0 | LULUS |
| API Key | 1440 | 1440 | 1440 | 0 | LULUS |
| API Key | 390 | 390 | 390 | 0 | LULUS |
| Pengaturan | 1440 | 1440 | 1440 | 0 | LULUS |
| Pengaturan | 390 | 390 | 390 | 0 | LULUS |

## 1. Ringkasan — 1440

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| Header pill kanan | `Addon API v1.0.0` | `Addon API v0.1.0` | copy: versi beda (data, bukan template) | minor | `web/templates/layout.html:70`, `web/templates/layout.html:83`; nilai dari `internal/console/server.go` `Version` |
| Footer kanan | `Uptime API 99,98%` | *(tidak ada)* | elemen hilang, slot kanan kosong | major | `web/templates/layout.html:103-110` (hanya `<span>` kiri, baris 107) |
| KPI delta Total Key | `942 aktif · 342 dicabut` (2 segmen) | `3 aktif · 1 dicabut · 1 kedaluwarsa` (3 segmen) | copy: +1 segmen (`kedaluwarsa`); pemisah `·` sama-sama berjarak (flex `gap: 4px` vs spasi teks) | minor | `internal/console/view.go:421-429`; `web/templates/partials/atoms.html:33-35`; `web/static/app.css:1280-1284` |
| Chart — label hari | tidak ada label di bawah bar | 7 label: `Kam Jum Sab Min Sen Sel Hari Ini` | elemen tambahan 7×, tinggi baris +24 px | minor | `web/templates/partials/states.html:22`, `web/static/app.css:1349-1358` |
| Chart — nilai bar | `3.4k` (pemisah titik) | `3,4k` (pemisah koma) | format angka beda | minor | `internal/console/view.go` helper `rk`, `web/templates/partials/states.html:18` |
| Split kolom | 713 + 24 + 503 = 1240 | 713,33 + 24 + 502,67 = 1240 | tidak ada | — | `web/static/app.css:347-370` |
| KPI | 3 kartu 397, gap 24 | 3 kartu 397,33, gap 24 | 0,33 px | — | `web/static/app.css:1234-1250` |

## 2. Ringkasan — 390

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| H1 | `Admin Panel` | `Ringkasan Admin & Penggunaan` | copy berbeda (judul mobile lebih pendek) | major | `web/templates/admin_ringkasan.html:4` |
| Subjudul | `Key, pemakaian IP & budget.` | `Pantau key aktif, pemakaian per alamat IP, dan budget server hari ini.` | copy berbeda; melipat 3 baris vs 1 | major | `web/templates/admin_ringkasan.html:5` |
| Jumlah KPI | **2** kartu: `Total Key`, `Budget Hari Ini` (2-up) | **3** kartu: `Total API Key`, `Track Hari Ini`, `Budget Hari Ini` (2-up + 1 full) | blok KPI +1, tinggi +152 px | major | `web/templates/admin_ringkasan.html:14-16`, `web/static/app.css:2141-2143` |
| Label KPI | `Total Key` | `Total API Key` | copy beda | minor | `internal/console/view.go` (label KPI) |
| Badge header chart | `7 Hari` | `Puncak: 5.600 track` (melipat 2 baris) | copy + elemen beda | minor | `web/templates/partials/states.html:12` |
| Judul panel IP | `IP Paling Aktif` + badge kanan `cap 120/hari` | `IP Paling Aktif Hari Ini` + subjudul `Batas 120 track per alamat per hari.` | copy beda + struktur header beda | minor | `web/templates/admin_ringkasan.html:24-25` |
| CTA `Tambah API Key` | tidak ada di mobile | ada | elemen tambahan | minor | `web/templates/admin_ringkasan.html:7` |
| Footer teks | tidak ada (hanya dock) | `BD Addon · BitChord Desktop Console` | elemen tambahan | minor | `web/templates/layout.html:103-110`, `:26` |
| Touch target subnav | — | 116 × 32 px | tinggi 32 < 44 | major (a11y) | `web/static/app.css:608-619` (`padding: 6px 14px`) |

## 3. API Key — 1440

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| Sel `API Key` | key penuh: `bd_live_71c9d2e4a8f103b4` | terpotong: `bd_live_g427zi…` | copy/data: 8 karakter + elipsis | major | `web/templates/partials/states.html:35` → `internal/console/view.go:632` (`maskKey`) |
| Tombol salin | aktif (bisa disalin) | `aria-disabled="true"`, diredupkan, `Salin tidak tersedia` | fungsi hilang (konsekuensi key dipotong) | major | `web/templates/partials/states.html:40` |
| Toolbar | search + 2 select saja | search + 2 select + tombol `Terapkan` | kontrol tambahan | minor | `web/templates/partials/keys_panel.html:25` |
| Pager kiri | `Menampilkan 5 dari 5 key` | `Menampilkan 1–5 dari 5 key` | copy: tambahan rentang | minor | `web/templates/partials/keys_panel.html:59` |
| Footer kanan | `Uptime API 99,98%` | tidak ada | elemen hilang | major | `web/templates/layout.html:103-110` |
| Header pill | `Addon API v1.0.0` | `Addon API v0.1.0` | copy versi | minor | `web/templates/layout.html:70` |

## 4. API Key — 390

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| Subjudul | `Kelola key yang terbit.` | `Terbitkan key baru, ubah status, salin, atau cabut akses tanpa mengganggu key lain.` | copy mobile tidak dipakai | major | `web/templates/admin_keys.html:5` |
| CTA | `+ Tambah` | `Tambah API Key` | label lebih panjang | minor | `web/templates/admin_keys.html:7-10` |
| Placeholder search | `Cari addon atau key...` | `Cari nama addon atau key...` | copy | minor | `web/templates/partials/keys_panel.html:9` |
| Header daftar | `Semua key` + `4 key` | tidak ada | elemen hilang | minor | `web/templates/partials/keys_panel.html:31-49` |
| Filter & sort | tidak ada di mobile (hanya search) | 2 select + `Terapkan` tetap tampil | kontrol tambahan, toolbar 168 px | minor | `web/templates/partials/keys_panel.html:12-26` |
| Masa berlaku per kartu | hanya `sisa 26 hari` (satu baris) | `8 Jan 2027` **+** `sisa 30 hari` (dua baris) | format beda: tanggal ditambahkan, jadi 2 baris meta | minor | `web/templates/partials/states.html:56-59` (`key_card`) |
| Pager | tidak ada di mobile | `Menampilkan 1–5 dari 5 key` + 3 pill | elemen tambahan | minor | `web/templates/partials/keys_panel.html:56-74` |
| Kartu vs tabel | kartu | kartu (`display:flex`, 5 kartu, tabel `display:none`) | tidak ada | — | `web/static/app.css` (media query tabel) |
| Touch target aksi | — | 40 × 40 px (`Edit`/`Hapus`) | 40 < 44 | major (a11y) | `web/static/app.css:2045-2047` — `.key-card .icon-btn--sm { 40px }` (spesifisitas 0,2,0) **mengalahkan** `:2181-2184` yang menyetel 44 px (0,1,0). Dasar 28 px di `:717-720` |

## 5. Pengaturan — 1440

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| Footer kanan | `Uptime API 99,98%` | tidak ada | elemen hilang | major | `web/templates/layout.html:103-110` |
| Header pill | `Addon API v1.0.0` | `Addon API v0.1.0` | copy versi | minor | `web/templates/layout.html:70` |
| Alert kedua | hanya 1 notice biru | `Ada perubahan yang belum disimpan.` ada di DOM, **tersembunyi** (`hidden`) | tidak tampak → tidak ada selisih visual | — | `web/templates/admin_pengaturan.html:13` |
| Grid kartu | kiri 713 (2 kartu), kanan 503 (2 kartu) | 713,33 / 502,67, gap 24 | tidak ada | — | `web/static/app.css:347-370` |

## 6. Pengaturan — 390

| Elemen | Desain | Implementasi | Selisih | Severity | Lokasi |
| --- | --- | --- | --- | --- | --- |
| Subjudul | `Batas untuk semua key. Berlaku untuk request berikutnya.` | `Batas yang berlaku untuk semua key. Perubahan dipakai request berikutnya, bukan mengubah key yang sudah terbit.` | copy mobile lebih panjang (5 baris) | major | `web/templates/admin_pengaturan.html:5` |
| Posisi CTA `Simpan Perubahan` | **di bawah kartu terakhir**, full-width, tepat sebelum dock | di `page-head` kanan-atas, sebaris dengan judul | posisi beda: aksi simpan tidak berada di akhir form; setelah scroll 1.700 px tombol sudah lewat | major | `web/templates/admin_pengaturan.html:2-7` (CTA di baris 7), tidak ada CTA di akhir form |
| Notice biru | tidak ada di mobile | ada | elemen tambahan | minor | `web/templates/admin_pengaturan.html:15` |
| Subjudul kartu 2 | `Per IP dan batas atas per key` | `Track per alamat IP dan batas atas per key` | copy | minor | `web/templates/admin_pengaturan.html:45` |
| Subjudul kartu 3 | `Batas byte per hari` | `Batas total byte yang boleh dikirim per hari` | copy | minor | `web/templates/admin_pengaturan.html:75` |
| Subjudul kartu 4 | `Perlindungan HTTP` | `Perlindungan dasar di lapisan HTTP` | copy | minor | `web/templates/admin_pengaturan.html:104` |
| Hint (6 buah) | `Otomatis 30 hari.` · `Track/hari per alamat.` · `Batas override satu key.` · `Reset 00:00 WIB.` · `Per IP.` · `Per IP per jam.` | versi panjang (desktop) untuk keenamnya | copy tidak ada varian mobile | minor | `web/templates/admin_pengaturan.html:36,56,64,86,115,123` |
| Tinggi area ketuk input | — | kotak 44 px, tapi `<input>` di dalamnya hanya **20 px** | klik di padding kotak tidak memfokuskan input | minor (a11y) | `web/static/app.css:843-864` |
| Footer teks | tidak ada (hanya dock) | ada | elemen tambahan | minor | `web/templates/layout.html:103-110` |

## Tidak ada selisih (terverifikasi cocok)

Angka diukur dari render nyata; desain diukur dari PNG pratinjau (2×, dinormalisasi ke px CSS) dengan pemindaian baris.

**Geometri**
- Lebar konten desktop **1240 px** pada `x=100`; mobile **358 px** pada `x=16` (margin 16). Desain: 1240 / 358. Cocok.
- Grid 12 kolom → kiri **713,33** + gutter **24** + kanan **502,67** = 1240. Desain 713 + 24 + 503. Cocok.
- KPI desktop: 3 kartu **397,33 px**, gap **24 px**. Desain 397 + 24. Cocok.
- Tinggi halaman desktop: 937 / 909 / 1059 vs desain 947 / 884 / 1058.

**Tabel CRUD (API Key)**
- 5 kolom di ≥1024: `Nama Addon`, `API Key`, `Status`, `Kedaluwarsa`, `Aksi` — urutan & label sama dengan desain.
- Di <1024 tabel `display:none` dan kartu `display:flex` (5 kartu) — **bukan** scroll horizontal. `table.scrollWidth - clientWidth = 0` di kedua lebar.
- Header `Aksi` rata kanan di implementasi **dan** di desain (bukan selisih).
- Tinggi baris tabel seragam 64 px.
- Badge status: `Aktif` (success), `Tanpa Kuota` (netral), `Dicabut` (error), `Kedaluwarsa` (warning) — nada warna sesuai desain.
- Pager: `Sebelumnya`, `Halaman 1 / 1`, `Berikutnya` (pill nonaktif saat tepi) — sama dengan desain.

**Tipografi & warna**
- Ketiga keluarga font benar-benar termuat (`document.fonts.check` = `true` untuk Alata, Instrument Sans, Spline Sans Mono di semua render).
- H1 & nilai KPI: **Alata 40/46** desktop, **28 px** mobile. Body/subjudul: **Instrument Sans 15/22**. Key & nilai chart: **Spline Sans Mono 13/18** (key) dan **12/16** (nilai bar). Cocok dengan `design/README.md`.
- Ink `#F5F5F7` (rgb 245,245,247) dan soft `#B4B4BC` (rgb 180,180,188) — **persis**.
- Aksen `#FF2D55` dipakai untuk tombol primary, ikon aktif, bar "Hari Ini".
- Kaca: fill `rgba(255,255,255,0.043)` = `#FFFFFF0B` (4,3%), border `rgba(255,255,255,0.09)` = `#FFFFFF17` (9%), radius **26 px** — sama dengan token desain.
- Kontras teks (WCAG): ink on canvas **18,7:1**, ink on card **17,46:1**, soft on card **9,23:1**, accent on card **5,21:1**, success **8,34:1**, warning **8,85:1**, error **6,92:1**, badge `#DCFCE7`/`#14532D` **8,3:1** — **semua lulus AA (≥4,5:1)**.

**Struktur & copy yang cocok**
- Urutan blok desktop: header pill → page-head (judul + CTA) → subnav → KPI → grid (chart + panel IP) → footer. Sama dengan desain di ketiga halaman.
- Subnav `Ringkasan / API Key / Pengaturan` — label & urutan sama di desktop dan mobile.
- Header: brand `BD Addon`, nav `Beranda` + `Admin Panel` (aktif), pill status, `Keluar`. Cocok.
- Mobile: header ringkas (`API v…` + ikon keluar) dan dock `Beranda / Admin` dengan `Admin` aktif. Cocok.
- Judul & subjudul halaman **desktop** ketiga halaman — cocok kata per kata.
- Toolbar desktop: placeholder `Cari nama addon atau key...`, select `Semua Status`, `Urut: terbaru` — cocok.
- Pengaturan: 4 kartu dengan judul `Masa Berlaku Key`, `Kuota Harian`, `Budget Server`, `Batasan Teknis`; urutan kolom kiri/kanan sama; **keenam** label field, **keenam** hint, **keenam** unit (`hari`, `track / hari` ×2, `GB`, `stream`, `per jam`) dan **nilai** (30/120/60/20/3/5) cocok dengan desain.
- Meter `Terpakai hari ini` + progress bar + nilai `x / y GB` — cocok.
- Notice audit biru: teksnya sama kata per kata dengan desain.
- Tombol `Simpan Perubahan` dan `Tambah API Key` — label desktop cocok.
- Skip-link `Lewati ke konten` tersedia (bonus a11y yang tidak ada di desain).

## Belum diverifikasi (jujur, bukan klaim)

- **Empty state** tabel, panel IP, dan grafik kosong belum dirender visual: data seed selalu terisi. Teksnya ada di `web/templates/partials/states.html` dan tidak dibandingkan kata per kata di audit ini.
- **Toast, dialog tambah/edit/cabut, dan state error** di luar cakupan tiket ini (hanya 3 halaman + 2 lebar).
- Posisi CTA `Simpan Perubahan` di mobile **sudah diverifikasi pada pass kedua** dan kini
  tercatat sebagai selisih major di §6 (desain: bawah kartu; implementasi: `page-head`).

## Usulan perbaikan (maks. 8, urut dampak — belum diterapkan)

1. **Tambahkan lapisan copy mobile.** Satu set string per breakpoint (judul, subjudul, label CTA, hint, subjudul kartu) untuk ketiga halaman. Ini menutup seluruh temuan major yang murni copy sekaligus: 2 di Ringkasan (H1 + subjudul), 1 di API Key (subjudul), 1 di Pengaturan (subjudul). Pendekatan: varian `.t-mobile`/`data-mobile-copy` atau partial terpisah `*-mobile.html`.
2. **Kembalikan key penuh yang bisa disalin di tabel desktop.** Sel `API Key` sekarang terpotong 8 karakter dan tombol salin dinonaktifkan, padahal desain menampilkan key penuh + salin aktif. Perbaiki `maskKey` (`internal/console/view.go:632`) dan `states.html:35,40`.
3. **Isi slot kanan footer** `Uptime API 99,98%` (atau ganti dengan metrik yang benar-benar tersedia) di `layout.html:103-110` — elemen ini hilang di keenam render.
4. **Susun ulang struktur mobile agar sama dengan desain**: (a) jumlah & label KPI jadi 2 kartu (`Total Key` + `Budget Hari Ini`) — saat ini `app.css:2141` memaksa 2 kolom sehingga kartu ketiga turun full-width dan menambah 152 px; (b) pindahkan CTA `Simpan Perubahan` ke bawah kartu terakhir di mobile (`admin_pengaturan.html:2-7`), karena desain menaruhnya di akhir form.
5. **Naikkan target sentuh mobile ke ≥44 px**: `.subnav__item` tinggi 32→44 (`app.css:608-619`), `.key-card .icon-btn--sm` 40→44 (`app.css:2045-2047` — **bukan** `:2181`; lihat catatan spesifisitas di §4), dan buat `<input>` di `.number-box` mengisi tinggi 44 px (`app.css:843-864`) agar area ketuk = area visual.
6. **Samakan kontrol toolbar API Key dengan desain**: hapus tombol `Terapkan` (pencarian sudah `hx-trigger` otomatis, `keys_panel.html:25`) dan sembunyikan filter/pager di mobile.
7. **Selaraskan format & copy kecil**: pager `Menampilkan 5 dari 5 key` (`keys_panel.html:59`) dan pemisah desimal nilai chart (`3,4k` vs `3.4k`, `internal/console/view.go` helper `rk`).
8. **Putuskan label hari pada grafik**: desain tanpa label; implementasi menambah 7 label (`states.html:22`, `app.css:1349`). Jika dipertahankan (lebih informatif), perbarui frame FigCraft agar desain jadi sumber kebenaran yang konsisten.

## Catatan nomor baris

Semua rujukan `file:baris` mengacu pada commit **`fee8328`**. Saat audit berjalan,
worker lain menyunting `internal/console/server.go`, `internal/console/view.go`,
`internal/console/handlers_test.go`, `docs/PARITY.md`, dan menambah
`internal/auth/csrf.go` — jadi nomor baris di `view.go` bisa bergeser. Nomor baris
untuk `web/templates/*` dan `web/static/app.css` **stabil** (tidak tersentuh).

## Catatan lingkungan (penting untuk audit berikutnya)

- Chromium headless mengunci lebar jendela minimum **500 px**; jangan pakai
  `--window-size=390` untuk QA mobile. Pakai `Emulation.setDeviceMetricsOverride`.
- Merender HTML tersimpan lewat `file://` membuat font self-hosted gagal dimuat
  (cross-origin) → tipografi jatuh ke fallback dan hasil audit tipografi palsu.
  Sajikan HTML + `static/` dari satu origin.
- Jangan taruh elemen probe berukuran besar (mis. `<pre>` berisi JSON) dengan
  `position:absolute` di halaman yang diukur tinggi: elemen itu memperbesar
  `scrollHeight` dan merusak pembacaan. Pakai `display:none`.

## Verifikasi "tidak ada perubahan kode produksi"

Diambil pada akhir audit (HEAD = `fee8328`):

```
$ git status --porcelain -- web/ design/
?? design/preview/audit-admin-keys-1440.png      # artefak audit ini
?? design/preview/audit-admin-keys-390.png       # artefak audit ini
?? design/preview/audit-admin-pengaturan-1440.png
?? design/preview/audit-admin-pengaturan-390.png
?? design/preview/audit-admin-ringkasan-1440.png
?? design/preview/audit-admin-ringkasan-390.png

$ git diff --stat HEAD -- web/     # (kosong)
```

`web/templates/` dan `web/static/` **tidak berubah satu baris pun**; `design/` hanya
bertambah 6 file `audit-*.png`.

Untuk transparansi, diff lengkap working tree saat itu (semua **bukan** dari audit ini):

```
$ git status --porcelain
 M .env.example                      # milik tugas lain, sudah ada sebelum audit
 M docs/PARITY.md                    # worker lain (forge)
 M internal/config/config.go         # worker lain (forge, pekerjaan CSRF)
 M internal/console/handlers_test.go # worker lain (forge)
 M internal/console/server.go        # worker lain (forge) — disunting live saat audit
 M internal/console/view.go          # worker lain (forge)
?? README.md                         # worker lain
?? internal/auth/csrf.go             # worker lain
?? internal/auth/csrf_test.go        # worker lain
?? internal/config/config_test.go    # worker lain
?? docs/AUDIT-ADMIN.md               # artefak audit ini
?? design/preview/audit-admin-*.png  # 6 artefak audit ini
```

## Verifikasi ulang artefak (pass kedua)

Setelah tulisan pertama selesai, seluruh deliverable diperiksa ulang terhadap berkas di
disk, bukan terhadap ingatan:

| Cek | Hasil |
| --- | --- |
| 6 PNG ada & bertipe benar | `file`: 1440×937, 1440×909, 1440×1059; 390×1342, 390×1438, 390×1732 — semua `PNG image data, RGB` |
| `scrollWidth` | dibaca ulang dari `metrics_final.json` hasil CDP: `docScrollWidth` = 1440/1440/1440 dan 390/390/390, `overflowX` = 0 di keenam render |
| Tinggi halaman | `docScrollHeight` di berkas metrik **sama persis** dengan tinggi PNG (937/909/1059/1342/1438/1732), jadi tidak ada tangkapan yang terpotong |
| Tabel → kartu | `keysResponsive.table.display = "none"`, `cards.display = "flex"`, `cards_count = 5`, `table_overflow = 0`, `table_cols` = 5 label yang benar |
| Isi visual tiap screenshot | dibaca ulang satu per satu dan dibandingkan dengan PNG desain; menemukan **1 selisih yang sebelumnya luput** (posisi CTA `Simpan Perubahan` di mobile) yang kini masuk §6 |
| Footer kanan `Uptime API` | `grep -rn "uptime" web/templates web/static/app.css` → 0 hasil; klaim "elemen hilang" benar |
| Hint 403/409 | `admin_pengaturan.html:86` = `ditolak 403`, dan crop desain `settings-desktop.png` menegaskan desain juga `403` — bukan selisih |

> Catatan pembacaan: OCR gambar penuh sempat membaca `409` pada kartu *Budget Server*;
> crop resolusi penuh membuktikan teks desain adalah **403**, sama dengan implementasi.
> Temuan berbasis OCR resolusi rendah tanpa crop tidak dipakai di laporan ini.

## Status penerapan usulan (sesi perbaikan)

Kedelapan usulan sudah diterapkan di kode, lalu diukur ulang lewat CDP
(`Emulation.setDeviceMetricsOverride`, bukan `--window-size`, karena Chromium
headless mengunci lebar minimum 500 px). Screenshot keadaan setelah perbaikan:
`design/preview/admin-impl-{ringkasan,keys,pengaturan}-{1440,390}.png`.

| # | Usulan | Status | Bukti pengukuran |
| --- | --- | --- | --- |
| 1 | Lapisan copy mobile | diterapkan | 390: `h1="Admin Panel"`, sub `"Key, pemakaian IP & budget."`, `"Kelola key yang terbit."`, `"Batas untuk semua key. Berlaku untuk request berikutnya."`; label KPI `"Total Key"` |
| 2 | Key penuh + salin di tabel | **disengaja menyimpang** (lihat di bawah) | sel `bd_live_5g5qfr…`, tombol salin aktif, `data-copy="bd_live_5g5qfr"`, tanpa `aria-disabled` |
| 3 | Footer `Uptime API` | diterapkan dengan metrik nyata | kanan: `Aktif 3m`; baris footer `display:none` di 390 |
| 4 | Struktur mobile | diterapkan | 390: 2 kartu KPI (Total Key, Budget Hari Ini); CTA simpan `inline-flex` 358×46 di akhir form, CTA kepala `display:none` |
| 5 | Target sentuh ≥44 px | diterapkan | 390: subnav 44, ikon kartu 44×44, kotak angka 44 (input mengisi 42 px isi kotak); tidak ada target <44 |
| 6 | Toolbar & pager mobile | diterapkan | 390: `.toolbar__tools` dan `.pager` `display:none`; tombol `Terapkan` jadi submit `sr-only` (tetap ada untuk tanpa JS) |
| 7 | Pager & desimal | diterapkan | `Menampilkan 5 dari 5 key`; `rk` memakai titik (`3.4k`), diuji `TestRkPakaiTitikDesimal` |
| 8 | Label hari grafik | **diputuskan: dipertahankan di desktop** | 1440: 7 label terlihat; 390: `display:none` (sama dengan desain mobile) |

### Penyimpangan yang disengaja (desain perlu diperbarui)

1. **Key penuh di tabel tidak mungkin ditampilkan.** Server hanya menyimpan
   `sha256` + 6 karakter hint, jadi kredensial utuh tidak ada di mana pun setelah
   diterbitkan. Desain menampilkan `bd_live_71c9d2e4a8f103b4` — nilai itu tidak
   bisa berasal dari sistem ini. Yang diterapkan: `bd_live_<hint>…` dengan tombol
   salin yang menyalin identifier itu (`bd_live_<hint>`), plus tooltip yang
   menjelaskan kredensial penuh hanya tampil sekali.
2. **Footer memakai umur proses, bukan persentase uptime.** `Uptime API 99,98%`
   butuh riwayat probe yang belum disimpan; yang ditampilkan adalah `Aktif 3j 12m`
   (umur proses konsol). Kalau persentase diinginkan, perlu tabel probe + job
   pencatat lebih dulu.
3. **Label hari grafik dipertahankan di desktop.** Grafik tanpa label sulit
   dibaca; di mobile label disembunyikan sehingga tetap sama dengan desain.

Perubahan lain di luar delapan usulan, karena ikut ditemukan saat mengukur:
pill versi naik ke `v1.0.0` (mengikuti desain), dan URL aset kini memakai
`?v=<versi>` supaya CSS baru tidak tertahan cache setelah upgrade.
