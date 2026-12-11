package auth_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/auth"
)

// fakeClock adalah jam yang bisa dimajukan test tanpa menunggu waktu nyata.
type fakeClock struct{ now time.Time }

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newSessionRequest(t *testing.T, cookie *http.Cookie) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/admin", nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return r
}

// findCookie mengambil cookie sesi dari hasil recorder.
func findCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatalf("cookie %s tidak dikirim", auth.CookieName)
	return nil
}

func TestSessionCookieAndLifecycle(t *testing.T) {
	m := auth.NewManager(false)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/admin", nil)

	sess := m.NewSession(rec, r)
	if len(sess.Token) < 32 || len(sess.CSRF) < 32 {
		t.Fatalf("token/csrf terlalu pendek: %q %q", sess.Token, sess.CSRF)
	}
	if sess.Token == sess.CSRF {
		t.Fatal("token sesi dan csrf tidak boleh sama")
	}

	c := findCookie(t, rec)
	if !c.HttpOnly {
		t.Error("cookie harus HttpOnly")
	}
	if c.SameSite != http.SameSiteStrictMode {
		t.Errorf("SameSite = %v, mau Strict", c.SameSite)
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, mau /", c.Path)
	}
	if c.MaxAge != 43200 {
		t.Errorf("Max-Age = %d, mau 43200", c.MaxAge)
	}
	if c.Secure {
		t.Error("cookie tidak boleh Secure saat BANKSAL_INSECURE")
	}
	if got := c.Value; got != sess.Token {
		t.Errorf("cookie = %q, mau %q", got, sess.Token)
	}

	got, ok := m.Get(newSessionRequest(t, c))
	if !ok {
		t.Fatal("Get gagal untuk sesi yang baru dibuat")
	}
	if got.CSRF != sess.CSRF {
		t.Errorf("CSRF = %q, mau %q", got.CSRF, sess.CSRF)
	}
	if m.CSRFToken(got) != sess.CSRF {
		t.Error("CSRFToken tidak mengembalikan token sesi")
	}
	if m.Count() != 1 {
		t.Errorf("Count = %d, mau 1", m.Count())
	}

	// Destroy menghapus state server dan mengirim cookie kedaluwarsa.
	rec2 := httptest.NewRecorder()
	m.Destroy(rec2, newSessionRequest(t, c))
	if _, ok := m.Get(newSessionRequest(t, c)); ok {
		t.Error("sesi masih hidup setelah Destroy")
	}
	if m.Count() != 0 {
		t.Errorf("Count = %d, mau 0", m.Count())
	}
	cleared := findCookie(t, rec2)
	if cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Errorf("cookie penghapus = %+v, mau Max-Age negatif dan nilai kosong", cleared)
	}
}

