package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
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

// PlaylistTrackEntry menyimpan satu baris playlist beserta posisi persistennya di DB.
type PlaylistTrackEntry struct {
	Position int
	Track    Track
}

type prefixScanner struct {
	s      scanner
	prefix []any
}

func (p prefixScanner) Scan(dest ...any) error {
	all := make([]any, 0, len(p.prefix)+len(dest))
	all = append(all, p.prefix...)
	all = append(all, dest...)
	return p.s.Scan(all...)
}

// ListPlaylistTrackEntries mengembalikan seluruh track yang terlihat userID beserta
// posisi persisten pt.position masing-masing (agar penghapusan tidak meleset ketika
// ada track lain yang tersembunyi karena berubah menjadi privat).
func ListPlaylistTrackEntries(db *sql.DB, userID int64, playlistID string) ([]PlaylistTrackEntry, error) {
	if db == nil {
		return nil, errors.New("store: ListPlaylistTrackEntries: db nil")
	}
	if _, err := GetPlaylist(db, userID, playlistID); err != nil {
		return nil, err
	}
	whereScope, scopeArgs := scopeWhereClause("tracks", userID, ScopeAll)
	args := make([]any, 0, 1+len(scopeArgs))
	args = append(args, playlistID)
	args = append(args, scopeArgs...)

	rows, err := db.Query(`
		SELECT pt.position, `+trackColumnsQualified+`
		FROM playlist_tracks pt
		JOIN tracks ON tracks.id = pt.track_id
		WHERE pt.playlist_id = ? AND `+whereScope+`
		ORDER BY pt.position ASC`, args...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar track playlist %s: %w", playlistID, err)
	}
	defer rows.Close()
	var out []PlaylistTrackEntry
	for rows.Next() {
		var pos int
		t, err := scanTrack(prefixScanner{s: rows, prefix: []any{&pos}})
		if err != nil {
			return nil, fmt.Errorf("store: scan track playlist: %w", err)
		}
		out = append(out, PlaylistTrackEntry{Position: pos, Track: *t})
	}
	return out, rows.Err()
}

// ListPlaylistTracks mengembalikan seluruh track di playlist milik userID sesuai
// urutan position, tetap memfilter isolasi keamanan track.
func ListPlaylistTracks(db *sql.DB, userID int64, playlistID string) ([]Track, error) {
	entries, err := ListPlaylistTrackEntries(db, userID, playlistID)
	if err != nil {
		return nil, err
	}
	out := make([]Track, len(entries))
	for i, e := range entries {
		out[i] = e.Track
	}
	return out, nil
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
			&entry.Track.Scope, &entry.Track.Visibility, &ownerID, &storageID, &entry.Track.LyricsText, &lyricsSynced,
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

// TopArtistStat merangkum jumlah putar per artis sepanjang waktu.
type TopArtistStat struct {
	Artist string
	Plays  int64
	Ratio  float64
}

// StatsPeriod menentukan rentang waktu agregasi statistik mendengarkan.
type StatsPeriod string

const (
	StatsPeriodAll   StatsPeriod = "all"
	StatsPeriodDay   StatsPeriod = "day"
	StatsPeriodWeek  StatsPeriod = "week"
	StatsPeriodMonth StatsPeriod = "month"
	StatsPeriodYear  StatsPeriod = "year"
)

// NormalizeStatsPeriod memetakan parameter query period ke nilai sah (default "all").
func NormalizeStatsPeriod(raw string) StatsPeriod {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "day", "daily", "harian", "24h":
		return StatsPeriodDay
	case "week", "weekly", "mingguan", "7d":
		return StatsPeriodWeek
	case "month", "monthly", "bulanan", "30d":
		return StatsPeriodMonth
	case "year", "yearly", "tahunan", "12m":
		return StatsPeriodYear
	default:
		return StatsPeriodAll
	}
}

// ListeningChartPoint adalah satu titik/batang grafik aktivitas mendengarkan.
type ListeningChartPoint struct {
	Key           string
	Label         string
	Plays         int64
	ListenMS      int64
	HiResPlays    int64
	HiResListenMS int64
}

// TopSongStat merangkum jumlah putar per lagu.
type TopSongStat struct {
	Track Track
	Plays int64
}

// UserListeningStats adalah agregasi penuh riwayat putar userID (tanpa batas 200).
type UserListeningStats struct {
	Period         StatsPeriod
	TotalPlays     int64
	UniqueTracks   int64
	TotalListenMS  int64
	UniqueArtists  int64
	HiResPct       int
	TopAlbum       string
	TopAlbumArtist string
	TopAlbumPlays  int64
	TopArtists     []TopArtistStat
	TopSongs       []TopSongStat
	Series         []ListeningChartPoint
}

