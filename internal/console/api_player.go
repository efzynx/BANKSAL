package console

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// ---- Fase 2: BANKSAL Native Player API (/api/v1/library/*, personal, tokens) ----

type apiPlayerTrack struct {
	ID                 string  `json:"id"`
	Title              string  `json:"title"`
	Artist             string  `json:"artist"`
	Album              string  `json:"album"`
	AlbumArtist        string  `json:"album_artist,omitempty"`
	TrackNo            int     `json:"track_no,omitempty"`
	DiscNo             int     `json:"disc_no,omitempty"`
	Year               int     `json:"year,omitempty"`
	DurationMS         int64   `json:"duration_ms"`
	Duration           int64   `json:"duration"`
	Codec              string  `json:"codec"`
	Container          string  `json:"container"`
	Quality            string  `json:"quality"`
	SampleRate         int     `json:"sample_rate,omitempty"`
	BitDepth           int     `json:"bit_depth,omitempty"`
	Channels           int     `json:"channels,omitempty"`
	Bitrate            int64   `json:"bitrate,omitempty"`
	SizeBytes          int64   `json:"size_bytes"`
	ISRC               string  `json:"isrc,omitempty"`
	CoverHash          string  `json:"cover_hash,omitempty"`
	CoverURL           string  `json:"cover_url,omitempty"`
	Scope              string  `json:"scope"`
	Visibility         string  `json:"visibility,omitempty"`
	DownloadAllowed    bool    `json:"download_allowed"`
	DownloadDenyReason string  `json:"download_deny_reason,omitempty"`
	OwnerUserID        int64   `json:"owner_user_id,omitempty"`
	OwnerUsername      string  `json:"owner_username,omitempty"`
	OwnerDisplay       string  `json:"owner_display,omitempty"`
	StorageID          *string `json:"storage_id,omitempty"`
	HasLyrics          bool    `json:"has_lyrics"`
	LyricsSynced       bool    `json:"lyrics_synced"`
	Favorite           bool    `json:"favorite"`
	AddedAt            int64   `json:"added_at"`
	PlaylistPosition   *int    `json:"playlist_position,omitempty"`
}

func toAPIPlayerTrackBase(t store.Track, fav bool, viewerUserID int64, tierCanDownload bool) apiPlayerTrack {
	coverURL := ""
	if t.CoverHash != "" {
		coverURL = "/api/v1/covers/" + t.CoverHash
	}
	scope := t.Scope
	if scope == "" {
		scope = store.TrackScopeGlobal
	}
	visibility := ""
	if scope == store.TrackScopePersonal {
		v := t.Visibility
		if v == "" {
			v = store.TrackVisibilityPrivate
		}
		visibility = v
	}
	isOwner := viewerUserID > 0 && scope == store.TrackScopePersonal && t.OwnerUserID != nil && *t.OwnerUserID == viewerUserID
	isBYOPublicDownload := scope == store.TrackScopePersonal && t.StorageID != nil && strings.TrimSpace(*t.StorageID) != "" && visibility == store.TrackVisibilityPublicDownload
	downloadAllowed := true
	denyReason := ""
	if !isOwner {
		if scope == store.TrackScopePersonal && visibility != store.TrackVisibilityPublicDownload {
			downloadAllowed = false
			denyReason = downloadDenyOwnerStreamOnly
		} else if !isBYOPublicDownload && !tierCanDownload {
			downloadAllowed = false
			denyReason = downloadDenyTierUpgrade
		}
	}
	return apiPlayerTrack{
		ID:                 t.ID,
		Title:              t.Title,
		Artist:             t.Artist,
		Album:              t.Album,
		AlbumArtist:        t.AlbumArtist,
		TrackNo:            t.TrackNo,
		DiscNo:             t.DiscNo,
		Year:               t.Year,
		DurationMS:         t.DurationMS,
		Duration:           t.DurationSeconds(),
		Codec:              t.Codec,
		Container:          apiContainerOf(t.Codec),
		Quality:            apiQualityOf(t.Codec),
		SampleRate:         t.SampleRate,
		BitDepth:           t.BitDepth,
		Channels:           t.Channels,
		Bitrate:            t.Bitrate,
		SizeBytes:          t.SizeBytes,
		ISRC:               t.ISRC,
		CoverHash:          t.CoverHash,
		CoverURL:           coverURL,
		Scope:              scope,
		Visibility:         visibility,
		DownloadAllowed:    downloadAllowed,
		DownloadDenyReason: denyReason,
		StorageID:          t.StorageID,
		HasLyrics:          t.LyricsText != "",
		LyricsSynced:       t.LyricsSynced,
		Favorite:           fav,
		AddedAt:            t.AddedAt,
	}
}

// attachPublicVaultOwner menambahkan kredit pemilik hanya untuk track Vault
// yang dipublikasikan (public_stream/public_download). Track privat dan track
// Global tidak membawa identitas pemilik.
func (s *server) attachPublicVaultOwner(out *apiPlayerTrack, t store.Track, cache map[int64]*store.User) {
	if out == nil || t.Scope != store.TrackScopePersonal || t.OwnerUserID == nil {
		return
	}
	if out.Visibility != store.TrackVisibilityPublicStream && out.Visibility != store.TrackVisibilityPublicDownload {
		return
	}
	ownerID := *t.OwnerUserID
	if ownerID <= 0 {
		return
	}
	owner, seen := cache[ownerID]
	if !seen {
		if u, err := store.UserByID(s.db, ownerID); err == nil {
			owner = u
		}
		cache[ownerID] = owner
	}
	if owner == nil || strings.TrimSpace(owner.Username) == "" {
		return
	}
	out.OwnerUserID = ownerID
	out.OwnerUsername = owner.Username
	if display := strings.TrimSpace(owner.DisplayName); display != "" {
		out.OwnerDisplay = display
	}
}

func (s *server) userCanDownloadByTier(r *http.Request, u *store.User) bool {
	if u == nil {
		return false
	}
	if hasAdminAccess(r, u) {
		return true
	}
	return store.ResolveTier(s.db, s.settings(), u.Tier).CanDownload
}

func (s *server) toAPIPlayerTrack(r *http.Request, u *store.User, t store.Track, fav bool) apiPlayerTrack {
	uid := int64(0)
	if u != nil {
		uid = u.ID
	}
	out := toAPIPlayerTrackBase(t, fav, uid, s.userCanDownloadByTier(r, u))
	s.attachPublicVaultOwner(&out, t, make(map[int64]*store.User))
	return out
}

