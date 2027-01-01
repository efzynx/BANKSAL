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

// Scope track di pustaka Hybrid BANKSAL v2.
const (
	// TrackScopeGlobal adalah katalog bersama yang dikelola admin.
	TrackScopeGlobal = "global"
	// TrackScopePersonal adalah Vault Pribadi terisolasi milik satu akun.
	TrackScopePersonal = "personal"
)

// Visibilitas track Vault Pribadi. Track global tidak memakai kolom ini.
const (
	TrackVisibilityPrivate        = "private"
	TrackVisibilityPublicStream   = "public_stream"
	TrackVisibilityPublicDownload = "public_download"
)

// NormalizeTrackVisibility mengubah input menjadi visibilitas yang sah.
func NormalizeTrackVisibility(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TrackVisibilityPublicStream:
		return TrackVisibilityPublicStream
	case TrackVisibilityPublicDownload:
		return TrackVisibilityPublicDownload
	default:
		return TrackVisibilityPrivate
	}
}

// ValidTrackVisibility melaporkan apakah raw salah satu nilai sah.
func ValidTrackVisibility(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TrackVisibilityPrivate, TrackVisibilityPublicStream, TrackVisibilityPublicDownload:
		return true
	}
	return false
}

// IsPublished melaporkan apakah track personal dipublikasikan ke katalog global.
func (t *Track) IsPublished() bool {
	if t == nil || t.Scope != TrackScopePersonal {
		return false
	}
	return t.Visibility == TrackVisibilityPublicStream || t.Visibility == TrackVisibilityPublicDownload
}

// ScopeFilter memilih cakupan pembacaan katalog untuk satu pengguna.
type ScopeFilter string

const (
	ScopeAll      ScopeFilter = "all"
	ScopeGlobal   ScopeFilter = "global"
	ScopePersonal ScopeFilter = "personal"
)

// NormalizeScope mengubah input query menjadi ScopeFilter yang sah.
func NormalizeScope(raw string) ScopeFilter {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ScopeGlobal):
		return ScopeGlobal
	case string(ScopePersonal):
		return ScopePersonal
	default:
		return ScopeAll
	}
}

// Track adalah satu baris tabel tracks: metadata hasil baca tag plus ukuran,
// hash isi berkas, kepemilikan pustaka (global vs personal/BYO), dan lirik.
type Track struct {
	ID           string
	Path         string
	Title        string
	Artist       string
	Album        string
	AlbumArtist  string
	TrackNo      int
	DiscNo       int
	Year         int
	DurationMS   int64
	Codec        string
	SampleRate   int
	BitDepth     int
	Channels     int
	Bitrate      int64
	SizeBytes    int64
	ContentHash  string
	CoverHash    string
	ISRC         string
	Scope        string
	Visibility   string
	OwnerUserID  *int64
	StorageID    *string
	LyricsText   string
	LyricsSynced bool
	AddedAt      int64
	UpdatedAt    int64
}

