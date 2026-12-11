package auth

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// CSRFCookieName adalah cookie token CSRF anonim untuk form publik.
	CSRFCookieName = "banksal_csrf"
	// LegacyCSRFCookieName dipertahankan untuk transisi cookie lama.
	LegacyCSRFCookieName = "bd_csrf"
	// CSRFTTL adalah umur token anonim: 2 jam, cukup untuk satu kunjungan
	// (termasuk mengisi form dengan tenang) tanpa menyimpan state di server.
	CSRFTTL = 2 * time.Hour
	// CSRFMaxAge adalah Max-Age cookie token anonim dalam detik.
	CSRFMaxAge = int(CSRFTTL / time.Second)
)

// AnonymousCSRF mengembalikan token CSRF anonim untuk request ini. Token dibaca
// dari cookie bd_csrf bila ada dan bentuknya sah; kalau tidak ada (atau rusak),
// token 32 byte baru dibuat dan cookie-nya di-set pada respons.
//
// Dipanggil saat merender halaman berform, jadi HTML dan cookie selalu memuat
// nilai yang sama — itulah yang diperiksa CheckAnonymousCSRF. Cookie sengaja
// tidak HttpOnly: form tetap jalan tanpa JavaScript, dan JS (bila ada) boleh
// membaca token untuk permintaan XHR.
func (m *Manager) AnonymousCSRF(w http.ResponseWriter, r *http.Request) string {
	if token, ok := CSRFCookie(r); ok {
		return token
	}
	token := randomToken()
	if w != nil {
		m.mu.RLock()
		secure := m.secure
		m.mu.RUnlock()
		http.SetCookie(w, &http.Cookie{
			Name:     CSRFCookieName,
			Value:    token,
			Path:     "/",
			MaxAge:   CSRFMaxAge,
			Secure:   secure,
			SameSite: http.SameSiteStrictMode,
		})
	}
	return token
}

// CSRFCookie membaca token CSRF anonim dari cookie request ini. Nilai yang
// bentuknya tidak sah (bukan base64url 32 byte) dianggap tidak ada, supaya
// penyerang tidak bisa "menanam" token sembarang lewat subdomain.
func CSRFCookie(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	for _, name := range []string{CSRFCookieName, LegacyCSRFCookieName} {
		c, err := r.Cookie(name)
		if err == nil && validCSRFToken(c.Value) {
			return c.Value, true
		}
	}
	return "", false
}

// CheckAnonymousCSRF membandingkan field form "csrf" dengan cookie bd_csrf
// memakai perbandingan constant time. Form harus sudah di-parse (r.PostForm
// terisi) sebelum memanggil ini. False berarti token kosong, tidak ada, atau
// tidak cocok.
func CheckAnonymousCSRF(r *http.Request) bool {
	if r == nil || r.PostForm == nil {
		return false
	}
	cookie, ok := CSRFCookie(r)
	if !ok {
		return false
	}
	got := strings.TrimSpace(r.PostForm.Get("csrf"))
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(cookie)) == 1
}

// validCSRFToken memastikan nilai berbentuk base64url tanpa padding sepanjang
// tokenBytes byte. Cookie yang tidak lolos pemeriksaan ini akan diganti token
// baru saat render berikutnya.
func validCSRFToken(v string) bool {
	if v == "" || len(v) > 128 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil || len(raw) != tokenBytes {
		return false
	}
	return true
}

// HostMatchesBaseURL memeriksa Host request terhadap host BANKSAL_PUBLIC_BASE_URL.
// Tujuannya menutup DNS rebinding: setelah rebinding, Origin == Host tetap
// lolos SameOrigin, tapi Host-nya bukan hostname publik kita.
//
// Base kosong berarti pemeriksaan dilewati (perilaku dev dipertahankan), dan
// base yang tidak bisa di-parse juga tidak mengunci portal — config sudah
// menolak URL rusak saat boot, jadi jalur ini hanya jaring pengaman.
func HostMatchesBaseURL(r *http.Request, baseURL string) bool {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return true
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return true
	}
	if r == nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
