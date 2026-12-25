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
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/secretbox"
)

// WIB adalah zona Asia/Jakarta sebagai offset tetap (tanpa basis data tz).
var WIB = time.FixedZone("WIB", 7*3600)

// Default nilai env.
const (
	defaultPortalAddr        = ":8080"
	defaultAddonAddr         = ":8081"
	defaultDBPath            = "data/banksal.db"
	defaultAddonAuthMode     = "log"
	defaultDailyTracksPerIP  = 120
	defaultDailyBudgetGB     = 20
	defaultMediaConcurrency  = 3
	defaultKeyTTLDays        = 30
	defaultKeyMaxDailyTracks = 60
	defaultKeyCreatePerHour  = 5
	defaultStreamTTLSeconds  = 21600
	defaultLogLevel          = "info"
	defaultLibraryMode       = LibraryLocal
	defaultSMTPPort          = 587
	defaultSMTPFromName      = "BANKSAL"
	// defaultPresignTTLSeconds adalah umur presigned URL R2. Pendek dengan
	// sengaja: URL yang bocor hanya membuka satu track, sebentar.
	defaultPresignTTLSeconds      = 900
	defaultStreamWorkerTTLSeconds = 900
	defaultStreamWorkerMaxChunk   = 4 * 1024 * 1024
	minStreamWorkerMaxChunk       = 256 * 1024
	maxStreamWorkerMaxChunk       = 4 * 1024 * 1024
)

// LIBRARY_MODE: BANKSAL v2 hanya menggunakan katalog sendiri (SQLite FTS5 +
// storage lokal atau Cloudflare R2). Nilai "upstream" ditolak tegas saat boot.
const (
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

	AdminPassword string // BANKSAL_ADMIN_PASSWORD — wajib tidak kosong
	Insecure      bool   // BANKSAL_INSECURE — cookie tanpa Secure
	MediaSecret   string // BANKSAL_MEDIA_SECRET — kosong = nanti dibaca/dibuat di .media-secret
	// EncryptionKey adalah kunci master 32-byte (hex 64 / base64) untuk
	// mengenkripsi kredensial BYO R2 dan token OpenSubsonic di SQLite.
	EncryptionKey      string // BANKSAL_ENCRYPTION_KEY
	PublicBaseURL      string // BANKSAL_PUBLIC_BASE_URL — kosong = dari request
	AddonPublicBaseURL string // BANKSAL_ADDON_PUBLIC_BASE_URL — opsional, khusus URL publik listener addon
	// WebOrigins adalah origin frontend SPA yang boleh memanggil /api/v1/*
	// dengan kredensial (BANKSAL_WEB_ORIGINS, dipisah koma). Kosong = tidak ada
	// origin lintas-situs yang diizinkan.
	WebOrigins []string

	// TrustedProxies adalah isi TRUSTED_PROXIES apa adanya (CIDR atau IP
	// tunggal, dipisah koma). Kosong = tidak ada header proxy yang dipercaya.
	TrustedProxies []string
	// TrustedNets adalah TrustedProxies yang sudah di-parse saat Load. Nil
	// berarti tidak ada proxy tepercaya — default aman untuk instance telanjang.
	TrustedNets []*net.IPNet

	AddonAuthMode string   // ADDON_AUTH_MODE (alias lama: BITCHORD_AUTH_MODE) — off|log|enforce
	AddonHosts    []string // ADDON_HOSTS (alias lama: BITCHORD_HOSTS) — hostname publik (log/healthz)

	// LibraryMode dipertahankan untuk kompatibilitas konfigurasi ("local").
	LibraryMode string // LIBRARY_MODE
	// LibraryDir adalah akar berkas audio di disk lokal. Wajib bila R2_* kosong.
	LibraryDir string // BANKSAL_LIBRARY_DIR
	// PresignTTLSeconds adalah umur presigned URL storage jarak jauh.
	PresignTTLSeconds int // BANKSAL_PRESIGN_TTL

	// Stream worker edge offload untuk track stream-only di bucket R2 utama server.
	StreamWorkerURL           string // BANKSAL_STREAM_WORKER_URL
	StreamWorkerSecret        string // BANKSAL_STREAM_WORKER_SECRET
	StreamWorkerTTLSeconds    int    // BANKSAL_STREAM_WORKER_TTL
	StreamWorkerMaxChunkBytes int    // BANKSAL_STREAM_WORKER_MAX_CHUNK_BYTES

	// Kredensial Cloudflare R2 (S3 API). Kosong = byte audio dibaca dari disk
	// lokal. Prefix R2_ sengaja tanpa nama produk: ini namespace SDK/alat S3,
	// bukan milik banksal.
	R2AccountID       string // R2_ACCOUNT_ID
	R2AccessKeyID     string // R2_ACCESS_KEY_ID
	R2SecretAccessKey string // R2_SECRET_ACCESS_KEY
	R2Bucket          string // R2_BUCKET
	R2Endpoint        string // R2_ENDPOINT — kosong = https://<account>.r2.cloudflarestorage.com
	R2Prefix          string // R2_PREFIX — awalan key objek, opsional

	// Konfigurasi SMTP relay (Brevo atau SMTP STARTTLS/TLS standar) untuk
	// verifikasi email, kode konfirmasi ganti kata sandi, dan reset kata sandi.
	SMTPHost     string // BANKSAL_SMTP_HOST (mis. smtp-relay.brevo.com)
	SMTPPort     int    // BANKSAL_SMTP_PORT (default 587, dukung 465 implicit TLS)
	SMTPUser     string // BANKSAL_SMTP_USER
	SMTPPass     string // BANKSAL_SMTP_PASS
	SMTPFrom     string // BANKSAL_SMTP_FROM
	SMTPFromName string // BANKSAL_SMTP_FROM_NAME (default BANKSAL)

	// Konfigurasi billing (server-only, tidak pernah dikirim ke klien publik).
	MayarAPIKey        string // MAYAR_API_KEY
	MayarEnv           string // MAYAR_ENV — sandbox (default) | production
	AppURL             string // APP_URL — URL publik aplikasi untuk referensi checkout/webhook
	MayarWebhookSecret string // MAYAR_WEBHOOK_SECRET — opsional di sandbox, wajib di production
	QRISStaticPayload  string // QRIS_STATIC_PAYLOAD — fallback string QRIS statis jika belum diatur di Admin Settings

	DailyTracksPerIP  int // DAILY_TRACKS_PER_IP
	DailyBudgetGB     int // DAILY_BUDGET_GB
	MediaConcurrency  int // MEDIA_CONCURRENCY
	KeyTTLDays        int // KEY_TTL_DAYS
	KeyMaxDailyTracks int // KEY_MAX_DAILY_TRACKS
	KeyCreatePerHour  int // KEY_CREATE_PER_HOUR
	StreamTTLSeconds  int // STREAM_TTL_SECONDS

	LogLevel string // LOG_LEVEL — debug|info|warn|error

	// Warnings menyimpan peringatan non-fatal saat boot (mis. pemakaian nama
	// env lama BITCHORD_* / BD_* yang sudah digantikan).
	Warnings []string
}