func TestSessionSecureFlag(t *testing.T) {
	m := auth.NewManager(true)
	rec := httptest.NewRecorder()
	m.NewSession(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if c := findCookie(t, rec); !c.Secure {
		t.Error("cookie harus Secure saat tidak BANKSAL_INSECURE")
	}
}

func TestSessionExpiry(t *testing.T) {
	clock := newClock()
	m := auth.NewManager(false)
	m.SetClock(clock.Now)
	m.SetTTL(2 * time.Hour)

	rec := httptest.NewRecorder()
	m.NewSession(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	c := findCookie(t, rec)

	clock.Advance(90 * time.Minute)
	if _, ok := m.Get(newSessionRequest(t, c)); !ok {
		t.Fatal("sesi harus masih hidup sebelum TTL habis")
	}
	clock.Advance(31 * time.Minute)
	if _, ok := m.Get(newSessionRequest(t, c)); ok {
		t.Fatal("sesi harus mati setelah TTL habis")
	}
}

func TestRequireSession(t *testing.T) {
	m := auth.NewManager(false)
	m.SetLoginPath("/masuk")

	var reached bool
	h := m.RequireSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		if _, ok := auth.FromContext(r.Context()); !ok {
			t.Error("sesi tidak ada di context handler")
		}
		w.WriteHeader(http.StatusOK)
	}))

	// GET tanpa sesi → redirect /masuk.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if rec.Code != http.StatusSeeOther {
		t.Errorf("GET tanpa sesi = %d, mau 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/masuk" {
		t.Errorf("Location = %q, mau /masuk", loc)
	}
	if reached {
		t.Error("handler tidak boleh dipanggil tanpa sesi")
	}

	// POST tanpa sesi → 403.
	rec = httptest.NewRecorder()
	reached = false
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/buat", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST tanpa sesi = %d, mau 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Akses ditolak") {
		t.Errorf("body 403 = %q, mau memuat 'Akses ditolak'", rec.Body.String())
	}
	if reached {
		t.Error("handler tidak boleh dipanggil tanpa sesi")
	}

	// Dengan sesi → handler jalan.
	rec = httptest.NewRecorder()
	sess := m.NewSession(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	c := findCookie(t, rec)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newSessionRequest(t, c))
	if rec.Code != http.StatusOK || !reached {
		t.Fatalf("dengan sesi = %d reached=%v, mau 200 true", rec.Code, reached)
	}
	_ = sess
}

// sessionFor membuat manager + cookie sesi untuk test CSRF.
func sessionFor(t *testing.T) (*auth.Manager, *http.Cookie, auth.Session) {
	t.Helper()
	m := auth.NewManager(false)
	rec := httptest.NewRecorder()
	sess := m.NewSession(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	return m, findCookie(t, rec), sess
}

func csrfRequest(t *testing.T, c *http.Cookie, form url.Values, headers map[string]string) *http.Request {
	t.Helper()
	body := form.Encode()
	r := httptest.NewRequest(http.MethodPost, "/admin/ubah", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(c)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func TestRequireCSRF(t *testing.T) {
	m, cookie, sess := sessionFor(t)
	sameHost := "localhost:8080"

	var called bool
	h := m.RequireSession(m.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if got := r.PostForm.Get("nama"); got != "Utama" {
			t.Errorf("form tidak ter-parse: nama = %q", got)
		}
		w.WriteHeader(http.StatusOK)
	})))

	t.Run("token benar", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := csrfRequest(t, cookie, url.Values{"csrf": {sess.CSRF}, "nama": {"Utama"}},
			map[string]string{"Host": sameHost, "Sec-Fetch-Site": "same-origin"})
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("code=%d called=%v, mau 200 true (body %q)", rec.Code, called, rec.Body.String())
		}
	})

	t.Run("tanpa token", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := csrfRequest(t, cookie, url.Values{"nama": {"Utama"}}, nil)
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || called {
			t.Fatalf("code=%d called=%v, mau 403 false", rec.Code, called)
		}
	})

	t.Run("token salah", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := csrfRequest(t, cookie, url.Values{"csrf": {"token-palsu"}, "nama": {"Utama"}}, nil)
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || called {
			t.Fatalf("code=%d called=%v, mau 403 false", rec.Code, called)
		}
	})

	t.Run("origin asing", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := csrfRequest(t, cookie, url.Values{"csrf": {sess.CSRF}, "nama": {"Utama"}},
			map[string]string{"Origin": "https://evil.test"})
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || called {
			t.Fatalf("code=%d called=%v, mau 403 false", rec.Code, called)
		}
		if !strings.Contains(rec.Body.String(), "Akses ditolak") {
			t.Errorf("body = %q", rec.Body.String())
		}
	})

	t.Run("sec-fetch-site lintas situs", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := csrfRequest(t, cookie, url.Values{"csrf": {sess.CSRF}, "nama": {"Utama"}},
			map[string]string{"Sec-Fetch-Site": "cross-site"})
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || called {
			t.Fatalf("code=%d called=%v, mau 403 false", rec.Code, called)
		}
	})

	t.Run("badan terlalu besar", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		big := strings.Repeat("a", int(auth.MaxFormBytes)+1024)
		r := csrfRequest(t, cookie, url.Values{"csrf": {sess.CSRF}, "nama": {big}}, nil)
		r.Host = sameHost
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("code=%d, mau 413", rec.Code)
		}
		if called {
			t.Error("handler tidak boleh dipanggil saat badan terlalu besar")
		}
	})

	t.Run("tanpa sesi", func(t *testing.T) {
		called = false
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/admin/ubah", strings.NewReader("csrf=x"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusForbidden || called {
			t.Fatalf("code=%d called=%v, mau 403 false", rec.Code, called)
		}
	})
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		site   string
		want   bool
	}{
		{"tanpa header", "", "", true},
		{"origin sama", "http://localhost:8080", "", true},
		{"origin sama skema lain", "https://localhost:8080", "", true},
		{"origin asing", "https://evil.test", "", false},
		{"origin port lain", "http://localhost:9090", "", false},
		{"site same-origin", "", "same-origin", true},
		{"site none", "", "none", true},
		{"site same-site", "", "same-site", false},
		{"site cross-site", "", "cross-site", false},
		{"origin rusak", "://bukan-url", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/admin", nil)
			r.Host = "localhost:8080"
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				r.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if got := auth.SameOrigin(r); got != tc.want {
				t.Errorf("SameOrigin = %v, mau %v", got, tc.want)
			}
		})
	}
}