// TrackVisibleTo melaporkan apakah viewerUserID berhak melihat/memutar track t.
// Track global terbuka untuk semua akun sah; track personal hanya untuk pemiliknya.
func TrackVisibleTo(t *Track, viewerUserID int64) bool {
	if t == nil {
		return false
	}
	if t.Scope == "" || t.Scope == TrackScopeGlobal {
		return true
	}
	if t.Scope != TrackScopePersonal {
		return false
	}
	if t.OwnerUserID != nil && viewerUserID > 0 && *t.OwnerUserID == viewerUserID {
		return true
	}
	return t.IsPublished()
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

// DurationSeconds returns the track duration rounded to whole seconds for the external addon protocol.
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
	scope := strings.TrimSpace(t.Scope)
	if scope == "" {
		scope = TrackScopeGlobal
	}
	switch scope {
	case TrackScopeGlobal:
		t.OwnerUserID = nil
		t.StorageID = nil
	case TrackScopePersonal:
		if t.OwnerUserID == nil || *t.OwnerUserID <= 0 {
			return 0, fmt.Errorf("%w: track personal wajib memiliki owner_user_id", ErrInvalid)
		}
	default:
		return 0, fmt.Errorf("%w: scope track %q tidak dikenal", ErrInvalid, scope)
	}
	t.Scope = scope

	storageKey := ""
	if t.StorageID != nil {
		storageKey = strings.TrimSpace(*t.StorageID)
		if storageKey == "" {
			t.StorageID = nil
		}
	}
	var ownerKey int64
	if t.OwnerUserID != nil {
		ownerKey = *t.OwnerUserID
	}

	now := time.Now().Unix()

	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: mulai transaksi track: %w", err)
	}
	defer tx.Rollback()

	var (
		existingID    string
		oldHash       sql.NullString
		oldCover      string
		oldISRC       string
		oldLyrics     string
		oldLyricsSync int
		existingOwner sql.NullInt64
		existingScope string
	)
	err = tx.QueryRow(
		`SELECT id, content_hash, COALESCE(cover_hash, ''), COALESCE(isrc, ''),
		        COALESCE(lyrics_text, ''), lyrics_synced, owner_user_id, scope
		 FROM tracks
		 WHERE COALESCE(storage_id, '') = ? AND path = ?`,
		storageKey, t.Path,
	).Scan(&existingID, &oldHash, &oldCover, &oldISRC, &oldLyrics, &oldLyricsSync, &existingOwner, &existingScope)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if t.ContentHash != "" {
			var other string
			switch err := tx.QueryRow(
				`SELECT id FROM tracks
				 WHERE scope = ? AND COALESCE(owner_user_id, 0) = ? AND COALESCE(storage_id, '') = ? AND content_hash = ?`,
				t.Scope, ownerKey, storageKey, t.ContentHash,
			).Scan(&other); {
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
			 size_bytes, content_hash, cover_hash, isrc, scope, owner_user_id,
			 storage_id, lyrics_text, lyrics_synced, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, t.Path, t.Title, t.Artist, nullText(t.Album), nullText(t.AlbumArtist),
			nullInt(t.TrackNo), nullInt(t.DiscNo), nullInt(t.Year),
			t.DurationMS, t.Codec, nullInt(t.SampleRate), nullInt(t.BitDepth),
			nullInt(t.Channels), t.Bitrate, t.SizeBytes, nullText(t.ContentHash),
			nullText(t.CoverHash), nullText(t.ISRC), t.Scope, t.OwnerUserID,
			t.StorageID, nullText(t.LyricsText), boolInt(t.LyricsSynced), now, now)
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

	// Tolak menimpa track milik scope/owner berbeda pada path yang sama.
	if existingScope != t.Scope || (existingOwner.Valid && existingOwner.Int64 != ownerKey) || (!existingOwner.Valid && ownerKey != 0) {
		return 0, fmt.Errorf("%w: path %q sudah dimiliki scope/akun lain", ErrInvalid, t.Path)
	}

	if oldHash.Valid && t.ContentHash != "" && oldHash.String == t.ContentHash &&
		oldCover == strings.TrimSpace(t.CoverHash) && oldISRC == strings.TrimSpace(t.ISRC) &&
		oldLyrics == strings.TrimSpace(t.LyricsText) && (oldLyricsSync != 0) == t.LyricsSynced {
		_ = tx.Rollback()
		return TrackUnchanged, nil
	}
	_, err = tx.Exec(`UPDATE tracks SET
			title = ?, artist = ?, album = ?, album_artist = ?, track_no = ?,
			disc_no = ?, year = ?, duration_ms = ?, codec = ?, sample_rate = ?,
			bit_depth = ?, channels = ?, bitrate = ?, size_bytes = ?,
			content_hash = ?, cover_hash = ?, isrc = ?, lyrics_text = ?,
			lyrics_synced = ?, updated_at = ?
		WHERE id = ?`,
		t.Title, t.Artist, nullText(t.Album), nullText(t.AlbumArtist),
		nullInt(t.TrackNo), nullInt(t.DiscNo), nullInt(t.Year),
		t.DurationMS, t.Codec, nullInt(t.SampleRate), nullInt(t.BitDepth),
		nullInt(t.Channels), t.Bitrate, t.SizeBytes, nullText(t.ContentHash),
		nullText(t.CoverHash), nullText(t.ISRC), nullText(t.LyricsText),
		boolInt(t.LyricsSynced), now,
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

// GetTrack mencari satu track lewat id tanpa filter pemilik (untuk internal/admin).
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

// GetGlobalTrack mencari satu track dengan syarat scope = 'global'. Dipakai
// antarmuka Addon eksternal agar track Vault Pribadi tidak pernah bocor.
func GetGlobalTrack(db *sql.DB, id string) (*Track, error) {
	t, err := GetTrack(db, id)
	if err != nil {
		return nil, err
	}
	if t.Scope != TrackScopeGlobal {
		return nil, ErrTrackNotFound
	}
	return t, nil
}

// GetTrackVisible mencari satu track dan menegakkan isolasi pustaka: mengembalikan
// ErrTrackNotFound bila track berada di Vault Pribadi milik user lain.
func GetTrackVisible(db *sql.DB, id string, viewerUserID int64) (*Track, error) {
	t, err := GetTrack(db, id)
	if err != nil {
		return nil, err
	}
	if !TrackVisibleTo(t, viewerUserID) {
		return nil, ErrTrackNotFound
	}
	return t, nil
}

// SearchTracks mencari katalog GLOBAL lewat FTS5 (dipakai antarmuka addon dan
// pemanggil lama). Tidak pernah mengembalikan track Vault Pribadi.
func SearchTracks(db *sql.DB, q string, limit int) ([]Track, error) {
	return SearchTracksScoped(db, 0, ScopeGlobal, q, limit)
}

// SearchTracksScoped mencari katalog FTS5 dengan isolasi ketat per akun:
//   - ScopeGlobal: hanya katalog global
//   - ScopePersonal: hanya Vault Pribadi milik viewerUserID
//   - ScopeAll: katalog global + Vault Pribadi milik viewerUserID
func SearchTracksScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, q string, limit int) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: SearchTracksScoped: db nil")
	}
	match := ftsQuery(q)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 15
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", viewerUserID, scope)
	args := make([]any, 0, 2+len(scopeArgs))
	args = append(args, match)
	args = append(args, scopeArgs...)
	args = append(args, limit)

	rows, err := db.Query(`SELECT `+trackColumnsQualified+`
		FROM tracks_fts JOIN tracks ON tracks.rowid = tracks_fts.rowid
		WHERE tracks_fts MATCH ? AND `+whereScope+`
		ORDER BY bm25(tracks_fts), tracks.title COLLATE NOCASE
		LIMIT ?`, args...)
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

