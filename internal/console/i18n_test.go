package console

import (
	"net/http/httptest"
	"testing"
)

func TestParseAcceptLanguage(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", "en"},
		{"fr-FR,fr;q=0.9", "en"},
		{"id", "id"},
		{"ID-id", "id"},
		{"id-ID,id;q=0.9,en-US;q=0.8", "id"},
		{"en-US,en;q=0.9,id;q=0.5", "en"},
		{"en;q=0, id;q=0.8", "id"},
		{"id;q=0, en;q=0.5", "en"},
		{"id;q=0", "en"},
		{"fr;q=1.0, id;q=0.4", "id"},
		{"en;q=invalid, id;q=0.5", "id"},
	}
	for _, tc := range cases {
		if got := parseAcceptLanguage(tc.header); got != tc.want {
			t.Errorf("parseAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}

	reqEN := httptest.NewRequest("GET", "/api/v1/session", nil)
	if got := trReq(reqEN, "Hello", "Halo"); got != "Hello" {
		t.Fatalf("default lang got %q, want %q", got, "Hello")
	}

	reqID := httptest.NewRequest("GET", "/api/v1/session", nil)
	reqID.Header.Set("Accept-Language", "id-ID,id;q=0.9")
	if got := trReq(reqID, "Hello", "Halo"); got != "Halo" {
		t.Fatalf("id lang got %q, want %q", got, "Halo")
	}
}
