// Package console berisi mux listener API konsol (BANKSAL_PORTAL_ADDR):
// endpoint JSON /api/v1/* untuk SPA Svelte 5, /api/status untuk BitChord,
// dan /healthz. UI SSR/HTMX lama telah dihapus pada Fase 6 migrasi.
package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/upstream"
)

// Version adalah versi build yang dilaporkan /healthz, /api/v1/session, dan
// manifest addon. Build rilis meng-override lewat ldflags.
var Version = "dev"

const pingTimeout = 2 * time.Second

type health struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
	DB      string `json:"db"`
	Day     string `json:"day"`
}

type healthFail struct {
	OK bool   `json:"ok"`
	DB string `json:"db"`
}

// server memegang sesi, rate limit, job storage, dan dependensi data API konsol.
type server struct {
	db       *sql.DB
	cfg      *config.Config
	lim      *limits.Limits
	blob     storage.Store
	up       *upstream.Client
	jobs     *indexJobManager
	uploads  *uploadManager
	trusted  []*net.IPNet
	ipSalt   string
	sess     *auth.Manager
	keys     *auth.WindowLimiter
	login    *auth.LoginLimiter
	status   *auth.WindowLimiter
	dummyPHC string
	now      func() time.Time
	startAt  time.Time
}

// Options adalah dependensi opsional konsol.
type Options struct {
	Limits   *limits.Limits
	Storage  storage.Store
	Upstream *upstream.Client
	Now      func() time.Time
}

// New merakit http.Handler API konsol lengkap dengan sesi 12 jam, CSRF header,
// rate limit, /api/v1/*, /api/status, dan /healthz.
func New(db *sql.DB, cfg *config.Config, lim *limits.Limits) http.Handler {
	return NewWithOptions(db, cfg, Options{Limits: lim})
}