// TrackListOpts mengatur filter penjelajahan pustaka untuk player.
type TrackListOpts struct {
	Scope     ScopeFilter
	Artist    string
	Album     string
	StorageID string
	Limit     int
	Offset    int
}

// ListTracksScoped mengembalikan daftar track yang boleh dilihat viewerUserID
// beserta total cocoknya (untuk paginasi).
func ListTracksScoped(db *sql.DB, viewerUserID int64, opts TrackListOpts) ([]Track, int, error) {
	if db == nil {
		return nil, 0, errors.New("store: ListTracksScoped: db nil")
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, opts.Scope)
	conds := []string{whereScope}
	if a := strings.TrimSpace(opts.Artist); a != "" {
		conds = append(conds, "(tracks.artist = ? COLLATE NOCASE OR COALESCE(tracks.album_artist, '') = ? COLLATE NOCASE)")
		args = append(args, a, a)
	}
	if alb := strings.TrimSpace(opts.Album); alb != "" {
		conds = append(conds, "COALESCE(NULLIF(tracks.album, ''), '"+DefaultAlbumLabel+"') = ? COLLATE NOCASE")
		args = append(args, alb)
	}
	if st := strings.TrimSpace(opts.StorageID); st != "" {
		conds = append(conds, "tracks.storage_id = ?")
		args = append(args, st)
	}
	whereSQL := " WHERE " + strings.Join(conds, " AND ")

	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tracks`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: hitung track scoped: %w", err)
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 500
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}

	qArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := db.Query(
		`SELECT `+trackColumnsQualified+` FROM tracks`+whereSQL+`
		 ORDER BY COALESCE(tracks.album, '') COLLATE NOCASE, tracks.disc_no, tracks.track_no, tracks.title COLLATE NOCASE
		 LIMIT ? OFFSET ?`, qArgs...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("store: daftar track scoped: %w", err)
	}
	defer rows.Close()

	out := make([]Track, 0, limit)
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: scan track scoped: %w", err)
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

// DeleteTrackByIDForOwner menghapus satu track Vault Pribadi milik ownerUserID.
// Mengembalikan ErrTrackNotFound bila track global atau milik akun lain.
func DeleteTrackByIDForOwner(db *sql.DB, id string, ownerUserID int64) error {
	if db == nil {
		return errors.New("store: DeleteTrackByIDForOwner: db nil")
	}
	res, err := db.Exec(
		`DELETE FROM tracks WHERE id = ? AND scope = 'personal' AND owner_user_id = ?`,
		id, ownerUserID,
	)
	if err != nil {
		return fmt.Errorf("store: hapus track personal %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTrackNotFound
	}
	bumpTracksVersion()
	return nil
}

// scopeWhereClause menyusun klausa isolasi SQL yang pasti aman untuk satu user.
func scopeWhereClause(table string, viewerUserID int64, scope ScopeFilter) (string, []any) {
	globalClause := "(" + table + ".scope = 'global' OR (" + table + ".scope = 'personal' AND COALESCE(" + table + ".visibility, 'private') IN ('public_stream', 'public_download')))"
	switch scope {
	case ScopeGlobal:
		return globalClause, nil
	case ScopePersonal:
		if viewerUserID <= 0 {
			return "1 = 0", nil
		}
		return "(" + table + ".scope = 'personal' AND " + table + ".owner_user_id = ?)", []any{viewerUserID}
	default: // ScopeAll
		if viewerUserID <= 0 {
			return globalClause, nil
		}
		return "(" + globalClause + " OR (" + table + ".scope = 'personal' AND " + table + ".owner_user_id = ?))", []any{viewerUserID}
	}
}

// CountTracks melaporkan jumlah track GLOBAL di katalog.
func CountTracks(db *sql.DB) (int, error) {
	if db == nil {
		return 0, errors.New("store: CountTracks: db nil")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tracks WHERE scope = 'global'`).Scan(&n); err != nil {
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
	COALESCE(content_hash, ''), COALESCE(cover_hash, ''), COALESCE(isrc, ''),
	scope, COALESCE(visibility, 'private'), owner_user_id, storage_id, COALESCE(lyrics_text, ''), lyrics_synced,
	added_at, updated_at`

// trackColumnsQualified adalah trackColumns dengan prefix tabel, dipakai query
// yang menggabungkan tracks dengan indeks FTS (keduanya punya kolom title).
const trackColumnsQualified = `tracks.id, tracks.path, tracks.title, tracks.artist,
	COALESCE(tracks.album, ''), COALESCE(tracks.album_artist, ''), tracks.track_no,
	tracks.disc_no, tracks.year, COALESCE(tracks.duration_ms, 0), tracks.codec,
	COALESCE(tracks.sample_rate, 0), COALESCE(tracks.bit_depth, 0),
	COALESCE(tracks.channels, 0), COALESCE(tracks.bitrate, 0), tracks.size_bytes,
	COALESCE(tracks.content_hash, ''), COALESCE(tracks.cover_hash, ''), COALESCE(tracks.isrc, ''),
	tracks.scope, COALESCE(tracks.visibility, 'private'), tracks.owner_user_id, tracks.storage_id, COALESCE(tracks.lyrics_text, ''),
	tracks.lyrics_synced, tracks.added_at, tracks.updated_at`

// scanTrack memetakan satu baris (dengan urutan trackColumns) ke Track.
func scanTrack(s scanner) (*Track, error) {
	var (
		t                     Track
		trackNo, discNo, year sql.NullInt64
		ownerID               sql.NullInt64
		storageID             sql.NullString
		lyricsSynced          int
	)
	if err := s.Scan(
		&t.ID, &t.Path, &t.Title, &t.Artist, &t.Album, &t.AlbumArtist,
		&trackNo, &discNo, &year, &t.DurationMS, &t.Codec, &t.SampleRate,
		&t.BitDepth, &t.Channels, &t.Bitrate, &t.SizeBytes,
		&t.ContentHash, &t.CoverHash, &t.ISRC,
		&t.Scope, &t.Visibility, &ownerID, &storageID, &t.LyricsText, &lyricsSynced,
		&t.AddedAt, &t.UpdatedAt,
	); err != nil {
		return nil, err
	}
	t.TrackNo, t.DiscNo, t.Year = int(trackNo.Int64), int(discNo.Int64), int(year.Int64)
	if ownerID.Valid {
		v := ownerID.Int64
		t.OwnerUserID = &v
	}
	if storageID.Valid {
		v := storageID.String
		t.StorageID = &v
	}
	t.LyricsSynced = lyricsSynced != 0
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

// ErrBYOStreamOnly is returned when attempting to mark a BYO R2 track as public_stream.
var ErrBYOStreamOnly = errors.New("store: public_stream tidak didukung untuk track BYO R2")

// SetTracksVisibility mengubah visibilitas banyak track Vault Pribadi milik
// ownerUserID sekaligus. Mengembalikan jumlah track yang berubah.
func SetTracksVisibility(db *sql.DB, ownerUserID int64, trackIDs []string, visibility string) (int64, error) {
	if db == nil {
		return 0, errors.New("store: SetTracksVisibility: db nil")
	}
	if !ValidTrackVisibility(visibility) {
		return 0, fmt.Errorf("%w: visibilitas %q tidak dikenal", ErrInvalid, visibility)
	}
	visibility = NormalizeTrackVisibility(visibility)
	if len(trackIDs) == 0 {
		return 0, fmt.Errorf("%w: track_ids kosong", ErrInvalid)
	}
	if len(trackIDs) > 500 {
		return 0, fmt.Errorf("%w: maksimal 500 track per permintaan", ErrInvalid)
	}
	now := time.Now().Unix()
	var total int64
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: mulai ubah visibilitas: %w", err)
	}
	defer tx.Rollback()
	if visibility == TrackVisibilityPublicStream {
		for _, raw := range trackIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			var byo int
			err := tx.QueryRow(
				`SELECT 1 FROM tracks WHERE id = ? AND scope = 'personal' AND owner_user_id = ? AND storage_id IS NOT NULL AND TRIM(storage_id) <> '' LIMIT 1`,
				id, ownerUserID,
			).Scan(&byo)
			if err == nil {
				return 0, ErrBYOStreamOnly
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return 0, fmt.Errorf("store: cek storage visibilitas %s: %w", id, err)
			}
		}
	}
	for _, raw := range trackIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		res, err := tx.Exec(
			`UPDATE tracks SET visibility = ?, updated_at = ? WHERE id = ? AND scope = 'personal' AND owner_user_id = ?`,
			visibility, now, id, ownerUserID,
		)
		if err != nil {
			return 0, fmt.Errorf("store: ubah visibilitas %s: %w", id, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: commit visibilitas: %w", err)
	}
	if total > 0 {
		bumpTracksVersion()
	}
	return total, nil
}

// TrackMetadataPatch memuat field metadata opsional untuk pembaruan track Vault Pribadi.
type TrackMetadataPatch struct {
	Title        *string
	Artist       *string
	Album        *string
	AlbumArtist  *string
	TrackNo      *int
	ClearTrackNo bool
}

// testHookBeforeMetadataUpdate dipakai pengujian konkurensi untuk mensinkronkan
// goroutine tepat setelah pembacaan awal dan sebelum SQL UPDATE dijalankan.
var testHookBeforeMetadataUpdate func()

// UpdatePersonalTrackMetadata memperbarui metadata dasar milik ownerUserID saja.
// Track global maupun milik user lain mengembalikan ErrTrackNotFound.
func UpdatePersonalTrackMetadata(db *sql.DB, ownerUserID int64, trackID string, patch TrackMetadataPatch) (*Track, error) {
	if db == nil {
		return nil, errors.New("store: UpdatePersonalTrackMetadata: db nil")
	}
	trackID = strings.TrimSpace(trackID)
	if trackID == "" || ownerUserID <= 0 {
		return nil, ErrTrackNotFound
	}
	cur, err := GetTrack(db, trackID)
	if err != nil {
		return nil, err
	}
	if cur.Scope != TrackScopePersonal || cur.OwnerUserID == nil || *cur.OwnerUserID != ownerUserID {
		return nil, ErrTrackNotFound
	}

	var (
		sets       []string
		args       []any
		hasArtist  bool
		nextArtist string
	)

	if patch.Title != nil {
		v := strings.TrimSpace(*patch.Title)
		if v == "" {
			return nil, fmt.Errorf("%w: title tidak boleh kosong", ErrInvalid)
		}
		if len([]rune(v)) > 300 {
			return nil, fmt.Errorf("%w: title terlalu panjang", ErrInvalid)
		}
		sets = append(sets, "title = ?")
		args = append(args, v)
	}
	if patch.Artist != nil {
		v := strings.TrimSpace(*patch.Artist)
		if v == "" {
			return nil, fmt.Errorf("%w: artist tidak boleh kosong", ErrInvalid)
		}
		if len([]rune(v)) > 300 {
			return nil, fmt.Errorf("%w: artist terlalu panjang", ErrInvalid)
		}
		nextArtist = v
		hasArtist = true
	}
	if patch.Album != nil {
		v := strings.TrimSpace(*patch.Album)
		if len([]rune(v)) > 300 {
			return nil, fmt.Errorf("%w: album terlalu panjang", ErrInvalid)
		}
		sets = append(sets, "album = NULLIF(?, '')")
		args = append(args, v)
	}
	if patch.AlbumArtist != nil {
		v := strings.TrimSpace(*patch.AlbumArtist)
		if len([]rune(v)) > 300 {
			return nil, fmt.Errorf("%w: album_artist terlalu panjang", ErrInvalid)
		}
		sets = append(sets, "album_artist = NULLIF(?, '')")
		args = append(args, v)
	} else if hasArtist {
		// Evaluasi perubahan artist secara atomik terhadap nilai kolom saat UPDATE
		// agar pembaruan paralel tidak meninggalkan album_artist basi, sambil tetap
		// mempertahankan album_artist kompilasi ketika artist tidak berubah.
		sets = append(sets, "album_artist = CASE WHEN artist IS NOT ? THEN NULLIF(?, '') ELSE album_artist END")
		args = append(args, nextArtist, nextArtist)
	}
	if hasArtist {
		sets = append(sets, "artist = ?")
		args = append(args, nextArtist)
	}
	if patch.ClearTrackNo {
		sets = append(sets, "track_no = NULL")
	} else if patch.TrackNo != nil {
		if *patch.TrackNo < 0 || *patch.TrackNo > 9999 {
			return nil, fmt.Errorf("%w: track_no tidak valid", ErrInvalid)
		}
		// Klien lama mengirim track_no=0 bila nomor track tidak diubah; jangan
		// menimpa nilai NULL atau nomor track yang sudah tersimpan.
		if *patch.TrackNo > 0 {
			sets = append(sets, "track_no = ?")
			args = append(args, *patch.TrackNo)
		}
	}

	if len(sets) == 0 {
		return cur, nil
	}

	if hook := testHookBeforeMetadataUpdate; hook != nil {
		hook()
	}

	now := time.Now().Unix()
	sets = append(sets, "updated_at = ?")
	args = append(args, now, trackID, ownerUserID)
	query := `UPDATE tracks SET ` + strings.Join(sets, ", ") + ` WHERE id = ? AND scope = 'personal' AND owner_user_id = ?`
	res, err := db.Exec(query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: update metadata track %s: %w", trackID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTrackNotFound
	}
	bumpTracksVersion()
	return GetTrack(db, trackID)
}

type StorageUsage struct {
	GlobalBytes  int64
	GlobalTracks int64
	VaultBytes   int64
	VaultTracks  int64
	BYOBytes     int64
	BYOTracks    int64
}

func GetStorageUsage(db *sql.DB) (StorageUsage, error) {
	if db == nil {
		return StorageUsage{}, errors.New("store: GetStorageUsage: db nil")
	}
	var u StorageUsage
	err := db.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN scope = 'global' AND storage_id IS NULL THEN size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN scope = 'global' AND storage_id IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN scope = 'personal' AND storage_id IS NULL THEN size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN scope = 'personal' AND storage_id IS NULL THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN storage_id IS NOT NULL THEN size_bytes ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN storage_id IS NOT NULL THEN 1 ELSE 0 END), 0)
		FROM tracks`).Scan(
		&u.GlobalBytes, &u.GlobalTracks,
		&u.VaultBytes, &u.VaultTracks,
		&u.BYOBytes, &u.BYOTracks,
	)
	if err != nil {
		return StorageUsage{}, fmt.Errorf("store: hitung pemakaian storage: %w", err)
	}
	return u, nil
}

