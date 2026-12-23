package console_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/mailer"
	"github.com/efzynx/banksal/internal/store"
)

type fakeMailer struct {
	mu   sync.Mutex
	sent []mailer.Message
}

func (f *fakeMailer) Send(_ context.Context, msg mailer.Message) error {
	f.mu.Lock()
	f.sent = append(f.sent, msg)
	f.mu.Unlock()
	return nil
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func (f *fakeMailer) waitForCount(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f.count() >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout menunggu jumlah email=%d, dapat=%d", want, f.count())
}

func (f *fakeMailer) lastOTP(t *testing.T) (string, mailer.Message) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		t.Fatal("tidak ada email terkirim")
	}
	msg := f.sent[len(f.sent)-1]
	m := regexp.MustCompile(`\[(\d{6})\]`).FindStringSubmatch(msg.Subject)
	if len(m) != 2 {
		t.Fatalf("OTP 6 digit tidak ditemukan di subjek %q", msg.Subject)
	}
	return m[1], msg
}

type emailTestEnv struct {
	t    *testing.T
	db   *sqlDBAlias
	srv  *httptest.Server
	mail *fakeMailer
	now  time.Time
}

type sqlDBAlias = interface{}

func randomTestSecret(t *testing.T) string {
	t.Helper()
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(buf[:])
}

func seedTestMember(t *testing.T, db *sql.DB, name, cred string) *store.User {
	t.Helper()
	var in store.CreateUserInput
	in.DisplayName = name
	in.Username = name
	in.Role = store.RoleMember
	in.Password = cred
	u, err := store.CreateUser(db, in)
	if err != nil {
		t.Fatalf("CreateUser %s: %v", name, err)
	}
	return u
}

