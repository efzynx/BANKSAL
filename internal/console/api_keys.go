package console

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/upstream"
)

// ---- Fase 2: API katalog (/api/v1/tracks) & key (/api/v1/keys) ------------

const (
	apiDefaultTrackLimit = 15
	apiMaxTrackLimit     = 100
	apiMaxReleaseTitles  = 8
	apiReleaseWorkers    = 4
	apiDefaultKeyLimit   = 10
	apiMaxKeyLimit       = 100
)

// apiTrack sama persis bentuk field-nya dengan /search BitChord.
type apiTrack struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	Album        string `json:"album"`
	Duration     int64  `json:"duration"`
	ArtworkURL   string `json:"artworkURL"`
	Format       string `json:"format"`
	AudioQuality string `json:"audioQuality"`
	ISRC         string `json:"isrc"`
}

type apiTracksResponse struct {
	Tracks []apiTrack `json:"tracks"`
	Error  string     `json:"error,omitempty"`
}

// handleAPITracks mencari katalog pada mode lokal (FTS5) maupun upstream.
// Bentuk field hasil sama persis dengan /search BitChord.
func (s *server) handleAPITracks(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, apiTracksResponse{
			Tracks: []apiTrack{},
			Error:  "q is required",
		})
		return
	}

	limit := apiDefaultTrackLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, apiTracksResponse{
				Tracks: []apiTrack{},
				Error:  "invalid limit",
			})
			return
		}
		if n > apiMaxTrackLimit {
			n = apiMaxTrackLimit
		}
		limit = n
	}

	if s.cfg.LibraryMode == config.LibraryLocal {
		s.handleAPITracksLocal(w, r, q, limit)
		return
	}
	s.handleAPITracksUpstream(w, r, q, limit)
}

func (s *server) handleAPITracksLocal(w http.ResponseWriter, r *http.Request, q string, limit int) {
	tracks, err := store.SearchTracks(s.db, q, limit)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiTracksResponse{
			Tracks: []apiTrack{},
			Error:  "library unavailable",
		})
		return
	}

	out := make([]apiTrack, 0, len(tracks))
	for _, t := range tracks {
		artURL := ""
		if t.CoverHash != "" {
			artURL = "/api/v1/covers/" + t.CoverHash
		}
		out = append(out, apiTrack{
			ID:           t.ID,
			Title:        t.Title,
			Artist:       t.Artist,
			Album:        t.Album,
			Duration:     t.DurationSeconds(),
			ArtworkURL:   artURL,
			Format:       apiContainerOf(t.Codec),
			AudioQuality: apiQualityOf(t.Codec),
			ISRC:         t.ISRC,
		})
	}
	writeJSON(w, http.StatusOK, apiTracksResponse{Tracks: out})
}

// handleAPICover menyajikan sampul album dari SQLite untuk sesi konsol aktif.
func (s *server) handleAPICover(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	hash := strings.TrimSpace(r.PathValue("hash"))
	if len(hash) != 64 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
	}
	cover, err := store.GetCover(s.db, hash)
	if err != nil {
		if errors.Is(err, store.ErrCoverNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "library unavailable"})
		return
	}
	etag := `"` + cover.Hash + `"`
	w.Header().Set("Content-Type", cover.Mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	if strings.TrimSpace(strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/")) == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(cover.Data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(cover.Data)
	}
}

