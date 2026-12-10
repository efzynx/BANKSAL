// Package config memuat konfigurasi dari .env di root kerja lalu menimpanya
// dengan environment asli, dan memvalidasi semuanya sekali di saat boot.
//
// Sumber kebenaran daftar field: docs/ARCHITECTURE.md §4.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/httpx"
)

// WIB adalah zona Asia/Jakarta sebagai offset tetap (tanpa basis data tz).
var WIB = time.FixedZone("WIB", 7*3600)

// Default nilai env (docs/ARCHITECTURE.md §4).
const (
	defaultPortalAddr          = ":8080"
	defaultAddonAddr           = ":8081"
	defaultDBPath              = "data/banksal.db"
	defaultCacheDir            = ".cache"
	defaultBitchordAuthMode    = "log"
	defaultCatalogBase         = "https://tracks.monochrome.st"
	defaultUserAgent           = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultDailyTracksPerIP    = 120
	defaultDailyBudgetGB       = 20
	defaultMediaConcurrency    = 3
	defaultKeyTTLDays          = 30
	defaultKeyMaxDailyTracks   = 60
	defaultKeyCreatePerHour    = 5
	defaultStreamTTLSeconds    = 21600
	defaultDownloadConnections = 6
	defaultDownloadBlockKB     = 256
	defaultDownloadFirstKB     = 64
	defaultDownloadAheadSecs   = 45
	defaultDownloadAheadMaxMB  = 48
	defaultDownloadIdleMS      = 20000
	defaultUpstreamStallMS     = 15000
	defaultCacheMaxMB          = 2048
	defaultCachePruneMS        = 60000
	defaultLogLevel            = "info"
	// defaultLibraryMode menjaga deploy lama: tanpa LIBRARY_MODE, server tetap
	// memakai katalog upstream seperti sebelum rename.
	defaultLibraryMode = LibraryUpstream
	// defaultPresignTTLSeconds adalah umur presigned URL R2. Pendek dengan
	// sengaja: URL yang bocor hanya membuka satu track, sebentar.
	defaultPresignTTLSeconds = 900
)

// LIBRARY_MODE: sumber katalog. Nilai lain ditolak saat boot, karena salah
// ketik di sini menentukan apakah pencarian membaca SQLite atau katalog pihak
// ketiga — tidak boleh jatuh diam-diam ke salah satunya.
const (
	// LibraryUpstream: perilaku lama (Monochrome + cache blok).
	LibraryUpstream = "upstream"
	// LibraryLocal: katalog sendiri (SQLite FTS5) + storage.
	LibraryLocal = "local"
)

// EnvDotFile adalah nama file .env yang dicari di root kerja (cwd).
const EnvDotFile = ".env"