func newEmailConsole(t *testing.T, withMailer bool) (*httptest.Server, *fakeMailer, *store.User, *store.User, string) {
	t.Helper()
	dir := t.TempDir()
	adminPW := randomTestSecret(t)
	memberPW := randomTestSecret(t)
	cfg := &config.Config{
		DBPath:            dir + "/email.db",
		AdminPassword:     adminPW,
		Insecure:          true,
		MediaSecret:       randomTestSecret(t) + randomTestSecret(t),
		AddonAuthMode:     "log",
		LibraryMode:       config.LibraryLocal,
		LibraryDir:        dir + "/music",
		DailyTracksPerIP:  10,
		DailyBudgetGB:     2,
		MediaConcurrency:  2,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 10,
		KeyCreatePerHour:  5,
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	alice := seedTestMember(t, db, "alice", memberPW)
	bob := seedTestMember(t, db, "bob", memberPW)
	var fm *fakeMailer
	opts := console.Options{Now: func() time.Time { return time.Unix(1_700_000_000, 0) }}
	if withMailer {
		fm = &fakeMailer{}
		opts.Mailer = fm
	}
	srv := httptest.NewServer(console.NewWithOptions(db, cfg, opts))
	t.Cleanup(srv.Close)
	return srv, fm, alice, bob, memberPW
}

type rawAPIClient struct {
	t    *testing.T
	base string
	http *http.Client
	csrf string
}

func newRawAPIClient(t *testing.T, base string) *rawAPIClient {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &rawAPIClient{t: t, base: base, http: &http.Client{Jar: jar}}
}

func (c *rawAPIClient) do(method, path string, payload any, csrf bool) (*http.Response, string) {
	c.t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			c.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf && c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(raw)
}

func (c *rawAPIClient) login(username, password string) int {
	resp, body := c.do(http.MethodPost, "/api/v1/session", map[string]any{
		"username": username,
		"password": password,
	}, false)
	if resp.StatusCode == http.StatusOK {
		var s struct {
			CSRF string `json:"csrf"`
		}
		_ = json.Unmarshal([]byte(body), &s)
		c.csrf = s.CSRF
	}
	return resp.StatusCode
}

func TestAPIEmailUnconfiguredFailsClosed(t *testing.T) {
	srv, _, _, _, pw := newEmailConsole(t, false)
	c := newRawAPIClient(t, srv.URL)
	if st := c.login("alice", pw); st != http.StatusOK {
		t.Fatalf("login alice = %d", st)
	}

	resp, body := c.do(http.MethodGet, "/api/v1/session", nil, false)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"email_configured":false`) {
		t.Fatalf("session tanpa SMTP = %d %s", resp.StatusCode, body)
	}
	resp, body = c.do(http.MethodPatch, "/api/v1/me/profile", map[string]any{
		"display_name": "Alice",
		"bio":          "hi",
		"email":        "alice@banksal.test",
	}, true)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, `"smtp_not_configured"`) {
		t.Fatalf("profile bind email tanpa SMTP = %d %s", resp.StatusCode, body)
	}
	resp, body = c.do(http.MethodPost, "/api/v1/password-reset/request", map[string]any{
		"email": "alice@banksal.test",
	}, false)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, `"smtp_not_configured"`) {
		t.Fatalf("password reset tanpa SMTP = %d %s", resp.StatusCode, body)
	}
}

func TestAPIEmailVerificationPasswordChangeAndReset(t *testing.T) {
	srv, fm, _, _, pw := newEmailConsole(t, true)
	newPW := strings.Repeat("n", store.MinPasswordLen)
	resetPW := strings.Repeat("r", store.MinPasswordLen)

	cAlice := newRawAPIClient(t, srv.URL)
	cAliceOther := newRawAPIClient(t, srv.URL)
	cBob := newRawAPIClient(t, srv.URL)
	if cAlice.login("alice", pw) != http.StatusOK || cAliceOther.login("alice", pw) != http.StatusOK || cBob.login("bob", pw) != http.StatusOK {
		t.Fatal("gagal login fixture user")
	}

	// 1. Bind email lewat PATCH /api/v1/me/profile menahan email di pending_email & mengirim OTP.
	resp, body := cAlice.do(http.MethodPatch, "/api/v1/me/profile", map[string]any{
		"display_name": "Alice Updated",
		"bio":          "Audiophile",
		"email":        "alice@banksal.test",
	}, true)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"verification_sent":true`) || !strings.Contains(body, `"pending_email":"alice@banksal.test"`) {
		t.Fatalf("profile bind email = %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, `"email_verified":true`) {
		t.Fatalf("email tidak boleh langsung terverifikasi sebelum OTP: %s", body)
	}
	otp, msg := fm.lastOTP(t)
	if msg.To != "alice@banksal.test" {
		t.Fatalf("email tujuan OTP = %q, mau alice@banksal.test", msg.To)
	}

	// 2. OTP salah ditolak, OTP benar mengaktifkan email terverifikasi.
	bad := "000000"
	if otp == bad {
		bad = "999999"
	}
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/me/email/confirm", map[string]any{"code": bad}, true)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("confirm OTP salah = %d, mau 400", resp.StatusCode)
	}
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/email/confirm", map[string]any{"code": otp}, true)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"email_verified":true`) || !strings.Contains(body, `"email":"alice@banksal.test"`) {
		t.Fatalf("confirm OTP benar = %d %s", resp.StatusCode, body)
	}

	// 2b. Setelah email terverifikasi, mengubah/menghapus email wajib current_password.
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/profile", map[string]any{
		"display_name": "Alice Updated",
		"bio":          "Audiophile",
		"email":        "",
	}, true)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"invalid current password"`) {
		t.Fatalf("hapus email terverifikasi tanpa sandi = %d %s, mau 403", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/email/request", map[string]any{
		"email": "alice2@banksal.test",
	}, true)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"invalid current password"`) {
		t.Fatalf("ganti email terverifikasi tanpa sandi = %d %s, mau 403", resp.StatusCode, body)
	}

	// Buat Bearer API token native untuk memastikan ikut dicabut saat ganti & reset sandi.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "test-player",
		"scopes": "player",
	}, true)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat api token = %d %s", resp.StatusCode, body)
	}
	var tokRes struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &tokRes)
	checkToken := func(wantStatus int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/me/profile", nil)
		req.Header.Set("Authorization", "Bearer "+tokRes.Plain)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != wantStatus {
			t.Fatalf("status bearer token = %d, mau %d", r.StatusCode, wantStatus)
		}
	}
	checkToken(http.StatusOK)

	// 3. Bob tidak boleh memakai email yang sudah terverifikasi oleh Alice.
	resp, body = cBob.do(http.MethodPost, "/api/v1/me/email/request", map[string]any{"email": "ALICE@banksal.test"}, true)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, `"email_taken"`) {
		t.Fatalf("bob klaim email alice = %d %s", resp.StatusCode, body)
	}

	// 4. Bob membatalkan pending email sendiri.
	resp, _ = cBob.do(http.MethodPost, "/api/v1/me/email/request", map[string]any{"email": "bob@banksal.test"}, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob request email = %d", resp.StatusCode)
	}
	resp, body = cBob.do(http.MethodDelete, "/api/v1/me/email/pending", nil, true)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `"pending_email"`) {
		t.Fatalf("bob cancel pending = %d %s", resp.StatusCode, body)
	}

	// 5. Ganti kata sandi pada akun ber-email terverifikasi wajib OTP.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/password", map[string]any{
		"current_password": pw,
		"new_password":     newPW,
	}, true)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"code_required"`) {
		t.Fatalf("ganti sandi tanpa OTP = %d %s", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/password/code", map[string]any{}, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("minta OTP ganti sandi = %d %s", resp.StatusCode, body)
	}
	pwOTP, _ := fm.lastOTP(t)
	// Sandi baru tidak valid (terlalu pendek) tidak boleh membakar OTP yang sah.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/password", map[string]any{
		"current_password": pw,
		"new_password":     "short",
		"code":             pwOTP,
	}, true)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"invalid password"`) {
		t.Fatalf("ganti sandi pendek = %d %s, mau 400 invalid password", resp.StatusCode, body)
	}
	// Percobaan ulang dengan OTP yang sama dan sandi sah harus berhasil.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/password", map[string]any{
		"current_password": pw,
		"new_password":     newPW,
		"code":             pwOTP,
	}, true)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("ganti sandi dengan OTP = %d %s", resp.StatusCode, body)
	}
	// Token API lama harus ikut dicabut setelah ganti kata sandi.
	checkToken(http.StatusUnauthorized)
	// Sesi lain harus dicabut; sesi pemanggil diperbarui dengan csrf baru.
	var pwRes struct {
		CSRF string `json:"csrf"`
	}
	_ = json.Unmarshal([]byte(body), &pwRes)
	if pwRes.CSRF != "" {
		cAlice.csrf = pwRes.CSRF
	}
	resp, body = cAliceOther.do(http.MethodGet, "/api/v1/session", nil, false)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"authenticated":false`) {
		t.Fatalf("sesi lama Alice seharusnya dicabut setelah ganti sandi: %d %s", resp.StatusCode, body)
	}

	// 6. Lupa kata sandi (anti-enumerasi): email asing mengembalikan 200 tanpa mengirim email.
	sentBefore := fm.count()
	anon := newRawAPIClient(t, srv.URL)
	resp, _ = anon.do(http.MethodPost, "/api/v1/password-reset/request", map[string]any{"email": "nobody@banksal.test"}, false)
	if resp.StatusCode != http.StatusOK || fm.count() != sentBefore {
		t.Fatalf("reset email asing = %d sent=%d (seharusnya %d)", resp.StatusCode, fm.count(), sentBefore)
	}

	// 7. Reset kata sandi pada email terverifikasi Alice mengganti sandi & mencabut sesi + token API.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "test-player-2",
		"scopes": "player",
	}, true)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat api token #2 = %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal([]byte(body), &tokRes)
	checkToken(http.StatusOK)

	resp, _ = anon.do(http.MethodPost, "/api/v1/password-reset/request", map[string]any{"email": "alice@banksal.test"}, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset email alice = %d", resp.StatusCode)
	}
	fm.waitForCount(t, sentBefore+1)
	resetOTP, _ := fm.lastOTP(t)
	resp, body = anon.do(http.MethodPost, "/api/v1/password-reset/confirm", map[string]any{
		"email":        "alice@banksal.test",
		"code":         resetOTP,
		"new_password": resetPW,
	}, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset confirm = %d %s", resp.StatusCode, body)
	}
	checkToken(http.StatusUnauthorized)
	resp, body = cAlice.do(http.MethodGet, "/api/v1/session", nil, false)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"authenticated":false`) {
		t.Fatalf("sesi aktif Alice harus dicabut setelah reset sandi: %d %s", resp.StatusCode, body)
	}
	if st := anon.login("alice", newPW); st != http.StatusUnauthorized {
		t.Fatalf("login sandi lama = %d, mau 401", st)
	}
	if st := anon.login("alice", resetPW); st != http.StatusOK {
		t.Fatalf("login sandi reset = %d, mau 200", st)
	}
}
