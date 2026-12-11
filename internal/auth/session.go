// Package auth memuat hash kata sandi (argon2id), sesi operator, CSRF, dan
// rate limit untuk konsol.
//
// Sesi disimpan di memori proses (docs/ARCHITECTURE.md §9): satu operator,
// restart = semua sesi keluar. Itu keputusan produk yang diterima, bukan
// kekurangan: tidak ada tabel sesi dan tidak ada state yang perlu di-backup.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// CookieName adalah nama cookie sesi BANKSAL.
	CookieName = "banksal_session"
	// LegacyCookieName dipertahankan sementara agar sesi aktif sebelum upgrade
	// tetap terbaca dan dibersihkan saat logout.
	LegacyCookieName = "bd_session"
	// SessionTTL adalah umur sesi: 12 jam, tidak diperpanjang otomatis.
	SessionTTL = 12 * time.Hour
	// SessionMaxAge adalah Max-Age cookie dalam detik (12 jam).
	SessionMaxAge = int(SessionTTL / time.Second)
	// MaxFormBytes membatasi badan form semua POST (§15.7).
	MaxFormBytes int64 = 64 << 10
	// tokenBytes adalah panjang token sesi dan token CSRF.
	tokenBytes = 32
	// sweepEvery membatasi frekuensi pembersihan entri kedaluwarsa.
	sweepEvery = time.Minute
)

// Alasan penolakan, dipakai hook Denied untuk memilih copy halaman.
const (
	ReasonNoSession = "sesi"
	ReasonCSRF      = "csrf"
	ReasonOrigin    = "origin"
	ReasonTooLarge  = "terlalu-besar"
	// ReasonForbidden: sesi sah tetapi perannya tidak cukup (member memanggil
	// endpoint owner).
	ReasonForbidden = "peran"
)

// Identity adalah pemilik sesi: akun yang lolos verifikasi di tabel users
// (docs/ARCHITECTURE.md §6). Manager tidak tahu isi tabel users maupun aturan
// peran; ia hanya menyimpan dan mengembalikan identitas apa adanya.
type Identity struct {
	// UserID adalah id baris users. 0 berarti sesi tanpa akun (sesi lama).
	UserID int64
	// Username adalah username yang dipakai saat login.
	Username string
	// Role adalah "owner" atau "member"; kewenangannya ditegakkan pemanggil.
	Role string
}

// Session adalah sesi operator yang sedang aktif.
type Session struct {
	Token   string
	CSRF    string
	Expires time.Time
	// Identity adalah akun pemilik sesi. Sesi tanpa akun (UserID 0) hanya
	// mungkin dibuat lewat NewSession, bukan lewat login.
	Identity Identity
}

// IsOwner melaporkan apakah sesi milik akun berperan owner.
func (s Session) IsOwner() bool { return s.Identity.Role == RoleOwner }

// RoleOwner dan RoleMember adalah nilai role yang dikenal konsol. Duplikat
// sadar dari internal/store: paket auth tidak boleh bergantung pada store.
const (
	RoleOwner  = "owner"
	RoleMember = "member"
)

type entry struct {
	expires time.Time
	csrf    string
	who     Identity
}

// DeniedFunc merender halaman 403 "Akses ditolak". Dipasang konsol supaya
// paket auth tidak perlu tahu template; default-nya teks polos.
type DeniedFunc func(w http.ResponseWriter, r *http.Request, reason string)

// Manager menyimpan sesi operator di memori: token → {expires, csrf}.
type Manager struct {
	mu        sync.RWMutex
	sessions  map[string]entry
	ttl       time.Duration
	secure    bool
	now       func() time.Time
	lastSweep time.Time
	denied    DeniedFunc
	loginPath string
}

// NewManager merakit Manager. secure mengikuti BANKSAL_INSECURE: cookie hanya
// memakai flag Secure bila koneksi diharapkan https.
func NewManager(secure bool) *Manager {
	m := &Manager{
		sessions:  make(map[string]entry),
		ttl:       SessionTTL,
		secure:    secure,
		now:       time.Now,
		loginPath: "/masuk",
	}
	m.lastSweep = m.now()
	return m
}

// SetClock mengganti sumber waktu. Hanya dipakai test (jeda login, sesi
// kedaluwarsa) dan harus dipanggil sebelum Manager dipakai.
func (m *Manager) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.now = fn
	m.lastSweep = fn()
	m.mu.Unlock()
}

