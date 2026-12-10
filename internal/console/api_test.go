package console_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/config"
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
