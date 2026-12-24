package console_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

func TestAPIMultiAccountSessionLifecycle(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	member, err := store.CreateUser(h.db, store.CreateUserInput{
		Username: "member1", Password: "password1234", DisplayName: "Member Satu", Role: store.RoleMember,
	})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}

	// Tanpa CSRF harus ditolak 403.
	resp, _ := owner.do(http.MethodPost, "/api/v1/session/accounts", map[string]any{
		"username": "member1", "password": "password1234",
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("add account tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Tambah akun member1 dengan CSRF valid.
	resp, body := owner.do(http.MethodPost, "/api/v1/session/accounts", map[string]any{
		"username": "member1", "password": "password1234",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("add account = %d %s", resp.StatusCode, body)
	}
	var sess struct {
		Authenticated bool   `json:"authenticated"`
		CSRF          string `json:"csrf"`
		User          struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
		Accounts []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			Active   bool   `json:"active"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(body), &sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if !sess.Authenticated || sess.User.ID != member.ID || len(sess.Accounts) != 2 {
		t.Fatalf("unexpected add response: %+v", sess)
	}
	oldCSRF := owner.csrf
	owner.csrf = sess.CSRF
	if owner.csrf == oldCSRF {
		t.Fatal("CSRF wajib dirotasi saat menambah akun")
	}

	// Cari ID owner di accounts lalu switch balik ke owner.
	var ownerID int64
	for _, a := range sess.Accounts {
		if a.Username == testOwnerUsername {
			ownerID = a.ID
		}
	}
	if ownerID == 0 {
		t.Fatalf("owner tidak ada di accounts: %+v", sess.Accounts)
	}

	// Member tidak boleh akses endpoint admin sebelum switch.
	resp, _ = owner.do(http.MethodGet, "/api/v1/settings", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET settings = %d, mau 403", resp.StatusCode)
	}

	// Switch kembali ke owner.
	resp, body = owner.do(http.MethodPost, "/api/v1/session/switch", map[string]any{"user_id": ownerID}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch back to owner = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &sess); err != nil {
		t.Fatalf("decode switch: %v", err)
	}
	owner.csrf = sess.CSRF
	if sess.User.ID != ownerID || sess.User.Role != "owner" {
		t.Fatalf("expected active owner after switch, got %+v", sess.User)
	}

	// Sekarang endpoint admin kembali diizinkan.
	resp, _ = owner.do(http.MethodGet, "/api/v1/settings", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner GET settings setelah switch = %d, mau 200", resp.StatusCode)
	}

	// Keluarkan member1 dari sesi -> tersisa 1 akun (owner).
	resp, body = owner.do(http.MethodDelete, "/api/v1/session/accounts/"+itoa64(member.ID), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove member = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &sess); err != nil {
		t.Fatalf("decode remove: %v", err)
	}
	owner.csrf = sess.CSRF
	if len(sess.Accounts) != 1 || sess.Accounts[0].ID != ownerID {
		t.Fatalf("unexpected accounts after remove: %+v", sess.Accounts)
	}

	// Switch ke member yang sudah dikeluarkan harus 404.
	resp, _ = owner.do(http.MethodPost, "/api/v1/session/switch", map[string]any{"user_id": member.ID}, owner.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("switch removed account = %d, mau 404", resp.StatusCode)
	}

	// Keluarkan owner (akun terakhir) -> sesi berakhir.
	resp, body = owner.do(http.MethodDelete, "/api/v1/session/accounts/"+itoa64(ownerID), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove last account = %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), &sess); err != nil {
		t.Fatalf("decode remove last: %v", err)
	}
	if sess.Authenticated {
		t.Fatal("sesi seharusnya tidak authenticated setelah akun terakhir dikeluarkan")
	}
}
