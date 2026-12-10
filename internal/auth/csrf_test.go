package auth_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/auth"
)

// anonRequest membuat GET halaman berform publik.
func anonRequest(t *testing.T, cookie *http.Cookie) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "portal.contoh"
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return r
}

// TestAnonymousCSRFSetsCookie memeriksa bentuk cookie double-submit: 32 byte
// acak base64url, Path=/, SameSite=Strict, umur 2 jam, dan Secure mengikuti
// BANKSAL_INSECURE.
func TestAnonymousCSRFSetsCookie(t *testing.T) {
	cases := []struct {
		name   string
		secure bool
	}{
		{name: "produksi", secure: true},
		{name: "dev BANKSAL_INSECURE=1", secure: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := auth.NewManager(tc.secure)
			rec := httptest.NewRecorder()
			token := m.AnonymousCSRF(rec, anonRequest(t, nil))
			if len(token) < 40 {
				t.Fatalf("token = %q (%d byte), mau base64url dari 32 byte", token, len(token))
			}
			if strings.ContainsAny(token, "+/=") {
				t.Fatalf("token bukan base64url tanpa padding: %q", token)
			}

			cookies := rec.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("cookie = %d, mau 1", len(cookies))
			}
			c := cookies[0]
			if c.Name != auth.CSRFCookieName {
				t.Fatalf("nama cookie = %q, mau %q", c.Name, auth.CSRFCookieName)
			}
			if c.Value != token {
				t.Fatalf("nilai cookie = %q, token = %q (harus sama)", c.Value, token)
			}
			if c.Path != "/" {
				t.Fatalf("Path = %q, mau /", c.Path)
			}
			if c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("SameSite = %v, mau Strict", c.SameSite)
			}
			if c.MaxAge != 2*60*60 {
				t.Fatalf("Max-Age = %d, mau 7200 (2 jam)", c.MaxAge)
			}
			if c.Secure != tc.secure {
				t.Fatalf("Secure = %v, mau %v", c.Secure, tc.secure)
			}
			if c.HttpOnly {
				t.Fatal("cookie CSRF anonim tidak boleh HttpOnly: JS (bila ada) perlu membacanya")
			}
		})
	}
}

// TestAnonymousCSRFReusesCookie menjamin token yang sudah ada dipakai ulang
// (tidak ada rotasi per GET, jadi beberapa tab tetap sah) dan cookie yang
// bentuknya tidak sah diganti token baru.
func TestAnonymousCSRFReusesCookie(t *testing.T) {
	m := auth.NewManager(false)

	rec := httptest.NewRecorder()
	first := m.AnonymousCSRF(rec, anonRequest(t, nil))

	rec2 := httptest.NewRecorder()
	second := m.AnonymousCSRF(rec2, anonRequest(t, &http.Cookie{Name: auth.CSRFCookieName, Value: first}))
	if second != first {
		t.Fatalf("token berubah pada GET kedua: %q → %q", first, second)
	}
	if got := rec2.Result().Cookies(); len(got) != 0 {
		t.Fatalf("cookie ditulis ulang padahal sudah ada: %v", got)
	}

	// Cookie karangan penyerang (bukan 32 byte base64url) tidak boleh dipakai.
	rec3 := httptest.NewRecorder()
	third := m.AnonymousCSRF(rec3, anonRequest(t, &http.Cookie{Name: auth.CSRFCookieName, Value: "serangan"}))
	if third == "serangan" {
		t.Fatal("nilai cookie tidak sah dipakai sebagai token")
	}
	if len(rec3.Result().Cookies()) != 1 {
		t.Fatal("cookie tidak sah harus diganti cookie baru")
	}
}

// TestCheckAnonymousCSRF memeriksa perbandingan field csrf dengan cookie.
func TestCheckAnonymousCSRF(t *testing.T) {
	m := auth.NewManager(false)
	rec := httptest.NewRecorder()
	token := m.AnonymousCSRF(rec, anonRequest(t, nil))
	cookie := &http.Cookie{Name: auth.CSRFCookieName, Value: token}

	post := func(form url.Values, c *http.Cookie) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c != nil {
			r.AddCookie(c)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		return r
	}

	cases := []struct {
		name string
		form url.Values
		cook *http.Cookie
		want bool
	}{
		{name: "cocok", form: url.Values{"csrf": {token}}, cook: cookie, want: true},
		{name: "kosong", form: url.Values{"csrf": {""}}, cook: cookie, want: false},
		{name: "tanpa field", form: url.Values{}, cook: cookie, want: false},
		{name: "tanpa cookie", form: url.Values{"csrf": {token}}, cook: nil, want: false},
		{name: "token salah", form: url.Values{"csrf": {token[:len(token)-2] + "aa"}}, cook: cookie, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := auth.CheckAnonymousCSRF(post(tc.form, tc.cook)); got != tc.want {
				t.Fatalf("CheckAnonymousCSRF = %v, mau %v", got, tc.want)
			}
		})
	}

	if auth.CheckAnonymousCSRF(nil) {
		t.Fatal("request nil harus ditolak")
	}
	unparsed := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("csrf="+token))
	unparsed.AddCookie(cookie)
	if auth.CheckAnonymousCSRF(unparsed) {
		t.Fatal("form yang belum di-parse tidak boleh lolos")
	}
}

// TestHostMatchesBaseURL menjamin pemeriksaan Host hanya aktif bila
// BANKSAL_PUBLIC_BASE_URL diisi (dev tidak berubah perilakunya).
func TestHostMatchesBaseURL(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Host = "portal.contoh"

	cases := []struct {
		name string
		base string
		host string
		want bool
	}{
		{name: "base kosong", base: "", host: "portal.contoh", want: true},
		{name: "basis sama", base: "https://portal.contoh", host: "portal.contoh", want: true},
		{name: "basis sama huruf besar", base: "https://Portal.Contoh", host: "portal.contoh", want: true},
		{name: "rebinding", base: "https://portal.contoh", host: "169.254.169.254", want: false},
		{name: "port beda", base: "https://portal.contoh", host: "portal.contoh:8443", want: false},
		{name: "base rusak", base: "bukan-url", host: "portal.contoh", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r.Host = tc.host
			if got := auth.HostMatchesBaseURL(r, tc.base); got != tc.want {
				t.Fatalf("HostMatchesBaseURL(%q, %q) = %v, mau %v", tc.host, tc.base, got, tc.want)
			}
		})
	}
	if !auth.HostMatchesBaseURL(nil, "") {
		t.Fatal("base kosong harus lolos walau request nil")
	}
	if auth.HostMatchesBaseURL(nil, "https://portal.contoh") {
		t.Fatal("request nil tidak boleh lolos saat base diisi")
	}
}
