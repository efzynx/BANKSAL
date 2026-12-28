package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TopAlbumStat summarizes playback counts and listen time per album.
type TopAlbumStat struct {
	Album    string
	Artist   string
	Plays    int64
	ListenMS int64
	Ratio    float64
}

// SourceClientStat summarizes plays, duration, and listeners per client source.
type SourceClientStat struct {
	Source   string
	Plays    int64
	ListenMS int64
	Users    int64
	Ratio    float64
}

// ActiveListenerStat describes a recently active listener for the owner dashboard.
type ActiveListenerStat struct {
	UserID       int64
	Username     string
	DisplayName  string
	SourceClient string
	LastActiveAt int64
	TrackTitle   string
	TrackArtist  string
	ActiveStream bool
}

// GlobalPlaybackStats aggregates native player, web, and OpenSubsonic playback
// across all users while keeping other users' private Vault track metadata masked.
type GlobalPlaybackStats struct {
	Period           StatsPeriod
	TotalPlays       int64
	TodayPlays       int64
	TotalListenMS    int64
	TodayListenMS    int64
	TodayActiveUsers int64
	UniqueTracks     int64
	UniqueArtists    int64
	UniqueAlbums     int64
	UniqueListeners  int64
	GlobalPlays      int64
	GlobalListenMS   int64
	VaultPlays       int64
	VaultListenMS    int64
	HiResPlays       int64
	LosslessPlays    int64
	HiResPct         int
	LosslessPct      int
	PeakHour         int
	PeakHourPlays    int64
	TopAlbum         string
	TopAlbumArtist   string
	TopAlbumPlays    int64
	TopArtists       []TopArtistStat
	TopAlbums        []TopAlbumStat
	TopSongs         []TopSongStat
	Sources          []SourceClientStat
	Series           []ListeningChartPoint
	ActiveListeners  []ActiveListenerStat
}

const (
	adminLosslessExpr = `CASE
		WHEN LOWER(TRIM(COALESCE(tracks.codec, ''))) IN ('', 'flac', 'alac', 'wav', 'aiff', 'aif', 'dsd', 'dsf', 'dff', 'pcm')
		THEN 1 ELSE 0 END`
	adminHiResExpr = `CASE
		WHEN LOWER(TRIM(COALESCE(tracks.codec, ''))) IN ('', 'flac', 'alac', 'wav', 'aiff', 'aif', 'dsd', 'dsf', 'dff', 'pcm')
		     AND (COALESCE(tracks.bit_depth, 0) > 16 OR COALESCE(tracks.sample_rate, 0) > 48000)
		THEN 1 ELSE 0 END`
	adminDurExpr         = `CASE WHEN h.duration_played_ms > 0 THEN h.duration_played_ms ELSE COALESCE(tracks.duration_ms, 0) END`
	adminPublicMetaWhere = `(COALESCE(tracks.scope, 'global') IN ('', 'global')
		OR COALESCE(tracks.visibility, '') IN ('public_stream', 'public_download')
		OR tracks.owner_user_id = ?)`
	adminIsPersonalExpr = `CASE WHEN COALESCE(tracks.scope, 'global') = 'personal' THEN 1 ELSE 0 END`
)

// NormalizeClientSource groups raw client labels into stable dashboard buckets.
func NormalizeClientSource(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case s == "":
		return "web"
	case strings.Contains(s, "android"):
		return "android"
	case strings.Contains(s, "desktop") || strings.Contains(s, "gpui") || strings.Contains(s, "slint"):
		return "desktop"
	case strings.Contains(s, "rust"):
		return "native"
	case strings.Contains(s, "subsonic"):
		return "opensubsonic"
	case strings.Contains(s, "pwa"):
		return "pwa"
	case strings.Contains(s, "web") || strings.Contains(s, "browser"):
		return "web"
	case strings.Contains(s, "addon") || strings.Contains(s, "bitchord"):
		return "addon"
	default:
		if len(s) > 24 {
			return s[:24]
		}
		return s
	}
}

