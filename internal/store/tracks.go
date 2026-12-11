package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// Track adalah satu baris tabel tracks: metadata hasil baca tag plus ukuran dan
// hash isi berkas. `Path` adalah kunci objek di storage (relatif terhadap akar
// pustaka), bukan path absolut.
type Track struct {
	ID          string
	Path        string
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	TrackNo     int
	DiscNo      int
	Year        int
	DurationMS  int64
	Codec       string
	SampleRate  int
	BitDepth    int
	Channels    int
	Bitrate     int64
	SizeBytes   int64
	ContentHash string
	CoverHash   string
	ISRC        string
	AddedAt     int64
	UpdatedAt   int64
}

// Cover adalah gambar sampul terdeduplikasi yang disimpan berdasarkan sha256
// byte hasil normalisasi, sehingga satu album hanya menyimpan satu baris.
type Cover struct {
	Hash string
	Mime string
	Data []byte
}

// ErrCoverNotFound menandai hash sampul yang tidak ada di katalog.
var ErrCoverNotFound = errors.New("store: sampul tidak ditemukan")

// DurationSeconds adalah durasi dalam detik bulat — satuan yang dipakai
// protokol BitChord (docs/ARCHITECTURE.md §8.2).
func (t Track) DurationSeconds() int64 {
	if t.DurationMS <= 0 {
		return 0
	}
	return (t.DurationMS + 500) / 1000
}

// tracksVersion bertambah setiap isi katalog berubah (insert, update, hapus).
// Cache pencarian di listener addon memakainya sebagai penanda: hasil yang
// diambil sebelum perubahan tidak boleh disajikan lagi.
var tracksVersion atomic.Uint64

// TracksVersion adalah nomor generasi katalog saat ini.
func TracksVersion() uint64 { return tracksVersion.Load() }

// bumpTracksVersion dipanggil setelah perubahan katalog yang berhasil.
func bumpTracksVersion() { tracksVersion.Add(1) }

// UpsertOutcome melaporkan apa yang terjadi pada satu berkas saat impor.
type UpsertOutcome int

const (
	// TrackInserted: baris baru.
	TrackInserted UpsertOutcome = iota
	// TrackUpdated: path sama, isi berubah (hash beda).
	TrackUpdated
	// TrackUnchanged: path dan hash sama — impor ulang tidak menyentuh apa pun.
	TrackUnchanged
	// TrackDuplicate: audio identik sudah ada di path lain; baris tidak
	// ditambahkan supaya koleksi tidak berisi dua salinan lagu yang sama.
	TrackDuplicate
)

// TrackNone menandai "katalog tidak disentuh" — dipakai jalur yang gagal
// sebelum menulis (mis. indeks objek R2 yang tag-nya tidak terbaca).
const TrackNone UpsertOutcome = -1

// String memudahkan laporan impor.
func (o UpsertOutcome) String() string {
	switch o {
	case TrackInserted:
		return "baru"
	case TrackUpdated:
		return "diperbarui"
	case TrackUnchanged:
		return "tetap"
	case TrackDuplicate:
		return "duplikat"
	case TrackNone:
		return "tidak disentuh"
	default:
		return "tidak dikenal"
	}
}

// ErrTrackNotFound menandai id track yang tidak ada di katalog.
var ErrTrackNotFound = errors.New("store: track tidak ditemukan")

