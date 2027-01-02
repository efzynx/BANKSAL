package console_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// doJSON mengirim permintaan JSON ke server uji dan mengembalikan respons+badan.
func doJSON(t *testing.T, h *harness, method, path string, body any, headers map[string]string) (*http.Response, string) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.web.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatalf("baca badan: %v", err)
	}
	return resp, buf.String()
}

// TestAPISessionLifecycle: GET tanpa sesi, login salah satu pesan, login benar,
// sesi terbaca, lalu logout.
func TestAPISessionLifecycle(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) {
		c.WebOrigins = []string{"https://app.contoh.test"}
	})

	resp, body := doJSON(t, h, http.MethodGet, "/api/v1/session", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET session = %d", resp.StatusCode)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if got["authenticated"] != false {
		t.Fatalf("authenticated = %v, mau false", got["authenticated"])
	}

	resp, _ = doJSON(t, h, http.MethodPost, "/api/v1/session",
		map[string]string{"username": testOwnerUsername, "password": "salah"}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login salah = %d, mau 401", resp.StatusCode)
	}

	resp, body = doJSON(t, h, http.MethodPost, "/api/v1/session",
		map[string]string{"username": testOwnerUsername, "password": testAdminPassword}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login benar = %d (%s)", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("JSON login: %v", err)
	}
	if got["authenticated"] != true {
		t.Fatalf("authenticated = %v, mau true", got["authenticated"])
	}
	if got["csrf"] == "" || got["csrf"] == nil {
		t.Fatal("token CSRF tidak dikirim ke frontend")
	}

	resp, body = doJSON(t, h, http.MethodDelete, "/api/v1/session", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	resp, body = doJSON(t, h, http.MethodGet, "/api/v1/session", nil, nil)
	if resp.StatusCode != http.StatusOK || json.Valid([]byte(body)) == false {
		t.Fatalf("GET session setelah logout = %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal([]byte(body), &got)
	if got["authenticated"] != false {
		t.Fatalf("masih authenticated setelah logout: %v", got["authenticated"])
	}
}

// TestAPICORS: hanya origin terdaftar yang mendapat header CORS; preflight
// dijawab 204 tanpa menjalankan handler.
func TestAPICORS(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) {
		c.WebOrigins = []string{"https://app.contoh.test"}
	})

	resp, _ := doJSON(t, h, http.MethodOptions, "/api/v1/session", nil, map[string]string{
		"Origin":                        "https://app.contoh.test",
		"Access-Control-Request-Method": "POST",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight = %d, mau 204", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://app.contoh.test" {
		t.Fatalf("ACAO = %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("ACAC = %q", got)
	}
	// Vercel mengirim preflight untuk POST JSON + header CSRF; tanpa daftar ini
	// browser menolak permintaan sebelum sampai ke server.
	if got := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "PUT") {
		t.Fatalf("Allow-Methods = %q, mau memuat PUT", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "X-CSRF-Token") {
		t.Fatalf("Allow-Headers = %q, mau memuat X-CSRF-Token", got)
	}
	if got := resp.Header.Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q, mau memuat Origin", got)
	}

	resp, _ = doJSON(t, h, http.MethodGet, "/api/v1/session", nil, map[string]string{
		"Origin": "https://jahat.contoh.test",
	})
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("origin asing mendapat ACAO %q", got)
	}
}

// apiClient membungkus satu klien HTTP dengan cookie jar terpisah untuk uji
// peran paralel (owner vs member).
type apiClient struct {
	t      *testing.T
	base   string
	client *http.Client
	csrf   string
}

func newAPIClient(t *testing.T, h *harness) *apiClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &apiClient{
		t:    t,
		base: h.srv.URL,
		client: &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *apiClient) do(method, path string, body any, headers map[string]string) (*http.Response, string) {
	c.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatalf("json.Marshal: %v", err)
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		c.t.Fatalf("baca badan: %v", err)
	}
	return resp, buf.String()
}

func (c *apiClient) login(username, password string) string {
	c.t.Helper()
	resp, body := c.do(http.MethodPost, "/api/v1/session", map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("login %s gagal: %d %s", username, resp.StatusCode, body)
	}
	var got struct {
		Authenticated bool   `json:"authenticated"`
		CSRF          string `json:"csrf"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		c.t.Fatalf("decode login: %v", err)
	}
	if !got.Authenticated || got.CSRF == "" {
		c.t.Fatalf("login tidak mengembalikan sesi+csrf: %s", body)
	}
	c.csrf = got.CSRF
	return got.CSRF
}

func (c *apiClient) csrfHeader() map[string]string {
	return map[string]string{"X-CSRF-Token": c.csrf}
}

// TestAPITracksLocal: pencarian mode lokal (FTS5) mengembalikan bentuk field
// yang sama persis dengan /search BitChord.
func TestAPITracksLocal(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
	})
	if _, err := store.UpsertTrack(h.db, store.Track{
		Path:        "Tulus/Kelana.flac",
		Title:       "Kelana",
		Artist:      "Tulus",
		Album:       "Monokrom",
		DurationMS:  215400,
		Codec:       "flac",
		ContentHash: "hash-kelana",
	}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		Path:        "Tulus/Ruang.m4a",
		Title:       "Ruang Sendiri",
		Artist:      "Tulus",
		Album:       "Monokrom",
		DurationMS:  270000,
		Codec:       "aac",
		ContentHash: "hash-ruang",
	}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}

	// Tanpa sesi → 401.
	anon := newAPIClient(t, h)
	resp, _ := anon.do(http.MethodGet, "/api/v1/tracks?q=tulus", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tanpa sesi = %d, mau 401", resp.StatusCode)
	}

	h.newMember("bunda", "rahasia-bunda")
	member := newAPIClient(t, h)
	member.login("bunda", "rahasia-bunda")

	// q kosong → 400.
	resp, _ = member.do(http.MethodGet, "/api/v1/tracks?q=", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("q kosong = %d, mau 400", resp.StatusCode)
	}

	// Pencarian dengan limit=1.
	resp, body := member.do(http.MethodGet, "/api/v1/tracks?q=tulus&limit=1", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search lokal = %d %s", resp.StatusCode, body)
	}
	var got struct {
		Tracks []map[string]any `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Tracks) != 1 {
		t.Fatalf("len(tracks) = %d, mau 1", len(got.Tracks))
	}
	for _, field := range []string{"id", "title", "artist", "album", "duration", "artworkURL", "format", "audioQuality", "isrc"} {
		if _, ok := got.Tracks[0][field]; !ok {
			t.Errorf("field %q hilang dari hasil track", field)
		}
	}

	// Pencarian penuh memeriksa format & audioQuality.
	resp, body = member.do(http.MethodGet, "/api/v1/tracks?q=ruang", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search aac = %d", resp.StatusCode)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Tracks) != 1 || got.Tracks[0]["format"] != "mp4" || got.Tracks[0]["audioQuality"] != "HIGH" {
		t.Fatalf("hasil aac tidak cocok: %+v", got.Tracks)
	}
}