// Durations adalah tampilan time.Duration dari field yang bernilai detik.
type Durations struct {
	StreamTTL time.Duration
}

// SMTPConfigured melaporkan apakah konfigurasi SMTP relay sudah lengkap dan
// konsisten (username & password harus sama-sama terisi atau sama-sama kosong).
func (c *Config) SMTPConfigured() bool {
	if c == nil || strings.TrimSpace(c.SMTPHost) == "" || strings.TrimSpace(c.SMTPFrom) == "" {
		return false
	}
	hasUser := strings.TrimSpace(c.SMTPUser) != ""
	hasPass := strings.TrimSpace(c.SMTPPass) != ""
	return hasUser == hasPass
}

// SMTPAnySet melaporkan apakah sebagian variabel SMTP diisi (mencegah config setengah jadi).
func (c *Config) SMTPAnySet() bool {
	if c == nil {
		return false
	}
	return strings.TrimSpace(c.SMTPHost) != "" ||
		strings.TrimSpace(c.SMTPUser) != "" ||
		strings.TrimSpace(c.SMTPPass) != "" ||
		strings.TrimSpace(c.SMTPFrom) != ""
}

// MayarConfigured melaporkan apakah integrasi billing Mayar V2 memiliki API key.
func (c *Config) MayarConfigured() bool {
	return c != nil && strings.TrimSpace(c.MayarAPIKey) != ""
}

// Durations mengubah field detik menjadi time.Duration.
func (c *Config) Durations() Durations {
	return Durations{
		StreamTTL: time.Duration(c.StreamTTLSeconds) * time.Second,
	}
}

// Bytes adalah tampilan byte dari field berlabel GB.
type Bytes struct {
	DailyBudget int64
}

const (
	mb = 1024 * 1024
	gb = 1024 * mb
)

