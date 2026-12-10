# Changelog

Semua perubahan yang terlihat operator. Format mengikuti Keep a Changelog,
versi mengikuti `packaging/PKGBUILD`.

## [Unreleased]

### Rename: `bd-addon` → `banksal`

Proyek pindah nama. Ini satu-satunya berkas di repo yang sengaja masih memuat
nama lama, supaya operator bisa mencarinya saat upgrade.

| Hal | Lama | Baru |
|---|---|---|
| direktori kerja | `bd-addon` | `banksal` |
| module Go | `github.com/efzynx/bd-addon` | `github.com/efzynx/banksal` |
| repo GitHub | `BD-Addon` | `BANKSAL` |
| biner | `bd-addon` | `banksal` |
| unit systemd | `bd-addon.service` | `banksal.service` |
| DB default | `data/bd-addon.db` | `data/banksal.db` |
| data runner | `~/.local/share/bd-addon` | `~/.local/share/banksal` |
| env runner | `~/.config/bd-addon/env` | `~/.config/banksal/env` |
| `manifestID` | `st.efzynx.monochrome` | `st.efzynx.banksal` |
| `manifestName` | `BD Addon (Monochrome)` | `BANKSAL — Bank Musik` |

Langkah upgrade untuk instalasi yang sudah jalan:

```bash
# 1. hentikan layanan lama, lalu pindahkan data (DB TIDAK di-rename otomatis)
systemctl --user disable --now bd-addon
mv ~/.local/share/bd-addon ~/.local/share/banksal
mv ~/.config/bd-addon ~/.config/banksal
mv ~/.local/bin/bd-addon ~/.local/bin/banksal

# 2. sesuaikan nilai di berkas env baru: BD_* -> BANKSAL_*
$EDITOR ~/.config/banksal/env

# 3. pasang unit baru dari checkout yang sudah di-rename
./run.sh start
```

`BD_DB_PATH` di berkas env lama menunjuk `…/data/bd-addon.db`; biarkan apa adanya
kalau berkas DB-nya tidak dipindahkan, atau ubah path-nya setelah memindahkan
berkas. banksal **tidak** memindahkan atau me-rename berkas basis data yang
sedang dipakai.

### Perubahan lain dari rename

- Env baru berprefix `BANKSAL_*`. Nama lama (`PORTAL_ADDR`, `ADDON_ADDR`,
  `BD_DB_PATH`, `BD_CACHE_DIR`, `BD_ADMIN_PASSWORD`, `BD_MEDIA_SECRET`,
  `BD_INSECURE`, `BD_PUBLIC_BASE_URL`) masih dibaca selama satu rilis; nama baru
  menang bila keduanya diisi.
- **`manifestID` berubah.** BitChord menyimpan sumber per `id`, jadi entri addon
  yang lama di klien menjadi yatim dan perlu ditambahkan ulang dengan key yang
  sama. Ini konsekuensi keputusan rename, bukan bug; dicatat di sini supaya
  operator tidak mencari-cari sumber yang "hilang".
- Setelan `quality` di manifest kini hanya punya satu nilai, `original`: byte
  dikirim apa adanya, tanpa transcode. Label kualitas bertingkat dihapus karena
  tidak ada transcode yang bisa membuatnya benar.
- `bin/` dan `__pycache__/` tidak lagi ikut ter-commit (sudah ada di
  `.gitignore`).

### TODO: prefix key `bd_live_`

Prefix key **belum** diganti dan sengaja dipertahankan. Key tersimpan sebagai
`sha256` saja, jadi mengganti prefix berarti semua key yang beredar tidak bisa
dihitung ulang dan harus diterbitkan ulang. Pekerjaan terpisah, dengan
konsekuensi: setiap pengguna BitChord harus memasukkan key baru.

### Belum dibuktikan

- Byte audio dari Cloudflare R2 (lihat PR fase 2). Tanpa kredensial R2, yang bisa
  dibuktikan hanya tanda tangan SigV4 terhadap test vector resmi AWS.