// TestAPIKeysRoleMatrixAndCSRF: menguji matriks peran (owner vs member), 404
// lintas user pada revoke, validasi PATCH, dan kewajiban X-CSRF-Token.
func TestAPIKeysRoleMatrixAndCSRF(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	h.newMember("kakak", "rahasia-kakak")

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	bunda := newAPIClient(t, h)
	bunda.login("bunda", "rahasia-bunda")
	kakak := newAPIClient(t, h)
	kakak.login("kakak", "rahasia-kakak")

	// Mutasi tanpa CSRF → 403.
	resp, _ := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "HP Bunda"}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST keys tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Mutasi dengan CSRF salah → 403.
	resp, _ = bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "HP Bunda"},
		map[string]string{"X-CSRF-Token": "bukan-token"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST keys CSRF salah = %d, mau 403", resp.StatusCode)
	}

	// Member mencoba override unlimited → 403.
	resp, _ = bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Curang", "unlimited": true}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member unlimited = %d, mau 403", resp.StatusCode)
	}

	// Bunda membuat key miliknya.
	resp, body := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "HP Bunda"}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("bunda buat key = %d %s", resp.StatusCode, body)
	}
	var createdBunda struct {
		Key struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			UserID *int64 `json:"user_id"`
		} `json:"key"`
		Plain string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(body), &createdBunda); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if !strings.HasPrefix(createdBunda.Plain, store.KeyPrefix) || createdBunda.Key.UserID == nil {
		t.Fatalf("key baru tidak valid: %+v", createdBunda)
	}

	// Kakak membuat key miliknya.
	resp, body = kakak.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Laptop Kakak"}, kakak.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("kakak buat key = %d %s", resp.StatusCode, body)
	}
	var createdKakak struct {
		Key struct {
			ID int64 `json:"id"`
		} `json:"key"`
	}
	_ = json.Unmarshal([]byte(body), &createdKakak)

	// Owner membuat key dengan override kuota.
	resp, body = owner.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Speaker Ruang",
		"daily_tracks": 8,
		"daily_gb":     1.5,
		"slots":        2,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("owner buat key = %d %s", resp.StatusCode, body)
	}

	// GET /api/v1/keys: member hanya melihat miliknya (1), owner melihat semua (3).
	resp, body = bunda.do(http.MethodGet, "/api/v1/keys", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bunda list = %d", resp.StatusCode)
	}
	var listResp struct {
		Keys  []map[string]any `json:"keys"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal([]byte(body), &listResp)
	if len(listResp.Keys) != 1 || listResp.Keys[0]["name"] != "HP Bunda" {
		t.Fatalf("bunda melihat key yang salah: %+v", listResp.Keys)
	}

	resp, body = owner.do(http.MethodGet, "/api/v1/keys", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner list = %d", resp.StatusCode)
	}
	_ = json.Unmarshal([]byte(body), &listResp)
	if listResp.Total != 3 {
		t.Fatalf("owner total = %d, mau 3", listResp.Total)
	}

	// Lintas user: kakak mencoba revoke key milik bunda → 404 (bukan 403!).
	resp, _ = kakak.do(http.MethodPost, fmt.Sprintf("/api/v1/keys/%d/revoke", createdBunda.Key.ID), nil, kakak.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("kakak revoke key bunda = %d, mau 404", resp.StatusCode)
	}
	// Revoke tanpa CSRF → 403.
	resp, _ = bunda.do(http.MethodPost, fmt.Sprintf("/api/v1/keys/%d/revoke", createdBunda.Key.ID), nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("revoke tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Bunda revoke key sendiri → 200.
	resp, body = bunda.do(http.MethodPost, fmt.Sprintf("/api/v1/keys/%d/revoke", createdBunda.Key.ID), nil, bunda.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"revoked":true`) {
		t.Fatalf("bunda revoke sendiri = %d %s", resp.StatusCode, body)
	}

	// Member mencoba PATCH → 403.
	resp, _ = bunda.do(http.MethodPatch, fmt.Sprintf("/api/v1/keys/%d", createdBunda.Key.ID),
		map[string]any{"note": "Diubah"}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member PATCH = %d, mau 403", resp.StatusCode)
	}

	// Owner PATCH note, status=aktif (pulihkan), days, daily_tracks, slots → 200.
	resp, body = owner.do(http.MethodPatch, fmt.Sprintf("/api/v1/keys/%d", createdBunda.Key.ID), map[string]any{
		"note":         "HP Bunda Baru",
		"status":       "aktif",
		"days":         14,
		"daily_tracks": 9,
		"slots":        3,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner PATCH = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"name":"HP Bunda Baru"`) || !strings.Contains(body, `"revoked":false`) {
		t.Fatalf("hasil PATCH tidak cocok: %s", body)
	}

	// Owner PATCH daily_gb melebihi budget (2 GB di harness) → 400.
	resp, _ = owner.do(http.MethodPatch, fmt.Sprintf("/api/v1/keys/%d", createdBunda.Key.ID),
		map[string]any{"daily_gb": 5.0}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PATCH over-budget = %d, mau 400", resp.StatusCode)
	}

	// Owner DELETE key kakak → 200.
	resp, _ = owner.do(http.MethodDelete, fmt.Sprintf("/api/v1/keys/%d", createdKakak.Key.ID), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner DELETE = %d", resp.StatusCode)
	}
}

// TestAPIOwnerOnlyEndpoints: seluruh endpoint Fase 3 wajib menolak member (403)
// dan permintaan tanpa sesi (401).
func TestAPIOwnerOnlyEndpoints(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")

	anon := newAPIClient(t, h)
	member := newAPIClient(t, h)
	member.login("bunda", "rahasia-bunda")

	cases := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/users", nil},
		{http.MethodPost, "/api/v1/users", map[string]any{"username": "baru", "password": "password-kuat"}},
		{http.MethodPatch, "/api/v1/users/1", map[string]any{"disabled": true}},
		{http.MethodGet, "/api/v1/settings", nil},
		{http.MethodPut, "/api/v1/settings", map[string]any{}},
		{http.MethodGet, "/api/v1/stats", nil},
		{http.MethodGet, "/api/v1/events", nil},
	}

	for _, tc := range cases {
		resp, _ := anon.do(tc.method, tc.path, tc.body, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("anon %s %s = %d, mau 401", tc.method, tc.path, resp.StatusCode)
		}
		resp, _ = member.do(tc.method, tc.path, tc.body, member.csrfHeader())
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("member %s %s = %d, mau 403", tc.method, tc.path, resp.StatusCode)
		}
	}
}

// TestAPIUsersLifecycle: buat user, tolak duplikat 409, reset sandi memutus
// sesi lama, nonaktifkan memutus sesi, dan owner tidak boleh menonaktifkan diri.
func TestAPIUsersLifecycle(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Tanpa CSRF → 403.
	resp, _ := owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "adek", "password": "sandi-adek-1",
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST users tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Buat member baru.
	resp, body := owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "adek", "display": "Adek", "role": "member", "password": "sandi-adek-1",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST users = %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "argon2id") || strings.Contains(body, "password_hash") {
		t.Fatalf("hash sandi bocor ke JSON: %s", body)
	}
	var created struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal([]byte(body), &created)

	// Duplikat username (beda kapital) → 409.
	resp, _ = owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "ADEK", "password": "sandi-adek-1",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplikat user = %d, mau 409", resp.StatusCode)
	}

	// Member login lalu sandinya direset → sesi lamanya harus langsung berakhir.
	adek := newAPIClient(t, h)
	adek.login("adek", "sandi-adek-1")
	resp, _ = owner.do(http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", created.User.ID),
		map[string]any{"password": "sandi-adek-2"}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset sandi = %d", resp.StatusCode)
	}
	resp, _ = adek.do(http.MethodGet, "/api/v1/keys", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sesi lama setelah reset = %d, mau 401", resp.StatusCode)
	}

	// Login ulang dengan sandi baru berhasil, lalu dinonaktifkan → sesi mati & tidak bisa login.
	adek.login("adek", "sandi-adek-2")
	resp, body = owner.do(http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", created.User.ID),
		map[string]any{"disabled": true}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"disabled":true`) {
		t.Fatalf("nonaktifkan user = %d %s", resp.StatusCode, body)
	}
	resp, _ = adek.do(http.MethodGet, "/api/v1/keys", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sesi setelah nonaktif = %d, mau 401", resp.StatusCode)
	}

	// Owner tidak boleh menonaktifkan dirinya sendiri.
	resp, body = owner.do(http.MethodGet, "/api/v1/users", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET users = %d", resp.StatusCode)
	}
	var list struct {
		SelfID int64 `json:"self_id"`
	}
	_ = json.Unmarshal([]byte(body), &list)
	resp, _ = owner.do(http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", list.SelfID),
		map[string]any{"disabled": true}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("nonaktifkan diri sendiri = %d, mau 400", resp.StatusCode)
	}
}

