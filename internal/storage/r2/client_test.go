package r2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/storage"
)

// fakeR2 adalah R2 minimum: cukup untuk membuktikan bentuk request yang kita
// kirim, bukan untuk meniru seluruh perilaku S3.
func fakeR2(t *testing.T) (*httptest.Server, *Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && strings.HasSuffix(r.URL.Path, "ada.flac"):
			w.Header().Set("Content-Length", "4321")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("baca body PUT: %v", err)
			}
			sum := sha256.Sum256(body)
			if got, want := r.Header.Get("x-amz-content-sha256"), hex.EncodeToString(sum[:]); got != want {
				t.Errorf("x-amz-content-sha256 = %q, mau %q", got, want)
			}
			if got := r.Header.Get("Content-Type"); got != "audio/flac" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, algorithm+" Credential=") {
				t.Errorf("Authorization = %q", got)
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet:
			// Sajikan byte "abcdefghij" dengan dukungan Range satu rentang.
			payload := []byte("abcdefghij")
			w.Header().Set("Content-Type", "audio/flac")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(payload))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused",
		AccessKey: "AKIDEXAMPLE",
		SecretKey: "secret",
		Bucket:    "bank-music-flac",
		Endpoint:  srv.URL,
		Now:       func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv, c
}

// TestPresignPathEncodedOnce menangkap bug yang paling mahal di sini: path yang
// sudah ter-encode tidak boleh di-escape ulang menjadi %2520, karena signature
// menandatangani bentuk %20 dan R2 akan menjawab 403.
func TestPresignPathEncodedOnce(t *testing.T) {
	_, c := fakeR2(t)
	raw, ok, err := c.Presign(context.Background(), "Tulus/Kelana/02. Kelana – Hati.flac", 900*time.Second)
	if err != nil || !ok {
		t.Fatalf("Presign = %q/%v/%v", raw, ok, err)
	}
	if strings.Contains(raw, "%25") {
		t.Fatalf("path ter-encode dua kali: %s", raw)
	}
	// Path pada URL harus sama persis dengan yang ikut ditandatangani.
	wantPath := "/bank-music-flac/Tulus/Kelana/02.%20Kelana%20%E2%80%93%20Hati.flac"
	if !strings.Contains(raw, wantPath) {
		t.Fatalf("URL %s tidak memuat path %s", raw, wantPath)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := u.EscapedPath(); got != wantPath {
		t.Fatalf("EscapedPath = %q, mau %q", got, wantPath)
	}
	if u.Query().Get("X-Amz-Expires") != "900" {
		t.Fatalf("expires = %q", u.Query().Get("X-Amz-Expires"))
	}
}

func TestHeadExistingAndMissing(t *testing.T) {
	_, c := fakeR2(t)
	n, err := c.Head(context.Background(), "ada.flac")
	if err != nil || n != 4321 {
		t.Fatalf("Head ada = %d/%v", n, err)
	}
	if _, err := c.Head(context.Background(), "hilang.flac"); !errors.Is(err, storage.ErrNotExist) {
		t.Fatalf("Head hilang = %v, mau ErrNotExist", err)
	}
}

func TestPutSignsBodyHash(t *testing.T) {
	_, c := fakeR2(t)
	body := strings.NewReader("fLaC-ish bytes")
	sum := sha256.Sum256([]byte("fLaC-ish bytes"))
	if err := c.Put(context.Background(), "Tulus/a.flac", body, int64(body.Len()), "audio/flac", hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("Put: %v", err)
	}
}

// TestOpenServesRanges membuktikan jalur cadangan /media benar-benar meminta
// byte yang diminta, bukan seluruh objek.
func TestOpenServesRanges(t *testing.T) {
	_, c := fakeR2(t)
	r, err := c.Open(context.Background(), "x.flac", 10)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	buf := make([]byte, 3)
	if n, err := r.Read(buf); err != nil || n != 3 || string(buf) != "abc" {
		t.Fatalf("Read awal = %q/%d/%v", buf, n, err)
	}
	if _, err := r.Seek(7, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	rest, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if got := string(rest); got != "hij" {
		t.Fatalf("sisa = %q, mau %q", got, "hij")
	}
}

// TestPresignRejectsBadTTL menjaga agar TTL tidak pernah nol/negatif (URL tanpa
// masa berlaku) atau melewati batas S3.
func TestPresignRejectsBadTTL(t *testing.T) {
	_, c := fakeR2(t)
	for _, ttl := range []time.Duration{0, -time.Second, 8 * 24 * time.Hour} {
		if _, _, err := c.Presign(context.Background(), "a.flac", ttl); err == nil {
			t.Fatalf("ttl %v diterima, mau error", ttl)
		}
	}
}

func TestPrefixPrepended(t *testing.T) {
	srv, _ := fakeR2(t)
	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "b", Endpoint: srv.URL, Prefix: "/musik/",
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw, _, err := c.Presign(context.Background(), "Tulus/a.flac", time.Minute)
	if err != nil {
		t.Fatalf("Presign: %v", err)
	}
	if !strings.Contains(raw, "/b/musik/Tulus/a.flac") {
		t.Fatalf("prefix tidak dipakai: %s", raw)
	}
}

func TestNewValidates(t *testing.T) {
	cases := []Config{
		{Bucket: "b", AccountID: "a"},                    // tanpa kredensial
		{AccessKey: "k", SecretKey: "s", AccountID: "a"}, // tanpa bucket
		{AccessKey: "k", SecretKey: "s", Bucket: "b"},    // tanpa account/endpoint
		{AccessKey: "k", SecretKey: "s", Bucket: "b", Endpoint: "ftp://x"},
	}
	for i, cfg := range cases {
		if _, err := New(cfg); err == nil {
			t.Errorf("kasus %d: konfigurasi tidak valid diterima", i)
		}
	}
}

var _ = fmt.Sprintf

// TestListUsesPrefixAndPagination memastikan ListObjectsV2 menandatangani query
// yang benar, memakai path bucket tanpa garis miring, dan mengembalikan key
// relatif terhadap R2_PREFIX — key itulah yang dipakai tracks.path.
func TestListUsesPrefixAndPagination(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bank-music-flac" {
			t.Errorf("path = %q, mau /bank-music-flac (tanpa garis miring)", r.URL.Path)
		}
		gotQuery = r.URL.Query()
		if auth := r.Header.Get("Authorization"); !strings.HasPrefix(auth, algorithm+" Credential=") {
			t.Errorf("Authorization = %q", auth)
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <IsTruncated>true</IsTruncated>
  <NextContinuationToken>tok-2</NextContinuationToken>
  <Contents>
    <Key>Music/Tulus/Kelana/02. Kelana.flac</Key>
    <Size>14225407</Size>
    <LastModified>2026-12-10T09:00:00.000Z</LastModified>
  </Contents>
  <CommonPrefixes><Prefix>Music/Hindia/</Prefix></CommonPrefixes>
</ListBucketResult>`)
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank-music-flac", Endpoint: srv.URL, Prefix: "Music",
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	page, err := c.List(context.Background(), "Tulus/", "/", "tok-1", 50)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := gotQuery.Get("prefix"); got != "Music/Tulus/" {
		t.Errorf("prefix terkirim = %q, mau Music/Tulus/", got)
	}
	if got := gotQuery.Get("continuation-token"); got != "tok-1" {
		t.Errorf("token = %q", got)
	}
	if got := gotQuery.Get("list-type"); got != "2" {
		t.Errorf("list-type = %q", got)
	}
	if got := gotQuery.Get("max-keys"); got != "50" {
		t.Errorf("max-keys = %q", got)
	}
	if len(page.Objects) != 1 || page.Objects[0].Key != "Tulus/Kelana/02. Kelana.flac" {
		t.Fatalf("objek = %+v, mau key tanpa awalan Music/", page.Objects)
	}
	if page.Objects[0].Size != 14225407 {
		t.Errorf("size = %d", page.Objects[0].Size)
	}
	if len(page.Prefixes) != 1 || page.Prefixes[0] != "Hindia/" {
		t.Fatalf("common prefix = %v, mau Hindia/", page.Prefixes)
	}
	if page.Next != "tok-2" {
		t.Errorf("Next = %q, mau tok-2", page.Next)
	}
}

func TestCopyObjectSignsCopySource(t *testing.T) {
	var (
		gotMethod     string
		gotRawPath    string
		gotCopySource string
		gotAuth       string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotRawPath = r.URL.EscapedPath()
		gotCopySource = r.Header.Get("x-amz-copy-source")
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `<CopyObjectResult><ETag>"abc"</ETag></CopyObjectResult>`)
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank-music-flac", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := c.Copy(context.Background(), "Ariana Grande - bye.flac", "Ariana Grande/eternal sunshine/bye.flac"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("method = %q, mau PUT", gotMethod)
	}
	if gotRawPath != "/bank-music-flac/Ariana%20Grande/eternal%20sunshine/bye.flac" {
		t.Fatalf("dst path = %q", gotRawPath)
	}
	if gotCopySource != "/bank-music-flac/Ariana%20Grande%20-%20bye.flac" {
		t.Fatalf("x-amz-copy-source = %q", gotCopySource)
	}
	if !strings.Contains(gotAuth, "x-amz-copy-source") {
		t.Fatalf("SignedHeaders tidak memuat x-amz-copy-source: %q", gotAuth)
	}
}

// TestStreamUsesSingleGETRequest memastikan Stream membaca objek besar (256 KiB)
// dalam tepat 1 permintaan HTTP GET (1 operasi Class B), bukan banyak GET Range 32 KiB.
func TestStreamUsesSingleGETRequest(t *testing.T) {
	payload := bytes.Repeat([]byte("FLACDATA"), 32<<10) // 256 KiB
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, mau GET", r.Method)
		}
		if r.URL.Path == "/bank/hilang.flac" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Range") != "" {
			t.Errorf("Stream tidak boleh mengirim Range: %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rc, size, err := c.Stream(context.Background(), "lagu.flac")
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer rc.Close()
	if size != int64(len(payload)) {
		t.Fatalf("size = %d, mau %d", size, len(payload))
	}
	var dst bytes.Buffer
	if _, err := io.Copy(&dst, rc); err != nil {
		t.Fatalf("io.Copy: %v", err)
	}
	if !bytes.Equal(dst.Bytes(), payload) {
		t.Fatalf("isi byte berbeda (%d vs %d)", dst.Len(), len(payload))
	}
	if hits != 1 {
		t.Fatalf("jumlah HTTP request = %d, mau tepat 1 (1 operasi Class B)", hits)
	}

	if _, _, err := c.Stream(context.Background(), "hilang.flac"); !errors.Is(err, storage.ErrNotExist) {
		t.Fatalf("404 error = %v, mau storage.ErrNotExist", err)
	}
}

// TestListRejectsDotDot: prefix dari UI tidak boleh bisa keluar dari R2_PREFIX.
func TestListRejectsDotDot(t *testing.T) {
	_, c := fakeR2(t)
	if _, err := c.List(context.Background(), "../../lain/", "/", "", 10); err == nil {
		t.Fatal("prefix '..' diterima, mau error")
	}
}

// TestStreamRangeAndOpenReuseSingleGET memastikan pembacaan Range besar (1 MiB)
// memakai tepat 1 request HTTP GET ke R2, bukan dipecah per 32 KiB.
func TestStreamRangeAndOpenReuseSingleGET(t *testing.T) {
	payload := bytes.Repeat([]byte("HIRES24B"), 128<<10) // 1 MiB
	hits := 0
	var lastRange string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		lastRange = r.Header.Get("Range")
		if r.URL.Path == "/bank/missing.flac" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "audio/flac")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(payload))
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// 1. StreamRange bounded 512 KiB -> tepat 1 GET dengan header Range persis.
	res, err := c.StreamRange(context.Background(), "hires.flac", 262144, 786431)
	if err != nil {
		t.Fatalf("StreamRange: %v", err)
	}
	got, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatalf("ReadAll StreamRange: %v", err)
	}
	if res.StatusCode != http.StatusPartialContent || lastRange != "bytes=262144-786431" {
		t.Fatalf("status=%d range=%q", res.StatusCode, lastRange)
	}
	if !bytes.Equal(got, payload[262144:786432]) {
		t.Fatalf("StreamRange payload mismatch (%d bytes)", len(got))
	}
	if hits != 1 {
		t.Fatalf("StreamRange hits = %d, want 1", hits)
	}

	// 2. StreamRange di luar ukuran -> ErrRangeNotSatisfiable.
	if _, err := c.StreamRange(context.Background(), "hires.flac", int64(len(payload)+10), -1); !errors.Is(err, storage.ErrRangeNotSatisfiable) {
		t.Fatalf("out-of-bounds StreamRange err = %v, want ErrRangeNotSatisfiable", err)
	}
	if _, err := c.StreamRange(context.Background(), "missing.flac", 0, 1023); !errors.Is(err, storage.ErrNotExist) {
		t.Fatalf("404 StreamRange err = %v, want ErrNotExist", err)
	}

	// 3. Open + io.Copy (buffer 32 KiB) untuk seluruh 1 MiB -> tepat 1 GET tambahan.
	hitsBeforeOpen := hits
	f, err := c.Open(context.Background(), "hires.flac", int64(len(payload)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var dst bytes.Buffer
	if _, err := io.Copy(&dst, f); err != nil {
		_ = f.Close()
		t.Fatalf("io.Copy Open: %v", err)
	}
	_ = f.Close()
	if !bytes.Equal(dst.Bytes(), payload) {
		t.Fatalf("Open payload mismatch (%d vs %d)", dst.Len(), len(payload))
	}
	if delta := hits - hitsBeforeOpen; delta != 1 {
		t.Fatalf("Open sequential 1 MiB made %d GET requests, want 1", delta)
	}
	if c.streamHTTP.Timeout != 0 {
		t.Fatalf("streamHTTP.Timeout = %v, want 0 (no whole-body deadline for long playback)", c.streamHTTP.Timeout)
	}
}

func TestStreamRangeRejectsUntrimmed200AndMismatched206(t *testing.T) {
	payload := []byte("0123456789abcdef")
	mode := "200"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "200":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		case "bad206":
			w.Header().Set("Content-Range", "bytes 4-7/16")
			w.Header().Set("Content-Length", "4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[4:8])
		}
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := c.StreamRange(context.Background(), "a.flac", 0, 3); !errors.Is(err, storage.ErrRangeUnsupported) {
		t.Fatalf("200 OK StreamRange err = %v, want ErrRangeUnsupported", err)
	}
	mode = "bad206"
	if _, err := c.StreamRange(context.Background(), "a.flac", 0, 3); err == nil {
		t.Fatal("mismatched Content-Range 206 accepted, want error")
	}
}

func TestOpenResumesAfterPrematureEOF(t *testing.T) {
	payload := bytes.Repeat([]byte("RESUME78"), 16<<10) // 128 KiB
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		var start int64
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &start)
		if start >= int64(len(payload)) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		// Hit 1: kirim 40 KiB lalu potong (EOF disertai byte).
		// Hit 2: kirim 0 byte lalu potong (EOF tanpa byte).
		// Hit 3: kirim sisa sampai selesai.
		chunk := payload[start:]
		switch hits {
		case 1:
			if len(chunk) > 40*1024 {
				chunk = chunk[:40*1024]
			}
		case 2:
			chunk = nil
		}
		end := start + int64(len(chunk)) - 1
		if end < start {
			end = start
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		if len(chunk) > 0 {
			_, _ = w.Write(chunk)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := New(Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	f, err := c.Open(context.Background(), "track.flac", int64(len(payload)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()
	var dst bytes.Buffer
	if _, err := io.Copy(&dst, f); err != nil {
		t.Fatalf("io.Copy resumed: %v", err)
	}
	if !bytes.Equal(dst.Bytes(), payload) {
		t.Fatalf("resumed payload mismatch: got %d, want %d", dst.Len(), len(payload))
	}
	if hits != 3 {
		t.Fatalf("expected 3 upstream GETs (truncated + empty EOF + remainder), got %d", hits)
	}
}
