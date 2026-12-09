// Package addon adalah mux listener addon (ADDON_ADDR): manifest, healthz,
// proxy pencarian, metadata track + signed URL, dan range proxy media
// (docs/ARCHITECTURE.md §6.2, §8).
//
// Semua route berada di bawah prefix /<key>/ dan key diresolusi lewat sha256 ke
// tabel keys. Key tidak dikenal, dicabut, kedaluwarsa, atau tidak cocok ip_hash
// menghasilkan 404 yang sama persis — server ini tidak membocorkan apa pun.
package addon

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/bd-addon/internal/addon/cache"
	"github.com/efzynx/bd-addon/internal/config"
	"github.com/efzynx/bd-addon/internal/limits"
	"github.com/efzynx/bd-addon/internal/store"
	"github.com/efzynx/bd-addon/internal/upstream"
)

const (
	// searchTTL adalah umur cache pencarian (§8.2).
	searchTTL = 10 * time.Minute
	// searchMaxEntries membatasi jumlah query yang disimpan.
	searchMaxEntries = 256
	// maxSearchTracks adalah plafon track per respons (§8.2).
	maxSearchTracks = 15
	// maxReleaseTitles adalah plafon judul album yang diambil (§8.2).
	maxReleaseTitles = 8
	// releaseWorkers adalah paralelisme pengambilan judul album (§8.2).
	releaseWorkers = 4
	// streamProbeWait adalah batas /stream menunggu probe (§8.3).
	streamProbeWait = 2500 * time.Millisecond
	// settingsTTL mengikuti cache settings store (1 detik, §4).
	settingsTTL = time.Second
	// mediaSlotRetryAfter adalah Retry-After saat slot stream penuh (§6.4).
	mediaSlotRetryAfter = 5
	// mediaTotalWait adalah batas menunggu ukuran file di /media.
	mediaTotalWait = 10 * time.Second
)

// Deps adalah dependensi yang boleh dirakit pemanggil (main), supaya listener
// addon dan konsol memakai satu objek limits yang sama. Field nil diisi sendiri
// oleh NewServerWith.
type Deps struct {
	Limits   *limits.Limits
	Cache    *cache.Manager
	Upstream *upstream.Client
}

// Server memegang store, settings, limits, klien upstream, cache blok, cache
// pencarian, dan manifest.
type Server struct {
	db     *sql.DB
	cfg    *config.Config
	mux    *http.ServeMux
	limits *limits.Limits
	up     *upstream.Client
	cache  *cache.Manager

	secret []byte
	ipSalt string
	now    func() time.Time

	settingsMu  sync.Mutex
	settingsAt  time.Time
	settingsVal store.Settings

	searchMu sync.Mutex
	searches map[string]searchEntry

	ownsCache  bool
	ownsLimits bool
	closeOnce  sync.Once
}

// searchEntry adalah satu hasil pencarian yang di-cache.
type searchEntry struct {
	at     time.Time
	tracks []searchTrack
}

// New merakit http.Handler addon (§6.2). Server ini membuat limits, cache, dan
// klien upstream sendiri; pemanggil yang perlu satu objek limits bersama
// listener konsol (Fase 5) memakai NewServerWith dengan Deps.
func New(db *sql.DB, cfg *config.Config) http.Handler {
	return NewServer(db, cfg)
}

// NewServer merakit Server dengan seluruh dependensinya sendiri.
func NewServer(db *sql.DB, cfg *config.Config) *Server {
	return NewServerWith(db, cfg, Deps{})
}

// NewServerWith merakit Server dengan dependensi pilihan pemanggil.
func NewServerWith(db *sql.DB, cfg *config.Config, deps Deps) *Server {
	if cfg == nil {
		cfg = &config.Config{}
	}
	s := &Server{
		db:       db,
		cfg:      cfg,
		now:      time.Now,
		searches: make(map[string]searchEntry),
	}

	if db != nil {
		if salt, err := store.IPSalt(db); err == nil {
			s.ipSalt = salt
		} else {
			slog.Warn("addon: ip_salt tidak terbaca", "err", err.Error())
		}
	}

	s.up = deps.Upstream
	if s.up == nil {
		s.up = upstream.New(cfg)
	}

	s.cache = deps.Cache
	if s.cache == nil {
		s.cache = cache.NewWith(cfg.CacheDir, cfg, s.up)
		s.ownsCache = true
	}

	s.limits = deps.Limits
	if s.limits == nil {
		st := store.DefaultSettings
		if db != nil {
			if got, err := store.LoadSettings(db, cfg); err == nil {
				st = got
			} else {
				slog.Warn("addon: settings tidak terbaca", "err", err.Error())
			}
		}
		s.limits = limits.New(db, cfg, st)
		s.ownsLimits = true
	}

	s.secret = loadMediaSecret(cfg)
	s.mux = s.routes()
	return s
}

