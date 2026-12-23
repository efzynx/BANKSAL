package console_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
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

	// Token player milik owner tidak boleh memakai privilege owner pada endpoint keys.
	resp, body = doBearer(playerTok.Plain, http.MethodPost, "/api/v1/keys", map[string]any{
		"note":      "override attempt",
		"unlimited": true,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("player token owner override kuota key = %d %s, mau 403", resp.StatusCode, body)
	}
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
	resp, _ = doBearer(playerTok.Plain, http.MethodPost, "/api/v1/keys/"+strconv.FormatInt(memberKey.Key.ID, 10)+"/revoke", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("player token owner cabut key member = %d, mau 404", resp.StatusCode)
	}
	// Owner player token juga hanya melihat key miliknya sendiri (bukan key member).
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/keys", nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "key member") {
		t.Fatalf("player token owner list keys membocorkan key member: %d %s", resp.StatusCode, body)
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
}
