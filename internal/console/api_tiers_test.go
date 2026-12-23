package console_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func TestAPICustomTiersCRUDAndEnforcement(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	member := newAPIClient(t, h)
	mUser := h.newMember("tiermem", "passmember1")
	member.login("tiermem", "passmember1")

	// Member tidak boleh mengakses /api/v1/tiers.
	resp, _ := member.do(http.MethodGet, "/api/v1/tiers", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET /api/v1/tiers = %d, mau 403", resp.StatusCode)
	}

	// Owner melihat 3 tier seed (free default, pro, premium).
	resp, body := owner.do(http.MethodGet, "/api/v1/tiers", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/tiers = %d %s", resp.StatusCode, body)
	}
	var listResp struct {
		Tiers       []store.TierDef `json:"tiers"`
		DefaultSlug string          `json:"default_slug"`
	}
	if err := json.Unmarshal([]byte(body), &listResp); err != nil {
		t.Fatalf("decode tiers: %v", err)
	}
	if len(listResp.Tiers) != 3 || listResp.DefaultSlug != "free" {
		t.Fatalf("tiers seed tak sesuai: %+v", listResp)
	}

	// Validasi slug/warna.
	resp, _ = owner.do(http.MethodPost, "/api/v1/tiers", map[string]any{
		"slug":        "Bad Slug!",
		"name":        "Bad",
		"badge_color": "blue",
		"key_days":    30,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("slug invalid = %d, mau 400", resp.StatusCode)
	}

	// Buat tier kustom "family" dengan unlimited per opsi.
	resp, body = owner.do(http.MethodPost, "/api/v1/tiers", map[string]any{
		"slug":                   "family",
		"name":                   "Family VIP",
		"badge_color":            "violet",
		"sort_order":             40,
		"is_default":             false,
		"can_stream":             true,
		"can_download":           true,
		"exempt_stream_quota":    true,
		"byo_enabled":            true,
		"vault_quota_gb":         0,
		"vault_unlimited":        true,
		"key_days":               30,
		"daily_tracks":           0,
		"daily_tracks_unlimited": true,
		"daily_mb":               0,
		"daily_mb_unlimited":     true,
		"slots":                  0,
		"slots_unlimited":        true,
		"key_unlimited":          true,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/tiers family = %d %s", resp.StatusCode, body)
	}

	// Duplikat slug → 409.
	resp, _ = owner.do(http.MethodPost, "/api/v1/tiers", map[string]any{
		"slug":        "family",
		"name":        "Dup",
		"badge_color": "rose",
		"key_days":    7,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplikat slug = %d, mau 409", resp.StatusCode)
	}

	// Buat 1 key aktif di tier free dulu (untuk uji sinkronisasi ke family).
	resp, body = member.do(http.MethodPost, "/api/v1/keys", map[string]any{"name": "Fam Key"}, member.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("member create key = %d %s", resp.StatusCode, body)
	}
	var keyResp struct {
		Key struct {
			ID int64 `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &keyResp); err != nil {
		t.Fatalf("decode key: %v", err)
	}

	// Pindahkan member ke tier kustom "family".
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(mUser.ID, 10)+"/quota", map[string]any{
		"tier": "family",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch user ke family = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"tier":"family"`) || !strings.Contains(body, `"tier_name":"Family VIP"`) || !strings.Contains(body, `"tier_color":"violet"`) || !strings.Contains(body, `"byo_active":true`) {
		t.Fatalf("detail user family tak lengkap: %s", body)
	}

	// Key aktif member di-sinkronkan ke unlimited per opsi (NULL), tetapi flag unlimited key tetap false untuk member.
	synced, err := store.FindByID(h.db, keyResp.Key.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if synced.DailyTracks != nil || synced.DailyMB != nil || synced.Slots != nil || synced.Unlimited {
		t.Fatalf("key family tak sesuai: %+v", synced)
	}

	// Kuota Vault member kini mengikuti vault_unlimited dari tier family.
	resp, body = member.do(http.MethodGet, "/api/v1/me/vault/quota", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"quota_unlimited":true`) || !strings.Contains(body, `"tier_color":"violet"`) {
		t.Fatalf("vault quota family = %d %s", resp.StatusCode, body)
	}

	// Tidak boleh menghapus tier yang masih dipakai user (409).
	resp, _ = owner.do(http.MethodDelete, "/api/v1/tiers/family", nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("hapus family saat dipakai = %d, mau 409", resp.StatusCode)
	}

	// Tidak boleh menghapus tier default free (400).
	resp, _ = owner.do(http.MethodDelete, "/api/v1/tiers/free", nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("hapus tier default = %d, mau 400", resp.StatusCode)
	}

	// Pindahkan member kembali ke free, lalu hapus family → 200.
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(mUser.ID, 10)+"/quota", map[string]any{
		"tier": "free",
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch user balik free = %d %s", resp.StatusCode, body)
	}
	resp, body = owner.do(http.MethodDelete, "/api/v1/tiers/family", nil, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hapus family kosong = %d %s", resp.StatusCode, body)
	}
}
