package subsonic

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

type countingResponseWriter struct {
	http.ResponseWriter
	written int64
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.written += int64(n)
	return n, err
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, params paramBag, u *store.User, isAdmin bool) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			s.writeError(w, params, ErrNotFound, "Song not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to load song")
		return
	}
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load server policy")
		return
	}
	tierDef := store.ResolveTier(s.db, st, u.Tier)
	if !limits.StreamAllowedTier(tierDef, u, t, isAdmin) {
		s.writeError(w, params, ErrNotAuthorized, "User is not authorized to stream this track")
		return
	}
	denyReason := limits.DownloadDenyReasonTier(tierDef, u, t, isAdmin)
	if denyReason != "" && strings.TrimSpace(r.Header.Get("Range")) == "" {
		msg := "Downloads are disabled for this track; Range streaming is required"
		if denyReason == limits.DownloadDenyTierUpgrade {
			msg = "Full track download requires a higher tier; Range streaming is required"
		}
		s.writeError(w, params, ErrNotAuthorized, msg)
		return
	}
	s.serveTrackMedia(w, r, params, u, t, isAdmin, denyReason, false)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request, params paramBag, u *store.User, isAdmin bool) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			s.writeError(w, params, ErrNotFound, "Song not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to load song")
		return
	}
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load server policy")
		return
	}
	tierDef := store.ResolveTier(s.db, st, u.Tier)
	if !limits.StreamAllowedTier(tierDef, u, t, isAdmin) {
		s.writeError(w, params, ErrNotAuthorized, "User is not authorized to access this track")
		return
	}
	denyReason := limits.DownloadDenyReasonTier(tierDef, u, t, isAdmin)
	if denyReason != "" {
		msg := "User is not authorized to download this track"
		if denyReason == limits.DownloadDenyOwnerStreamOnly {
			msg = "Track owner allows streaming only"
		} else if denyReason == limits.DownloadDenyTierUpgrade {
			msg = "Downloads are disabled for this account tier"
		}
		s.writeError(w, params, ErrNotAuthorized, msg)
		return
	}
	s.serveTrackMedia(w, r, params, u, t, isAdmin, denyReason, true)
}

func (s *Server) serveTrackMedia(w http.ResponseWriter, r *http.Request, params paramBag, u *store.User, t *store.Track, isAdmin bool, denyReason string, asAttachment bool) {
	if s.resolveStore == nil {
		s.writeError(w, params, ErrGeneric, "Storage is not configured")
		return
	}

	actor := limits.UserActorKey(u.ID)
	settings, _ := store.LoadSettings(s.db, s.cfg)
	tierDef := store.ResolveTier(s.db, settings, u.Tier)
	exempt := limits.TrackExemptTier(tierDef, u, t, isAdmin)
	if reason, retry := s.lim.VerdictUser(actor, exempt, t.ID); reason != "" {
		if retry > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
		}
		msg := "Daily quota exceeded"
		if reason == limits.ReasonDailyTracks {
			msg = "Daily track quota exceeded"
		} else if reason == limits.ReasonDailyBudget {
			msg = "Daily bandwidth budget exceeded"
		}
		s.writeError(w, params, ErrGeneric, msg)
		return
	}
	release, slotOK := s.lim.AcquireUserMedia(actor, exempt, t.ID)
	if !slotOK {
		w.Header().Set("Retry-After", "10")
		s.writeError(w, params, ErrGeneric, "Too many concurrent streams")
		return
	}
	defer release()

	st, err := s.resolveStore(u, t)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Storage unavailable: "+err.Error())
		return
	}

	// Prioritaskan direct 302 redirect ke presigned URL R2 hanya bila unduhan diizinkan;
	// untuk track stream-only atau tier tanpa izin unduh, paksa proxy server.
	if denyReason == "" {
		if presigned, ok, perr := st.Presign(r.Context(), t.Path, s.presignTTL()); perr != nil {
			s.writeError(w, params, ErrGeneric, "Storage unavailable")
			return
		} else if ok {
			if booked := s.lim.BookUser(actor, exempt, t.ID); booked && t.SizeBytes > 0 {
				s.lim.AddUserBytes(actor, exempt, t.SizeBytes)
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, presigned, http.StatusFound)
			return
		}
	}

	f, err := st.Open(r.Context(), t.Path, t.SizeBytes)
	if err != nil {
		if errors.Is(err, storage.ErrNotExist) {
			s.writeError(w, params, ErrNotFound, "Audio file not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Storage unavailable")
		return
	}
	defer f.Close()

	s.lim.BookUser(actor, exempt, t.ID)
	mime, suffix := codecMimeAndSuffix(t.Codec, t.Path)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if asAttachment {
		fname := filepath.Base(t.Path)
		if fname == "" || fname == "." || fname == "/" {
			fname = t.ID + "." + suffix
		}
		fname = strings.ReplaceAll(fname, `"`, "")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	}
	cw := &countingResponseWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", time.Unix(t.UpdatedAt, 0), f)
	if cw.written > 0 {
		s.lim.AddUserBytes(actor, exempt, cw.written)
	}
}

