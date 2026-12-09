# BD Addon — UI/UX design (FigCraft)

Desain ulang **BitChord Desktop Addon (BD Addon)** dari sumber Stitch
`../stitch_liquid_glass_api_manager/`. Bahasa desain tetap: **Dark Liquid Glass**
ala Apple Music — obsidian `#050507`, kaca frosted, aksen crimson `#FF2D55`.

## Aturan produk yang membentuk desain ini

Ditiru dari addon lama, bukan per-request:

- **Key = tiket akses, bukan pemegang kuota.** Tidak ada kuota per key.
- **Per-IP 120 track/hari** (keadilan) + **budget server 20 GB/hari** (batas tagihan),
  keduanya reset **00:00 WIB**.
- **Masa berlaku key maksimal 30 hari**, diatur admin di menu **Pengaturan**
  (durasi maksimal). Tidak ada pilihan tanggal di form; key baru memakai nilai itu
  dan tidak bisa diperpanjang.
- **Portal tidak menawarkan pilihan kuota.** Form hanya menampilkan info batas yang
  berlaku (durasi, kuota per IP, budget server); angka batas diubah admin.
- **Password Key** dipilih sendiri oleh pembuat key (bukan token acak), dipakai untuk mencabut. API key hanya tampil sekali.
- **Admin butuh login**; portal publik tidak.

## Isi file

`bd-addon-ui.figcraft` — satu file, dua halaman.

| Halaman | Frame |
| --- | --- |
| **01 Screens** | Desktop: 01 Portal 1440×1139 · 02 Admin Ringkasan 1440×947 · 03 Admin API Key 1440×884 · 04 Pengaturan 1440×1058 · 01b Cabut Key 1440×900. Mobile: 05 Portal 390×1524 · 06 Admin Ringkasan 390×823 · 07 Admin API Key 390×913 · 08 Pengaturan 390×1471 · 05b Cabut Key 390×844. Dialog admin: 03b/03c/03d/03e desktop, 07b/07c/07d/07e mobile. Auth: 09/09b login desktop, 10/10b login mobile. |
| **03 States** | Galeri 18 state: hasil cek (valid/tidak valid/kedaluwarsa/kuota habis), rate limit & gagal simpan, tabel kosong, filter kosong, traffic kosong, feedback Pengaturan (tersimpan/invalid/belum disimpan), toast (sukses/disalin/error/mobile), sesi habis, akses ditolak. |
| **02 Components** | Token (warna + type scale) + 40 main component: Badge ×4, Button ×5, Input ×5 (text, with-icon, password, read-only, number), Select, Subnav Admin, Meter ×2, Card ×3 (Action/Settings/KPI), Alert ×2, Toast, Switch ×2, IconTile, IconButton, Login Card, Dialog ×5 (Tambah, Tambah Unlimited, Edit, Edit Unlimited, Key Terbit), Modal Hapus, Table Row, Chart Bar, Header ×2, Dock |

Ikon = vektor Material Symbols (bukan emoji). Teks memakai Alata, Instrument Sans,
Spline Sans Mono.

## Layar

**Portal (01, 04)** — form buat key: nama addon + Password Key, lalu panel **info**
"Batas yang berlaku" (masa berlaku, kuota per IP, budget server) — tanpa selector.
Setelah submit kredensial terbit inline (tanpa modal): satu baris API key + salin.
Kartu cek punya dua meter; kartu hapus butuh key **dan** Password Key.

**Admin — Ringkasan (02, 06)** — subnav `Ringkasan / API Key / Pengaturan`. KPI: total
key, track hari ini, budget hari ini. Grafik 7 hari berisi **track**. Panel kanan: IP
paling aktif vs cap per IP. Tanpa tabel — tabel pindah ke menu sendiri.

**Admin — API Key (03, 07)** — tabel CRUD penuh: toolbar cari + filter status +
urutan, kolom Nama Addon / API Key / Status / Kedaluwarsa / Aksi, pager di footer.
Mobile memakai daftar kartu (bukan tabel) dengan aksi edit/hapus per kartu.

**Dialog Tambah Key (03b, 07b)** — dialog di atas scrim: nama addon, kuota harian
(track) dan batas data harian yang bisa dikosongkan untuk ikut global, plus switch
**Tanpa batas (unlimited)** yang melewati kuota per IP maupun budget server. State
kedua ("Key Terbit") ada sebagai komponen `Dialog/KeyIssued`.

Key buatan admin **tidak memakai Password Key**: pencabutannya lewat tabel admin, dan
admin tidak perlu mengetik kata sandi — cukup konfirmasi dengan peringatan
(`Modal/Delete`). Password Key hanya dipakai di portal publik.

**Dialog Edit Key (03c, 07c)** — admin mengubah **semua** batasan: nama addon, status
(Aktif / Dicabut, bisa dipulihkan), masa berlaku (≤ durasi maksimal di Pengaturan),
stream bersamaan per IP, kuota track/hari, batas data GB/hari, dan switch unlimited.
API key hanya read-only + salin, karena nilainya tidak bisa berubah. Hapus permanen
tetap jalur terpisah lewat ikon hapus di tabel.