// TestAPISettingsValidation: PUT /api/v1/settings menerapkan validasi yang sama
// dengan form SSR dan tidak mengubah nilai lama bila ada satu field tidak sah.
func TestAPISettingsValidation(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	valid := func() map[string]any {
		return map[string]any{
			"durasi_maksimal_key": 21,
			"kuota_per_ip":        90,
			"kuota_maks_per_key":  45,
			"budget_harian":       15,
			"stream_bersamaan":    4,
			"buat_key_per_jam":    8,
		}
	}

	// Tanpa CSRF → 403.
	resp, _ := owner.do(http.MethodPut, "/api/v1/settings", valid(), nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("PUT settings tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Durasi > 30 → 400 dan nilai lama tidak berubah.
	bad := valid()
	bad["durasi_maksimal_key"] = 31
	resp, body := owner.do(http.MethodPut, "/api/v1/settings", bad, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"field":"durasi_maksimal_key"`) {
		t.Fatalf("durasi > 30 = %d %s", resp.StatusCode, body)
	}

	// Nilai 0 → 400.
	bad = valid()
	bad["kuota_per_ip"] = 0
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", bad, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"field":"kuota_per_ip"`) {
		t.Fatalf("kuota 0 = %d %s", resp.StatusCode, body)
	}

	// Field kurang → 400.
	incomplete := valid()
	delete(incomplete, "budget_harian")
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", incomplete, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"field":"budget_harian"`) {
		t.Fatalf("field kurang = %d %s", resp.StatusCode, body)
	}

	// Pastikan nilai lama (dari harness: 30, 7, ...) masih utuh.
	resp, body = owner.do(http.MethodGet, "/api/v1/settings", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"durasi_maksimal_key":30`) {
		t.Fatalf("nilai lama berubah setelah ditolak: %s", body)
	}

	// Simpan nilai sah → 200 & tersimpan.
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", valid(), owner.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"durasi_maksimal_key":21`) || !strings.Contains(body, `"kuota_per_ip":90`) {
		t.Fatalf("PUT settings sah = %d %s", resp.StatusCode, body)
	}
}

func TestAPITierTemplatesAndAdminAvatarURL(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	memberPw := strings.Join([]string{"tier", "member", "pw"}, "-")
	mUser := h.newMember("tiertest", memberPw)
	member := newAPIClient(t, h)
	member.login("tiertest", memberPw)

	// Set avatar untuk member dan pastikan GET /api/v1/users memuat avatar_url.
	png := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	if err := store.SetUserAvatar(h.db, mUser.ID, "image/png", png); err != nil {
		t.Fatalf("set avatar: %v", err)
	}
	resp, body := owner.do(http.MethodGet, "/api/v1/users", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "/api/v1/users/"+strconv.FormatInt(mUser.ID, 10)+"/avatar?v=") {
		t.Fatalf("GET /api/v1/users harus memuat avatar_url member: %d %s", resp.StatusCode, body)
	}

	// GET /api/v1/settings menyertakan tier_templates default.
	resp, body = owner.do(http.MethodGet, "/api/v1/settings", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"tier_templates"`) || !strings.Contains(body, `"vault_quota_gb":10`) {
		t.Fatalf("GET settings tier_templates = %d %s", resp.StatusCode, body)
	}

	// Validasi batas template tier → 400.
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", map[string]any{
		"durasi_maksimal_key": 30,
		"kuota_per_ip":        120,
		"kuota_maks_per_key":  60,
		"budget_harian":       20,
		"stream_bersamaan":    3,
		"buat_key_per_jam":    5,
		"tier_templates": map[string]any{
			"free": map[string]any{"key_days": 99},
		},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"tier_templates.free.key_days"`) {
		t.Fatalf("bad tier template = %d %s, mau 400", resp.StatusCode, body)
	}

	// Simpan template kustom untuk free dan pro.
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", map[string]any{
		"durasi_maksimal_key": 30,
		"kuota_per_ip":        120,
		"kuota_maks_per_key":  60,
		"budget_harian":       20,
		"stream_bersamaan":    3,
		"buat_key_per_jam":    5,
		"tier_templates": map[string]any{
			"free": map[string]any{
				"key_days":       5,
				"daily_tracks":   12,
				"daily_mb":       512,
				"slots":          1,
				"unlimited":      false,
				"vault_quota_gb": 2,
				"byo_enabled":    false,
			},
			"pro": map[string]any{
				"key_days":       14,
				"daily_tracks":   40,
				"daily_mb":       4096,
				"slots":          2,
				"unlimited":      false,
				"vault_quota_gb": 15,
				"byo_enabled":    true,
			},
			"premium": map[string]any{
				"key_days":       30,
				"daily_tracks":   0,
				"daily_mb":       0,
				"slots":          0,
				"unlimited":      true,
				"vault_quota_gb": 50,
				"byo_enabled":    true,
			},
		},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT tier templates = %d %s", resp.StatusCode, body)
	}

	// Member (free) membuat key → otomatis ikut template free.
	resp, body = member.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Free Auto"}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("member free create key = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"days_total":5`) || !strings.Contains(body, `"daily_tracks":12`) || !strings.Contains(body, `"daily_mb":512`) || !strings.Contains(body, `"slots":1`) {
		t.Fatalf("key free tidak mengikuti template: %s", body)
	}

	// Naikkan tier member ke pro → key baru otomatis ikut template pro.
	pro := store.TierPro
	if err := store.UpdateUserQuota(h.db, mUser.ID, store.UserQuotaPatch{Tier: &pro}); err != nil {
		t.Fatalf("update tier pro: %v", err)
	}
	resp, body = member.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Pro Auto"}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("member pro create key = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"days_total":14`) || !strings.Contains(body, `"daily_tracks":40`) || !strings.Contains(body, `"daily_mb":4096`) || !strings.Contains(body, `"slots":2`) {
		t.Fatalf("key pro tidak mengikuti template: %s", body)
	}

	// Owner membuat key dengan tier="premium" → otomatis unlimited=true.
	resp, body = owner.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Prem Tpl", "tier": "premium"}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"unlimited":true`) {
		t.Fatalf("owner create key with tier=premium = %d %s", resp.StatusCode, body)
	}

	// Owner mematikan unlimited secara eksplisit saat memakai tier="premium" → unlimited=false.
	resp, body = owner.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Prem Limited", "tier": "premium", "unlimited": false}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"unlimited":false`) {
		t.Fatalf("owner create key with tier=premium unlimited=false = %d %s", resp.StatusCode, body)
	}

	// Owner mengirim 0 secara eksplisit pada tier="pro" → menghapus override template agar ikut batas global.
	resp, body = owner.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"name":         "Pro Global",
		"tier":         "pro",
		"daily_tracks": 0,
		"daily_mb":     0,
		"slots":        0,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("owner create key with pro zero overrides = %d %s", resp.StatusCode, body)
	}
	var zeroKeyResp struct {
		Key struct {
			DailyTracks *int `json:"daily_tracks"`
			DailyMB     *int `json:"daily_mb"`
			Slots       *int `json:"slots"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &zeroKeyResp); err != nil {
		t.Fatalf("decode pro zero key: %v", err)
	}
	if zeroKeyResp.Key.DailyTracks != nil || zeroKeyResp.Key.DailyMB != nil || zeroKeyResp.Key.Slots != nil {
		t.Fatalf("override 0 tidak menghapus batas template pro: %+v", zeroKeyResp.Key)
	}

	// Member premium tetap tidak boleh mendapat unlimited=true walau template premium bernilai unlimited=true.
	premium := store.TierPremium
	if err := store.UpdateUserQuota(h.db, mUser.ID, store.UserQuotaPatch{Tier: &premium}); err != nil {
		t.Fatalf("update tier premium: %v", err)
	}
	resp, body = member.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Prem Member"}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"unlimited":false`) {
		t.Fatalf("member premium tidak boleh unlimited: %d %s", resp.StatusCode, body)
	}

	// Akun baru lewat admin API otomatis memakai vault_quota_gb template free (2 GiB).
	resp, body = owner.do(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "tpluser",
		"display":  "Tpl User",
		"role":     "member",
		"password": "password1234",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create tpluser = %d %s", resp.StatusCode, body)
	}
	var createdUserResp struct {
		User struct {
			ID                int64 `json:"id"`
			StorageQuotaBytes int64 `json:"storage_quota_bytes"`
			BYOStorageEnabled bool  `json:"byo_storage_enabled"`
			BYOActive         bool  `json:"byo_active"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &createdUserResp); err != nil {
		t.Fatalf("decode tpluser: %v", err)
	}
	if want := int64(2) << 30; createdUserResp.User.StorageQuotaBytes != want {
		t.Fatalf("kuota user baru = %d, mau %d (2 GiB)", createdUserResp.User.StorageQuotaBytes, want)
	}
	if createdUserResp.User.BYOStorageEnabled || createdUserResp.User.BYOActive {
		t.Fatalf("user free baru seharusnya BYO terkunci: %+v", createdUserResp.User)
	}

	// Buat satu key aktif + satu key kedaluwarsa untuk tpluser di tier free.
	tplClient := newAPIClient(t, h)
	tplClient.login("tpluser", "password1234")
	resp, body = tplClient.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Sync Key"}, tplClient.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("tpluser create key = %d %s", resp.StatusCode, body)
	}
	var tplKeyResp struct {
		Key struct {
			ID int64 `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &tplKeyResp); err != nil {
		t.Fatalf("decode tpluser key: %v", err)
	}
	resp, body = tplClient.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Expired Key"}, tplClient.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("tpluser create expired key = %d %s", resp.StatusCode, body)
	}
	var expiredKeyResp struct {
		Key struct {
			ID int64 `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &expiredKeyResp); err != nil {
		t.Fatalf("decode expired key: %v", err)
	}
	if _, err := h.db.Exec(`UPDATE keys SET expires_at = ? WHERE id = ?`, time.Now().Unix()-60, expiredKeyResp.Key.ID); err != nil {
		t.Fatalf("expire key: %v", err)
	}
	// Simulasikan unlock BYO sementara yang sudah kedaluwarsa sebelum naik tier.
	if _, err := h.db.Exec(`UPDATE users SET byo_expires_at = ? WHERE id = ?`, time.Now().Unix()-60, createdUserResp.User.ID); err != nil {
		t.Fatalf("set expired byo_expires_at: %v", err)
	}

	// Ubah tier tanpa kuota/BYO eksplisit → otomatis memakai template pro (15 GiB, BYO aktif & expiry dibersihkan)
	// sekaligus menyinkronkan batas key aktif milik member (tanpa menyentuh key kedaluwarsa).
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(createdUserResp.User.ID, 10)+"/quota", map[string]any{
		"tier": "pro",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch tier pro = %d %s", resp.StatusCode, body)
	}
	var patchedQuotaResp struct {
		User struct {
			StorageQuotaBytes int64  `json:"storage_quota_bytes"`
			BYOStorageEnabled bool   `json:"byo_storage_enabled"`
			BYOActive         bool   `json:"byo_active"`
			BYOExpiresAt      *int64 `json:"byo_expires_at"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &patchedQuotaResp); err != nil {
		t.Fatalf("decode patched quota: %v", err)
	}
	if want := int64(15) << 30; patchedQuotaResp.User.StorageQuotaBytes != want {
		t.Fatalf("kuota setelah naik pro = %d, mau %d (15 GiB)", patchedQuotaResp.User.StorageQuotaBytes, want)
	}
	if !patchedQuotaResp.User.BYOStorageEnabled || !patchedQuotaResp.User.BYOActive || patchedQuotaResp.User.BYOExpiresAt != nil {
		t.Fatalf("user pro seharusnya BYO aktif tanpa expiry lama: %+v", patchedQuotaResp.User)
	}
	syncedKey, err := store.FindByID(h.db, tplKeyResp.Key.ID)
	if err != nil {
		t.Fatalf("lookup synced key: %v", err)
	}
	if syncedKey.DailyTracks == nil || *syncedKey.DailyTracks != 40 ||
		syncedKey.DailyMB == nil || *syncedKey.DailyMB != 4096 ||
		syncedKey.Slots == nil || *syncedKey.Slots != 2 ||
		syncedKey.Unlimited {
		t.Fatalf("key aktif member tidak ikut tersinkron ke template pro: %+v", syncedKey)
	}
	expiredKey, err := store.FindByID(h.db, expiredKeyResp.Key.ID)
	if err != nil {
		t.Fatalf("lookup expired key: %v", err)
	}
	if expiredKey.DailyTracks == nil || *expiredKey.DailyTracks != 12 {
		t.Fatalf("key kedaluwarsa tidak boleh ikut diubah saat sinkron tier: %+v", expiredKey)
	}

	// Owner selalu bypass batas kuota Vault dan selalu memiliki BYO R2 aktif.
	resp, body = owner.do(http.MethodGet, "/api/v1/me/vault/quota", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"quota_unlimited":true`) || !strings.Contains(body, `"byo_active":true`) {
		t.Fatalf("owner vault quota bypass tidak aktif: %d %s", resp.StatusCode, body)
	}

	// Ubah tier dengan kuota eksplisit → pertahankan kuota eksplisit (3 GiB).
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(createdUserResp.User.ID, 10)+"/quota", map[string]any{
		"tier":             "premium",
		"storage_quota_gb": 3,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch tier premium explicit quota = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &patchedQuotaResp); err != nil {
		t.Fatalf("decode explicit quota: %v", err)
	}
	if want := int64(3) << 30; patchedQuotaResp.User.StorageQuotaBytes != want {
		t.Fatalf("kuota eksplisit berubah = %d, mau %d (3 GiB)", patchedQuotaResp.User.StorageQuotaBytes, want)
	}

	// Pendaftaran publik juga mengikuti vault_quota_gb template free (2 GiB).
	anon := newAPIClient(t, h)
	resp, body = anon.do(http.MethodPost, "/api/v1/register", map[string]any{
		"username":     "tplreg",
		"display_name": "Tpl Reg",
		"email":        "tplreg@example.test",
		"password":     "password1234",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("public register = %d %s", resp.StatusCode, body)
	}
	regUser, err := store.UserByName(h.db, "tplreg")
	if err != nil {
		t.Fatalf("lookup tplreg: %v", err)
	}
	if want := int64(2) << 30; regUser.StorageQuotaBytes != want {
		t.Fatalf("kuota user registrasi publik = %d, mau %d (2 GiB)", regUser.StorageQuotaBytes, want)
	}
}

// TestAPIStatsAndEvents: /api/v1/stats mengembalikan KPI+7 hari+top IP, dan
// /api/v1/events mengembalikan label manusia (bukan kode mentah).
func TestAPIStatsAndEvents(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Buat satu key supaya ada event "create" → label "Key dibuat".
	resp, _ := owner.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Stat Key"}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat key = %d", resp.StatusCode)
	}

	resp, body := owner.do(http.MethodGet, "/api/v1/stats", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET stats = %d %s", resp.StatusCode, body)
	}
	var stats struct {
		Keys struct {
			Total  int64 `json:"total"`
			Active int64 `json:"active"`
		} `json:"keys"`
		Series []map[string]any `json:"series"`
		TopIPs []map[string]any `json:"top_ips"`
		Uptime string           `json:"uptime"`
	}
	if err := json.Unmarshal([]byte(body), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.Keys.Total != 1 || stats.Keys.Active != 1 {
		t.Fatalf("keys stats = %+v, mau 1/1", stats.Keys)
	}
	if len(stats.Series) != 7 {
		t.Fatalf("len(series) = %d, mau 7", len(stats.Series))
	}
	if stats.TopIPs == nil || stats.Uptime == "" {
		t.Fatalf("top_ips/uptime kosong: %s", body)
	}

	resp, body = owner.do(http.MethodGet, "/api/v1/events?limit=5", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET events = %d %s", resp.StatusCode, body)
	}
	var evResp struct {
		Events []struct {
			Kind  string `json:"kind"`
			Actor string `json:"actor"`
		} `json:"events"`
	}
	if err := json.Unmarshal([]byte(body), &evResp); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if len(evResp.Events) == 0 {
		t.Fatal("events kosong, mau minimal 1")
	}
	if evResp.Events[0].Kind != "Key dibuat" {
		t.Fatalf("kind event terbaru = %q, mau label manusia 'Key dibuat'", evResp.Events[0].Kind)
	}
	if evResp.Events[0].Actor != testOwnerUsername {
		t.Fatalf("actor = %q, mau %q", evResp.Events[0].Actor, testOwnerUsername)
	}
}

func TestAPIStatsAndStorageR2Usage(t *testing.T) {
	h := newHarness(t)
	user, err := store.CreateUser(h.db, store.CreateUserInput{
		Username: "vault-user",
		Password: "password-vault-123",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	st, err := store.UpsertUserStorage(h.db, store.UserStorage{
		UserID:       user.ID,
		Label:        "User R2",
		Endpoint:     "https://acct.r2.cloudflarestorage.com",
		Bucket:       "user-bucket",
		AccessKeyEnc: []byte("enc-ak"),
		SecretKeyEnc: []byte("enc-sk"),
	})
	if err != nil {
		t.Fatalf("UpsertUserStorage: %v", err)
	}
	for _, tr := range []store.Track{
		{ID: "tr-api-g", Path: "Global/g.flac", Title: "G", Artist: "A", Codec: "flac", SizeBytes: 100 << 20, Scope: store.TrackScopeGlobal, ContentHash: "ag1"},
		{ID: "tr-api-v", Path: "vault/v.flac", Title: "V", Artist: "B", Codec: "flac", SizeBytes: 30 << 20, Scope: store.TrackScopePersonal, OwnerUserID: &user.ID, ContentHash: "av1"},
		{ID: "tr-api-b", Path: "byo/b.flac", Title: "B", Artist: "C", Codec: "flac", SizeBytes: 70 << 20, Scope: store.TrackScopePersonal, OwnerUserID: &user.ID, StorageID: &st.ID, ContentHash: "ab1"},
	} {
		if _, err := store.UpsertTrack(h.db, tr); err != nil {
			t.Fatalf("UpsertTrack %s: %v", tr.ID, err)
		}
	}

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	type r2Payload struct {
		Configured   bool  `json:"configured"`
		ServerBytes  int64 `json:"server_bytes"`
		ServerTracks int64 `json:"server_tracks"`
		GlobalBytes  int64 `json:"global_bytes"`
		GlobalTracks int64 `json:"global_tracks"`
		VaultBytes   int64 `json:"vault_bytes"`
		VaultTracks  int64 `json:"vault_tracks"`
		BYOBytes     int64 `json:"byo_bytes"`
		BYOTracks    int64 `json:"byo_tracks"`
	}
	check := func(name string, got r2Payload) {
		t.Helper()
		if got.ServerBytes != 130<<20 || got.ServerTracks != 2 ||
			got.GlobalBytes != 100<<20 || got.GlobalTracks != 1 ||
			got.VaultBytes != 30<<20 || got.VaultTracks != 1 ||
			got.BYOBytes != 70<<20 || got.BYOTracks != 1 {
			t.Fatalf("%s r2_storage = %+v, mau server=130MiB/2 global=100MiB/1 vault=30MiB/1 byo=70MiB/1", name, got)
		}
	}

	resp, body := owner.do(http.MethodGet, "/api/v1/stats", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET stats = %d %s", resp.StatusCode, body)
	}
	var stats struct {
		R2Storage r2Payload `json:"r2_storage"`
	}
	if err := json.Unmarshal([]byte(body), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	check("stats", stats.R2Storage)

	resp, body = owner.do(http.MethodGet, "/api/v1/storage", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET storage = %d %s", resp.StatusCode, body)
	}
	var storageResp struct {
		R2Storage r2Payload `json:"r2_storage"`
	}
	if err := json.Unmarshal([]byte(body), &storageResp); err != nil {
		t.Fatalf("decode storage: %v", err)
	}
	check("storage", storageResp.R2Storage)

	member := newAPIClient(t, h)
	member.login("vault-user", "password-vault-123")
	resp, _ = member.do(http.MethodGet, "/api/v1/stats", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET stats = %d, mau 403", resp.StatusCode)
	}
}

// ---- helper fixture Fase 4 (storage + job indeks) -------------------------

type apiMemReader struct{ *bytes.Reader }

func (apiMemReader) Close() error { return nil }

// apiFakeBucket menyimpan byte objek sungguhan di memori agar library.IndexObject
// benar-benar mem-parse tag FLAC dan memasukkan track ke SQLite.
type apiFakeBucket struct {
	mu       sync.Mutex
	page     storage.ListPage
	listFn   func(context.Context, string, string, string, int) (storage.ListPage, error)
	objects  map[string][]byte
	writable bool
	// gate opsional: bila non-nil, Open menunggu hingga channel ditutup.
	// Bila gateKey terisi, hanya key itu yang menunggu gate.
	gate    chan struct{}
	gateKey string
	// entered opsional: dikirim saat Open mencapai gate.
	entered chan struct{}
}

func (f *apiFakeBucket) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return "https://bucket.example/dl?sig=test", true, nil
}
func (f *apiFakeBucket) Head(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	if !ok {
		return 0, storage.ErrNotExist
	}
	return int64(len(b)), nil
}
func (f *apiFakeBucket) Open(_ context.Context, key string, _ int64) (io.ReadSeekCloser, error) {
	if f.gate != nil && (f.gateKey == "" || f.gateKey == key) {
		if f.entered != nil {
			select {
			case f.entered <- struct{}{}:
			default:
			}
		}
		<-f.gate
	}
	f.mu.Lock()
	b, ok := f.objects[key]
	f.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotExist
	}
	return apiMemReader{bytes.NewReader(b)}, nil
}
func (f *apiFakeBucket) Put(_ context.Context, key string, r io.Reader, _ int64, _, _ string) error {
	if !f.writable {
		return storage.ErrReadOnly
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	if f.objects == nil {
		f.objects = make(map[string][]byte)
	}
	f.objects[key] = data
	f.mu.Unlock()
	return nil
}
func (f *apiFakeBucket) Delete(_ context.Context, key string) error {
	if !f.writable {
		return storage.ErrReadOnly
	}
	f.mu.Lock()
	delete(f.objects, key)
	f.mu.Unlock()
	return nil
}
func (f *apiFakeBucket) Copy(_ context.Context, srcKey, dstKey string) error {
	if !f.writable {
		return storage.ErrReadOnly
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[srcKey]
	if !ok {
		return storage.ErrNotExist
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	f.objects[dstKey] = cp
	return nil
}
func (f *apiFakeBucket) List(ctx context.Context, prefix, delim, token string, max int) (storage.ListPage, error) {
	if f.listFn != nil {
		return f.listFn(ctx, prefix, delim, token, max)
	}
	return f.page, nil
}

// makeMinimalFLAC menyusun berkas FLAC sah minimal dengan tag TITLE + ARTIST.
func makeMinimalFLAC(t *testing.T, title, artist, tail string) []byte {
	t.Helper()
	si := make([]byte, 34)
	packed := uint64(44100)<<44 | uint64(1)<<41 | uint64(15)<<36 | uint64(44100*180)
	binary.BigEndian.PutUint64(si[10:18], packed)

	vendor := "banksal-test"
	comments := [][2]string{{"TITLE", title}, {"ARTIST", artist}, {"ALBUM", "Album Uji"}}
	vb := make([]byte, 0, 64)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	out := []byte("fLaC")
	out = append(out, 0x00, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	out = append(out, 0x84, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	return append(out, []byte(tail)...)
}

// TestAPIStorageListAndAuth: endpoint storage owner-only, menampilkan objek
// beserta filter status, dan melaporkan available=false bila tanpa R2.
func TestAPIStorageListAndAuth(t *testing.T) {
	// Tanpa R2 → available=false.
	hNoR2 := newHarness(t)
	hNoR2.newMember("bunda", "rahasia-bunda")
	ownerNoR2 := newAPIClient(t, hNoR2)
	ownerNoR2.login(testOwnerUsername, testAdminPassword)
	memberNoR2 := newAPIClient(t, hNoR2)
	memberNoR2.login("bunda", "rahasia-bunda")

	resp, _ := memberNoR2.do(http.MethodGet, "/api/v1/storage", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET storage = %d, mau 403", resp.StatusCode)
	}
	resp, body := ownerNoR2.do(http.MethodGet, "/api/v1/storage", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"available":false`) {
		t.Fatalf("tanpa R2 = %d %s", resp.StatusCode, body)
	}

	// Dengan R2: filter belum/sudah bekerja.
	bucket := &apiFakeBucket{
		page: storage.ListPage{
			Prefixes: []string{"Tulus/"},
			Objects: []storage.ObjectInfo{
				{Key: "belum.flac", Size: 2048},
				{Key: "sudah.flac", Size: 4096},
			},
		},
	}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	if _, err := store.UpsertTrack(h.db, store.Track{
		Path: "sudah.flac", Title: "Sudah", Artist: "Artis", Codec: "flac", ContentHash: "h1",
	}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	resp, body = owner.do(http.MethodGet, "/api/v1/storage?status=belum", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET storage = %d %s", resp.StatusCode, body)
	}
	var got struct {
		Available  bool `json:"available"`
		CountSudah int  `json:"count_sudah"`
		CountBelum int  `json:"count_belum"`
		Objects    []struct {
			Key       string `json:"key"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode storage: %v", err)
	}
	if !got.Available || got.CountSudah != 1 || got.CountBelum != 1 || len(got.Objects) != 1 || got.Objects[0].Key != "belum.flac" || got.Objects[0].SizeBytes != 2048 {
		t.Fatalf("hasil storage tidak cocok: %+v", got)
	}

	// Search by indexed title/artist/album works across folders.
	resp, body = owner.do(http.MethodGet, "/api/v1/storage?q=artis", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET storage search = %d %s", resp.StatusCode, body)
	}
	var searchGot struct {
		Folders []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"folders"`
		Objects []struct {
			Key string `json:"key"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &searchGot); err != nil {
		t.Fatalf("decode storage search: %v", err)
	}
	if len(searchGot.Folders) != 0 || len(searchGot.Objects) != 1 || searchGot.Objects[0].Key != "sudah.flac" {
		t.Fatalf("hasil storage search tidak cocok: %+v", searchGot)
	}
}

func TestAPIStorageSearchPrefixFolderAndCursor(t *testing.T) {
	objs := make([]storage.ObjectInfo, 0, 206)
	objs = append(objs,
		storage.ObjectInfo{Key: "Tulus/01.flac", Size: 1024},
		storage.ObjectInfo{Key: "Tulus/Monokrom/02.flac", Size: 2048},
	)
	for i := 0; i < 205; i++ {
		objs = append(objs, storage.ObjectInfo{
			Key:  fmt.Sprintf("Batch/song-%03d.flac", i),
			Size: 512,
		})
	}
	bucket := &apiFakeBucket{
		listFn: func(_ context.Context, prefix, _ string, _ string, _ int) (storage.ListPage, error) {
			var out []storage.ObjectInfo
			for _, o := range objs {
				if strings.HasPrefix(o.Key, prefix) {
					out = append(out, o)
				}
			}
			return storage.ListPage{Objects: out}, nil
		},
	}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Searching a folder's own name at root returns both its folder row and descendant files.
	resp, body := owner.do(http.MethodGet, "/api/v1/storage?q=tulus", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET root search = %d %s", resp.StatusCode, body)
	}
	var rootRes struct {
		Folders []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"folders"`
		Objects []struct {
			Key string `json:"key"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &rootRes); err != nil {
		t.Fatalf("decode root search: %v", err)
	}
	if len(rootRes.Folders) != 1 || rootRes.Folders[0].Path != "Tulus/" {
		t.Fatalf("expected Tulus/ folder row, got %+v", rootRes.Folders)
	}
	if len(rootRes.Objects) != 2 {
		t.Fatalf("expected 2 Tulus objects, got %+v", rootRes.Objects)
	}

	// Searching the current folder prefix must not match children whose relative names lack the query.
	resp, body = owner.do(http.MethodGet, "/api/v1/storage?prefix=Tulus/&q=tulus", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET prefixed search = %d %s", resp.StatusCode, body)
	}
	var pfxRes struct {
		Objects []struct {
			Key string `json:"key"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &pfxRes); err != nil {
		t.Fatalf("decode prefixed search: %v", err)
	}
	if len(pfxRes.Objects) != 0 {
		t.Fatalf("expected 0 objects when query matches only prefix, got %+v", pfxRes.Objects)
	}

	// Resuming across maxMatches=200 within one page must not drop or duplicate items.
	resp, body = owner.do(http.MethodGet, "/api/v1/storage?q=song-", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET search page 1 = %d %s", resp.StatusCode, body)
	}
	var p1 struct {
		Next      string `json:"next"`
		Truncated bool   `json:"truncated"`
		Objects   []struct {
			Key string `json:"key"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &p1); err != nil {
		t.Fatalf("decode search page 1: %v", err)
	}
	if !p1.Truncated || p1.Next == "" || len(p1.Objects) != 200 {
		t.Fatalf("expected truncated 200-item page with cursor, got truncated=%v next=%q len=%d", p1.Truncated, p1.Next, len(p1.Objects))
	}
	resp, body = owner.do(http.MethodGet, "/api/v1/storage?q=song-&after="+url.QueryEscape(p1.Next), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET search page 2 = %d %s", resp.StatusCode, body)
	}
	var p2 struct {
		Next      string `json:"next"`
		Truncated bool   `json:"truncated"`
		Objects   []struct {
			Key string `json:"key"`
		} `json:"objects"`
	}
	if err := json.Unmarshal([]byte(body), &p2); err != nil {
		t.Fatalf("decode search page 2: %v", err)
	}
	if p2.Truncated || p2.Next != "" || len(p2.Objects) != 5 {
		t.Fatalf("expected remaining 5 objects with no cursor, got truncated=%v next=%q len=%d", p2.Truncated, p2.Next, len(p2.Objects))
	}
	seen := make(map[string]struct{}, 205)
	for _, o := range append(p1.Objects, p2.Objects...) {
		seen[o.Key] = struct{}{}
	}
	if len(seen) != 205 {
		t.Fatalf("expected 205 unique search results across cursor pages, got %d", len(seen))
	}
}

// TestAPIStorageIndexJobPartialAndRetention: job 3 objek (2 berhasil, 1 gagal)
// berakhir dengan status "partial", kedua track sukses masuk katalog SQLite,
// dan job kedaluwarsa setelah 30 menit.
func TestAPIStorageIndexJobPartialAndRetention(t *testing.T) {
	f1 := makeMinimalFLAC(t, "Lagu Pertama", "Tulus", "audio-bytes-1")
	f2 := makeMinimalFLAC(t, "Lagu Kedua", "Tulus", "audio-bytes-2")
	bucket := &apiFakeBucket{
		page: storage.ListPage{
			Objects: []storage.ObjectInfo{
				{Key: "Tulus/01.flac", Size: int64(len(f1))},
				{Key: "Tulus/rusak.flac", Size: 12},
				{Key: "Tulus/02.flac", Size: int64(len(f2))},
			},
		},
		objects: map[string][]byte{
			"Tulus/01.flac":    f1,
			"Tulus/rusak.flac": []byte("bukan-flac!!"),
			"Tulus/02.flac":    f2,
		},
	}

	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Tanpa CSRF → 403.
	resp, _ := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"Tulus/01.flac"},
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("index tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Mulai job 3 objek → 202 Accepted.
	resp, body := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys":   []string{"Tulus/01.flac", "Tulus/rusak.flac", "Tulus/02.flac"},
		"prefix": "Tulus/",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST storage/index = %d %s", resp.StatusCode, body)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.JobID == "" {
		t.Fatalf("job_id tidak valid: %s", body)
	}

	// Poll sampai selesai.
	type jobSnap struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Total  int    `json:"total"`
		Done   int    `json:"done"`
		OK     int    `json:"ok"`
		Failed int    `json:"failed"`
		Items  []struct {
			Key     string `json:"key"`
			Status  string `json:"status"`
			TrackID string `json:"track_id"`
			Error   string `json:"error"`
		} `json:"items"`
	}
	var final jobSnap
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, body = owner.do(http.MethodGet, "/api/v1/storage/jobs/"+started.JobID, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET job = %d %s", resp.StatusCode, body)
		}
		if err := json.Unmarshal([]byte(body), &final); err != nil {
			t.Fatalf("decode job: %v", err)
		}
		if final.Status != "running" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if final.Status != "partial" {
		t.Fatalf("status akhir = %q, mau 'partial' (snap: %+v)", final.Status, final)
	}
	if final.Total != 3 || final.Done != 3 || final.OK != 2 || final.Failed != 1 {
		t.Fatalf("hitungan job salah: %+v", final)
	}
	if final.Items[0].Status != "ok" || final.Items[0].TrackID == "" ||
		final.Items[1].Status != "failed" || final.Items[1].Error == "" ||
		final.Items[2].Status != "ok" || final.Items[2].TrackID == "" {
		t.Fatalf("status item tidak cocok: %+v", final.Items)
	}

	// Kedua track sukses benar-benar masuk katalog SQLite.
	hits, err := store.SearchTracks(h.db, "tulus", 10)
	if err != nil || len(hits) != 2 {
		t.Fatalf("SearchTracks = %d (err=%v), mau 2 track berhasil", len(hits), err)
	}

	// Retensi 30 menit: setelah 31 menit, job dibersihkan dan dijawab 404.
	h.clock.Advance(31 * time.Minute)
	resp, _ = owner.do(http.MethodGet, "/api/v1/storage/jobs/"+started.JobID, nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("job setelah 31 menit = %d, mau 404", resp.StatusCode)
	}
}

// TestAPIStorageIndexOneActiveJobPerSession: satu sesi tidak boleh menjalankan
// dua job indeks secara bersamaan (409 Conflict).
func TestAPIStorageIndexOneActiveJobPerSession(t *testing.T) {
	f1 := makeMinimalFLAC(t, "Lagu Gate", "Artis", "gate-bytes")
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	bucket := &apiFakeBucket{
		objects: map[string][]byte{"gate.flac": f1},
		gate:    gate,
		entered: entered,
	}

	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	resp, body := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"gate.flac"},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("job pertama = %d %s", resp.StatusCode, body)
	}
	var first struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &first)

	// Tunggu worker benar-benar masuk Open (status running).
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("worker tidak mulai tepat waktu")
	}

	// Sesi yang sama memulai job kedua → 409 Conflict dengan job_id yang sedang berjalan.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"gate.flac"},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, first.JobID) {
		close(gate)
		t.Fatalf("job kedua saat aktif = %d %s, mau 409 + job_id", resp.StatusCode, body)
	}

	// Buka gate dan tunggu job pertama selesai agar cleanup DB tidak balapan.
	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, b := owner.do(http.MethodGet, "/api/v1/storage/jobs/"+first.JobID, nil, nil)
		if strings.Contains(b, `"status":"done"`) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("job pertama tidak kunjung selesai setelah gate dibuka")
}

// TestAPIStorageJobsCurrent: GET /api/v1/storage/jobs mengembalikan job aktif
// atau terakhir milik sesi agar frontend dapat memulihkan progres lintas halaman.
func TestAPIStorageJobsCurrent(t *testing.T) {
	f1 := makeMinimalFLAC(t, "Lagu Pulih", "Artis", "pulih-bytes")
	bucket := &apiFakeBucket{objects: map[string][]byte{"pulih.flac": f1}}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	resp, body := owner.do(http.MethodGet, "/api/v1/storage/jobs", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"job":null`) {
		t.Fatalf("awal GET jobs = %d %s", resp.StatusCode, body)
	}

	resp, body = owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"pulih.flac"},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start job = %d %s", resp.StatusCode, body)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &started)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, body = owner.do(http.MethodGet, "/api/v1/storage/jobs", nil, nil)
		if resp.StatusCode == http.StatusOK && strings.Contains(body, started.JobID) && strings.Contains(body, `"status":"done"`) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("GET /api/v1/storage/jobs tidak mengembalikan job selesai: %s", body)
}

// TestAPILoginLockout: 5 percobaan gagal mengunci IP (429 + Retry-After),
// sandi benar tetap ditolak selama terkunci, lalu pulih setelah 15 menit.
func TestAPILoginLockout(t *testing.T) {
	h := newHarness(t)
	cli := newAPIClient(t, h)

	wrongInput := strings.Repeat("z", 12)
	for i := 0; i < 5; i++ {
		resp, _ := cli.do(http.MethodPost, "/api/v1/session", map[string]string{
			"username": testOwnerUsername,
			"password": wrongInput,
		}, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("gagal ke-%d = %d, mau 401", i+1, resp.StatusCode)
		}
	}

	// Sandi benar sekalipun ditolak 429 + Retry-After selama terkunci.
	resp, _ := cli.do(http.MethodPost, "/api/v1/session", map[string]string{
		"username": testOwnerUsername,
		"password": testAdminPassword,
	}, nil)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("terkunci = %d (Retry-After=%q), mau 429 + Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}

	// Majukan jam 16 menit → login kembali berhasil.
	h.clock.Advance(16 * time.Minute)
	cli.login(testOwnerUsername, testAdminPassword)
}

// TestAPIMemberCreateRateLimit: percobaan tidak sah tidak memakan kuota buat key;
// melewati batas buat_key_per_jam dijawab 429 + Retry-After.
func TestAPIMemberCreateRateLimit(t *testing.T) {
	h := newHarness(t) // KeyCreatePerHour = 5
	h.newMember("bunda", "rahasia-bunda")
	bunda := newAPIClient(t, h)
	bunda.login("bunda", "rahasia-bunda")

	// 5 input tidak valid (nama kosong) tidak memakan jatah.
	for i := 0; i < 5; i++ {
		resp, _ := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": ""}, bunda.csrfHeader())
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid ke-%d = %d, mau 400", i+1, resp.StatusCode)
		}
	}

	// 5 pembuatan sah berhasil, ke-6 ditolak 429.
	for i := 0; i < 5; i++ {
		resp, body := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": fmt.Sprintf("Key %d", i+1)}, bunda.csrfHeader())
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("buat ke-%d = %d %s, mau 201", i+1, resp.StatusCode, body)
		}
	}
	resp, _ := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Key 6"}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("buat ke-6 = %d (Retry-After=%q), mau 429", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

// TestAPIKeyWorksWithAddon: key yang dibuat lewat /api/v1/keys sah di listener
// addon dari IP mana pun, sementara key lama ber-ip_hash tetap dibatasi IP-nya.
func TestAPIKeyWorksWithAddon(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	bunda := newAPIClient(t, h)
	bunda.login("bunda", "rahasia-bunda")

	resp, body := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Multi IP"}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat key = %d %s", resp.StatusCode, body)
	}
	var created struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &created)
	row, err := store.FindByKey(h.db, created.Plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}

	manifest := func(ip string) int {
		req := httptest.NewRequest(http.MethodGet, "/"+created.Plain+"/manifest.json", nil)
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

	if _, err := h.db.Exec(`UPDATE keys SET ip_hash = ? WHERE id = ?`, h.ipHashFor("198.51.100.10"), row.ID); err != nil {
		t.Fatalf("UPDATE ip_hash: %v", err)
	}
	store.InvalidateKeys()
	if code := manifest("198.51.100.10"); code != http.StatusOK {
		t.Fatalf("manifest IP tercatat = %d, mau 200", code)
	}
	if code := manifest("203.0.113.20"); code != http.StatusNotFound {
		t.Fatalf("manifest IP lain = %d, mau 404", code)
	}
}

// TestAPIStatus: endpoint publik /api/status untuk BitChord tetap utuh.
func TestAPIStatus(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	bunda := newAPIClient(t, h)
	bunda.login("bunda", "rahasia-bunda")

	resp, body := bunda.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Status Key"}, bunda.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat key = %d", resp.StatusCode)
	}
	var created struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &created)
	row, err := store.FindByKey(h.db, created.Plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}

	day := config.WIBDay(h.clock.Now())
	ipHash := h.ipHashFor("127.0.0.1")
	_ = store.AddUsageIP(h.db, day, ipHash, 1500, 3)
	_ = store.AddUsage(h.db, row.ID, day, 1500, 3)

	resp, body = doJSON(t, h, http.MethodGet, "/api/status?key="+created.Plain, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("api/status = %d, mau 200", resp.StatusCode)
	}
	got := decodeJSONMap(t, body)
	if got["valid"] != true || got["status"] != "aktif" || got["note"] != "Status Key" || got["tracks_today"] != float64(3) {
		t.Fatalf("api/status = %v", got)
	}
	if strings.Contains(body, row.Hash) {
		t.Fatal("api/status membocorkan hash")
	}

	resp, body = doJSON(t, h, http.MethodGet, "/api/status?key=bd_live_asing", nil, nil)
	if resp.StatusCode != http.StatusOK || decodeJSONMap(t, body)["valid"] != false {
		t.Fatalf("key asing = %d %s", resp.StatusCode, body)
	}
}

