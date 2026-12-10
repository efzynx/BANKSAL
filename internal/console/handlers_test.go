package console_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/addon"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

const testAdminPassword = "rahasia-operator"

// testOwnerUsername adalah username akun owner yang dibuat harness, meniru
// bootstrap di cmd/banksal.
const testOwnerUsername = "owner"

// ---- harness -------------------------------------------------------------

// fakeClock memungkinkan test memajukan waktu (jeda login 15 menit) tanpa
// menunggu 15 menit nyata. Mulai dari sekarang supaya perhitungan masa berlaku
// key tetap masuk akal.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Now()} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// harness adalah satu konsol + addon + DB sementara untuk satu test.
type harness struct {
	t     *testing.T
	db    *sql.DB
	cfg   *config.Config
	clock *fakeClock
	srv   *httptest.Server
	addon *addon.Server
	lim   *limits.Limits
	web   *http.Client
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith sama seperti newHarness, dengan kesempatan mengubah config
// sebelum konsol dirakit (mis. mengisi BANKSAL_PUBLIC_BASE_URL).
func newHarnessWith(t *testing.T, tweak func(*config.Config), storageOpt ...storage.Store) *harness {
	t.Helper()
	dir := t.TempDir()

	cfg := &config.Config{
		DBPath:            dir + "/bd.db",
		CacheDir:          dir + "/cache",
		AdminPassword:     testAdminPassword,
		Insecure:          true, // httptest memakai http; cookie Secure tidak akan dikirim
		MediaSecret:       strings.Repeat("k", 40),
		BitchordAuthMode:  "log",
		CatalogBase:       "https://catalog.test",
		UpstreamUserAgent: "banksal-test",
		// Settings kecil: batas mudah dicapai di test tanpa data besar.
		DailyTracksPerIP:  7,
		DailyBudgetGB:     2,
		MediaConcurrency:  2,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 10,
		KeyCreatePerHour:  5,
	}
	if tweak != nil {
		tweak(cfg)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	settings, err := store.LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	// Akun owner awal, sama seperti cmd/banksal saat boot: BANKSAL_ADMIN_PASSWORD
	// hanya dipakai sekali untuk membuat user `owner` ketika tabel users kosong.
	// Konsol sendiri tidak lagi memegang kata sandi itu.
	if _, err := store.CreateUser(db, store.CreateUserInput{
		Username:    testOwnerUsername,
		DisplayName: "Owner",
		Password:    testAdminPassword,
		Role:        store.RoleOwner,
	}); err != nil {
		t.Fatalf("bootstrap owner: %v", err)
	}

	lim := limits.New(db, cfg, settings)
	t.Cleanup(lim.Close)

	clock := newFakeClock()
	opts := console.Options{Limits: lim, Now: clock.Now}
	if len(storageOpt) > 0 {
		opts.Storage = storageOpt[0]
	}
	handler := console.NewWithOptions(db, cfg, opts)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	addonSrv := addon.NewServerWith(db, cfg, addon.Deps{Limits: lim})
	t.Cleanup(addonSrv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &harness{t: t, db: db, cfg: cfg, clock: clock, srv: srv, addon: addonSrv, lim: lim, web: client}
}

// do menjalankan satu request dan mengembalikan respons + body.
func (h *harness) do(method, path string, form url.Values, headers map[string]string) (*http.Response, string) {
	h.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, h.srv.URL+path, body)
	if err != nil {
		h.t.Fatalf("NewRequest %s: %v", path, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.web.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatalf("baca body %s: %v", path, err)
	}
	return resp, string(raw)
}

func (h *harness) get(path string) (*http.Response, string) {
	h.t.Helper()
	return h.do(http.MethodGet, path, nil, nil)
}

func (h *harness) post(path string, form url.Values, headers map[string]string) (*http.Response, string) {
	h.t.Helper()
	return h.do(http.MethodPost, path, form, headers)
}

// anonCSRF mengambil token CSRF anonim dari halaman berform publik: token
// dirender server ke <input name="csrf"> dan cookie bd_csrf di jar harus sama.
// Cookie jar harness menyimpan bd_csrf dari GET ini, jadi POST berikutnya
// membawa keduanya — persis alur browser tanpa JavaScript.
func (h *harness) anonCSRF(path string) string {
	h.t.Helper()
	_, body := h.get(path)
	m := csrfPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		h.t.Fatalf("token CSRF anonim tidak ditemukan di GET %s", path)
	}
	token := m[1]
	cookies := h.web.Jar.Cookies(mustURL(h.t, h.srv.URL))
	found := false
	for _, c := range cookies {
		if c.Name == "bd_csrf" {
			found = true
			if c.Value != token {
				h.t.Fatalf("cookie bd_csrf = %q, token HTML = %q (harus sama)", c.Value, token)
			}
		}
	}
	if !found {
		h.t.Fatalf("GET %s tidak mengirim cookie bd_csrf", path)
	}
	return token
}

// postAnon mengirim POST ke form publik dengan token CSRF anonim yang sah,
// meniru formulir tanpa JavaScript (token dari HTML + cookie dari GET).
func (h *harness) postAnon(path string, form url.Values, headers map[string]string) (*http.Response, string) {
	h.t.Helper()
	if form == nil {
		form = url.Values{}
	}
	if form.Get("csrf") == "" {
		form.Set("csrf", h.anonCSRF("/"))
	}
	return h.post(path, form, headers)
}

var csrfPattern = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// csrf mengambil token CSRF dari halaman yang memuatnya (form pengaturan).
func (h *harness) csrf() string {
	h.t.Helper()
	_, body := h.get("/admin/pengaturan")
	m := csrfPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		h.t.Fatalf("token CSRF tidak ditemukan di /admin/pengaturan")
	}
	return m[1]
}

// login membuat sesi owner dan mengembalikan token CSRF-nya.
func (h *harness) login() string {
	h.t.Helper()
	return h.loginAs(testOwnerUsername, testAdminPassword)
}

// loginAs masuk sebagai satu akun lalu mengembalikan token CSRF sesinya.
// Kegagalan menghentikan test: hampir semua test lain bergantung pada sesi ini.
func (h *harness) loginAs(username, password string) string {
	h.t.Helper()
	resp, body := h.postAnon("/masuk", url.Values{"username": {username}, "password": {password}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		h.t.Fatalf("login %s = %d (%s), mau 303", username, resp.StatusCode, firstLine(body))
	}
	return h.csrfAt("/saya")
}

// csrfAt mengambil token CSRF sesi dari halaman mana pun yang memuat form
// (halaman member memakai token sesi yang sama dengan halaman admin).
func (h *harness) csrfAt(path string) string {
	h.t.Helper()
	_, body := h.get(path)
	m := csrfPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		h.t.Fatalf("token CSRF tidak ditemukan di %s", path)
	}
	return m[1]
}

// newMember membuat akun member langsung lewat store (bukan lewat HTTP) dan
// mengembalikan id-nya. Dipakai test yang butuh akun kedua.
func (h *harness) newMember(username, password string) int64 {
	h.t.Helper()
	u, err := store.CreateUser(h.db, store.CreateUserInput{
		Username:    username,
		DisplayName: username,
		Password:    password,
		Role:        store.RoleMember,
	})
	if err != nil {
		h.t.Fatalf("buat member %s: %v", username, err)
	}
	return u.ID
}

// newClient membuat klien HTTP kedua dengan cookie jar sendiri. Dipakai test
// yang butuh dua sesi hidup bersamaan (mis. owner menonaktifkan akun yang
// sedang login di browser lain).
func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// getWith / postWith / anonCSRFWith adalah versi harness.do untuk klien lain.
func getWith(t *testing.T, h *harness, c *http.Client, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+path, nil)
	if err != nil {
		t.Fatalf("NewRequest GET %s: %v", path, err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp
}

func postWith(t *testing.T, h *harness, c *http.Client, path string, form url.Values) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.srv.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("NewRequest POST %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp
}

// anonCSRFWith mengambil token CSRF anonim lewat klien tertentu.
func anonCSRFWith(t *testing.T, h *harness, c *http.Client, path string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+path, nil)
	if err != nil {
		t.Fatalf("NewRequest GET %s: %v", path, err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("baca body %s: %v", path, err)
	}
	m := csrfPattern.FindStringSubmatch(string(raw))
	if len(m) != 2 {
		t.Fatalf("token CSRF tidak ditemukan di GET %s", path)
	}
	return m[1]
}

// keysOf membaca seluruh baris keys sebagai potret sederhana.
func (h *harness) keys() []store.Key {
	h.t.Helper()
	rows, _, err := store.ListKeys(h.db, store.ListOpts{Limit: 100})
	if err != nil {
		h.t.Fatalf("ListKeys: %v", err)
	}
	out := make([]store.Key, 0, len(rows))
	for _, k := range rows {
		out = append(out, *k)
	}
	return out
}

func (h *harness) keyCount() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM keys`).Scan(&n); err != nil {
		h.t.Fatalf("hitung keys: %v", err)
	}
	return n
}

// addonStatus memanggil manifest addon untuk satu key.
func (h *harness) addonStatus(key string) int {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/"+key+"/manifest.json", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	h.addon.ServeHTTP(rec, req)
	return rec.Code
}

// ipHashFor menghitung ip_hash yang dipakai handler untuk alamat test.
func (h *harness) ipHashFor(ip string) string {
	h.t.Helper()
	salt, err := store.IPSalt(h.db)
	if err != nil {
		h.t.Fatalf("IPSalt: %v", err)
	}
	return store.HashIP(salt, ip)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

var keyPattern = regexp.MustCompile(`bd_live_[a-z2-7]{26}`)

func plainKeyIn(t *testing.T, body string) string {
	t.Helper()
	m := keyPattern.FindString(body)
	if m == "" {
		t.Fatalf("key tidak ditemukan di respons (%d byte)", len(body))
	}
	return m
}

// ---- login ---------------------------------------------------------------

func TestLoginLockout(t *testing.T) {
	h := newHarness(t)

	// Empat kegagalan pertama: pesan seragam dengan sisa percobaan menurun.
	for want := 4; want >= 1; want-- {
		resp, body := h.postAnon("/masuk", url.Values{"username": {testOwnerUsername}, "password": {"salah"}}, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("kegagalan ke-%d = %d, mau 401", 5-want, resp.StatusCode)
		}
		msg := "Sisa " + string(rune('0'+want)) + " percobaan sebelum jeda 15 menit."
		if !strings.Contains(body, msg) {
			t.Fatalf("body tanpa %q: %s", msg, firstLine(body))
		}
	}

	// Kegagalan kelima memulai jeda.
	resp, body := h.postAnon("/masuk", url.Values{"username": {testOwnerUsername}, "password": {"salah"}}, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("kegagalan ke-5 = %d, mau 429", resp.StatusCode)
	}
	if !strings.Contains(body, "Coba lagi dalam 15 menit") {
		t.Fatalf("body tanpa pesan jeda: %s", firstLine(body))
	}

	// Percobaan ke-6 dengan kata sandi BENAR tetap ditolak selama jeda.
	resp, body = h.postAnon("/masuk", url.Values{"username": {testOwnerUsername}, "password": {testAdminPassword}}, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("percobaan ke-6 = %d, mau 429 (jeda)", resp.StatusCode)
	}
	if !strings.Contains(body, "Coba lagi dalam") {
		t.Fatalf("body tanpa pesan jeda: %s", firstLine(body))
	}
	for _, c := range h.web.Jar.Cookies(mustURL(t, h.srv.URL)) {
		if c.Name == "bd_session" {
			t.Fatal("tidak boleh ada cookie sesi selama jeda")
		}
	}

	// Setelah 15 menit, kredensial benar diterima lagi.
	h.clock.Advance(16 * time.Minute)
	resp, body = h.postAnon("/masuk", url.Values{"username": {testOwnerUsername}, "password": {testAdminPassword}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setelah jeda = %d (%s), mau 303", resp.StatusCode, firstLine(body))
	}
	resp, body = h.get("/admin")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin setelah login = %d, mau 200", resp.StatusCode)
	}
	if !strings.Contains(body, "Ringkasan Admin") {
		t.Fatal("halaman admin tidak ter-render")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

// ---- CSRF ----------------------------------------------------------------

func TestAdminPOSTRequiresCSRF(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	t.Run("tanpa token", func(t *testing.T) {
		resp, body := h.post("/admin/key", url.Values{"nama": {"Tanpa CSRF"}}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("code = %d, mau 403", resp.StatusCode)
		}
		if !strings.Contains(body, "Akses ditolak") {
			t.Fatal("halaman 403 tidak memuat copy 'Akses ditolak'")
		}
		if h.keyCount() != 0 {
			t.Fatal("key tidak boleh terbit tanpa CSRF")
		}
	})

	t.Run("origin asing", func(t *testing.T) {
		resp, body := h.post("/admin/key",
			url.Values{"csrf": {csrf}, "nama": {"Origin Evil"}},
			map[string]string{"Origin": "https://evil.test"})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("code = %d, mau 403", resp.StatusCode)
		}
		if !strings.Contains(body, "Akses ditolak") {
			t.Fatal("halaman 403 tidak memuat copy 'Akses ditolak'")
		}
		if h.keyCount() != 0 {
			t.Fatal("key tidak boleh terbit dari origin asing")
		}
	})

	t.Run("sec-fetch-site lintas situs", func(t *testing.T) {
		resp, _ := h.post("/admin/key",
			url.Values{"csrf": {csrf}, "nama": {"Lintas Situs"}},
			map[string]string{"Sec-Fetch-Site": "cross-site"})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("code = %d, mau 403", resp.StatusCode)
		}
	})

	t.Run("token benar", func(t *testing.T) {
		resp, body := h.post("/admin/key",
			url.Values{"csrf": {csrf}, "nama": {"StudioEQ"}, "unlimited": {"0"}},
			map[string]string{"Origin": h.srv.URL, "Sec-Fetch-Site": "same-origin"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("code = %d, mau 200", resp.StatusCode)
		}
		if !strings.Contains(body, "API Key Terbit") {
			t.Fatal("dialog 'API Key Terbit' tidak muncul")
		}
	})

	t.Run("tanpa sesi", func(t *testing.T) {
		h2 := newHarness(t)
		resp, body := h2.post("/admin/cabut-semua", url.Values{"csrf": {"apa saja"}}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("code = %d, mau 403", resp.StatusCode)
		}
		if !strings.Contains(body, "Sesi berakhir") && !strings.Contains(body, "Akses ditolak") {
			t.Fatalf("body 403 tak dikenal: %s", firstLine(body))
		}
	})
}

// ---- CSRF form publik (double-submit) ------------------------------------

// ---- portal publik dihapus ----------------------------------------------

// TestNoPublicPortal mengunci keputusan §6.2: rute portal publik TIDAK ADA di
// mux. Bukan 403 dan bukan halaman kosong — benar-benar 404, karena rute-nya
// sudah dihapus, dan tidak ada key yang lahir dari jalur itu.
func TestNoPublicPortal(t *testing.T) {
	h := newHarness(t)
	token := h.anonCSRF("/masuk")

	cases := []struct {
		name string
		path string
		form url.Values
	}{
		{"POST /", "/", url.Values{"csrf": {token}, "nama": {"Portal Lama"}, "password": {"rahasia123"}}},
		{"POST /buat", "/buat", url.Values{"csrf": {token}, "nama": {"Portal Lama"}, "password": {"rahasia123"}}},
		{"POST /cek", "/cek", url.Values{"csrf": {token}, "key": {"bd_live_tidakada"}}},
		{"POST /hapus", "/hapus", url.Values{"csrf": {token}, "key": {"bd_live_tidakada"}, "password": {"rahasia123"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := h.post(tc.path, tc.form, nil)
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("%s = %d (%s), mau 404", tc.name, resp.StatusCode, firstLine(body))
			}
			if !strings.Contains(body, "Halaman tidak ditemukan") {
				t.Fatalf("%s bukan halaman 404: %s", tc.name, firstLine(body))
			}
		})
	}

	if n := h.keyCount(); n != 0 {
		t.Fatalf("keys = %d, mau 0: portal publik tidak boleh menerbitkan key", n)
	}

	// GET / tetap hidup sebagai halaman login (bukan 404).
	resp, body := h.get("/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, mau 200 (halaman masuk)", resp.StatusCode)
	}
	if !strings.Contains(body, `action="/masuk"`) {
		t.Fatal("GET / bukan halaman login: form /masuk tidak ada")
	}
}

// TestPublicFormSetsAnonCSRFCookie memeriksa halaman login: cookie bd_csrf
// dikirim GET, dan <input name="csrf"> berisi nilai yang sama.
func TestPublicFormSetsAnonCSRFCookie(t *testing.T) {
	for _, path := range []string{"/", "/masuk"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			resp, body := h.get(path)

			cookies := resp.Cookies()
			var csrfCookie *http.Cookie
			for _, c := range cookies {
				if c.Name == "bd_csrf" {
					csrfCookie = c
				}
			}
			if csrfCookie == nil {
				t.Fatalf("GET %s tidak mengirim Set-Cookie bd_csrf (%v)", path, cookies)
			}
			if csrfCookie.Value == "" {
				t.Fatal("nilai cookie bd_csrf kosong")
			}
			if csrfCookie.Path != "/" {
				t.Fatalf("Path = %q, mau /", csrfCookie.Path)
			}
			if csrfCookie.SameSite != http.SameSiteStrictMode {
				t.Fatalf("SameSite = %v, mau Strict", csrfCookie.SameSite)
			}
			if csrfCookie.MaxAge != 7200 {
				t.Fatalf("Max-Age = %d, mau 7200", csrfCookie.MaxAge)
			}
			if csrfCookie.Secure {
				t.Fatal("Secure tidak boleh dipasang saat BANKSAL_INSECURE=1")
			}

			m := csrfPattern.FindStringSubmatch(body)
			if len(m) != 2 {
				t.Fatalf("HTML %s tidak memuat input name=csrf", path)
			}
			if m[1] != csrfCookie.Value {
				t.Fatalf("input csrf = %q, cookie = %q (harus sama)", m[1], csrfCookie.Value)
			}
		})
	}

	// BANKSAL_INSECURE=0: cookie wajib Secure.
	t.Run("secure di produksi", func(t *testing.T) {
		h := newHarnessWith(t, func(c *config.Config) { c.Insecure = false })
		resp, _ := h.get("/")
		var found *http.Cookie
		for _, c := range resp.Cookies() {
			if c.Name == "bd_csrf" {
				found = c
			}
		}
		if found == nil {
			t.Fatal("cookie bd_csrf tidak dikirim")
		}
		if !found.Secure {
			t.Fatal("cookie bd_csrf harus Secure saat BANKSAL_INSECURE=0")
		}
		if found.HttpOnly {
			t.Fatal("cookie bd_csrf tidak boleh HttpOnly")
		}
	})
}

// TestMemberFormTanpaJavaScript menjalankan alur form member apa adanya: token
// dari HTML + cookie sesi, tanpa bantuan skrip. Key harus terbit, terikat ke
// akun pemiliknya, dan kredensial tampil sekali.
func TestMemberFormTanpaJavaScript(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, body := h.post("/saya/key", url.Values{
		"csrf": {csrf},
		"nama": {"Tanpa JS"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d (%s), mau 200", resp.StatusCode, firstLine(body))
	}
	if !strings.Contains(body, "Kredensial baru") {
		t.Fatal("panel kredensial tidak dirender")
	}
	plain := plainKeyIn(t, body)
	key, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("key tidak tersimpan: %v", err)
	}
	if key.UserID == nil {
		t.Fatal("key member harus punya user_id")
	}
	u, err := store.UserByName(h.db, "bunda")
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}
	if *key.UserID != u.ID {
		t.Fatalf("user_id key = %d, mau %d (pemiliknya sendiri)", *key.UserID, u.ID)
	}

	// Token sesi tidak dirotasi oleh POST: token di HTML hasil masih sama.
	m := csrfPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatal("respons POST tidak memuat input csrf")
	}
	if m[1] != csrf {
		t.Fatalf("token berubah setelah POST: %q → %q", csrf, m[1])
	}
}

// TestMemberPanelIsolasi memastikan panel member hanya memuat key miliknya
// sendiri, dan key lama tanpa user_id tidak pernah muncul di sana (§6.1).
func TestMemberPanelIsolasi(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")

	// Key tanpa pemilik (deploy lama) dan key milik owner.
	if _, err := store.CreateKey(h.db, store.CreateOpts{Note: "key lama tanpa user"}); err != nil {
		t.Fatalf("CreateKey tanpa user: %v", err)
	}
	ownerCSRF := h.login()
	if resp, body := h.post("/admin/key", url.Values{"csrf": {ownerCSRF}, "nama": {"milik owner"}}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("owner buat key = %d (%s)", resp.StatusCode, firstLine(body))
	}
	// Keluar dulu supaya sesi owner tidak menutupi sesi member di jar yang sama.
	h.post("/keluar", url.Values{"csrf": {ownerCSRF}}, nil)

	h.loginAs("bunda", "rahasia-bunda")
	resp, body := h.get("/saya")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /saya = %d", resp.StatusCode)
	}
	if strings.Contains(body, "milik owner") {
		t.Fatal("panel member memuat key milik user lain")
	}
	if strings.Contains(body, "key lama tanpa user") {
		t.Fatal("panel member memuat key lama tanpa user_id")
	}

	csrf := h.csrfAt("/saya")
	if resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"punya bunda"}}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("bunda buat key = %d (%s)", resp.StatusCode, firstLine(body))
	}
	_, body = h.get("/saya/key")
	if !strings.Contains(body, "punya bunda") {
		t.Fatal("key milik bunda tidak tampil di panelnya")
	}
	if strings.Contains(body, "milik owner") || strings.Contains(body, "key lama tanpa user") {
		t.Fatal("panel member menampilkan key yang bukan miliknya")
	}
}

// TestLoginGETRedirectsWhenLoggedIn: sesi aktif yang membuka / atau /masuk
// diarahkan ke beranda perannya, bukan diakhiri diam-diam.
func TestLoginGETRedirectsWhenLoggedIn(t *testing.T) {
	h := newHarness(t)
	h.login()
	for _, path := range []string{"/", "/masuk"} {
		resp, _ := h.get(path)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("GET %s dengan sesi = %d, mau 303", path, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/admin" {
			t.Fatalf("redirect %s = %q, mau /admin", path, loc)
		}
	}
}

// TestLoginPOSTRequiresAnonCSRF memeriksa /masuk: tanpa token 403, dengan
// token 303 ke beranda peran dan cookie sesi terbit.
func TestLoginPOSTRequiresAnonCSRF(t *testing.T) {
	h := newHarness(t)

	resp, body := h.post("/masuk", url.Values{"username": {testOwnerUsername}, "password": {testAdminPassword}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("tanpa token = %d (%s), mau 403", resp.StatusCode, firstLine(body))
	}
	for _, c := range h.web.Jar.Cookies(mustURL(t, h.srv.URL)) {
		if c.Name == "bd_session" {
			t.Fatal("sesi tidak boleh terbit tanpa token CSRF")
		}
	}

	token := h.anonCSRF("/masuk")
	resp, body = h.post("/masuk", url.Values{
		"csrf": {token}, "username": {testOwnerUsername}, "password": {testAdminPassword},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("dengan token = %d (%s), mau 303", resp.StatusCode, firstLine(body))
	}
	if loc := resp.Header.Get("Location"); loc != "/admin" {
		t.Fatalf("Location owner = %q, mau /admin", loc)
	}
	var session bool
	for _, c := range h.web.Jar.Cookies(mustURL(t, h.srv.URL)) {
		if c.Name == "bd_session" && c.Value != "" {
			session = true
		}
	}
	if !session {
		t.Fatal("cookie sesi tidak terbit setelah login sah")
	}
}

// TestPublicPOSTRejectsForeignHost: BANKSAL_PUBLIC_BASE_URL diisi → Host yang tidak
// cocok ditolak (DNS rebinding), dan tetap lolos saat Host cocok.
func TestPublicPOSTRejectsForeignHost(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) { c.PublicBaseURL = "https://portal.contoh" })
	token := h.anonCSRF("/masuk")

	form := url.Values{"csrf": {token}, "username": {testOwnerUsername}, "password": {testAdminPassword}}
	resp, body := h.post("/masuk", form, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("host asing = %d (%s), mau 403", resp.StatusCode, firstLine(body))
	}

	// Host cocok: base disetel ke alamat httptest, POST dengan token yang sah
	// harus lolos (perilaku normal tidak rusak oleh pemeriksaan Host).
	h.cfg.PublicBaseURL = h.srv.URL
	resp, body = h.post("/masuk", form, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("host cocok = %d (%s), mau 303", resp.StatusCode, firstLine(body))
	}
}

// ---- panel member --------------------------------------------------------

// TestMemberCreateStoresHash: key member tersimpan sebagai sha256 + hint, tidak
// menyalin kata sandi, dan terikat ke akun pembuatnya.
func TestMemberCreateStoresHash(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"Key Bunda"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d (%s), mau 200 (kredensial sekali tampil)", resp.StatusCode, firstLine(body))
	}
	plain := plainKeyIn(t, body)
	if !strings.Contains(body, "Kredensial baru") {
		t.Fatal("panel kredensial tidak dirender")
	}
	if !strings.Contains(body, `data-copy="`+plain+`"`) {
		t.Fatal("tombol salin tidak memuat key")
	}

	row, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	sum := sha256.Sum256([]byte(plain))
	if want := hex.EncodeToString(sum[:]); row.Hash != want {
		t.Fatalf("hash di DB = %s, mau %s", row.Hash, want)
	}
	if row.Note != "Key Bunda" {
		t.Fatalf("note = %q", row.Note)
	}
	if row.IPHash != nil {
		t.Fatalf("ip_hash = %v, mau NULL: key diikat ke akun, bukan ke IP", *row.IPHash)
	}
	if row.ExpiresAt-row.CreatedAt != 30*store.DaySeconds {
		t.Fatalf("masa berlaku = %d detik, mau 30 hari", row.ExpiresAt-row.CreatedAt)
	}

	t.Run("nama kosong", func(t *testing.T) {
		before := h.keyCount()
		resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"  "}}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("code = %d, mau 400", resp.StatusCode)
		}
		if !strings.Contains(body, "Nama addon wajib diisi.") {
			t.Fatal("copy kesalahan tidak muncul")
		}
		if h.keyCount() != before {
			t.Fatal("key tidak boleh terbit tanpa nama")
		}
	})

	t.Run("nama terlalu panjang", func(t *testing.T) {
		before := h.keyCount()
		resp, _ := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {strings.Repeat("a", 41)}}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("code = %d, mau 400", resp.StatusCode)
		}
		if h.keyCount() != before {
			t.Fatal("key tidak boleh terbit saat nama > 40 karakter")
		}
	})
}

// TestMemberRevokeOwnKey: member mencabut key miliknya sendiri lewat sesi,
// tanpa perlu Password Key.
func TestMemberRevokeOwnKey(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, created := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"Cabut Sendiri"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d", resp.StatusCode)
	}
	plain := plainKeyIn(t, created)
	row, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if h.addonStatus(plain) != http.StatusOK {
		t.Fatalf("manifest key aktif = %d, mau 200", h.addonStatus(plain))
	}

	resp, _ = h.post("/saya/key/cabut", url.Values{"csrf": {csrf}, "id": {itoa(row.ID)}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("cabut = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/saya/key?flash=cabut" {
		t.Fatalf("Location = %q, mau /saya/key?flash=cabut", loc)
	}
	revoked, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey setelah cabut: %v", err)
	}
	if revoked.RevokedAt == nil {
		t.Fatal("revoked_at harus terisi")
	}
	if got := h.addonStatus(plain); got != http.StatusNotFound {
		t.Fatalf("manifest key dicabut = %d, mau 404", got)
	}
}

// TestMemberCreateRateLimit: batas buat_key_per_jam kini berlaku per akun pada
// panel member (dulu per IP di portal publik).
func TestMemberCreateRateLimit(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	codes := make([]int, 0, 6)
	for i := 0; i < 6; i++ {
		resp, body := h.post("/saya/key", url.Values{
			"csrf": {csrf},
			"nama": {"Banjir " + string(rune('A'+i))},
		}, nil)
		codes = append(codes, resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests {
			if !strings.Contains(body, "Batas 5 key per jam tercapai. Coba lagi dalam") {
				t.Fatalf("copy rate limit tidak muncul: %s", firstLine(body))
			}
			if !strings.Contains(body, "menit.") {
				t.Fatal("copy rate limit tanpa satuan menit")
			}
		}
	}
	// 5 pertama diterima, ke-6 ditolak 429.
	for i := 0; i < 5; i++ {
		if codes[i] != http.StatusOK {
			t.Fatalf("percobaan ke-%d = %d, mau 200", i+1, codes[i])
		}
	}
	if codes[5] != http.StatusTooManyRequests {
		t.Fatalf("percobaan ke-6 = %d, mau 429", codes[5])
	}
	if h.keyCount() != 5 {
		t.Fatalf("key di DB = %d, mau 5", h.keyCount())
	}

	// Jatah dihitung per akun: member lain masih punya jatah penuh.
	h.post("/keluar", url.Values{"csrf": {csrf}}, nil)
	h.newMember("bunda2", "rahasia-bunda")
	csrf2 := h.loginAs("bunda2", "rahasia-bunda")
	if resp, body := h.post("/saya/key", url.Values{"csrf": {csrf2}, "nama": {"Punya Bunda2"}}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("member kedua = %d (%s), mau 200 (jatah terpisah)", resp.StatusCode, firstLine(body))
	}
}

// ---- admin CRUD ----------------------------------------------------------

func TestAdminCreateAndCrud(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	// Buat tanpa Password Key: password_hash harus NULL.
	resp, body := h.post("/admin/key", url.Values{
		"csrf": {csrf}, "nama": {"Admin Key"}, "daily_tracks": {"5"},
		"daily_gb": {"2"}, "slots": {"1"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat admin = %d (%s), mau 200", resp.StatusCode, firstLine(body))
	}
	plain := plainKeyIn(t, body)
	if !strings.Contains(body, "API Key Terbit") {
		t.Fatal("dialog API Key Terbit tidak dirender")
	}

	key, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if key.PasswordHash != nil {
		t.Fatal("key admin tidak boleh punya password_hash")
	}
	if key.DailyTracks == nil || *key.DailyTracks != 5 {
		t.Fatalf("daily_tracks = %v, mau 5", key.DailyTracks)
	}
	if key.DailyMB == nil || *key.DailyMB != 2*1024 {
		t.Fatalf("daily_mb = %v, mau %d (2 GB → MB)", key.DailyMB, 2*1024)
	}
	if key.Slots == nil || *key.Slots != 1 {
		t.Fatalf("slots = %v, mau 1", key.Slots)
	}
	if got := h.addonStatus(plain); got != http.StatusOK {
		t.Fatalf("manifest key baru = %d, mau 200", got)
	}

	id := key.ID

	// Ubah status → dicabut (lewat path yang dipakai dialog Edit).
	resp, _ = h.post("/admin/key/"+itoa(id), url.Values{
		"csrf": {csrf}, "nama": {"Admin Key"}, "status": {"dicabut"},
		"hari": {"30"}, "slots": {"1"}, "daily_tracks": {"5"}, "daily_gb": {"2"},
		"unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/key?flash=ubah" {
		t.Fatalf("Location = %q", loc)
	}
	revoked, err := store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if revoked.RevokedAt == nil {
		t.Fatal("status dicabut tidak tersimpan")
	}
	if got := h.addonStatus(plain); got != http.StatusNotFound {
		t.Fatalf("manifest setelah dicabut = %d, mau 404", got)
	}

	// Pulihkan.
	resp, _ = h.post("/admin/pulihkan", url.Values{"csrf": {csrf}, "id": {itoa(id)}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("pulihkan = %d, mau 303", resp.StatusCode)
	}
	restored, err := store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if restored.RevokedAt != nil {
		t.Fatal("pulihkan tidak mengosongkan revoked_at")
	}
	if got := h.addonStatus(plain); got != http.StatusOK {
		t.Fatalf("manifest setelah pulih = %d, mau 200", got)
	}

	// Ubah masa berlaku: 30 hari dihitung dari created_at.
	resp, _ = h.post("/admin/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(id)}, "nama": {"Admin Key (ubah)"},
		"status": {"aktif"}, "hari": {"10"}, "slots": {"0"},
		"daily_tracks": {"0"}, "daily_gb": {"0"}, "unlimited": {"1"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah kedua = %d, mau 303", resp.StatusCode)
	}
	changed, err := store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if changed.ExpiresAt != changed.CreatedAt+10*store.DaySeconds {
		t.Fatalf("expires_at = %d, mau created_at+10 hari (%d)", changed.ExpiresAt, changed.CreatedAt+10*store.DaySeconds)
	}
	if changed.Note != "Admin Key (ubah)" {
		t.Fatalf("note = %q", changed.Note)
	}
	if !changed.Unlimited {
		t.Fatal("unlimited tidak tersimpan")
	}
	if changed.DailyTracks != nil || changed.DailyMB != nil || changed.Slots != nil {
		t.Fatalf("override harus jadi NULL: tracks=%v mb=%v slots=%v",
			changed.DailyTracks, changed.DailyMB, changed.Slots)
	}

	// Hapus permanen (jalur dialog Hapus).
	resp, _ = h.post("/admin/key/"+itoa(id)+"/hapus", url.Values{"csrf": {csrf}, "id": {itoa(id)}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("hapus = %d, mau 303", resp.StatusCode)
	}
	if _, err := store.FindByID(h.db, id); err == nil {
		t.Fatal("key masih ada setelah hapus permanen")
	}
}

// TestAdminEditRoundTrip menjamin nilai yang dirender form Edit bisa disimpan
// balik apa adanya tanpa mengubah baris: hari = total durasi (bukan sisa) dan
// daily_gb = GB desimal (bukan MB mentah). Inilah test yang seharusnya
// menangkap audit §3.1 dan §3.2 sebelum 194 assertion lain meloloskannya.
func TestAdminEditRoundTrip(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	resp, body := h.post("/admin/key", url.Values{
		"csrf": {csrf}, "nama": {"Round Trip"}, "daily_tracks": {"5"},
		"daily_gb": {"1.5"}, "slots": {"2"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d (%s)", resp.StatusCode, firstLine(body))
	}
	plain := plainKeyIn(t, body)
	key, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if key.DailyMB == nil || *key.DailyMB != 1536 {
		t.Fatalf("daily_mb awal = %v, mau 1536 (1.5 GB)", key.DailyMB)
	}

	// Key yang sudah berjalan 20 hari: total 30, sisa 10. Form harus menampilkan
	// 30 (total), bukan 10 (sisa).
	created := key.CreatedAt - 20*store.DaySeconds
	if _, err := h.db.Exec("UPDATE keys SET created_at=?, expires_at=? WHERE id=?",
		created, created+30*store.DaySeconds, key.ID); err != nil {
		t.Fatalf("UPDATE: %v", err)
	}
	key, err = store.FindByID(h.db, key.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got := daysLeftForTest(key.ExpiresAt); got != 10 {
		t.Fatalf("prasyarat sisa hari = %d, mau 10", got)
	}

	resp, page := h.get("/admin/key/" + itoa(key.ID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("halaman edit = %d", resp.StatusCode)
	}
	hari := inputValue(t, page, "hari")
	gb := inputValue(t, page, "daily_gb")
	tracks := inputValue(t, page, "daily_tracks")
	slots := inputValue(t, page, "slots")
	if hari != "30" {
		t.Fatalf("form hari = %q, mau total 30 (bukan sisa 10)", hari)
	}
	if gb != "1.5" {
		t.Fatalf("form daily_gb = %q, mau \"1.5\"", gb)
	}

	// Simpan balik persis nilai yang dirender.
	resp, _ = h.post("/admin/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(key.ID)}, "nama": {key.Note},
		"status": {"aktif"}, "hari": {hari}, "slots": {slots},
		"daily_tracks": {tracks}, "daily_gb": {gb}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("simpan balik = %d, mau 303", resp.StatusCode)
	}
	after, err := store.FindByID(h.db, key.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.ExpiresAt != key.ExpiresAt {
		t.Fatalf("expires_at berubah: %d → %d", key.ExpiresAt, after.ExpiresAt)
	}
	if after.DailyMB == nil || *after.DailyMB != 1536 {
		t.Fatalf("daily_mb berubah: %v, mau 1536", after.DailyMB)
	}
	if after.DailyTracks == nil || *after.DailyTracks != 5 {
		t.Fatalf("daily_tracks berubah: %v", after.DailyTracks)
	}
	if after.Slots == nil || *after.Slots != 2 {
		t.Fatalf("slots berubah: %v", after.Slots)
	}

	// POST parsial hanya nama tidak boleh menghapus override (audit §3.4).
	resp, _ = h.post("/admin/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(key.ID)}, "nama": {"Ganti Nama"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah parsial = %d, mau 303", resp.StatusCode)
	}
	after, err = store.FindByID(h.db, key.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.Note != "Ganti Nama" || after.DailyMB == nil || after.DailyTracks == nil || after.Slots == nil {
		t.Fatalf("POST parsial menghapus override: note=%q mb=%v tracks=%v slots=%v",
			after.Note, after.DailyMB, after.DailyTracks, after.Slots)
	}
}

// inputValue mengambil atribut value dari input/select bernama name.
func inputValue(t *testing.T, page, name string) string {
	t.Helper()
	re := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `"[^>]*value="([^"]*)"`)
	m := re.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("input %q tidak ditemukan di halaman", name)
	}
	return m[1]
}

// daysLeftForTest adalah salinan sisa-hari untuk prasyarat test (paket console
// menyimpan versi unexported-nya di view.go).
func daysLeftForTest(expires int64) int {
	if expires <= 0 {
		return 0
	}
	d := time.Until(time.Unix(expires, 0))
	if d <= 0 {
		return 0
	}
	return int(math.Ceil(d.Hours() / 24))
}

// TestAdminUpdateRejectsOverLimit menjamin nilai di atas batas ditolak tanpa
// mengubah baris. daily_mb ikut diperiksa karena dialog Edit Fase 4 mem-prefill
// nilai MB ke field berlabel GB: tanpa batas ini, menyimpan ulang bisa
// melipatgandakan override 1024×.
func TestAdminUpdateRejectsOverLimit(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	resp, body := h.post("/admin/key", url.Values{
		"csrf": {csrf}, "nama": {"Batas"}, "daily_tracks": {"5"},
		"daily_gb": {"0"}, "slots": {"0"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d", resp.StatusCode)
	}
	plain := plainKeyIn(t, body)
	k, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	id := k.ID

	// kuota_maks_per_key = 10 → 11 harus ditolak dan tidak mengubah apa pun.
	resp, _ = h.post("/admin/key/"+itoa(id), url.Values{
		"csrf": {csrf}, "nama": {"Batas"}, "status": {"aktif"}, "hari": {"30"},
		"slots": {"0"}, "daily_tracks": {"11"}, "daily_gb": {"0"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/key?flash=gagal" {
		t.Fatalf("Location = %q, mau /admin/key?flash=gagal", loc)
	}
	_, page := h.get("/admin/key?flash=gagal")
	if !strings.Contains(page, "Nilai tidak valid") {
		t.Fatal("alert 'Nilai tidak valid' tidak dirender")
	}
	after, err := store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.DailyTracks == nil || *after.DailyTracks != 5 {
		t.Fatalf("daily_tracks berubah jadi %v, mau tetap 5", after.DailyTracks)
	}

	// daily_mb 2048 "GB" (prefill MB dari dialog Edit) di atas budget 2 GB →
	// ditolak, tidak ada yang berubah.
	resp, _ = h.post("/admin/key/"+itoa(id), url.Values{
		"csrf": {csrf}, "nama": {"Batas"}, "status": {"aktif"}, "hari": {"30"},
		"slots": {"0"}, "daily_tracks": {"5"}, "daily_gb": {"2048"}, "unlimited": {"0"},
	}, nil)
	if loc := resp.Header.Get("Location"); loc != "/admin/key?flash=gagal" {
		t.Fatalf("Location daily_mb = %q, mau /admin/key?flash=gagal", loc)
	}
	after, err = store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.DailyMB != nil {
		t.Fatalf("daily_mb berubah jadi %v, mau tetap NULL", *after.DailyMB)
	}

	// Nilai sah tetap tersimpan: 1 GB → 1024 MB.
	resp, _ = h.post("/admin/key/"+itoa(id), url.Values{
		"csrf": {csrf}, "nama": {"Batas"}, "status": {"aktif"}, "hari": {"30"},
		"slots": {"0"}, "daily_tracks": {"5"}, "daily_gb": {"1"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah sah = %d, mau 303", resp.StatusCode)
	}
	after, err = store.FindByID(h.db, id)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.DailyMB == nil || *after.DailyMB != 1024 {
		t.Fatalf("daily_mb = %v, mau 1024 (1 GB → MB)", after.DailyMB)
	}
}

func TestAdminRevokeAll(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	for i := 0; i < 3; i++ {
		resp, _ := h.post("/admin/key", url.Values{
			"csrf": {csrf}, "nama": {"Massal " + string(rune('A'+i))},
			"unlimited": {"0"},
		}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("buat ke-%d = %d", i+1, resp.StatusCode)
		}
	}

	resp, _ := h.post("/admin/cabut-semua", url.Values{"csrf": {csrf}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("cabut-semua = %d, mau 303", resp.StatusCode)
	}
	for _, k := range h.keys() {
		if k.RevokedAt == nil {
			t.Fatalf("key #%d masih aktif setelah cabut-semua", k.ID)
		}
	}
}

// ---- pengaturan ----------------------------------------------------------

func TestSettingsValidation(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	base := url.Values{
		"csrf":                {csrf},
		"durasi_maksimal_key": {"30"},
		"kuota_per_ip":        {"7"},
		"kuota_maks_per_key":  {"10"},
		"budget_harian":       {"2"},
		"stream_bersamaan":    {"2"},
		"buat_key_per_jam":    {"5"},
	}

	// Durasi 31 ditolak; nilai lama (30) tetap.
	bad := cloneValues(base)
	bad.Set("durasi_maksimal_key", "31")
	resp, _ := h.post("/admin/pengaturan", bad, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("set 31 = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/pengaturan?flash=invalid&p=durasi_maksimal_key" {
		t.Fatalf("Location = %q", loc)
	}
	saved, err := store.LoadSettings(h.db, h.cfg)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if saved.DurasiMaksimalKey != 30 {
		t.Fatalf("durasi = %d, mau tetap 30", saved.DurasiMaksimalKey)
	}
	_, page := h.get("/admin/pengaturan?flash=invalid&p=durasi_maksimal_key")
	if !strings.Contains(page, "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai.") {
		t.Fatal("alert invalid tidak dirender")
	}

	// Nilai nol ditolak tanpa menulis apa pun.
	zero := cloneValues(base)
	zero.Set("kuota_per_ip", "0")
	resp, _ = h.post("/admin/pengaturan", zero, nil)
	if loc := resp.Header.Get("Location"); loc != "/admin/pengaturan?flash=invalid&p=kuota_per_ip" {
		t.Fatalf("Location = %q", loc)
	}
	if got, _ := store.LoadSettings(h.db, h.cfg); got.KuotaPerIP != 7 {
		t.Fatalf("kuota_per_ip = %d, mau tetap 7", got.KuotaPerIP)
	}

	// Durasi 7 diterima dan langsung dipakai request berikutnya.
	good := cloneValues(base)
	good.Set("durasi_maksimal_key", "7")
	resp, _ = h.post("/admin/pengaturan", good, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("set 7 = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/pengaturan?flash=simpan" {
		t.Fatalf("Location = %q", loc)
	}
	if got, _ := store.LoadSettings(h.db, h.cfg); got.DurasiMaksimalKey != 7 {
		t.Fatalf("durasi = %d, mau 7", got.DurasiMaksimalKey)
	}
	_, page = h.get("/admin/pengaturan?flash=simpan")
	if !strings.Contains(page, "Pengaturan disimpan. Berlaku untuk request berikutnya.") {
		t.Fatal("alert tersimpan tidak dirender")
	}
	// Masa berlaku baru juga berlaku di panel member: form /saya/key menyebut
	// durasi yang sama, dan key yang terbit benar-benar 7 hari.
	h.post("/keluar", url.Values{"csrf": {csrf}}, nil)
	h.newMember("bunda", "rahasia-bunda")
	memberCSRF := h.loginAs("bunda", "rahasia-bunda")
	_, panel := h.get("/saya/key")
	if !strings.Contains(panel, "7 hari") {
		t.Fatal("panel member tidak memakai durasi baru")
	}

	resp, body := h.post("/saya/key", url.Values{"csrf": {memberCSRF}, "nama": {"Tujuh Hari"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d", resp.StatusCode)
	}
	k, err := store.FindByKey(h.db, plainKeyIn(t, body))
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if got := k.ExpiresAt - k.CreatedAt; got != 7*store.DaySeconds {
		t.Fatalf("masa berlaku = %d detik, mau 7 hari", got)
	}
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vals := range v {
		out[k] = append([]string(nil), vals...)
	}
	return out
}

// ---- /api/status ---------------------------------------------------------

func TestAPIStatus(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, created := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"Status Key"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d", resp.StatusCode)
	}
	plain := plainKeyIn(t, created)
	row, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}

	// Pemakaian nyata: 3 track dan 1.500 byte dari IP peminta hari ini.
	day := config.WIBDay(h.clock.Now())
	ipHash := h.ipHashFor("127.0.0.1")
	if err := store.AddUsageIP(h.db, day, ipHash, 1500, 3); err != nil {
		t.Fatalf("AddUsageIP: %v", err)
	}
	if err := store.AddUsage(h.db, row.ID, day, 1500, 3); err != nil {
		t.Fatalf("AddUsage: %v", err)
	}

	resp, body := h.get("/api/status?key=" + plain)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("api/status = %d, mau 200", resp.StatusCode)
	}
	got := decodeJSON(t, body)
	for k, want := range map[string]any{
		"valid":        true,
		"status":       "aktif",
		"note":         "Status Key",
		"tracks_today": float64(3),
		"tracks_cap":   float64(7),
		"budget_used":  float64(1500),
		"budget_cap":   float64(2) * float64(1<<30),
		"day":          day,
		"reset_at":     "00:00 WIB",
	} {
		if got[k] != want {
			t.Errorf("%s = %v, mau %v", k, got[k], want)
		}
	}
	if _, ok := got["expires_at"]; !ok {
		t.Error("expires_at tidak ada")
	}
	if _, ok := got["days_left"]; !ok {
		t.Error("days_left tidak ada")
	}
	if strings.Contains(body, "rahasia123") || strings.Contains(body, row.Hash) {
		t.Fatal("api/status tidak boleh memuat password atau hash")
	}

	// Key tidak dikenal: 200 + valid:false (bukan 404).
	resp, body = h.get("/api/status?key=bd_live_asing")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("key asing = %d, mau 200", resp.StatusCode)
	}
	got = decodeJSON(t, body)
	if got["valid"] != false || got["status"] != "tidak-valid" {
		t.Fatalf("key asing = %v", got)
	}

	// Key dicabut: valid:false dengan status dicabut.
	if err := store.RevokeByID(h.db, row.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	_, body = h.get("/api/status?key=" + plain)
	if got := decodeJSON(t, body); got["valid"] != false || got["status"] != "dicabut" {
		t.Fatalf("key dicabut = %v", got)
	}
}

// TestAPIStatusRateLimited membuktikan /api/status tidak bisa diprobe tanpa
// batas (audit §3.9): 10 permintaan pertama 200, percobaan ke-11 adalah 429
// dengan Retry-After.
func TestAPIStatusRateLimited(t *testing.T) {
	h := newHarness(t)

	for i := 1; i <= 10; i++ {
		resp, body := h.get("/api/status?key=bd_live_asing")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("permintaan ke-%d = %d (%s), mau 200", i, resp.StatusCode, firstLine(body))
		}
	}

	resp, body := h.get("/api/status?key=bd_live_asing")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("permintaan ke-11 = %d (%s), mau 429", resp.StatusCode, firstLine(body))
	}
	if ra := resp.Header.Get("Retry-After"); ra == "" {
		t.Fatal("429 tanpa Retry-After")
	}
	got := decodeJSON(t, body)
	if got["valid"] != false || got["status"] != "rate-limit" {
		t.Fatalf("body 429 = %v, mau valid:false status:rate-limit", got)
	}
}

// TestCreateRateLimitCountsValidAttemptsOnly membuktikan audit §3.5 tetap
// berlaku di panel member: percobaan yang gagal validasi tidak memakan jatah
// buat key. Lima POST tanpa nama harus 400 semua, lalu satu POST sah harus
// menerbitkan key (bukan 429).
func TestCreateRateLimitCountsValidAttemptsOnly(t *testing.T) {
	h := newHarness(t) // KEY_CREATE_PER_HOUR seed = 5
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	for i := 1; i <= 5; i++ {
		resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {""}}, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("percobaan tidak sah ke-%d = %d (%s), mau 400", i, resp.StatusCode, firstLine(body))
		}
	}
	if n := h.keyCount(); n != 0 {
		t.Fatalf("key terbit dari input tidak sah: %d baris", n)
	}

	resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"Sah"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST sah setelah 5 kegagalan = %d (%s), mau 200 (jatah tidak boleh termakan validasi)",
			resp.StatusCode, firstLine(body))
	}
	plain := plainKeyIn(t, body)
	if _, err := store.FindByKey(h.db, plain); err != nil {
		t.Fatalf("key tidak tersimpan: %v", err)
	}
}

// TestUnknownPathsAre404 membuktikan audit §3.7: path yang tidak punya route
// dijawab 404 oleh konsol, bukan 405 dari ServeMux, dan path /api/ tetap JSON.
func TestUnknownPathsAre404(t *testing.T) {
	h := newHarness(t)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/tidak-ada"},
		{http.MethodHead, "/favicon.ico"},
		{http.MethodGet, "/.well-known/x"},
		{http.MethodPost, "/tidak-ada"},
	}
	for _, tc := range cases {
		resp, body := h.do(tc.method, tc.path, nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s %s = %d (%s), mau 404", tc.method, tc.path, resp.StatusCode, firstLine(body))
		}
		if tc.method == http.MethodHead {
			continue
		}
		if !strings.Contains(body, "Halaman tidak ditemukan") {
			t.Fatalf("%s %s bukan halaman 404: %s", tc.method, tc.path, firstLine(body))
		}
	}

	resp, body := h.get("/api/tidak-ada")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /api/tidak-ada = %d, mau 404", resp.StatusCode)
	}
	if got := decodeJSON(t, body); got["error"] != "not found" {
		t.Fatalf("body 404 API = %v, mau JSON error:not found", got)
	}
}

// TestPortalKeyWorksFromAnyIP membuktikan keputusan audit §3.6 di sisi addon:
// key baru buatan member (tanpa ip_hash) sah dari dua alamat berbeda, sedangkan
// baris lama yang punya ip_hash tetap 404 dari alamat lain.
func TestPortalKeyWorksFromAnyIP(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"Multi IP"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d (%s), mau 200", resp.StatusCode, firstLine(body))
	}
	plain := plainKeyIn(t, body)
	row, err := store.FindByKey(h.db, plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}

	manifest := func(ip string) int {
		req := httptest.NewRequest(http.MethodGet, "/"+plain+"/manifest.json", nil)
		req.RemoteAddr = ip + ":54321"
		rec := httptest.NewRecorder()
		h.addon.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, ip := range []string{"198.51.100.10", "203.0.113.20"} {
		if code := manifest(ip); code != http.StatusOK {
			t.Fatalf("manifest dari %s = %d, mau 200", ip, code)
		}
	}

	// Baris lama ber-ip_hash tetap ditegakkan.
	if _, err := h.db.Exec(`UPDATE keys SET ip_hash = ? WHERE id = ?`,
		h.ipHashFor("198.51.100.10"), row.ID); err != nil {
		t.Fatalf("UPDATE ip_hash: %v", err)
	}
	// Tulisan di luar API store: beri tahu cache supaya tidak menunggu TTL 5 s.
	store.InvalidateKeys()
	if code := manifest("198.51.100.10"); code != http.StatusOK {
		t.Fatalf("manifest dari IP yang tercatat = %d, mau 200", code)
	}
	if code := manifest("203.0.113.20"); code != http.StatusNotFound {
		t.Fatalf("manifest dari IP lain = %d, mau 404", code)
	}
}

func TestHealthz(t *testing.T) {
	h := newHarness(t)
	resp, body := h.get("/healthz")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d, mau 200", resp.StatusCode)
	}
	got := decodeJSON(t, body)
	if got["ok"] != true || got["db"] != "ok" || got["version"] == "" || got["day"] == "" {
		t.Fatalf("healthz = %v", got)
	}
}

// ---- halaman admin -------------------------------------------------------

func TestAdminPagesRequireSession(t *testing.T) {
	h := newHarness(t)

	for _, path := range []string{"/admin", "/admin/key", "/admin/pengaturan", "/partials/dialog/tambah"} {
		resp, _ := h.get(path)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("GET %s tanpa sesi = %d, mau 303 ke /masuk", path, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/masuk" {
			t.Fatalf("GET %s redirect = %q", path, loc)
		}
	}

	// Logout menghapus sesi. POST /keluar butuh token CSRF sesi.
	csrf := h.login()
	resp, _ := h.post("/keluar", url.Values{"csrf": {csrf}}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("keluar = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/masuk?flash=sesi" {
		t.Fatalf("Location keluar = %q, mau /masuk?flash=sesi", loc)
	}
	if resp, _ := h.get("/admin"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /admin setelah keluar = %d, mau 303", resp.StatusCode)
	}
}

func TestAdminPagesRender(t *testing.T) {
	h := newHarness(t)
	h.login()

	for _, path := range []string{"/admin", "/admin/key", "/admin/pengaturan"} {
		resp, body := h.get(path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d, mau 200", path, resp.StatusCode)
		}
		if path == "/admin/pengaturan" && !strings.Contains(body, `name="csrf"`) {
			t.Fatalf("GET %s tidak memuat token CSRF", path)
		}
	}

	// Dialog yang diambil HTMX wajib membawa token sesi yang sedang aktif.
	// (Daftar key sendiri sudah memuat form fallback tanpa JavaScript; lihat
	// TestAdminKeyNoJSFallback.)
	want := h.csrf()
	resp, dialog := h.get("/partials/dialog/tambah")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dialog tambah = %d, mau 200", resp.StatusCode)
	}
	if !strings.Contains(dialog, `name="csrf" value="`+want+`"`) {
		t.Fatal("dialog tambah tidak memuat token CSRF sesi")
	}

	// Dialog tanpa JavaScript (?dialog=tambah) tetap dirender penuh.
	resp, dialogPage := h.get("/admin/key?dialog=tambah")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/key?dialog=tambah = %d, mau 200", resp.StatusCode)
	}
	if !strings.Contains(dialogPage, "Tambah API Key") || !strings.Contains(dialogPage, `name="csrf"`) {
		t.Fatal("dialog Tambah (fallback non-HTMX) tidak lengkap")
	}

	// Edit fallback (?id= dan /admin/key/{id}).
	resp, created := h.post("/admin/key", url.Values{
		"csrf": {h.csrf()}, "nama": {"Edit Fallback"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d", resp.StatusCode)
	}
	k, err := store.FindByKey(h.db, plainKeyIn(t, created))
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	for _, path := range []string{"/admin/key?id=" + itoa(k.ID), "/admin/key/" + itoa(k.ID)} {
		resp, body := h.get(path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d, mau 200", path, resp.StatusCode)
		}
		if !strings.Contains(body, "Edit API Key") {
			t.Fatalf("GET %s bukan halaman edit", path)
		}
	}
}

// ---- fallback tanpa JavaScript (§10) -------------------------------------

// noscriptPattern mengambil isi setiap blok <noscript> di halaman. Blok itu
// satu-satunya tempat markup fallback tanpa JavaScript dipasang: browser yang
// menjalankan skrip tidak pernah merendernya, jadi tata letak desain tetap.
var noscriptPattern = regexp.MustCompile(`(?s)<noscript>(.*?)</noscript>`)

// noscriptHTML menggabungkan seluruh isi <noscript> menjadi satu string.
func noscriptHTML(body string) string {
	var parts []string
	for _, m := range noscriptPattern.FindAllStringSubmatch(body, -1) {
		parts = append(parts, m[1])
	}
	return strings.Join(parts, "\n")
}

// TestAdminKeyNoJSFallback menjamin keempat alur admin (tambah, edit, hapus,
// cabut/pulihkan) punya form POST biasa + token CSRF sesi di dalam <noscript>,
// dan bahwa kiriman form itu benar-benar diproses sebagai halaman penuh
// (303 + flash), bukan partial HTMX. Tanpa ini, pemakai dengan JavaScript mati
// tidak bisa mengelola key sama sekali.
func TestAdminKeyNoJSFallback(t *testing.T) {
	h := newHarness(t)
	token := h.login()

	// 1. Halaman daftar kosong: form Tambah harus sudah ada, tanpa dialog HTMX.
	resp, body := h.get("/admin/key")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/key = %d, mau 200", resp.StatusCode)
	}
	fallback := noscriptHTML(body)
	if !strings.Contains(fallback, `method="post" action="/admin/key">`) {
		t.Fatal("form Tambah fallback tidak ada di <noscript> /admin/key")
	}
	if !strings.Contains(fallback, `name="csrf" value="`+token+`"`) {
		t.Fatal("form Tambah fallback tidak memuat token CSRF sesi")
	}
	// Fallback hanya aman kalau tidak bocor ke luar <noscript>: pemakai dengan
	// JavaScript hidup tetap melihat desain aslinya (dialog + HTMX). Form di
	// luar <noscript> hanya toolbar pencarian (GET) dan form keluar di header
	// (POST /keluar, dipakai kedua header: desktop + mobile).
	outside := strings.Count(body, "<form") - strings.Count(fallback, "<form")
	logout := strings.Count(body, `action="/keluar"`)
	if outside != 1+logout {
		t.Fatalf("form di luar <noscript> = %d (keluar %d), mau %d (toolbar GET + keluar)", outside, logout, 1+logout)
	}

	// 2. Setelah ada key: form cabut + tautan konfirmasi hapus per baris.
	resp, created := h.post("/admin/key", url.Values{
		"csrf": {token}, "nama": {"Fallback NoJS"}, "daily_tracks": {"0"},
		"daily_gb": {"0"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat key = %d, mau 200", resp.StatusCode)
	}
	k, err := store.FindByKey(h.db, plainKeyIn(t, created))
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	id := itoa(k.ID)

	resp, body = h.get("/admin/key")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/key berisi key = %d, mau 200", resp.StatusCode)
	}
	if n := len(noscriptPattern.FindAllStringSubmatch(body, -1)); n < 2 {
		t.Fatalf("blok <noscript> = %d, mau 2 (Tambah + aksi per key)", n)
	}
	fallback = noscriptHTML(body)
	if !strings.Contains(fallback, `<form method="post" action="/admin/cabut">`) {
		t.Fatal("form Cabut fallback tidak ada di /admin/key")
	}
	if !strings.Contains(fallback, `name="id" value="`+id+`"`) {
		t.Fatal("form Cabut fallback tidak membawa id key")
	}
	if !strings.Contains(fallback, `href="/admin/key?dialog=hapus&amp;id=`+id+`"`) {
		t.Fatal("tautan konfirmasi Hapus fallback tidak ada di /admin/key")
	}
	if !strings.Contains(fallback, `name="csrf" value="`+token+`"`) {
		t.Fatal("form aksi fallback tidak memuat token CSRF sesi")
	}

	// 3. Kirim form fallback apa adanya: hasilnya halaman penuh (303 + flash).
	resp, _ = h.post("/admin/cabut", url.Values{"csrf": {token}, "id": {id}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/key?flash=cabut" {
		t.Fatalf("cabut fallback = %d %q, mau 303 /admin/key?flash=cabut",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	if revoked, err := store.FindByID(h.db, k.ID); err != nil || revoked.RevokedAt == nil {
		t.Fatal("key tidak tercabut lewat form fallback")
	}

	// Key yang dicabut harus menampilkan form Pulihkan, bukan Cabut.
	resp, body = h.get("/admin/key")
	fallback = noscriptHTML(body)
	if !strings.Contains(fallback, `<form method="post" action="/admin/pulihkan">`) {
		t.Fatal("form Pulihkan fallback tidak muncul untuk key yang dicabut")
	}
	resp, _ = h.post("/admin/pulihkan", url.Values{"csrf": {token}, "id": {id}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/key?flash=pulihkan" {
		t.Fatalf("pulihkan fallback = %d %q, mau 303 /admin/key?flash=pulihkan",
			resp.StatusCode, resp.Header.Get("Location"))
	}

	// 4. Hapus: konfirmasi tetap halaman penuh, form-nya menunjuk path berbasis id.
	resp, confirm := h.get("/admin/key?dialog=hapus&id=" + id)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET konfirmasi hapus = %d, mau 200", resp.StatusCode)
	}
	if !strings.Contains(confirm, `action="/admin/key/`+id+`/hapus"`) {
		t.Fatal("form Hapus fallback tidak menunjuk /admin/key/{id}/hapus")
	}
	if !strings.Contains(confirm, `name="csrf" value="`+token+`"`) {
		t.Fatal("form Hapus fallback tidak memuat token CSRF sesi")
	}
	resp, _ = h.post("/admin/key/"+id+"/hapus", url.Values{"csrf": {token}, "id": {id}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/key?flash=hapus" {
		t.Fatalf("hapus fallback = %d %q, mau 303 /admin/key?flash=hapus",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := store.FindByID(h.db, k.ID); err == nil {
		t.Fatal("key masih ada setelah hapus lewat form fallback")
	}

	// 5. Halaman Edit: form POST biasa untuk menyimpan, plus form cabut/pulihkan
	// pengganti kontrol segmented yang butuh JavaScript.
	resp, created = h.post("/admin/key", url.Values{
		"csrf": {token}, "nama": {"Fallback Edit"}, "daily_tracks": {"0"},
		"daily_gb": {"0"}, "unlimited": {"0"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat key kedua = %d, mau 200", resp.StatusCode)
	}
	k2, err := store.FindByKey(h.db, plainKeyIn(t, created))
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	id2 := itoa(k2.ID)

	resp, edit := h.get("/admin/key/" + id2)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/key/%s = %d, mau 200", id2, resp.StatusCode)
	}
	if !strings.Contains(edit, `method="post" action="/admin/key/`+id2+`"`) {
		t.Fatal("form Edit (POST /admin/key/{id}) tidak ada")
	}
	editFallback := noscriptHTML(edit)
	for _, action := range []string{"/admin/cabut", "/admin/pulihkan"} {
		if !strings.Contains(editFallback, `<form method="post" action="`+action+`">`) {
			t.Fatalf("form %s fallback tidak ada di halaman Edit", action)
		}
	}
	if !strings.Contains(editFallback, `name="csrf" value="`+token+`"`) {
		t.Fatal("form status fallback di halaman Edit tanpa token CSRF sesi")
	}
	if !strings.Contains(editFallback, `name="id" value="`+id2+`"`) {
		t.Fatal("form status fallback di halaman Edit tanpa id key")
	}
	// Form simpan tetap satu-satunya form data di luar <noscript> pada halaman
	// Edit; dua lagi adalah form keluar di header (desktop + mobile).
	outside = strings.Count(edit, "<form") - strings.Count(editFallback, "<form")
	logout = strings.Count(edit, `action="/keluar"`)
	if outside != 1+logout {
		t.Fatalf("form di luar <noscript> di halaman Edit = %d (keluar %d), mau %d (form simpan + keluar)", outside, logout, 1+logout)
	}

	// 6. Permintaan HTMX tetap menerima panel, bukan halaman penuh.
	resp, partial := h.do(http.MethodGet, "/admin/key", nil, map[string]string{"HX-Request": "true"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/key (HTMX) = %d, mau 200", resp.StatusCode)
	}
	if strings.Contains(partial, "<html") {
		t.Fatal("respons HTMX tidak boleh memuat layout halaman penuh")
	}
	if !strings.Contains(partial, "Daftar API key terbit") {
		t.Fatal("respons HTMX bukan panel daftar key")
	}
}

// itoa mengubah id key menjadi string tanpa memanggil strconv di banyak tempat.
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// decodeJSON membaca body JSON menjadi map sederhana.
func decodeJSON(t *testing.T, body string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("JSON tidak valid: %v (%s)", err, firstLine(body))
	}
	return out
}
