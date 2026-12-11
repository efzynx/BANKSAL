package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrPlaylistNotFound menandai playlist tidak ditemukan atau milik user lain.
var ErrPlaylistNotFound = errors.New("store: playlist tidak ditemukan")

// Playlist adalah satu daftar putar milik satu akun.
type Playlist struct {
	ID          string
	UserID      int64
	Name        string
	Description string
	CoverHash   string
	TrackCount  int
	DurationMS  int64
	CreatedAt   int64
	UpdatedAt   int64
}

// CreatePlaylist membuat playlist baru milik userID.
func CreatePlaylist(db *sql.DB, userID int64, name, description string) (*Playlist, error) {
	if db == nil {
		return nil, errors.New("store: CreatePlaylist: db nil")
	}
	name = strings.TrimSpace(name)
	if userID <= 0 || name == "" {
		return nil, fmt.Errorf("%w: nama playlist wajib diisi", ErrInvalid)
	}
	if utf8.RuneCountInString(name) > 100 {
		return nil, fmt.Errorf("%w: nama playlist maksimal 100 karakter", ErrInvalid)
	}
	id, err := newHexID(16)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	desc := strings.TrimSpace(description)
	_, err = db.Exec(
		`INSERT INTO playlists (id, user_id, name, description, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id, userID, name, nullText(desc), now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("store: buat playlist: %w", err)
	}
	return &Playlist{
		ID:          id,
		UserID:      userID,
		Name:        name,
		Description: desc,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

// ListPlaylists mengembalikan seluruh playlist milik userID lengkap dengan
// jumlah track dan total durasi yang masih terlihat oleh user tersebut.
func ListPlaylists(db *sql.DB, userID int64) ([]Playlist, error) {
	if db == nil {
		return nil, errors.New("store: ListPlaylists: db nil")
	}
	rows, err := db.Query(`
		SELECT p.id, p.user_id, p.name, COALESCE(p.description, ''), COALESCE(p.cover_hash, ''),
		       COUNT(pt.track_id), COALESCE(SUM(t.duration_ms), 0), p.created_at, p.updated_at
		FROM playlists p
		LEFT JOIN playlist_tracks pt ON pt.playlist_id = p.id
		LEFT JOIN tracks t ON t.id = pt.track_id
		WHERE p.user_id = ?
		GROUP BY p.id
		ORDER BY p.updated_at DESC, p.created_at DESC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar playlist: %w", err)
	}
	defer rows.Close()
	var out []Playlist
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(
			&p.ID, &p.UserID, &p.Name, &p.Description, &p.CoverHash,
			&p.TrackCount, &p.DurationMS, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan playlist: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlaylist mengambil satu playlist milik userID (isolasi per akun).
func GetPlaylist(db *sql.DB, userID int64, playlistID string) (*Playlist, error) {
	if db == nil {
		return nil, errors.New("store: GetPlaylist: db nil")
	}
	var p Playlist
	err := db.QueryRow(`
		SELECT p.id, p.user_id, p.name, COALESCE(p.description, ''), COALESCE(p.cover_hash, ''),
		       COUNT(pt.track_id), COALESCE(SUM(t.duration_ms), 0), p.created_at, p.updated_at
		FROM playlists p
		LEFT JOIN playlist_tracks pt ON pt.playlist_id = p.id
		LEFT JOIN tracks t ON t.id = pt.track_id
		WHERE p.id = ? AND p.user_id = ?
		GROUP BY p.id`,
		playlistID, userID,
	).Scan(
		&p.ID, &p.UserID, &p.Name, &p.Description, &p.CoverHash,
		&p.TrackCount, &p.DurationMS, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPlaylistNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: baca playlist %s: %w", playlistID, err)
	}
	return &p, nil
}

// UpdatePlaylist memperbarui nama/deskripsi playlist milik userID.
func UpdatePlaylist(db *sql.DB, userID int64, playlistID, name, description string) error {
	if db == nil {
		return errors.New("store: UpdatePlaylist: db nil")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: nama playlist wajib diisi", ErrInvalid)
	}
	res, err := db.Exec(
		`UPDATE playlists SET name = ?, description = ?, updated_at = ?
		 WHERE id = ? AND user_id = ?`,
		name, nullText(strings.TrimSpace(description)), time.Now().Unix(), playlistID, userID,
	)
	if err != nil {
		return fmt.Errorf("store: ubah playlist %s: %w", playlistID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPlaylistNotFound
	}
	return nil
}

// DeletePlaylist menghapus playlist milik userID.
func DeletePlaylist(db *sql.DB, userID int64, playlistID string) error {
	if db == nil {
		return errors.New("store: DeletePlaylist: db nil")
	}
	res, err := db.Exec(`DELETE FROM playlists WHERE id = ? AND user_id = ?`, playlistID, userID)
	if err != nil {
		return fmt.Errorf("store: hapus playlist %s: %w", playlistID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPlaylistNotFound
	}
	return nil
}

// AddPlaylistTrack menambahkan satu track (Global atau Vault Pribadi milik userID)
// ke urutan paling belakang playlist milik userID.
func AddPlaylistTrack(db *sql.DB, userID int64, playlistID, trackID string) error {
	if db == nil {
		return errors.New("store: AddPlaylistTrack: db nil")
	}
	if _, err := GetPlaylist(db, userID, playlistID); err != nil {
		return err
	}
	if _, err := GetTrackVisible(db, trackID, userID); err != nil {
		return err
	}
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var maxPos int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(position), -1) FROM playlist_tracks WHERE playlist_id = ?`,
		playlistID,
	).Scan(&maxPos); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO playlist_tracks (playlist_id, track_id, position, added_at) VALUES (?, ?, ?, ?)`,
		playlistID, trackID, maxPos+1, now,
	); err != nil {
		return fmt.Errorf("store: tambah track ke playlist: %w", err)
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, now, playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

// RemovePlaylistTrack menghapus track pada posisi tertentu di playlist milik userID
// dan merapikan ulang indeks position agar tetap berurutan 0..N-1.
func RemovePlaylistTrack(db *sql.DB, userID int64, playlistID string, position int) error {
	if db == nil {
		return errors.New("store: RemovePlaylistTrack: db nil")
	}
	if _, err := GetPlaylist(db, userID, playlistID); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(
		`DELETE FROM playlist_tracks WHERE playlist_id = ? AND position = ?`,
		playlistID, position,
	); err != nil {
		return err
	}
	// Geser posisi di atasnya turun 1 (memakai offset sementara agar tidak bentrok PK).
	if _, err := tx.Exec(
		`UPDATE playlist_tracks SET position = -(position - 1) WHERE playlist_id = ? AND position > ?`,
		playlistID, position,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE playlist_tracks SET position = -position WHERE playlist_id = ? AND position < 0`,
		playlistID,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, time.Now().Unix(), playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplacePlaylistTracks mengganti seluruh isi track pada playlist milik userID
// dengan urutan trackIDs baru (dipakai OpenSubsonic createPlaylist?playlistId=...).
// Track yang tidak terlihat oleh userID diabaikan secara diam-diam.
func ReplacePlaylistTracks(db *sql.DB, userID int64, playlistID string, trackIDs []string) error {
	if db == nil {
		return errors.New("store: ReplacePlaylistTracks: db nil")
	}
	if _, err := GetPlaylist(db, userID, playlistID); err != nil {
		return err
	}
	visible := make([]string, 0, len(trackIDs))
	for _, tid := range trackIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if _, err := GetTrackVisible(db, tid, userID); err == nil {
			visible = append(visible, tid)
		}
	}
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM playlist_tracks WHERE playlist_id = ?`, playlistID); err != nil {
		return err
	}
	for i, tid := range visible {
		if _, err := tx.Exec(
			`INSERT INTO playlist_tracks (playlist_id, track_id, position, added_at) VALUES (?, ?, ?, ?)`,
			playlistID, tid, i, now,
		); err != nil {
			return fmt.Errorf("store: ganti track playlist: %w", err)
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, now, playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListPlaylistTracks mengembalikan seluruh track di playlist milik userID sesuai
// urutan position, tetap memfilter isolasi keamanan track.
func ListPlaylistTracks(db *sql.DB, userID int64, playlistID string) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: ListPlaylistTracks: db nil")
	}
	if _, err := GetPlaylist(db, userID, playlistID); err != nil {
		return nil, err
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", userID, ScopeAll)
	args := make([]any, 0, 1+len(scopeArgs))
	args = append(args, playlistID)
	args = append(args, scopeArgs...)

	rows, err := db.Query(`
		SELECT `+trackColumnsQualified+`
		FROM playlist_tracks pt
		JOIN tracks ON tracks.id = pt.track_id
		WHERE pt.playlist_id = ? AND `+whereScope+`
		ORDER BY pt.position ASC`, args...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar track playlist %s: %w", playlistID, err)
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan track playlist: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ---- Favorit (Liked Tracks) -----------------------------------------------

// AddFavorite menandai satu track yang terlihat userID sebagai favorit (idempoten).
func AddFavorite(db *sql.DB, userID int64, trackID string) error {
	if db == nil {
		return errors.New("store: AddFavorite: db nil")
	}
	if _, err := GetTrackVisible(db, trackID, userID); err != nil {
		return err
	}
	_, err := db.Exec(
		`INSERT OR IGNORE INTO favorites (user_id, track_id, created_at) VALUES (?, ?, ?)`,
		userID, trackID, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("store: tambah favorit: %w", err)
	}
	return nil
}

// RemoveFavorite menghapus tanda favorit (idempoten).
func RemoveFavorite(db *sql.DB, userID int64, trackID string) error {
	if db == nil {
		return errors.New("store: RemoveFavorite: db nil")
	}
	_, err := db.Exec(`DELETE FROM favorites WHERE user_id = ? AND track_id = ?`, userID, trackID)
	return err
}

// ListFavorites mengembalikan daftar track favorit milik userID, terbaru dulu.
func ListFavorites(db *sql.DB, userID int64, limit, offset int) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: ListFavorites: db nil")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", userID, ScopeAll)
	args := make([]any, 0, 3+len(scopeArgs))
	args = append(args, userID)
	args = append(args, scopeArgs...)
	args = append(args, limit, offset)

	rows, err := db.Query(`
		SELECT `+trackColumnsQualified+`
		FROM favorites f
		JOIN tracks ON tracks.id = f.track_id
		WHERE f.user_id = ? AND `+whereScope+`
		ORDER BY f.created_at DESC
		LIMIT ? OFFSET ?`, args...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar favorit: %w", err)
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan favorit: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ---- Riwayat Putar (Play History / Scrobble) ------------------------------

// PlayEntry adalah satu baris riwayat putar lengkap dengan metadata track.
type PlayEntry struct {
	ID               int64
	Track            Track
	PlayedAt         int64
	DurationPlayedMS int64
	SourceClient     string
}

// RecordPlay mencatat satu pemutaran track yang terlihat oleh userID.
func RecordPlay(db *sql.DB, userID int64, trackID string, durationPlayedMS int64, sourceClient string) error {
	if db == nil {
		return errors.New("store: RecordPlay: db nil")
	}
	if _, err := GetTrackVisible(db, trackID, userID); err != nil {
		return err
	}
	if strings.TrimSpace(sourceClient) == "" {
		sourceClient = "web"
	}
	_, err := db.Exec(
		`INSERT INTO play_history (user_id, track_id, played_at, duration_played_ms, source_client)
		 VALUES (?, ?, ?, ?, ?)`,
		userID, trackID, time.Now().Unix(), durationPlayedMS, sourceClient,
	)
	if err != nil {
		return fmt.Errorf("store: catat riwayat putar: %w", err)
	}
	return nil
}

// ListPlayHistory mengembalikan riwayat putar terbaru milik userID.
func ListPlayHistory(db *sql.DB, userID int64, limit int) ([]PlayEntry, error) {
	if db == nil {
		return nil, errors.New("store: ListPlayHistory: db nil")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", userID, ScopeAll)
	args := make([]any, 0, 2+len(scopeArgs))
	args = append(args, userID)
	args = append(args, scopeArgs...)
	args = append(args, limit)

	rows, err := db.Query(`
		SELECT h.id, h.played_at, h.duration_played_ms, h.source_client, `+trackColumnsQualified+`
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE h.user_id = ? AND `+whereScope+`
		ORDER BY h.played_at DESC, h.id DESC
		LIMIT ?`, args...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar riwayat putar: %w", err)
	}
	defer rows.Close()
	var out []PlayEntry
	for rows.Next() {
		var (
			entry                 PlayEntry
			trackNo, discNo, year sql.NullInt64
			ownerID               sql.NullInt64
			storageID             sql.NullString
			lyricsSynced          int
		)
		if err := rows.Scan(
			&entry.ID, &entry.PlayedAt, &entry.DurationPlayedMS, &entry.SourceClient,
			&entry.Track.ID, &entry.Track.Path, &entry.Track.Title, &entry.Track.Artist,
			&entry.Track.Album, &entry.Track.AlbumArtist,
			&trackNo, &discNo, &year, &entry.Track.DurationMS, &entry.Track.Codec,
			&entry.Track.SampleRate, &entry.Track.BitDepth, &entry.Track.Channels,
			&entry.Track.Bitrate, &entry.Track.SizeBytes,
			&entry.Track.ContentHash, &entry.Track.CoverHash, &entry.Track.ISRC,
			&entry.Track.Scope, &ownerID, &storageID, &entry.Track.LyricsText, &lyricsSynced,
			&entry.Track.AddedAt, &entry.Track.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan riwayat putar: %w", err)
		}
		entry.Track.TrackNo = int(trackNo.Int64)
		entry.Track.DiscNo = int(discNo.Int64)
		entry.Track.Year = int(year.Int64)
		if ownerID.Valid {
			v := ownerID.Int64
			entry.Track.OwnerUserID = &v
		}
		if storageID.Valid {
			v := storageID.String
			entry.Track.StorageID = &v
		}
		entry.Track.LyricsSynced = lyricsSynced != 0
		out = append(out, entry)
	}
	return out, rows.Err()
}
