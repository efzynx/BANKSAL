// Package console provides the HTTP mux for BANKSAL_PORTAL_ADDR:
// JSON API endpoints (/api/v1/*) for the Svelte 5 console and native clients,
// public status (/api/status), OpenSubsonic (/rest/*), and /healthz.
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
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/billing"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/mailer"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/subsonic"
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
	db                *sql.DB
	cfg               *config.Config
	lim               *limits.Limits
	blob              storage.Store
	mail              mailer.Sender
	billing           *billing.Service
	jobs              *indexJobManager
	uploads           *uploadManager
	vaultJobs         *indexJobManager
	vaultUploads      *uploadManager
	vaultUploadMetaMu sync.Mutex
	vaultUploadMeta   map[string]vaultUploadMeta
	byoClients        *byoClientCache
	trusted           []*net.IPNet
	ipSalt            string
	sess              *auth.Manager
	keys              *auth.WindowLimiter
	reg               *auth.WindowLimiter
	userCheck         *auth.WindowLimiter
	emailReq          *auth.WindowLimiter
	emailFail         *auth.LoginLimiter
	resetReq          *auth.WindowLimiter
	resetFail         *auth.LoginLimiter
	resetMailSem      chan struct{}
	login             *auth.LoginLimiter
	pwFail            *auth.LoginLimiter
	status            *auth.WindowLimiter
	billingChan       *auth.WindowLimiter
	webhookLim        *auth.WindowLimiter
	dummyPHC          string
	live              *liveTracker
	updateJob         *updateJobState
	annHub            *announcementHub
	now               func() time.Time
	startAt           time.Time
}