// routes memasang pola §6.2. GET juga melayani HEAD (perilaku ServeMux).
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{key}/manifest.json", s.handleManifest)
	mux.HandleFunc("GET /{key}/healthz", s.handleHealthz)
	mux.HandleFunc("GET /{key}/search", s.handleSearch)
	mux.HandleFunc("GET /{key}/stream/{id}", s.handleStream)
	mux.HandleFunc("GET /{key}/media/{id}", s.handleMedia)
	mux.HandleFunc("/", s.handleNotFound)
	return mux
}

// ServeHTTP memenuhi http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// Close membebaskan cache dan limits yang dirakit server ini sendiri.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		if s.ownsCache && s.cache != nil {
			s.cache.Close()
		}
		if s.ownsLimits && s.limits != nil {
			s.limits.Close()
		}
	})
}

// handleNotFound adalah 404 JSON untuk semua path yang tidak dikenal (§6.2).
func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.notFound(w)
}

// notFound menulis 404 yang sama untuk key tak dikenal maupun path salah.
func (s *Server) notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
}

// errorBody adalah badan JSON standar untuk kegagalan.
type errorBody struct {
	Error string `json:"error"`
}

// authorize meresolusi key pada path dan memastikan key itu Live + cocok IP.
// Semua kegagalan menjadi false tanpa membedakan penyebabnya (§6.2).
func (s *Server) authorize(r *http.Request) (key *store.Key, raw, ipHash string, ok bool) {
	raw = r.PathValue("key")
	if raw == "" || s.db == nil {
		return nil, "", "", false
	}
	found, err := store.FindByKey(s.db, raw)
	if err != nil || found == nil {
		return nil, "", "", false
	}
	if !store.Live(found, s.now().Unix()) {
		return nil, "", "", false
	}
	ipHash = s.ipHash(r)
	if !store.MatchesIP(found, ipHash) {
		return nil, "", "", false
	}
	return found, raw, ipHash, true
}

// ipHash menghitung ip_hash peminta dari salt instalasi.
func (s *Server) ipHash(r *http.Request) string {
	return store.HashIP(s.ipSalt, clientIP(r))
}

// clientIP mengikuti urutan §6.2: CF-Connecting-IP → X-Forwarded-For[0] →
// RemoteAddr tanpa port.
func clientIP(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if i := strings.Index(v, ","); i >= 0 {
			v = v[:i]
		}
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// settings mengembalikan settings runtime dengan cache 1 detik (§4).
func (s *Server) settings() store.Settings {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	now := s.now()
	if !s.settingsAt.IsZero() && now.Sub(s.settingsAt) < settingsTTL {
		return s.settingsVal
	}
	val := store.DefaultSettings
	if s.db != nil {
		if got, err := store.LoadSettings(s.db, s.cfg); err == nil {
			val = got
		}
	}
	s.settingsVal, s.settingsAt = val, now
	return val
}

// publicBase mengembalikan dasar URL publik untuk signed link (§8.4).
func (s *Server) publicBase(r *http.Request) string {
	if s.cfg != nil {
		if v := strings.TrimSpace(s.cfg.PublicBaseURL); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	proto := "http"
	if v := r.Header.Get("X-Forwarded-Proto"); v != "" {
		proto = strings.TrimSpace(strings.Split(v, ",")[0])
	} else if r.TLS != nil {
		proto = "https"
	}
	return proto + "://" + r.Host
}

// signMedia menghitung exp + sig untuk satu path media (§8.4).
func (s *Server) signMedia(path string) (int64, string) {
	ttl := int64(21600)
	if s.cfg != nil && s.cfg.StreamTTLSeconds > 0 {
		ttl = int64(s.cfg.StreamTTLSeconds)
	}
	exp := s.now().Unix() + ttl
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(path + "." + strconv.FormatInt(exp, 10)))
	return exp, base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyMedia memeriksa exp numerik, umur, dan HMAC terhadap path.
func (s *Server) verifyMedia(path, expRaw, sig string) bool {
	if expRaw == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil {
		return false
	}
	if exp < s.now().Unix() {
		return false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(path + "." + strconv.FormatInt(exp, 10)))
	want := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	return hmac.Equal(got, want)
}

// mediaPath menyusun path yang ditandatangani untuk satu track.
func mediaPath(rawKey, id string) string {
	return "/" + rawKey + "/media/" + id
}

// writeJSON menulis JSON dengan header §6.4 (JSON lain: no-store).
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