// SetTTL mengganti umur sesi. Hanya dipakai test.
func (m *Manager) SetTTL(d time.Duration) {
	if d <= 0 {
		return
	}
	m.mu.Lock()
	m.ttl = d
	m.mu.Unlock()
}

// SetLoginPath mengganti tujuan redirect saat GET tanpa sesi.
func (m *Manager) SetLoginPath(p string) {
	if p == "" {
		return
	}
	m.mu.Lock()
	m.loginPath = p
	m.mu.Unlock()
}

// SetDenied memasang perender halaman 403. Tanpa hook ini penolakan dijawab
// teks polos "Akses ditolak".
func (m *Manager) SetDenied(fn DeniedFunc) {
	m.mu.Lock()
	m.denied = fn
	m.mu.Unlock()
}

// NewSession membuat sesi tanpa identitas akun. Dipakai test dan jalur lama;
// login konsol memakai NewSessionFor supaya sesi membawa user_id + role.
func (m *Manager) NewSession(w http.ResponseWriter, r *http.Request) Session {
	return m.NewSessionFor(w, r, Identity{})
}

// NewSessionFor membuat token 32 byte acak + token CSRF 32 byte acak,
// menyimpannya di memori bersama identitas akun, dan mengirim cookie bd_session.
func (m *Manager) NewSessionFor(w http.ResponseWriter, r *http.Request, who Identity) Session {
	token := randomToken()
	csrf := randomToken()

	m.mu.Lock()
	now := m.now()
	m.sweepLocked(now)
	expires := now.Add(m.ttl)
	m.sessions[token] = entry{expires: expires, csrf: csrf, who: who}
	secure := m.secure
	m.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   SessionMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
	return Session{Token: token, CSRF: csrf, Expires: expires, Identity: who}
}

// Get mengembalikan sesi yang dirujuk cookie request ini, bila masih berlaku.
func (m *Manager) Get(r *http.Request) (Session, bool) {
	if r == nil {
		return Session{}, false
	}
	val := ""
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		val = c.Value
	} else if c, err := r.Cookie(LegacyCookieName); err == nil && c.Value != "" {
		val = c.Value
	}
	if val == "" {
		return Session{}, false
	}

	m.mu.RLock()
	e, ok := m.sessions[val]
	now := m.now()
	m.mu.RUnlock()
	if !ok {
		return Session{}, false
	}
	if !now.Before(e.expires) {
		// Entri kedaluwarsa: buang supaya map tidak tumbuh selamanya.
		m.mu.Lock()
		if cur, still := m.sessions[val]; still && !now.Before(cur.expires) {
			delete(m.sessions, val)
		}
		m.mu.Unlock()
		return Session{}, false
	}
	return Session{Token: val, CSRF: e.csrf, Expires: e.expires, Identity: e.who}, true
}

// DestroyUser menghapus semua sesi milik satu akun dan mengembalikan jumlahnya.
// Dipakai saat akun dinonaktifkan atau sandinya direset: sesi yang sudah ada
// tidak boleh bertahan melewati perubahan kredensial (§6.3).
func (m *Manager) DestroyUser(userID int64) int {
	if userID <= 0 {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for tok, e := range m.sessions {
		if e.who.UserID == userID {
			delete(m.sessions, tok)
			n++
		}
	}
	return n
}

// Destroy menghapus sesi request ini dari memori dan mengirim cookie yang sudah
// kedaluwarsa. ResponseWriter diperlukan karena cookie hidup di respons, bukan
// di request.
func (m *Manager) Destroy(w http.ResponseWriter, r *http.Request) {
	if r != nil {
		for _, name := range []string{CookieName, LegacyCookieName} {
			if c, err := r.Cookie(name); err == nil && c.Value != "" {
				m.mu.Lock()
				delete(m.sessions, c.Value)
				m.mu.Unlock()
			}
		}
	}
	if w == nil {
		return
	}
	m.mu.RLock()
	secure := m.secure
	m.mu.RUnlock()
	for _, name := range []string{CookieName, LegacyCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   secure,
			SameSite: http.SameSiteStrictMode,
		})
	}
}

// CSRFToken mengembalikan token CSRF milik sesi.
func (m *Manager) CSRFToken(s Session) string { return s.CSRF }

// Count melaporkan jumlah sesi aktif (dipakai test dan log).
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := m.now()
	n := 0
	for _, e := range m.sessions {
		if now.Before(e.expires) {
			n++
		}
	}
	return n
}

