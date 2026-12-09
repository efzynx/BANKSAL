package console_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// staticClient tidak mengikuti redirect dan tidak men-dekompresi otomatis,
// supaya header Content-Encoding bisa diperiksa apa adanya.
func staticClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// fetchStatic menjalankan satu GET /static/<name> dengan header pilihan.
func fetchStatic(t *testing.T, client *http.Client, base, name string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/static/"+name, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /static/%s: %v", name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("baca body: %v", err)
	}
	return resp, body
}

// TestStaticGzipAndConditional menutup audit §4.7: gzip >50% pada app.css,
// ETag/Last-Modified terkirim, dan If-None-Match/If-Modified-Since → 304 tanpa
// body.
func TestStaticGzipAndConditional(t *testing.T) {
	h := newHarness(t)
	client := staticClient()

	identity, identityBody := fetchStatic(t, client, h.srv.URL, "app.css", nil)
	if identity.StatusCode != http.StatusOK {
		t.Fatalf("identity status = %d, mau 200", identity.StatusCode)
	}
	if enc := identity.Header.Get("Content-Encoding"); enc != "" {
		t.Fatalf("identity Content-Encoding = %q, mau kosong", enc)
	}
	if len(identityBody) < 1000 {
		t.Fatalf("app.css hanya %d byte, aset embed tampaknya rusak", len(identityBody))
	}
	identityETag := identity.Header.Get("ETag")
	if identityETag == "" {
		t.Fatal("ETag kosong pada respons identitas")
	}
	if lm := identity.Header.Get("Last-Modified"); lm == "" {
		t.Fatal("Last-Modified kosong pada respons identitas")
	}
	if cc := identity.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=3600") {
		t.Fatalf("Cache-Control = %q, mau max-age=3600", cc)
	}
	if vary := identity.Header.Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
		t.Fatalf("Vary = %q, mau memuat Accept-Encoding", vary)
	}

	zipped, zippedBody := fetchStatic(t, client, h.srv.URL, "app.css",
		map[string]string{"Accept-Encoding": "gzip"})
	if zipped.StatusCode != http.StatusOK {
		t.Fatalf("gzip status = %d, mau 200", zipped.StatusCode)
	}
	if enc := zipped.Header.Get("Content-Encoding"); enc != "gzip" {
		t.Fatalf("Content-Encoding = %q, mau gzip", enc)
	}
	if got, want := len(zippedBody), len(identityBody); got*2 >= want {
		t.Fatalf("gzip %d byte tidak mengurangi >50%% dari %d byte", got, want)
	}
	if cl := zipped.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.Atoi(cl); err != nil || n != len(zippedBody) {
			t.Fatalf("Content-Length %q tidak cocok dengan %d byte", cl, len(zippedBody))
		}
	}

	zr, err := gzip.NewReader(bytes.NewReader(zippedBody))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("dekompresi: %v", err)
	}
	if !bytes.Equal(plain, identityBody) {
		t.Fatal("isi gzip tidak sama dengan varian identitas")
	}

	gzipETag := zipped.Header.Get("ETag")
	if gzipETag == "" || gzipETag == identityETag {
		t.Fatalf("ETag gzip %q harus berbeda dari identitas %q", gzipETag, identityETag)
	}
	notModified, body := fetchStatic(t, client, h.srv.URL, "app.css",
		map[string]string{"Accept-Encoding": "gzip", "If-None-Match": gzipETag})
	if notModified.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match = %d, mau 304", notModified.StatusCode)
	}
	if len(body) != 0 {
		t.Fatalf("304 membawa %d byte body, mau 0", len(body))
	}

	ifModified, body := fetchStatic(t, client, h.srv.URL, "app.css",
		map[string]string{"If-Modified-Since": identity.Header.Get("Last-Modified")})
	if ifModified.StatusCode != http.StatusNotModified {
		t.Fatalf("If-Modified-Since = %d, mau 304", ifModified.StatusCode)
	}
	if len(body) != 0 {
		t.Fatalf("304 (If-Modified-Since) membawa %d byte body", len(body))
	}

	stale, _ := fetchStatic(t, client, h.srv.URL, "app.css",
		map[string]string{"If-None-Match": `"etag-lama"`})
	if stale.StatusCode != http.StatusOK {
		t.Fatalf("If-None-Match basi = %d, mau 200", stale.StatusCode)
	}

	missing, _ := fetchStatic(t, client, h.srv.URL, "tidak-ada.css", nil)
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("aset tak dikenal = %d, mau 404", missing.StatusCode)
	}
}

// TestStaticFontsNotGzipped memastikan aset yang sudah terkompresi tidak
// dikompresi ulang dan memakai cache immutable.
func TestStaticFontsNotGzipped(t *testing.T) {
	h := newHarness(t)
	client := staticClient()

	resp, body := fetchStatic(t, client, h.srv.URL, "fonts/SplineSansMono.ttf",
		map[string]string{"Accept-Encoding": "gzip"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("font status = %d, mau 200", resp.StatusCode)
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" {
		t.Fatalf("font Content-Encoding = %q, mau kosong", enc)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control font = %q, mau immutable", cc)
	}
	if len(body) == 0 {
		t.Fatal("body font kosong")
	}
}

// TestStaticHeadHasNoBody memastikan HEAD tetap memberi header cache tanpa body.
func TestStaticHeadHasNoBody(t *testing.T) {
	h := newHarness(t)
	req, err := http.NewRequest(http.MethodHead, h.srv.URL+"/static/app.css", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := staticClient().Do(req)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d, mau 200", resp.StatusCode)
	}
	if len(body) != 0 {
		t.Fatalf("HEAD membawa %d byte body", len(body))
	}
	if resp.Header.Get("ETag") == "" {
		t.Fatal("HEAD tanpa ETag")
	}
}