// Config adalah konfigurasi tervalidasi. Nama field mengikuti env §4 dengan
// pemetaan langsung: PORTAL_ADDR → PortalAddr, dan seterusnya.
type Config struct {
	PortalAddr string // BANKSAL_PORTAL_ADDR (alias lama: PORTAL_ADDR) — listener konsol
	AddonAddr  string // BANKSAL_ADDON_ADDR  (alias lama: ADDON_ADDR)  — listener addon
	DBPath     string // BANKSAL_DB_PATH     (alias lama: BD_DB_PATH)
	CacheDir   string // BANKSAL_CACHE_DIR   (alias lama: BD_CACHE_DIR)

	AdminPassword string // BANKSAL_ADMIN_PASSWORD — wajib tidak kosong
	Insecure      bool   // BANKSAL_INSECURE — cookie tanpa Secure
	MediaSecret   string // BANKSAL_MEDIA_SECRET — kosong = nanti dibaca/dibuat di .media-secret
	PublicBaseURL string // BANKSAL_PUBLIC_BASE_URL — kosong = dari request
	// WebOrigins adalah origin frontend SPA yang boleh memanggil /api/v1/*
	// dengan kredensial (BANKSAL_WEB_ORIGINS, dipisah koma). Kosong = tidak ada
	// origin lintas-situs yang diizinkan; konsol SSR tetap jalan seperti biasa.
	WebOrigins []string

	// TrustedProxies adalah isi TRUSTED_PROXIES apa adanya (CIDR atau IP
	// tunggal, dipisah koma). Kosong = tidak ada header proxy yang dipercaya.
	TrustedProxies []string
	// TrustedNets adalah TrustedProxies yang sudah di-parse saat Load. Nil
	// berarti tidak ada proxy tepercaya — default aman untuk instance telanjang.
	TrustedNets []*net.IPNet

	BitchordAuthMode string   // BITCHORD_AUTH_MODE — off|log|enforce
	BitchordHosts    []string // BITCHORD_HOSTS — hostname publik (log/healthz)

	// LibraryMode memilih sumber katalog: "upstream" (Monochrome, perilaku
	// lama) atau "local" (koleksi sendiri). Dipilih saat boot, bukan per
	// request — cache pencarian dan tempat byte berbeda total.
	LibraryMode string // LIBRARY_MODE
	// LibraryDir adalah akar berkas audio untuk mode local di disk. Wajib
	// selama belum ada storage jarak jauh (R2).
	LibraryDir string // BANKSAL_LIBRARY_DIR
	// PresignTTLSeconds adalah umur presigned URL storage jarak jauh.
	PresignTTLSeconds int // BANKSAL_PRESIGN_TTL

	// Kredensial Cloudflare R2 (S3 API). Kosong = byte audio dibaca dari disk
	// lokal. Prefix R2_ sengaja tanpa nama produk: ini namespace SDK/alat S3,
	// bukan milik banksal.
	R2AccountID       string // R2_ACCOUNT_ID
	R2AccessKeyID     string // R2_ACCESS_KEY_ID
	R2SecretAccessKey string // R2_SECRET_ACCESS_KEY
	R2Bucket          string // R2_BUCKET
	R2Endpoint        string // R2_ENDPOINT — kosong = https://<account>.r2.cloudflarestorage.com
	R2Prefix          string // R2_PREFIX — awalan key objek, opsional

	CatalogBase       string   // CATALOG_BASE
	UpstreamFallbacks []string // UPSTREAM_FALLBACKS
	StreamBase        []string // STREAM_BASE — kosong = ikut katalog
	UpstreamUserAgent string   // UPSTREAM_USER_AGENT
	// UpstreamSession adalah token `s` statis untuk endpoint audio
	// (UPSTREAM_SESSION). Kosong = tidak ditempelkan.
	UpstreamSession string
	// UpstreamSessionFile adalah path file token `s` yang dibaca ulang tanpa
	// restart (UPSTREAM_SESSION_FILE). Menang atas UpstreamSession bila ada.
	UpstreamSessionFile string

	DailyTracksPerIP  int // DAILY_TRACKS_PER_IP
	DailyBudgetGB     int // DAILY_BUDGET_GB
	MediaConcurrency  int // MEDIA_CONCURRENCY
	KeyTTLDays        int // KEY_TTL_DAYS
	KeyMaxDailyTracks int // KEY_MAX_DAILY_TRACKS
	KeyCreatePerHour  int // KEY_CREATE_PER_HOUR
	StreamTTLSeconds  int // STREAM_TTL_SECONDS

	DownloadConnections  int // DOWNLOAD_CONNECTIONS
	DownloadBlockKB      int // DOWNLOAD_BLOCK_KB
	DownloadFirstKB      int // DOWNLOAD_FIRST_KB
	DownloadAheadSeconds int // DOWNLOAD_AHEAD_SECONDS
	DownloadAheadMaxMB   int // DOWNLOAD_AHEAD_MAX_MB
	DownloadIdleMS       int // DOWNLOAD_IDLE_MS
	UpstreamStallMS      int // UPSTREAM_STALL_MS

	CacheMaxMB   int // CACHE_MAX_MB
	CachePruneMS int // CACHE_PRUNE_MS

	LogLevel string // LOG_LEVEL — debug|info|warn|error
}