func (s *server) handleAPITracksUpstream(w http.ResponseWriter, r *http.Request, q string, limit int) {
	if s.up == nil {
		writeJSON(w, http.StatusBadGateway, apiTracksResponse{
			Tracks: []apiTrack{},
			Error:  "catalogue unreachable",
		})
		return
	}
	payload, err := s.up.Search(r.Context(), q)
	if err != nil {
		var rl *upstream.ErrRateLimited
		if errors.As(err, &rl) {
			w.Header().Set("Retry-After", strconv.Itoa(rl.RetryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiTracksResponse{
				Tracks: []apiTrack{},
				Error:  "upstream rate limited",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, apiTracksResponse{
			Tracks: []apiTrack{},
			Error:  "catalogue unreachable",
		})
		return
	}

	kept := make([]upstream.Track, 0, limit)
	for _, t := range payload.Tracks {
		if !t.Playable || strings.TrimSpace(t.ID) == "" {
			continue
		}
		kept = append(kept, t)
		if len(kept) >= limit {
			break
		}
	}

	ids := make([]string, 0, apiMaxReleaseTitles)
	seen := make(map[string]struct{}, apiMaxReleaseTitles)
	for _, t := range kept {
		if t.ReleaseID == "" {
			continue
		}
		if _, dup := seen[t.ReleaseID]; dup {
			continue
		}
		seen[t.ReleaseID] = struct{}{}
		ids = append(ids, t.ReleaseID)
		if len(ids) >= apiMaxReleaseTitles {
			break
		}
	}
	albums := s.apiReleaseTitles(r.Context(), ids)

	out := make([]apiTrack, 0, len(kept))
	for _, t := range kept {
		out = append(out, apiTrack{
			ID:           t.ID,
			Title:        t.Title,
			Artist:       apiArtistNames(t.ArtistNames),
			Album:        albums[t.ReleaseID],
			Duration:     apiSecondsOf(t.DurationMS),
			ArtworkURL:   t.Artwork,
			Format:       "flac",
			AudioQuality: "LOSSLESS",
			ISRC:         t.ISRC,
		})
	}
	writeJSON(w, http.StatusOK, apiTracksResponse{Tracks: out})
}

func (s *server) apiReleaseTitles(ctx context.Context, ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 || s.up == nil {
		return out
	}
	workers := apiReleaseWorkers
	if workers > len(ids) {
		workers = len(ids)
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	queue := make(chan string)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for id := range queue {
				title, err := s.up.ReleaseTitle(ctx, id)
				if err != nil {
					continue
				}
				mu.Lock()
				out[id] = title
				mu.Unlock()
			}
		}()
	}
	for _, id := range ids {
		queue <- id
	}
	close(queue)
	wg.Wait()
	return out
}

func apiContainerOf(codec string) string {
	switch codec {
	case "alac", "aac":
		return "mp4"
	case "":
		return "flac"
	default:
		return codec
	}
}

func apiQualityOf(codec string) string {
	switch codec {
	case "flac", "alac":
		return "LOSSLESS"
	default:
		return "HIGH"
	}
}

func apiArtistNames(names []string) string {
	cleaned := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			cleaned = append(cleaned, n)
		}
	}
	if len(cleaned) == 0 {
		return "Unknown Artist"
	}
	return strings.Join(cleaned, ", ")
}

func apiSecondsOf(ms float64) int64 {
	if ms <= 0 {
		return 0
	}
	return int64(math.Round(ms / 1000))
}

// ---- API keys -------------------------------------------------------------

type apiLimits struct {
	Days        int   `json:"days"`
	TracksPerIP int   `json:"tracks_per_ip"`
	MaxPerKey   int   `json:"max_per_key"`
	BudgetGB    int   `json:"budget_gb"`
	BudgetBytes int64 `json:"budget_bytes"`
	Slots       int   `json:"slots"`
	KeysPerHour int   `json:"keys_per_hour"`
}

func toAPILimits(l Limits) apiLimits {
	return apiLimits{
		Days:        l.Days,
		TracksPerIP: l.TracksPerIP,
		MaxPerKey:   l.MaxPerKey,
		BudgetGB:    l.BudgetGB,
		BudgetBytes: l.BudgetBytes,
		Slots:       l.Slots,
		KeysPerHour: l.KeysPerHour,
	}
}

type apiKey struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Hint         string `json:"hint"`
	Masked       string `json:"masked"`
	CopyValue    string `json:"copy_value"`
	Status       string `json:"status"`
	StatusLabel  string `json:"status_label"`
	Tone         string `json:"tone"`
	CreatedAt    int64  `json:"created_at"`
	Created      string `json:"created"`
	ExpiresAt    int64  `json:"expires_at"`
	ExpiresLabel string `json:"expires_label"`
	DaysLeft     int    `json:"days_left"`
	DaysTotal    int    `json:"days_total"`
	Unlimited    bool   `json:"unlimited"`
	Revoked      bool   `json:"revoked"`
	QuotaText    string `json:"quota_text"`
	DailyTracks  *int   `json:"daily_tracks"`
	DailyMB      *int   `json:"daily_mb"`
	DailyGB      string `json:"daily_gb"`
	Slots        *int   `json:"slots"`
	UserID       *int64 `json:"user_id,omitempty"`
}

