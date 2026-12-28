package console_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/store"
)

func TestAPIStatsGlobalPlaybackAndVaultPrivacy(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	member := newAPIClient(t, h)
	resp, body := owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username":     "alice",
		"display_name": "Alice",
		"password":     "strong-pass-123",
		"role":         "member",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create user alice = %d %s", resp.StatusCode, body)
	}
	var aliceResp struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &aliceResp); err != nil || aliceResp.User.ID == 0 {
		t.Fatalf("decode alice: err=%v body=%s", err, body)
	}
	aliceID := aliceResp.User.ID
	member.login("alice", "strong-pass-123")

	now := time.Now().Unix()
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "gl-hires-1",
		Path:        "global/symphony.flac",
		Title:       "Global Symphony",
		Artist:      "London Orchestra",
		Album:       "Masterworks",
		DurationMS:  240_000,
		Codec:       "flac",
		SampleRate:  96_000,
		BitDepth:    24,
		SizeBytes:   10_000_000,
		ContentHash: "h-gl-hires-1",
		Scope:       store.TrackScopeGlobal,
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert global hires: %v", err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "gl-aac-1",
		Path:        "global/radio.m4a",
		Title:       "Radio Pop",
		Artist:      "Pop Star",
		Album:       "Singles",
		DurationMS:  180_000,
		Codec:       "aac",
		SampleRate:  96_000,
		BitDepth:    24,
		SizeBytes:   3_000_000,
		ContentHash: "h-gl-aac-1",
		Scope:       store.TrackScopeGlobal,
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert global aac: %v", err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "pv-alice-1",
		Path:        "vault/alice/secret.flac",
		Title:       "Alice Secret Demo",
		Artist:      "Secret Artist",
		Album:       "Private Album",
		DurationMS:  200_000,
		Codec:       "flac",
		SampleRate:  44_100,
		BitDepth:    16,
		SizeBytes:   5_000_000,
		ContentHash: "h-pv-alice-1",
		Scope:       store.TrackScopePersonal,
		Visibility:  store.TrackVisibilityPrivate,
		OwnerUserID: &aliceID,
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert private vault: %v", err)
	}

	// Record native playback via POST /api/v1/history across clients.
	resp, _ = member.do(http.MethodPost, "/api/v1/history", map[string]any{
		"track_id":           "gl-hires-1",
		"duration_played_ms": 240_000,
		"source_client":      "desktop",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("record desktop play = %d", resp.StatusCode)
	}
	resp, _ = member.do(http.MethodPost, "/api/v1/history", map[string]any{
		"track_id":           "gl-aac-1",
		"duration_played_ms": 120_000,
		"source_client":      "android",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("record android play = %d", resp.StatusCode)
	}
	resp, _ = member.do(http.MethodPost, "/api/v1/history", map[string]any{
		"track_id":           "pv-alice-1",
		"duration_played_ms": 200_000,
		"source_client":      "pwa",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("record vault play = %d", resp.StatusCode)
	}

	resp, body = owner.do(http.MethodGet, "/api/v1/stats?period=week&tz=Asia/Jakarta", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET stats = %d %s", resp.StatusCode, body)
	}

	var parsed struct {
		Playback struct {
			TotalPlays    int64 `json:"total_plays"`
			TodayPlays    int64 `json:"today_plays"`
			TotalListenMS int64 `json:"total_listen_ms"`
			GlobalPlays   int64 `json:"global_plays"`
			VaultPlays    int64 `json:"vault_plays"`
			HiResPct      int   `json:"hires_pct"`
			LosslessPct   int   `json:"lossless_pct"`
			TopSongs      []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"top_songs"`
			TopArtists []struct {
				Artist string `json:"artist"`
			} `json:"top_artists"`
			TopAlbums []struct {
				Album string `json:"album"`
			} `json:"top_albums"`
			Sources []struct {
				Source string `json:"source"`
				Plays  int64  `json:"plays"`
			} `json:"sources"`
			Live struct {
				ActiveUsers     int `json:"active_users"`
				ActiveListeners []struct {
					Username    string `json:"username"`
					TrackTitle  string `json:"track_title"`
					TrackArtist string `json:"track_artist"`
				} `json:"active_listeners"`
			} `json:"live"`
		} `json:"playback"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("decode stats: %v", err)
	}

	pb := parsed.Playback
	if pb.TotalPlays != 3 || pb.TodayPlays != 3 || pb.TotalListenMS != 560_000 {
		t.Fatalf("unexpected playback totals: %+v", pb)
	}
	if pb.GlobalPlays != 2 || pb.VaultPlays != 1 {
		t.Fatalf("unexpected scope split: global=%d vault=%d", pb.GlobalPlays, pb.VaultPlays)
	}
	// Only gl-hires-1 counts as Hi-Res/Lossless; lossy AAC must never count even at 24/96.
	if pb.HiResPct != 50 || pb.LosslessPct != 50 {
		t.Fatalf("expected hires=50%% lossless=50%%, got hires=%d%% lossless=%d%%", pb.HiResPct, pb.LosslessPct)
	}
	for _, s := range pb.TopSongs {
		if s.ID == "pv-alice-1" || s.Title == "Alice Secret Demo" {
			t.Fatalf("private vault track leaked into top_songs: %+v", s)
		}
	}
	for _, a := range pb.TopArtists {
		if a.Artist == "Secret Artist" {
			t.Fatalf("private vault artist leaked into top_artists: %+v", a)
		}
	}
	for _, a := range pb.TopAlbums {
		if a.Album == "Private Album" {
			t.Fatalf("private vault album leaked into top_albums: %+v", a)
		}
	}
	if pb.Live.ActiveUsers != 1 || len(pb.Live.ActiveListeners) != 1 {
		t.Fatalf("expected 1 active listener, got %+v", pb.Live)
	}
	if pb.Live.ActiveListeners[0].TrackTitle == "Alice Secret Demo" {
		t.Fatalf("private vault track title leaked into live listener: %+v", pb.Live.ActiveListeners[0])
	}
	if len(pb.Sources) != 3 {
		t.Fatalf("expected 3 client sources, got %+v", pb.Sources)
	}
}

func TestAPIStatsSourceNormalizationAndAddonGuard(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	alice := newAPIClient(t, h)
	resp, body := owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username":     "alice2",
		"display_name": "Alice 2",
		"password":     "strong-pass-123",
		"role":         "member",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create user alice2 = %d %s", resp.StatusCode, body)
	}
	var aliceResp struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &aliceResp); err != nil || aliceResp.User.ID == 0 {
		t.Fatalf("decode alice2: err=%v body=%s", err, body)
	}
	alice2ID := aliceResp.User.ID
	alice.login("alice2", "strong-pass-123")

	now := time.Now().Unix()
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "gl-src-1",
		Path:        "global/src.flac",
		Title:       "Source Check",
		Artist:      "Tester",
		Album:       "Suite",
		DurationMS:  120_000,
		Codec:       "flac",
		SampleRate:  44_100,
		BitDepth:    16,
		SizeBytes:   4_000_000,
		ContentHash: "h-gl-src-1",
		Scope:       store.TrackScopeGlobal,
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert track: %v", err)
	}

	// "rust" must normalize to "native", "addon" must be sanitized to "other",
	// and distinct users across aliases ("desktop" + "gpui") must both count.
	for _, tc := range []struct {
		c   *apiClient
		src string
	}{
		{owner, "desktop"},
		{alice, "gpui"},
		{owner, "rust"},
		{alice, "addon"},
	} {
		resp, body = tc.c.do(http.MethodPost, "/api/v1/history", map[string]any{
			"track_id":           "gl-src-1",
			"duration_played_ms": 60_000,
			"source_client":      tc.src,
		}, tc.c.csrfHeader())
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("record %s play = %d %s", tc.src, resp.StatusCode, body)
		}
	}

	// Seed daily addon quota usage; it must NEVER be mixed into play totals or sources.
	dayKey := config.WIBDay(time.Now())
	if _, err := h.db.Exec(
		`INSERT INTO usage_ip (day, ip_hash, tracks, bytes) VALUES (?, 'ip-hash-quota', 5, 1024)`,
		dayKey,
	); err != nil {
		t.Fatalf("seed usage_ip: %v", err)
	}

	// Record real server-side addon stream events:
	// - duplicate retry on same key+IP within window must be deduped
	// - replay after window must count
	// - different key behind same IP must count
	// - private Vault track must be refused
	baseTime := time.Now().Add(-3 * time.Minute)
	if recorded, err := store.RecordAddonStreamEvent(h.db, 0, nil, "ip-a", "gl-src-1", 120_000, baseTime); err != nil || !recorded {
		t.Fatalf("first addon event: recorded=%v err=%v", recorded, err)
	}
	if recorded, err := store.RecordAddonStreamEvent(h.db, 0, nil, "ip-a", "gl-src-1", 120_000, baseTime.Add(20*time.Second)); err != nil || recorded {
		t.Fatalf("duplicate addon retry should be skipped: recorded=%v err=%v", recorded, err)
	}
	if recorded, err := store.RecordAddonStreamEvent(h.db, 0, nil, "ip-a", "gl-src-1", 120_000, baseTime.Add(2*time.Minute)); err != nil || !recorded {
		t.Fatalf("addon replay after dedupe window should count: recorded=%v err=%v", recorded, err)
	}
	// Seed a private vault track to confirm RecordAddonStreamEvent refuses it.
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "pv-addon-secret",
		Path:        "vault/secret-addon.flac",
		Title:       "Private Secret",
		Artist:      "Hidden",
		Codec:       "flac",
		Scope:       store.TrackScopePersonal,
		Visibility:  store.TrackVisibilityPrivate,
		OwnerUserID: &alice2ID,
		ContentHash: "h-pv-addon-secret",
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert private vault track: %v", err)
	}
	if recorded, err := store.RecordAddonStreamEvent(h.db, 0, nil, "ip-a", "pv-addon-secret", 120_000, baseTime); err != nil || recorded {
		t.Fatalf("private vault track must not be recorded as addon event: recorded=%v err=%v", recorded, err)
	}

	type statsSnapshot struct {
		TotalPlays    int64
		TodayPlays    int64
		AddonPlays    int64
		AddonQuota    int64
		CombinedToday int64
		Sources       map[string]struct {
			Plays    int64
			Users    int64
			ListenMS int64
		}
	}
	fetchStats := func(period string) statsSnapshot {
		t.Helper()
		resp, body := owner.do(http.MethodGet, "/api/v1/stats?period="+period+"&tz=Asia/Jakarta", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET stats %s = %d %s", period, resp.StatusCode, body)
		}
		var out struct {
			Playback struct {
				TotalPlays       int64 `json:"total_plays"`
				TodayPlays       int64 `json:"today_plays"`
				AddonPlays       int64 `json:"addon_plays"`
				AddonTracksToday int64 `json:"addon_tracks_today"`
				CombinedToday    int64 `json:"combined_today"`
				Sources          []struct {
					Source   string `json:"source"`
					Plays    int64  `json:"plays"`
					Users    int64  `json:"users"`
					ListenMS int64  `json:"listen_ms"`
				} `json:"sources"`
			} `json:"playback"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("decode stats %s: %v", period, err)
		}
		m := make(map[string]struct {
			Plays    int64
			Users    int64
			ListenMS int64
		})
		for _, s := range out.Playback.Sources {
			m[s.Source] = struct {
				Plays    int64
				Users    int64
				ListenMS int64
			}{Plays: s.Plays, Users: s.Users, ListenMS: s.ListenMS}
		}
		return statsSnapshot{
			TotalPlays:    out.Playback.TotalPlays,
			TodayPlays:    out.Playback.TodayPlays,
			AddonPlays:    out.Playback.AddonPlays,
			AddonQuota:    out.Playback.AddonTracksToday,
			CombinedToday: out.Playback.CombinedToday,
			Sources:       m,
		}
	}

	week := fetchStats("week")
	if got := week.Sources["desktop"]; got.Plays != 2 || got.Users != 2 {
		t.Fatalf("week desktop expected plays=2 users=2, got %+v (all=%+v)", got, week.Sources)
	}
	if got := week.Sources["native"]; got.Plays != 1 || got.Users != 1 {
		t.Fatalf("week native expected plays=1 users=1, got %+v (all=%+v)", got, week.Sources)
	}
	if got := week.Sources["other"]; got.Plays != 1 || got.Users != 1 {
		t.Fatalf("week other (sanitized addon) expected plays=1 users=1, got %+v (all=%+v)", got, week.Sources)
	}
	if got := week.Sources["addon"]; got.Plays != 2 || got.Users != 1 || got.ListenMS != 240_000 {
		t.Fatalf("week addon expected plays=2 users=1 listen_ms=240000, got %+v (all=%+v)", got, week.Sources)
	}
	if week.TotalPlays != 6 || week.AddonPlays != 2 || week.AddonQuota != 5 || week.CombinedToday != 6 {
		t.Fatalf("unexpected week totals: %+v", week)
	}

	day := fetchStats("day")
	if got := day.Sources["addon"]; got.Plays != 2 || got.Users != 1 || got.ListenMS != 240_000 {
		t.Fatalf("day addon must use stream events, not quota count=5: got %+v (all=%+v)", got, day.Sources)
	}
	if day.TotalPlays != 6 || day.TodayPlays != 6 || day.CombinedToday != 6 || day.AddonQuota != 5 {
		t.Fatalf("day must not double-count quota usage_ip: %+v", day)
	}
}

func TestAPIStatsFailedStreamSetupDoesNotInflateLiveHistory(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	missingStorage := "nonexistent-byo-id"
	now := time.Now().Unix()
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "broken-byo-1",
		Path:        "broken/track.flac",
		Title:       "Broken Storage Track",
		Artist:      "Tester",
		Album:       "Errors",
		DurationMS:  120_000,
		Codec:       "flac",
		SampleRate:  44_100,
		BitDepth:    16,
		SizeBytes:   1_000_000,
		ContentHash: "h-broken-byo-1",
		Scope:       store.TrackScopeGlobal,
		StorageID:   &missingStorage,
		AddedAt:     now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("upsert broken track: %v", err)
	}

	resp, _ := owner.do(http.MethodGet, "/api/v1/library/tracks/broken-byo-1/stream", nil, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on broken storage, got %d", resp.StatusCode)
	}
	resp, body := owner.do(http.MethodGet, "/api/v1/stats?period=day&tz=Asia/Jakarta", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET stats = %d %s", resp.StatusCode, body)
	}
	var out struct {
		Playback struct {
			Live struct {
				History []struct {
					ActiveStreams int64 `json:"active_streams"`
				} `json:"history"`
			} `json:"live"`
		} `json:"playback"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	for _, pt := range out.Playback.Live.History {
		if pt.ActiveStreams != 0 {
			t.Fatalf("failed 503 stream setup must not inflate live history: %+v", out.Playback.Live.History)
		}
	}
}

func TestAPIMeOverviewAndNeverExpireKeys(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	alice := h.newMember("aliceov", "strong-pass-123")
	bob := h.newMember("bobov", "strong-pass-123")

	aliceClient := newAPIClient(t, h)
	aliceClient.login("aliceov", "strong-pass-123")
	bobClient := newAPIClient(t, h)
	bobClient.login("bobov", "strong-pass-123")

	now := time.Now()
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "ov-gl-1",
		Path:        "global/ov1.flac",
		Title:       "Overview Track One",
		Artist:      "Artist One",
		Album:       "Album One",
		DurationMS:  180_000,
		Codec:       "flac",
		SampleRate:  96_000,
		BitDepth:    24,
		SizeBytes:   5_000_000,
		ContentHash: "h-ov-gl-1",
		Scope:       store.TrackScopeGlobal,
		AddedAt:     now.Unix(),
		UpdatedAt:   now.Unix(),
	}); err != nil {
		t.Fatalf("upsert track: %v", err)
	}

	// Member creates a Never-Expire BitChord addon key with English labels.
	resp, body := aliceClient.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Living Room BitChord",
		"never_expire": true,
	}, map[string]string{
		"X-CSRF-Token":    aliceClient.csrf,
		"Accept-Language": "en",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("alice create never-expire key = %d %s", resp.StatusCode, body)
	}
	var createdKey struct {
		Key struct {
			ID           int64  `json:"id"`
			Status       string `json:"status"`
			StatusLabel  string `json:"status_label"`
			ExpiresAt    int64  `json:"expires_at"`
			ExpiresLabel string `json:"expires_label"`
			NeverExpire  bool   `json:"never_expire"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &createdKey); err != nil {
		t.Fatalf("decode key: %v", err)
	}
	if !createdKey.Key.NeverExpire || createdKey.Key.ExpiresAt != 0 || createdKey.Key.ExpiresLabel != "Never" || createdKey.Key.Status != "aktif" || createdKey.Key.StatusLabel != "Active" {
		t.Fatalf("unexpected never-expire English key: %+v", createdKey.Key)
	}

	// Alice plays simultaneously on Desktop and BitChord addon; Bob must never see them.
	if err := store.RecordPlay(h.db, alice.ID, "ov-gl-1", 120_000, "desktop"); err != nil {
		t.Fatalf("record desktop play: %v", err)
	}
	if _, err := store.RecordAddonStreamEvent(h.db, createdKey.Key.ID, &alice.ID, "ip-ov-1", "ov-gl-1", 180_000, now); err != nil {
		t.Fatalf("record addon event: %v", err)
	}

	resp, body = aliceClient.do(http.MethodGet, "/api/v1/me/overview?period=week", nil, map[string]string{"Accept-Language": "en"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice GET /api/v1/me/overview = %d %s", resp.StatusCode, body)
	}
	var ov struct {
		ActiveDevices []struct {
			SourceClient   string `json:"source_client"`
			CredentialKind string `json:"credential_kind"`
		} `json:"active_devices"`
		Usage struct {
			ActiveKeys int `json:"active_keys"`
		} `json:"usage"`
		Stats struct {
			TotalPlays int64 `json:"total_plays"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(body), &ov); err != nil {
		t.Fatalf("decode alice overview: %v", err)
	}
	if len(ov.ActiveDevices) != 2 {
		t.Fatalf("expected 2 simultaneous devices (desktop + addon), got %+v", ov.ActiveDevices)
	}
	if ov.Usage.ActiveKeys != 1 || ov.Stats.TotalPlays < 1 {
		t.Fatalf("unexpected alice overview usage/stats: %+v", ov)
	}

	resp, body = bobClient.do(http.MethodGet, "/api/v1/me/overview?period=week", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob GET /api/v1/me/overview = %d %s", resp.StatusCode, body)
	}
	var bobOv struct {
		ActiveDevices []any `json:"active_devices"`
		Keys          []any `json:"keys"`
	}
	if err := json.Unmarshal([]byte(body), &bobOv); err != nil {
		t.Fatalf("decode bob overview: %v", err)
	}
	if len(bobOv.ActiveDevices) != 0 || len(bobOv.Keys) != 0 || bob.ID == alice.ID {
		t.Fatalf("bob overview must be isolated from alice: %+v", bobOv)
	}

	// Never-expiring key must still sync down when owner updates user tier quota.
	zeroTracks := 7
	if err := store.UpdateUserQuota(h.db, alice.ID, store.UserQuotaPatch{
		SyncActiveKeys: &store.UserKeySyncLimits{
			DailyTracks: &zeroTracks,
			NowUnix:     now.Unix(),
		},
	}); err != nil {
		t.Fatalf("UpdateUserQuota sync: %v", err)
	}
	synced, err := store.FindByID(h.db, createdKey.Key.ID)
	if err != nil {
		t.Fatalf("FindByID synced key: %v", err)
	}
	if synced.DailyTracks == nil || *synced.DailyTracks != 7 {
		t.Fatalf("expected never-expire key to sync daily_tracks=7, got %+v", synced.DailyTracks)
	}

	// Editing a never-expiring key with only Days must keep expires_at = 0.
	finiteDays := 10
	if err := store.UpdateKey(h.db, createdKey.Key.ID, store.KeyPatch{Days: &finiteDays}); err != nil {
		t.Fatalf("UpdateKey days-only on never-expire: %v", err)
	}
	stillNever, err := store.FindByID(h.db, createdKey.Key.ID)
	if err != nil {
		t.Fatalf("FindByID stillNever: %v", err)
	}
	if stillNever.ExpiresAt != 0 {
		t.Fatalf("expected expires_at=0 when only Days passed on never-expire key, got %d", stillNever.ExpiresAt)
	}

	// UpdateTier must also sync never-expiring member keys.
	tierDef, err := store.TierBySlug(h.db, string(alice.Tier))
	if err != nil {
		t.Fatalf("TierBySlug: %v", err)
	}
	if _, err := store.UpdateTier(h.db, tierDef.Slug, store.TierInput{
		Slug:                 tierDef.Slug,
		Name:                 tierDef.Name,
		BadgeColor:           tierDef.BadgeColor,
		SortOrder:            tierDef.SortOrder,
		IsDefault:            tierDef.IsDefault,
		CanStream:            tierDef.CanStream,
		CanDownload:          tierDef.CanDownload,
		ExemptStreamQuota:    tierDef.ExemptStreamQuota,
		BYOEnabled:           tierDef.BYOEnabled,
		VaultQuotaGB:         tierDef.VaultQuotaGB,
		VaultUnlimited:       tierDef.VaultUnlimited,
		KeyDays:              7,
		DailyTracks:          9,
		DailyTracksUnlimited: false,
		DailyMB:              tierDef.DailyMB,
		DailyMBUnlimited:     tierDef.DailyMBUnlimited,
		Slots:                tierDef.Slots,
		SlotsUnlimited:       tierDef.SlotsUnlimited,
		KeyUnlimited:         tierDef.KeyUnlimited,
		PriceMonthlyIDR:      tierDef.PriceMonthlyIDR,
		PriceYearlyIDR:       tierDef.PriceYearlyIDR,
		IsPurchasable:        tierDef.IsPurchasable,
		Description:          tierDef.Description,
	}); err != nil {
		t.Fatalf("UpdateTier: %v", err)
	}
	afterTier, err := store.FindByID(h.db, createdKey.Key.ID)
	if err != nil {
		t.Fatalf("FindByID afterTier: %v", err)
	}
	if afterTier.DailyTracks == nil || *afterTier.DailyTracks != 9 {
		t.Fatalf("expected UpdateTier to sync never-expire key daily_tracks=9, got %+v", afterTier.DailyTracks)
	}

	// Member cannot request days above their tier's KeyDays.
	resp, body = aliceClient.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Too Long",
		"never_expire": false,
		"days":         30,
	}, map[string]string{"X-CSRF-Token": aliceClient.csrf})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when member requests days > tier KeyDays, got %d %s", resp.StatusCode, body)
	}

	// Disabling allow_never_expire_keys blocks member never_expire creation and hides it in limits.
	if err := store.SetSettings(h.db, map[string]string{store.SettingAllowNeverExpireKeys: "0"}); err != nil {
		t.Fatalf("SetSettings allow_never_expire_keys=0: %v", err)
	}
	resp, body = aliceClient.do(http.MethodGet, "/api/v1/keys?scope=mine", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET keys?scope=mine = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"allow_never_expire":false`) || !strings.Contains(body, `"user_max_days":7`) {
		t.Fatalf("expected limits to reflect policy, got %s", body)
	}
	resp, body = aliceClient.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Blocked Never",
		"never_expire": true,
	}, map[string]string{"X-CSRF-Token": aliceClient.csrf})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when never_expire disabled by server policy, got %d %s", resp.StatusCode, body)
	}

	// Admin overview active key count includes never-expiring keys.
	var activeSum int
	if err := h.db.QueryRow(
		`SELECT COALESCE(SUM(CASE WHEN `+store.ActiveKeyWhere+` THEN 1 ELSE 0 END), 0) FROM keys`,
		now.Unix(),
	).Scan(&activeSum); err != nil {
		t.Fatalf("count active keys: %v", err)
	}
	if activeSum < 1 {
		t.Fatalf("expected ActiveKeyWhere to include never-expire key, got %d", activeSum)
	}

	// Player-scoped Bearer token must not access GET /api/v1/me/overview.
	_, plainTok, err := store.CreateAPIToken(h.db, alice.ID, "Alice Player", "player")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	tokClient := newAPIClient(t, h)
	resp, body = tokClient.do(http.MethodGet, "/api/v1/me/overview", nil, map[string]string{
		"Authorization": "Bearer " + plainTok,
	})
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected player bearer token rejected on /api/v1/me/overview, got %d %s", resp.StatusCode, body)
	}
}

func TestAPIKeySecretAndMemberDeleteIsolation(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	h := newHarnessWith(t, func(cfg *config.Config) {
		cfg.EncryptionKey = encKey
	})
	alice := h.newMember("alicekey", "strong-pass-123")
	h.newMember("bobkey", "strong-pass-123")
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	aliceClient := newAPIClient(t, h)
	aliceClient.login("alicekey", "strong-pass-123")
	bobClient := newAPIClient(t, h)
	bobClient.login("bobkey", "strong-pass-123")

	resp, body := aliceClient.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Alice Copy Key",
		"never_expire": true,
	}, aliceClient.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key = %d %s", resp.StatusCode, body)
	}
	var created struct {
		Plain string `json:"plain"`
		Key   struct {
			ID        int64 `json:"id"`
			HasSecret bool  `json:"has_secret"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("decode created key: %v", err)
	}
	if !created.Key.HasSecret || created.Plain == "" {
		t.Fatalf("expected has_secret=true and plain key, got %+v", created)
	}

	// Creator can copy the decrypted key via cookie session with no-store.
	resp, body = aliceClient.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/secret", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice GET secret = %d %s", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	var sec struct {
		Plain string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(body), &sec); err != nil || sec.Plain != created.Plain {
		t.Fatalf("secret mismatch: got %q want %q (err=%v)", sec.Plain, created.Plain, err)
	}

	// List response exposes secret_backup=true when encryption key is set.
	resp, body = aliceClient.do(http.MethodGet, "/api/v1/keys?scope=mine", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"secret_backup":true`) {
		t.Fatalf("expected secret_backup=true in list response: %d %s", resp.StatusCode, body)
	}

	// Other member and even owner cannot read Alice's plaintext secret; Bob cannot delete Alice's key.
	resp, _ = bobClient.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/secret", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bob GET secret = %d, want 404", resp.StatusCode)
	}
	resp, _ = owner.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/secret", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("owner GET member secret = %d, want 404", resp.StatusCode)
	}
	resp, _ = bobClient.do(http.MethodDelete, "/api/v1/keys/"+itoa64Test(created.Key.ID), nil, bobClient.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bob DELETE alice key = %d, want 404", resp.StatusCode)
	}

	// Player bearer token cannot access /secret.
	_, plainTok, err := store.CreateAPIToken(h.db, alice.ID, "Alice Player", "player")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	tokClient := newAPIClient(t, h)
	resp, _ = tokClient.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/secret", nil, map[string]string{
		"Authorization": "Bearer " + plainTok,
	})
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("player token GET secret = %d, want 401/403", resp.StatusCode)
	}

	// Revoked key refuses secret retrieval with 409.
	resp, _ = aliceClient.do(http.MethodPost, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/revoke", nil, aliceClient.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice revoke = %d", resp.StatusCode)
	}
	resp, _ = aliceClient.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(created.Key.ID)+"/secret", nil, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("revoked key GET secret = %d, want 409", resp.StatusCode)
	}

	// Legacy key without secret_enc returns 404.
	legacy, err := store.CreateKey(h.db, store.CreateOpts{Note: "Legacy", UserID: &alice.ID})
	if err != nil {
		t.Fatalf("create legacy key: %v", err)
	}
	resp, _ = aliceClient.do(http.MethodGet, "/api/v1/keys/"+itoa64Test(legacy.ID)+"/secret", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy GET secret = %d, want 404", resp.StatusCode)
	}

	// Owner of key can permanently delete their own key and audit log records the actor.
	resp, _ = aliceClient.do(http.MethodDelete, "/api/v1/keys/"+itoa64Test(created.Key.ID), nil, aliceClient.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice DELETE own key = %d", resp.StatusCode)
	}
	if _, err := store.FindByID(h.db, created.Key.ID); err == nil {
		t.Fatalf("expected deleted key to be gone")
	}
	var delActor *int64
	if err := h.db.QueryRow(`SELECT user_id FROM events WHERE kind = 'delete' ORDER BY id DESC LIMIT 1`).Scan(&delActor); err != nil {
		t.Fatalf("query delete audit event: %v", err)
	}
	if delActor == nil || *delActor != alice.ID {
		t.Fatalf("expected delete audit event actor=%d, got %+v", alice.ID, delActor)
	}
}

func TestStaleGlobalKeyLifespanIgnored(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	memberPw := strings.Join([]string{"stale", "lifespan", "pw"}, "-")
	member := h.newMember("stalecap", memberPw)
	tierPro := store.TierPro
	if err := store.UpdateUserQuota(h.db, member.ID, store.UserQuotaPatch{Tier: &tierPro}); err != nil {
		t.Fatalf("UpdateUserQuota: %v", err)
	}
	if err := store.SetSettings(h.db, map[string]string{store.SettingDurasiMaksimalKey: "7"}); err != nil {
		t.Fatalf("SetSettings durasi_maksimal_key=7: %v", err)
	}

	// Owner limits and finite key creation ignore stale global 7-day setting.
	resp, body := owner.do(http.MethodGet, "/api/v1/keys", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"days":30`) || !strings.Contains(body, `"user_max_days":30`) {
		t.Fatalf("owner GET /api/v1/keys = %d %s, want days=30 & user_max_days=30", resp.StatusCode, body)
	}
	resp, body = owner.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Owner 30d",
		"never_expire": false,
		"days":         30,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("owner create 30d key = %d %s", resp.StatusCode, body)
	}

	// Member on Pro (KeyDays=30) also ignores stale global 7-day setting.
	memberClient := newAPIClient(t, h)
	memberClient.login("stalecap", memberPw)
	resp, body = memberClient.do(http.MethodGet, "/api/v1/keys?scope=mine", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"user_max_days":30`) {
		t.Fatalf("member GET /api/v1/keys = %d %s, want user_max_days=30", resp.StatusCode, body)
	}
	resp, body = memberClient.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Pro 30d",
		"never_expire": false,
		"days":         30,
	}, memberClient.csrfHeader())
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("pro member create 30d key = %d %s", resp.StatusCode, body)
	}

	// PUT /api/v1/settings succeeds when durasi_maksimal_key is omitted.
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", map[string]any{
		"kuota_per_ip":       120,
		"kuota_maks_per_key": 60,
		"budget_harian":      20,
		"stream_bersamaan":   3,
		"buat_key_per_jam":   5,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings without durasi_maksimal_key = %d %s", resp.StatusCode, body)
	}
}

func itoa64Test(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