// TestAPIStatusRateLimited: batas 10 permintaan/menit/IP di /api/status.
func TestAPIStatusRateLimited(t *testing.T) {
	h := newHarness(t)
	for i := 1; i <= 10; i++ {
		resp, _ := doJSON(t, h, http.MethodGet, "/api/status?key=bd_live_asing", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ke-%d = %d, mau 200", i, resp.StatusCode)
		}
	}
	resp, body := doJSON(t, h, http.MethodGet, "/api/status?key=bd_live_asing", nil, nil)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("ke-11 = %d %s, mau 429 + Retry-After", resp.StatusCode, body)
	}
}

// TestHealthz: endpoint /healthz menjawab 200 JSON dengan status DB.
func TestHealthz(t *testing.T) {
	h := newHarness(t)
	resp, body := doJSON(t, h, http.MethodGet, "/healthz", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}
	got := decodeJSONMap(t, body)
	if got["ok"] != true || got["db"] != "ok" || got["version"] == "" || got["day"] == "" {
		t.Fatalf("healthz = %v", got)
	}
}

// TestUnknownPathsAre404: seluruh path tak dikenal dijawab 404 JSON (bukan 405/HTML).
func TestUnknownPathsAre404(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/tidak-ada"},
		{http.MethodPost, "/tidak-ada"},
		{http.MethodGet, "/api/v1/tidak-ada"},
		{http.MethodGet, "/masuk"},
		{http.MethodGet, "/login"},
	} {
		resp, body := doJSON(t, h, tc.method, tc.path, nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s %s = %d, mau 404", tc.method, tc.path, resp.StatusCode)
		}
		if got := decodeJSONMap(t, body); got["error"] != "not found" {
			t.Fatalf("%s %s body = %v, mau JSON not found", tc.method, tc.path, got)
		}
	}
}