// CollabPrimaryArtist returns the lead artist when artist contains an explicit
// collaboration marker or a comma/semicolon list confirmed by a guest in title.
func CollabPrimaryArtist(artist, title string) string {
	ar := strings.TrimSpace(artist)
	if ar == "" {
		return ""
	}
	lowerArtist := strings.ToLower(ar)
	for _, sep := range []string{" feat. ", " feat ", " ft. ", " ft ", " featuring "} {
		if idx := strings.Index(lowerArtist, sep); idx > 0 {
			if lead := strings.TrimSpace(ar[:idx]); lead != "" {
				return lead
			}
		}
	}
	// Only split comma/semicolon lists when title explicitly credits a guest so bands like "Tyler, The Creator" stay intact.
	featPart := extractFeaturedFromTitle(title)
	if featPart == "" {
		return ""
	}
	for _, sep := range []string{", ", "; "} {
		if !strings.Contains(ar, sep) {
			continue
		}
		parts := strings.Split(ar, sep)
		lead := strings.TrimSpace(parts[0])
		if lead == "" {
			continue
		}
		for _, guest := range parts[1:] {
			g := strings.ToLower(strings.TrimSpace(guest))
			if g != "" && containsWholeTerm(featPart, g) {
				return lead
			}
		}
	}
	return ""
}