// GetGlobalPlaybackStats aggregates playback across play_history for the owner
// dashboard. Private Vault tracks belonging to other accounts contribute only
// anonymous totals (VaultPlays / VaultListenMS / TotalPlays / TotalListenMS).
func GetGlobalPlaybackStats(
	db *sql.DB,
	viewerID int64,
	topLimit int,
	period StatsPeriod,
	loc *time.Location,
	now time.Time,
) (*GlobalPlaybackStats, error) {
	if db == nil {
		return nil, errors.New("store: GetGlobalPlaybackStats: db nil")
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
	y, m, d := nowLocal.Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	todayEnd := todayStart.AddDate(0, 0, 1)

	var (
		startUnix    int64
		endUnix      int64
		hasRange     bool
		bucketLayout string
		series       []ListeningChartPoint
		bucketIndex  map[string]int
	)

	switch period {
	case StatsPeriodDay:
		hasRange = true
		startUnix = todayStart.Unix()
		endUnix = todayEnd.Unix()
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
		endUnix = todayEnd.Unix()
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
		endUnix = todayEnd.Unix()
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

	whereAll := "1=1"
	allArgs := make([]any, 0, 4)
	if hasRange {
		whereAll = "h.played_at >= ? AND h.played_at < ?"
		allArgs = append(allArgs, startUnix, endUnix)
	}

	whereMeta := adminPublicMetaWhere
	metaArgs := make([]any, 0, 5)
	metaArgs = append(metaArgs, viewerID)
	if hasRange {
		whereMeta += " AND h.played_at >= ? AND h.played_at < ?"
		metaArgs = append(metaArgs, startUnix, endUnix)
	}

	stats := &GlobalPlaybackStats{
		Period:   period,
		PeakHour: -1,
		TopAlbum: "—",
		Series:   series,
	}

	// Today totals across all play_history entries (independent of selected period).
	_ = db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COUNT(DISTINCT h.user_id)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE h.played_at >= ? AND h.played_at < ?`,
		todayStart.Unix(), todayEnd.Unix(),
	).Scan(&stats.TodayPlays, &stats.TodayListenMS, &stats.TodayActiveUsers)

	// Period totals + anonymous Global vs Vault breakdown.
	if err := db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COUNT(DISTINCT h.user_id),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 0 THEN (`+adminDurExpr+`) ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 1 THEN (`+adminDurExpr+`) ELSE 0 END), 0)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereAll, allArgs...,
	).Scan(
		&stats.TotalPlays,
		&stats.TotalListenMS,
		&stats.UniqueListeners,
		&stats.GlobalPlays,
		&stats.GlobalListenMS,
		&stats.VaultPlays,
		&stats.VaultListenMS,
	); err != nil {
		return nil, fmt.Errorf("store: global playback totals: %w", err)
	}

	// Active listeners in the last 5 minutes (masking other users' private Vault metadata).
	cutoff := now.Unix() - 300
	liveRows, err := db.Query(`
		SELECT
			u.id, u.username, u.display_name, h.source_client, h.played_at,
			tracks.title, tracks.artist, tracks.scope, tracks.visibility, tracks.owner_user_id
		FROM play_history h
		JOIN users u ON u.id = h.user_id
		JOIN tracks ON tracks.id = h.track_id
		WHERE h.played_at >= ?
		ORDER BY h.played_at DESC, h.id DESC
		LIMIT 100`, cutoff,
	)
	if err == nil {
		defer liveRows.Close()
		seenUsers := make(map[int64]bool)
		for liveRows.Next() {
			var (
				row     ActiveListenerStat
				scope   string
				vis     string
				ownerID sql.NullInt64
			)
			if scanErr := liveRows.Scan(
				&row.UserID, &row.Username, &row.DisplayName, &row.SourceClient, &row.LastActiveAt,
				&row.TrackTitle, &row.TrackArtist, &scope, &vis, &ownerID,
			); scanErr != nil {
				break
			}
			if seenUsers[row.UserID] {
				continue
			}
			seenUsers[row.UserID] = true
			if row.DisplayName == "" {
				row.DisplayName = row.Username
			}
			row.SourceClient = NormalizeClientSource(row.SourceClient)
			isPrivateOther := scope == TrackScopePersonal &&
				vis != TrackVisibilityPublicStream &&
				vis != TrackVisibilityPublicDownload &&
				(!ownerID.Valid || ownerID.Int64 != viewerID)
			if isPrivateOther {
				row.TrackTitle = ""
				row.TrackArtist = ""
			}
			stats.ActiveListeners = append(stats.ActiveListeners, row)
		}
	}

	if stats.TotalPlays == 0 {
		return stats, nil
	}

	// Catalog-safe quality & distinct metadata counters.
	var metaPlays int64
	if err := db.QueryRow(`
		SELECT
			COUNT(*),
			COUNT(DISTINCT h.track_id),
			COUNT(DISTINCT LOWER(TRIM(CASE WHEN COALESCE(tracks.artist, '') = '' THEN 'Unknown Artist' ELSE tracks.artist END))),
			COUNT(DISTINCT LOWER(TRIM(CASE WHEN COALESCE(tracks.album, '') = '' THEN 'Single / Tanpa Album' ELSE tracks.album END))),
			COALESCE(SUM(`+adminHiResExpr+`), 0),
			COALESCE(SUM(`+adminLosslessExpr+`), 0)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereMeta, metaArgs...,
	).Scan(
		&metaPlays,
		&stats.UniqueTracks,
		&stats.UniqueArtists,
		&stats.UniqueAlbums,
		&stats.HiResPlays,
		&stats.LosslessPlays,
	); err != nil {
		return nil, fmt.Errorf("store: global playback metadata totals: %w", err)
	}
	if metaPlays > 0 {
		stats.HiResPct = int((stats.HiResPlays * 100) / metaPlays)
		stats.LosslessPct = int((stats.LosslessPlays * 100) / metaPlays)
	}

	// Time-series and peak listening hour bucketed in 15-minute SQL slots for DST accuracy.
	hourCounts := [24]int64{}
	sRows, err := db.Query(`
		SELECT
			CAST(h.played_at / 900 AS INTEGER) AS slot_15m,
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COALESCE(SUM(`+adminHiResExpr+`), 0),
			COALESCE(SUM(CASE WHEN (`+adminHiResExpr+`) = 1 THEN (`+adminDurExpr+`) ELSE 0 END), 0)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereAll+`
		GROUP BY slot_15m`, allArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global playback series: %w", err)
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
			return nil, fmt.Errorf("store: scan global playback series: %w", err)
		}
		tLocal := time.Unix(slot15m*900, 0).In(loc)
		hourCounts[tLocal.Hour()] += plays
		if hasRange && len(series) > 0 {
			key := tLocal.Format(bucketLayout)
			if idx, ok := bucketIndex[key]; ok {
				stats.Series[idx].Plays += plays
				stats.Series[idx].ListenMS += listenMS
				stats.Series[idx].HiResPlays += hiResCount
				stats.Series[idx].HiResListenMS += hiResListenMS
			}
		}
	}
	if err := sRows.Err(); err != nil {
		return nil, err
	}
	for hr, cnt := range hourCounts {
		if cnt > stats.PeakHourPlays {
			stats.PeakHour = hr
			stats.PeakHourPlays = cnt
		}
	}

	// Client source breakdown.
	srcRows, err := db.Query(`
		SELECT h.source_client, h.user_id, COUNT(*), COALESCE(SUM(`+adminDurExpr+`), 0)
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereAll+`
		GROUP BY LOWER(TRIM(h.source_client)), h.user_id`, allArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global playback sources: %w", err)
	}
	defer srcRows.Close()
	srcMap := make(map[string]*SourceClientStat)
	srcUsers := make(map[string]map[int64]struct{})
	for srcRows.Next() {
		var (
			raw      string
			uid      int64
			plays    int64
			listenMS int64
		)
		if err := srcRows.Scan(&raw, &uid, &plays, &listenMS); err != nil {
			return nil, err
		}
		norm := NormalizeClientSource(raw)
		entry, ok := srcMap[norm]
		if !ok {
			entry = &SourceClientStat{Source: norm}
			srcMap[norm] = entry
			srcUsers[norm] = make(map[int64]struct{})
		}
		entry.Plays += plays
		entry.ListenMS += listenMS
		srcUsers[norm][uid] = struct{}{}
	}
	if err := srcRows.Err(); err != nil {
		return nil, err
	}
	var maxSrc int64
	for norm, entry := range srcMap {
		entry.Users = int64(len(srcUsers[norm]))
		if entry.Plays > maxSrc {
			maxSrc = entry.Plays
		}
		stats.Sources = append(stats.Sources, *entry)
	}
	if maxSrc > 0 {
		for i := range stats.Sources {
			stats.Sources[i].Ratio = float64(stats.Sources[i].Plays) / float64(maxSrc)
		}
	}

	// Top artists (public + viewer's own tracks only).
	artArgs := append(append([]any{}, metaArgs...), topLimit)
	artRows, err := db.Query(`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereMeta+`
		GROUP BY LOWER(art_disp)
		ORDER BY cnt DESC, art_disp COLLATE NOCASE ASC
		LIMIT ?`, artArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global top artists: %w", err)
	}
	defer artRows.Close()
	var maxArt int64
	for artRows.Next() {
		var a TopArtistStat
		if err := artRows.Scan(&a.Artist, &a.Plays); err != nil {
			return nil, err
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

	// Top albums (public + viewer's own tracks only).
	albArgs := append(append([]any{}, metaArgs...), topLimit)
	albRows, err := db.Query(`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.album, '')) = '' THEN 'Single / Tanpa Album' ELSE TRIM(tracks.album) END AS alb_disp,
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt,
			COALESCE(SUM(`+adminDurExpr+`), 0) AS listen_ms
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereMeta+`
		GROUP BY LOWER(art_disp), LOWER(alb_disp)
		ORDER BY cnt DESC, alb_disp COLLATE NOCASE ASC
		LIMIT ?`, albArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global top albums: %w", err)
	}
	defer albRows.Close()
	var maxAlb int64
	for albRows.Next() {
		var a TopAlbumStat
		if err := albRows.Scan(&a.Album, &a.Artist, &a.Plays, &a.ListenMS); err != nil {
			return nil, err
		}
		if a.Plays > maxAlb {
			maxAlb = a.Plays
		}
		stats.TopAlbums = append(stats.TopAlbums, a)
	}
	if err := albRows.Err(); err != nil {
		return nil, err
	}
	if maxAlb > 0 {
		for i := range stats.TopAlbums {
			stats.TopAlbums[i].Ratio = float64(stats.TopAlbums[i].Plays) / float64(maxAlb)
		}
	}
	if len(stats.TopAlbums) > 0 {
		stats.TopAlbum = stats.TopAlbums[0].Album
		stats.TopAlbumArtist = stats.TopAlbums[0].Artist
		stats.TopAlbumPlays = stats.TopAlbums[0].Plays
	}

	// Top songs (public + viewer's own tracks only).
	songArgs := append(append([]any{}, metaArgs...), topLimit)
	songRows, err := db.Query(`
		SELECT COUNT(*) AS cnt, `+trackColumnsQualified+`
		FROM play_history h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+whereMeta+`
		GROUP BY tracks.id
		ORDER BY cnt DESC, tracks.title COLLATE NOCASE ASC
		LIMIT ?`, songArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global top songs: %w", err)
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
			return nil, fmt.Errorf("store: scan global top song: %w", err)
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