// Bytes mengubah field berlabel GB menjadi byte.
func (c *Config) Bytes() Bytes {
	return Bytes{
		DailyBudget: int64(c.DailyBudgetGB) * gb,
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
		PortalAddr:                l.strAliased("BANKSAL_PORTAL_ADDR", []string{"PORTAL_ADDR"}, defaultPortalAddr),
		AddonAddr:                 l.strAliased("BANKSAL_ADDON_ADDR", []string{"ADDON_ADDR"}, defaultAddonAddr),
		DBPath:                    l.strAliased("BANKSAL_DB_PATH", []string{"BD_DB_PATH"}, defaultDBPath),
		AdminPassword:             l.rawAliased("BANKSAL_ADMIN_PASSWORD", []string{"BD_ADMIN_PASSWORD"}, ""),
		Insecure:                  l.booleanAliased("BANKSAL_INSECURE", []string{"BD_INSECURE"}, false),
		MediaSecret:               l.rawAliased("BANKSAL_MEDIA_SECRET", []string{"BD_MEDIA_SECRET"}, ""),
		EncryptionKey:             l.raw("BANKSAL_ENCRYPTION_KEY", ""),
		PublicBaseURL:             l.strAliased("BANKSAL_PUBLIC_BASE_URL", []string{"BD_PUBLIC_BASE_URL"}, ""),
		AddonPublicBaseURL:        l.str("BANKSAL_ADDON_PUBLIC_BASE_URL", ""),
		WebOrigins:                l.list("BANKSAL_WEB_ORIGINS"),
		TrustedProxies:            l.list("TRUSTED_PROXIES"),
		AddonAuthMode:             l.strAliased("ADDON_AUTH_MODE", []string{"BITCHORD_AUTH_MODE"}, defaultAddonAuthMode),
		AddonHosts:                l.listAliased("ADDON_HOSTS", []string{"BITCHORD_HOSTS"}),
		LibraryMode:               l.str("LIBRARY_MODE", defaultLibraryMode),
		LibraryDir:                l.str("BANKSAL_LIBRARY_DIR", ""),
		PresignTTLSeconds:         l.positiveInt("BANKSAL_PRESIGN_TTL", defaultPresignTTLSeconds),
		StreamWorkerURL:           strings.TrimRight(l.str("BANKSAL_STREAM_WORKER_URL", ""), "/"),
		StreamWorkerSecret:        strings.TrimSpace(l.raw("BANKSAL_STREAM_WORKER_SECRET", "")),
		StreamWorkerTTLSeconds:    l.positiveInt("BANKSAL_STREAM_WORKER_TTL", defaultStreamWorkerTTLSeconds),
		StreamWorkerMaxChunkBytes: l.positiveInt("BANKSAL_STREAM_WORKER_MAX_CHUNK_BYTES", defaultStreamWorkerMaxChunk),
		R2AccountID:               l.rawAliased("R2_ACCOUNT_ID", nil, ""),
		R2AccessKeyID:             l.rawAliased("R2_ACCESS_KEY_ID", nil, ""),
		R2SecretAccessKey:         l.rawAliased("R2_SECRET_ACCESS_KEY", nil, ""),
		R2Bucket:                  l.str("R2_BUCKET", ""),
		R2Endpoint:                l.str("R2_ENDPOINT", ""),
		R2Prefix:                  l.str("R2_PREFIX", ""),

		SMTPHost:     l.str("BANKSAL_SMTP_HOST", ""),
		SMTPPort:     l.positiveInt("BANKSAL_SMTP_PORT", defaultSMTPPort),
		SMTPUser:     l.raw("BANKSAL_SMTP_USER", ""),
		SMTPPass:     l.raw("BANKSAL_SMTP_PASS", ""),
		SMTPFrom:     l.str("BANKSAL_SMTP_FROM", ""),
		SMTPFromName: l.str("BANKSAL_SMTP_FROM_NAME", defaultSMTPFromName),

		MayarAPIKey:        l.raw("MAYAR_API_KEY", ""),
		MayarEnv:           strings.ToLower(l.str("MAYAR_ENV", "sandbox")),
		AppURL:             l.str("APP_URL", ""),
		MayarWebhookSecret: l.raw("MAYAR_WEBHOOK_SECRET", ""),
		QRISStaticPayload:  strings.TrimSpace(l.raw("QRIS_STATIC_PAYLOAD", "")),

		DailyTracksPerIP:  l.positiveInt("DAILY_TRACKS_PER_IP", defaultDailyTracksPerIP),
		DailyBudgetGB:     l.positiveInt("DAILY_BUDGET_GB", defaultDailyBudgetGB),
		MediaConcurrency:  l.positiveInt("MEDIA_CONCURRENCY", defaultMediaConcurrency),
		KeyTTLDays:        l.positiveInt("KEY_TTL_DAYS", defaultKeyTTLDays),
		KeyMaxDailyTracks: l.positiveInt("KEY_MAX_DAILY_TRACKS", defaultKeyMaxDailyTracks),
		KeyCreatePerHour:  l.positiveInt("KEY_CREATE_PER_HOUR", defaultKeyCreatePerHour),
		StreamTTLSeconds:  l.positiveInt("STREAM_TTL_SECONDS", defaultStreamTTLSeconds),

		LogLevel: l.str("LOG_LEVEL", defaultLogLevel),
		Warnings: l.warnings,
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
	if !validChoice(cfg.MayarEnv, "sandbox", "production") {
		problems = append(problems, fmt.Sprintf("MAYAR_ENV: %q tidak dikenal (pilih sandbox|production)", cfg.MayarEnv))
	}
	if cfg.MayarConfigured() && cfg.MayarEnv == "production" && strings.TrimSpace(cfg.MayarWebhookSecret) == "" {
		problems = append(problems, "MAYAR_WEBHOOK_SECRET: wajib diisi saat MAYAR_ENV=production dan MAYAR_API_KEY aktif")
	}
	if cfg.AppURL != "" {
		problems = append(problems, checkBaseURL("APP_URL", cfg.AppURL)...)
	}
	if cfg.PublicBaseURL != "" {
		problems = append(problems, checkURL("BANKSAL_PUBLIC_BASE_URL", cfg.PublicBaseURL)...)
	}
	if cfg.AddonPublicBaseURL != "" {
		problems = append(problems, checkBaseURL("BANKSAL_ADDON_PUBLIC_BASE_URL", cfg.AddonPublicBaseURL)...)
	}
	if cfg.StreamWorkerURL != "" {
		problems = append(problems, checkBaseURL("BANKSAL_STREAM_WORKER_URL", cfg.StreamWorkerURL)...)
		if !cfg.Insecure && !strings.HasPrefix(strings.ToLower(cfg.StreamWorkerURL), "https://") {
			problems = append(problems, "BANKSAL_STREAM_WORKER_URL: wajib https:// di produksi agar token HMAC tidak lewat plaintext (atau set BANKSAL_INSECURE=1 untuk dev lokal)")
		}
		if len(cfg.StreamWorkerSecret) < 32 {
			problems = append(problems, "BANKSAL_STREAM_WORKER_SECRET: wajib minimal 32 karakter saat BANKSAL_STREAM_WORKER_URL diisi")
		}
	} else if cfg.StreamWorkerSecret != "" {
		problems = append(problems, "BANKSAL_STREAM_WORKER_URL: wajib diisi bila BANKSAL_STREAM_WORKER_SECRET diatur")
	}
	if cfg.StreamWorkerTTLSeconds < 30 || cfg.StreamWorkerTTLSeconds > 3600 {
		problems = append(problems, fmt.Sprintf("BANKSAL_STREAM_WORKER_TTL: %d di luar rentang 30..3600 detik", cfg.StreamWorkerTTLSeconds))
	}
	if cfg.StreamWorkerMaxChunkBytes < minStreamWorkerMaxChunk || cfg.StreamWorkerMaxChunkBytes > maxStreamWorkerMaxChunk {
		problems = append(problems, fmt.Sprintf("BANKSAL_STREAM_WORKER_MAX_CHUNK_BYTES: %d di luar rentang %d..%d byte", cfg.StreamWorkerMaxChunkBytes, minStreamWorkerMaxChunk, maxStreamWorkerMaxChunk))
	}
	if cfg.EncryptionKey != "" {
		if _, err := secretbox.ParseKey(cfg.EncryptionKey); err != nil {
			problems = append(problems, "BANKSAL_ENCRYPTION_KEY: harus kunci 32 byte (64 karakter hex atau base64)")
		}
	}
	if !validChoice(cfg.LogLevel, "debug", "info", "warn", "error") {
		problems = append(problems, fmt.Sprintf("LOG_LEVEL: %q tidak dikenal (pilih debug|info|warn|error)", cfg.LogLevel))
	}
	if !validChoice(cfg.AddonAuthMode, "off", "log", "enforce") {
		problems = append(problems, fmt.Sprintf("ADDON_AUTH_MODE: %q tidak dikenal (pilih off|log|enforce)", cfg.AddonAuthMode))
	}
	if cfg.LibraryMode == "upstream" {
		problems = append(problems, "LIBRARY_MODE: mode \"upstream\" sudah dihapus pada BANKSAL v2; gunakan storage lokal (BANKSAL_LIBRARY_DIR) atau Cloudflare R2 (R2_*)")
	} else if !validChoice(cfg.LibraryMode, LibraryLocal) {
		problems = append(problems, fmt.Sprintf("LIBRARY_MODE: %q tidak dikenal (hanya mendukung local)", cfg.LibraryMode))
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
	if !cfg.R2Configured() && strings.TrimSpace(cfg.LibraryDir) == "" {
		problems = append(problems, "BANKSAL_LIBRARY_DIR: wajib diisi bila R2_* tidak dikonfigurasi (akar berkas audio)")
	}
	if cfg.SMTPAnySet() && !cfg.SMTPConfigured() {
		var missing []string
		if strings.TrimSpace(cfg.SMTPHost) == "" {
			missing = append(missing, "BANKSAL_SMTP_HOST")
		}
		if strings.TrimSpace(cfg.SMTPFrom) == "" {
			missing = append(missing, "BANKSAL_SMTP_FROM")
		}
		hasUser := strings.TrimSpace(cfg.SMTPUser) != ""
		hasPass := strings.TrimSpace(cfg.SMTPPass) != ""
		if hasUser && !hasPass {
			missing = append(missing, "BANKSAL_SMTP_PASS")
		}
		if hasPass && !hasUser {
			missing = append(missing, "BANKSAL_SMTP_USER")
		}
		problems = append(problems, fmt.Sprintf(
			"SMTP tidak lengkap: %s kosong (isi keduanya untuk autentikasi atau kosongkan seluruh pasangan)",
			strings.Join(missing, ", ")))
	}
	if cfg.SMTPConfigured() {
		if cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
			problems = append(problems, fmt.Sprintf("BANKSAL_SMTP_PORT: port %d tidak valid (1..65535)", cfg.SMTPPort))
		}
		if addr, err := mail.ParseAddress(cfg.SMTPFrom); err != nil || addr.Address != cfg.SMTPFrom {
			problems = append(problems, fmt.Sprintf("BANKSAL_SMTP_FROM: %q bukan alamat email valid", cfg.SMTPFrom))
		}
		if strings.ContainsAny(cfg.SMTPHost, "\r\n") || strings.ContainsAny(cfg.SMTPFromName, "\r\n") {
			problems = append(problems, "BANKSAL_SMTP_HOST/BANKSAL_SMTP_FROM_NAME: tidak boleh memuat baris baru")
		}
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
	warnings []string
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
			if i > 0 {
				l.warnings = append(l.warnings, fmt.Sprintf("env lama %s masih dipakai; ganti ke %s", key, primary))
			}
			return v, true
		}
	}
	return "", false
}