func extractFeaturedFromTitle(title string) string {
	lowerTitle := strings.ToLower(title)
	for _, marker := range []string{"(feat. ", "[feat. ", "(feat ", "[feat ", " feat. ", "(ft. ", "[ft. ", "(ft ", "[ft ", " ft. ", "(featuring ", "[featuring ", " featuring ", "(with ", "[with "} {
		if idx := strings.Index(lowerTitle, marker); idx >= 0 {
			rest := lowerTitle[idx+len(marker):]
			if end := strings.IndexAny(rest, ")]"); end >= 0 {
				rest = rest[:end]
			}
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func containsWholeTerm(haystack, needle string) bool {
	isWord := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := start == 0 || !isWord(haystack[start-1])
		rightOK := end == len(haystack) || !isWord(haystack[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

// ReconcileCollabAlbumArtist aligns album_artist on collaboration tracks within
// the same scope, owner, and album so feat/collab tracks stay in one album.
func ReconcileCollabAlbumArtist(db *sql.DB, t *Track) error {
	if db == nil || t == nil {
		return nil
	}
	album := strings.TrimSpace(t.Album)
	if album == "" {
		return nil
	}
	scope := t.Scope
	if scope == "" {
		scope = TrackScopeGlobal
	}
	storageKey := ""
	if t.StorageID != nil {
		storageKey = *t.StorageID
	}
	trackID := t.ID
	if trackID == "" && t.Path != "" {
		if t.OwnerUserID != nil {
			_ = db.QueryRow(
				`SELECT id FROM tracks WHERE path = ? AND scope = ? AND owner_user_id = ? AND COALESCE(storage_id, '') = ?`,
				t.Path, scope, *t.OwnerUserID, storageKey,
			).Scan(&trackID)
		} else {
			_ = db.QueryRow(
				`SELECT id FROM tracks WHERE path = ? AND scope = ? AND owner_user_id IS NULL AND COALESCE(storage_id, '') = ?`,
				t.Path, scope, storageKey,
			).Scan(&trackID)
		}
	}

	var (
		rows *sql.Rows
		err  error
	)
	if t.OwnerUserID != nil {
		rows, err = db.Query(`
			SELECT id, title, artist, COALESCE(album_artist, '')
			FROM tracks
			WHERE scope = ? AND owner_user_id = ? AND album = ? COLLATE NOCASE`,
			scope, *t.OwnerUserID, album,
		)
	} else {
		rows, err = db.Query(`
			SELECT id, title, artist, COALESCE(album_artist, '')
			FROM tracks
			WHERE scope = ? AND owner_user_id IS NULL AND album = ? COLLATE NOCASE`,
			scope, album,
		)
	}
	if err != nil {
		return fmt.Errorf("store: baca album untuk rekonsiliasi kolaborasi: %w", err)
	}
	type sibling struct {
		id          string
		title       string
		artist      string
		albumArtist string
	}
	var siblings []sibling
	for rows.Next() {
		var s sibling
		if err := rows.Scan(&s.id, &s.title, &s.artist, &s.albumArtist); err != nil {
			rows.Close()
			return err
		}
		siblings = append(siblings, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	canon := make(map[string]string)
	for _, s := range siblings {
		base := strings.TrimSpace(s.albumArtist)
		if base == "" {
			base = strings.TrimSpace(s.artist)
		}
		if base != "" {
			low := strings.ToLower(base)
			if _, ok := canon[low]; !ok {
				canon[low] = base
			}
		}
	}

	changed := false
	primary := strings.TrimSpace(t.AlbumArtist)
	if primary == "" {
		primary = strings.TrimSpace(t.Artist)
	}
	canUpdateSelf := strings.TrimSpace(t.AlbumArtist) == "" || strings.EqualFold(strings.TrimSpace(t.AlbumArtist), strings.TrimSpace(t.Artist))
	if primary != "" && canUpdateSelf && trackID != "" {
		if lead := CollabPrimaryArtist(t.Artist, t.Title); lead != "" {
			if existing, ok := canon[strings.ToLower(lead)]; ok {
				if res, uerr := db.Exec(
					`UPDATE tracks SET album_artist = ? WHERE id = ? AND (NULLIF(TRIM(COALESCE(album_artist, '')), '') IS NULL OR LOWER(TRIM(album_artist)) = LOWER(TRIM(artist)))`,
					existing, trackID,
				); uerr != nil {
					return uerr
				} else if n, _ := res.RowsAffected(); n > 0 {
					changed = true
				}
				t.AlbumArtist = existing
				primary = existing
			}
		}
	}

	if primary != "" {
		lowPrimary := strings.ToLower(primary)
		for _, s := range siblings {
			if s.id == trackID {
				continue
			}
			aaTrim := strings.TrimSpace(s.albumArtist)
			if aaTrim != "" && !strings.EqualFold(aaTrim, strings.TrimSpace(s.artist)) {
				continue
			}
			lead := CollabPrimaryArtist(s.artist, s.title)
			if lead != "" && strings.ToLower(lead) == lowPrimary {
				if res, uerr := db.Exec(
					`UPDATE tracks SET album_artist = ? WHERE id = ? AND (NULLIF(TRIM(COALESCE(album_artist, '')), '') IS NULL OR LOWER(TRIM(album_artist)) = LOWER(TRIM(artist)))`,
					primary, s.id,
				); uerr != nil {
					return uerr
				} else if n, _ := res.RowsAffected(); n > 0 {
					changed = true
				}
			}
		}
	}
	if changed {
		bumpTracksVersion()
	}
	return nil
}