// TestAPIStorageIndexJobCancelAndProgress: progres persen realtime terhitung
// saat job berjalan, cancel butuh CSRF, menghentikan sisa antrean, mempertahankan
// track yang sudah masuk, dan langsung membebaskan slot sesi untuk job baru.
func TestAPIStorageIndexJobCancelAndProgress(t *testing.T) {
	f1 := makeMinimalFLAC(t, "Lagu Selesai", "Tulus", "bytes-satu")
	f2 := makeMinimalFLAC(t, "Lagu Ditahan", "Tulus", "bytes-dua")
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	bucket := &apiFakeBucket{
		objects: map[string][]byte{
			"01.flac": f1,
			"02.flac": f2,
		},
		gate:    gate,
		gateKey: "02.flac",
		entered: entered,
	}

	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	resp, body := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"01.flac", "02.flac"},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start = %d %s", resp.StatusCode, body)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &started)

	// Tunggu berkas pertama selesai dan berkas kedua tertahan di gate.
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(gate)
		t.Fatal("berkas kedua tidak masuk gate tepat waktu")
	}

	resp, body = owner.do(http.MethodGet, "/api/v1/storage/jobs/"+started.JobID, nil, nil)
	if resp.StatusCode != http.StatusOK {
		close(gate)
		t.Fatalf("GET job = %d %s", resp.StatusCode, body)
	}
	var mid struct {
		Status  string `json:"status"`
		Percent int    `json:"percent"`
		Done    int    `json:"done"`
		OK      int    `json:"ok"`
	}
	_ = json.Unmarshal([]byte(body), &mid)
	if mid.Status != "running" || mid.Done != 1 || mid.OK != 1 || mid.Percent != 50 {
		close(gate)
		t.Fatalf("progres tengah = %+v, mau running/done=1/ok=1/percent=50", mid)
	}

	// Cancel tanpa CSRF → 403.
	resp, _ = owner.do(http.MethodPost, "/api/v1/storage/jobs/"+started.JobID+"/cancel", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		close(gate)
		t.Fatalf("cancel tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Cancel dengan CSRF → 200 status=canceled.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/jobs/"+started.JobID+"/cancel", nil, owner.csrfHeader())
	close(gate)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel = %d %s", resp.StatusCode, body)
	}
	var canceled struct {
		Status   string `json:"status"`
		OK       int    `json:"ok"`
		Canceled int    `json:"canceled"`
		Items    []struct {
			Key    string `json:"key"`
			Status string `json:"status"`
		} `json:"items"`
	}
	_ = json.Unmarshal([]byte(body), &canceled)
	if canceled.Status != "canceled" || canceled.OK != 1 || canceled.Canceled != 1 ||
		canceled.Items[0].Status != "ok" || canceled.Items[1].Status != "canceled" {
		t.Fatalf("hasil cancel tidak cocok: %+v", canceled)
	}

	// Track pertama yang sudah selesai tetap ada di katalog SQLite.
	hits, err := store.SearchTracks(h.db, "tulus", 10)
	if err != nil || len(hits) != 1 || hits[0].Path != "01.flac" {
		t.Fatalf("SearchTracks setelah cancel = %+v (err=%v), mau hanya 01.flac", hits, err)
	}

	// Sesi langsung bebas memulai job baru (tidak kena 409).
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{"01.flac"},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("job baru setelah cancel = %d %s, mau 202", resp.StatusCode, body)
	}
	var next struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &next)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, b := owner.do(http.MethodGet, "/api/v1/storage/jobs/"+next.JobID, nil, nil)
		if strings.Contains(b, `"status":"done"`) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("job kedua tidak kunjung selesai")
}

