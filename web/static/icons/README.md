# Ikon

SVG 24-grid yang dipakai konsol, diekstrak dari `design/icons24.json`
(Material Symbols, Apache License 2.0 — https://fonts.google.com/icons).
Hanya ikon yang benar-benar dirender template yang ada di direktori ini; varian
`__fill` dipakai untuk item navigasi aktif.

Setiap berkas:

```svg
<svg viewBox="0 0 <w> <h>" ...><path fill="currentColor" d="…"/></svg>
```

- `viewBox` mengikuti kotak tinta asli (0,0 → w,h) seperti `ICON()` di
  `design/lib.py`; ukuran render dihitung di `internal/console/assets.go`
  (`lebar = size * w / 24`).
- `fill="currentColor"` supaya warna mengikuti CSS (accent/soft/ink).
- `aria-hidden="true"`: nama aksesibel selalu datang dari teks atau
  `aria-label` di elemen pembungkus.
- Tidak ada emoji di antarmuka.

Ikon disisipkan inline oleh template lewat fungsi `icon`/`iconFilled`, jadi
tidak ada permintaan jaringan tambahan per ikon.