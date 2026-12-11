// Package console berisi mux listener konsol (BANKSAL_PORTAL_ADDR): halaman SSR,
// aset embed, login per akun, panel member (/saya), CRUD admin, dan /api/status.
// Portal publik (buat/cek/cabut key tanpa login) dihapus di Fase 3.
package console

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/upstream"
	"github.com/efzynx/banksal/web"
)

// Version adalah versi build yang dilaporkan /healthz, pill header, dan
// manifest addon. Nilai default "dev" untuk build lokal tanpa ldflags; build
// rilis meng-override lewat
// -ldflags "-X github.com/efzynx/banksal/internal/console.Version=$(git describe --tags --always)".
// Satu-satunya sumber versi aplikasi (audit §4.3).
var Version = "dev"

// pingTimeout membatasi lama db.Ping di /healthz dan saat render.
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

// server memegang template, aset, sesi, dan dependensi data konsol.
type server struct {
	db   *sql.DB
	cfg  *config.Config
	lim  *limits.Limits
	blob storage.Store
	up   *upstream.Client
	jobs *indexJobManager
	// trusted adalah TRUSTED_PROXIES yang sudah diparse; definisi IP klien
	// dipakai bersama listener addon lewat internal/httpx (audit §3.3/§3.6).
	trusted []*net.IPNet
	// ipSalt dibaca sekali saat konstruksi; salt konstan selama proses hidup,
	// jadi tidak ada SELECT per request (audit §5.3).
	ipSalt string
	sess   *auth.Manager
	keys   *auth.WindowLimiter
	login  *auth.LoginLimiter
	status *auth.WindowLimiter
	// dummyPHC adalah hash argon2id tiruan untuk menyamakan waktu respons saat
	// username tidak dikenal (dibuat sekali saat boot).
	dummyPHC string
	pages    map[string]*template.Template
	partials *template.Template
	assets   map[string]*staticAsset
	now      func() time.Time
	// startAt dipakai footer untuk menampilkan umur proses ("3j 12m").
	startAt time.Time
}

// Options adalah dependensi opsional konsol.
type Options struct {
	// Limits adalah objek limits bersama listener addon (boleh nil). Bila nil,
	// pemakaian budget dibaca dari DB saja.
	Limits *limits.Limits
	// Storage adalah tempat byte audio (R2). Kosong/disk berarti penjelajah
	// bucket tidak tersedia; konsol tetap jalan normal.
	Storage storage.Store
	// Upstream adalah klien katalog upstream (opsional; dibuat otomatis dari
	// cfg pada mode upstream bila nil).
	Upstream *upstream.Client
	// Now mengganti sumber waktu seluruh komponen konsol (sesi, rate limit,
	// render). Hanya dipakai test; nil berarti time.Now.
	Now func() time.Time
}

// New merakit http.Handler konsol lengkap dengan sesi 12 jam, CSRF, rate limit,
// CRUD admin, form portal, dan /api/status.
//
// lim boleh nil (mis. test murni handler): pemakaian budget lalu dibaca dari DB
// saja. Satu objek limits dipakai bersama listener addon supaya angka di layar
// dan angka penegakan limit berasal dari sumber yang sama.
func New(db *sql.DB, cfg *config.Config, lim *limits.Limits) http.Handler {
	return NewWithOptions(db, cfg, Options{Limits: lim})
}