func (s *server) toAPIPlayerTracks(r *http.Request, u *store.User, tracks []store.Track) []apiPlayerTrack {
	uid := int64(0)
	if u != nil {
		uid = u.ID
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	favs, _ := store.FavoriteIDSet(s.db, uid, ids)
	tierCanDL := s.userCanDownloadByTier(r, u)
	out := make([]apiPlayerTrack, len(tracks))
	ownerCache := make(map[int64]*store.User)
	for i, t := range tracks {
		out[i] = toAPIPlayerTrackBase(t, favs[t.ID], uid, tierCanDL)
		s.attachPublicVaultOwner(&out[i], t, ownerCache)
	}
	return out
}

type apiAlbumSummary struct {
	Album      string `json:"album"`
	Artist     string `json:"artist"`
	Year       int    `json:"year,omitempty"`
	CoverHash  string `json:"cover_hash,omitempty"`
	CoverURL   string `json:"cover_url,omitempty"`
	TrackCount int    `json:"track_count"`
	DurationMS int64  `json:"duration_ms"`
	Scope      string `json:"scope"`
	AddedAt    int64  `json:"added_at"`
}

type apiArtistSummary struct {
	Artist     string `json:"artist"`
	AlbumCount int    `json:"album_count"`
	TrackCount int    `json:"track_count"`
	CoverHash  string `json:"cover_hash,omitempty"`
	CoverURL   string `json:"cover_url,omitempty"`
}

// handleAPILibraryAlbums mengembalikan daftar album yang terlihat oleh user
// sesuai filter scope=all|global|personal.
func (s *server) handleAPILibraryAlbums(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	q := r.URL.Query()
	scope := store.NormalizeScope(q.Get("scope"))
	limit := clampInt(atoiDefault(q.Get("limit"), 40), 1, 200)
	offset := clampInt(atoiDefault(q.Get("offset"), 0), 0, 1_000_000)

	albums, total, err := store.ListAlbumsScoped(s.db, u.ID, scope, q.Get("q"), q.Get("sort"), limit, offset)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list albums"})
		return
	}
	out := make([]apiAlbumSummary, len(albums))
	for i, a := range albums {
		coverURL := ""
		if a.CoverHash != "" {
			coverURL = "/api/v1/covers/" + a.CoverHash
		}
		out[i] = apiAlbumSummary{
			Album:      a.Album,
			Artist:     a.Artist,
			Year:       a.Year,
			CoverHash:  a.CoverHash,
			CoverURL:   coverURL,
			TrackCount: a.TrackCount,
			DurationMS: a.DurationMS,
			Scope:      a.Scope,
			AddedAt:    a.AddedAt,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"albums": out,
		"total":  total,
		"limit":  limit,
		"offset": offset,
		"scope":  string(scope),
	})
}

// handleAPILibraryArtists mengembalikan daftar artis yang terlihat oleh user.
func (s *server) handleAPILibraryArtists(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	q := r.URL.Query()
	scope := store.NormalizeScope(q.Get("scope"))
	limit := clampInt(atoiDefault(q.Get("limit"), 50), 1, 200)
	offset := clampInt(atoiDefault(q.Get("offset"), 0), 0, 1_000_000)

	artists, total, err := store.ListArtistsScoped(s.db, u.ID, scope, q.Get("q"), limit, offset)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list artists"})
		return
	}
	out := make([]apiArtistSummary, len(artists))
	for i, a := range artists {
		coverURL := ""
		if a.CoverHash != "" {
			coverURL = "/api/v1/covers/" + a.CoverHash
		}
		out[i] = apiArtistSummary{
			Artist:     a.Artist,
			AlbumCount: a.AlbumCount,
			TrackCount: a.TrackCount,
			CoverHash:  a.CoverHash,
			CoverURL:   coverURL,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"artists": out,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
		"scope":   string(scope),
	})
}

// handleAPILibraryTracks menjelajah atau mencari track (FTS5 saat q diisi)
// dengan isolasi ketat Global vs Vault Pribadi milik u.ID.
func (s *server) handleAPILibraryTracks(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	q := r.URL.Query()
	scope := store.NormalizeScope(q.Get("scope"))
	query := strings.TrimSpace(q.Get("q"))
	limit := clampInt(atoiDefault(q.Get("limit"), 50), 1, 500)
	offset := clampInt(atoiDefault(q.Get("offset"), 0), 0, 1_000_000)

	if query != "" {
		tracks, err := store.SearchTracksScoped(s.db, u.ID, scope, query, limit)
		if err != nil {
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to search tracks"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tracks": s.toAPIPlayerTracks(r, u, tracks),
			"total":  len(tracks),
			"limit":  limit,
			"offset": 0,
			"scope":  string(scope),
		})
		return
	}

	tracks, total, err := store.ListTracksScoped(s.db, u.ID, store.TrackListOpts{
		Scope:     scope,
		Artist:    q.Get("artist"),
		Album:     q.Get("album"),
		StorageID: q.Get("storage_id"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list tracks"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tracks": s.toAPIPlayerTracks(r, u, tracks),
		"total":  total,
		"limit":  limit,
		"offset": offset,
		"scope":  string(scope),
	})
}

// handleAPILibraryTrackGet mengembalikan detail satu track bila terlihat oleh u.ID.
func (s *server) handleAPILibraryTrackGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load track"})
		return
	}
	favs, _ := store.FavoriteIDSet(s.db, u.ID, []string{t.ID})
	writeJSON(w, http.StatusOK, map[string]any{
		"track": s.toAPIPlayerTrack(r, u, *t, favs[t.ID]),
	})
}

const playerSlotRetryAfter = 10

type countingResponseWriter struct {
	http.ResponseWriter
	written int64
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.written += int64(n)
	return n, err
}