// GetUserListeningStats menghitung statistik mendengar sepanjang waktu milik userID
// langsung melalui agregasi SQL pada tabel play_history (tanpa batas 200 entri).
func GetUserListeningStats(db *sql.DB, userID int64, topLimit int) (*UserListeningStats, error) {
	return GetUserListeningStatsForPeriod(db, userID, topLimit, StatsPeriodAll, 0, time.Now())
}

// ResolveStatsLocation mengubah nama zona waktu IANA (mis. "Asia/Jakarta",
// "America/New_York") menjadi *time.Location yang sadar DST. Bila kosong atau
// tidak valid, jatuh ke offset tetap tzOffsetMinutes (-720..840).
func ResolveStatsLocation(tzName string, tzOffsetMinutes int) *time.Location {
	tzName = strings.TrimSpace(tzName)
	if tzName != "" && len(tzName) <= 64 && !strings.EqualFold(tzName, "local") {
		if loc, err := time.LoadLocation(tzName); err == nil && loc != nil {
			return loc
		}
	}
	if tzOffsetMinutes < -720 {
		tzOffsetMinutes = -720
	} else if tzOffsetMinutes > 840 {
		tzOffsetMinutes = 840
	}
	return time.FixedZone("client", tzOffsetMinutes*60)
}

// GetUserListeningStatsForPeriod menghitung statistik mendengar serta deret waktu
// grafik untuk periode all/day/week/month/year dengan offset zona waktu klien (menit).
func GetUserListeningStatsForPeriod(
	db *sql.DB,
	userID int64,
	topLimit int,
	period StatsPeriod,
	tzOffsetMinutes int,
	now time.Time,
) (*UserListeningStats, error) {
	loc := ResolveStatsLocation("", tzOffsetMinutes)
	return GetUserListeningStatsForPeriodInLocation(db, userID, topLimit, period, loc, now)
}

