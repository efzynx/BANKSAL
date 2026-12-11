package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// AlbumSummary adalah ringkasan satu album yang terlihat oleh satu akun.
type AlbumSummary struct {
	Album      string
	Artist     string
	Year       int
	CoverHash  string
	TrackCount int
	DurationMS int64
	Scope      string
	AddedAt    int64
}

// ArtistSummary adalah ringkasan satu artis yang terlihat oleh satu akun.
type ArtistSummary struct {
	Artist     string
	AlbumCount int
	TrackCount int
	CoverHash  string
}

// ListAlbumsScoped mengelompokkan track yang terlihat viewerUserID per album
// (memakai album_artist bila ada, selain itu artist).
func ListAlbumsScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, q, sortBy string, limit, offset int) ([]AlbumSummary, int, error) {
	if db == nil {
		return nil, 0, errors.New("store: ListAlbumsScoped: db nil")
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	conds := []string{whereScope}
	if qq := strings.TrimSpace(q); qq != "" {
		like := "%" + qq + "%"
		conds = append(conds, `(COALESCE(tracks.album, '') LIKE ? COLLATE NOCASE OR tracks.artist LIKE ? COLLATE NOCASE OR COALESCE(tracks.album_artist, '') LIKE ? COLLATE NOCASE)`)
		args = append(args, like, like, like)
	}
	whereSQL := " WHERE " + strings.Join(conds, " AND ")

	const groupExpr = `COALESCE(NULLIF(tracks.album, ''), 'Single / Tanpa Album'), COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`

	var total int
	countSQL := `SELECT COUNT(*) FROM (SELECT 1 FROM tracks` + whereSQL + ` GROUP BY ` + groupExpr + `)`
	if err := db.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: hitung album: %w", err)
	}

	orderSQL := ` ORDER BY MAX(tracks.added_at) DESC, album_name COLLATE NOCASE ASC`
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "name", "album":
		orderSQL = ` ORDER BY album_name COLLATE NOCASE ASC, artist_name COLLATE NOCASE ASC`
	case "artist":
		orderSQL = ` ORDER BY artist_name COLLATE NOCASE ASC, album_name COLLATE NOCASE ASC`
	case "year":
		orderSQL = ` ORDER BY MAX(COALESCE(tracks.year, 0)) DESC, album_name COLLATE NOCASE ASC`
	}

	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	qArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := db.Query(`
		SELECT
			COALESCE(NULLIF(tracks.album, ''), 'Single / Tanpa Album') AS album_name,
			COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist) AS artist_name,
			MAX(COALESCE(tracks.year, 0)),
			COALESCE(MAX(tracks.cover_hash), ''),
			COUNT(*),
			COALESCE(SUM(tracks.duration_ms), 0),
			CASE WHEN MIN(tracks.scope) = MAX(tracks.scope) THEN MIN(tracks.scope) ELSE 'mixed' END,
			MAX(tracks.added_at)
		FROM tracks`+whereSQL+`
		GROUP BY `+groupExpr+orderSQL+`
		LIMIT ? OFFSET ?`, qArgs...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("store: daftar album: %w", err)
	}
	defer rows.Close()

	out := make([]AlbumSummary, 0, limit)
	for rows.Next() {
		var a AlbumSummary
		if err := rows.Scan(
			&a.Album, &a.Artist, &a.Year, &a.CoverHash,
			&a.TrackCount, &a.DurationMS, &a.Scope, &a.AddedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("store: scan album: %w", err)
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// ListArtistsScoped mengelompokkan track yang terlihat viewerUserID per artis.
func ListArtistsScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, q string, limit, offset int) ([]ArtistSummary, int, error) {
	if db == nil {
		return nil, 0, errors.New("store: ListArtistsScoped: db nil")
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	conds := []string{whereScope}
	if qq := strings.TrimSpace(q); qq != "" {
		like := "%" + qq + "%"
		conds = append(conds, `(COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist) LIKE ? COLLATE NOCASE)`)
		args = append(args, like)
	}
	whereSQL := " WHERE " + strings.Join(conds, " AND ")
	const artistExpr = `COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`

	var total int
	countSQL := `SELECT COUNT(*) FROM (SELECT 1 FROM tracks` + whereSQL + ` GROUP BY ` + artistExpr + `)`
	if err := db.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: hitung artis: %w", err)
	}

	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	qArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := db.Query(`
		SELECT
			`+artistExpr+` AS artist_name,
			COUNT(DISTINCT COALESCE(NULLIF(tracks.album, ''), 'Single / Tanpa Album')),
			COUNT(*),
			COALESCE(MAX(tracks.cover_hash), '')
		FROM tracks`+whereSQL+`
		GROUP BY `+artistExpr+`
		ORDER BY artist_name COLLATE NOCASE ASC
		LIMIT ? OFFSET ?`, qArgs...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("store: daftar artis: %w", err)
	}
	defer rows.Close()

	out := make([]ArtistSummary, 0, limit)
	for rows.Next() {
		var a ArtistSummary
		if err := rows.Scan(&a.Artist, &a.AlbumCount, &a.TrackCount, &a.CoverHash); err != nil {
			return nil, 0, fmt.Errorf("store: scan artis: %w", err)
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// FavoriteIDSet mengembalikan himpunan trackID yang sudah difavoritkan userID
// dari daftar ids yang diminta (1 query per halaman, tanpa N+1).
func FavoriteIDSet(db *sql.DB, userID int64, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if db == nil || userID <= 0 || len(ids) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, 1+len(ids))
	args = append(args, userID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := db.Query(`SELECT track_id FROM favorites WHERE user_id = ? AND track_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: cek favorit: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