// makeRichFLAC menyusun FLAC lengkap dengan TITLE, ARTIST, ALBUM, ISRC, dan
// sampul JPEG tersemat untuk menguji unggah web + deteksi metadata otomatis.
func makeRichFLAC(t *testing.T, title, artist, album, isrc, tail string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 250, G: 45, B: 72, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	art := jpg.Bytes()

	const rate, channels, bits, seconds = 48000, 2, 24, 165
	si := make([]byte, 34)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 | uint64(rate*seconds)
	binary.BigEndian.PutUint64(si[10:18], packed)

	comments := [][2]string{
		{"TITLE", title},
		{"ARTIST", artist},
		{"ALBUM", album},
		{"ISRC", isrc},
	}
	vendor := "banksal-test"
	vb := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	pic := make([]byte, 0, 32+len("image/jpeg")+len(art))
	pic = binary.BigEndian.AppendUint32(pic, 3)
	pic = binary.BigEndian.AppendUint32(pic, uint32(len("image/jpeg")))
	pic = append(pic, "image/jpeg"...)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, uint32(len(art)))
	pic = append(pic, art...)

	out := []byte("fLaC")
	out = append(out, 0x00, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	out = append(out, 0x04, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	out = append(out, 0x86, byte(len(pic)>>16), byte(len(pic)>>8), byte(len(pic)))
	out = append(out, pic...)
	return append(out, []byte(tail)...)
}

// TestAPIStorageChunkedUploadAndAutoOrganize menguji alur lengkap unggah chunked:
// init → PUT chunk 1 & 2 → complete → simpan R2 berdasar Artis/Album → masuk
// katalog SQLite beserta sampul & ISRC, serta deteksi metadata di /api/v1/storage.
func TestAPIStorageChunkedUploadAndAutoOrganize(t *testing.T) {
	flacBytes := makeRichFLAC(t, "bye", "Ariana Grande", "eternal sunshine", "USUM72401001", strings.Repeat("audio", 500))
	bucket := &apiFakeBucket{
		writable: true,
		objects:  make(map[string][]byte),
	}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Ekstensi tidak didukung → 400.
	resp, _ := owner.do(http.MethodPost, "/api/v1/storage/uploads", map[string]any{
		"filename":   "lagu.mp3",
		"size_bytes": 1024,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ekstensi mp3 = %d, mau 400", resp.StatusCode)
	}

	// Mulai unggah dengan auto_organize=true.
	resp, body := owner.do(http.MethodPost, "/api/v1/storage/uploads", map[string]any{
		"filename":      "bye.flac",
		"size_bytes":    len(flacBytes),
		"prefix":        "",
		"auto_organize": true,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("init upload = %d %s", resp.StatusCode, body)
	}
	var initRes struct {
		UploadID  string `json:"upload_id"`
		ChunkSize int64  `json:"chunk_size"`
	}
	_ = json.Unmarshal([]byte(body), &initRes)
	if initRes.UploadID == "" || initRes.ChunkSize <= 0 {
		t.Fatalf("initRes tidak lengkap: %+v", initRes)
	}

	// Kirim 2 chunk biner.
	mid := len(flacBytes) / 2
	for _, part := range []struct {
		offset int
		chunk  []byte
	}{
		{0, flacBytes[:mid]},
		{mid, flacBytes[mid:]},
	} {
		req, err := http.NewRequest(http.MethodPut,
			fmt.Sprintf("%s/api/v1/storage/uploads/%s?offset=%d", owner.base, initRes.UploadID, part.offset),
			bytes.NewReader(part.chunk))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-CSRF-Token", owner.csrf)
		cresp, err := owner.client.Do(req)
		if err != nil {
			t.Fatalf("PUT chunk offset %d: %v", part.offset, err)
		}
		cb, _ := io.ReadAll(cresp.Body)
		cresp.Body.Close()
		if cresp.StatusCode != http.StatusOK {
			t.Fatalf("PUT chunk offset %d = %d %s", part.offset, cresp.StatusCode, cb)
		}
	}

	// Selesaikan unggahan → otomatis diunggah ke R2 & diindeks.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/uploads/"+initRes.UploadID+"/complete", nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete upload = %d %s", resp.StatusCode, body)
	}
	var done struct {
		Key     string `json:"key"`
		Outcome string `json:"outcome"`
		Track   struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Artist    string `json:"artist"`
			Album     string `json:"album"`
			CoverHash string `json:"cover_hash"`
			ISRC      string `json:"isrc"`
		} `json:"track"`
	}
	_ = json.Unmarshal([]byte(body), &done)

	const wantKey = "Ariana Grande/eternal sunshine/bye.flac"
	if done.Key != wantKey || done.Outcome != "baru" {
		t.Fatalf("complete = %+v, mau key=%q outcome=baru", done, wantKey)
	}
	if done.Track.Title != "bye" || done.Track.Artist != "Ariana Grande" || done.Track.Album != "eternal sunshine" {
		t.Fatalf("metadata track = %+v", done.Track)
	}
	if done.Track.CoverHash == "" || done.Track.ISRC != "USUM72401001" {
		t.Fatalf("cover/isrc tidak terisi: %+v", done.Track)
	}
	if !bytes.Equal(bucket.objects[wantKey], flacBytes) {
		t.Fatalf("byte di R2 tidak cocok untuk key %q", wantKey)
	}

	// GET /api/v1/storage harus menampilkan metadata tag untuk berkas terindeks
	// dan deteksi inferred untuk berkas yang belum terindeks.
	bucket.page = storage.ListPage{
		Objects: []storage.ObjectInfo{
			{Key: wantKey, Size: int64(len(flacBytes))},
			{Key: "Tulus/Manusia/01 - Tujuh Belas.flac", Size: 2048},
			{Key: "Ariana Grande - warm.flac", Size: 1024},
		},
	}
	resp, body = owner.do(http.MethodGet, "/api/v1/storage", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET storage = %d %s", resp.StatusCode, body)
	}
	var listed struct {
		Objects []struct {
			Key        string `json:"key"`
			Title      string `json:"title"`
			Artist     string `json:"artist"`
			Album      string `json:"album"`
			MetaSource string `json:"meta_source"`
			CoverHash  string `json:"cover_hash"`
		} `json:"objects"`
	}
	_ = json.Unmarshal([]byte(body), &listed)
	if len(listed.Objects) != 3 {
		t.Fatalf("objects = %d, mau 3", len(listed.Objects))
	}
	if listed.Objects[0].Artist != "Ariana Grande" || listed.Objects[0].Album != "eternal sunshine" ||
		listed.Objects[0].MetaSource != "tag" || listed.Objects[0].CoverHash == "" {
		t.Fatalf("objek terindeks = %+v", listed.Objects[0])
	}
	if listed.Objects[1].Artist != "Tulus" || listed.Objects[1].Album != "Manusia" ||
		listed.Objects[1].Title != "Tujuh Belas" || listed.Objects[1].MetaSource != "inferred" {
		t.Fatalf("objek folder inferred = %+v", listed.Objects[1])
	}
	if listed.Objects[2].Artist != "Ariana Grande" || listed.Objects[2].Title != "warm" ||
		listed.Objects[2].MetaSource != "inferred" {
		t.Fatalf("objek filename inferred = %+v", listed.Objects[2])
	}

	// Uji batal unggahan (DELETE /uploads/{id}) → 204.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/uploads", map[string]any{
		"filename":   "batal.flac",
		"size_bytes": 100,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("init batal = %d %s", resp.StatusCode, body)
	}
	var cancelInit struct {
		UploadID string `json:"upload_id"`
	}
	_ = json.Unmarshal([]byte(body), &cancelInit)
	resp, _ = owner.do(http.MethodDelete, "/api/v1/storage/uploads/"+cancelInit.UploadID, nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE upload = %d, mau 204", resp.StatusCode)
	}
}