// listAliased memecah nilai berkoma dengan nama utama + alias lama.
func (l *loader) listAliased(primary string, legacy []string) []string {
	v, ok := l.firstAlias(primary, legacy, false)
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
	for i, k := range append([]string{primary}, legacy...) {
		if got, found := l.get(k); found && got != "" {
			if i > 0 {
				l.warnings = append(l.warnings, fmt.Sprintf("env lama %s masih dipakai; ganti ke %s", k, primary))
			}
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

// checkBaseURL memastikan v adalah base URL http(s) absolut yang aman untuk
// konkatenasi route: tanpa userinfo, query string, atau fragment.
func checkBaseURL(name, v string) []string {
	if errs := checkURL(name, v); len(errs) > 0 {
		return errs
	}
	u, err := url.Parse(v)
	if err != nil {
		return []string{fmt.Sprintf("%s: %q bukan URL valid (%v)", name, v, err)}
	}
	var errs []string
	if u.Hostname() == "" {
		errs = append(errs, fmt.Sprintf("%s: %q tidak punya hostname valid", name, v))
	}
	if u.User != nil {
		errs = append(errs, fmt.Sprintf("%s: tidak boleh memuat kredensial userinfo", name))
	}
	if u.RawQuery != "" || u.ForceQuery {
		errs = append(errs, fmt.Sprintf("%s: tidak boleh memuat query string", name))
	}
	if u.Fragment != "" || strings.Contains(v, "#") {
		errs = append(errs, fmt.Sprintf("%s: tidak boleh memuat fragment (#)", name))
	}
	return errs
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
