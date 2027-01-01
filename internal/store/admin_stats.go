package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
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

// GlobalPlaybackStats aggregates history-reporting clients (native player, web,
// OpenSubsonic scrobbles) and deduplicated addon stream-start events across all
// users while keeping other users' private Vault track metadata masked.
type GlobalPlaybackStats struct {
	Period           StatsPeriod
	TotalPlays       int64
	TodayPlays       int64
	AddonPlays       int64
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

// RecordAddonStreamEvent inserts a deduplicated stream-start event for a Global
// catalog track served by the addon listener. Repeated requests for the same
// key/IP/track within a short window are ignored so URL probes and retries do
// not inflate counts, while replays and unlimited keys are still recorded.
func RecordAddonStreamEvent(
	db *sql.DB,
	keyID int64,
	userID *int64,
	ipHash string,
	trackID string,
	durationMS int64,
	now time.Time,
) (bool, error) {
	if db == nil {
		return false, errors.New("store: RecordAddonStreamEvent: db nil")
	}
	ipHash = strings.TrimSpace(ipHash)
	trackID = strings.TrimSpace(trackID)
	if ipHash == "" || trackID == "" {
		return false, fmt.Errorf("%w: ip_hash atau track_id kosong", ErrInvalid)
	}
	if now.IsZero() {
		now = time.Now()
	}
	if durationMS < 0 {
		durationMS = 0
	}
	dedupeSecs := int64(60)
	if durationMS > 0 {
		dedupeSecs = durationMS / 2000
		if dedupeSecs < 30 {
			dedupeSecs = 30
		} else if dedupeSecs > 120 {
			dedupeSecs = 120
		}
	}
	nowUnix := now.Unix()
	cutoff := nowUnix - dedupeSecs

	var keyArg any
	if keyID > 0 {
		keyArg = keyID
	}
	var userArg any
	if userID != nil && *userID > 0 {
		userArg = *userID
	}

	res, err := db.Exec(`
		INSERT INTO addon_stream_events (key_id, user_id, ip_hash, track_id, played_at, duration_ms)
		SELECT ?, ?, ?, tracks.id, ?, ?
		FROM tracks
		WHERE tracks.id = ?
		  AND COALESCE(tracks.scope, 'global') IN ('', 'global')
		  AND NOT EXISTS (
		    SELECT 1 FROM addon_stream_events e
		    WHERE e.key_id IS ?
		      AND e.ip_hash = ?
		      AND e.track_id = tracks.id
		      AND e.played_at >= ?
		  )`,
		keyArg, userArg, ipHash, nowUnix, durationMS,
		trackID,
		keyArg, ipHash, cutoff,
	)
	if err != nil {
		return false, fmt.Errorf("store: catat addon stream event: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// allPlaysCTE returns a WITH clause combining play_history (sanitizing any
// client-supplied addon labels) and server-recorded addon_stream_events, with
// range predicates pushed into both branches for index usage.
func allPlaysCTE(hasRange bool, startUnix, endUnix int64) (string, []any) {
	histWhere := ""
	addonWhere := ""
	var args []any
	if hasRange {
		histWhere = "WHERE h.played_at >= ? AND h.played_at < ?"
		addonWhere = "WHERE e.played_at >= ? AND e.played_at < ?"
		args = []any{startUnix, endUnix, startUnix, endUnix}
	}
	cte := `WITH all_plays AS (
		SELECT
			h.played_at AS played_at,
			h.duration_played_ms AS duration_played_ms,
			CASE
				WHEN LOWER(TRIM(h.source_client)) LIKE '%addon%' OR LOWER(TRIM(h.source_client)) LIKE '%bitchord%'
				THEN 'other'
				ELSE h.source_client
			END AS source_client,
			h.track_id AS track_id,
			'u:' || CAST(h.user_id AS TEXT) AS listener_key
		FROM play_history h
		` + histWhere + `
		UNION ALL
		SELECT
			e.played_at AS played_at,
			e.duration_ms AS duration_played_ms,
			'addon' AS source_client,
			e.track_id AS track_id,
			CASE
				WHEN e.user_id IS NOT NULL THEN 'u:' || CAST(e.user_id AS TEXT)
				ELSE 'ip:' || e.ip_hash
			END AS listener_key
		FROM addon_stream_events e
		` + addonWhere + `
	) `
	return cte, args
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

	ctePeriod, cteArgs := allPlaysCTE(hasRange, startUnix, endUnix)
	cteToday, todayArgs := allPlaysCTE(true, todayStart.Unix(), todayEnd.Unix())

	metaArgs := make([]any, 0, len(cteArgs)+1)
	metaArgs = append(metaArgs, cteArgs...)
	metaArgs = append(metaArgs, viewerID)

	stats := &GlobalPlaybackStats{
		Period:   period,
		PeakHour: -1,
		TopAlbum: "—",
		Series:   series,
	}

	// Today totals across play_history and addon_stream_events (independent of selected period).
	_ = db.QueryRow(cteToday+`
		SELECT
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COUNT(DISTINCT h.listener_key)
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id`,
		todayArgs...,
	).Scan(&stats.TodayPlays, &stats.TodayListenMS, &stats.TodayActiveUsers)

	// Period totals + anonymous Global vs Vault + addon breakdown.
	if err := db.QueryRow(ctePeriod+`
		SELECT
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COUNT(DISTINCT h.listener_key),
			COALESCE(SUM(CASE WHEN h.source_client = 'addon' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 0 THEN (`+adminDurExpr+`) ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN (`+adminIsPersonalExpr+`) = 1 THEN (`+adminDurExpr+`) ELSE 0 END), 0)
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id`, cteArgs...,
	).Scan(
		&stats.TotalPlays,
		&stats.TotalListenMS,
		&stats.UniqueListeners,
		&stats.AddonPlays,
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
			u.id, u.username, u.display_name, ev.src, ev.played_at,
			tracks.title, tracks.artist, tracks.scope, tracks.visibility, tracks.owner_user_id
		FROM (
			SELECT
				h.user_id AS user_id,
				h.track_id AS track_id,
				CASE
					WHEN LOWER(TRIM(h.source_client)) LIKE '%addon%' OR LOWER(TRIM(h.source_client)) LIKE '%bitchord%'
					THEN 'other'
					ELSE h.source_client
				END AS src,
				h.played_at AS played_at,
				h.id AS sort_id
			FROM play_history h
			WHERE h.played_at >= ?
			UNION ALL
			SELECT
				e.user_id AS user_id,
				e.track_id AS track_id,
				'addon' AS src,
				e.played_at AS played_at,
				e.id AS sort_id
			FROM addon_stream_events e
			WHERE e.user_id IS NOT NULL AND e.played_at >= ?
		) ev
		JOIN users u ON u.id = ev.user_id
		JOIN tracks ON tracks.id = ev.track_id
		ORDER BY ev.played_at DESC, ev.sort_id DESC
		LIMIT 100`, cutoff, cutoff,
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
	if err := db.QueryRow(ctePeriod+`
		SELECT
			COUNT(*),
			COUNT(DISTINCT h.track_id),
			COUNT(DISTINCT LOWER(TRIM(CASE WHEN COALESCE(tracks.artist, '') = '' THEN 'Unknown Artist' ELSE tracks.artist END))),
			COUNT(DISTINCT LOWER(TRIM(CASE WHEN COALESCE(tracks.album, '') = '' THEN 'Single / Tanpa Album' ELSE tracks.album END))),
			COALESCE(SUM(`+adminHiResExpr+`), 0),
			COALESCE(SUM(`+adminLosslessExpr+`), 0)
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+adminPublicMetaWhere, metaArgs...,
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
	sRows, err := db.Query(ctePeriod+`
		SELECT
			CAST(h.played_at / 900 AS INTEGER) AS slot_15m,
			COUNT(*),
			COALESCE(SUM(`+adminDurExpr+`), 0),
			COALESCE(SUM(`+adminHiResExpr+`), 0),
			COALESCE(SUM(CASE WHEN (`+adminHiResExpr+`) = 1 THEN (`+adminDurExpr+`) ELSE 0 END), 0)
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		GROUP BY slot_15m`, cteArgs...,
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
	srcRows, err := db.Query(ctePeriod+`
		SELECT h.source_client, h.listener_key, COUNT(*), COALESCE(SUM(`+adminDurExpr+`), 0)
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		GROUP BY LOWER(TRIM(h.source_client)), h.listener_key`, cteArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: global playback sources: %w", err)
	}
	defer srcRows.Close()
	srcMap := make(map[string]*SourceClientStat)
	srcUsers := make(map[string]map[string]struct{})
	for srcRows.Next() {
		var (
			raw         string
			listenerKey string
			plays       int64
			listenMS    int64
		)
		if err := srcRows.Scan(&raw, &listenerKey, &plays, &listenMS); err != nil {
			return nil, err
		}
		norm := NormalizeClientSource(raw)
		entry, ok := srcMap[norm]
		if !ok {
			entry = &SourceClientStat{Source: norm}
			srcMap[norm] = entry
			srcUsers[norm] = make(map[string]struct{})
		}
		entry.Plays += plays
		entry.ListenMS += listenMS
		srcUsers[norm][listenerKey] = struct{}{}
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
	artRows, err := db.Query(ctePeriod+`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+adminPublicMetaWhere+`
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
	albRows, err := db.Query(ctePeriod+`
		SELECT
			CASE WHEN TRIM(COALESCE(tracks.album, '')) = '' THEN 'Single / Tanpa Album' ELSE TRIM(tracks.album) END AS alb_disp,
			CASE WHEN TRIM(COALESCE(tracks.artist, '')) = '' THEN 'Unknown Artist' ELSE TRIM(tracks.artist) END AS art_disp,
			COUNT(*) AS cnt,
			COALESCE(SUM(`+adminDurExpr+`), 0) AS listen_ms
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+adminPublicMetaWhere+`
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
	songRows, err := db.Query(ctePeriod+`
		SELECT COUNT(*) AS cnt, `+trackColumnsQualified+`
		FROM all_plays h
		JOIN tracks ON tracks.id = h.track_id
		WHERE `+adminPublicMetaWhere+`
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

// ActiveDeviceStat describes one active client/device belonging to a single user.
type ActiveDeviceStat struct {
	SourceClient   string `json:"source_client"`
	DeviceLabel    string `json:"device_label"`
	CredentialKind string `json:"credential_kind"`
	CredentialID   string `json:"credential_id,omitempty"`
	CredentialHint string `json:"credential_hint,omitempty"`
	TrackTitle     string `json:"track_title,omitempty"`
	TrackArtist    string `json:"track_artist,omitempty"`
	ActiveStream   bool   `json:"active_stream"`
	LastActiveAt   int64  `json:"last_active_at"`
}

// GetUserRecentDevices returns recent per-device activity strictly for userID
// across play_history (grouped by source_client) and addon_stream_events (grouped
// by key_id so the user sees which external addon API key played).
func GetUserRecentDevices(db *sql.DB, userID, sinceUnix int64) ([]ActiveDeviceStat, error) {
	if db == nil || userID <= 0 {
		return nil, nil
	}
	var out []ActiveDeviceStat

	histRows, err := db.Query(`
		SELECT h.source_client, t.title, t.artist, h.played_at
		FROM play_history h
		JOIN tracks t ON t.id = h.track_id
		WHERE h.user_id = ? AND h.played_at >= ?
		ORDER BY h.played_at DESC, h.id DESC
		LIMIT 60`, userID, sinceUnix,
	)
	if err != nil {
		return nil, err
	}
	seenHist := make(map[string]bool)
	for histRows.Next() {
		var src, title, artist string
		var playedAt int64
		if scanErr := histRows.Scan(&src, &title, &artist, &playedAt); scanErr != nil {
			histRows.Close()
			return nil, scanErr
		}
		norm := NormalizeClientSource(src)
		if seenHist[norm] {
			continue
		}
		seenHist[norm] = true
		out = append(out, ActiveDeviceStat{
			SourceClient:   norm,
			DeviceLabel:    norm,
			CredentialKind: "session",
			TrackTitle:     title,
			TrackArtist:    artist,
			LastActiveAt:   playedAt,
		})
	}
	if err := histRows.Err(); err != nil {
		histRows.Close()
		return nil, err
	}
	histRows.Close()

	addonRows, err := db.Query(`
		SELECT COALESCE(e.key_id, 0), COALESCE(k.note, ''), COALESCE(k.hint, ''), t.title, t.artist, e.played_at
		FROM addon_stream_events e
		LEFT JOIN keys k ON k.id = e.key_id
		JOIN tracks t ON t.id = e.track_id
		WHERE e.user_id = ? AND e.played_at >= ?
		ORDER BY e.played_at DESC, e.id DESC
		LIMIT 60`, userID, sinceUnix,
	)
	if err != nil {
		return nil, err
	}
	seenKey := make(map[int64]bool)
	for addonRows.Next() {
		var keyID, playedAt int64
		var keyName, keyHint, title, artist string
		if scanErr := addonRows.Scan(&keyID, &keyName, &keyHint, &title, &artist, &playedAt); scanErr != nil {
			addonRows.Close()
			return nil, scanErr
		}
		if seenKey[keyID] {
			continue
		}
		seenKey[keyID] = true
		credID := ""
		if keyID > 0 {
			credID = strconv.FormatInt(keyID, 10)
		}
		label := strings.TrimSpace(keyName)
		if label == "" {
			label = "BitChord Addon"
		}
		out = append(out, ActiveDeviceStat{
			SourceClient:   "addon",
			DeviceLabel:    label,
			CredentialKind: "addon_key",
			CredentialID:   credID,
			CredentialHint: keyHint,
			TrackTitle:     title,
			TrackArtist:    artist,
			LastActiveAt:   playedAt,
		})
	}
	if err := addonRows.Err(); err != nil {
		addonRows.Close()
		return nil, err
	}
	addonRows.Close()
	return out, nil
}
