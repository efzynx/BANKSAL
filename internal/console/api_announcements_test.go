package console_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func TestAnnouncementsRBACAndAudienceIsolation(t *testing.T) {
	h := newHarness(t)
	h.newMember("listener", "memberpass123")

	member := newAPIClient(t, h)
	member.login("listener", "memberpass123")

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/admin/update/status"},
		{http.MethodPost, "/api/v1/admin/announcements"},
		{http.MethodGet, "/api/v1/admin/announcements"},
	} {
		var hdr map[string]string
		if tc.method != http.MethodGet {
			hdr = member.csrfHeader()
		}
		resp, body := member.do(tc.method, tc.path, map[string]any{}, hdr)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s as member expected 403, got %d (%s)", tc.method, tc.path, resp.StatusCode, body)
		}
	}

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	respBad, bodyBad := owner.do(http.MethodPost, "/api/v1/admin/announcements", map[string]any{
		"title_en":    "Bad",
		"body_en":     "Nope",
		"action_url":  "javascript:alert(1)",
		"publish_now": true,
	}, owner.csrfHeader())
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsafe action_url, got %d (%s)", respBad.StatusCode, bodyBad)
	}

	respOK, bodyOK := owner.do(http.MethodPost, "/api/v1/admin/announcements", map[string]any{
		"title_en":         "Migration",
		"body_en":          "Moving soon",
		"kind":             "migration",
		"severity":         "critical",
		"new_server_url":   "https://new.banksal.example.com",
		"target_audience":  "all",
		"target_platforms": []string{"android", "web"},
		"publish_now":      true,
	}, owner.csrfHeader())
	if respOK.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d (%s)", respOK.StatusCode, bodyOK)
	}
	var created struct {
		Announcement store.Announcement `json:"announcement"`
	}
	if err := json.Unmarshal([]byte(bodyOK), &created); err != nil {
		t.Fatal(err)
	}

	respWeb, bodyWeb := member.do(http.MethodGet, "/api/v1/announcements?platform=web", nil, nil)
	if respWeb.StatusCode != http.StatusOK || !strings.Contains(bodyWeb, "Migration") {
		t.Fatalf("expected web member to see migration notice: %d %s", respWeb.StatusCode, bodyWeb)
	}

	respDesk, bodyDesk := member.do(http.MethodGet, "/api/v1/announcements?platform=desktop", nil, nil)
	if respDesk.StatusCode != http.StatusOK || strings.Contains(bodyDesk, "Migration") {
		t.Fatalf("expected desktop filter to exclude web/android notice: %d %s", respDesk.StatusCode, bodyDesk)
	}

	respRead, _ := member.do(http.MethodPost, "/api/v1/announcements/"+itoa64(created.Announcement.ID)+"/read", map[string]any{}, member.csrfHeader())
	if respRead.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 marking read, got %d", respRead.StatusCode)
	}
	_, bodyAfter := member.do(http.MethodGet, "/api/v1/announcements?platform=web", nil, nil)
	if !strings.Contains(bodyAfter, `"unread_count":0`) {
		t.Fatalf("expected unread_count=0 after marking read, got %s", bodyAfter)
	}

	respSub, bodySub := member.do(http.MethodPost, "/api/v1/push/subscribe", map[string]any{
		"endpoint": "https://evil.internal/hook",
		"keys":     map[string]string{"p256dh": "abc", "auth": "def"},
	}, member.csrfHeader())
	if respSub.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed push endpoint, got %d (%s)", respSub.StatusCode, bodySub)
	}
}