// TestAPIStorageDeleteSingleAndBulk menguji penghapusan objek satuan & massal:
// - wajib owner + CSRF, menolak key dengan '..'
// - menghapus byte di R2 dan baris di SQLite
// - hanya memangkas sampul ketika tidak lagi dipakai track mana pun.
func TestAPIStorageDeleteSingleAndBulk(t *testing.T) {
	f1 := makeRichFLAC(t, "bye", "Ariana Grande", "eternal sunshine", "USUM72401001", "audio-satu")
	f2 := makeRichFLAC(t, "dandelion", "Ariana Grande", "eternal sunshine", "USUM72401002", "audio-dua")
	const (
		k1 = "Ariana Grande/eternal sunshine/bye.flac"
		k2 = "Ariana Grande/eternal sunshine/dandelion.flac"
	)
	bucket := &apiFakeBucket{
		writable: true,
		objects: map[string][]byte{
			k1: f1,
			k2: f2,
		},
	}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)

	// Indeks kedua berkas (keduanya berbagi 1 sampul yang sama).
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	resp, body := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{k1, k2},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("index start = %d %s", resp.StatusCode, body)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &started)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, jb := owner.do(http.MethodGet, "/api/v1/storage/jobs/"+started.JobID, nil, nil)
		if strings.Contains(jb, `"status":"done"`) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Tanpa CSRF → 403.
	resp, _ = owner.do(http.MethodPost, "/api/v1/storage/delete", map[string]any{"keys": []string{k1}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("delete tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Key memuat '..' → 400.
	resp, _ = owner.do(http.MethodPost, "/api/v1/storage/delete", map[string]any{"keys": []string{"../rahasia.flac"}}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("delete key traversal = %d, mau 400", resp.StatusCode)
	}

	// Hapus track pertama: R2 & SQLite terhapus, tapi sampul MASIH dipakai track kedua.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/delete", map[string]any{"keys": []string{k1}}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete #1 = %d %s", resp.StatusCode, body)
	}
	var del1 struct {
		Deleted      []string `json:"deleted"`
		DeletedCount int      `json:"deleted_count"`
		FailedCount  int      `json:"failed_count"`
		PrunedCovers int64    `json:"pruned_covers"`
	}
	_ = json.Unmarshal([]byte(body), &del1)
	if del1.DeletedCount != 1 || del1.FailedCount != 0 || del1.PrunedCovers != 0 {
		t.Fatalf("delete #1 = %+v, mau deleted=1 failed=0 pruned_covers=0", del1)
	}
	if _, stillInR2 := bucket.objects[k1]; stillInR2 {
		t.Fatalf("objek %q masih ada di R2 setelah dihapus", k1)
	}
	if hits, _ := store.SearchTracks(h.db, "ariana", 10); len(hits) != 1 || hits[0].Path != k2 {
		t.Fatalf("katalog setelah hapus #1 = %+v, mau tinggal %q", hits, k2)
	}

	// Hapus track kedua: R2 & SQLite kosong dan sampul yatim ikut dipangkas (pruned_covers=1).
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/delete", map[string]any{"keys": []string{k2}}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete #2 = %d %s", resp.StatusCode, body)
	}
	var del2 struct {
		DeletedCount int   `json:"deleted_count"`
		PrunedCovers int64 `json:"pruned_covers"`
	}
	_ = json.Unmarshal([]byte(body), &del2)
	if del2.DeletedCount != 1 || del2.PrunedCovers != 1 {
		t.Fatalf("delete #2 = %+v, mau deleted=1 pruned_covers=1", del2)
	}
	if len(bucket.objects) != 0 {
		t.Fatalf("masih ada sisa objek di R2: %d", len(bucket.objects))
	}
	if hits, _ := store.SearchTracks(h.db, "ariana", 10); len(hits) != 0 {
		t.Fatalf("katalog seharusnya kosong, dapat %d", len(hits))
	}
}