// NewWithOptions sama seperti New dengan dependensi opsional (jam test,
// objek limits).
func NewWithOptions(db *sql.DB, cfg *config.Config, opts Options) http.Handler {
	if cfg == nil {
		cfg = &config.Config{}
	}
	sub, err := fs.Sub(web.FS, web.Static)
	if err != nil {
		panic(fmt.Sprintf("console: sub static: %v", err))
	}

	// Kata sandi operator tidak lagi dipegang konsol: verifikasi login memakai
	// tabel users (docs/ARCHITECTURE.md §6). Bootstrap owner dari
	// BANKSAL_ADMIN_PASSWORD terjadi saat boot di cmd/banksal.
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
		trusted:  cfg.TrustedNets,
		sess:     sess,
		keys:     auth.NewWindowLimiter(),
		login:    auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout),
		status:   auth.NewWindowLimiter(),
		dummyPHC: dummyPHC,
		pages:    loadPages(),
		partials: loadPartials(),
		assets:   loadStaticAssets(sub, time.Now()),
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
	// Salt HMAC IP konstan; satu SELECT saat boot, bukan per request (§5.3).
	if db != nil {
		if salt, err := store.IPSalt(db); err == nil {
			s.ipSalt = salt
		} else {
			slog.Warn("console: ip_salt tidak terbaca", "err", err.Error())
		}
	}
	// Halaman 403 memakai komponen "Akses ditolak" milik desain, bukan teks
	// polos, supaya penolakan tetap terbaca sebagai bagian konsol.
	sess.SetDenied(func(w http.ResponseWriter, r *http.Request, reason string) {
		s.denied(w, r, reason)
	})

	mux := http.NewServeMux()

	// ---- publik ----------------------------------------------------------
	// Portal publik (POST /, /buat, /cek, /hapus) DIHAPUS di Fase 3: bank ini
	// privat, jadi tidak ada jalan membuat atau mengecek key tanpa login
	// (BANKSAL-agent-prompt.md §6.2). "/" kini halaman login; path lama tidak
	// punya route, jadi jatuh ke handleNotFound dan dijawab 404.
	mux.HandleFunc("GET /{$}", s.handleLogin)

	// ---- sesi ------------------------------------------------------------
	mux.HandleFunc("GET /masuk", s.handleLogin)
	mux.Handle("POST /masuk", s.publicPOST(s.handleLoginPost))
	mux.Handle("POST /keluar", s.userPOST(s.handleLogout))

	// ---- member ----------------------------------------------------------
	mux.Handle("GET /saya", s.userOnly(s.handleSaya))
	mux.Handle("GET /saya/key", s.userOnly(s.handleSayaKeys))
	mux.Handle("POST /saya/key", s.userPOST(s.handleSayaCreate))
	mux.Handle("POST /saya/key/cabut", s.userPOST(s.handleSayaRevoke))

	// ---- admin -----------------------------------------------------------
	mux.Handle("GET /admin", s.ownerOnly(s.handleRingkasan))
	mux.Handle("GET /admin/key", s.ownerOnly(s.handleKeys))
	mux.Handle("GET /admin/key/{id}", s.ownerOnly(s.handleKeyEdit))
	mux.Handle("GET /admin/pengaturan", s.ownerOnly(s.handleSettings))
	mux.Handle("GET /admin/storage", s.ownerOnly(s.handleStorage))

	mux.Handle("POST /admin/buat", s.ownerPOST(s.handleAdminCreate))
	mux.Handle("POST /admin/storage/indeks", s.ownerPOST(s.handleStorageIndex))
	mux.Handle("POST /admin/ubah", s.ownerPOST(s.handleAdminUpdate))
	mux.Handle("POST /admin/pengaturan", s.ownerPOST(s.handleSettingsPost))
	mux.Handle("POST /admin/cabut", s.ownerPOST(s.handleRevokeID))
	mux.Handle("POST /admin/pulihkan", s.ownerPOST(s.handleRestoreID))
	mux.Handle("POST /admin/hapus", s.ownerPOST(s.handleDeleteID))
	mux.Handle("POST /admin/cabut-semua", s.ownerPOST(s.handleRevokeAll))

	// Jalur yang dipakai markup Fase 4 (dialog Tambah/Edit/Hapus): form-nya
	// menunjuk ke path berbasis id, bukan ke /admin/ubah. Keduanya menuju
	// handler yang sama supaya dokumen §6.1 dan UI tetap benar.
	mux.Handle("POST /admin/key", s.ownerPOST(s.handleAdminCreate))
	mux.Handle("POST /admin/key/{id}", s.ownerPOST(s.handleAdminUpdate))
	mux.Handle("POST /admin/key/{id}/hapus", s.ownerPOST(s.handleDeleteID))

	// ---- admin: akun -----------------------------------------------------
	mux.Handle("GET /admin/pengguna", s.ownerOnly(s.handleUsers))
	mux.Handle("POST /admin/pengguna/buat", s.ownerPOST(s.handleUserCreate))
	mux.Handle("POST /admin/pengguna/ubah", s.ownerPOST(s.handleUserUpdate))

	// ---- data ------------------------------------------------------------
	mux.HandleFunc("GET /api/status", s.handleAPIStatus)

	// API JSON untuk frontend SPA (host terpisah). Cookie sesi sama dengan
	// konsol SSR; semua mutasi memakai header X-CSRF-Token.
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/session", s.handleAPISessionGet)
	api.HandleFunc("POST /api/v1/session", s.handleAPISessionPost)
	api.HandleFunc("DELETE /api/v1/session", s.handleAPISessionDelete)

	// Fase 2: katalog & key.
	api.Handle("GET /api/v1/tracks", s.apiUserGET(s.handleAPITracks))
	api.Handle("GET /api/v1/keys", s.apiUserGET(s.handleAPIKeysList))
	api.Handle("POST /api/v1/keys", s.apiUserMutate(s.handleAPIKeysCreate))
	api.Handle("POST /api/v1/keys/revoke-all", s.apiOwnerMutate(s.handleAPIKeysRevokeAll))
	api.Handle("POST /api/v1/keys/{id}/revoke", s.apiUserMutate(s.handleAPIKeysRevoke))
	api.Handle("POST /api/v1/keys/{id}/restore", s.apiOwnerMutate(s.handleAPIKeysRestore))
	api.Handle("PATCH /api/v1/keys/{id}", s.apiOwnerMutate(s.handleAPIKeysPatch))
	api.Handle("DELETE /api/v1/keys/{id}", s.apiOwnerMutate(s.handleAPIKeysDelete))

	// Fase 3: pengguna, pengaturan, statistik, & event (owner-only).
	api.Handle("GET /api/v1/users", s.apiOwnerGET(s.handleAPIUsersList))
	api.Handle("POST /api/v1/users", s.apiOwnerMutate(s.handleAPIUsersCreate))
	api.Handle("PATCH /api/v1/users/{id}", s.apiOwnerMutate(s.handleAPIUsersPatch))
	api.Handle("GET /api/v1/settings", s.apiOwnerGET(s.handleAPISettingsGet))
	api.Handle("PUT /api/v1/settings", s.apiOwnerMutate(s.handleAPISettingsPut))
	api.Handle("GET /api/v1/stats", s.apiOwnerGET(s.handleAPIStats))
	api.Handle("GET /api/v1/events", s.apiOwnerGET(s.handleAPIEvents))

	// Fase 4: penjelajah storage & job indeks asinkron (owner-only).
	api.Handle("GET /api/v1/storage", s.apiOwnerGET(s.handleAPIStorageList))
	api.Handle("POST /api/v1/storage/index", s.apiOwnerMutate(s.handleAPIStorageIndexStart))
	api.Handle("GET /api/v1/storage/jobs/{id}", s.apiOwnerGET(s.handleAPIStorageJobGet))

	api.HandleFunc("/{path...}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
	})
	mux.Handle("/api/v1/", s.apiCORS(api))
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.Handle("GET /static/", s.handleStatic())
	mux.Handle("GET /partials/dialog/{name}", s.ownerOnly(s.handleDialog))

	// ---- fallback --------------------------------------------------------
	// Pola tanpa method ini menangkap setiap path/method yang tidak punya
	// route di atas, lalu menjawab 404 (bukan 405 dari ServeMux). Pola
	// ber-method di atas selalu lebih spesifik, jadi tidak ada route tertutup.
	mux.HandleFunc("/{path...}", s.handleNotFound)

	return securityHeaders(mux)
}

