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
	// MaxSessionAccounts membatasi jumlah akun tersimpan dalam satu sesi browser.
	MaxSessionAccounts = 5
	// tokenBytes adalah panjang token sesi dan token CSRF.
	tokenBytes = 32
	// sweepEvery membatasi frekuensi pembersihan entri kedaluwarsa.
	sweepEvery = time.Minute
)

var (
	// ErrSessionNotFound: sesi browser tidak ditemukan atau sudah kedaluwarsa.
	ErrSessionNotFound = errors.New("auth: sesi tidak ditemukan")
	// ErrSessionAccountLimit: jumlah akun dalam sesi browser sudah mencapai batas.
	ErrSessionAccountLimit = errors.New("auth: batas akun per sesi tercapai")
	// ErrSessionAccountNotFound: akun tidak ada atau sudah kedaluwarsa pada sesi ini.
	ErrSessionAccountNotFound = errors.New("auth: akun tidak ditemukan pada sesi")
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

// AccountSlot adalah satu akun yang terautentikasi dalam sesi browser.
type AccountSlot struct {
	Who     Identity
	Expires time.Time
}

// Session adalah sesi operator yang sedang aktif.
type Session struct {
	Token   string
	CSRF    string
	Expires time.Time
	// Identity adalah akun pemilik sesi aktif. Sesi tanpa akun (UserID 0) hanya
	// mungkin dibuat lewat NewSession, bukan lewat login.
	Identity Identity
	// Accounts memuat seluruh slot akun yang masih berlaku pada sesi browser ini.
	Accounts []AccountSlot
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
	accounts []AccountSlot
	active   int
	csrf     string
}

// pruneExpiredSlots membuang slot akun yang sudah kedaluwarsa tanpa menghapus
// slot pasif lain yang masih berlaku. Jika slot aktif kedaluwarsa sementara
// slot pasif lain masih berlaku, e.active diset ke -1 (terkunci) agar Get()
// menolak akses tanpa eskalasi diam-diam ke akun lain.
func pruneExpiredSlots(e *entry, now time.Time) bool {
	if len(e.accounts) == 0 {
		return false
	}
	activeIdx := e.active
	kept := make([]AccountSlot, 0, len(e.accounts))
	newActive := -1
	for i, s := range e.accounts {
		if !now.Before(s.Expires) {
			continue
		}
		if i == activeIdx {
			newActive = len(kept)
		}
		kept = append(kept, s)
	}
	e.accounts = kept
	e.active = newActive
	return len(kept) > 0
}

func (e entry) toSession(token string) Session {
	activeSlot := e.accounts[e.active]
	copied := make([]AccountSlot, len(e.accounts))
	copy(copied, e.accounts)
	return Session{
		Token:    token,
		CSRF:     e.csrf,
		Expires:  activeSlot.Expires,
		Identity: activeSlot.Who,
		Accounts: copied,
	}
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
// menyimpannya di memori bersama identitas akun, dan mengirim cookie banksal_session.
func (m *Manager) NewSessionFor(w http.ResponseWriter, r *http.Request, who Identity) Session {
	token := randomToken()
	csrf := randomToken()

	m.mu.Lock()
	now := m.now()
	m.sweepLocked(now)
	expires := now.Add(m.ttl)
	rec := entry{
		accounts: []AccountSlot{{Who: who, Expires: expires}},
		active:   0,
		csrf:     csrf,
	}
	m.sessions[token] = rec
	secure := m.secure
	m.mu.Unlock()

	m.setCookie(w, token, secure)
	return rec.toSession(token)
}

func (m *Manager) setCookie(w http.ResponseWriter, token string, secure bool) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   SessionMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

// AddOrSwitchAccount menambahkan akun baru ke sesi browser yang aktif atau
// memperbarui & mengaktifkan ulang slot akun jika userID sudah ada.
// Token sesi dan CSRF selalu dirotasi.
func (m *Manager) AddOrSwitchAccount(w http.ResponseWriter, _ *http.Request, currentToken string, who Identity) (Session, error) {
	if currentToken == "" {
		return Session{}, ErrSessionNotFound
	}
	newToken := randomToken()
	newCSRF := randomToken()

	m.mu.Lock()
	now := m.now()
	m.sweepLocked(now)
	e, ok := m.sessions[currentToken]
	if !ok || !pruneExpiredSlots(&e, now) {
		delete(m.sessions, currentToken)
		m.mu.Unlock()
		return Session{}, ErrSessionNotFound
	}
	expires := now.Add(m.ttl)
	idx := -1
	if who.UserID > 0 {
		for i, slot := range e.accounts {
			if slot.Who.UserID == who.UserID {
				idx = i
				break
			}
		}
	}
	if idx >= 0 {
		e.accounts[idx] = AccountSlot{Who: who, Expires: expires}
		e.active = idx
	} else {
		if len(e.accounts) >= MaxSessionAccounts {
			m.sessions[currentToken] = e
			m.mu.Unlock()
			return Session{}, ErrSessionAccountLimit
		}
		e.accounts = append(e.accounts, AccountSlot{Who: who, Expires: expires})
		e.active = len(e.accounts) - 1
	}
	e.csrf = newCSRF
	delete(m.sessions, currentToken)
	m.sessions[newToken] = e
	secure := m.secure
	m.mu.Unlock()

	m.setCookie(w, newToken, secure)
	return e.toSession(newToken), nil
}

// SwitchAccount memindahkan akun aktif pada sesi browser ke userID yang sudah
// terautentikasi di sesi ini, lalu merotasi token sesi dan CSRF.
func (m *Manager) SwitchAccount(w http.ResponseWriter, _ *http.Request, currentToken string, userID int64) (Session, error) {
	if currentToken == "" || userID <= 0 {
		return Session{}, ErrSessionAccountNotFound
	}
	newToken := randomToken()
	newCSRF := randomToken()

	m.mu.Lock()
	now := m.now()
	m.sweepLocked(now)
	e, ok := m.sessions[currentToken]
	if !ok || !pruneExpiredSlots(&e, now) {
		delete(m.sessions, currentToken)
		m.mu.Unlock()
		return Session{}, ErrSessionNotFound
	}
	idx := -1
	for i, slot := range e.accounts {
		if slot.Who.UserID == userID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.sessions[currentToken] = e
		m.mu.Unlock()
		return Session{}, ErrSessionAccountNotFound
	}
	e.active = idx
	e.csrf = newCSRF
	delete(m.sessions, currentToken)
	m.sessions[newToken] = e
	secure := m.secure
	m.mu.Unlock()

	m.setCookie(w, newToken, secure)
	return e.toSession(newToken), nil
}

// RemoveAccount mengeluarkan satu slot akun dari sesi browser. Jika tidak ada
// akun tersisa, sesi dihancurkan dan cookie dibersihkan (hasRemaining=false).
func (m *Manager) RemoveAccount(w http.ResponseWriter, r *http.Request, currentToken string, userID int64) (Session, bool, error) {
	if currentToken == "" || userID <= 0 {
		return Session{}, false, ErrSessionAccountNotFound
	}
	newToken := randomToken()
	newCSRF := randomToken()

	m.mu.Lock()
	now := m.now()
	m.sweepLocked(now)
	e, ok := m.sessions[currentToken]
	if !ok || !pruneExpiredSlots(&e, now) {
		delete(m.sessions, currentToken)
		m.mu.Unlock()
		return Session{}, false, ErrSessionNotFound
	}
	idx := -1
	for i, slot := range e.accounts {
		if slot.Who.UserID == userID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.sessions[currentToken] = e
		m.mu.Unlock()
		return Session{}, false, ErrSessionAccountNotFound
	}

	removingActive := idx == e.active
	activeUserID := int64(0)
	if e.active >= 0 && e.active < len(e.accounts) {
		activeUserID = e.accounts[e.active].Who.UserID
	}
	kept := make([]AccountSlot, 0, len(e.accounts)-1)
	for i, slot := range e.accounts {
		if i == idx {
			continue
		}
		kept = append(kept, slot)
	}
	if len(kept) == 0 {
		delete(m.sessions, currentToken)
		m.mu.Unlock()
		m.Destroy(w, r)
		return Session{}, false, nil
	}

	e.accounts = kept
	if removingActive {
		e.active = 0
	} else if activeUserID > 0 {
		e.active = -1
		for i, slot := range kept {
			if slot.Who.UserID == activeUserID {
				e.active = i
				break
			}
		}
	} else {
		e.active = -1
	}
	e.csrf = newCSRF
	delete(m.sessions, currentToken)
	m.sessions[newToken] = e
	secure := m.secure
	m.mu.Unlock()

	m.setCookie(w, newToken, secure)
	if e.active < 0 {
		copied := make([]AccountSlot, len(e.accounts))
		copy(copied, e.accounts)
		return Session{Token: newToken, CSRF: newCSRF, Accounts: copied}, true, nil
	}
	return e.toSession(newToken), true, nil
}

func (m *Manager) cookieToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(LegacyCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// Get mengembalikan sesi yang dirujuk cookie request ini, bila akun aktif masih berlaku.
func (m *Manager) Get(r *http.Request) (Session, bool) {
	val := m.cookieToken(r)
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
	if len(e.accounts) == 0 || e.active < 0 || e.active >= len(e.accounts) || !now.Before(e.accounts[e.active].Expires) {
		// Prune slot kedaluwarsa; pertahankan entri terkunci jika masih ada slot pasif valid.
		m.mu.Lock()
		if cur, still := m.sessions[val]; still {
			if !pruneExpiredSlots(&cur, now) {
				delete(m.sessions, val)
			} else {
				m.sessions[val] = cur
			}
		}
		m.mu.Unlock()
		return Session{}, false
	}
	// Filter slot pasif yang sudah kedaluwarsa tanpa memutasi map saat read-lock.
	activeWho := e.accounts[e.active].Who
	activeExp := e.accounts[e.active].Expires
	validSlots := make([]AccountSlot, 0, len(e.accounts))
	for _, s := range e.accounts {
		if now.Before(s.Expires) {
			validSlots = append(validSlots, s)
		}
	}
	return Session{Token: val, CSRF: e.csrf, Expires: activeExp, Identity: activeWho, Accounts: validSlots}, true
}

// GetRecoverable mengembalikan daftar slot pasif yang masih berlaku beserta token CSRF
// saat slot aktif telah kedaluwarsa, tanpa memberikan identitas aktif.
func (m *Manager) GetRecoverable(r *http.Request) (Session, bool) {
	val := m.cookieToken(r)
	if val == "" {
		return Session{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.sessions[val]
	if !ok {
		return Session{}, false
	}
	now := m.now()
	if !pruneExpiredSlots(&e, now) {
		delete(m.sessions, val)
		return Session{}, false
	}
	m.sessions[val] = e
	if e.active >= 0 {
		return Session{}, false
	}
	copied := make([]AccountSlot, len(e.accounts))
	copy(copied, e.accounts)
	return Session{Token: val, CSRF: e.csrf, Accounts: copied}, true
}

// DestroyUser menghapus semua sesi aktif milik satu akun dan mengeluarkan slot
// akun tersebut dari sesi browser lain yang memuatnya secara pasif.
func (m *Manager) DestroyUser(userID int64) int {
	if userID <= 0 {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for tok, e := range m.sessions {
		if len(e.accounts) == 0 {
			delete(m.sessions, tok)
			continue
		}
		if e.active >= 0 && e.active < len(e.accounts) && e.accounts[e.active].Who.UserID == userID {
			delete(m.sessions, tok)
			n++
			continue
		}
		activeUserID := int64(0)
		if e.active >= 0 && e.active < len(e.accounts) {
			activeUserID = e.accounts[e.active].Who.UserID
		}
		changed := false
		kept := make([]AccountSlot, 0, len(e.accounts))
		newActive := -1
		for _, slot := range e.accounts {
			if slot.Who.UserID == userID {
				changed = true
				n++
				continue
			}
			if activeUserID > 0 && slot.Who.UserID == activeUserID {
				newActive = len(kept)
			}
			kept = append(kept, slot)
		}
		if changed {
			if len(kept) == 0 {
				delete(m.sessions, tok)
			} else {
				e.accounts = kept
				e.active = newActive
				m.sessions[tok] = e
			}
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
		if len(e.accounts) > 0 && e.active >= 0 && e.active < len(e.accounts) && now.Before(e.accounts[e.active].Expires) {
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
		if !pruneExpiredSlots(&e, now) {
			delete(m.sessions, tok)
		} else {
			m.sessions[tok] = e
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