func writeStreamLimitDenied(w http.ResponseWriter, r *http.Request, reason string, retryAfter int) {
	if retryAfter <= 0 {
		retryAfter = playerSlotRetryAfter
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	detail := trReq(r, "playback limit reached", "batas pemutaran tercapai")
	switch reason {
	case limits.ReasonDailyTracks:
		detail = trReq(r, "daily Global catalog track quota reached (resets at 00:00 WIB)", "kuota lagu harian katalog Global sudah tercapai (reset 00:00 WIB)")
	case limits.ReasonDailyBudget:
		detail = trReq(r, "daily Global catalog bandwidth limit reached (resets at 00:00 WIB)", "batas bandwidth harian katalog Global sudah tercapai (reset 00:00 WIB)")
	case "rate-limit":
		detail = trReq(r, "too many concurrent streams for this account", "terlalu banyak stream bersamaan untuk akun ini")
	}
	writeJSON(w, http.StatusTooManyRequests, apiError{Error: reason, Detail: detail})
}

// handleAPILibraryTrackStream menghasilkan URL stream lossless untuk player:
// direct presigned URL dari R2 (utama atau BYO milik user), atau fallback ke
// /api/v1/library/tracks/{id}/media bila storage adalah disk lokal.
func (s *server) signStreamWorkerURL(trackPath, trackID string, userID int64) (string, int, bool) {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.StreamWorkerURL), "/")
	secret := strings.TrimSpace(s.cfg.StreamWorkerSecret)
	if base == "" || len(secret) < 32 {
		return "", 0, false
	}
	key := strings.TrimPrefix(strings.TrimSpace(trackPath), "/")
	if p := strings.Trim(s.cfg.R2Prefix, "/"); p != "" && key != "" {
		key = p + "/" + key
	}
	if key == "" || strings.Contains(key, "\\") || strings.Contains(key, "\x00") {
		return "", 0, false
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == ".." {
			return "", 0, false
		}
	}
	ttl := s.cfg.StreamWorkerTTLSeconds
	if ttl <= 0 {
		ttl = 900
	}
	maxChunk := s.cfg.StreamWorkerMaxChunkBytes
	if maxChunk <= 0 {
		maxChunk = 4 * 1024 * 1024
	}
	exp := s.now().Unix() + int64(ttl)
	uid := strconv.FormatInt(userID, 10)
	expStr := strconv.FormatInt(exp, 10)
	maxStr := strconv.Itoa(maxChunk)
	// Payload format must match stream-worker/src/index.mjs.
	payload := key + "\n" + trackID + "\n" + uid + "\n" + expStr + "\n" + maxStr
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	q := url.Values{}
	q.Set("key", key)
	q.Set("tid", trackID)
	q.Set("uid", uid)
	q.Set("exp", expStr)
	q.Set("max", maxStr)
	q.Set("sig", sig)
	return base + "/stream?" + q.Encode(), ttl, true
}

func (s *server) handleAPILibraryTrackStream(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load track"})
		return
	}
	if !s.streamAllowedFor(r, u, t) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "tier_stream_disabled", Detail: trReq(r, "Catalog streaming is not available on your account tier.", "Streaming katalog tidak tersedia untuk tier akun Anda.")})
		return
	}

	actor := limits.UserActorKey(u.ID)
	exempt := limits.TrackExemptTier(store.ResolveTier(s.db, s.settings(), u.Tier), u, t, hasAdminAccess(r, u))
	if reason, retry := s.lim.VerdictUser(actor, exempt, t.ID); reason != "" {
		writeStreamLimitDenied(w, r, reason, retry)
		return
	}
	release, slotOK := s.lim.AcquireUserMedia(actor, exempt, t.ID)
	if !slotOK {
		writeStreamLimitDenied(w, r, "rate-limit", playerSlotRetryAfter)
		return
	}
	defer release()

	st, err := s.resolveTrackStore(u, t)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable", Detail: err.Error()})
		return
	}

	ttlSec := s.presignTTLSeconds()
	streamURL := ""
	direct := false
	workerServed := false
	streamOnly := s.downloadDenyReason(r, u, t) != ""
	isServerR2 := (t.StorageID == nil || strings.TrimSpace(*t.StorageID) == "") && s.cfg.R2Configured()
	if streamOnly {
		// Offload server-R2 stream-only traffic to Cloudflare Worker when configured; fall back to VPS /media otherwise.
		if isServerR2 {
			if wURL, wTTL, ok := s.signStreamWorkerURL(t.Path, t.ID, u.ID); ok {
				streamURL = wURL
				ttlSec = wTTL
				workerServed = true
			}
		}
		if streamURL == "" {
			streamURL = "/api/v1/library/tracks/" + t.ID + "/media"
		}
	} else if presigned, ok, perr := st.Presign(r.Context(), t.Path, time.Duration(ttlSec)*time.Second); perr != nil {
		slogError(r, perr)
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable"})
		return
	} else if ok {
		streamURL = presigned
		direct = true
	} else {
		streamURL = "/api/v1/library/tracks/" + t.ID + "/media"
	}

	liveSrc := inferClientSource(r, "")
	credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
	endLive := s.live.beginStreamDevice(u, liveSrc, credKind, credID, credLabel, credHint, t)
	defer endLive()
	// Edge Worker and direct R2 bypass VPS byte counting, so charge SizeBytes once per issuance to preserve daily budgets.
	if booked := s.lim.BookUser(actor, exempt, t.ID); (direct || workerServed) && booked && t.SizeBytes > 0 {
		s.lim.AddUserBytes(actor, exempt, t.SizeBytes)
	}

	container := apiContainerOf(t.Codec)
	writeJSON(w, http.StatusOK, map[string]any{
		"track_id":    t.ID,
		"url":         streamURL,
		"direct":      direct,
		"expires_in":  ttlSec,
		"codec":       t.Codec,
		"container":   container,
		"quality":     apiQualityOf(t.Codec),
		"mime_type":   mimeForCodec(t.Codec, container),
		"sample_rate": t.SampleRate,
		"bit_depth":   t.BitDepth,
		"channels":    t.Channels,
		"bitrate":     t.Bitrate,
		"size_bytes":  t.SizeBytes,
		"scope":       t.Scope,
	})
}

