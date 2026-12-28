package console

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/store"
)

// ---- Fase 2: API katalog (/api/v1/tracks) & key (/api/v1/keys) ------------

const (
	apiDefaultTrackLimit = 15
	apiMaxTrackLimit     = 100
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

// handleAPITracks mencari katalog lokal (SQLite FTS5).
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

	s.handleAPITracksLocal(w, r, q, limit)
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

// handleAPICover menyajikan sampul album dari SQLite hanya bila sampul dirujuk
// oleh minimal satu track yang terlihat oleh akun pemanggil.
func (s *server) handleAPICover(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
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
	visible, err := store.CoverVisibleTo(s.db, u.ID, hash)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "library unavailable"})
		return
	}
	if !visible {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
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

// ---- API keys -------------------------------------------------------------

type apiLimits struct {
	Days             int   `json:"days"`
	UserMaxDays      int   `json:"user_max_days,omitempty"`
	AllowNeverExpire bool  `json:"allow_never_expire"`
	SecretBackup     bool  `json:"secret_backup"`
	TracksPerIP      int   `json:"tracks_per_ip"`
	MaxPerKey        int   `json:"max_per_key"`
	BudgetGB         int   `json:"budget_gb"`
	BudgetBytes      int64 `json:"budget_bytes"`
	Slots            int   `json:"slots"`
	KeysPerHour      int   `json:"keys_per_hour"`
}

func toAPILimits(l Limits) apiLimits {
	return apiLimits{
		Days:        l.Days,
		UserMaxDays: l.Days,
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
	HasSecret    bool   `json:"has_secret"`
	Status       string `json:"status"`
	StatusLabel  string `json:"status_label"`
	Tone         string `json:"tone"`
	CreatedAt    int64  `json:"created_at"`
	Created      string `json:"created"`
	ExpiresAt    int64  `json:"expires_at"`
	ExpiresLabel string `json:"expires_label"`
	DaysLeft     int    `json:"days_left"`
	DaysTotal    int    `json:"days_total"`
	NeverExpire  bool   `json:"never_expire"`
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

var monthEN = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

func dateForLang(unix int64, lang string) string {
	if unix <= 0 {
		if lang == "en" {
			return "Never"
		}
		return "Selamanya"
	}
	if lang == "en" {
		t := time.Unix(unix, 0).In(config.WIB)
		return fmt.Sprintf("%d %s %d", t.Day(), monthEN[int(t.Month())-1], t.Year())
	}
	return dateID(unix)
}

func statusLabelForLang(s store.Status, unlimited bool, lang string) string {
	if lang != "en" {
		return statusLabel(s, unlimited)
	}
	if unlimited {
		return "Unlimited"
	}
	switch s {
	case store.Aktif:
		return "Active"
	case store.Dicabut:
		return "Revoked"
	default:
		return "Expired"
	}
}

func quotaTextForLang(k *store.Key, lang string) string {
	if lang != "en" {
		return quotaText(k)
	}
	if k == nil {
		return "—"
	}
	if k.Unlimited {
		return "Unlimited"
	}
	parts := make([]string, 0, 3)
	if k.DailyTracks != nil && *k.DailyTracks == store.KeyLimitUnlimited {
		parts = append(parts, "tracks ∞")
	} else if k.DailyTracks != nil && *k.DailyTracks > 0 {
		parts = append(parts, rp(*k.DailyTracks)+" tracks")
	}
	if k.DailyMB != nil && *k.DailyMB == store.KeyLimitUnlimited {
		parts = append(parts, "GB ∞")
	} else if label := gbLabel(k.DailyMB); label != "" {
		parts = append(parts, label+" GB")
	}
	if k.Slots != nil && *k.Slots == store.KeyLimitUnlimited {
		parts = append(parts, "slots ∞")
	}
	if len(parts) == 0 {
		return "Follows IP quota"
	}
	return strings.Join(parts, " · ") + " / day"
}

func (s *server) toAPIKey(k *store.Key) apiKey {
	return s.toAPIKeyLang(k, "id")
}

func (s *server) toAPIKeyReq(r *http.Request, k *store.Key) apiKey {
	return s.toAPIKeyLang(k, reqLang(r))
}

func (s *server) toAPIKeyLang(k *store.Key, lang string) apiKey {
	now := s.now()
	row := keyRow(k, now.Unix())
	st := store.StatusOf(k, now.Unix())
	never := k.ExpiresAt == 0
	return apiKey{
		ID:           row.ID,
		Name:         row.Name,
		Hint:         row.Hint,
		Masked:       row.Masked,
		CopyValue:    row.CopyValue,
		HasSecret:    len(k.SecretEnc) > 0,
		Status:       string(st),
		StatusLabel:  statusLabelForLang(st, k.Unlimited, lang),
		Tone:         row.Tone,
		CreatedAt:    k.CreatedAt,
		Created:      dateForLang(k.CreatedAt, lang),
		ExpiresAt:    row.ExpiresAt,
		ExpiresLabel: dateForLang(k.ExpiresAt, lang),
		DaysLeft:     daysBetween(now, k.ExpiresAt),
		DaysTotal:    row.DaysTotal,
		NeverExpire:  never,
		Unlimited:    row.Unlimited,
		Revoked:      row.Revoked,
		QuotaText:    quotaTextForLang(k, lang),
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
	settings := s.settings()
	lim := toAPILimits(limitsOf(settings))
	lim.AllowNeverExpire = hasAdminAccess(r, u) || settings.AllowNeverExpireKeys != 0
	_, encErr := s.encryptionKey()
	lim.SecretBackup = encErr == nil
	if hasAdminAccess(r, u) {
		lim.UserMaxDays = settings.DurasiMaksimalKey
	} else {
		td := store.ResolveTier(s.db, settings, u.Tier)
		days := td.KeyDays
		if days < 1 || days > settings.DurasiMaksimalKey {
			days = settings.DurasiMaksimalKey
		}
		lim.UserMaxDays = days
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	status := normalStatus(q.Get("status"))
	sortBy := normalSort(q.Get("sort"))
	mineOnly := !hasAdminAccess(r, u) || strings.TrimSpace(q.Get("scope")) == "mine"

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
			out = append(out, s.toAPIKeyReq(r, k))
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
		out = append(out, s.toAPIKeyReq(r, k))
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

func keySecretAAD(id int64) []byte {
	return []byte(fmt.Sprintf("key:%d:secret", id))
}

func (s *server) handleAPIKeysSecret(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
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
	if k.UserID == nil || *k.UserID != u.ID {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if k.RevokedAt != nil {
		writeJSON(w, http.StatusConflict, apiError{
			Error:  "key revoked",
			Detail: trReq(r, "Revoked keys cannot be copied.", "Key yang sudah dicabut tidak dapat disalin."),
		})
		return
	}
	if len(k.SecretEnc) == 0 {
		writeJSON(w, http.StatusNotFound, apiError{
			Error:  "secret unavailable",
			Detail: trReq(r, "This legacy key has no encrypted backup. Create a new key to copy the full value.", "Key lama ini tidak memiliki salinan terenkripsi. Buat key baru untuk menyalin nilai penuh."),
		})
		return
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "encryption unavailable",
			Detail: trReq(r, "Server encryption key is not configured.", "Kunci enkripsi server belum dikonfigurasi."),
		})
		return
	}
	plain, err := secretbox.Open(encKey, k.SecretEnc, keySecretAAD(k.ID))
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to decrypt key"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"plain": string(plain)})
}

// handleAPIKeysCreate menerbitkan key baru. user_id selalu diambil dari sesi,
// bukan dari body request. Member terkena batas buat_key_per_jam dan tidak
// boleh memasang override kuota/unlimited/durasi khusus.
func (s *server) handleAPIKeysCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Name        string   `json:"name"`
		Note        string   `json:"note"`
		Tier        string   `json:"tier"`
		Days        *int     `json:"days"`
		NeverExpire *bool    `json:"never_expire"`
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

	note := strings.TrimSpace(body.Name)
	if note == "" {
		note = strings.TrimSpace(body.Note)
	}
	if note == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "name is required", Field: "name", Detail: trReq(r, "Addon name is required.", "Nama addon wajib diisi.")})
		return
	}
	if utf8.RuneCountInString(note) > store.MaxNoteLen {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "name too long",
			Field: "name",
			Detail: trReq(
				r,
				fmt.Sprintf("Addon name must be at most %d characters.", store.MaxNoteLen),
				fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen),
			),
		})
		return
	}

	settings := s.settings()
	userID := u.ID
	applyTemplate := func(opts *store.CreateOpts, tier store.Tier, allowUnlimited bool) {
		td := store.ResolveTier(s.db, settings, tier)
		days := td.KeyDays
		if days < 1 {
			days = settings.DurasiMaksimalKey
		}
		if days > settings.DurasiMaksimalKey {
			days = settings.DurasiMaksimalKey
		}
		opts.Days = days
		if allowUnlimited {
			opts.Unlimited = td.KeyUnlimited
		}
		if td.DailyTracksUnlimited {
			v := store.KeyLimitUnlimited
			opts.DailyTracks = &v
		} else if td.DailyTracks > 0 {
			v := min(td.DailyTracks, settings.KuotaMaksPerKey)
			opts.DailyTracks = &v
		}
		if td.DailyMBUnlimited {
			v := store.KeyLimitUnlimited
			opts.DailyMB = &v
		} else if td.DailyMB > 0 {
			maxMB := settings.BudgetHarian * 1024
			if v := min(td.DailyMB, maxMB); v > 0 {
				opts.DailyMB = &v
			}
		}
		if td.SlotsUnlimited {
			v := store.KeyLimitUnlimited
			opts.Slots = &v
		} else if td.Slots > 0 {
			v := td.Slots
			opts.Slots = &v
		}
	}

	opts := store.CreateOpts{
		Note:   note,
		Days:   settings.DurasiMaksimalKey,
		UserID: &userID,
	}

	if !hasAdminAccess(r, u) {
		if body.Tier != "" || body.Unlimited != nil || body.DailyTracks != nil || body.DailyGB != nil || body.DailyMB != nil || body.Slots != nil {
			writeJSON(w, http.StatusForbidden, apiError{Error: "forbidden", Detail: trReq(r, "Quota overrides are restricted to owners.", "Override kuota hanya untuk owner.")})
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
				Detail: trReq(
					r,
					fmt.Sprintf("Limit of %d keys per hour reached. Try again in %d minutes.", settings.BuatKeyPerJam, retryMinutesFromDur(wait)),
					fmt.Sprintf("Batas %d key per jam tercapai. Coba lagi dalam %d menit.", settings.BuatKeyPerJam, retryMinutesFromDur(wait)),
				),
			})
			return
		}
		// Otomatis terapkan batas numerik template sesuai tier akun member.
		// Flag unlimited tetap khusus owner agar kuota per-IP & budget global server tetap berlaku.
		applyTemplate(&opts, u.Tier, false)
		maxDays := opts.Days
		if body.NeverExpire != nil && *body.NeverExpire {
			if settings.AllowNeverExpireKeys == 0 {
				writeJSON(w, http.StatusForbidden, apiError{
					Error:  "forbidden",
					Field:  "never_expire",
					Detail: trReq(r, "Never-expiring keys are disabled by server policy.", "Key tanpa kedaluwarsa dinonaktifkan oleh kebijakan server."),
				})
				return
			}
			opts.NeverExpire = true
		} else if body.Days != nil {
			if *body.Days < 1 || *body.Days > maxDays {
				writeJSON(w, http.StatusBadRequest, apiError{
					Error: "invalid days",
					Field: "days",
					Detail: trReq(
						r,
						fmt.Sprintf("Validity must be between 1 and %d days for your tier.", maxDays),
						fmt.Sprintf("Masa berlaku harus antara 1 sampai %d hari untuk tier Anda.", maxDays),
					),
				})
				return
			}
			opts.Days = *body.Days
		}
	} else {
		if rawTier := store.NormalizeTierSlug(body.Tier); rawTier != "" {
			td, terr := store.TierBySlug(s.db, rawTier)
			if terr != nil {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid tier", Field: "tier", Detail: trReq(r, "Tier not found.", "Tier tidak ditemukan.")})
				return
			}
			applyTemplate(&opts, store.Tier(td.Slug), true)
		}
		if body.Unlimited != nil {
			opts.Unlimited = *body.Unlimited
		}
		if body.NeverExpire != nil && *body.NeverExpire {
			opts.NeverExpire = true
		} else if body.Days != nil {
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
			} else {
				opts.DailyTracks = nil
			}
		}
		mb, err := parseAPIDailyMB(body.DailyGB, body.DailyMB, settings.BudgetHarian)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid daily_gb", Field: "daily_gb", Detail: err.Error()})
			return
		}
		if mb != nil {
			if *mb > 0 {
				opts.DailyMB = mb
			} else {
				opts.DailyMB = nil
			}
		}
		if body.Slots != nil {
			if *body.Slots < 0 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid slots", Field: "slots"})
				return
			}
			if *body.Slots > 0 {
				v := *body.Slots
				opts.Slots = &v
			} else {
				opts.Slots = nil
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

	if encKey, eerr := s.encryptionKey(); eerr == nil {
		if ct, serr := secretbox.Seal(encKey, []byte(created.Plain), keySecretAAD(created.ID)); serr == nil {
			if err := store.SetKeySecret(s.db, created.ID, ct); err != nil {
				slogError(r, err)
			}
		} else {
			slogError(r, serr)
		}
	}

	k, err := store.FindByID(s.db, created.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load created key"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":   s.toAPIKeyReq(r, k),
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
	if !hasAdminAccess(r, u) && (k.UserID == nil || *k.UserID != u.ID) {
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
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKeyReq(r, updated)})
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
		NeverExpire *bool    `json:"never_expire"`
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
				Error: "name too long",
				Field: "note",
				Detail: trReq(
					r,
					fmt.Sprintf("Addon name must be at most %d characters.", store.MaxNoteLen),
					fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen),
				),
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
	if body.NeverExpire != nil {
		v := *body.NeverExpire
		patch.NeverExpire = &v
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
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKeyReq(r, updated)})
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
	writeJSON(w, http.StatusOK, map[string]any{"key": s.toAPIKeyReq(r, updated)})
}

// handleAPIKeysDelete menghapus satu key permanen beserta usage-nya.
// Owner dapat menghapus key mana pun; member hanya boleh menghapus key miliknya sendiri.
func (s *server) handleAPIKeysDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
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
	if !hasAdminAccess(r, u) && (k.UserID == nil || *k.UserID != u.ID) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if err := store.DeleteByIDAs(s.db, id, &u.ID); err != nil {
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