// Options adalah dependensi opsional konsol.
type Options struct {
	Limits           *limits.Limits
	Storage          storage.Store
	Mailer           mailer.Sender
	Billing          *billing.Service
	BYOStorageFactor func(store.UserStorage, string, string) (storage.Store, error)
	Now              func() time.Time
	BackgroundCtx    context.Context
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

	mailSender := opts.Mailer
	if mailSender == nil && cfg.SMTPConfigured() {
		smtpSender, serr := mailer.NewSMTP(mailer.Config{
			Host:     cfg.SMTPHost,
			Port:     cfg.SMTPPort,
			Username: cfg.SMTPUser,
			Password: cfg.SMTPPass,
			From:     cfg.SMTPFrom,
			FromName: cfg.SMTPFromName,
		})
		if serr != nil {
			slog.Warn("console: SMTP relay gagal diinisialisasi, fitur email dinonaktifkan", "err", serr.Error())
		} else {
			mailSender = smtpSender
		}
	}

	billSvc := opts.Billing
	if billSvc == nil && db != nil {
		billSvc = billing.NewService(billing.ServiceConfig{
			DB: db,
			Client: billing.NewClient(billing.ClientConfig{
				APIKey: cfg.MayarAPIKey,
				Env:    cfg.MayarEnv,
				Now:    opts.Now,
			}),
			WebhookSecret:      cfg.MayarWebhookSecret,
			FallbackQRISStatic: cfg.QRISStaticPayload,
			Now:                opts.Now,
		})
	}

	sess := auth.NewManager(!cfg.Insecure)
	s := &server{
		db:              db,
		cfg:             cfg,
		lim:             opts.Limits,
		blob:            opts.Storage,
		mail:            mailSender,
		billing:         billSvc,
		jobs:            newIndexJobManager(opts.Now),
		uploads:         newUploadManager(opts.Now),
		vaultJobs:       newIndexJobManager(opts.Now),
		vaultUploads:    newUploadManager(opts.Now),
		vaultUploadMeta: make(map[string]vaultUploadMeta),
		byoClients:      newBYOClientCache(opts.BYOStorageFactor),
		trusted:         cfg.TrustedNets,
		sess:            sess,
		keys:            auth.NewWindowLimiter(),
		reg:             auth.NewWindowLimiter(),
		userCheck:       auth.NewWindowLimiter(),
		emailReq:        auth.NewWindowLimiter(),
		emailFail:       auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		resetReq:        auth.NewWindowLimiter(),
		resetFail:       auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		resetMailSem:    make(chan struct{}, 16),
		login:           auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		pwFail:          auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		status:          auth.NewWindowLimiter(),
		billingChan:     auth.NewWindowLimiter(),
		webhookLim:      auth.NewWindowLimiter(),
		dummyPHC:        dummyPHC,
		live:            newLiveTracker(opts.Now),
		updateJob:       &updateJobState{},
		annHub:          newAnnouncementHub(),
		now:             time.Now,
		startAt:         time.Now(),
	}
	if opts.Now != nil {
		s.now = opts.Now
		sess.SetClock(opts.Now)
		s.keys.SetClock(opts.Now)
		s.reg.SetClock(opts.Now)
		s.userCheck.SetClock(opts.Now)
		s.emailReq.SetClock(opts.Now)
		s.emailFail.SetClock(opts.Now)
		s.resetReq.SetClock(opts.Now)
		s.resetFail.SetClock(opts.Now)
		s.login.SetClock(opts.Now)
		s.pwFail.SetClock(opts.Now)
		s.status.SetClock(opts.Now)
		s.billingChan.SetClock(opts.Now)
		s.webhookLim.SetClock(opts.Now)
	}
	if db != nil {
		if salt, err := store.IPSalt(db); err == nil {
			s.ipSalt = salt
		} else {
			slog.Warn("console: ip_salt tidak terbaca", "err", err.Error())
		}
		if encKey, err := s.encryptionKey(); err == nil {
			resealLegacyUserSecrets(db, encKey)
		} else if !errors.Is(err, secretbox.ErrInvalidKey) {
			slog.Warn("console: gagal parsing encryption key saat startup", "err", err.Error())
		}
		if opts.BackgroundCtx != nil {
			s.startAutoUpdateScheduler(opts.BackgroundCtx)
		}
	}

	mux := http.NewServeMux()

	// ---- data publik & kesehatan -----------------------------------------
	mux.HandleFunc("GET /api/status", s.handleAPIStatus)
	mux.HandleFunc("GET /healthz", s.handleHealth)

	// ---- API JSON SPA (/api/v1/*) ----------------------------------------
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/session", s.handleAPISessionGet)
	api.HandleFunc("POST /api/v1/register", s.handleAPIRegister)
	api.HandleFunc("POST /api/v1/password-reset/request", s.handleAPIPasswordResetRequest)
	api.HandleFunc("POST /api/v1/password-reset/confirm", s.handleAPIPasswordResetConfirm)
	api.HandleFunc("POST /api/v1/session", s.handleAPISessionPost)
	api.HandleFunc("POST /api/v1/session/accounts", s.handleAPISessionAddAccount)
	api.HandleFunc("POST /api/v1/session/switch", s.handleAPISessionSwitch)
	api.HandleFunc("DELETE /api/v1/session/accounts/{id}", s.handleAPISessionAccountDelete)
	api.HandleFunc("DELETE /api/v1/session", s.handleAPISessionDelete)

	// Katalog & API key
	api.Handle("GET /api/v1/tracks", s.apiPlayerGET(s.handleAPITracks))
	api.Handle("GET /api/v1/covers/{hash}", s.apiPlayerGET(s.handleAPICover))
	api.Handle("GET /api/v1/keys", s.apiUserGET(s.handleAPIKeysList))
	api.Handle("POST /api/v1/keys", s.apiUserMutate(s.handleAPIKeysCreate))
	api.Handle("GET /api/v1/keys/{id}/secret", s.apiUserGET(s.handleAPIKeysSecret))
	api.Handle("POST /api/v1/keys/revoke-all", s.apiOwnerMutate(s.handleAPIKeysRevokeAll))
	api.Handle("POST /api/v1/keys/{id}/revoke", s.apiUserMutate(s.handleAPIKeysRevoke))
	api.Handle("POST /api/v1/keys/{id}/restore", s.apiOwnerMutate(s.handleAPIKeysRestore))
	api.Handle("PATCH /api/v1/keys/{id}", s.apiOwnerMutate(s.handleAPIKeysPatch))
	api.Handle("DELETE /api/v1/keys/{id}", s.apiUserMutate(s.handleAPIKeysDelete))

	// BANKSAL v2 Player Mandiri (Hybrid Global + Vault Pribadi)
	api.Handle("GET /api/v1/library/albums", s.apiPlayerGET(s.handleAPILibraryAlbums))
	api.Handle("GET /api/v1/library/artists", s.apiPlayerGET(s.handleAPILibraryArtists))
	api.Handle("GET /api/v1/library/tracks", s.apiPlayerGET(s.handleAPILibraryTracks))
	api.Handle("GET /api/v1/library/tracks/{id}", s.apiPlayerGET(s.handleAPILibraryTrackGet))
	api.Handle("GET /api/v1/library/tracks/{id}/stream", s.apiPlayerGET(s.handleAPILibraryTrackStream))
	api.Handle("GET /api/v1/library/tracks/{id}/media", s.apiPlayerGET(s.handleAPILibraryTrackMedia))
	api.Handle("GET /api/v1/library/tracks/{id}/lyrics", s.apiPlayerGET(s.handleAPILibraryTrackLyrics))

	// Koleksi personal: Playlist, Favorit, Riwayat, Token Subsonic & API Native
	api.Handle("GET /api/v1/playlists", s.apiPlayerGET(s.handleAPIPlaylistsList))
	api.Handle("POST /api/v1/playlists", s.apiPlayerMutate(s.handleAPIPlaylistsCreate))
	api.Handle("GET /api/v1/playlists/{id}", s.apiPlayerGET(s.handleAPIPlaylistGet))
	api.Handle("PATCH /api/v1/playlists/{id}", s.apiPlayerMutate(s.handleAPIPlaylistPatch))
	api.Handle("DELETE /api/v1/playlists/{id}", s.apiPlayerMutate(s.handleAPIPlaylistDelete))
	api.Handle("POST /api/v1/playlists/{id}/tracks", s.apiPlayerMutate(s.handleAPIPlaylistTrackAdd))
	api.Handle("DELETE /api/v1/playlists/{id}/tracks/{position}", s.apiPlayerMutate(s.handleAPIPlaylistTrackRemove))
	api.Handle("GET /api/v1/favorites", s.apiPlayerGET(s.handleAPIFavoritesList))
	api.Handle("PUT /api/v1/favorites/{trackId}", s.apiPlayerMutate(s.handleAPIFavoritePut))
	api.Handle("DELETE /api/v1/favorites/{trackId}", s.apiPlayerMutate(s.handleAPIFavoriteDelete))
	api.Handle("GET /api/v1/history", s.apiPlayerGET(s.handleAPIHistoryList))
	api.Handle("POST /api/v1/history", s.apiPlayerMutate(s.handleAPIHistoryPost))
	api.Handle("GET /api/v1/me/stats", s.apiPlayerGET(s.handleAPIMeStats))
	api.Handle("GET /api/v1/me/overview", s.apiUserGET(s.handleAPIMeOverview))
	api.Handle("GET /api/v1/me/subsonic-token", s.apiUserGET(s.handleAPISubsonicTokenGet))
	api.Handle("POST /api/v1/me/subsonic-token", s.apiUserMutate(s.handleAPISubsonicTokenCreate))
	api.Handle("DELETE /api/v1/me/subsonic-token", s.apiUserMutate(s.handleAPISubsonicTokenDelete))
	api.Handle("GET /api/v1/me/tokens", s.apiUserGET(s.handleAPITokensList))
	// POST /me/tokens menerima token player HANYA untuk step-up ke scope "account"
	// (scope "admin" dinonaktifkan; validasi ketat berada di handleAPITokensCreate).
	api.Handle("POST /api/v1/me/tokens", s.apiPlayerMutate(s.handleAPITokensCreate))
	api.Handle("DELETE /api/v1/me/tokens/{id}", s.apiUserMutate(s.handleAPITokensRevoke))

	// Vault Pribadi milik user: terbuka untuk sesi konsol dan scope player/account/admin.
	api.Handle("GET /api/v1/me/vault/quota", s.apiAccountGET(s.handleAPIVaultQuota))
	api.Handle("GET /api/v1/me/vault/tracks", s.apiAccountGET(s.handleAPIVaultTracks))
	api.Handle("POST /api/v1/me/vault/uploads", s.apiAccountMutate(s.handleAPIVaultUploadInit))
	api.Handle("PUT /api/v1/me/vault/uploads/{id}", s.apiAccountMutate(s.handleAPIVaultUploadChunk))
	api.Handle("POST /api/v1/me/vault/uploads/{id}/complete", s.apiAccountMutate(s.handleAPIVaultUploadComplete))
	api.Handle("DELETE /api/v1/me/vault/uploads/{id}", s.apiAccountMutate(s.handleAPIVaultUploadCancel))
	api.Handle("POST /api/v1/me/vault/delete", s.apiAccountMutate(s.handleAPIVaultDelete))
	api.Handle("PATCH /api/v1/me/vault/visibility", s.apiAccountMutate(s.handleAPIVaultVisibility))
	api.Handle("PATCH /api/v1/me/vault/tracks/{id}", s.apiAccountMutate(s.handleAPIVaultTrackPatch))

	// Profil akun: terbuka untuk sesi konsol dan scope player/account/admin.
	// Operasi sensitif (ganti sandi, ubah/hapus email terverifikasi, ubah username)
	// memvalidasi kata sandi saat ini / OTP langsung di handler masing-masing.
	api.Handle("GET /api/v1/me/profile", s.apiAccountGET(s.handleAPIMeProfileGet))
	api.Handle("PATCH /api/v1/me/profile", s.apiAccountMutate(s.handleAPIMeProfilePatch))
	api.Handle("GET /api/v1/me/username/check", s.apiAccountGET(s.handleAPIMeUsernameCheck))
	api.Handle("PATCH /api/v1/me/username", s.apiAccountMutate(s.handleAPIMeUsernamePatch))
	api.Handle("POST /api/v1/me/email/request", s.apiAccountMutate(s.handleAPIMeEmailRequest))
	api.Handle("POST /api/v1/me/email/confirm", s.apiAccountMutate(s.handleAPIMeEmailConfirm))
	api.Handle("DELETE /api/v1/me/email/pending", s.apiAccountMutate(s.handleAPIMeEmailPendingDelete))
	api.Handle("POST /api/v1/me/password/code", s.apiAccountMutate(s.handleAPIMePasswordCode))
	api.Handle("POST /api/v1/me/password", s.apiAccountMutate(s.handleAPIMePasswordChange))
	api.Handle("PUT /api/v1/me/avatar", s.apiAccountMutate(s.handleAPIMeAvatarPut))
	api.Handle("DELETE /api/v1/me/avatar", s.apiAccountMutate(s.handleAPIMeAvatarDelete))
	api.HandleFunc("GET /api/v1/users/{id}/avatar", s.handleAPIUserAvatarGet)
	// BYO R2 menyimpan kredensial penyimpanan eksternal sehingga tetap khusus sesi konsol / scope admin.
	api.Handle("GET /api/v1/me/byo-storage", s.apiUserGET(s.handleAPIBYOList))
	api.Handle("PUT /api/v1/me/byo-storage", s.apiUserMutate(s.handleAPIBYOPut))
	api.Handle("DELETE /api/v1/me/byo-storage/{id}", s.apiUserMutate(s.handleAPIBYODelete))
	api.Handle("POST /api/v1/me/byo-storage/{id}/test", s.apiUserMutate(s.handleAPIBYOTest))
	api.Handle("POST /api/v1/me/byo-storage/{id}/sync", s.apiUserMutate(s.handleAPIBYOSync))
	api.Handle("GET /api/v1/me/byo-storage/jobs/{id}", s.apiUserGET(s.handleAPIBYOJobGet))
	api.Handle("POST /api/v1/me/byo-storage/jobs/{id}/cancel", s.apiUserMutate(s.handleAPIBYOJobCancel))

	// Pengguna, pengaturan, statistik, & event (owner-only)
	api.Handle("GET /api/v1/users", s.apiOwnerGET(s.handleAPIUsersList))
	api.Handle("POST /api/v1/users", s.apiOwnerMutate(s.handleAPIUsersCreate))
	api.Handle("PATCH /api/v1/users/{id}", s.apiOwnerMutate(s.handleAPIUsersPatch))
	api.Handle("DELETE /api/v1/users/{id}", s.apiOwnerMutate(s.handleAPIUsersDelete))
	api.Handle("PATCH /api/v1/users/{id}/quota", s.apiOwnerMutate(s.handleAPIUsersQuotaPatch))
	api.Handle("GET /api/v1/settings", s.apiOwnerGET(s.handleAPISettingsGet))
	api.Handle("PUT /api/v1/settings", s.apiOwnerMutate(s.handleAPISettingsPut))
	api.Handle("GET /api/v1/tiers", s.apiOwnerGET(s.handleAPITiersList))
	api.Handle("POST /api/v1/tiers", s.apiOwnerMutate(s.handleAPITiersCreate))
	api.Handle("PUT /api/v1/tiers/{slug}", s.apiOwnerMutate(s.handleAPITiersUpdate))
	api.Handle("DELETE /api/v1/tiers/{slug}", s.apiOwnerMutate(s.handleAPITiersDelete))
	api.Handle("GET /api/v1/stats", s.apiOwnerGET(s.handleAPIStats))
	api.Handle("GET /api/v1/events", s.apiOwnerGET(s.handleAPIEvents))

	// Billing multi-provider (Mayar V2 + QRIS Mandiri dinamis verifikasi manual)
	api.HandleFunc("GET /api/v1/billing/plans", s.handleAPIBillingPlans)
	api.HandleFunc("GET /api/v1/billing/channels", s.handleAPIBillingChannels)
	api.Handle("POST /api/v1/billing/checkout", s.apiAccountMutate(s.handleAPIBillingCheckout))
	api.Handle("GET /api/v1/billing/orders", s.apiAccountGET(s.handleAPIBillingOrdersList))
	api.Handle("GET /api/v1/billing/orders/{id}", s.apiAccountGET(s.handleAPIBillingOrderGet))
	api.Handle("POST /api/v1/billing/orders/{id}/confirm", s.apiAccountMutate(s.handleAPIBillingOrderConfirm))
	api.Handle("POST /api/v1/billing/orders/{id}/cancel", s.apiAccountMutate(s.handleAPIBillingOrderCancel))
	api.Handle("GET /api/v1/billing/subscription", s.apiAccountGET(s.handleAPIBillingSubscriptionGet))
	api.HandleFunc("POST /api/v1/webhooks/mayar", s.handleAPIMayarWebhook)
	api.Handle("GET /api/v1/admin/billing/config", s.apiOwnerGET(s.handleAPIAdminBillingConfigGet))
	api.Handle("PUT /api/v1/admin/billing/config", s.apiOwnerMutate(s.handleAPIAdminBillingConfigPut))
	api.Handle("GET /api/v1/admin/billing/transactions", s.apiOwnerGET(s.handleAPIAdminBillingList))
	api.Handle("POST /api/v1/admin/billing/orders/{id}/approve", s.apiOwnerMutate(s.handleAPIAdminBillingApprove))
	api.Handle("POST /api/v1/admin/billing/orders/{id}/reject", s.apiOwnerMutate(s.handleAPIAdminBillingReject))

	// Server self-update (owner-only) & broadcast announcements
	api.Handle("GET /api/v1/admin/update/status", s.apiOwnerGET(s.handleAPIAdminUpdateStatus))
	api.Handle("PUT /api/v1/admin/update/settings", s.apiOwnerMutate(s.handleAPIAdminUpdateSettingsPut))
	api.Handle("POST /api/v1/admin/update/check", s.apiOwnerMutate(s.handleAPIAdminUpdateCheck))
	api.Handle("POST /api/v1/admin/update/install", s.apiOwnerMutate(s.handleAPIAdminUpdateInstall))
	api.Handle("GET /api/v1/admin/update/job", s.apiOwnerGET(s.handleAPIAdminUpdateJob))

	api.Handle("GET /api/v1/announcements", s.apiAccountGET(s.handleAPIAnnouncementsList))
	api.Handle("GET /api/v1/announcements/stream", s.apiAccountGET(s.handleAPIAnnouncementsStream))
	api.Handle("POST /api/v1/announcements/{id}/read", s.apiAccountMutate(s.handleAPIAnnouncementRead))
	api.Handle("POST /api/v1/announcements/{id}/dismiss", s.apiAccountMutate(s.handleAPIAnnouncementDismiss))
	api.Handle("GET /api/v1/push/vapid-public-key", s.apiAccountGET(s.handleAPIPushVAPIDKey))
	api.Handle("POST /api/v1/push/subscribe", s.apiAccountMutate(s.handleAPIPushSubscribe))
	api.Handle("DELETE /api/v1/push/subscribe", s.apiAccountMutate(s.handleAPIPushUnsubscribe))

	api.Handle("GET /api/v1/admin/announcements", s.apiOwnerGET(s.handleAPIAdminAnnouncementsList))
	api.Handle("POST /api/v1/admin/announcements", s.apiOwnerMutate(s.handleAPIAdminAnnouncementsCreate))
	api.Handle("PUT /api/v1/admin/announcements/{id}", s.apiOwnerMutate(s.handleAPIAdminAnnouncementsUpdate))
	api.Handle("POST /api/v1/admin/announcements/{id}/publish", s.apiOwnerMutate(s.handleAPIAdminAnnouncementsPublish))
	api.Handle("DELETE /api/v1/admin/announcements/{id}", s.apiOwnerMutate(s.handleAPIAdminAnnouncementsDelete))
	api.Handle("POST /api/v1/admin/announcements/test-push", s.apiOwnerMutate(s.handleAPIAdminAnnouncementsTestPush))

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

	// ---- OpenSubsonic API (/rest/*) --------------------------------------
	mux.Handle("/rest/", subsonic.New(db, cfg, subsonic.Options{
		ResolveStore: s.resolveTrackStore,
		Limits:       s.lim,
		Version:      Version,
		Now:          s.now,
	}))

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
		slog.Warn("console: settings tidak terbaca, fail-closed untuk registrasi & unduhan free", "err", err.Error())
		fallback := store.DefaultSettings
		fallback.AllowRegistration = 0
		fallback.DownloadFree = 0
		return fallback
	}
	return st
}

// registrationOpen melaporkan apakah pendaftaran akun publik benar-benar aktif.
// Gagal membaca DB selalu dianggap tertutup (fail-closed).
func (s *server) registrationOpen() bool {
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		slog.Warn("console: gagal memeriksa status pendaftaran, menolak secara default", "err", err.Error())
		return false
	}
	return st.AllowRegistration != 0
}