// userOnly mewajibkan sesi akun (owner maupun member).
func (s *server) userOnly(h http.HandlerFunc) http.Handler {
	return s.sess.RequireSession(h)
}

// userPOST mewajibkan sesi akun lalu token CSRF + Origin/Sec-Fetch-Site.
func (s *server) userPOST(h http.HandlerFunc) http.Handler {
	return s.sess.RequireSession(s.sess.RequireCSRF(h))
}

// ownerOnly mewajibkan sesi akun berperan owner. Penolakan terjadi di server,
// bukan hanya disembunyikan di UI: member yang memanggil endpoint owner
// mendapat halaman 403 "Akses ditolak" (§6.3).
func (s *server) ownerOnly(h http.HandlerFunc) http.Handler {
	return s.sess.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _ := auth.FromContext(r.Context())
		if !sess.IsOwner() {
			slogWarn(r, errNotOwner)
			s.denied(w, r, auth.ReasonForbidden)
			return
		}
		h(w, r)
	}))
}

// ownerPOST adalah ownerOnly + token CSRF.
func (s *server) ownerPOST(h http.HandlerFunc) http.Handler {
	return s.ownerOnly(func(w http.ResponseWriter, r *http.Request) {
		s.sess.RequireCSRF(h).ServeHTTP(w, r)
	})
}

