package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// DefaultAlbumLabel adalah nama pengelompokan untuk track tanpa tag album.
const DefaultAlbumLabel = "Single / Tanpa Album"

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

// ListAllArtistsScoped mengembalikan seluruh daftar artis yang terlihat viewerUserID
// hingga batas maksimum (dipakai OpenSubsonic getArtists/getIndexes).
func ListAllArtistsScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, limit int) ([]ArtistSummary, error) {
	if db == nil {
		return nil, errors.New("store: ListAllArtistsScoped: db nil")
	}
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	const artistExpr = `COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`
	qArgs := append(append([]any(nil), args...), limit)
	rows, err := db.Query(`
		SELECT
			`+artistExpr+` AS artist_name,
			COUNT(DISTINCT COALESCE(NULLIF(tracks.album, ''), '`+DefaultAlbumLabel+`')),
			COUNT(*),
			COALESCE(MAX(tracks.cover_hash), '')
		FROM tracks
		WHERE `+whereScope+`
		GROUP BY `+artistExpr+`
		ORDER BY artist_name COLLATE NOCASE ASC
		LIMIT ?`, qArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar semua artis: %w", err)
	}
	defer rows.Close()
	var out []ArtistSummary
	for rows.Next() {
		var a ArtistSummary
		if err := rows.Scan(&a.Artist, &a.AlbumCount, &a.TrackCount, &a.CoverHash); err != nil {
			return nil, fmt.Errorf("store: scan semua artis: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAlbumsByArtistScoped mengembalikan seluruh album untuk satu nama artis
// yang terlihat viewerUserID.
func ListAlbumsByArtistScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, artist string) ([]AlbumSummary, error) {
	if db == nil {
		return nil, errors.New("store: ListAlbumsByArtistScoped: db nil")
	}
	artist = strings.TrimSpace(artist)
	if artist == "" {
		return nil, nil
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	const artistExpr = `COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`
	const albumExpr = `COALESCE(NULLIF(tracks.album, ''), '` + DefaultAlbumLabel + `')`

	qArgs := append(append([]any(nil), args...), artist)
	rows, err := db.Query(`
		SELECT
			`+albumExpr+` AS album_name,
			`+artistExpr+` AS artist_name,
			MAX(COALESCE(tracks.year, 0)),
			COALESCE(MAX(tracks.cover_hash), ''),
			COUNT(*),
			COALESCE(SUM(tracks.duration_ms), 0),
			CASE WHEN MIN(tracks.scope) = MAX(tracks.scope) THEN MIN(tracks.scope) ELSE 'mixed' END,
			MAX(tracks.added_at)
		FROM tracks
		WHERE `+whereScope+` AND `+artistExpr+` = ? COLLATE NOCASE
		GROUP BY `+albumExpr+`, `+artistExpr+`
		ORDER BY MAX(COALESCE(tracks.year, 0)) DESC, album_name COLLATE NOCASE ASC`, qArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar album artis %s: %w", artist, err)
	}
	defer rows.Close()
	var out []AlbumSummary
	for rows.Next() {
		var a AlbumSummary
		if err := rows.Scan(
			&a.Album, &a.Artist, &a.Year, &a.CoverHash,
			&a.TrackCount, &a.DurationMS, &a.Scope, &a.AddedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan album artis: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAlbumTracksScoped mengembalikan seluruh track dalam satu album+artis yang
// cocok dengan pengelompokan ListAlbumsScoped (termasuk label album kosong).
func ListAlbumTracksScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, artist, album string) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: ListAlbumTracksScoped: db nil")
	}
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	if artist == "" || album == "" {
		return nil, nil
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	const artistExpr = `COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`
	const albumExpr = `COALESCE(NULLIF(tracks.album, ''), '` + DefaultAlbumLabel + `')`

	qArgs := append(append([]any(nil), args...), artist, album)
	rows, err := db.Query(`
		SELECT `+trackColumnsQualified+`
		FROM tracks
		WHERE `+whereScope+` AND `+artistExpr+` = ? COLLATE NOCASE AND `+albumExpr+` = ? COLLATE NOCASE
		ORDER BY tracks.disc_no ASC, tracks.track_no ASC, tracks.title COLLATE NOCASE ASC`, qArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar track album: %w", err)
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan track album: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListAlbumsSubsonic mengembalikan daftar album untuk endpoint OpenSubsonic
// getAlbumList / getAlbumList2 dengan beragam tipe pengurutan.
func ListAlbumsSubsonic(db *sql.DB, viewerUserID int64, scope ScopeFilter, listType string, fromYear, toYear, limit, offset int) ([]AlbumSummary, error) {
	if db == nil {
		return nil, errors.New("store: ListAlbumsSubsonic: db nil")
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}

	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	const artistExpr = `COALESCE(NULLIF(tracks.album_artist, ''), tracks.artist)`
	const albumExpr = `COALESCE(NULLIF(tracks.album, ''), '` + DefaultAlbumLabel + `')`
	const groupExpr = albumExpr + `, ` + artistExpr

	joinSQL := ""
	conds := []string{whereScope}
	orderSQL := ` ORDER BY MAX(tracks.added_at) DESC, album_name COLLATE NOCASE ASC`

	switch strings.ToLower(strings.TrimSpace(listType)) {
	case "alphabeticalbyname":
		orderSQL = ` ORDER BY album_name COLLATE NOCASE ASC, artist_name COLLATE NOCASE ASC`
	case "alphabeticalbyartist":
		orderSQL = ` ORDER BY artist_name COLLATE NOCASE ASC, album_name COLLATE NOCASE ASC`
	case "random":
		orderSQL = ` ORDER BY RANDOM()`
	case "starred":
		joinSQL = ` JOIN favorites f ON f.track_id = tracks.id AND f.user_id = ?`
		args = append([]any{viewerUserID}, args...)
		orderSQL = ` ORDER BY MAX(f.created_at) DESC, album_name COLLATE NOCASE ASC`
	case "recent":
		joinSQL = ` JOIN (SELECT track_id, MAX(played_at) AS last_played FROM play_history WHERE user_id = ? GROUP BY track_id) h ON h.track_id = tracks.id`
		args = append([]any{viewerUserID}, args...)
		orderSQL = ` ORDER BY MAX(h.last_played) DESC, album_name COLLATE NOCASE ASC`
	case "frequent":
		joinSQL = ` JOIN (SELECT track_id, COUNT(*) AS play_count, MAX(played_at) AS last_played FROM play_history WHERE user_id = ? GROUP BY track_id) h ON h.track_id = tracks.id`
		args = append([]any{viewerUserID}, args...)
		orderSQL = ` ORDER BY SUM(h.play_count) DESC, MAX(h.last_played) DESC`
	case "byyear":
		if fromYear > 0 && toYear > 0 {
			lo, hi := fromYear, toYear
			desc := false
			if fromYear > toYear {
				lo, hi = toYear, fromYear
				desc = true
			}
			conds = append(conds, `COALESCE(tracks.year, 0) BETWEEN ? AND ?`)
			args = append(args, lo, hi)
			if desc {
				orderSQL = ` ORDER BY MAX(COALESCE(tracks.year, 0)) DESC, album_name COLLATE NOCASE ASC`
			} else {
				orderSQL = ` ORDER BY MAX(COALESCE(tracks.year, 0)) ASC, album_name COLLATE NOCASE ASC`
			}
		} else {
			orderSQL = ` ORDER BY MAX(COALESCE(tracks.year, 0)) DESC, album_name COLLATE NOCASE ASC`
		}
	default: // newest, highest, byGenre, dll.
		orderSQL = ` ORDER BY MAX(tracks.added_at) DESC, album_name COLLATE NOCASE ASC`
	}

	qArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := db.Query(`
		SELECT
			`+albumExpr+` AS album_name,
			`+artistExpr+` AS artist_name,
			MAX(COALESCE(tracks.year, 0)),
			COALESCE(MAX(tracks.cover_hash), ''),
			COUNT(DISTINCT tracks.id),
			COALESCE(SUM(tracks.duration_ms), 0),
			CASE WHEN MIN(tracks.scope) = MAX(tracks.scope) THEN MIN(tracks.scope) ELSE 'mixed' END,
			MAX(tracks.added_at)
		FROM tracks`+joinSQL+`
		WHERE `+strings.Join(conds, " AND ")+`
		GROUP BY `+groupExpr+orderSQL+`
		LIMIT ? OFFSET ?`, qArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar album subsonic (%s): %w", listType, err)
	}
	defer rows.Close()
	var out []AlbumSummary
	for rows.Next() {
		var a AlbumSummary
		if err := rows.Scan(
			&a.Album, &a.Artist, &a.Year, &a.CoverHash,
			&a.TrackCount, &a.DurationMS, &a.Scope, &a.AddedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan album subsonic: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListRandomTracksScoped mengembalikan daftar track acak yang terlihat viewerUserID.
func ListRandomTracksScoped(db *sql.DB, viewerUserID int64, scope ScopeFilter, fromYear, toYear, limit int) ([]Track, error) {
	if db == nil {
		return nil, errors.New("store: ListRandomTracksScoped: db nil")
	}
	if limit <= 0 {
		limit = 10
	} else if limit > 500 {
		limit = 500
	}
	whereScope, args := scopeWhereClause("tracks", viewerUserID, scope)
	conds := []string{whereScope}
	if fromYear > 0 {
		conds = append(conds, `COALESCE(tracks.year, 0) >= ?`)
		args = append(args, fromYear)
	}
	if toYear > 0 {
		conds = append(conds, `COALESCE(tracks.year, 0) <= ?`)
		args = append(args, toYear)
	}
	qArgs := append(append([]any(nil), args...), limit)
	rows, err := db.Query(`
		SELECT `+trackColumnsQualified+`
		FROM tracks
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY RANDOM()
		LIMIT ?`, qArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar track acak: %w", err)
	}
	defer rows.Close()
	var out []Track
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan track acak: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// CoverVisibleTo memastikan hash sampul dirujuk minimal satu track yang terlihat
// oleh viewerUserID sehingga sampul album Vault Pribadi tidak bisa ditebak akun lain.
func CoverVisibleTo(db *sql.DB, viewerUserID int64, coverHash string) (bool, error) {
	if db == nil || strings.TrimSpace(coverHash) == "" {
		return false, nil
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", viewerUserID, ScopeAll)
	args := make([]any, 0, 1+len(scopeArgs))
	args = append(args, strings.TrimSpace(coverHash))
	args = append(args, scopeArgs...)
	var exists int
	err := db.QueryRow(
		`SELECT 1 FROM tracks WHERE tracks.cover_hash = ? AND `+whereScope+` LIMIT 1`,
		args...,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: cek visibilitas sampul: %w", err)
	}
	return exists == 1, nil
}