type apiUserUsage struct {
	TracksToday int64 `json:"tracks_today"`
	BytesToday  int64 `json:"bytes_today"`
	KeyCount    int   `json:"key_count"`
	ActiveCount int   `json:"active_count"`
}

type apiKeysListResponse struct {
	Keys   []apiKey      `json:"keys"`
	Total  int           `json:"total"`
	Page   int           `json:"page"`
	Pages  int           `json:"pages"`
	Limit  int           `json:"limit"`
	Limits apiLimits     `json:"limits"`
	Usage  *apiUserUsage `json:"usage,omitempty"`
}

func (s *server) toAPIKey(k *store.Key) apiKey {
	now := s.now()
	row := keyRow(k, now.Unix())
	st := store.StatusOf(k, now.Unix())
	return apiKey{
		ID:           row.ID,
		Name:         row.Name,
		Hint:         row.Hint,
		Masked:       row.Masked,
		CopyValue:    row.CopyValue,
		Status:       string(st),
		StatusLabel:  row.Status,
		Tone:         row.Tone,
		CreatedAt:    k.CreatedAt,
		Created:      row.Created,
		ExpiresAt:    row.ExpiresAt,
		ExpiresLabel: row.ExpiresLabel,
		DaysLeft:     daysBetween(now, k.ExpiresAt),
		DaysTotal:    row.DaysTotal,
		Unlimited:    row.Unlimited,
		Revoked:      row.Revoked,
		QuotaText:    row.QuotaText,
		DailyTracks:  row.DailyTracks,
		DailyMB:      row.DailyMB,
		DailyGB:      row.DailyGB,
		Slots:        row.Slots,
		UserID:       k.UserID,
	}
}

// handleAPIKeysList mengembalikan daftar key: owner mendapat semua key (atau
// miliknya sendiri bila scope=mine), member selalu hanya mendapat miliknya.
func (s *server) handleAPIKeysList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	lim := toAPILimits(limitsOf(s.settings()))
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	status := normalStatus(q.Get("status"))
	sortBy := normalSort(q.Get("sort"))
	mineOnly := !u.IsOwner() || strings.TrimSpace(q.Get("scope")) == "mine"

	if mineOnly {
		keys, err := store.KeysByUser(s.db, u.ID)
		if err != nil {
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list keys"})
			return
		}
		bytesToday, tracksToday, err := store.UsageTodayForUser(s.db, u.ID, wibDay(s.now()))
		if err != nil {
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load usage"})
			return
		}

		nowUnix := s.now().Unix()
		activeCount := 0
		out := make([]apiKey, 0, len(keys))
		ql := strings.ToLower(query)
		for _, k := range keys {
			st := store.StatusOf(k, nowUnix)
			if st == store.Aktif {
				activeCount++
			}
			if status != "" && string(st) != status {
				continue
			}
			if ql != "" &&
				!strings.Contains(strings.ToLower(k.Note), ql) &&
				!strings.Contains(strings.ToLower(k.Hint), ql) {
				continue
			}
			out = append(out, s.toAPIKey(k))
		}
		writeJSON(w, http.StatusOK, apiKeysListResponse{
			Keys:   out,
			Total:  len(out),
			Page:   1,
			Pages:  1,
			Limit:  len(out),
			Limits: lim,
			Usage: &apiUserUsage{
				TracksToday: tracksToday,
				BytesToday:  bytesToday,
				KeyCount:    len(keys),
				ActiveCount: activeCount,
			},
		})
		return
	}

	page := clampInt(atoi(q.Get("page")), 1, 1_000_000)
	limit := apiDefaultKeyLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		limit = clampInt(atoi(raw), 1, apiMaxKeyLimit)
	}
	list, total, err := store.ListKeys(s.db, store.ListOpts{
		Query:  query,
		Status: store.Status(status),
		Sort:   sortBy,
		Limit:  limit,
		Offset: (page - 1) * limit,
	})
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list keys"})
		return
	}
	pages := (total + limit - 1) / limit
	if pages == 0 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	out := make([]apiKey, 0, len(list))
	for _, k := range list {
		out = append(out, s.toAPIKey(k))
	}
	writeJSON(w, http.StatusOK, apiKeysListResponse{
		Keys:   out,
		Total:  total,
		Page:   page,
		Pages:  pages,
		Limit:  limit,
		Limits: lim,
	})
}