// NewWithOptions sama seperti New dengan dependensi opsional.
func NewWithOptions(db *sql.DB, cfg *config.Config, opts Options) http.Handler {
	if cfg == nil {
		cfg = &config.Config{}
	}

	dummyPHC, err := auth.HashPassword("banksal-dummy-password")
	if err != nil {
		panic(fmt.Sprintf("console: hash tiruan: %v", err))
	}

	up := opts.Upstream
	if up == nil && cfg.LibraryMode != config.LibraryLocal {
		up = upstream.New(cfg)
	}

	sess := auth.NewManager(!cfg.Insecure)
	s := &server{
		db:       db,
		cfg:      cfg,
		lim:      opts.Limits,
		blob:     opts.Storage,
		up:       up,
		jobs:     newIndexJobManager(opts.Now),
		uploads:  newUploadManager(opts.Now),
		trusted:  cfg.TrustedNets,
		sess:     sess,
		keys:     auth.NewWindowLimiter(),
		login:    auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		status:   auth.NewWindowLimiter(),
		dummyPHC: dummyPHC,
		now:      time.Now,
		startAt:  time.Now(),
	}
	if opts.Now != nil {
		s.now = opts.Now
		sess.SetClock(opts.Now)
		s.keys.SetClock(opts.Now)
		s.login.SetClock(opts.Now)
		s.status.SetClock(opts.Now)
	}
	if db != nil {
		if salt, err := store.IPSalt(db); err == nil {
			s.ipSalt = salt
		} else {
			slog.Warn("console: ip_salt tidak terbaca", "err", err.Error())
		}
	}

	mux := http.NewServeMux()

	// ---- data publik & kesehatan -----------------------------------------
	mux.HandleFunc("GET /api/status", s.handleAPIStatus)
	mux.HandleFunc("GET /healthz", s.handleHealth)

	// ---- API JSON SPA (/api/v1/*) ----------------------------------------
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/session", s.handleAPISessionGet)
	api.HandleFunc("POST /api/v1/session", s.handleAPISessionPost)
	api.HandleFunc("DELETE /api/v1/session", s.handleAPISessionDelete)

	// Katalog & API key
	api.Handle("GET /api/v1/tracks", s.apiUserGET(s.handleAPITracks))
	api.Handle("GET /api/v1/covers/{hash}", s.apiUserGET(s.handleAPICover))
	api.Handle("GET /api/v1/keys", s.apiUserGET(s.handleAPIKeysList))
	api.Handle("POST /api/v1/keys", s.apiUserMutate(s.handleAPIKeysCreate))
	api.Handle("POST /api/v1/keys/revoke-all", s.apiOwnerMutate(s.handleAPIKeysRevokeAll))
	api.Handle("POST /api/v1/keys/{id}/revoke", s.apiUserMutate(s.handleAPIKeysRevoke))
	api.Handle("POST /api/v1/keys/{id}/restore", s.apiOwnerMutate(s.handleAPIKeysRestore))
	api.Handle("PATCH /api/v1/keys/{id}", s.apiOwnerMutate(s.handleAPIKeysPatch))
	api.Handle("DELETE /api/v1/keys/{id}", s.apiOwnerMutate(s.handleAPIKeysDelete))

	// Pengguna, pengaturan, statistik, & event (owner-only)
	api.Handle("GET /api/v1/users", s.apiOwnerGET(s.handleAPIUsersList))
	api.Handle("POST /api/v1/users", s.apiOwnerMutate(s.handleAPIUsersCreate))
	api.Handle("PATCH /api/v1/users/{id}", s.apiOwnerMutate(s.handleAPIUsersPatch))
	api.Handle("GET /api/v1/settings", s.apiOwnerGET(s.handleAPISettingsGet))
	api.Handle("PUT /api/v1/settings", s.apiOwnerMutate(s.handleAPISettingsPut))
	api.Handle("GET /api/v1/stats", s.apiOwnerGET(s.handleAPIStats))
	api.Handle("GET /api/v1/events", s.apiOwnerGET(s.handleAPIEvents))

	// Penjelajah storage R2, unggah audio ber-chunk, hapus objek, & job indeks asinkron (owner-only)
	api.Handle("GET /api/v1/storage", s.apiOwnerGET(s.handleAPIStorageList))
	api.Handle("POST /api/v1/storage/delete", s.apiOwnerMutate(s.handleAPIStorageDelete))
	api.Handle("GET /api/v1/storage/organize", s.apiOwnerGET(s.handleAPIStorageOrganizePreview))
	api.Handle("POST /api/v1/storage/organize", s.apiOwnerMutate(s.handleAPIStorageOrganizeStart))
	api.Handle("POST /api/v1/storage/index", s.apiOwnerMutate(s.handleAPIStorageIndexStart))
	api.Handle("GET /api/v1/storage/jobs", s.apiOwnerGET(s.handleAPIStorageJobsCurrent))
	api.Handle("GET /api/v1/storage/jobs/{id}", s.apiOwnerGET(s.handleAPIStorageJobGet))
	api.Handle("POST /api/v1/storage/jobs/{id}/cancel", s.apiOwnerMutate(s.handleAPIStorageJobCancel))
	api.Handle("POST /api/v1/storage/uploads", s.apiOwnerMutate(s.handleAPIStorageUploadInit))
	api.Handle("PUT /api/v1/storage/uploads/{id}", s.apiOwnerMutate(s.handleAPIStorageUploadChunk))
	api.Handle("POST /api/v1/storage/uploads/{id}/complete", s.apiOwnerMutate(s.handleAPIStorageUploadComplete))
	api.Handle("DELETE /api/v1/storage/uploads/{id}", s.apiOwnerMutate(s.handleAPIStorageUploadCancel))

	api.HandleFunc("/{path...}", s.handleNotFound)
	mux.Handle("/api/v1/", s.apiCORS(api))

	// ---- fallback 404 JSON -----------------------------------------------
	mux.HandleFunc("/{path...}", s.handleNotFound)

	return securityHeaders(mux)
}

var errNotOwner = errors.New("console: butuh peran owner")

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, healthFail{OK: false, DB: "error"})
		return
	}
	writeJSON(w, http.StatusOK, health{OK: true, Version: Version, DB: "ok", Day: config.WIBDay(s.now())})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *server) settings() store.Settings {
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		slog.Warn("console: settings tidak terbaca", "err", err.Error())
		return store.DefaultSettings
	}
	return st
}