// TestBodyLimitHelper memastikan ParseForm menolak badan besar dengan 413.
func TestBodyLimitHelper(t *testing.T) {
	m := auth.NewManager(false)
	big := strings.Repeat("x", int(auth.MaxFormBytes)+1)
	r := httptest.NewRequest(http.MethodPost, "/", io.NopCloser(strings.NewReader("a="+big)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	if ok := m.ParseForm(rec, r); ok {
		t.Fatal("ParseForm harus menolak badan > 64 KiB")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code=%d, mau 413", rec.Code)
	}
}

// TestLegacySessionCookieFallback memastikan cookie lama bd_session masih dibaca
// oleh Get dan dibersihkan oleh Destroy selama masa transisi ke banksal_session.
func TestLegacySessionCookieFallback(t *testing.T) {
	m := auth.NewManager(false)
	rec := httptest.NewRecorder()
	sess := m.NewSession(rec, httptest.NewRequest(http.MethodPost, "/masuk", nil))

	// Pastikan cookie baru memakai banksal_session.
	var foundNew bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value == sess.Token {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("NewSession tidak mengirim cookie %q", auth.CookieName)
	}

	// Kirim token lewat nama cookie lama bd_session: tetap dikenali.
	rLegacy := httptest.NewRequest(http.MethodGet, "/admin", nil)
	rLegacy.AddCookie(&http.Cookie{Name: auth.LegacyCookieName, Value: sess.Token})
	if got, ok := m.Get(rLegacy); !ok || got.Token != sess.Token {
		t.Fatalf("Get tidak membaca cookie lama %q: ok=%v", auth.LegacyCookieName, ok)
	}

	// Destroy harus menghapus sesi di memori dan mengirim MaxAge=-1 untuk kedua nama.
	recOut := httptest.NewRecorder()
	m.Destroy(recOut, rLegacy)
	if _, ok := m.Get(rLegacy); ok {
		t.Fatal("sesi masih aktif setelah Destroy")
	}
	cleared := map[string]bool{}
	for _, c := range recOut.Result().Cookies() {
		if c.MaxAge < 0 {
			cleared[c.Name] = true
		}
	}
	if !cleared[auth.CookieName] || !cleared[auth.LegacyCookieName] {
		t.Fatalf("Destroy harus membersihkan kedua cookie: %v", cleared)
	}
}