// handleAPILibraryTrackMedia menyajikan byte audio Range langsung untuk mode
// disk lokal (atau 302 redirect ke presigned R2), serta mendukung ?proxy=1
// untuk fallback unduhan offline saat bucket R2 belum mengatur header CORS.
func (s *server) handleAPILibraryTrackMedia(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load track"})
		return
	}
	if !s.streamAllowedFor(r, u, t) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "tier_stream_disabled", Detail: trReq(r, "Catalog streaming is not available on your account tier.", "Streaming katalog tidak tersedia untuk tier akun Anda.")})
		return
	}
	denyReason := s.downloadDenyReason(r, u, t)
	if r.URL.Query().Get("download") == "1" && denyReason != "" {
		writeDownloadDenied(w, r, denyReason)
		return
	}
	if denyReason != "" && strings.TrimSpace(r.Header.Get("Range")) == "" {
		// Tanpa Range berarti permintaan unduh penuh, bukan streaming bertahap.
		writeDownloadDenied(w, r, denyReason)
		return
	}

	actor := limits.UserActorKey(u.ID)
	exempt := limits.TrackExemptTier(store.ResolveTier(s.db, s.settings(), u.Tier), u, t, hasAdminAccess(r, u))
	if reason, retry := s.lim.VerdictUser(actor, exempt, t.ID); reason != "" {
		writeStreamLimitDenied(w, r, reason, retry)
		return
	}
	release, slotOK := s.lim.AcquireUserMedia(actor, exempt, t.ID)
	if !slotOK {
		writeStreamLimitDenied(w, r, "rate-limit", playerSlotRetryAfter)
		return
	}
	defer release()

	st, err := s.resolveTrackStore(u, t)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable", Detail: err.Error()})
		return
	}
	// Jangan pernah mengalihkan ke presigned URL R2 untuk track yang unduhannya diblokir
	// (baik owner_stream_only maupun tier_upgrade_required).
	proxy := r.URL.Query().Get("proxy") == "1" || denyReason != ""
	if !proxy {
		if presigned, ok, perr := st.Presign(r.Context(), t.Path, time.Duration(s.presignTTLSeconds())*time.Second); perr == nil && ok {
			liveSrc := inferClientSource(r, "")
			credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
			endLive := s.live.beginStreamDevice(u, liveSrc, credKind, credID, credLabel, credHint, t)
			defer endLive()
			if booked := s.lim.BookUser(actor, exempt, t.ID); booked && t.SizeBytes > 0 {
				s.lim.AddUserBytes(actor, exempt, t.SizeBytes)
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, presigned, http.StatusFound)
			return
		}
	}

	container := apiContainerOf(t.Codec)
	contentType := mimeForCodec(t.Codec, container)
	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	if r.Method == http.MethodGet && rangeHdr == "" {
		if streamer, ok := st.(storage.Streamer); ok {
			rc, size, serr := streamer.Stream(r.Context(), t.Path)
			if serr != nil {
				if errors.Is(serr, storage.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
					return
				}
				slogError(r, serr)
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable"})
				return
			}
			defer rc.Close()

			liveSrc := inferClientSource(r, "")
			credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
			endLive := s.live.beginStreamDevice(u, liveSrc, credKind, credID, credLabel, credHint, t)
			defer endLive()
			s.lim.BookUser(actor, exempt, t.ID)
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			if size > 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			}
			w.WriteHeader(http.StatusOK)
			copyBuf := make([]byte, 256*1024)
			if n, _ := io.CopyBuffer(w, rc, copyBuf); n > 0 {
				s.lim.AddUserBytes(actor, exempt, n)
			}
			return
		}
	}
	if r.Method == http.MethodGet && rangeHdr != "" &&
		r.Header.Get("If-Range") == "" &&
		r.Header.Get("If-Modified-Since") == "" &&
		r.Header.Get("If-Unmodified-Since") == "" &&
		r.Header.Get("If-None-Match") == "" &&
		r.Header.Get("If-Match") == "" {
		if rStart, rEnd, ok := parseSingleForwardByteRange(rangeHdr); ok {
			if rs, ok := st.(storage.RangeStreamer); ok {
				res, serr := rs.StreamRange(r.Context(), t.Path, rStart, rEnd)
				if serr != nil && !errors.Is(serr, storage.ErrRangeUnsupported) {
					if errors.Is(serr, storage.ErrNotExist) {
						writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
						return
					}
					if errors.Is(serr, storage.ErrRangeNotSatisfiable) {
						w.Header().Set("Accept-Ranges", "bytes")
						if res != nil && res.ContentRange != "" {
							w.Header().Set("Content-Range", res.ContentRange)
						} else if t.SizeBytes > 0 {
							w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", t.SizeBytes))
						}
						w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
						return
					}
					slogError(r, serr)
					writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable"})
					return
				}
				if serr == nil {
					defer res.Body.Close()

					liveSrc := inferClientSource(r, "")
					credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
					endLive := s.live.beginStreamDevice(u, liveSrc, credKind, credID, credLabel, credHint, t)
					defer endLive()
					s.lim.BookUser(actor, exempt, t.ID)
					w.Header().Set("Content-Type", contentType)
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Cache-Control", "private, max-age=3600")
					if t.UpdatedAt > 0 {
						w.Header().Set("Last-Modified", time.Unix(t.UpdatedAt, 0).UTC().Format(http.TimeFormat))
					}
					if res.ContentRange != "" {
						w.Header().Set("Content-Range", res.ContentRange)
					}
					if res.ContentLength >= 0 {
						w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
					}
					w.WriteHeader(res.StatusCode)
					copyBuf := make([]byte, 256*1024)
					if n, _ := io.CopyBuffer(w, res.Body, copyBuf); n > 0 {
						s.lim.AddUserBytes(actor, exempt, n)
					}
					return
				}
			}
		}
	}

	f, err := st.Open(r.Context(), t.Path, t.SizeBytes)
	if err != nil {
		if errors.Is(err, storage.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable"})
		return
	}
	defer f.Close()

	liveSrc := inferClientSource(r, "")
	credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
	endLive := s.live.beginStreamDevice(u, liveSrc, credKind, credID, credLabel, credHint, t)
	defer endLive()
	s.lim.BookUser(actor, exempt, t.ID)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	cw := &countingResponseWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", time.Unix(t.UpdatedAt, 0), f)
	if cw.written > 0 {
		s.lim.AddUserBytes(actor, exempt, cw.written)
	}
}

// handleAPILibraryTrackLyrics mengembalikan lirik tertanam / LRC terparsing.
func (s *server) handleAPILibraryTrackLyrics(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load track"})
		return
	}
	lines := library.ParseLRC(t.LyricsText)
	if lines == nil {
		lines = []library.LyricLine{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"track_id": t.ID,
		"synced":   t.LyricsSynced && len(lines) > 0,
		"text":     t.LyricsText,
		"lines":    lines,
	})
}