// GetUserListeningStatsForPeriodInLocation menghitung statistik mendengar serta
// deret waktu grafik untuk periode all/day/week/month/year pada *time.Location
// klien (mendukung zona IANA dengan transisi DST historis maupun offset tetap).
func GetUserListeningStatsForPeriodInLocation(
	db *sql.DB,
	userID int64,
	topLimit int,
	period StatsPeriod,
	loc *time.Location,
	now time.Time,
) (*UserListeningStats, error) {
	if db == nil {
		return nil, errors.New("store: GetUserListeningStats: db nil")
	}
	if topLimit <= 0 || topLimit > 50 {
		topLimit = 10
	}
	period = NormalizeStatsPeriod(string(period))
	if loc == nil {
		loc = time.UTC
	}
	if now.IsZero() {
		now = time.Now()
	}

	nowLocal := now.In(loc)

	var (
		startUnix    int64
		endUnix      int64
		hasRange     bool
		bucketLayout string
		series       []ListeningChartPoint
		bucketIndex  map[string]int
	)

	y, m, d := nowLocal.Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	switch period {
	case StatsPeriodDay:
		hasRange = true
		startUnix = todayStart.Unix()
		endUnix = todayStart.AddDate(0, 0, 1).Unix()
		bucketLayout = "2006-01-02T15"
		series = make([]ListeningChartPoint, 24)
		bucketIndex = make(map[string]int, 24)
		for i := 0; i < 24; i++ {
			key := fmt.Sprintf("%04d-%02d-%02dT%02d", y, int(m), d, i)
			series[i] = ListeningChartPoint{Key: key, Label: fmt.Sprintf("%02d", i)}
			bucketIndex[key] = i
		}
	case StatsPeriodWeek:
		hasRange = true
		start := todayStart.AddDate(0, 0, -6)
		startUnix = start.Unix()
		endUnix = todayStart.AddDate(0, 0, 1).Unix()
		bucketLayout = "2006-01-02"
		series = make([]ListeningChartPoint, 7)
		bucketIndex = make(map[string]int, 7)
		for i := 0; i < 7; i++ {
			t := start.AddDate(0, 0, i)
			key := t.Format("2006-01-02")
			series[i] = ListeningChartPoint{Key: key, Label: t.Format("Mon")}
			bucketIndex[key] = i
		}
	case StatsPeriodMonth:
		hasRange = true
		start := todayStart.AddDate(0, 0, -29)
		startUnix = start.Unix()
		endUnix = todayStart.AddDate(0, 0, 1).Unix()
		bucketLayout = "2006-01-02"
		series = make([]ListeningChartPoint, 30)
		bucketIndex = make(map[string]int, 30)
		for i := 0; i < 30; i++ {
			t := start.AddDate(0, 0, i)
			key := t.Format("2006-01-02")
			series[i] = ListeningChartPoint{Key: key, Label: t.Format("02")}
			bucketIndex[key] = i
		}
	case StatsPeriodYear:
		hasRange = true
		thisMonthStart := time.Date(y, m, 1, 0, 0, 0, 0, loc)
		start := thisMonthStart.AddDate(0, -11, 0)
		startUnix = start.Unix()
		endUnix = thisMonthStart.AddDate(0, 1, 0).Unix()
		bucketLayout = "2006-01"
		series = make([]ListeningChartPoint, 12)
		bucketIndex = make(map[string]int, 12)
		for i := 0; i < 12; i++ {
			t := start.AddDate(0, i, 0)
			key := t.Format("2006-01")
			series[i] = ListeningChartPoint{Key: key, Label: t.Format("Jan")}
			bucketIndex[key] = i
		}
	}

	whereScope, scopeArgs := scopeWhereClause("tracks", userID, ScopeAll)
	whereClause := "h.user_id = ?"
	baseArgs := make([]any, 0, 3+len(scopeArgs))
	baseArgs = append(baseArgs, userID)
	if hasRange {
		whereClause += " AND h.played_at >= ? AND h.played_at < ?"
		baseArgs = append(baseArgs, startUnix, endUnix)
	}
	whereClause += " AND " + whereScope
	baseArgs = append(baseArgs, scopeArgs...)

	const hiResExpr = `CASE
				WHEN LOWER(TRIM(COALESCE(tracks.codec, ''))) IN ('', 'flac', 'alac', 'wav', 'aiff', 'aif', 'dsd', 'dsf', 'dff', 'pcm')
				     AND (COALESCE(tracks.bit_depth, 0) > 16 OR COALESCE(tracks.sample_rate, 0) > 48000)
				THEN 1 ELSE 0 END`

	var (
		totalPlays    int64
		uniqueTracks  int64
		totalListenMS int64
		uniqueArtists int64
		hiResPlays    int64
	)
	err := db.QueryRow(`
		SELECT
			COUNT(*),
			COUNT(DISTINCT h.track_id),
			COALESCE(SUM(CASE WHEN h.duration_played_ms > 0 THEN h.duration_played_ms ELSE COALESCE(tracks.duration_ms, 0) END), 0),
			COUNT(DISTINCT LOWER(TRIM(CASE WHEN COALESCE(tracks.artist, '') = '' THEN 'Unknown Artist' ELSE tracks.artist END))),
			COALESCE(SUM(`+hiResExpr+`), 0)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereClause, baseArgs...,
	).Scan(&totalPlays, &uniqueTracks, &totalListenMS, &uniqueArtists, &hiResPlays)
	if err != nil {
		return nil, fmt.Errorf("store: agregasi statistik putar: %w", err)
	}

	stats := &UserListeningStats{
		Period:        period,
		TotalPlays:    totalPlays,
		UniqueTracks:  uniqueTracks,
		TotalListenMS: totalListenMS,
		UniqueArtists: uniqueArtists,
		TopAlbum:      "—",
		Series:        series,
	}
	if totalPlays == 0 {
		return stats, nil
	}
	stats.HiResPct = int((hiResPlays * 100) / totalPlays)

	// Agregasi deret waktu grafik bila periode tertentu diminta.
	// Mengelompokkan per slot 15 menit (900s) di SQL lalu memetakan tiap slot ke
	// zona waktu klien di Go agar transisi DST historis (mis. America/New_York)
	// maupun offset 30/45 menit tetap 100% akurat tanpa memuat baris mentah.
	if hasRange && len(series) > 0 {
		const durExpr = `CASE WHEN h.duration_played_ms > 0 THEN h.duration_played_ms ELSE COALESCE(tracks.duration_ms, 0) END`
		sRows, err := db.Query(`
			SELECT
				CAST(h.played_at / 900 AS INTEGER) AS slot_15m,
				COUNT(*),
				COALESCE(SUM(`+durExpr+`), 0),
				COALESCE(SUM(`+hiResExpr+`), 0),
				COALESCE(SUM(CASE WHEN (`+hiResExpr+`) = 1 THEN (`+durExpr+`) ELSE 0 END), 0)
			FROM play_history h
			JOIN tracks ON tracks.id = h.track_id
			WHERE `+whereClause+`
			GROUP BY slot_15m`, baseArgs...,
		)
		if err != nil {
			return nil, fmt.Errorf("store: agregasi deret waktu statistik: %w", err)
		}
		defer sRows.Close()
		for sRows.Next() {
			var (
				slot15m       int64
				plays         int64
				listenMS      int64
				hiResCount    int64
				hiResListenMS int64
			)
			if err := sRows.Scan(&slot15m, &plays, &listenMS, &hiResCount, &hiResListenMS); err != nil {
				return nil, fmt.Errorf("store: scan deret waktu statistik: %w", err)
			}
			key := time.Unix(slot15m*900, 0).In(loc).Format(bucketLayout)
			if idx, ok := bucketIndex[key]; ok {
				stats.Series[idx].Plays += plays
				stats.Series[idx].ListenMS += listenMS
				stats.Series[idx].HiResPlays += hiResCount
				stats.Series[idx].HiResListenMS += hiResListenMS
			}
		}
		if err := sRows.Err(); err != nil {
			return nil, err
		}
	}

	// Album terfavorit
	var (
		albName   string
		albArtist string
		albPlays  int64
	)
	albErr := db.QueryRow(`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.album, '')) = '' THEN 'Single / Tanpa Album' ELSE TRIM(tracks.album) END AS alb_disp,
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereClause+`
		GROUP BY LOWER(art_disp), LOWER(alb_disp)
		ORDER BY cnt DESC, alb_disp COLLATE NOCASE ASC
		LIMIT 1`, baseArgs...,
	).Scan(&albName, &albArtist, &albPlays)
	if albErr == nil {
		stats.TopAlbum = albName
		stats.TopAlbumArtist = albArtist
		stats.TopAlbumPlays = albPlays
	}

	// Artis teratas
	artArgs := append(append([]any{}, baseArgs...), topLimit)
	artRows, err := db.Query(`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereClause+`
		GROUP BY LOWER(art_disp)
		ORDER BY cnt DESC, art_disp COLLATE NOCASE ASC
		LIMIT ?`, artArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: top artists: %w", err)
	}
	defer artRows.Close()
	var maxArt int64
	for artRows.Next() {
		var a TopArtistStat
		if err := artRows.Scan(&a.Artist, &a.Plays); err != nil {
			return nil, fmt.Errorf("store: scan top artist: %w", err)
		}
		if a.Plays > maxArt {
			maxArt = a.Plays
		}
		stats.TopArtists = append(stats.TopArtists, a)
	}
	if err := artRows.Err(); err != nil {
		return nil, err
	}
	if maxArt > 0 {
		for i := range stats.TopArtists {
			stats.TopArtists[i].Ratio = float64(stats.TopArtists[i].Plays) / float64(maxArt)
		}
	}

	// Lagu teratas
	songArgs := append(append([]any{}, baseArgs...), topLimit)
	songRows, err := db.Query(`
		SELECT COUNT(*) AS cnt, `+trackColumnsQualified+`
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereClause+`
		GROUP BY tracks.id
		ORDER BY cnt DESC, tracks.title COLLATE NOCASE ASC
		LIMIT ?`, songArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: top songs: %w", err)
	}
	defer songRows.Close()
	for songRows.Next() {
		var (
			item                  TopSongStat
			trackNo, discNo, year sql.NullInt64
			ownerID               sql.NullInt64
			storageID             sql.NullString
			lyricsSynced          int
		)
		if err := songRows.Scan(
			&item.Plays,
			&item.Track.ID, &item.Track.Path, &item.Track.Title, &item.Track.Artist,
			&item.Track.Album, &item.Track.AlbumArtist,
			&trackNo, &discNo, &year, &item.Track.DurationMS, &item.Track.Codec,
			&item.Track.SampleRate, &item.Track.BitDepth, &item.Track.Channels,
			&item.Track.Bitrate, &item.Track.SizeBytes,
			&item.Track.ContentHash, &item.Track.CoverHash, &item.Track.ISRC,
			&item.Track.Scope, &item.Track.Visibility, &ownerID, &storageID, &item.Track.LyricsText, &lyricsSynced,
			&item.Track.AddedAt, &item.Track.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan top song: %w", err)
		}
		item.Track.TrackNo = int(trackNo.Int64)
		item.Track.DiscNo = int(discNo.Int64)
		item.Track.Year = int(year.Int64)
		if ownerID.Valid {
			v := ownerID.Int64
			item.Track.OwnerUserID = &v
		}
		if storageID.Valid {
			v := storageID.String
			item.Track.StorageID = &v
		}
		item.Track.LyricsSynced = lyricsSynced != 0
		stats.TopSongs = append(stats.TopSongs, item)
	}
	if err := songRows.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}