// handleAPIKeysCreate menerbitkan key baru. user_id selalu diambil dari sesi,
// bukan dari body request. Member terkena batas buat_key_per_jam dan tidak
// boleh memasang override kuota/unlimited/durasi khusus.
func (s *server) handleAPIKeysCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Name        string   `json:"name"`
		Note        string   `json:"note"`
		Days        *int     `json:"days"`
		Unlimited   bool     `json:"unlimited"`
		DailyTracks *int     `json:"daily_tracks"`
		DailyGB     *float64 `json:"daily_gb"`
		DailyMB     *int     `json:"daily_mb"`
		Slots       *int     `json:"slots"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	note := strings.TrimSpace(body.Name)
	if note == "" {
		note = strings.TrimSpace(body.Note)
	}
	if note == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "name is required", Field: "name", Detail: "Nama addon wajib diisi."})
		return
	}
	if utf8.RuneCountInString(note) > store.MaxNoteLen {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "name too long",
			Field:  "name",
			Detail: fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen),
		})
		return
	}

	settings := s.settings()
	userID := u.ID
	opts := store.CreateOpts{
		Note:   note,
		Days:   settings.DurasiMaksimalKey,
		UserID: &userID,
	}

	if !u.IsOwner() {
		if body.Unlimited || body.Days != nil || body.DailyTracks != nil || body.DailyGB != nil || body.DailyMB != nil || body.Slots != nil {
			writeJSON(w, http.StatusForbidden, apiError{Error: "forbidden", Detail: "Override kuota hanya untuk owner."})
			return
		}
		if ok, wait := s.keys.Allow("buat:user:"+itoa64(u.ID), settings.BuatKeyPerJam, auth.KeyCreateWindow); !ok {
			secs := int(math.Ceil(wait.Seconds()))
			if secs < 1 {
				secs = 60
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeJSON(w, http.StatusTooManyRequests, apiError{
				Error: "rate limited",
				Detail: fmt.Sprintf("Batas %d key per jam tercapai. Coba lagi dalam %d menit.",
					settings.BuatKeyPerJam, retryMinutesFromDur(wait)),
			})
			return
		}
	} else {
		opts.Unlimited = body.Unlimited
		if body.Days != nil {
			opts.Days = *body.Days
		}
		if body.DailyTracks != nil {
			if *body.DailyTracks < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid daily_tracks", Field: "daily_tracks"})
				return
			}
			if *body.DailyTracks > 0 {
				v := *body.DailyTracks
				opts.DailyTracks = &v
			}
		}
		mb, err := parseAPIDailyMB(body.DailyGB, body.DailyMB, settings.BudgetHarian)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid daily_gb", Field: "daily_gb", Detail: err.Error()})
			return
		}
		if mb != nil && *mb > 0 {
			opts.DailyMB = mb
		}
		if body.Slots != nil {
			if *body.Slots < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid slots", Field: "slots"})
				return
			}
			if *body.Slots > 0 {
				v := *body.Slots
				opts.Slots = &v
			}
		}
	}

	created, err := store.CreateKey(s.db, opts)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) || errors.Is(err, store.ErrOverMaxDays) || errors.Is(err, store.ErrOverMaxTracks) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid key options", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create key"})
		return
	}

	k, err := store.FindByID(s.db, created.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load created key"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":   s.toAPIKey(k),
		"plain": created.Plain,
	})
}

// handleAPIKeysRevoke mencabut satu key. Key milik akun lain dijawab 404
// (bukan 403) agar keberadaan key orang lain tidak bocor.
func (s *server) handleAPIKeysRevoke(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	k, err := store.FindByID(s.db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load key"})
		return
	}
	if !u.IsOwner() && (k.UserID == nil || *k.UserID != u.ID) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if err := store.RevokeByIDAs(s.db, id, &u.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to revoke key"})
		return
	}
	updated, err := store.FindByID(s.db, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKey(updated)})
}

// handleAPIKeysPatch mengubah atribut satu key (khusus owner).
func (s *server) handleAPIKeysPatch(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	var body struct {
		Note        *string  `json:"note"`
		Name        *string  `json:"name"`
		Status      *string  `json:"status"`
		Days        *int     `json:"days"`
		Unlimited   *bool    `json:"unlimited"`
		DailyTracks *int     `json:"daily_tracks"`
		DailyGB     *float64 `json:"daily_gb"`
		DailyMB     *int     `json:"daily_mb"`
		Slots       *int     `json:"slots"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	settings := s.settings()
	var patch store.KeyPatch

	notePtr := body.Note
	if notePtr == nil {
		notePtr = body.Name
	}
	if notePtr != nil {
		note := strings.TrimSpace(*notePtr)
		if utf8.RuneCountInString(note) > store.MaxNoteLen {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "name too long",
				Field:  "note",
				Detail: fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen),
			})
			return
		}
		patch.Note = &note
	}
	if body.Status != nil {
		st := store.Status(strings.TrimSpace(*body.Status))
		if !st.Valid() || st == store.Kedaluwarsa {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid status", Field: "status"})
			return
		}
		patch.Status = &st
	}
	if body.Days != nil {
		v := *body.Days
		patch.Days = &v
	}
	if body.Unlimited != nil {
		v := *body.Unlimited
		patch.Unlimited = &v
	}
	if body.DailyTracks != nil {
		if *body.DailyTracks < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid daily_tracks", Field: "daily_tracks"})
			return
		}
		v := *body.DailyTracks
		patch.DailyTracks = &v
	}
	mb, err := parseAPIDailyMB(body.DailyGB, body.DailyMB, settings.BudgetHarian)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid daily_gb", Field: "daily_gb", Detail: err.Error()})
		return
	}
	if mb != nil {
		patch.DailyMB = mb
	}
	if body.Slots != nil {
		if *body.Slots < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid slots", Field: "slots"})
			return
		}
		v := *body.Slots
		patch.Slots = &v
	}

	if err := store.UpdateKey(s.db, id, patch); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		if errors.Is(err, store.ErrInvalid) || errors.Is(err, store.ErrOverMaxDays) || errors.Is(err, store.ErrOverMaxTracks) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid patch", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update key"})
		return
	}

	updated, err := store.FindByID(s.db, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKey(updated)})
}

