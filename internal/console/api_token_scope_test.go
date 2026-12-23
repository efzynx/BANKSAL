package console_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func TestAPITokenAutoRevokeAndAdminScopeIsolation(t *testing.T) {
	h := newHarness(t)
	memberSecret := strings.Join([]string{"member", "scope", "test"}, "-")
	h.newMember("pendengar", memberSecret)

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	member := newAPIClient(t, h)
	member.login("pendengar", memberSecret)

	doBearer := func(token, method, path string, body any) (*http.Response, string) {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal: %v", err)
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
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.String()
	}

	// 1. Token player default tidak boleh mengakses endpoint admin meski milik owner.
	resp, body := owner.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "Desktop Player",
		"scopes": "player",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat player token owner = %d %s", resp.StatusCode, body)
	}
	var playerTok struct {
		Plain string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(body), &playerTok); err != nil {
		t.Fatalf("decode player token: %v", err)
	}

	for _, ep := range []string{"/api/v1/users", "/api/v1/settings", "/api/v1/stats"} {
		resp, body = doBearer(playerTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "insufficient scope") {
			t.Fatalf("player token GET %s = %d %s, mau 403 insufficient scope", ep, resp.StatusCode, body)
		}
	}

	// Token player ditolak 403 insufficient scope pada seluruh endpoint akun, key,
	// token, Vault-mutate, BYO, dan mutasi profil/email/sandi/avatar (termasuk rantai bind-email).
	resp, body = member.do(http.MethodPost, "/api/v1/keys", map[string]any{"note": "key member"}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat key member = %d %s", resp.StatusCode, body)
	}
	var memberKey struct {
		Key struct {
			ID int64 `json:"id"`
		} `json:"key"`
	}
	_ = json.Unmarshal([]byte(body), &memberKey)

	deniedCases := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/keys", nil},
		{http.MethodPost, "/api/v1/keys", map[string]any{"note": "override attempt", "unlimited": true}},
		{http.MethodPost, "/api/v1/keys/" + strconv.FormatInt(memberKey.Key.ID, 10) + "/revoke", nil},
		{http.MethodGet, "/api/v1/me/tokens", nil},
		{http.MethodPost, "/api/v1/me/tokens", map[string]any{"name": "Nested Player", "scopes": "player"}},
		{http.MethodPost, "/api/v1/me/tokens", map[string]any{"name": "Mixed Scope", "scopes": "player,admin", "password": testAdminPassword}},
		{http.MethodDelete, "/api/v1/me/tokens/fake-id", nil},
		{http.MethodGet, "/api/v1/me/subsonic-token", nil},
		{http.MethodPost, "/api/v1/me/subsonic-token", nil},
		{http.MethodDelete, "/api/v1/me/subsonic-token", nil},
		{http.MethodPost, "/api/v1/me/vault/uploads", map[string]any{"filename": "a.flac", "size_bytes": 100}},
		{http.MethodPost, "/api/v1/me/vault/delete", map[string]any{"track_ids": []string{"x"}}},
		{http.MethodPatch, "/api/v1/me/vault/visibility", map[string]any{"track_ids": []string{"x"}, "visibility": "private"}},
		{http.MethodPatch, "/api/v1/me/vault/tracks/x", map[string]any{"title": "hack"}},
		{http.MethodGet, "/api/v1/me/byo-storage", nil},
		{http.MethodPut, "/api/v1/me/byo-storage", map[string]any{"label": "r2"}},
		{http.MethodPatch, "/api/v1/me/profile", map[string]any{"bio": "nope"}},
		{http.MethodPatch, "/api/v1/me/username", map[string]any{"username": "baru"}},
		{http.MethodPost, "/api/v1/me/email/request", map[string]any{"email": "x@example.test"}},
		{http.MethodPost, "/api/v1/me/password", map[string]any{"new_password": "new-value-check"}},
		{http.MethodPut, "/api/v1/me/avatar", map[string]any{}},
		{http.MethodDelete, "/api/v1/me/avatar", nil},
	}
	for _, tc := range deniedCases {
		resp, body = doBearer(playerTok.Plain, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "insufficient scope") {
			t.Fatalf("player token %s %s = %d %s, mau 403 insufficient scope", tc.method, tc.path, resp.StatusCode, body)
		}
	}

	// Endpoint read-only yang dibutuhkan player tetap diizinkan (200).
	for _, ep := range []string{"/api/v1/me/profile", "/api/v1/me/vault/quota", "/api/v1/me/vault/tracks", "/api/v1/library/albums", "/api/v1/library/tracks", "/api/v1/me/stats"} {
		resp, body = doBearer(playerTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("player token GET %s = %d %s, mau 200", ep, resp.StatusCode, body)
		}
	}

	// Owner player token diperlakukan sebagai member (tier free) untuk kebijakan unduhan track global.
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:        "trk-scope-global-1",
		Path:      "global/scope.flac",
		Title:     "Scope Global",
		Artist:    "Artis",
		Codec:     "flac",
		SizeBytes: 100,
		Scope:     store.TrackScopeGlobal,
	}); err != nil {
		t.Fatalf("seed global track: %v", err)
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-1", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) || !strings.Contains(body, `"tier_upgrade_required"`) {
		t.Fatalf("owner player token harus tunduk kebijakan tier free: %d %s", resp.StatusCode, body)
	}

	// Scope tidak dikenal ditolak 400.
	resp, _ = owner.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "Bad Scope",
		"scopes": "superroot",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("scope tidak dikenal = %d, mau 400", resp.StatusCode)
	}

	// 2. Member tidak boleh menerbitkan token admin meski mengirim sandinya sendiri.
	resp, _ = member.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "Try Admin",
		"scopes":   "admin",
		"password": memberSecret,
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member mint admin token = %d, mau 403", resp.StatusCode)
	}

	// 3. Owner tidak boleh menaikkan player token ke admin tanpa password valid.
	resp, body = doBearer(playerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "No Password Admin",
		"scopes": "admin",
	})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "invalid current password") {
		t.Fatalf("admin token tanpa sandi = %d %s, mau 403 invalid current password", resp.StatusCode, body)
	}

	// 4. Owner dapat menerbitkan token admin dengan password valid, lalu memakainya.
	resp, body = doBearer(playerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "Desktop Admin",
		"scopes":   "admin",
		"password": testAdminPassword,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mint admin token = %d %s", resp.StatusCode, body)
	}
	var adminTok struct {
		Plain string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(body), &adminTok); err != nil {
		t.Fatalf("decode admin token: %v", err)
	}
	for _, ep := range []string{"/api/v1/users", "/api/v1/settings", "/api/v1/stats"} {
		resp, body = doBearer(adminTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin token GET %s = %d %s, mau 200", ep, resp.StatusCode, body)
		}
	}

	// 5. Logout (DELETE /api/v1/session) dengan Bearer token otomatis mencabut token tsb
	//    tanpa mencabut token lain milik akun yang sama.
	resp, body = doBearer(adminTok.Plain, http.MethodDelete, "/api/v1/session", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout admin token = %d %s", resp.StatusCode, body)
	}
	resp, _ = doBearer(adminTok.Plain, http.MethodGet, "/api/v1/users", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin token setelah logout = %d, mau 401", resp.StatusCode)
	}
	// Logout ganda tetap idempoten 200.
	resp, _ = doBearer(adminTok.Plain, http.MethodDelete, "/api/v1/session", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout ulang admin token = %d, mau 200", resp.StatusCode)
	}
	// Player token masih aktif sampai di-logout sendiri.
	resp, _ = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/me/profile", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("player token seharusnya tetap aktif = %d, mau 200", resp.StatusCode)
	}
	resp, _ = doBearer(playerTok.Plain, http.MethodDelete, "/api/v1/session", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout player token = %d, mau 200", resp.StatusCode)
	}
	resp, _ = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/me/profile", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("player token setelah logout = %d, mau 401", resp.StatusCode)
	}

	// 6. Reset password & disable user wajib mencabut API token, Subsonic token, dan addon key.
	memberUser, err := store.UserByName(h.db, "pendengar")
	if err != nil {
		t.Fatal(err)
	}
	_, mPlain, err := store.CreateAPIToken(h.db, memberUser.ID, "Member Phone", "player")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSubsonicToken(h.db, memberUser.ID, memberUser.Username, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateKey(h.db, store.CreateOpts{
		Note:   "member addon key",
		Days:   1,
		UserID: &memberUser.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DisableUser(h.db, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindAPIToken(h.db, mPlain); err != store.ErrTokenNotFound {
		t.Fatalf("api token setelah disable user harus dicabut, dapat %v", err)
	}
	if _, err := store.GetSubsonicTokenByUser(h.db, memberUser.ID); err != store.ErrTokenNotFound {
		t.Fatalf("subsonic token setelah disable user harus dihapus, dapat %v", err)
	}
	mKeys, _ := store.KeysByUser(h.db, memberUser.ID)
	for _, k := range mKeys {
		if k.RevokedAt == nil {
			t.Fatalf("addon key #%d masih aktif setelah disable user", k.ID)
		}
	}

	// Reset password pada user lain juga mencabut semua kredensial turunan.
	resetUserSecret := strings.Join([]string{"reset", "target", "pw"}, "-")
	resetUser := h.newMember("resetter", resetUserSecret)
	_, rPlain, err := store.CreateAPIToken(h.db, resetUser.ID, "Reset Phone", "player")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSubsonicToken(h.db, resetUser.ID, resetUser.Username, []byte{4, 5, 6}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateKey(h.db, store.CreateOpts{
		Note:   "reset addon key",
		Days:   1,
		UserID: &resetUser.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserPassword(h.db, resetUser.ID, strings.Join([]string{"rotated", "target", "pw"}, "-")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindAPIToken(h.db, rPlain); err != store.ErrTokenNotFound {
		t.Fatalf("api token setelah reset password harus dicabut, dapat %v", err)
	}
	if _, err := store.GetSubsonicTokenByUser(h.db, resetUser.ID); err != store.ErrTokenNotFound {
		t.Fatalf("subsonic token setelah reset password harus dihapus, dapat %v", err)
	}
	rKeys, _ := store.KeysByUser(h.db, resetUser.ID)
	for _, k := range rKeys {
		if k.RevokedAt == nil {
			t.Fatalf("addon key #%d masih aktif setelah reset password", k.ID)
		}
	}
}