// errNotOwner dicatat saat member mencoba endpoint owner.
var errNotOwner = errors.New("console: butuh peran owner")

// publicPOST menjaga form publik (tanpa sesi): Origin/Sec-Fetch-Site diperiksa
// bila header-nya dikirim, Host harus cocok dengan BANKSAL_PUBLIC_BASE_URL bila
// variabel itu diisi (menutup DNS rebinding), dan field csrf wajib sama dengan
// cookie bd_csrf (double-submit, dibaca constant time). Badan form dibatasi
// 64 KiB. Rate limit per IP (§7.5) tetap menjadi pembatas kedua.
func (s *server) publicPOST(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !auth.SameOrigin(r) {
			s.denied(w, r, auth.ReasonOrigin)
			return
		}
		if !auth.HostMatchesBaseURL(r, s.cfg.PublicBaseURL) {
			s.denied(w, r, auth.ReasonOrigin)
			return
		}
		if !s.sess.ParseForm(w, r) {
			return
		}
		if !auth.CheckAnonymousCSRF(r) {
			s.denied(w, r, auth.ReasonCSRF)
			return
		}
		h(w, r)
	})
}

// ---- health -------------------------------------------------------------

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, healthFail{OK: false, DB: "error"})
		return
	}
	writeJSON(w, http.StatusOK, health{OK: true, Version: Version, DB: "ok", Day: config.WIBDay(s.now())})
}

// handleStatic menyajikan aset embed dengan cache header: font immutable,
// sisanya sejam (nama file tidak ber-hash). Implementasi di static.go.

// ---- render helpers -----------------------------------------------------

// render menjalankan layout halaman ke buffer lebih dulu supaya error template
// tidak menghasilkan 200 dengan badan setengah jadi.
func (s *server) render(w http.ResponseWriter, r *http.Request, name string, p *Page) {
	t, ok := s.pages[name]
	if !ok {
		s.fail(w, r, fmt.Errorf("console: halaman %q tidak dikenal", name))
		return
	}
	s.prepare(w, r, p)

	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", p); err != nil {
		s.fail(w, r, fmt.Errorf("console: render %s: %w", name, err))
		return
	}
	status := p.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Warn("console: tulis respons", "path", r.URL.Path, "err", err)
	}
}

