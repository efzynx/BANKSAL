package subsonic

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/efzynx/banksal/internal/store"
)

const ignoredArticles = "The El La Los Las Le Les"

func (s *Server) handleGetMusicFolders(w http.ResponseWriter, _ *http.Request, params paramBag, _ *store.User) {
	resp := s.okResponse()
	resp.MusicFolders = &MusicFolders{MusicFolder: musicFoldersList}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetGenres(w http.ResponseWriter, _ *http.Request, params paramBag, _ *store.User) {
	resp := s.okResponse()
	resp.Genres = &Genres{Genre: []Genre{}}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetIndexes(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	scope, ok := scopeFromMusicFolder(params.get("musicFolderId"))
	if !ok {
		s.writeError(w, params, ErrNotFound, "Music folder not found")
		return
	}
	artists, err := store.ListAllArtistsScoped(s.db, u.ID, scope, 2000)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load indexes")
		return
	}
	resp := s.okResponse()
	resp.Indexes = &Indexes{
		LastModified:    s.now().UnixMilli(),
		IgnoredArticles: ignoredArticles,
		Index:           groupArtistsByIndex(artists),
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetArtists(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	scope, ok := scopeFromMusicFolder(params.get("musicFolderId"))
	if !ok {
		s.writeError(w, params, ErrNotFound, "Music folder not found")
		return
	}
	artists, err := store.ListAllArtistsScoped(s.db, u.ID, scope, 2000)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load artists")
		return
	}
	resp := s.okResponse()
	resp.Artists = &ArtistsID3{
		IgnoredArticles: ignoredArticles,
		Index:           groupArtistsByIndex(artists),
	}
	s.writeOK(w, params, resp)
}

func groupArtistsByIndex(artists []store.ArtistSummary) []ArtistIndex {
	if len(artists) == 0 {
		return []ArtistIndex{}
	}
	buckets := make(map[string][]ArtistID3)
	for _, a := range artists {
		b := indexBucketName(a.Artist)
		buckets[b] = append(buckets[b], toArtistID3(a))
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "#" {
			return false
		}
		if keys[j] == "#" {
			return true
		}
		return keys[i] < keys[j]
	})
	out := make([]ArtistIndex, 0, len(keys))
	for _, k := range keys {
		out = append(out, ArtistIndex{
			Name:   k,
			Artist: buckets[k],
		})
	}
	return out
}

func (s *Server) handleGetArtist(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	artistName, ok := decodeArtistID(id)
	if !ok {
		s.writeError(w, params, ErrNotFound, "Artist not found")
		return
	}
	albums, err := store.ListAlbumsByArtistScoped(s.db, u.ID, store.ScopeAll, artistName)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load artist")
		return
	}
	if len(albums) == 0 {
		s.writeError(w, params, ErrNotFound, "Artist not found")
		return
	}

	outAlbums := make([]AlbumID3, len(albums))
	cover := ""
	canonicalName := artistName
	for i, a := range albums {
		if i == 0 && a.Artist != "" {
			canonicalName = a.Artist
		}
		if cover == "" && a.CoverHash != "" {
			cover = a.CoverHash
		}
		outAlbums[i] = toAlbumID3(a)
	}

	resp := s.okResponse()
	resp.Artist = &ArtistWithAlbumsID3{
		ID:         encodeArtistID(canonicalName),
		Name:       canonicalName,
		CoverArt:   cover,
		AlbumCount: len(outAlbums),
		Album:      outAlbums,
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetAlbum(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	id := strings.TrimSpace(params.get("id"))
	if id == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'id' is missing")
		return
	}
	artistName, albumName, ok := decodeAlbumID(id)
	if !ok {
		s.writeError(w, params, ErrNotFound, "Album not found")
		return
	}
	tracks, err := store.ListAlbumTracksScoped(s.db, u.ID, store.ScopeAll, artistName, albumName)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load album")
		return
	}
	if len(tracks) == 0 {
		s.writeError(w, params, ErrNotFound, "Album not found")
		return
	}

	var totalMS int64
	var maxYear int
	var maxAdded int64
	cover := ""
	canonicalArtist := trackPrimaryArtist(tracks[0])
	canonicalAlbum := trackAlbumName(tracks[0])
	for _, t := range tracks {
		totalMS += t.DurationMS
		if t.Year > maxYear {
			maxYear = t.Year
		}
		if t.AddedAt > maxAdded {
			maxAdded = t.AddedAt
		}
		if cover == "" && t.CoverHash != "" {
			cover = t.CoverHash
		}
	}
	durSec := int64(0)
	if totalMS > 0 {
		durSec = (totalMS + 500) / 1000
	}

	resp := s.okResponse()
	resp.Album = &AlbumWithSongsID3{
		ID:        encodeAlbumID(canonicalArtist, canonicalAlbum),
		Name:      canonicalAlbum,
		Artist:    canonicalArtist,
		ArtistID:  encodeArtistID(canonicalArtist),
		CoverArt:  cover,
		SongCount: len(tracks),
		Duration:  durSec,
		Created:   formatISO8601(maxAdded),
		Year:      maxYear,
		Song:      s.toChildren(u.ID, tracks),
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetSong(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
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
	favs, _ := store.FavoriteIDSet(s.db, u.ID, []string{t.ID})
	child := toChild(*t, favs[t.ID])
	resp := s.okResponse()
	resp.Song = &child
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetAlbumList(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User, id3 bool) {
	listType := strings.TrimSpace(params.get("type"))
	if listType == "" {
		s.writeError(w, params, ErrMissingParam, "Required parameter 'type' is missing")
		return
	}
	scope, ok := scopeFromMusicFolder(params.get("musicFolderId"))
	if !ok {
		s.writeError(w, params, ErrNotFound, "Music folder not found")
		return
	}
	size := clampInt(params.intDefault("size", 10), 1, 500)
	offset := clampInt(params.intDefault("offset", 0), 0, 1_000_000)
	fromYear := params.intDefault("fromYear", 0)
	toYear := params.intDefault("toYear", 0)

	albums, err := store.ListAlbumsSubsonic(s.db, u.ID, scope, listType, fromYear, toYear, size, offset)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to list albums")
		return
	}
	out := make([]AlbumID3, len(albums))
	for i, a := range albums {
		out[i] = toAlbumID3(a)
	}
	resp := s.okResponse()
	if id3 {
		resp.AlbumList2 = &AlbumList{Album: out}
	} else {
		resp.AlbumList = &AlbumList{Album: out}
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetRandomSongs(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	scope, ok := scopeFromMusicFolder(params.get("musicFolderId"))
	if !ok {
		s.writeError(w, params, ErrNotFound, "Music folder not found")
		return
	}
	size := clampInt(params.intDefault("size", 10), 1, 500)
	fromYear := params.intDefault("fromYear", 0)
	toYear := params.intDefault("toYear", 0)

	tracks, err := store.ListRandomTracksScoped(s.db, u.ID, scope, fromYear, toYear, size)
	if err != nil {
		s.writeError(w, params, ErrGeneric, "Failed to load random songs")
		return
	}
	resp := s.okResponse()
	resp.RandomSongs = &Songs{Song: s.toChildren(u.ID, tracks)}
	s.writeOK(w, params, resp)
}

func (s *Server) handleSearch(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User, id3 bool) {
	scope, ok := scopeFromMusicFolder(params.get("musicFolderId"))
	if !ok {
		s.writeError(w, params, ErrNotFound, "Music folder not found")
		return
	}
	// Beberapa klien OpenSubsonic (Symfonium/Feishin) mengirim query="" untuk sinkronisasi penuh.
	rawQuery := strings.TrimSpace(params.get("query"))
	query := strings.TrimSpace(strings.Trim(rawQuery, `"`))

	artistCount := optionalCountParam(params, "artistCount", 20, 500)
	artistOffset := clampInt(params.intDefault("artistOffset", 0), 0, 1_000_000)
	albumCount := optionalCountParam(params, "albumCount", 20, 500)
	albumOffset := clampInt(params.intDefault("albumOffset", 0), 0, 1_000_000)
	songCount := optionalCountParam(params, "songCount", 20, 500)
	songOffset := clampInt(params.intDefault("songOffset", 0), 0, 1_000_000)

	result := &SearchResult{
		Artist: []ArtistID3{},
		Album:  []AlbumID3{},
		Song:   []Child{},
	}

	if artistCount > 0 {
		artists, _, err := store.ListArtistsScoped(s.db, u.ID, scope, query, artistCount, artistOffset)
		if err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to search artists")
			return
		}
		result.Artist = make([]ArtistID3, len(artists))
		for i, a := range artists {
			result.Artist[i] = toArtistID3(a)
		}
	}

	if albumCount > 0 {
		albums, _, err := store.ListAlbumsScoped(s.db, u.ID, scope, query, "name", albumCount, albumOffset)
		if err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to search albums")
			return
		}
		result.Album = make([]AlbumID3, len(albums))
		for i, a := range albums {
			result.Album[i] = toAlbumID3(a)
		}
	}

	if songCount > 0 {
		var tracks []store.Track
		var err error
		if query == "" {
			tracks, _, err = store.ListTracksScoped(s.db, u.ID, store.TrackListOpts{
				Scope:  scope,
				Limit:  songCount,
				Offset: songOffset,
			})
		} else {
			limitFetch := clampInt(songCount+songOffset, 1, 500)
			allMatches, serr := store.SearchTracksScoped(s.db, u.ID, scope, query, limitFetch)
			err = serr
			if err == nil {
				if songOffset < len(allMatches) {
					end := songOffset + songCount
					if end > len(allMatches) {
						end = len(allMatches)
					}
					tracks = allMatches[songOffset:end]
				}
			}
		}
		if err != nil {
			s.writeError(w, params, ErrGeneric, "Failed to search songs")
			return
		}
		result.Song = s.toChildren(u.ID, tracks)
	}

	resp := s.okResponse()
	if id3 {
		resp.SearchResult3 = result
	} else {
		resp.SearchResult2 = result
	}
	s.writeOK(w, params, resp)
}

func optionalCountParam(params paramBag, key string, def, maxVal int) int {
	raw := strings.TrimSpace(params.get(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n <= 0 {
		return 0
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