func (s *server) presignTTLSeconds() int {
	if s.cfg != nil && s.cfg.PresignTTLSeconds > 0 {
		return s.cfg.PresignTTLSeconds
	}
	return 900
}

// parseSingleForwardByteRange parses a single RFC 9110 forward byte range
// ("bytes=start-end" or "bytes=start-"). Suffix and multi-range headers return
// ok=false so callers fall back to http.ServeContent.
func parseSingleForwardByteRange(hdr string) (int64, int64, bool) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(hdr[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash <= 0 || strings.IndexByte(spec[dash+1:], '-') >= 0 {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false
	}
	rawEnd := strings.TrimSpace(spec[dash+1:])
	if rawEnd == "" {
		return start, -1, true
	}
	end, err := strconv.ParseInt(rawEnd, 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	return start, end, true
}

func mimeForCodec(codec, container string) string {
	switch {
	case codec == "flac":
		return "audio/flac"
	case codec == "alac", codec == "aac", container == "mp4":
		return "audio/mp4"
	case codec == "mp3":
		return "audio/mpeg"
	case codec == "opus", container == "ogg":
		return "audio/ogg"
	case container == "wav":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

// ---- Playlists ------------------------------------------------------------

type apiPlaylist struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CoverHash   string `json:"cover_hash,omitempty"`
	CoverURL    string `json:"cover_url,omitempty"`
	TrackCount  int    `json:"track_count"`
	DurationMS  int64  `json:"duration_ms"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

func toAPIPlaylist(p store.Playlist) apiPlaylist {
	coverURL := ""
	if p.CoverHash != "" {
		coverURL = "/api/v1/covers/" + p.CoverHash
	}
	return apiPlaylist{
		ID:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		CoverHash:   p.CoverHash,
		CoverURL:    coverURL,
		TrackCount:  p.TrackCount,
		DurationMS:  p.DurationMS,
		CreatedAt:   p.CreatedAt,
		UpdatedAt:   p.UpdatedAt,
	}
}

func (s *server) handleAPIPlaylistsList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	items, err := store.ListPlaylists(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list playlists"})
		return
	}
	out := make([]apiPlaylist, len(items))
	for i, p := range items {
		out[i] = toAPIPlaylist(p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": out})
}

func (s *server) handleAPIPlaylistsCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	pl, err := store.CreatePlaylist(s.db, u.ID, body.Name, body.Description)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid playlist", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create playlist"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"playlist": toAPIPlaylist(*pl)})
}

func (s *server) handleAPIPlaylistGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	pl, err := store.GetPlaylist(s.db, u.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load playlist"})
		return
	}
	entries, err := store.ListPlaylistTrackEntries(s.db, u.ID, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load playlist tracks"})
		return
	}
	tracks := make([]store.Track, len(entries))
	for i, e := range entries {
		tracks[i] = e.Track
	}
	apiTracks := s.toAPIPlayerTracks(r, u, tracks)
	for i, e := range entries {
		pos := e.Position
		apiTracks[i].PlaylistPosition = &pos
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"playlist": toAPIPlaylist(*pl),
		"tracks":   apiTracks,
	})
}

func (s *server) handleAPIPlaylistPatch(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if err := store.UpdatePlaylist(s.db, u.ID, id, body.Name, body.Description); err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid playlist", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update playlist"})
		return
	}
	pl, err := store.GetPlaylist(s.db, u.ID, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load playlist"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlist": toAPIPlaylist(*pl)})
}

func (s *server) handleAPIPlaylistDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := store.DeletePlaylist(s.db, u.ID, id); err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete playlist"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *server) handleAPIPlaylistTrackAdd(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		TrackID string `json:"track_id"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if err := store.AddPlaylistTrack(s.db, u.ID, id, strings.TrimSpace(body.TrackID)); err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) || errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to add track"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"added": true})
}

func (s *server) handleAPIPlaylistTrackRemove(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	pos, err := strconv.Atoi(strings.TrimSpace(r.PathValue("position")))
	if err != nil || pos < 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid position"})
		return
	}
	if err := store.RemovePlaylistTrack(s.db, u.ID, id, pos); err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to remove track"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}

// ---- Favorites & Play History ---------------------------------------------

func (s *server) handleAPIFavoritesList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	q := r.URL.Query()
	limit := clampInt(atoiDefault(q.Get("limit"), 100), 1, 500)
	offset := clampInt(atoiDefault(q.Get("offset"), 0), 0, 1_000_000)
	tracks, err := store.ListFavorites(s.db, u.ID, limit, offset)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list favorites"})
		return
	}
	out := make([]apiPlayerTrack, len(tracks))
	ownerCache := make(map[int64]*store.User)
	tierCanDL := s.userCanDownloadByTier(r, u)
	for i, t := range tracks {
		out[i] = toAPIPlayerTrackBase(t, true, u.ID, tierCanDL)
		s.attachPublicVaultOwner(&out[i], t, ownerCache)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": out})
}

func (s *server) handleAPIFavoritePut(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	trackID := strings.TrimSpace(r.PathValue("trackId"))
	if err := store.AddFavorite(s.db, u.ID, trackID); err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to favorite"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite": true})
}

func (s *server) handleAPIFavoriteDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	trackID := strings.TrimSpace(r.PathValue("trackId"))
	if err := store.RemoveFavorite(s.db, u.ID, trackID); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to unfavorite"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorite": false})
}