// Durations adalah tampilan time.Duration dari field yang bernilai milidetik/detik.
type Durations struct {
	StreamTTL     time.Duration
	DownloadIdle  time.Duration
	UpstreamStall time.Duration
	CachePrune    time.Duration
	DownloadAhead time.Duration
}

// Durations mengubah field detik/milidetik menjadi time.Duration.
func (c *Config) Durations() Durations {
	return Durations{
		StreamTTL:     time.Duration(c.StreamTTLSeconds) * time.Second,
		DownloadIdle:  time.Duration(c.DownloadIdleMS) * time.Millisecond,
		UpstreamStall: time.Duration(c.UpstreamStallMS) * time.Millisecond,
		CachePrune:    time.Duration(c.CachePruneMS) * time.Millisecond,
		DownloadAhead: time.Duration(c.DownloadAheadSeconds) * time.Second,
	}
}

// Bytes adalah tampilan byte dari field berlabel MB/GB/KB.
type Bytes struct {
	DailyBudget      int64
	CacheMax         int64
	DownloadAheadMax int64
	DownloadBlock    int64
	DownloadFirst    int64
}

const (
	mb = 1024 * 1024
	gb = 1024 * mb
)

// Bytes mengubah field berlabel MB/GB/KB menjadi byte.
func (c *Config) Bytes() Bytes {
	return Bytes{
		DailyBudget:      int64(c.DailyBudgetGB) * gb,
		CacheMax:         int64(c.CacheMaxMB) * mb,
		DownloadAheadMax: int64(c.DownloadAheadMaxMB) * mb,
		DownloadBlock:    int64(c.DownloadBlockKB) * 1024,
		DownloadFirst:    int64(c.DownloadFirstKB) * 1024,
	}
}

// WIBDay memformat t dalam zona WIB sebagai YYYY-MM-DD.
func WIBDay(t time.Time) string {
	return t.In(WIB).Format("2006-01-02")
}

// SecondsToWIBMidnight mengembalikan sisa detik sampai 00:00 WIB berikutnya.
// Nilai selalu 1..86400 sehingga aman dipakai sebagai Retry-After.
func SecondsToWIBMidnight(t time.Time) int {
	lt := t.In(WIB)
	next := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, WIB).AddDate(0, 0, 1)
	secs := int(next.Sub(lt) / time.Second)
	if secs <= 0 {
		return 1
	}
	return secs
}

// Load membaca .env di cwd (kalau ada), menimpanya dengan env asli, lalu
// memvalidasi seluruh field. Error memuat semua field yang bermasalah.
func Load() (*Config, error) {
	fileEnv, err := loadDotEnv(EnvDotFile)
	if err != nil {
		return nil, err
	}
	return load(func(key string) (string, bool) {
		if v, ok := os.LookupEnv(key); ok {
			return v, true
		}
		v, ok := fileEnv[key]
		return v, ok
	})
}

