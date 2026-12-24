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

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/store"
)

const (
	// searchTTL adalah umur cache pencarian (§8.2).
	searchTTL = 10 * time.Minute
	// searchMaxEntries membatasi jumlah query yang disimpan.
	searchMaxEntries = 256
	// maxSearchTracks adalah plafon track per respons (§8.2).
	maxSearchTracks = 15
	// settingsTTL mengikuti cache settings store (1 detik, §4).
	settingsTTL = time.Second
	// mediaSlotRetryAfter adalah Retry-After saat slot stream penuh (§6.4).
	mediaSlotRetryAfter = 5
	// keyCacheTTL adalah umur maksimum hasil resolusi key di memori. Perubahan
	// admin sudah terlihat lebih cepat lewat store.KeysVersion(); TTL hanya
	// jaring pengaman bila ada jalur tulis yang belum menaikkan versi
	// (docs/AUDIT-REVIEW.md §5.2).
	keyCacheTTL = 5 * time.Second
	// keyCacheMax membatasi peta cache sehingga key acak tak dikenal tidak bisa
	// menumbuhkannya tanpa batas.
	keyCacheMax = 4096
	// cachedTTL adalah umur cache hitungan track di katalog untuk /healthz (§5.3).
	cachedTTL = 2 * time.Second
)

// Deps adalah dependensi yang boleh dirakit pemanggil (main), supaya listener
// addon dan konsol memakai satu objek limits yang sama. Field nil diisi sendiri
// oleh NewServerWith. Version diisi main dari console.Version supaya manifest
// dan healthz melaporkan versi yang sama tanpa addon mengimpor paket konsol.
type Deps struct {
	Limits  *limits.Limits
	Version string
	// Library adalah sumber katalog SQLite + byte storage (disk lokal / R2).
	Library *library.Library
}

// Server memegang store, settings, limits, pustaka lokal, cache pencarian,
// dan manifest.
type Server struct {
	db     *sql.DB
	cfg    *config.Config
	mux    *http.ServeMux
	limits *limits.Limits
	lib    *library.Library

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

	// keyCache menyimpan hasil resolusi sha256 → Key, supaya /media tidak
	// melakukan SELECT per request (§5.2).
	keyMu    sync.RWMutex
	keyCache map[string]keyCacheEntry

	// cachedMu membungkus hitungan track di katalog untuk /healthz (§5.3).
	cachedMu  sync.Mutex
	cachedAt  time.Time
	cachedVal int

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
		db:       db,
		cfg:      cfg,
		trusted:  cfg.TrustedNets,
		now:      time.Now,
		version:  deps.Version,
		searches: make(map[string]searchEntry),
		keyCache: make(map[string]keyCacheEntry),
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

// Close membebaskan limits yang dirakit server ini sendiri.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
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
	if found.UserID != nil {
		owner, err := store.UserByID(s.db, *found.UserID)
		if err != nil || !owner.Active() {
			return nil, "", "", false
		}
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

// cachedTracks melaporkan jumlah track di katalog, di-cache cachedTTL supaya
// /healthz tidak melakukan query per request (§5.3).
func (s *Server) cachedTracks() int {
	s.cachedMu.Lock()
	defer s.cachedMu.Unlock()
	now := s.now()
	if !s.cachedAt.IsZero() && now.Sub(s.cachedAt) < cachedTTL {
		return s.cachedVal
	}
	v := 0
	if s.lib != nil {
		if n, err := s.lib.Count(); err == nil {
			v = n
		}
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

// publicBase mengembalikan dasar URL publik untuk tautan addon (/cover dan signed /media).
// Urutan prioritas:
//  1. BANKSAL_ADDON_PUBLIC_BASE_URL bila diisi eksplisit.
//  2. Host request saat ini bila cocok dengan daftar tepercaya ADDON_HOSTS (mencegah
//     URL addon dibajak oleh BANKSAL_PUBLIC_BASE_URL milik konsol/API utama).
//  3. BANKSAL_PUBLIC_BASE_URL sebagai fallback bila diisi.
//  4. Skema + r.Host (mode dev lokal).
func (s *Server) publicBase(r *http.Request) string {
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	if httpx.IsTrustedProxy(r, s.trusted) {
		if v := r.Header.Get("X-Forwarded-Proto"); v != "" {
			cand := strings.ToLower(strings.TrimSpace(strings.Split(v, ",")[0]))
			if cand == "https" || cand == "http" {
				proto = cand
			}
		}
	}
	if s.cfg != nil {
		if v := strings.TrimSpace(s.cfg.AddonPublicBaseURL); v != "" {
			return strings.TrimRight(v, "/")
		}
		if authority, ok := matchAddonHost(r.Host, s.cfg.AddonHosts, proto); ok {
			return proto + "://" + authority
		}
		if v := strings.TrimSpace(s.cfg.PublicBaseURL); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return proto + "://" + r.Host
}

func defaultPortForProto(proto string) string {
	if proto == "https" {
		return "443"
	}
	return "80"
}

func parseAuthority(raw string) (host, port string, ok bool) {
	v := strings.TrimSpace(raw)
	if v == "" || strings.ContainsAny(v, " \t\r\n/@?#") {
		return "", "", false
	}
	if h, p, err := net.SplitHostPort(v); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", "", false
		}
		h = strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
		if h == "" {
			return "", "", false
		}
		return h, strconv.Itoa(n), true
	}
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		h := strings.ToLower(strings.TrimSpace(v[1 : len(v)-1]))
		if net.ParseIP(h) == nil {
			return "", "", false
		}
		return h, "", true
	}
	if strings.Contains(v, ":") {
		if net.ParseIP(v) == nil {
			return "", "", false
		}
		return strings.ToLower(v), "", true
	}
	return strings.ToLower(v), "", true
}

func formatAuthority(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func matchAddonHost(rawHost string, allowed []string, proto string) (string, bool) {
	reqHost, reqPort, ok := parseAuthority(rawHost)
	if !ok || len(allowed) == 0 {
		return "", false
	}
	defPort := defaultPortForProto(proto)
	for _, entry := range allowed {
		cand := strings.ToLower(strings.TrimSpace(entry))
		if cand == "" {
			continue
		}
		cand = strings.TrimPrefix(cand, "https://")
		cand = strings.TrimPrefix(cand, "http://")
		if idx := strings.IndexByte(cand, '/'); idx >= 0 {
			cand = cand[:idx]
		}
		allowedHost, allowedPort, ok := parseAuthority(cand)
		if !ok || reqHost != allowedHost {
			continue
		}
		if allowedPort == "" {
			if reqPort == "" || reqPort == defPort {
				return formatAuthority(allowedHost, ""), true
			}
			continue
		}
		if reqPort == allowedPort {
			return formatAuthority(allowedHost, allowedPort), true
		}
	}
	return "", false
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
