package subsonic

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/efzynx/banksal/internal/store"
)

func (s *Server) handleGetPlaylists(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	items, err := store.ListPlaylists(s.db, u.ID)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to list playlists")
		return
	}
	out := make([]PlaylistSummary, len(items))
	for i, p := range items {
		out[i] = toPlaylistSummary(p, u.Username)
	}
	resp := s.okResponse()
	resp.Playlists = &Playlists{Playlist: out}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	pl, err := store.GetPlaylist(s.db, u.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			s.writeError(w, params, ErrNotFound, "Playlist not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to load playlist")
		return
	}
	tracks, err := store.ListPlaylistTracks(s.db, u.ID, id)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load playlist tracks")
		return
	}
	resp := s.okResponse()
	resp.Playlist = s.toPlaylistWithSongs(*pl, u, tracks)
	s.writeOK(w, params, resp)
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	playlistID := strings.TrimSpace(params.get("playlistId"))
	name := strings.TrimSpace(params.get("name"))
	songIDs := params.all("songId")

	if playlistID != "" {
		pl, err := store.GetPlaylist(s.db, u.ID, playlistID)
		if err != nil {
			if errors.Is(err, store.ErrPlaylistNotFound) {
				s.writeError(w, params, ErrNotFound, "Playlist not found")
				return
			}
			s.writeError(w, params, ErrGeneric, "Failed to load playlist")
			return
		}
		if name != "" && name != pl.Name {
			if err := store.UpdatePlaylist(s.db, u.ID, playlistID, name, pl.Description); err != nil {
				s.writeError(w, params, ErrGeneric, "Failed to update playlist")
				return
			}
		}
		if err := store.ReplacePlaylistTracks(s.db, u.ID, playlistID, songIDs); err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to update playlist songs")
			return
		}
	} else {
		if name == "" {
			s.writeError(w, params, ErrMissingParam, "Required parameter 'name' or 'playlistId' is missing")
			return
		}
		pl, err := store.CreatePlaylist(s.db, u.ID, name, "")
		if err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to create playlist")
			return
		}
		playlistID = pl.ID
		for _, sid := range songIDs {
			sid = strings.TrimSpace(sid)
			if sid == "" {
				continue
			}
			_ = store.AddPlaylistTrack(s.db, u.ID, playlistID, sid)
		}
	}

	pl, err := store.GetPlaylist(s.db, u.ID, playlistID)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to reload playlist")
		return
	}
	tracks, err := store.ListPlaylistTracks(s.db, u.ID, playlistID)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load playlist tracks")
		return
	}
	resp := s.okResponse()
	resp.Playlist = s.toPlaylistWithSongs(*pl, u, tracks)
	s.writeOK(w, params, resp)
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	playlistID := strings.TrimSpace(params.get("playlistId"))
	if playlistID == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'playlistId' is missing")
		return
	}
	pl, err := store.GetPlaylist(s.db, u.ID, playlistID)
	if err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			s.writeError(w, params, ErrNotFound, "Playlist not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to load playlist")
		return
	}

	newName := pl.Name
	newDesc := pl.Description
	changedMeta := false
	if _, has := params.values["name"]; has {
		if n := strings.TrimSpace(params.get("name")); n != "" {
			newName = n
			changedMeta = true
		}
	}
	if _, has := params.values["comment"]; has {
		newDesc = strings.TrimSpace(params.get("comment"))
		changedMeta = true
	}
	if changedMeta {
		if err := store.UpdatePlaylist(s.db, u.ID, playlistID, newName, newDesc); err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to update playlist metadata")
			return
		}
	}

	// Hapus indeks dari yang terbesar ke terkecil agar pergeseran posisi tidak
	// merusak indeks lain yang turut dihapus dalam satu request.
	var removeIdx []int
	for _, raw := range params.all("songIndexToRemove") {
		idx, err := strconv.Atoi(strings.TrimSpace(raw))
		if err == nil && idx >= 0 {
			removeIdx = append(removeIdx, idx)
		}
	}
	if len(removeIdx) > 0 {
		sort.Sort(sort.Reverse(sort.IntSlice(removeIdx)))
		seen := make(map[int]bool, len(removeIdx))
		for _, idx := range removeIdx {
			if seen[idx] {
				continue
			}
			seen[idx] = true
			if err := store.RemovePlaylistTrack(s.db, u.ID, playlistID, idx); err != nil {
				s.writeError(w, params, ErrGeneric, "Failed to remove track from playlist")
				return
			}
		}
	}

	for _, sid := range params.all("songIdToAdd") {
		sid = strings.TrimSpace(sid)
		if sid == "" {
			continue
		}
		// Abaikan track yang tidak terlihat (isolasi Vault Pribadi antar akun).
		_ = store.AddPlaylistTrack(s.db, u.ID, playlistID, sid)
	}

	s.writeOK(w, params, s.okResponse())
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	if err := store.DeletePlaylist(s.db, u.ID, id); err != nil {
		if errors.Is(err, store.ErrPlaylistNotFound) {
			s.writeError(w, params, ErrNotFound, "Playlist not found")
			return
		}
		s.writeError(w, params, ErrGeneric, "Failed to delete playlist")
		return
	}
	s.writeOK(w, params, s.okResponse())
}