**Pengaturan (04, 08)** — empat kartu setelan: Masa Berlaku Key (durasi maksimal),
Kuota Harian (per IP + batas atas per key), Budget Server (+ meter pemakaian hari ini),
Batasan Teknis (stream bersamaan, pembuatan key per jam). Aksi "Simpan Perubahan" di
header; catatan bahwa perubahan hanya berlaku untuk request berikutnya.

**Login (09, 09b, 10, 10b)** — kartu kaca 420 px di tengah, satu field kata sandi,
tombol blok. Varian `b` memakai `Alert/Error` untuk salah sandi.


## Prototype (klik-tembus)

Semua layar tersambung: `proto.interaction.add` untuk 45 hotspot, flow start di
layar 01. Dua cara memutar:

- **Di FigCraft**: buka `bd-addon-ui.figcraft`, pilih layar 01, `Alt+Cmd+Enter`
  (Present). Transisi memakai *dissolve* 160 ms.
- **Di browser**: `preview/bd-addon-prototype.html` — satu file mandiri, offline,
  20 frame + 45 hotspot. Ekspor ini hanya mendukung navigate/back/link, jadi
  transisi dan overlay tidak ikut (itu batasan `file.exportPrototypeHtml`).

Logout ada di header admin (pill `Keluar` di desktop, ikon di mobile) dan
mengarah balik ke layar login. Cabut key dari portal memakai dialog konfirmasi
(`01b`/`05b`), bukan langsung eksekusi.

Alur yang bisa dimainkan:

```
01 Portal ──"Admin Panel"──► 09 Login ──"Masuk"──► 02 Ringkasan
02 Ringkasan ──subnav──► 03 API Key / 04 Pengaturan
03 API Key ──"Tambah"──► 03b Tambah ──"Terbitkan"──► 03e Key Terbit ──► 03
03 API Key ──ikon pensil──► 03c Edit ──"Simpan"──► 03
03 API Key ──ikon hapus──► 03d Hapus ──"Ya, Hapus"──► 03
01 Portal ──"Hapus API Key"──► 01b Cabut ──"Ya, Cabut Key"──► 01
02/03/04 ──"Keluar"──► 09 Login (mobile: 06/07/08 → 10)
05 Portal mobile ──"Admin"──► 10 Login ──► 06 / 07 / 08 (versi mobile dari alur di atas)
```

Regenerasi: `python3 build.py && python3 proto.py` (proto.py menulis ulang file
dengan interaksi lalu mengekspor HTML).

## Buka / render

```bash
flatpak run ai.storyteller.figcraft                       # GUI
flatpak run --command=figcraft-cli ai.storyteller.figcraft info --json bd-addon-ui.figcraft
flatpak run --command=figcraft-cli ai.storyteller.figcraft render bd-addon-ui.figcraft \
  --page "01 Screens" -o preview/screens.png --scale 1
```

Pratinjau PNG 2× ada di `preview/` (satu file per layar + halaman komponen).

## Token

| Peran | Nilai |
| --- | --- |
| Canvas | `#050507`, surface `#08090D` |
| Kaca | fill `#FFFFFF0B`, border `#FFFFFF17`, radius 26/18/999, shadow `0 20 50 #00000080` |
| Ink | `#F5F5F7` / soft `#B4B4BC` |
| Accent / Primary | `#FF2D55` / `#D81139` |
| Status | success `#22C55E` (`#14532D`), warning `#F59E0B` (`#78350F`), error `#FF6B7B` (`#5C0A18`) |
| Tipe | Alata 40/28/22 · Instrument Sans 18/15/14/12 · Spline Mono 13/12 |

Grid desktop 1240 px, 12 kolom, gutter 24 (kartu 7 kolom = 713, 5 kolom = 503).
Mobile 390 px, margin 16.

## Yang berbeda dari sumber Stitch

- Brand `KeyPulse` → **BD Addon**; prefix key `kp_live_` → `bd_live_`.
- Kuota "request/key/hari" → per-IP + budget server, sesuai addon lama.
- Dropdown masa berlaku 30/90/Permanen → field terkunci 30 hari.
- Kredensial satu baris (API key); hapus butuh API key + Password Key.
- Halaman login ditambahkan (belum ada di Stitch).
- Interaksi hadir sebagai komponen, bukan kode; dock mobile di-pin ke bawah.

## Regenerasi

```bash
python3 build.py       # tulis ulang bd-addon-ui.figcraft + render preview/
python3 analyze.py     # audit: tinggi frame, overflow, wrap teks
python3 icon_prep.py   # hanya bila menambah ikon (960-grid → 24-grid)
```

`lib.py` = token + atom · `build.py` = 8 layar + Component Library ·
`icon_prep.py` = konversi path ikon Material Symbols.

### Prasyarat font

TTF ketiga keluarga disalin ke `~/.var/app/ai.storyteller.figcraft/data/fonts/`.
Kalau hilang, `info --json` melaporkan `missingFonts`; di GUI: **Text ▸ Missing
fonts** → izinkan unduhan → `font.download {"family": "Alata"}` (dst.).