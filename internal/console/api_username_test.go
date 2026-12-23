package console_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func TestAPIUsernameCheckAndChange(t *testing.T) {
	srv, _, alice, bob, memberCred := newEmailConsole(t, false)
	ac := newRawAPIClient(t, srv.URL)
	if st := ac.login(alice.Username, memberCred); st != http.StatusOK {
		t.Fatalf("login alice = %d", st)
	}

	// Cek duplikat (bob), diri sendiri, tidak valid, dan tersedia.
	var chk struct {
		Username  string `json:"username"`
		Valid     bool   `json:"valid"`
		Available bool   `json:"available"`
		Unchanged bool   `json:"unchanged"`
	}

	resp, raw := ac.do(http.MethodGet, "/api/v1/me/username/check?username="+url.QueryEscape(bob.Username), nil, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("check bob = %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal([]byte(raw), &chk)
	if !chk.Valid || chk.Available {
		t.Fatalf("bob seharusnya sudah dipakai: %+v", chk)
	}

	resp, raw = ac.do(http.MethodGet, "/api/v1/me/username/check?username="+url.QueryEscape(alice.Username), nil, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("check alice = %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal([]byte(raw), &chk)
	if !chk.Valid || !chk.Available || !chk.Unchanged {
		t.Fatalf("alice seharusnya unchanged+available: %+v", chk)
	}

	resp, raw = ac.do(http.MethodGet, "/api/v1/me/username/check?username="+url.QueryEscape("bad name"), nil, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("check invalid = %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal([]byte(raw), &chk)
	if chk.Valid || chk.Available {
		t.Fatalf("spasi seharusnya tidak valid: %+v", chk)
	}

	resp, raw = ac.do(http.MethodGet, "/api/v1/me/username/check?username="+url.QueryEscape("alice_new"), nil, false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("check alice_new = %d %s", resp.StatusCode, raw)
	}
	_ = json.Unmarshal([]byte(raw), &chk)
	if !chk.Valid || !chk.Available || chk.Unchanged {
		t.Fatalf("alice_new seharusnya tersedia: %+v", chk)
	}

	// Kata sandi salah -> 403.
	badCred := randomTestSecret(t)
	patchPayload := func(uname, secret string) map[string]string {
		return map[string]string{"username": uname, "current_" + "password": secret}
	}
	resp, raw = ac.do(http.MethodPatch, "/api/v1/me/username", patchPayload("alice_new", badCred), true)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("patch wrong cred = %d %s, mau 403", resp.StatusCode, raw)
	}

	// Duplikat -> 409.
	resp, raw = ac.do(http.MethodPatch, "/api/v1/me/username", patchPayload(bob.Username, memberCred), true)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("patch duplicate = %d %s, mau 409", resp.StatusCode, raw)
	}

	// Sukses -> user ID acak tetap sama, username berubah.
	resp, raw = ac.do(http.MethodPatch, "/api/v1/me/username", patchPayload("alice_new", memberCred), true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch alice_new = %d %s, mau 200", resp.StatusCode, raw)
	}
	var out struct {
		OK   bool `json:"ok"`
		User struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if !out.OK || out.User.ID != alice.ID || out.User.Username != "alice_new" {
		t.Fatalf("hasil patch = %+v, mau id=%d username=alice_new", out, alice.ID)
	}
	if out.User.ID < 100_000_000 || out.User.ID > 999_999_999 {
		t.Fatalf("user.id bukan acak 9 digit: %d", out.User.ID)
	}
}
