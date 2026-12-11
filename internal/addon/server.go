// Package addon adalah mux listener addon (BANKSAL_ADDON_ADDR): manifest, healthz,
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
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/addon/cache"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/upstream"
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
	// keyCacheTTL adalah umur maksimum hasil resolusi key di memori. Perubahan
	// admin sudah terlihat lebih cepat lewat store.KeysVersion(); TTL hanya
	// jaring pengaman bila ada jalur tulis yang belum menaikkan versi
	// (docs/AUDIT-REVIEW.md §5.2).
	keyCacheTTL = 5 * time.Second
	// keyCacheMax membatasi peta cache sehingga key acak tak dikenal tidak bisa
	// menumbuhkannya tanpa batas.
	keyCacheMax = 4096
	// cachedTTL adalah umur cache hitungan track di disk untuk /healthz (§5.3).
	cachedTTL = 2 * time.Second
)

// Deps adalah dependensi yang boleh dirakit pemanggil (main), supaya listener
// addon dan konsol memakai satu objek limits yang sama. Field nil diisi sendiri
// oleh NewServerWith. Version diisi main dari console.Version supaya manifest
// dan healthz melaporkan versi yang sama tanpa addon mengimpor paket konsol.
type Deps struct {
	Limits   *limits.Limits
	Cache    *cache.Manager
	Upstream *upstream.Client
	Version  string
	// Library nil = LIBRARY_MODE=upstream (perilaku lama). Non-nil = katalog
	// sendiri: /search membaca SQLite dan byte dari storage.
	Library *library.Library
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
	// lib non-nil berarti LIBRARY_MODE=local: /search dan /stream membaca
	// katalog sendiri, bukan mem-proxy katalog upstream.
	lib *library.Library

	secret []byte
	ipSalt string
	// version dilaporkan manifest.json; default "dev" untuk build lokal.
	version string
	// trusted adalah TRUSTED_PROXIES yang sudah diparse (docs/AUDIT-REVIEW.md
	// §3.3). Kosong = header proxy tidak dipercaya sama sekali.
	trusted []*net.IPNet
	now     func() time.Time

	settingsMu  sync.Mutex
	settingsAt  time.Time
	settingsVal store.Settings

	searchMu sync.Mutex
	searches map[string]searchEntry
	// trackFormats memetakan trackID → container ("flac"/"mp4") supaya
	// hintFor O(1) dan tidak memindai seluruh cache pencarian (§5.5). Refcount
	// menjaga entri tetap ada selama masih dirujuk satu hasil pencarian.
	trackFormats   map[string]string
	trackFormatRef map[string]int

	// keyCache menyimpan hasil resolusi sha256 → Key, supaya /media tidak
	// melakukan SELECT per request (§5.2).
	keyMu    sync.RWMutex
	keyCache map[string]keyCacheEntry

	// cachedMu membungkus hitungan track di disk; os.ReadDir hanya boleh
	// berjalan sekali per cachedTTL (§5.3).
	cachedMu  sync.Mutex
	cachedAt  time.Time
	cachedVal int

	ownsCache  bool
	ownsLimits bool
	closeOnce  sync.Once
}

// searchEntry adalah satu hasil pencarian yang di-cache.
type searchEntry struct {
	at     time.Time
	tracks []searchTrack
	// gen adalah store.TracksVersion() saat hasil ini disimpan. Kalau katalog
	// berubah (impor, indeks objek R2, prune), entri lama tidak boleh dipakai:
	// tanpa ini, track yang baru diindeks tidak muncul sampai TTL 10 menit habis.
	gen uint64
}

// keyCacheEntry adalah satu hasil resolusi key. key nil berarti hash itu
// dipastikan tidak ada (negative cache), bukan error database.
type keyCacheEntry struct {
	key *store.Key
	at  time.Time
	ver uint64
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
		db:             db,
		cfg:            cfg,
		trusted:        cfg.TrustedNets,
		now:            time.Now,
		version:        deps.Version,
		searches:       make(map[string]searchEntry),
		trackFormats:   make(map[string]string),
		trackFormatRef: make(map[string]int),
		keyCache:       make(map[string]keyCacheEntry),
	}
	if s.version == "" {
		s.version = "dev"
	}

	if db != nil {
		if salt, err := store.IPSalt(db); err == nil {
			s.ipSalt = salt
		} else {
			slog.Warn("addon: ip_salt tidak terbaca", "err", err.Error())
		}
	}

	s.lib = deps.Library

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
	mux.HandleFunc("GET /{key}/cover/{hash}", s.handleCover)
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
	found, foundOK := s.lookupKey(raw)
	if !foundOK {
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

// lookupKey mengembalikan Key untuk key mentah, dari cache bila masih segar.
// Satu-satunya SELECT ke tabel keys terjadi saat cache meleset atau generasi
// tabel berubah (§5.2).
func (s *Server) lookupKey(raw string) (*store.Key, bool) {
	hash := store.HashKey(raw)
	ver := store.KeysVersion()
	now := s.now()

	s.keyMu.RLock()
	entry, hit := s.keyCache[hash]
	s.keyMu.RUnlock()
	if hit && entry.ver == ver && now.Sub(entry.at) < keyCacheTTL {
		return entry.key, entry.key != nil
	}

	found, err := store.FindByKey(s.db, raw)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		// Gangguan DB: jangan menebak dan jangan meng-cache kegagalan.
		slog.Warn("addon: resolusi key gagal", "err", err.Error())
		return nil, false
	}
	if errors.Is(err, store.ErrNotFound) {
		found = nil
	}

	s.keyMu.Lock()
	if len(s.keyCache) >= keyCacheMax {
		s.keyCache = make(map[string]keyCacheEntry, keyCacheMax)
	}
	s.keyCache[hash] = keyCacheEntry{key: found, at: now, ver: ver}
	s.keyMu.Unlock()

	if found == nil {
		return nil, false
	}
	return found, true
}

// ipHash menghitung ip_hash peminta dari salt instalasi. Definisi IP klien
// datang dari internal/httpx supaya konsol dan addon memakai satu aturan yang
// sama (audit §3.3, §3.6, §5.1).
func (s *Server) ipHash(r *http.Request) string {
	return store.HashIP(s.ipSalt, httpx.ClientIP(r, s.trusted))
}

// cachedTracks melaporkan jumlah track yang punya file audio di disk, di-cache
// cachedTTL supaya /healthz tidak melakukan os.ReadDir per request (§5.3).
func (s *Server) cachedTracks() int {
	s.cachedMu.Lock()
	defer s.cachedMu.Unlock()
	now := s.now()
	if !s.cachedAt.IsZero() && now.Sub(s.cachedAt) < cachedTTL {
		return s.cachedVal
	}
	v := 0
	switch {
	case s.lib != nil:
		// Mode local: yang bermakna adalah jumlah track di katalog.
		if n, err := s.lib.Count(); err == nil {
			v = n
		}
	case s.cache != nil:
		v = s.cache.Cached()
	}
	s.cachedAt, s.cachedVal = now, v
	return v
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