// load membangun Config dari fungsi lookup (env asli → .env → default).
func load(lookup func(string) (string, bool)) (*Config, error) {
	l := &loader{lookup: lookup}

	cfg := &Config{
		PortalAddr:          l.strAliased("BANKSAL_PORTAL_ADDR", []string{"PORTAL_ADDR"}, defaultPortalAddr),
		AddonAddr:           l.strAliased("BANKSAL_ADDON_ADDR", []string{"ADDON_ADDR"}, defaultAddonAddr),
		DBPath:              l.strAliased("BANKSAL_DB_PATH", []string{"BD_DB_PATH"}, defaultDBPath),
		CacheDir:            l.strAliased("BANKSAL_CACHE_DIR", []string{"BD_CACHE_DIR"}, defaultCacheDir),
		AdminPassword:       l.rawAliased("BANKSAL_ADMIN_PASSWORD", []string{"BD_ADMIN_PASSWORD"}, ""),
		Insecure:            l.booleanAliased("BANKSAL_INSECURE", []string{"BD_INSECURE"}, false),
		MediaSecret:         l.rawAliased("BANKSAL_MEDIA_SECRET", []string{"BD_MEDIA_SECRET"}, ""),
		PublicBaseURL:       l.strAliased("BANKSAL_PUBLIC_BASE_URL", []string{"BD_PUBLIC_BASE_URL"}, ""),
		WebOrigins:          l.list("BANKSAL_WEB_ORIGINS"),
		TrustedProxies:      l.list("TRUSTED_PROXIES"),
		BitchordAuthMode:    l.str("BITCHORD_AUTH_MODE", defaultBitchordAuthMode),
		BitchordHosts:       l.list("BITCHORD_HOSTS"),
		LibraryMode:         l.str("LIBRARY_MODE", defaultLibraryMode),
		LibraryDir:          l.str("BANKSAL_LIBRARY_DIR", ""),
		PresignTTLSeconds:   l.positiveInt("BANKSAL_PRESIGN_TTL", defaultPresignTTLSeconds),
		R2AccountID:         l.rawAliased("R2_ACCOUNT_ID", nil, ""),
		R2AccessKeyID:       l.rawAliased("R2_ACCESS_KEY_ID", nil, ""),
		R2SecretAccessKey:   l.rawAliased("R2_SECRET_ACCESS_KEY", nil, ""),
		R2Bucket:            l.str("R2_BUCKET", ""),
		R2Endpoint:          l.str("R2_ENDPOINT", ""),
		R2Prefix:            l.str("R2_PREFIX", ""),
		CatalogBase:         l.str("CATALOG_BASE", defaultCatalogBase),
		UpstreamFallbacks:   l.list("UPSTREAM_FALLBACKS"),
		StreamBase:          l.list("STREAM_BASE"),
		UpstreamUserAgent:   l.str("UPSTREAM_USER_AGENT", defaultUserAgent),
		UpstreamSession:     l.raw("UPSTREAM_SESSION", ""),
		UpstreamSessionFile: l.raw("UPSTREAM_SESSION_FILE", ""),

		DailyTracksPerIP:  l.positiveInt("DAILY_TRACKS_PER_IP", defaultDailyTracksPerIP),
		DailyBudgetGB:     l.positiveInt("DAILY_BUDGET_GB", defaultDailyBudgetGB),
		MediaConcurrency:  l.positiveInt("MEDIA_CONCURRENCY", defaultMediaConcurrency),
		KeyTTLDays:        l.positiveInt("KEY_TTL_DAYS", defaultKeyTTLDays),
		KeyMaxDailyTracks: l.positiveInt("KEY_MAX_DAILY_TRACKS", defaultKeyMaxDailyTracks),
		KeyCreatePerHour:  l.positiveInt("KEY_CREATE_PER_HOUR", defaultKeyCreatePerHour),
		StreamTTLSeconds:  l.positiveInt("STREAM_TTL_SECONDS", defaultStreamTTLSeconds),

		DownloadConnections:  l.positiveInt("DOWNLOAD_CONNECTIONS", defaultDownloadConnections),
		DownloadBlockKB:      l.positiveInt("DOWNLOAD_BLOCK_KB", defaultDownloadBlockKB),
		DownloadFirstKB:      l.positiveInt("DOWNLOAD_FIRST_KB", defaultDownloadFirstKB),
		DownloadAheadSeconds: l.positiveInt("DOWNLOAD_AHEAD_SECONDS", defaultDownloadAheadSecs),
		DownloadAheadMaxMB:   l.positiveInt("DOWNLOAD_AHEAD_MAX_MB", defaultDownloadAheadMaxMB),
		DownloadIdleMS:       l.positiveInt("DOWNLOAD_IDLE_MS", defaultDownloadIdleMS),
		UpstreamStallMS:      l.positiveInt("UPSTREAM_STALL_MS", defaultUpstreamStallMS),

		CacheMaxMB:   l.positiveInt("CACHE_MAX_MB", defaultCacheMaxMB),
		CachePruneMS: l.positiveInt("CACHE_PRUNE_MS", defaultCachePruneMS),

		LogLevel: l.str("LOG_LEVEL", defaultLogLevel),
	}

	problems := l.problems
	if cfg.AdminPassword == "" {
		problems = append(problems, "BANKSAL_ADMIN_PASSWORD: wajib diisi (tidak boleh kosong)")
	}
	// Proxy tepercaya divalidasi sekarang, bukan saat request pertama: env yang
	// salah harus menghentikan boot dengan pesan yang menyebut entrinya.
	for _, origin := range cfg.WebOrigins {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" || u.RawQuery != "" {
			return nil, fmt.Errorf("BANKSAL_WEB_ORIGINS: %q bukan origin murni (contoh: https://app.example.com)", origin)
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return nil, fmt.Errorf("BANKSAL_WEB_ORIGINS: %q harus http:// atau https://", origin)
		}
	}

	nets, err := httpx.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		problems = append(problems, err.Error())
	} else {
		cfg.TrustedNets = nets
	}
	problems = append(problems, checkAddr("BANKSAL_PORTAL_ADDR", cfg.PortalAddr)...)
	problems = append(problems, checkAddr("BANKSAL_ADDON_ADDR", cfg.AddonAddr)...)
	problems = append(problems, checkURL("CATALOG_BASE", cfg.CatalogBase)...)
	for i, u := range cfg.UpstreamFallbacks {
		problems = append(problems, checkURL(fmt.Sprintf("UPSTREAM_FALLBACKS[%d]", i), u)...)
	}
	for i, u := range cfg.StreamBase {
		problems = append(problems, checkURL(fmt.Sprintf("STREAM_BASE[%d]", i), u)...)
	}
	if cfg.PublicBaseURL != "" {
		problems = append(problems, checkURL("BANKSAL_PUBLIC_BASE_URL", cfg.PublicBaseURL)...)
	}
	if !validChoice(cfg.LogLevel, "debug", "info", "warn", "error") {
		problems = append(problems, fmt.Sprintf("LOG_LEVEL: %q tidak dikenal (pilih debug|info|warn|error)", cfg.LogLevel))
	}
	if !validChoice(cfg.BitchordAuthMode, "off", "log", "enforce") {
		problems = append(problems, fmt.Sprintf("BITCHORD_AUTH_MODE: %q tidak dikenal (pilih off|log|enforce)", cfg.BitchordAuthMode))
	}
	if !validChoice(cfg.LibraryMode, LibraryUpstream, LibraryLocal) {
		problems = append(problems, fmt.Sprintf("LIBRARY_MODE: %q tidak dikenal (pilih upstream|local)", cfg.LibraryMode))
	}
	// R2: sebagian terisi lebih berbahaya daripada kosong seluruhnya, karena
	// server akan tampak siap lalu gagal menandatangani setiap track.
	if cfg.R2AnySet() && !cfg.R2Configured() {
		var missing []string
		for _, f := range []struct {
			name string
			set  bool
		}{
			{"R2_ACCESS_KEY_ID", cfg.R2AccessKeyID != ""},
			{"R2_SECRET_ACCESS_KEY", cfg.R2SecretAccessKey != ""},
			{"R2_BUCKET", cfg.R2Bucket != ""},
			{"R2_ACCOUNT_ID (atau R2_ENDPOINT)", cfg.R2AccountID != "" || cfg.R2Endpoint != ""},
		} {
			if !f.set {
				missing = append(missing, f.name)
			}
		}
		problems = append(problems, fmt.Sprintf(
			"R2 tidak lengkap: %s kosong (isi semuanya, atau kosongkan seluruh R2_* untuk memakai disk)",
			strings.Join(missing, ", ")))
	}
	if cfg.LibraryMode == LibraryLocal && !cfg.R2Configured() && strings.TrimSpace(cfg.LibraryDir) == "" {
		// Mode local butuh byte dari suatu tempat: bucket R2 atau direktori disk.
		problems = append(problems, "BANKSAL_LIBRARY_DIR: wajib diisi saat LIBRARY_MODE=local tanpa R2_* (akar berkas audio)")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("config tidak valid:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return cfg, nil
}

// loader mengumpulkan nilai + daftar masalah parsing, supaya semua error bisa
// dilaporkan bersamaan.
type loader struct {
	lookup   func(string) (string, bool)
	problems []string
}

// get mengembalikan nilai mentah (sudah di-trim) dan status terisi.
func (l *loader) get(key string) (string, bool) {
	v, ok := l.lookup(key)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(v), true
}

// str mengembalikan nilai string; kosong = pakai default.
func (l *loader) str(key, def string) string {
	if v, ok := l.get(key); ok && v != "" {
		return v
	}
	return def
}

// raw mengambil nilai apa adanya (boleh kosong, mis. secret).
func (l *loader) raw(key, def string) string {
	if v, ok := l.get(key); ok {
		return v
	}
	return def
}

// firstAlias mengembalikan nilai pertama yang terisi dari nama utama lalu alias
// lama. Nama utama selalu menang, sehingga operator bisa bermigrasi bertahap:
// selama satu rilis, BD_* (dan PORTAL_ADDR/ADDON_ADDR tanpa prefix) masih dibaca
// tetapi BANKSAL_* menentukan bila keduanya diisi.
func (l *loader) firstAlias(primary string, legacy []string, rawValue bool) (string, bool) {
	for i, key := range append([]string{primary}, legacy...) {
		v, ok := l.get(key)
		if !ok {
			continue
		}
		// Nilai mentah (secret) boleh kosong dan tetap berarti "disetel" hanya
		// untuk nama utama; alias kosong = tidak dipakai.
		if v != "" || (rawValue && i == 0) {
			return v, true
		}
	}
	return "", false
}

// strAliased membaca string dengan nama baru + alias lama, lalu default.
func (l *loader) strAliased(primary string, legacy []string, def string) string {
	if v, ok := l.firstAlias(primary, legacy, false); ok {
		return v
	}
	return def
}

// rawAliased membaca nilai mentah (secret) dengan nama baru + alias lama.
func (l *loader) rawAliased(primary string, legacy []string, def string) string {
	if v, ok := l.firstAlias(primary, legacy, true); ok {
		return v
	}
	return def
}

// booleanAliased membaca boolean dengan nama baru + alias lama.
func (l *loader) booleanAliased(primary string, legacy []string, def bool) bool {
	key, v, ok := "", "", false
	for _, k := range append([]string{primary}, legacy...) {
		if got, found := l.get(k); found && got != "" {
			key, v, ok = k, got, true
			break
		}
	}
	if !ok {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		l.problems = append(l.problems, fmt.Sprintf("%s: %q bukan boolean (pakai 1 atau 0)", key, v))
		return def
	}
}

// positiveInt mem-parse nilai > 0; gagal parse atau <= 0 dicatat sebagai masalah
// dan default dipakai agar sisa validasi tetap berjalan.
func (l *loader) positiveInt(key string, def int) int {
	v, ok := l.get(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.problems = append(l.problems, fmt.Sprintf("%s: %q bukan bilangan bulat", key, v))
		return def
	}
	if n <= 0 {
		l.problems = append(l.problems, fmt.Sprintf("%s: harus > 0 (dapat %d)", key, n))
		return def
	}
	return n
}

// boolean menerima 1/0/true/false/yes/no/on/off.
func (l *loader) boolean(key string, def bool) bool {
	v, ok := l.get(key)
	if !ok || v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		l.problems = append(l.problems, fmt.Sprintf("%s: %q bukan boolean (pakai 1 atau 0)", key, v))
		return def
	}
}