// TestAPIStorageAutoSyncOrganizeFolders menguji preview dan eksekusi auto-sync
// folder: file yang sebelumnya terindeks di akar bucket dipindahkan ke
// <Artis>/<Album>/<nama> via CopyObject+Delete, ID track & sampul tetap sama,
// dan preview berikutnya menunjukkan 0 pending.
func TestAPIStorageAutoSyncOrganizeFolders(t *testing.T) {
	f1 := makeRichFLAC(t, "bye", "Ariana Grande", "eternal sunshine", "USUM72401001", "sync-satu")
	f2 := makeRichFLAC(t, "dandelion", "Ariana Grande", "eternal sunshine", "USUM72401002", "sync-dua")
	const (
		flat1 = "Ariana Grande - bye.flac"
		flat2 = "Ariana Grande - dandelion.flac"
		want1 = "Ariana Grande/eternal sunshine/Ariana Grande - bye.flac"
		want2 = "Ariana Grande/eternal sunshine/Ariana Grande - dandelion.flac"
	)
	bucket := &apiFakeBucket{
		writable: true,
		objects: map[string][]byte{
			flat1: f1,
			flat2: f2,
		},
	}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-musik"
	}, bucket)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Indeks kedua berkas di akar bucket (kondisi sebelum fitur foldering ada).
	resp, body := owner.do(http.MethodPost, "/api/v1/storage/index", map[string]any{
		"keys": []string{flat1, flat2},
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("index = %d %s", resp.StatusCode, body)
	}
	var idxStart struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &idxStart)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, jb := owner.do(http.MethodGet, "/api/v1/storage/jobs/"+idxStart.JobID, nil, nil)
		if strings.Contains(jb, `"status":"done"`) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	beforeMeta, err := store.TracksMetaByPath(h.db, []string{flat1, flat2})
	if err != nil || len(beforeMeta) != 2 {
		t.Fatalf("beforeMeta = %d err=%v", len(beforeMeta), err)
	}
	origID1 := beforeMeta[flat1].ID
	origCover1 := beforeMeta[flat1].CoverHash

	// Preview GET /api/v1/storage/organize → 2 berkas pending.
	resp, body = owner.do(http.MethodGet, "/api/v1/storage/organize", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview = %d %s", resp.StatusCode, body)
	}
	var prev struct {
		TotalTracks      int `json:"total_tracks"`
		AlreadyOrganized int `json:"already_organized"`
		PendingCount     int `json:"pending_count"`
		Pending          []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"pending"`
	}
	_ = json.Unmarshal([]byte(body), &prev)
	if prev.TotalTracks != 2 || prev.AlreadyOrganized != 0 || prev.PendingCount != 2 {
		t.Fatalf("preview = %+v, mau total=2 already=0 pending=2", prev)
	}
	if prev.Pending[0].From != flat1 || prev.Pending[0].To != want1 {
		t.Fatalf("pending[0] = %+v, mau %q -> %q", prev.Pending[0], flat1, want1)
	}

	// Mulai tanpa CSRF → 403.
	resp, _ = owner.do(http.MethodPost, "/api/v1/storage/organize", map[string]any{}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("organize tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Mulai auto-sync → 202 job kind=organize.
	resp, body = owner.do(http.MethodPost, "/api/v1/storage/organize", map[string]any{}, owner.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("organize start = %d %s", resp.StatusCode, body)
	}
	var orgStart struct {
		JobID string `json:"job_id"`
		Job   struct {
			Kind string `json:"kind"`
		} `json:"job"`
	}
	_ = json.Unmarshal([]byte(body), &orgStart)
	if orgStart.Job.Kind != "organize" {
		t.Fatalf("job kind = %q, mau organize", orgStart.Job.Kind)
	}

	deadline = time.Now().Add(5 * time.Second)
	doneBody := ""
	for time.Now().Before(deadline) {
		_, jb := owner.do(http.MethodGet, "/api/v1/storage/jobs/"+orgStart.JobID, nil, nil)
		if strings.Contains(jb, `"status":"done"`) {
			doneBody = jb
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if doneBody == "" {
		t.Fatal("job auto-sync tidak selesai tepat waktu")
	}

	// File lama hilang di R2, file baru ada di folder Artis/Album.
	if _, oldExists := bucket.objects[flat1]; oldExists {
		t.Fatalf("key lama %q masih ada di R2", flat1)
	}
	if !bytes.Equal(bucket.objects[want1], f1) || !bytes.Equal(bucket.objects[want2], f2) {
		t.Fatalf("isi objek R2 setelah auto-sync tidak cocok")
	}

	// ID track & cover_hash di SQLite tetap utuh, path berubah ke folder baru.
	afterMeta, err := store.TracksMetaByPath(h.db, []string{want1, want2})
	if err != nil || len(afterMeta) != 2 {
		t.Fatalf("afterMeta = %d err=%v", len(afterMeta), err)
	}
	if afterMeta[want1].ID != origID1 || afterMeta[want1].CoverHash != origCover1 {
		t.Fatalf("ID atau cover berubah: got id=%q cover=%q, mau id=%q cover=%q",
			afterMeta[want1].ID, afterMeta[want1].CoverHash, origID1, origCover1)
	}

	// Preview ulang → 0 pending, 2 already_organized.
	resp, body = owner.do(http.MethodGet, "/api/v1/storage/organize", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview kedua = %d %s", resp.StatusCode, body)
	}
	_ = json.Unmarshal([]byte(body), &prev)
	if prev.PendingCount != 0 || prev.AlreadyOrganized != 2 {
		t.Fatalf("preview kedua = %+v, mau pending=0 already=2", prev)
	}
}
