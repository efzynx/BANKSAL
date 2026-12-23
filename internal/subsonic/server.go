package subsonic

import (
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// StoreResolver memilih storage.Store yang tepat untuk satu track (R2 utama,
// BYO R2 milik user, atau disk lokal).
type StoreResolver func(u *store.User, t *store.Track) (storage.Store, error)

// Options adalah dependensi opsional untuk OpenSubsonic server.
type Options struct {
	ResolveStore StoreResolver
	Limits       *limits.Limits
	Version      string
	Now          func() time.Time
}

// Server melayani seluruh endpoint OpenSubsonic di bawah /rest/*.
type Server struct {
	db           *sql.DB
	cfg          *config.Config
	resolveStore StoreResolver
	lim          *limits.Limits
	version      string
	now          func() time.Time
}

// New merakit http.Handler untuk endpoint OpenSubsonic (/rest/*).
func New(db *sql.DB, cfg *config.Config, opts Options) http.Handler {
	if cfg == nil {
		cfg = &config.Config{}
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "dev"
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	if db != nil && strings.TrimSpace(cfg.EncryptionKey) != "" {
		if encKey, err := secretbox.ParseKey(cfg.EncryptionKey); err == nil {
			resealLegacySubsonicSecrets(db, encKey)
		}
	}
	return &Server{
		db:           db,
		cfg:          cfg,
		resolveStore: opts.ResolveStore,
		lim:          opts.Limits,
		version:      ver,
		now:          nowFn,
	}
}

// paramBag menggabungkan parameter query URL dan body POST form-urlencoded
// sesuai ekstensi OpenSubsonic formPost.
type paramBag struct {
	values url.Values
}

func (p paramBag) get(key string) string {
	return p.values.Get(key)
}

func (p paramBag) all(key string) []string {
	return p.values[key]
}

func (p paramBag) intDefault(key string, def int) int {
	raw := strings.TrimSpace(p.values.Get(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// OpenSubsonic memakai kredensial parameter/API key (tanpa cookie),
	// sehingga CORS terbuka aman untuk klien web seperti Feishin Web.
	if r.Header.Get("Origin") != "" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Range")
		w.Header().Set("Access-Control-Max-Age", "600")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, POST, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	params := parseParams(w, r)

	// Normalisasi nama endpoint: /rest/getAlbumList2.view -> getAlbumList2
	endpoint := strings.TrimPrefix(r.URL.Path, "/rest/")
	endpoint = strings.TrimPrefix(endpoint, "/")
	endpoint = strings.TrimSuffix(endpoint, ".view")
	if idx := strings.IndexByte(endpoint, '/'); idx >= 0 {
		endpoint = endpoint[:idx]
	}

	// getOpenSubsonicExtensions boleh dipanggil dengan atau tanpa autentikasi
	// menurut spesifikasi OpenSubsonic, namun mayoritas klien mengirim auth.
	if endpoint == "getOpenSubsonicExtensions" {
		s.handleGetOpenSubsonicExtensions(w, r, params, nil)
		return
	}

	u, isAdmin, errCode, errMsg := s.authenticate(params)
	if errCode != 0 {
		s.writeError(w, params, errCode, errMsg)
		return
	}

	switch endpoint {
	// Sistem & Auth
	case "ping":
		s.handlePing(w, r, params, u)
	case "getLicense":
		s.handleGetLicense(w, r, params, u)
	case "tokenInfo":
		s.handleTokenInfo(w, r, params, u)
	case "getUser":
		s.handleGetUser(w, r, params, u, isAdmin)

	// Browse & Search
	case "getMusicFolders":
		s.handleGetMusicFolders(w, r, params, u)
	case "getGenres":
		s.handleGetGenres(w, r, params, u)
	case "getIndexes":
		s.handleGetIndexes(w, r, params, u)
	case "getArtists":
		s.handleGetArtists(w, r, params, u)
	case "getArtist":
		s.handleGetArtist(w, r, params, u)
	case "getAlbum":
		s.handleGetAlbum(w, r, params, u)
	case "getSong":
		s.handleGetSong(w, r, params, u)
	case "getAlbumList":
		s.handleGetAlbumList(w, r, params, u, false)
	case "getAlbumList2":
		s.handleGetAlbumList(w, r, params, u, true)
	case "getRandomSongs":
		s.handleGetRandomSongs(w, r, params, u)
	case "search2":
		s.handleSearch(w, r, params, u, false)
	case "search3":
		s.handleSearch(w, r, params, u, true)

	// Media & Lirik
	case "stream":
		s.handleStream(w, r, params, u, isAdmin)
	case "download":
		s.handleDownload(w, r, params, u, isAdmin)
	case "getCoverArt":
		s.handleGetCoverArt(w, r, params, u)
	case "getLyricsBySongId":
		s.handleGetLyricsBySongID(w, r, params, u)
	case "getLyrics":
		s.handleGetLyricsLegacy(w, r, params, u)

	// Koleksi Personal: Playlist, Starred, Scrobble
	case "getPlaylists":
		s.handleGetPlaylists(w, r, params, u)
	case "getPlaylist":
		s.handleGetPlaylist(w, r, params, u)
	case "createPlaylist":
		s.handleCreatePlaylist(w, r, params, u)
	case "updatePlaylist":
		s.handleUpdatePlaylist(w, r, params, u)
	case "deletePlaylist":
		s.handleDeletePlaylist(w, r, params, u)
	case "getStarred":
		s.handleGetStarred(w, r, params, u, false)
	case "getStarred2":
		s.handleGetStarred(w, r, params, u, true)
	case "star":
		s.handleStar(w, r, params, u, true)
	case "unstar":
		s.handleStar(w, r, params, u, false)
	case "scrobble":
		s.handleScrobble(w, r, params, u)

	default:
		s.writeError(w, params, ErrNotFound, "Unsupported OpenSubsonic endpoint: "+endpoint)
	}
}

func parseParams(w http.ResponseWriter, r *http.Request) paramBag {
	merged := make(url.Values)
	for k, vals := range r.URL.Query() {
		merged[k] = append([]string(nil), vals...)
	}
	if r.Method == http.MethodPost {
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if ct == "" || strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			if err := r.ParseForm(); err == nil {
				for k, vals := range r.PostForm {
					merged[k] = append(merged[k], vals...)
				}
			}
		}
	}
	return paramBag{values: merged}
}

func (s *Server) presignTTL() time.Duration {
	if s.cfg != nil && s.cfg.PresignTTLSeconds > 0 {
		return time.Duration(s.cfg.PresignTTLSeconds) * time.Second
	}
	return 15 * time.Minute
}

func (s *Server) toChildren(userID int64, tracks []store.Track) []Child {
	if len(tracks) == 0 {
		return []Child{}
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	favs, _ := store.FavoriteIDSet(s.db, userID, ids)
	out := make([]Child, len(tracks))
	for i, t := range tracks {
		out[i] = toChild(t, favs[t.ID])
	}
	return out
}