func (s *server) handleAPIHistoryList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	limit := clampInt(atoiDefault(r.URL.Query().Get("limit"), 50), 1, 200)
	entries, err := store.ListPlayHistory(s.db, u.ID, limit)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list history"})
		return
	}
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.Track.ID
	}
	favs, _ := store.FavoriteIDSet(s.db, u.ID, ids)
	type apiHistoryItem struct {
		ID               int64          `json:"id"`
		PlayedAt         int64          `json:"played_at"`
		DurationPlayedMS int64          `json:"duration_played_ms"`
		SourceClient     string         `json:"source_client"`
		Track            apiPlayerTrack `json:"track"`
	}
	out := make([]apiHistoryItem, len(entries))
	for i, e := range entries {
		out[i] = apiHistoryItem{
			ID:               e.ID,
			PlayedAt:         e.PlayedAt,
			DurationPlayedMS: e.DurationPlayedMS,
			SourceClient:     e.SourceClient,
			Track:            s.toAPIPlayerTrack(r, u, e.Track, favs[e.Track.ID]),
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": out})
}

func (s *server) handleAPIMeStats(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	limit := clampInt(atoiDefault(r.URL.Query().Get("limit"), 10), 1, 50)
	period := store.NormalizeStatsPeriod(r.URL.Query().Get("period"))
	tzOffset := clampInt(atoiDefault(r.URL.Query().Get("tz_offset"), 0), -720, 840)
	loc := store.ResolveStatsLocation(r.URL.Query().Get("tz"), tzOffset)
	stats, err := store.GetUserListeningStatsForPeriodInLocation(s.db, u.ID, limit, period, loc, time.Now())
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to compute stats"})
		return
	}
	ids := make([]string, len(stats.TopSongs))
	for i, it := range stats.TopSongs {
		ids[i] = it.Track.ID
	}
	favs, _ := store.FavoriteIDSet(s.db, u.ID, ids)

	type apiTopArtist struct {
		Artist string  `json:"artist"`
		Plays  int64   `json:"plays"`
		Ratio  float64 `json:"ratio"`
	}
	type apiTopSong struct {
		Track apiPlayerTrack `json:"track"`
		Plays int64          `json:"plays"`
	}
	type apiSeriesPoint struct {
		Key           string `json:"key"`
		Label         string `json:"label"`
		Plays         int64  `json:"plays"`
		ListenMS      int64  `json:"listen_ms"`
		HiResPlays    int64  `json:"hires_plays"`
		HiResListenMS int64  `json:"hires_listen_ms"`
	}
	topArtists := make([]apiTopArtist, len(stats.TopArtists))
	for i, a := range stats.TopArtists {
		topArtists[i] = apiTopArtist{
			Artist: a.Artist,
			Plays:  a.Plays,
			Ratio:  a.Ratio,
		}
	}
	topSongs := make([]apiTopSong, len(stats.TopSongs))
	for i, it := range stats.TopSongs {
		topSongs[i] = apiTopSong{
			Track: s.toAPIPlayerTrack(r, u, it.Track, favs[it.Track.ID]),
			Plays: it.Plays,
		}
	}
	series := make([]apiSeriesPoint, len(stats.Series))
	for i, pt := range stats.Series {
		series[i] = apiSeriesPoint{
			Key:           pt.Key,
			Label:         pt.Label,
			Plays:         pt.Plays,
			ListenMS:      pt.ListenMS,
			HiResPlays:    pt.HiResPlays,
			HiResListenMS: pt.HiResListenMS,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period":           string(stats.Period),
		"total_plays":      stats.TotalPlays,
		"unique_tracks":    stats.UniqueTracks,
		"total_listen_ms":  stats.TotalListenMS,
		"unique_artists":   stats.UniqueArtists,
		"hires_pct":        stats.HiResPct,
		"top_album":        stats.TopAlbum,
		"top_album_artist": stats.TopAlbumArtist,
		"top_album_plays":  stats.TopAlbumPlays,
		"top_artists":      topArtists,
		"top_songs":        topSongs,
		"series":           series,
		"history_capped":   false,
	})
}