// handleAPIKeysRestore membatalkan pencabutan satu key (khusus owner).
func (s *server) handleAPIKeysRestore(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if err := store.RestoreByID(s.db, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to restore key"})
		return
	}
	updated, err := store.FindByID(s.db, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKey(updated)})
}

// handleAPIKeysDelete menghapus satu key permanen beserta usage-nya (khusus owner).
func (s *server) handleAPIKeysDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if err := store.DeleteByID(s.db, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// handleAPIKeysRevokeAll mencabut semua key aktif (khusus owner).
func (s *server) handleAPIKeysRevokeAll(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	n, err := store.RevokeAll(s.db)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to revoke keys"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

// parseAPIDailyMB membaca batas data dari daily_gb (atau daily_mb) dan
// memastikan tidak melebihi budget global (sama dengan aturan SSR).
func parseAPIDailyMB(dailyGB *float64, dailyMB *int, budgetGB int) (*int, error) {
	if dailyGB != nil {
		gb := *dailyGB
		if math.IsNaN(gb) || math.IsInf(gb, 0) || gb < 0 {
			return nil, errors.New("daily_gb tidak valid")
		}
		mb := int(math.Round(gb * 1024))
		if mb > budgetGB*1024 {
			return nil, fmt.Errorf("daily_gb %d MB melebihi budget harian %d GB", mb, budgetGB)
		}
		return &mb, nil
	}
	if dailyMB != nil {
		mb := *dailyMB
		if mb < 0 {
			return nil, errors.New("daily_mb tidak boleh negatif")
		}
		if mb > budgetGB*1024 {
			return nil, fmt.Errorf("daily_mb %d MB melebihi budget harian %d GB", mb, budgetGB)
		}
		return &mb, nil
	}
	return nil, nil
}