func (s *Server) handleGetStarred(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User, id3 bool) {
	tracks, err := store.ListFavorites(s.db, u.ID, 500, 0)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load starred tracks")
		return
	}
	children := make([]Child, len(tracks))
	for i, t := range tracks {
		children[i] = toChild(t, true)
	}
	st := &Starred{
		Artist: []ArtistID3{},
		Album:  []AlbumID3{},
		Song:   children,
	}
	resp := s.okResponse()
	if id3 {
		resp.Starred2 = st
	} else {
		resp.Starred = st
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleStar(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User, add bool) {
	songIDs := params.all("id")
	albumIDs := params.all("albumId")
	artistIDs := params.all("artistId")

	if len(songIDs) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id', 'albumId', or 'artistId' is missing")
		return
	}

	apply := func(trackID string) {
		trackID = strings.TrimSpace(trackID)
		if trackID == "" {
			return
		}
		if add {
			_ = store.AddFavorite(s.db, u.ID, trackID)
		} else {
			_ = store.RemoveFavorite(s.db, u.ID, trackID)
		}
	}

	for _, sid := range songIDs {
		apply(sid)
	}
	for _, aid := range albumIDs {
		if artist, album, ok := decodeAlbumID(strings.TrimSpace(aid)); ok {
			if tracks, err := store.ListAlbumTracksScoped(s.db, u.ID, store.ScopeAll, artist, album); err == nil {
				for _, t := range tracks {
					apply(t.ID)
				}
			}
		}
	}
	for _, arid := range artistIDs {
		if artist, ok := decodeArtistID(strings.TrimSpace(arid)); ok {
			if tracks, _, err := store.ListTracksScoped(s.db, u.ID, store.TrackListOpts{
				Scope:  store.ScopeAll,
				Artist: artist,
				Limit:  500,
			}); err == nil {
				for _, t := range tracks {
					apply(t.ID)
				}
			}
		}
	}

	s.writeOK(w, params, s.okResponse())
}

func (s *Server) handleScrobble(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	ids := params.all("id")
	if len(ids) == 0 {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	// Menurut spesifikasi Subsonic, submission=false hanya penanda "Now Playing"
	// dan bukan pencatatan selesai putar ke riwayat.
	if strings.EqualFold(strings.TrimSpace(params.get("submission")), "false") {
		s.writeOK(w, params, s.okResponse())
		return
	}
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		t, err := store.GetTrackVisible(s.db, id, u.ID)
		if err != nil {
			continue
		}
		_ = store.RecordPlay(s.db, u.ID, t.ID, t.DurationMS, "opensubsonic")
	}
	s.writeOK(w, params, s.okResponse())
}

func toPlaylistSummary(p store.Playlist, owner string) PlaylistSummary {
	durSec := int64(0)
	if p.DurationMS > 0 {
		durSec = (p.DurationMS + 500) / 1000
	}
	return PlaylistSummary{
		ID:        p.ID,
		Name:      p.Name,
		Comment:   p.Description,
		Owner:     owner,
		Public:    false,
		SongCount: p.TrackCount,
		Duration:  durSec,
		Created:   formatISO8601(p.CreatedAt),
		Changed:   formatISO8601(p.UpdatedAt),
		CoverArt:  p.CoverHash,
	}
}

func (s *Server) toPlaylistWithSongs(p store.Playlist, u *store.User, tracks []store.Track) *PlaylistWithSongs {
	durSec := int64(0)
	if p.DurationMS > 0 {
		durSec = (p.DurationMS + 500) / 1000
	}
	cover := p.CoverHash
	if cover == "" {
		for _, t := range tracks {
			if t.CoverHash != "" {
				cover = t.CoverHash
				break
			}
		}
	}
	return &PlaylistWithSongs{
		ID:        p.ID,
		Name:      p.Name,
		Comment:   p.Description,
		Owner:     u.Username,
		Public:    false,
		SongCount: len(tracks),
		Duration:  durSec,
		Created:   formatISO8601(p.CreatedAt),
		Changed:   formatISO8601(p.UpdatedAt),
		CoverArt:  cover,
		Entry:     s.toChildren(u.ID, tracks),
	}
}