// sweepLocked membuang entri kedaluwarsa paling sering sekali per menit.
// Pemanggil wajib memegang lock tulis.
func (m *Manager) sweepLocked(now time.Time) {
	if now.Sub(m.lastSweep) < sweepEvery && now.After(m.lastSweep) {
		return
	}
	for tok, e := range m.sessions {
		if !now.Before(e.expires) {
			delete(m.sessions, tok)
		}
	}
	m.lastSweep = now
}

// ---- konteks request -----------------------------------------------------

type sessionCtxKey struct{}

// WithSession menitipkan sesi ke context request (dipakai RequireSession).
func WithSession(r *http.Request, s Session) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), sessionCtxKey{}, s))
}

// FromContext membaca sesi yang sudah divalidasi middleware. Handler admin
// memakai ini supaya tidak mem-parse cookie dua kali.
func FromContext(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(sessionCtxKey{}).(Session)
	return s, ok
}

// ---- middleware ----------------------------------------------------------

// RequireSession menolak request tanpa sesi: GET/HEAD diarahkan ke /masuk,
// metode lain (POST) dijawab 403 halaman "Akses ditolak".
func (m *Manager) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := m.Get(r)
		if !ok {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, m.LoginPath(), http.StatusSeeOther)
				return
			}
			m.Deny(w, r, ReasonNoSession)
			return
		}
		next.ServeHTTP(w, WithSession(r, s))
	})
}

// RequireCSRF melindungi POST admin: token form wajib sama dengan token sesi
// (perbandingan constant time), Origin (bila ada) harus sehost dengan Host, dan
// Sec-Fetch-Site (bila ada) harus same-origin atau none. Badan form dibatasi
// 64 KiB.
func (m *Manager) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodPut &&
			r.Method != http.MethodPatch && r.Method != http.MethodDelete {
			next.ServeHTTP(w, r)
			return
		}
		s, ok := FromContext(r.Context())
		if !ok {
			s, ok = m.Get(r)
		}
		if !ok {
			m.Deny(w, r, ReasonNoSession)
			return
		}
		if !SameOrigin(r) {
			m.Deny(w, r, ReasonOrigin)
			return
		}
		if !m.ParseForm(w, r) {
			return
		}
		got := r.PostForm.Get("csrf")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.CSRF)) != 1 {
			m.Deny(w, r, ReasonCSRF)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ParseForm membatasi badan form 64 KiB lalu mem-parse-nya. False berarti
// respons sudah ditulis (413/400) dan pemanggil harus berhenti.
func (m *Manager) ParseForm(w http.ResponseWriter, r *http.Request) bool {
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, MaxFormBytes)
	}
	if err := r.ParseForm(); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Formulir terlalu besar.", http.StatusRequestEntityTooLarge)
			return false
		}
		http.Error(w, "Formulir tidak bisa dibaca.", http.StatusBadRequest)
		return false
	}
	return true
}

// Deny menjawab penolakan lewat hook konsol (halaman "Akses ditolak") atau teks
// polos bila hook belum dipasang.
func (m *Manager) Deny(w http.ResponseWriter, r *http.Request, reason string) {
	m.mu.RLock()
	fn := m.denied
	m.mu.RUnlock()
	if fn != nil {
		fn(w, r, reason)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Akses ditolak", http.StatusForbidden)
}

// LoginPath adalah tujuan redirect untuk GET tanpa sesi.
func (m *Manager) LoginPath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loginPath
}

// SameOrigin memeriksa header anti-CSRF bawaan browser: Origin harus sehost
// dengan Host, dan Sec-Fetch-Site harus same-origin atau none. Header yang
// tidak dikirim (klien non-browser, curl) tidak memblokir request — token CSRF
// tetap yang menjadi pengaman utama.
func SameOrigin(r *http.Request) bool {
	if r == nil {
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			return false
		}
		if !strings.EqualFold(u.Host, r.Host) {
			slog.Debug("auth: origin ditolak", "origin", origin, "host", r.Host)
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

// randomToken membuat token 32 byte acak dalam base64url tanpa padding.
func randomToken() string {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		// crypto/rand gagal = sistem rusak; lebih baik berhenti daripada
		// menerbitkan token yang bisa ditebak.
		panic(fmt.Sprintf("auth: baca byte acak: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
