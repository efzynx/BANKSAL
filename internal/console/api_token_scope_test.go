package console_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/store"
)

func TestAPITokenAutoRevokeAndAdminScopeIsolation(t *testing.T) {
	fakeMain := newMemR2Store()
	fakeMain.seed("global/scope.flac", []byte("fLaC-scope-1"))
	fakeMain.seed("global/scope2.flac", []byte("fLaC-scope-2"))
	h := newHarnessWith(t, func(c *config.Config) {
		c.DailyTracksPerIP = 1
		c.MediaConcurrency = 1
		c.R2AccountID = "acct"
		c.R2Endpoint = "https://r2.test"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "bkt"
	}, fakeMain)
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

	for _, ep := range []string{"/api/v1/users", "/api/v1/settings", "/api/v1/stats", "/api/v1/admin/billing/config", "/api/v1/storage"} {
		resp, body = doBearer(playerTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "cookie_session_required") {
			t.Fatalf("player token GET %s = %d %s, mau 403 cookie_session_required", ep, resp.StatusCode, body)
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
		{http.MethodGet, "/api/v1/me/byo-storage", nil},
		{http.MethodPut, "/api/v1/me/byo-storage", map[string]any{"label": "r2"}},
	}
	for _, tc := range deniedCases {
		resp, body = doBearer(playerTok.Plain, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden || (!strings.Contains(body, "insufficient scope") && !strings.Contains(body, "cookie_session_required") && !strings.Contains(body, "admin_token_disabled")) {
			t.Fatalf("player token %s %s = %d %s, mau 403 scope/cookie/admin_disabled", tc.method, tc.path, resp.StatusCode, body)
		}
	}
	// Aksi sensitif pada token player tetap wajib verifikasi kata sandi saat ini di handler.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPatch, "/api/v1/me/username", map[string]any{"username": "baru"}},
		{http.MethodPost, "/api/v1/me/password", map[string]any{"new_password": "new-value-check"}},
	} {
		resp, body = doBearer(playerTok.Plain, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "invalid current password") {
			t.Fatalf("player token %s %s tanpa sandi = %d %s, mau 403 invalid current password", tc.method, tc.path, resp.StatusCode, body)
		}
	}

	// Endpoint read-only yang dibutuhkan player tetap diizinkan (200).
	for _, ep := range []string{"/api/v1/me/profile", "/api/v1/me/vault/quota", "/api/v1/me/vault/tracks", "/api/v1/library/albums", "/api/v1/library/tracks", "/api/v1/me/stats"} {
		resp, body = doBearer(playerTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("player token GET %s = %d %s, mau 200", ep, resp.StatusCode, body)
		}
	}

	// Owner player token diperlakukan sebagai member (tier free) untuk profil,
	// kebijakan stream/download, kuota harian, dan isolasi sampul Vault.
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:        "trk-scope-global-1",
		Path:      "global/scope.flac",
		Title:     "Scope Global",
		Artist:    "Artis",
		Codec:     "flac",
		SizeBytes: 12,
		Scope:     store.TrackScopeGlobal,
	}); err != nil {
		t.Fatalf("seed global track: %v", err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:        "trk-scope-global-2",
		Path:      "global/scope2.flac",
		Title:     "Scope Global 2",
		Artist:    "Artis",
		Codec:     "flac",
		SizeBytes: 12,
		Scope:     store.TrackScopeGlobal,
	}); err != nil {
		t.Fatalf("seed global track 2: %v", err)
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/me/profile", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"can_download":false`) || !strings.Contains(body, `"can_stream":true`) {
		t.Fatalf("profil owner player token harus mengikuti kebijakan tier free: %d %s", resp.StatusCode, body)
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-1", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) || !strings.Contains(body, `"tier_upgrade_required"`) {
		t.Fatalf("owner player token harus tunduk kebijakan tier free: %d %s", resp.StatusCode, body)
	}

	// Kuota harian (DailyTracksPerIP=1) & slot stream (MediaConcurrency=1) berlaku untuk owner token player.
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-1/stream", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner player token stream #1 = %d %s, mau 200", resp.StatusCode, body)
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-2/stream", nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("owner player token stream #2 = %d %s, mau 429 kuota harian", resp.StatusCode, body)
	}
	ownerUserRec, err := store.UserByName(h.db, testOwnerUsername)
	if err != nil {
		t.Fatal(err)
	}
	releaseHold, okHold := h.lim.AcquireUserMedia(limits.UserActorKey(ownerUserRec.ID), false, "trk-slot-hold")
	if !okHold {
		t.Fatal("gagal memegang slot uji")
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-1/stream", nil)
	releaseHold()
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "rate-limit") {
		t.Fatalf("owner player token saat slot penuh = %d %s, mau 429 rate-limit", resp.StatusCode, body)
	}

	// Saat stream_free=0, profil token player owner melaporkan can_stream=false & stream ditolak 403.
	if err := store.SetSettings(h.db, map[string]string{store.SettingStreamFree: "0"}); err != nil {
		t.Fatal(err)
	}
	store.Invalidate()
	h.lim.ReloadSettings()
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/me/profile", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"can_stream":false`) {
		t.Fatalf("profil owner player token saat stream_free=0 = %d %s, mau can_stream:false", resp.StatusCode, body)
	}
	resp, body = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/library/tracks/trk-scope-global-1/stream", nil)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "tier_stream_disabled") {
		t.Fatalf("stream owner player token saat stream_free=0 = %d %s, mau 403 tier_stream_disabled", resp.StatusCode, body)
	}
	if err := store.SetSettings(h.db, map[string]string{store.SettingStreamFree: "1"}); err != nil {
		t.Fatal(err)
	}
	store.Invalidate()
	h.lim.ReloadSettings()

	// Isolasi cover art: sampul Vault pribadi milik member tidak boleh diakses akun lain via /api/v1/covers/{hash}.
	memberUserCov, err := store.UserByName(h.db, "pendengar")
	if err != nil {
		t.Fatal(err)
	}
	covBytes := []byte("private-member-cover-bytes")
	covSum := sha256.Sum256(covBytes)
	covHash := hex.EncodeToString(covSum[:])
	if err := store.UpsertCover(h.db, store.Cover{Hash: covHash, Mime: "image/jpeg", Data: covBytes}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID: "trk-priv-cov-1", Path: "vault/pendengar/cov.flac", Title: "Priv", Artist: "P", Codec: "flac",
		SizeBytes: 10, CoverHash: covHash, Scope: store.TrackScopePersonal, OwnerUserID: &memberUserCov.ID,
	}); err != nil {
		t.Fatal(err)
	}
	resp, _ = doBearer(playerTok.Plain, http.MethodGet, "/api/v1/covers/"+covHash, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("owner player token mengakses cover privat member = %d, mau 404", resp.StatusCode)
	}
	resp, _ = member.do(http.MethodGet, "/api/v1/covers/"+covHash, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member mengakses cover privat miliknya = %d, mau 200", resp.StatusCode)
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

	// 3. Pembuatan token dengan scope "admin" dinonaktifkan sepenuhnya (baik via cookie maupun Bearer).
	resp, body = doBearer(playerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "No Admin Token",
		"scopes":   "admin",
		"password": testAdminPassword,
	})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "admin_token_disabled") {
		t.Fatalf("player token mint admin = %d %s, mau 403 admin_token_disabled", resp.StatusCode, body)
	}
	resp, body = owner.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "Cookie Admin Token",
		"scopes":   "admin",
		"password": testAdminPassword,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "admin_token_disabled") {
		t.Fatalf("owner cookie mint admin = %d %s, mau 403 admin_token_disabled", resp.StatusCode, body)
	}

	// 4. Token lama berscope "admin" yang tersimpan di DB tetap ditolak di semua
	//    endpoint admin, console, maupun player/account, sedangkan sesi cookie owner tetap 200.
	ownerUser, err := store.UserByName(h.db, testOwnerUsername)
	if err != nil {
		t.Fatalf("UserByName owner: %v", err)
	}
	_, legacyAdminPlain, err := store.CreateAPIToken(h.db, ownerUser.ID, "Legacy Admin", "admin")
	if err != nil {
		t.Fatalf("seed legacy admin token: %v", err)
	}
	for _, ep := range []string{"/api/v1/users", "/api/v1/settings", "/api/v1/stats", "/api/v1/keys", "/api/v1/me/byo-storage", "/api/v1/admin/billing/config", "/api/v1/storage"} {
		resp, body = doBearer(legacyAdminPlain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "cookie_session_required") {
			t.Fatalf("legacy admin token GET %s = %d %s, mau 403 cookie_session_required", ep, resp.StatusCode, body)
		}
		resp, body = owner.do(http.MethodGet, ep, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("owner cookie GET %s = %d %s, mau 200", ep, resp.StatusCode, body)
		}
	}
	for _, ep := range []string{"/api/v1/me/profile", "/api/v1/library/tracks"} {
		resp, body = doBearer(legacyAdminPlain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "insufficient scope") {
			t.Fatalf("legacy admin token GET %s = %d %s, mau 403 insufficient scope", ep, resp.StatusCode, body)
		}
	}
	adminTok := struct{ Plain string }{Plain: legacyAdminPlain}

	// 4b. Token "player" langsung bisa membaca & mengubah profil/Vault normal, tetapi tetap
	//     diblokir dari BYO R2, API key, token management, dan admin. Token tunggal "account"
	//     (kompatibilitas mundur) bisa membaca & mengubah profil/Vault (termasuk GET quota/tracks),
	//     tetapi tetap diblokir dari BYO R2, key, token, subsonic, admin, dan playback.
	resp, body = member.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "Member Player",
		"scopes": "player",
	}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat player token member = %d %s", resp.StatusCode, body)
	}
	var mPlayerTok struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &mPlayerTok)
	resp, body = doBearer(mPlayerTok.Plain, http.MethodPatch, "/api/v1/me/profile", map[string]any{
		"display_name": "Pendengar Langsung",
		"bio":          "Bio dari token player",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Pendengar Langsung") {
		t.Fatalf("player token PATCH /me/profile = %d %s, mau 200", resp.StatusCode, body)
	}
	resp, body = doBearer(mPlayerTok.Plain, http.MethodGet, "/api/v1/me/vault/quota", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("player token GET /me/vault/quota = %d %s, mau 200", resp.StatusCode, body)
	}
	resp, body = doBearer(mPlayerTok.Plain, http.MethodPatch, "/api/v1/me/username", map[string]any{
		"username": "tanpasandi",
	})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "invalid current password") {
		t.Fatalf("player token ubah username tanpa sandi = %d %s, mau 403 invalid current password", resp.StatusCode, body)
	}
	resp, body = doBearer(mPlayerTok.Plain, http.MethodGet, "/api/v1/me/byo-storage", nil)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "cookie_session_required") {
		t.Fatalf("player token GET /me/byo-storage = %d %s, mau 403 cookie_session_required", resp.StatusCode, body)
	}

	resp, body = doBearer(mPlayerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":   "Member Account No Pw",
		"scopes": "account",
	})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "invalid current password") {
		t.Fatalf("account token tanpa sandi = %d %s, mau 403 invalid current password", resp.StatusCode, body)
	}
	resp, body = doBearer(mPlayerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "Member Account Mixed",
		"scopes":   "player,account",
		"password": memberSecret,
	})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "insufficient scope") {
		t.Fatalf("mixed player,account token = %d %s, mau 403 insufficient scope", resp.StatusCode, body)
	}
	resp, body = doBearer(mPlayerTok.Plain, http.MethodPost, "/api/v1/me/tokens", map[string]any{
		"name":     "Member Account",
		"scopes":   "account",
		"password": memberSecret,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mint member account token = %d %s", resp.StatusCode, body)
	}
	var acctTok struct {
		Plain string `json:"plain"`
		Token struct {
			CreatedAt int64 `json:"created_at"`
			ExpiresAt int64 `json:"expires_at"`
		} `json:"token"`
	}
	_ = json.Unmarshal([]byte(body), &acctTok)
	if acctTok.Token.ExpiresAt-acctTok.Token.CreatedAt != 3600 {
		t.Fatalf("account token TTL = %d detik, mau 3600", acctTok.Token.ExpiresAt-acctTok.Token.CreatedAt)
	}
	for _, ep := range []string{"/api/v1/me/profile", "/api/v1/me/vault/quota", "/api/v1/me/vault/tracks"} {
		resp, body = doBearer(acctTok.Plain, http.MethodGet, ep, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("account token GET %s = %d %s, mau 200", ep, resp.StatusCode, body)
		}
	}
	resp, body = doBearer(acctTok.Plain, http.MethodPatch, "/api/v1/me/profile", map[string]any{
		"display_name": "Pendengar Baru",
		"bio":          "Bio dari token account",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Pendengar Baru") {
		t.Fatalf("account token PATCH /me/profile = %d %s, mau 200", resp.StatusCode, body)
	}
	resp, body = doBearer(acctTok.Plain, http.MethodGet, "/api/v1/me/username/check?username=pendengar2", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("account token username check = %d %s, mau 200", resp.StatusCode, body)
	}
	for _, tc := range []struct {
		method  string
		path    string
		body    any
		wantSub string
	}{
		{http.MethodGet, "/api/v1/keys", nil, "cookie_session_required"},
		{http.MethodGet, "/api/v1/me/tokens", nil, "cookie_session_required"},
		{http.MethodPost, "/api/v1/me/tokens", map[string]any{"name": "Escalate", "scopes": "admin", "password": memberSecret}, "insufficient scope"},
		{http.MethodGet, "/api/v1/me/subsonic-token", nil, "cookie_session_required"},
		{http.MethodGet, "/api/v1/me/byo-storage", nil, "cookie_session_required"},
		{http.MethodGet, "/api/v1/users", nil, "forbidden"},
		{http.MethodGet, "/api/v1/library/tracks", nil, "insufficient scope"},
	} {
		resp, body = doBearer(acctTok.Plain, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, tc.wantSub) {
			t.Fatalf("account token %s %s = %d %s, mau 403 %s", tc.method, tc.path, resp.StatusCode, body, tc.wantSub)
		}
	}
	resp, _ = doBearer(acctTok.Plain, http.MethodDelete, "/api/v1/session", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout account token = %d, mau 200", resp.StatusCode)
	}
	resp, _ = doBearer(acctTok.Plain, http.MethodPatch, "/api/v1/me/profile", map[string]any{"bio": "after logout"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("account token setelah logout = %d, mau 401", resp.StatusCode)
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

func TestBearerPasswordChangeRotatesCurrentToken(t *testing.T) {
	h := newHarness(t)
	origPass := strings.Join([]string{"initial", "secret", "99"}, "-")
	nextPass := strings.Join([]string{"updated", "secret", "99"}, "-")
	u := h.newMember("rotator", origPass)

	_, tokA, err := store.CreateAPIToken(h.db, u.ID, "BANKSAL Desktop", "player")
	if err != nil {
		t.Fatal(err)
	}
	_, tokB, err := store.CreateAPIToken(h.db, u.ID, "BANKSAL Android", "player")
	if err != nil {
		t.Fatal(err)
	}

	doBearer := func(tok, method, path string, body any) (*http.Response, []byte) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, h.srv.URL+path, r)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	resp, raw := doBearer(tokA, http.MethodPost, "/api/v1/me/password", map[string]string{
		"current_password": origPass,
		"new_password":     nextPass,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change password status = %d body=%s", resp.StatusCode, raw)
	}
	var out struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Token == "" || out.Token == tokA {
		t.Fatalf("expected rotated bearer token, got %+v", out)
	}

	if resp2, _ := doBearer(out.Token, http.MethodGet, "/api/v1/me/profile", nil); resp2.StatusCode != http.StatusOK {
		t.Fatalf("replacement token status = %d, want 200", resp2.StatusCode)
	}
	if respOld, _ := doBearer(tokA, http.MethodGet, "/api/v1/me/profile", nil); respOld.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old caller token status = %d, want 401", respOld.StatusCode)
	}
	if respOther, _ := doBearer(tokB, http.MethodGet, "/api/v1/me/profile", nil); respOther.StatusCode != http.StatusUnauthorized {
		t.Fatalf("other device token status = %d, want 401", respOther.StatusCode)
	}

	// Account-scoped rotation keeps only "account" scope without elevating to "player".
	_, acctTok, err := store.CreateAPIToken(h.db, u.ID, "Account Manager", "account")
	if err != nil {
		t.Fatal(err)
	}
	thirdPass := strings.Join([]string{"third", "secret", "99"}, "-")
	respAcct, rawAcct := doBearer(acctTok, http.MethodPost, "/api/v1/me/password", map[string]string{
		"current_password": nextPass,
		"new_password":     thirdPass,
	})
	if respAcct.StatusCode != http.StatusOK {
		t.Fatalf("account token change password status = %d body=%s", respAcct.StatusCode, rawAcct)
	}
	var acctOut struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rawAcct, &acctOut); err != nil {
		t.Fatal(err)
	}
	rec, err := store.FindAPIToken(h.db, acctOut.Token)
	if err != nil {
		t.Fatalf("rotated account token lookup failed: %v", err)
	}
	if rec.Scopes != "account" || rec.Name != "Account Manager" {
		t.Fatalf("rotated metadata = (%q, %q), want (Account Manager, account)", rec.Name, rec.Scopes)
	}
	if respPlayer, _ := doBearer(acctOut.Token, http.MethodGet, "/api/v1/library/albums", nil); respPlayer.StatusCode != http.StatusForbidden {
		t.Fatalf("account-scoped replacement hit player endpoint status = %d, want 403", respPlayer.StatusCode)
	}

	// Failed token issuance inside rotation must roll back password and keep existing token valid.
	if _, err := store.SetUserPasswordAndRotateToken(h.db, u.ID, strings.Join([]string{"should", "not", "save"}, "-"), "Bad", "invalid_scope"); err == nil {
		t.Fatal("expected error for invalid scope during rotation")
	}
	if _, err := store.FindAPIToken(h.db, acctOut.Token); err != nil {
		t.Fatalf("existing token should remain valid after failed rotation: %v", err)
	}
}