// list memecah nilai berkoma, membuang entri kosong.
func (l *loader) list(key string) []string {
	v, ok := l.get(key)
	if !ok || v == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// loadDotEnv membaca .env minimal: KEY=VALUE, komentar '#', nilai boleh dikutip,
// baris kosong diabaikan. File tidak ada bukan error (map kosong).
//
// Komentar boleh mengawali baris, atau mengikuti nilai setelah spasi —
// `PORT=:8080  # listener` menghasilkan ":8080". Tanda '#' di dalam nilai
// berkutip ("a#b") dipertahankan, jadi kata sandi bertanda '#' tetap utuh.
func loadDotEnv(path string) (map[string]string, error) {
	out := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return out, nil
		}
		return nil, fmt.Errorf("config: buka %s: %w", path, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 8192), 1024*1024)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: baris tanpa '=' (harus KEY=VALUE)", path, line)
		}
		key = strings.TrimSpace(strings.TrimPrefix(key, "export "))
		if key == "" {
			return nil, fmt.Errorf("%s:%d: nama kunci kosong", path, line)
		}
		out[key] = unquote(stripComment(strings.TrimSpace(value)))
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("config: baca %s: %w", path, err)
	}
	return out, nil
}

// stripComment membuang komentar di belakang nilai: '#' yang berada di awal
// atau didahului spasi/tab. Nilai berkutip dikembalikan apa adanya sampai
// tanda kutip penutupnya, agar '#' di dalamnya tidak dianggap komentar.
func stripComment(v string) string {
	if v == "" {
		return v
	}
	if v[0] == '"' || v[0] == '\'' {
		quote := v[0]
		for i := 1; i < len(v); i++ {
			if v[i] == '\\' && quote == '"' {
				i++
				continue
			}
			if v[i] == quote {
				return v[:i+1]
			}
		}
		return v // kutip tidak tertutup: biarkan, validasi yang menolak
	}
	for i := 0; i < len(v); i++ {
		if v[i] == '#' && (i == 0 || v[i-1] == ' ' || v[i-1] == '	') {
			return strings.TrimSpace(v[:i])
		}
	}
	return v
}

