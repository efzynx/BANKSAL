package console_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func TestAPIUsersPermanentDelete(t *testing.T) {
	h := newHarness(t)
	memberSecret := strings.Join([]string{"delete", "member", "pw"}, "-")
	target := h.newMember("hapusaku", memberSecret)

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	member := newAPIClient(t, h)
	member.login("hapusaku", memberSecret)

	// Buat key, token API, dan track Vault pribadi milik target.
	resp, body := member.do(http.MethodPost, "/api/v1/keys", map[string]any{
		"note": "key target",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat key target = %d %s", resp.StatusCode, body)
	}
	resp, body = member.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "Android Target",
		"scopes": "player",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat token target = %d %s", resp.StatusCode, body)
	}
	var tokRes struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &tokRes)

	uid := target.ID
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "trk-delete-test-1",
		Path:        "vault/hapusaku/song.flac",
		Title:       "Hapus Lagu Ini",
		Artist:      "Artis Uji",
		Codec:       "flac",
		SizeBytes:   1234,
		Scope:       store.TrackScopePersonal,
		OwnerUserID: &uid,
	}); err != nil {
		t.Fatalf("seed vault track: %v", err)
	}

	// Owner tidak boleh menghapus dirinya sendiri.
	resp, body = owner.do(http.MethodGet, "/api/v1/users", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list users = %d %s", resp.StatusCode, body)
	}
	var list struct {
		SelfID int64 `json:"self_id"`
	}
	_ = json.Unmarshal([]byte(body), &list)
	resp, body = owner.do(http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", list.SelfID), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "cannot delete self") {
		t.Fatalf("hapus diri sendiri = %d %s, mau 400 cannot delete self", resp.StatusCode, body)
	}

	// Member tidak boleh menghapus akun.
	resp, _ = member.do(http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", list.SelfID), nil, member.csrfHeader())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member hapus user = %d, mau 403", resp.StatusCode)
	}

	// Hapus permanen sukses meskipun user punya key, events, api_tokens, dan vault track.
	resp, body = owner.do(http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", uid), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"deleted":true`) {
		t.Fatalf("hapus permanen = %d %s, mau 200", resp.StatusCode, body)
	}
	// Audit log user_delete wajib mencatat actor owner dan username-nya dalam transaksi yang sama.
	var auditActor int64
	var auditDetail string
	if err := h.db.QueryRow(
		`SELECT user_id, detail FROM events WHERE kind = 'user_delete' ORDER BY id DESC LIMIT 1`,
	).Scan(&auditActor, &auditDetail); err != nil {
		t.Fatalf("baca audit user_delete: %v", err)
	}
	if auditActor != list.SelfID || auditDetail != "hapusaku (oleh "+testOwnerUsername+")" {
		t.Fatalf("audit user_delete = actor:%d detail:%q, mau actor:%d detail:%q", auditActor, auditDetail, list.SelfID, "hapusaku (oleh "+testOwnerUsername+")")
	}
	// API events wajib menampilkan actor & target bersih meskipun user_id aktor kelak di-NULL-kan.
	resp, evBody := owner.do(http.MethodGet, "/api/v1/events?limit=10", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(evBody, `"actor":"`+testOwnerUsername+`"`) || !strings.Contains(evBody, `"detail":"hapusaku"`) {
		t.Fatalf("GET /api/v1/events sebelum null user_id = %d %s", resp.StatusCode, evBody)
	}
	if _, err := h.db.Exec(`UPDATE events SET user_id = NULL WHERE kind = 'user_delete'`); err != nil {
		t.Fatal(err)
	}
	resp, evBody = owner.do(http.MethodGet, "/api/v1/events?limit=10", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(evBody, `"actor":"`+testOwnerUsername+`"`) || !strings.Contains(evBody, `"detail":"hapusaku"`) {
		t.Fatalf("GET /api/v1/events setelah actor hilang = %d %s", resp.StatusCode, evBody)
	}
	// Tanpa storage deleter (s.blob == nil), blob vault harus masuk antrean atomik dan ditandai tidak retryable.
	pending, err := store.ListPendingBlobDeletes(h.db, 10)
	if err != nil || len(pending) != 1 || pending[0].Path != "vault/hapusaku/song.flac" {
		t.Fatalf("pending_blob_deletes = %+v, err=%v; mau vault/hapusaku/song.flac", pending, err)
	}
	if !strings.Contains(body, `"cleanup_incomplete":true`) || !strings.Contains(body, `"cleanup_retryable":false`) {
		t.Fatalf("respons harus menandai cleanup_incomplete=true & cleanup_retryable=false: %s", body)
	}

	// Akun benar-benar hilang dari DB.
	if _, err := store.UserByID(h.db, uid); err != store.ErrUserNotFound {
		t.Fatalf("UserByID setelah hapus = %v, mau ErrUserNotFound", err)
	}
	// Track vault & FTS ikut terhapus.
	var trackCount, ftsCount int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM tracks WHERE owner_user_id = ?`, uid).Scan(&trackCount)
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM tracks_fts WHERE tracks_fts MATCH 'Hapus'`).Scan(&ftsCount)
	if trackCount != 0 || ftsCount != 0 {
		t.Fatalf("sisa track=%d fts=%d, mau 0/0", trackCount, ftsCount)
	}
	// Bearer token milik user ikut mati.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/me/profile", nil)
	req.Header.Set("Authorization", "Bearer "+tokRes.Plain)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token user terhapus = %d, mau 401", r.StatusCode)
	}
	// Key lama ikut terhapus agar tidak dapat dipulihkan lewat RestoreByID.
	var userKeys int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM keys WHERE revoked_at IS NULL`).Scan(&userKeys)
	if userKeys != 0 {
		t.Fatalf("masih ada %d key aktif milik user terhapus", userKeys)
	}
	var totalKeys int
	_ = h.db.QueryRow(`SELECT COUNT(*) FROM keys`).Scan(&totalKeys)
	if totalKeys != 0 {
		t.Fatalf("masih ada %d key tersisa setelah user dihapus permanen", totalKeys)
	}
	// Hapus ulang mengembalikan 404.
	resp, _ = owner.do(http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", uid), nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("hapus ulang = %d, mau 404", resp.StatusCode)
	}
}