// NewTrackID membuat id acak 128 bit dalam hex. Stabil: id tidak pernah diubah
// setelah baris dibuat, karena dipakai di URL /stream/{id} yang mungkin sudah
// tersimpan di antrean pemutar.
func NewTrackID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("store: baca byte acak track: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// UpsertTrack menyimpan satu track secara idempoten:
//
//   - path sama + hash sama  → tidak ada perubahan (id dipertahankan)
//   - path sama + hash beda  → baris diperbarui, id dipertahankan
//   - path baru + hash milik path lain → duplikat, tidak ditambahkan
//   - path baru              → baris baru dengan id baru
func UpsertTrack(db *sql.DB, t Track) (UpsertOutcome, error) {
	if db == nil {
		return 0, errors.New("store: UpsertTrack: db nil")
	}
	if strings.TrimSpace(t.Path) == "" {
		return 0, fmt.Errorf("%w: path kosong", ErrInvalid)
	}
	now := time.Now().Unix()

	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: mulai transaksi track: %w", err)
	}
	defer tx.Rollback()

	var (
		existingID string
		oldHash    sql.NullString
		oldCover   string
		oldISRC    string
	)
	err = tx.QueryRow(
		`SELECT id, content_hash, COALESCE(cover_hash, ''), COALESCE(isrc, '') FROM tracks WHERE path = ?`,
		t.Path,
	).Scan(&existingID, &oldHash, &oldCover, &oldISRC)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if t.ContentHash != "" {
			var other string
			switch err := tx.QueryRow(`SELECT id FROM tracks WHERE content_hash = ?`, t.ContentHash).Scan(&other); {
			case err == nil:
				_ = tx.Rollback()
				return TrackDuplicate, nil
			case errors.Is(err, sql.ErrNoRows):
			default:
				return 0, fmt.Errorf("store: cek duplikat: %w", err)
			}
		}
		id := t.ID
		if id == "" {
			if id, err = NewTrackID(); err != nil {
				return 0, err
			}
		}
		_, err = tx.Exec(`INSERT INTO tracks
			(id, path, title, artist, album, album_artist, track_no, disc_no, year,
			 duration_ms, codec, sample_rate, bit_depth, channels, bitrate,
			 size_bytes, content_hash, cover_hash, isrc, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, t.Path, t.Title, t.Artist, nullText(t.Album), nullText(t.AlbumArtist),
			nullInt(t.TrackNo), nullInt(t.DiscNo), nullInt(t.Year),
			t.DurationMS, t.Codec, nullInt(t.SampleRate), nullInt(t.BitDepth),
			nullInt(t.Channels), t.Bitrate, t.SizeBytes, nullText(t.ContentHash),
			nullText(t.CoverHash), nullText(t.ISRC), now, now)
		if err != nil {
			return 0, fmt.Errorf("store: simpan track %s: %w", t.Path, err)
		}
		if err := tx.Commit(); err != nil {
			return 0, fmt.Errorf("store: commit track baru: %w", err)
		}
		bumpTracksVersion()
		return TrackInserted, nil

	case err != nil:
		return 0, fmt.Errorf("store: cari track %s: %w", t.Path, err)
	}

	if oldHash.Valid && t.ContentHash != "" && oldHash.String == t.ContentHash &&
		oldCover == strings.TrimSpace(t.CoverHash) && oldISRC == strings.TrimSpace(t.ISRC) {
		_ = tx.Rollback()
		return TrackUnchanged, nil
	}
	_, err = tx.Exec(`UPDATE tracks SET
			title = ?, artist = ?, album = ?, album_artist = ?, track_no = ?,
			disc_no = ?, year = ?, duration_ms = ?, codec = ?, sample_rate = ?,
			bit_depth = ?, channels = ?, bitrate = ?, size_bytes = ?,
			content_hash = ?, cover_hash = ?, isrc = ?, updated_at = ?
		WHERE id = ?`,
		t.Title, t.Artist, nullText(t.Album), nullText(t.AlbumArtist),
		nullInt(t.TrackNo), nullInt(t.DiscNo), nullInt(t.Year),
		t.DurationMS, t.Codec, nullInt(t.SampleRate), nullInt(t.BitDepth),
		nullInt(t.Channels), t.Bitrate, t.SizeBytes, nullText(t.ContentHash),
		nullText(t.CoverHash), nullText(t.ISRC), now,
		existingID)
	if err != nil {
		return 0, fmt.Errorf("store: perbarui track %s: %w", t.Path, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: commit perbarui track: %w", err)
	}
	bumpTracksVersion()
	return TrackUpdated, nil
}

// GetTrack mencari satu track lewat id.
func GetTrack(db *sql.DB, id string) (*Track, error) {
	if db == nil {
		return nil, errors.New("store: GetTrack: db nil")
	}
	if strings.TrimSpace(id) == "" {
		return nil, ErrTrackNotFound
	}
	row := db.QueryRow(`SELECT `+trackColumns+` FROM tracks WHERE id = ?`, id)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTrackNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari track %s: %w", id, err)
	}
	return t, nil
}

// SearchTracks mencari lewat indeks FTS5. Setiap kata menjadi frasa prefix
// ("tulus"*) yang dirangkai AND, jadi "kelana tul" menemukan Kelana Tulus.
// Query tanpa huruf/angka menghasilkan daftar kosong, bukan error.
func SearchTracks(db *sql.DB, q string, limit int) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: SearchTracks: db nil")
	}
	match := ftsQuery(q)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 15
	}
	rows, err := db.Query(`SELECT `+trackColumnsQualified+`
		FROM tracks_fts JOIN tracks ON tracks.rowid = tracks_fts.rowid
		WHERE tracks_fts MATCH ?
		ORDER BY bm25(tracks_fts), tracks.title COLLATE NOCASE
		LIMIT ?`, match, limit)
	if err != nil {
		return nil, fmt.Errorf("store: cari track %q: %w", q, err)
	}
	defer rows.Close()

	out := make([]Track, 0, limit)
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan hasil cari: %w", err)
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterasi hasil cari: %w", err)
	}
	return out, nil
}

// CountTracks melaporkan jumlah track di katalog.
func CountTracks(db *sql.DB) (int, error) {
	if db == nil {
		return 0, errors.New("store: CountTracks: db nil")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: hitung track: %w", err)
	}
	return n, nil
}

// TrackPaths mengembalikan seluruh path yang tercatat. Dipakai importer --prune
// untuk mencari baris yang berkasnya sudah tidak ada.
func TrackPaths(db *sql.DB) ([]string, error) {
	if db == nil {
		return nil, errors.New("store: TrackPaths: db nil")
	}
	rows, err := db.Query(`SELECT path FROM tracks`)
	if err != nil {
		return nil, fmt.Errorf("store: daftar path track: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("store: scan path track: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteTrackByPath menghapus satu baris berdasarkan path objeknya.
func DeleteTrackByPath(db *sql.DB, path string) error {
	if db == nil {
		return errors.New("store: DeleteTrackByPath: db nil")
	}
	if _, err := db.Exec(`DELETE FROM tracks WHERE path = ?`, path); err != nil {
		return fmt.Errorf("store: hapus track %s: %w", path, err)
	}
	bumpTracksVersion()
	return nil
}

// ListAllTracks mengembalikan seluruh track terindeks urut berdasarkan path.
// Dipakai auto-sync folder untuk merencanakan pemindahan key lama ke Artis/Album.
func ListAllTracks(db *sql.DB) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: ListAllTracks: db nil")
	}
	rows, err := db.Query(`SELECT ` + trackColumns + ` FROM tracks ORDER BY path ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: daftar semua track: %w", err)
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan semua track: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// RenameTrackPath memperbarui kolom path satu track tanpa mengubah id-nya
// (playlist & riwayat klien tetap sah). Menolak bila path baru sudah dipakai
// track lain.
func RenameTrackPath(db *sql.DB, id, newPath string) error {
	if db == nil {
		return errors.New("store: RenameTrackPath: db nil")
	}
	newPath = strings.TrimPrefix(strings.TrimSpace(newPath), "/")
	if strings.TrimSpace(id) == "" || newPath == "" {
		return fmt.Errorf("%w: id atau path baru kosong", ErrInvalid)
	}
	var otherID string
	err := db.QueryRow(`SELECT id FROM tracks WHERE path = ?`, newPath).Scan(&otherID)
	switch {
	case err == nil && otherID != id:
		return fmt.Errorf("%w: path tujuan %q sudah dipakai track lain", ErrInvalid, newPath)
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("store: cek path tujuan %s: %w", newPath, err)
	}
	res, err := db.Exec(`UPDATE tracks SET path = ?, updated_at = ? WHERE id = ?`,
		newPath, time.Now().Unix(), id)
	if err != nil {
		return fmt.Errorf("store: ubah path track %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTrackNotFound
	}
	bumpTracksVersion()
	return nil
}

// ftsQuery mengubah input pengguna menjadi ekspresi FTS5 yang aman. Hanya huruf
// dan angka yang lolos, jadi tanda kutip, kurung, atau operator FTS ("NEAR",
// "OR", "*") tidak bisa diselipkan dari URL.
func ftsQuery(q string) string {
	terms := strings.FieldsFunc(q, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	if len(terms) > 8 {
		terms = terms[:8]
	}
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"*`)
	}
	return strings.Join(parts, " AND ")
}

// trackColumns adalah daftar kolom yang selalu discan ke Track, berurutan.
const trackColumns = `id, path, title, artist, COALESCE(album, ''), COALESCE(album_artist, ''),
	track_no, disc_no, year, COALESCE(duration_ms, 0), codec, COALESCE(sample_rate, 0),
	COALESCE(bit_depth, 0), COALESCE(channels, 0), COALESCE(bitrate, 0), size_bytes,
	COALESCE(content_hash, ''), COALESCE(cover_hash, ''), COALESCE(isrc, ''), added_at, updated_at`

// trackColumnsQualified adalah trackColumns dengan prefix tabel, dipakai query
// yang menggabungkan tracks dengan indeks FTS (keduanya punya kolom title).
const trackColumnsQualified = `tracks.id, tracks.path, tracks.title, tracks.artist,
	COALESCE(tracks.album, ''), COALESCE(tracks.album_artist, ''), tracks.track_no,
	tracks.disc_no, tracks.year, COALESCE(tracks.duration_ms, 0), tracks.codec,
	COALESCE(tracks.sample_rate, 0), COALESCE(tracks.bit_depth, 0),
	COALESCE(tracks.channels, 0), COALESCE(tracks.bitrate, 0), tracks.size_bytes,
	COALESCE(tracks.content_hash, ''), COALESCE(tracks.cover_hash, ''), COALESCE(tracks.isrc, ''),
	tracks.added_at, tracks.updated_at`

// scanTrack memetakan satu baris (dengan urutan trackColumns) ke Track.
func scanTrack(s scanner) (*Track, error) {
	var (
		t                     Track
		trackNo, discNo, year sql.NullInt64
	)
	if err := s.Scan(
		&t.ID, &t.Path, &t.Title, &t.Artist, &t.Album, &t.AlbumArtist,
		&trackNo, &discNo, &year, &t.DurationMS, &t.Codec, &t.SampleRate,
		&t.BitDepth, &t.Channels, &t.Bitrate, &t.SizeBytes,
		&t.ContentHash, &t.CoverHash, &t.ISRC, &t.AddedAt, &t.UpdatedAt,
	); err != nil {
		return nil, err
	}
	t.TrackNo, t.DiscNo, t.Year = int(trackNo.Int64), int(discNo.Int64), int(year.Int64)
	return &t, nil
}

// nullText mengubah string kosong menjadi NULL supaya kolom opsional benar-benar
// kosong, bukan string kosong yang ikut tercocokkan pencarian.
func nullText(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// nullInt mengubah 0 menjadi NULL untuk kolom angka opsional.
func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// TracksByPath mengembalikan peta path → id untuk sekumpulan path. Dipakai
// penjelajah bucket: satu query per halaman, bukan satu query per objek.
func TracksByPath(db *sql.DB, paths []string) (map[string]string, error) {
	out := make(map[string]string, len(paths))
	if db == nil || len(paths) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")
	args := make([]any, len(paths))
	for i, p := range paths {
		args[i] = p
	}
	rows, err := db.Query(`SELECT path, id FROM tracks WHERE path IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: tracks by path: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var path, id string
		if err := rows.Scan(&path, &id); err != nil {
			return nil, fmt.Errorf("store: scan tracks by path: %w", err)
		}
		out[path] = id
	}
	return out, rows.Err()
}

// TracksMetaByPath mengembalikan peta path → Track penuh untuk sekumpulan path.
// Dipakai penjelajah bucket agar judul, artis, album, sampul, dan kualitas audio
// tampil dalam satu query per halaman.
func TracksMetaByPath(db *sql.DB, paths []string) (map[string]Track, error) {
	out := make(map[string]Track, len(paths))
	if db == nil || len(paths) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")
	args := make([]any, len(paths))
	for i, p := range paths {
		args[i] = p
	}
	rows, err := db.Query(`SELECT `+trackColumns+` FROM tracks WHERE path IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: tracks meta by path: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan tracks meta by path: %w", err)
		}
		out[t.Path] = *t
	}
	return out, rows.Err()
}

// UpsertCover menyimpan sampul berdasarkan hash secara idempoten. Karena hash
// adalah sha256 isi gambar, baris yang sudah ada tidak perlu ditimpa.
func UpsertCover(db *sql.DB, c Cover) error {
	if db == nil {
		return errors.New("store: UpsertCover: db nil")
	}
	if strings.TrimSpace(c.Hash) == "" || strings.TrimSpace(c.Mime) == "" || len(c.Data) == 0 {
		return fmt.Errorf("%w: sampul tidak lengkap", ErrInvalid)
	}
	_, err := db.Exec(
		`INSERT OR IGNORE INTO covers (hash, mime, data, created_at) VALUES (?, ?, ?, ?)`,
		c.Hash, c.Mime, c.Data, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("store: simpan sampul %s: %w", c.Hash, err)
	}
	return nil
}

// GetCover mengambil satu sampul berdasarkan hash.
func GetCover(db *sql.DB, hash string) (*Cover, error) {
	if db == nil {
		return nil, errors.New("store: GetCover: db nil")
	}
	if strings.TrimSpace(hash) == "" {
		return nil, ErrCoverNotFound
	}
	var c Cover
	err := db.QueryRow(`SELECT hash, mime, data FROM covers WHERE hash = ?`, hash).
		Scan(&c.Hash, &c.Mime, &c.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCoverNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: baca sampul %s: %w", hash, err)
	}
	return &c, nil
}

// PruneOrphanCovers menghapus sampul yang tidak lagi dirujuk oleh track mana pun.
func PruneOrphanCovers(db *sql.DB) (int64, error) {
	if db == nil {
		return 0, errors.New("store: PruneOrphanCovers: db nil")
	}
	res, err := db.Exec(`DELETE FROM covers WHERE hash NOT IN (SELECT cover_hash FROM tracks WHERE cover_hash IS NOT NULL)`)
	if err != nil {
		return 0, fmt.Errorf("store: pangkas sampul yatim: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