// unquote membuang tanda kutip pembungkus tunggal atau ganda.
func unquote(v string) string {
	if len(v) < 2 {
		return v
	}
	switch {
	case v[0] == '"' && v[len(v)-1] == '"':
		if u, err := strconv.Unquote(v); err == nil {
			return u
		}
		return v[1 : len(v)-1]
	case v[0] == '\'' && v[len(v)-1] == '\'':
		return v[1 : len(v)-1]
	}
	return v
}

// checkAddr memastikan v berbentuk host:port yang valid (host boleh kosong).
func checkAddr(name, v string) []string {
	host, port, err := net.SplitHostPort(v)
	if err != nil {
		return []string{fmt.Sprintf("%s: %q bukan host:port yang valid (%v)", name, v, err)}
	}
	if port == "" {
		return []string{fmt.Sprintf("%s: %q tidak punya port", name, v)}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return []string{fmt.Sprintf("%s: port %q tidak valid (1..65535)", name, port)}
	}
	if host != "" {
		if ip := net.ParseIP(host); ip == nil && !validHostname(host) {
			return []string{fmt.Sprintf("%s: host %q tidak valid", name, host)}
		}
	}
	return nil
}

// checkURL memastikan v adalah URL http(s) absolut.
func checkURL(name, v string) []string {
	u, err := url.Parse(v)
	if err != nil {
		return []string{fmt.Sprintf("%s: %q bukan URL valid (%v)", name, v, err)}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return []string{fmt.Sprintf("%s: %q harus diawali http:// atau https://", name, v)}
	}
	if u.Host == "" {
		return []string{fmt.Sprintf("%s: %q tidak punya host", name, v)}
	}
	return nil
}

func validChoice(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// validHostname memeriksa label DNS sederhana (huruf, angka, '-', '.').
func validHostname(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}
