# Font konsol BD Addon

Tiga berkas TTF disalin apa adanya dari direktori font FigCraft
(`~/.var/app/ai.storyteller.figcraft/data/fonts/`) supaya konsol bisa memakai
tipografi desain tanpa CDN maupun koneksi keluar saat runtime.

| Berkas | Keluarga | Peran di desain | Lisensi |
| --- | --- | --- | --- |
| `Alata-Regular.ttf` | Alata | display / judul (40/28/22) | SIL Open Font License 1.1 |
| `InstrumentSans.ttf` | Instrument Sans | UI, label, body (18/15/14/12) | SIL Open Font License 1.1 |
| `SplineSansMono.ttf` | Spline Sans Mono | angka, key, meter (13/12) | SIL Open Font License 1.1 |

Ketiganya font OFL 1.1: boleh dipakai, disalin, dan disematkan bersama produk,
selama berkas lisensi tidak dihapus dan versi modifikasian tidak memakai nama
reserved family-nya. Berkas TTF di sini tidak dimodifikasi.

Pemuatan dilakukan lewat `@font-face` lokal di `web/static/app.css` dengan
`font-display: swap`; kalau berkas tidak tersedia, CSS jatuh ke font sistem
(`Instrument Sans → ui-sans-serif`, `Alata → ui-sans-serif`,
`Spline Sans Mono → ui-monospace`).