func (s *server) handleAPIHistoryPost(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
	var body struct {
		TrackID          string `json:"track_id"`
		DurationPlayedMS int64  `json:"duration_played_ms"`
		SourceClient     string `json:"source_client"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	trackID := strings.TrimSpace(body.TrackID)
	srcClient := strings.TrimSpace(body.SourceClient)
	if store.NormalizeClientSource(srcClient) == "addon" {
		srcClient = "other"
	}
	if err := store.RecordPlay(s.db, u.ID, trackID, body.DurationPlayedMS, srcClient); err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to record history"})
		return
	}
	if trk, err := store.GetTrackVisible(s.db, trackID, u.ID); err == nil {
		liveSrc := inferClientSource(r, srcClient)
		credKind, credID, credLabel, credHint := liveCredFromRequest(r, sess.Token, liveSrc)
		s.live.recordDevice(u, liveSrc, credKind, credID, credLabel, credHint, trk)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"recorded": true})
}

// handleAPIMeOverview returns the signed-in user's own dashboard summary:
// listening stats, tier/subscription status, Vault quota, active devices across
// native players, web, OpenSubsonic, and BitChord addon keys, plus active credentials.
func (s *server) handleAPIMeOverview(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	now := s.now()
	nowUnix := now.Unix()
	period := store.NormalizeStatsPeriod(r.URL.Query().Get("period"))
	tzOffset := clampInt(atoiDefault(r.URL.Query().Get("tz_offset"), 0), -720, 840)
	loc := store.ResolveStatsLocation(r.URL.Query().Get("tz"), tzOffset)

	stats, err := store.GetUserListeningStatsForPeriodInLocation(s.db, u.ID, 6, period, loc, now)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to compute stats"})
		return
	}

	keys, err := store.KeysByUser(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list keys"})
		return
	}
	bytesToday, tracksToday, err := store.UsageTodayForUser(s.db, u.ID, wibDay(now))
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load usage"})
		return
	}
	tokens, err := store.ListAPITokens(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list tokens"})
		return
	}

	cutoff := nowUnix - int64(liveListenerTTL/time.Second)
	dbDevices, err := store.GetUserRecentDevices(s.db, u.ID, cutoff)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load devices"})
		return
	}
	memDevices := s.live.userDevices(u.ID)

	type devKey struct {
		src  string
		kind string
		id   string
	}
	mergedDevs := make(map[devKey]store.ActiveDeviceStat, len(dbDevices)+len(memDevices))
	for _, d := range dbDevices {
		dk := devKey{src: d.SourceClient, kind: d.CredentialKind, id: d.CredentialID}
		if d.SourceClient != "addon" {
			dk.kind = "group"
			dk.id = ""
		}
		mergedDevs[dk] = d
	}
	for _, d := range memDevices {
		dk := devKey{src: d.SourceClient, kind: d.CredentialKind, id: d.CredentialID}
		if d.SourceClient != "addon" {
			// Match in-memory device with recent play_history fallback for the same source.
			groupKey := devKey{src: d.SourceClient, kind: "group", id: ""}
			if prev, ok := mergedDevs[groupKey]; ok {
				if d.TrackTitle == "" && prev.TrackTitle != "" {
					d.TrackTitle = prev.TrackTitle
					d.TrackArtist = prev.TrackArtist
				}
				delete(mergedDevs, groupKey)
			}
		}
		if prev, ok := mergedDevs[dk]; ok {
			d.ActiveStream = d.ActiveStream || prev.ActiveStream
			if d.LastActiveAt < prev.LastActiveAt {
				d.LastActiveAt = prev.LastActiveAt
			}
			if d.TrackTitle == "" && prev.TrackTitle != "" {
				d.TrackTitle = prev.TrackTitle
				d.TrackArtist = prev.TrackArtist
			}
		}
		mergedDevs[dk] = d
	}
	activeDevices := make([]store.ActiveDeviceStat, 0, len(mergedDevs))
	for _, d := range mergedDevs {
		activeDevices = append(activeDevices, d)
	}
	sort.Slice(activeDevices, func(i, j int) bool {
		if activeDevices[i].ActiveStream != activeDevices[j].ActiveStream {
			return activeDevices[i].ActiveStream
		}
		return activeDevices[i].LastActiveAt > activeDevices[j].LastActiveAt
	})

	apiKeysOut := make([]apiKey, 0, len(keys))
	activeKeysCount := 0
	for _, k := range keys {
		if store.StatusOf(k, nowUnix) == store.Aktif {
			activeKeysCount++
		}
		apiKeysOut = append(apiKeysOut, s.toAPIKeyReq(r, k))
	}

	type activeTokenDTO struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Scopes     string `json:"scopes"`
		CreatedAt  int64  `json:"created_at"`
		ExpiresAt  *int64 `json:"expires_at,omitempty"`
		LastUsedAt *int64 `json:"last_used_at,omitempty"`
	}
	activeTokens := make([]activeTokenDTO, 0, len(tokens))
	revokedTokensCount := 0
	for _, t := range tokens {
		if t.RevokedAt != nil {
			revokedTokensCount++
			continue
		}
		if t.ExpiresAt != nil && *t.ExpiresAt <= nowUnix {
			continue
		}
		activeTokens = append(activeTokens, activeTokenDTO{
			ID:         t.ID,
			Name:       t.Name,
			Scopes:     t.Scopes,
			CreatedAt:  t.CreatedAt,
			ExpiresAt:  t.ExpiresAt,
			LastUsedAt: t.LastUsedAt,
		})
	}

	td := store.ResolveTier(s.db, s.settings(), u.Tier)
	var subOut map[string]any
	if sub, serr := store.SubscriptionByUser(s.db, u.ID); serr == nil && sub != nil {
		isCurrentTier := u.TierSource == "subscription" &&
			strings.EqualFold(sub.TierSlug, string(u.Tier)) &&
			(sub.Status == "active" || sub.Status == "grace")
		subOut = map[string]any{
			"tier_slug":          sub.TierSlug,
			"status":             sub.Status,
			"billing_period":     sub.BillingPeriod,
			"current_period_end": sub.CurrentPeriodEnd,
			"grace_until":        sub.GraceUntil,
			"days_left":          daysBetween(now, sub.CurrentPeriodEnd),
			"is_current_tier":    isCurrentTier,
		}
	}

	topArtists := make([]map[string]any, len(stats.TopArtists))
	for i, a := range stats.TopArtists {
		topArtists[i] = map[string]any{
			"artist": a.Artist,
			"plays":  a.Plays,
			"ratio":  a.Ratio,
		}
	}
	topSongs := make([]map[string]any, len(stats.TopSongs))
	for i, it := range stats.TopSongs {
		topSongs[i] = map[string]any{
			"id":     it.Track.ID,
			"title":  it.Track.Title,
			"artist": it.Track.Artist,
			"album":  it.Track.Album,
			"plays":  it.Plays,
		}
	}

	byoActive := u.BYOActive(nowUnix)
	byoSource := u.BYOSource(td.BYOEnabled, nowUnix)
	writeJSON(w, http.StatusOK, map[string]any{
		"tier": map[string]any{
			"slug":             string(u.Tier),
			"name":             td.Name,
			"badge_color":      td.BadgeColor,
			"source":           u.TierSource,
			"byo_active":       byoActive,
			"byo_purchased":    u.BYOPurchasedAt > 0,
			"byo_purchased_at": u.BYOPurchasedAt,
			"byo_source":       byoSource,
		},
		"subscription": subOut,
		"vault": map[string]any{
			"used_bytes":    u.StorageUsedBytes,
			"quota_bytes":   u.StorageQuotaBytes,
			"unlimited":     u.IsOwner() || td.VaultUnlimited,
			"byo_active":    byoActive,
			"byo_purchased": u.BYOPurchasedAt > 0,
			"byo_source":    byoSource,
		},
		"usage": map[string]any{
			"tracks_today": tracksToday,
			"bytes_today":  bytesToday,
			"key_count":    len(keys),
			"active_keys":  activeKeysCount,
		},
		"stats": map[string]any{
			"period":           string(stats.Period),
			"total_plays":      stats.TotalPlays,
			"unique_tracks":    stats.UniqueTracks,
			"unique_artists":   stats.UniqueArtists,
			"total_listen_ms":  stats.TotalListenMS,
			"hires_pct":        stats.HiResPct,
			"top_album":        stats.TopAlbum,
			"top_album_artist": stats.TopAlbumArtist,
			"top_album_plays":  stats.TopAlbumPlays,
			"top_artists":      topArtists,
			"top_songs":        topSongs,
		},
		"active_devices":       activeDevices,
		"active_tokens":        activeTokens,
		"active_tokens_count":  len(activeTokens),
		"revoked_tokens_count": revokedTokensCount,
		"keys":                 apiKeysOut,
		"updated_at":           nowUnix,
	})
}

// ---- Subsonic App Password & Native Player Bearer Tokens ------------------

func (s *server) handleAPISubsonicTokenGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	tok, err := store.GetSubsonicTokenByUser(s.db, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{
				"configured": false,
				"username":   u.Username,
			})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load subsonic token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":   true,
		"username":     tok.Username,
		"created_at":   tok.CreatedAt,
		"last_used_at": tok.LastUsedAt,
	})
}

func (s *server) handleAPISubsonicTokenCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	encKey, err := s.encryptionKey()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "encryption unavailable",
			Detail: trReq(r, "The server has not configured BANKSAL_ENCRYPTION_KEY for storing OpenSubsonic tokens.", "Server belum mengatur BANKSAL_ENCRYPTION_KEY untuk menyimpan token OpenSubsonic."),
		})
		return
	}
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to generate token"})
		return
	}
	appPassword := base64.RawURLEncoding.EncodeToString(raw)
	aad := []byte(fmt.Sprintf("user:%d:subsonic_secret", u.ID))
	ct, err := secretbox.Seal(encKey, []byte(appPassword), aad)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to encrypt token"})
		return
	}
	if err := store.UpsertSubsonicToken(s.db, u.ID, u.Username, ct); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to save subsonic token"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"username":     u.Username,
		"app_password": appPassword,
	})
}

func (s *server) handleAPISubsonicTokenDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if err := store.DeleteSubsonicToken(s.db, u.ID); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete subsonic token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *server) handleAPITokensList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	items, err := store.ListAPITokens(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list tokens"})
		return
	}
	type apiTokenDTO struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Scopes     string `json:"scopes"`
		CreatedAt  int64  `json:"created_at"`
		ExpiresAt  *int64 `json:"expires_at,omitempty"`
		LastUsedAt *int64 `json:"last_used_at,omitempty"`
		RevokedAt  *int64 `json:"revoked_at,omitempty"`
	}
	out := make([]apiTokenDTO, len(items))
	for i, t := range items {
		out[i] = apiTokenDTO{
			ID:         t.ID,
			Name:       t.Name,
			Scopes:     t.Scopes,
			CreatedAt:  t.CreatedAt,
			ExpiresAt:  t.ExpiresAt,
			LastUsedAt: t.LastUsedAt,
			RevokedAt:  t.RevokedAt,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *server) handleAPITokensCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Name     string `json:"name"`
		Scopes   string `json:"scopes"`
		Password string `json:"password"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	normScopes, err := store.NormalizeAPITokenScopes(body.Scopes)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid token", Field: "scopes", Detail: err.Error()})
		return
	}
	parsedScope := &store.APIToken{Scopes: normScopes}
	if parsedScope.HasScope("admin") {
		writeJSON(w, http.StatusForbidden, apiError{
			Error:  "admin_token_disabled",
			Detail: trReq(r, "Creating API tokens with the admin scope is disabled. Manage the server through the web console.", "Pembuatan token API dengan scope admin telah dinonaktifkan. Kelola server melalui web console."),
		})
		return
	}
	// Token player hanya diizinkan melakukan step-up ke scope tunggal "account"
	// dengan verifikasi kata sandi; tidak boleh mencetak token player baru atau menggabungkan scope.
	if tok := apiTokenFromContext(r.Context()); tok != nil && normScopes != "account" {
		writeJSON(w, http.StatusForbidden, apiError{
			Error:  "insufficient scope",
			Detail: trReq(r, "Player tokens can only step up to the account scope.", "Token player hanya dapat melakukan step-up ke scope account."),
		})
		return
	}
	if parsedScope.HasScope("account") {
		if !s.verifyCurrentPasswordWithLimit(w, r, u, body.Password) {
			return
		}
	}
	tok, plain, err := store.CreateAPIToken(s.db, u.ID, body.Name, normScopes)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid token", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create token"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": map[string]any{
			"id":         tok.ID,
			"name":       tok.Name,
			"scopes":     tok.Scopes,
			"created_at": tok.CreatedAt,
			"expires_at": tok.ExpiresAt,
		},
		"plain": plain,
	})
}