func (s *Server) handleGetCoverArt(w http.ResponseWriter, r *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	hash, ok := s.resolveCoverHash(u.ID, id)
	if !ok {
		s.writeError(w, params, ErrNotFound, "Cover art not found")
		return
	}
	cov, err := store.GetCover(s.db, hash)
	if err != nil {
		s.writeError(w, params, ErrNotFound, "Cover art not found")
		return
	}

	etag := `"` + cov.Hash + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm == etag || inm == "W/"+etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", cov.Mime)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(cov.Data)
	}
}

func (s *Server) resolveCoverHash(userID int64, id string) (string, bool) {
	if isHex64(id) {
		visible, err := store.CoverVisibleTo(s.db, userID, id)
		if err == nil && visible {
			return id, true
		}
		return "", false
	}
	if artist, album, ok := decodeAlbumID(id); ok {
		tracks, err := store.ListAlbumTracksScoped(s.db, userID, store.ScopeAll, artist, album)
		if err == nil {
			for _, t := range tracks {
				if t.CoverHash != "" {
					return t.CoverHash, true
				}
			}
		}
		return "", false
	}
	if artist, ok := decodeArtistID(id); ok {
		albums, err := store.ListAlbumsByArtistScoped(s.db, userID, store.ScopeAll, artist)
		if err == nil {
			for _, a := range albums {
				if a.CoverHash != "" {
					return a.CoverHash, true
				}
			}
		}
		return "", false
	}
	if t, err := store.GetTrackVisible(s.db, id, userID); err == nil && t.CoverHash != "" {
		return t.CoverHash, true
	}
	if pl, err := store.GetPlaylist(s.db, userID, id); err == nil {
		if pl.CoverHash != "" {
			return pl.CoverHash, true
		}
		if tracks, terr := store.ListPlaylistTracks(s.db, userID, id); terr == nil {
			for _, t := range tracks {
				if t.CoverHash != "" {
					return t.CoverHash, true
				}
			}
		}
	}
	return "", false
}

func (s *Server) handleGetLyricsBySongID(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	t, err := store.GetTrackVisible(s.db, id, u.ID)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			s.writeError(w, params, ErrNotFound, "Song not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to load lyrics")
		return
	}

	list := &LyricsList{StructuredLyrics: []StructuredLyrics{}}
	if strings.TrimSpace(t.LyricsText) != "" {
		parsed := library.ParseLRC(t.LyricsText)
		if t.LyricsSynced && len(parsed) > 0 {
			lines := make([]StructuredLyricLine, len(parsed))
			for i, l := range parsed {
				ms := l.TimeMS
				lines[i] = StructuredLyricLine{
					Start: &ms,
					Value: l.Text,
				}
			}
			list.StructuredLyrics = append(list.StructuredLyrics, StructuredLyrics{
				DisplayArtist: t.Artist,
				DisplayTitle:  t.Title,
				Lang:          "und",
				Synced:        true,
				Line:          lines,
			})
		} else {
			rawLines := strings.Split(t.LyricsText, "\n")
			lines := make([]StructuredLyricLine, 0, len(rawLines))
			for _, l := range rawLines {
				lines = append(lines, StructuredLyricLine{Value: l})
			}
			list.StructuredLyrics = append(list.StructuredLyrics, StructuredLyrics{
				DisplayArtist: t.Artist,
				DisplayTitle:  t.Title,
				Lang:          "und",
				Synced:        false,
				Line:          lines,
			})
		}
	}

	resp := s.okResponse()
	resp.LyricsList = list
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetLyricsLegacy(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	artist := strings.TrimSpace(params.get("artist"))
	title := strings.TrimSpace(params.get("title"))
	q := strings.TrimSpace(artist + " " + title)

	resp := s.okResponse()
	resp.Lyrics = &LegacyLyrics{Artist: artist, Title: title}
	if q == "" {
		s.writeOK(w, params, resp)
		return
	}
	matches, err := store.SearchTracksScoped(s.db, u.ID, store.ScopeAll, q, 20)
	if err == nil {
		for _, t := range matches {
			if strings.TrimSpace(t.LyricsText) == "" {
				continue
			}
			if title != "" && !strings.EqualFold(t.Title, title) {
				continue
			}
			resp.Lyrics = &LegacyLyrics{
				Artist: t.Artist,
				Title:  t.Title,
				Value:  t.LyricsText,
			}
			break
		}
	}
	s.writeOK(w, params, resp)
}
