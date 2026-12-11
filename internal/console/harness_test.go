package console_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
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

const testOwnerUsername = "owner"

var testAdminPassword = strings.Repeat("a", 12)

// fakeClock memungkinkan test memajukan waktu (jeda login 15 menit, retensi
// job 30 menit) tanpa menunggu waktu nyata.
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

// harness adalah satu konsol API + addon + DB sementara untuk satu test.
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

func newHarnessWith(t *testing.T, tweak func(*config.Config), storageOpt ...storage.Store) *harness {
	t.Helper()
	dir := t.TempDir()

	cfg := &config.Config{
		DBPath:            dir + "/bd.db",
		CacheDir:          dir + "/cache",
		AdminPassword:     testAdminPassword,
		Insecure:          true,
		MediaSecret:       strings.Repeat("k", 40),
		BitchordAuthMode:  "log",
		CatalogBase:       "https://catalog.test",
		UpstreamUserAgent: "banksal-test",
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

func (h *harness) newMember(username, password string) *store.User {
	h.t.Helper()
	u, err := store.CreateUser(h.db, store.CreateUserInput{
		Username:    username,
		DisplayName: strings.ToUpper(username[:1]) + username[1:],
		Password:    password,
		Role:        store.RoleMember,
	})
	if err != nil {
		h.t.Fatalf("newMember %s: %v", username, err)
	}
	return u
}

func (h *harness) ipHashFor(ip string) string {
	h.t.Helper()
	salt, err := store.IPSalt(h.db)
	if err != nil {
		h.t.Fatalf("IPSalt: %v", err)
	}
	return store.HashIP(salt, ip)
}

func decodeJSONMap(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("decode JSON: %v (body=%q)", err, body)
	}
	return m
}