func (s *server) handleAPITokensRevoke(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := store.RevokeAPIToken(s.db, u.ID, id); err != nil {
		if errors.Is(err, store.ErrTokenNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to revoke token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func atoiDefault(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

// isOwnVaultTrack melaporkan track personal milik pemilik sesi.
func (s *server) isOwnVaultTrack(u *store.User, t *store.Track) bool {
	if u == nil || t == nil || t.Scope != store.TrackScopePersonal || t.OwnerUserID == nil {
		return false
	}
	return *t.OwnerUserID == u.ID
}

// streamAllowedFor menerapkan kebijakan tier untuk streaming katalog global.
// Vault pribadi milik sendiri dan hak admin (sesi atau token scope admin) selalu diizinkan.
func (s *server) streamAllowedFor(r *http.Request, u *store.User, t *store.Track) bool {
	return limits.StreamAllowedTier(store.ResolveTier(s.db, s.settings(), u.Tier), u, t, hasAdminAccess(r, u))
}

const (
	downloadDenyOwnerStreamOnly = limits.DownloadDenyOwnerStreamOnly
	downloadDenyTierUpgrade     = limits.DownloadDenyTierUpgrade
)

func writeDownloadDenied(w http.ResponseWriter, r *http.Request, reason string) {
	if reason == downloadDenyOwnerStreamOnly {
		writeJSON(w, http.StatusForbidden, apiError{
			Error:  "stream_only",
			Detail: trReq(r, "The track owner allows streaming only (downloads are disabled).", "Pemilik lagu hanya mengizinkan streaming (unduhan dinonaktifkan)."),
		})
		return
	}
	writeJSON(w, http.StatusForbidden, apiError{
		Error:  "tier_download_disabled",
		Detail: trReq(r, "Offline downloads are not available on your account tier. Upgrade your tier to download tracks.", "Fitur unduh offline tidak tersedia untuk tier akun Anda. Silakan upgrade tier untuk mengunduh lagu."),
	})
}

// downloadDenyReason mengembalikan alasan penolakan unduhan yang eksplisit:
// "" bila diizinkan, "owner_stream_only" bila dibatasi oleh pemilik lagu,
// atau "tier_upgrade_required" bila dibatasi oleh tier akun (mis. Free).
func (s *server) downloadDenyReason(r *http.Request, u *store.User, t *store.Track) string {
	return limits.DownloadDenyReasonTier(store.ResolveTier(s.db, s.settings(), u.Tier), u, t, hasAdminAccess(r, u))
}

// downloadAllowedFor menerapkan visibilitas Vault (stream-only vs download)
// dan kebijakan tier unduhan.
func (s *server) downloadAllowedFor(r *http.Request, u *store.User, t *store.Track) bool {
	return s.downloadDenyReason(r, u, t) == ""
}