// renderPartial menulis satu blok template (respons HTMX) tanpa layout. r
// diperlukan supaya token CSRF di dialog ikut terisi.
func (s *server) renderPartial(w http.ResponseWriter, r *http.Request, name string, p *Page) {
	s.prepare(w, r, p)

	var buf bytes.Buffer
	if err := s.partials.ExecuteTemplate(&buf, name, p); err != nil {
		slog.Error("console: render partial", "name", name, "err", err)
		http.Error(w, "Gagal merender komponen.", http.StatusInternalServerError)
		return
	}
	// HX-Trigger memberi tahu klien untuk membuka dialog (lihat app.js).
	if strings.HasPrefix(name, "dialog_") {
		w.Header().Set("HX-Trigger", "bd:dialog")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	status := p.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Warn("console: tulis partial", "path", r.URL.Path, "err", err)
	}
}

// prepare mengisi field bersama: versi, hasil ping DB, dan token CSRF.
//
// Halaman yang form-nya adalah form publik (portal dan /masuk) selalu memakai
// token anonim double-submit, karena POST-nya divalidasi terhadap cookie
// bd_csrf — termasuk bila operator sedang login, supaya portal tetap bisa
// dipakai dari browser yang sama. Halaman admin memakai token sesi.
//
// w dan r boleh nil (render tanpa request, mis. uji template).
func (s *server) prepare(w http.ResponseWriter, r *http.Request, p *Page) {
	if p == nil {
		return
	}
	p.Version = Version
	p.Healthy = s.ping(r)
	p.Uptime = uptimeText(s.now().Sub(s.startAt))
	if r == nil {
		return
	}
	if p.Login != nil {
		p.CSRF = s.sess.AnonymousCSRF(w, r)
		return
	}
	if sess, ok := auth.FromContext(r.Context()); ok {
		p.CSRF = sess.CSRF
		s.fillUser(r, p, sess)
		return
	}
	if sess, ok := s.sess.Get(r); ok {
		p.CSRF = sess.CSRF
		s.fillUser(r, p, sess)
		return
	}
	// Halaman tanpa sesi dan tanpa form publik (mis. 403): token anonim tetap
	// aman dirender, tidak ada yang memakainya untuk POST.
	p.CSRF = s.sess.AnonymousCSRF(w, r)
}

// fillUser mengisi identitas pemilik sesi ke Page supaya header dan subnav
// tahu siapa yang masuk dan apakah ia owner. Dibaca dari DB agar nama tampilan
// selalu segar (akun bisa diganti nama di panel).
func (s *server) fillUser(r *http.Request, p *Page, sess auth.Session) {
	if p == nil || sess.Identity.UserID <= 0 {
		return
	}
	u, err := store.UserByID(s.db, sess.Identity.UserID)
	if err != nil {
		// Akun hilang di tengah sesi: tampilkan yang ada di sesi saja.
		p.User = &UserVM{ID: sess.Identity.UserID, Username: sess.Identity.Username, Display: sess.Identity.Username, Role: sess.Identity.Role}
		p.Owner = sess.IsOwner()
		return
	}
	row := userRow(u)
	p.User = &row
	p.Owner = u.IsOwner()
}

// ping memeriksa DB dengan timeout pendek; hasilnya hanya dipakai untuk titik
// status di header (bukan metrik uptime).
func (s *server) ping(r *http.Request) bool {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return s.db.PingContext(ctx) == nil
}

// fail mencatat error dan menjawab 500 dengan teks polos.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("console: permintaan gagal", "path", r.URL.Path, "err", err)
	http.Error(w, "Kesalahan internal. Lihat log server.", http.StatusInternalServerError)
}

// securityHeaders memasang header pertahanan dasar. style-src butuh
// 'unsafe-inline' karena tinggi bar grafik dikirim sebagai custom property.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; font-src 'self'; connect-src 'self'; "+
				"form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// errorBody adalah badan JSON standar untuk kegagalan path/permintaan.
type errorBody struct {
	Error string `json:"error"`
}

// writeJSON menulis body JSON tanpa cache.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// settings membaca enam angka runtime; gagal baca = nilai default produk.
func (s *server) settings() store.Settings {
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		slog.Warn("console: settings tidak terbaca", "err", err.Error())
		return store.DefaultSettings
	}
	return st
}
