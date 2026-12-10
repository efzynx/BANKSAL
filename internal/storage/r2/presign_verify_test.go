package r2

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Berkas ini menjawab pertanyaan yang tidak bisa dijawab fakeR2 di client_test.go:
// apakah presigned URL yang kita keluarkan BENAR-BENAR diterima oleh server yang
// memverifikasi tanda tangan, lalu mengembalikan 206 untuk Range, 403 setelah
// TTL, dan byte asli (magic fLaC) — yaitu keempat butir §5.4 prompt.
//
// Verifikator di bawah sengaja ditulis ulang, tidak memanggil sign()/uriEncode()
// dari paket ini: ia merekonstruksi canonical request dari PATH DAN QUERY YANG
// DITERIMA (r.URL.EscapedPath(), bukan string internal kita). Kalau client
// meng-encode path dua kali, atau salah urut query, signature tidak akan cocok
// dan uji ini gagal — persis seperti R2 menjawab 403 tanpa menjelaskan sebabnya.
// Kebenaran sign() sendiri terhadap vektor resmi AWS dibuktikan sigv4_test.go.

// fakeClock adalah jam yang bisa dimajukan, supaya TTL bisa diuji tanpa
// benar-benar tidur 900 detik.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// encRFC3986 adalah encoder independen (tidak memakai uriEncode paket ini).
func encRFC3986(s string, keepSlash bool) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		unreserved := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~'
		if c == '/' && keepSlash {
			unreserved = true
		}
		if unreserved {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// signIndependently menghitung signature dari bahan mentah, tanpa memakai kode paket.
func signIndependently(secret, region, svc, dateStamp, term, amzDate, canonicalRequest string) string {
	scope := dateStamp + "/" + region + "/" + svc + "/" + term
	sum := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:]),
	}, "\n")

	kDate := hmacIndep([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacIndep(kDate, region)
	kService := hmacIndep(kRegion, svc)
	kSigning := hmacIndep(kService, term)
	return hex.EncodeToString(hmacIndep(kSigning, stringToSign))
}

// hmacIndep diberi nama terpisah dari hmacSHA256 di r2.go supaya jelas bahwa
// verifikator ini tidak memakai helper penandatangan milik implementasi.
func hmacIndep(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// verifyingS3 adalah S3 tiruan yang MENOLAK tanda tangan salah dan URL kedaluwarsa.
type verifyingS3 struct {
	t         *testing.T
	accessKey string
	secret    string
	bucket    string
	objects   map[string][]byte // kunci objek (tanpa "/<bucket>/")
	clk       *fakeClock
}

func (v *verifyingS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method != http.MethodGet {
		http.Error(w, "hanya GET", http.StatusMethodNotAllowed)
		return
	}
	if q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		v.fail(w, http.StatusBadRequest, "AuthorizationQueryParametersError", "bukan presigned SigV4")
		return
	}

	cred := q.Get("X-Amz-Credential")
	parts := strings.Split(cred, "/")
	if len(parts) != 5 || parts[0] != v.accessKey {
		v.fail(w, http.StatusForbidden, "InvalidAccessKeyId", "access key tidak dikenal")
		return
	}
	dateStamp, region, svc, term := parts[1], parts[2], parts[3], parts[4]

	amzDate := q.Get("X-Amz-Date")
	signedAt, err := time.Parse("20060102T150405Z", amzDate)
	if err != nil {
		v.fail(w, http.StatusBadRequest, "AuthorizationQueryParametersError", "X-Amz-Date tidak valid")
		return
	}
	expires, err := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil || expires <= 0 {
		v.fail(w, http.StatusBadRequest, "AuthorizationQueryParametersError", "X-Amz-Expires tidak valid")
		return
	}

	// ---- verifikasi tanda tangan dari request yang diterima ----
	cq := url.Values{}
	for k, vals := range q {
		if k == "X-Amz-Signature" {
			continue
		}
		cq[k] = vals
	}
	canonicalQuery := ""
	keys := make([]string, 0, len(cq))
	for k := range cq {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	first := true
	for _, k := range keys {
		vals := append([]string(nil), cq[k]...)
		for i := 0; i < len(vals); i++ {
			for j := i + 1; j < len(vals); j++ {
				if vals[j] < vals[i] {
					vals[i], vals[j] = vals[j], vals[i]
				}
			}
		}
		for _, val := range vals {
			if !first {
				canonicalQuery += "&"
			}
			first = false
			// Canonical query SigV4 meng-encode '/' menjadi %2F — termasuk di
			// dalam nilai X-Amz-Credential. keepSlash harus false di sini.
			canonicalQuery += encRFC3986(k, false) + "=" + encRFC3986(val, false)
		}
	}

	canonicalRequest := strings.Join([]string{
		r.Method,
		r.URL.EscapedPath(), // apa yang benar-benar diterima di kabel
		canonicalQuery,
		"host:" + r.Host + "\n",
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")

	want := signIndependently(v.secret, region, svc, dateStamp, term, amzDate, canonicalRequest)
	got := q.Get("X-Amz-Signature")
	if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		// Bandingkan juga dengan sign() milik paket atas canonical request yang
		// SAMA: kalau keduanya sama, berarti selisihnya ada di bahan (path/query/
		// host) bukan di aritmetika HMAC.
		debugPkg := sign(v.secret, region, dateStamp, amzDate, canonicalRequest)
		v.t.Logf("server-want=%s\n pkg-same-bahan=%s\n client-got=%s", want, debugPkg, got)
		v.fail(w, http.StatusForbidden, "SignatureDoesNotMatch", "signature tidak cocok")
		return
	}

	// ---- kedaluwarsa (S3: amzDate + expires) ----
	if v.clk.Now().UTC().After(signedAt.Add(time.Duration(expires) * time.Second)) {
		v.fail(w, http.StatusForbidden, "AccessDenied", "Request has expired")
		return
	}

	// ---- objek: kunci dari path yang diterima ----
	prefix := "/" + v.bucket + "/"
	esc := r.URL.EscapedPath()
	if !strings.HasPrefix(esc, prefix) {
		v.fail(w, http.StatusNotFound, "NoSuchBucket", esc)
		return
	}
	key, uerr := url.PathUnescape(strings.TrimPrefix(esc, prefix))
	if uerr != nil {
		v.fail(w, http.StatusBadRequest, "InvalidURI", uerr.Error())
		return
	}
	data, ok := v.objects[key]
	if !ok {
		v.fail(w, http.StatusNotFound, "NoSuchKey", "kunci tidak ada: "+key)
		return
	}

	// ---- Range ----
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "audio/flac")
	hdr := r.Header.Get("Range")
	if hdr == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	spec := strings.TrimPrefix(hdr, "bytes=")
	lo, hi, ok := strings.Cut(spec, "-")
	if !ok {
		v.fail(w, http.StatusBadRequest, "InvalidRange", hdr)
		return
	}
	start, err1 := strconv.ParseInt(lo, 10, 64)
	if err1 != nil || start < 0 || start >= int64(len(data)) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	last := int64(len(data)) - 1
	end := last
	if hi != "" {
		parsed, err2 := strconv.ParseInt(hi, 10, 64)
		if err2 != nil {
			v.fail(w, http.StatusBadRequest, "InvalidRange", hdr)
			return
		}
		if parsed < last {
			end = parsed
		}
	}
	if end < start {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	chunk := data[start : end+1]
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
	w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(chunk)
}

func (v *verifyingS3) fail(w http.ResponseWriter, code int, s3code, msg string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(code)
	fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>%s</Code><Message>%s</Message></Error>", s3code, msg)
}

// flacBytes membuat payload sintetis berukuran n dengan magic "fLaC" di depan,
// isinya tidak konstan supaya offset bisa dibuktikan (bukan hanya panjangnya).
func flacBytes(n int) []byte {
	b := make([]byte, n)
	copy(b, "fLaC")
	for i := 4; i < n; i++ {
		b[i] = byte(i % 251)
	}
	return b
}

func TestPresignEndToEndFourAssertions(t *testing.T) {
	const (
		accessKey = "AKIDTESTR2"
		secret    = "secretR2uji"
		bucket    = "bank-music-flac"
		// Kunci sengaja memuat spasi dan karakter non-ASCII: inilah yang dulu
		// berubah menjadi %2520 sehingga R2 menjawab 403.
		key = "Radiohead/OK Computer/01 - Airbag ünïcode.flac"
		ttl = 900 * time.Second
	)

	body := flacBytes(300000)
	clk := &fakeClock{t: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	v := &verifyingS3{
		t:         t,
		accessKey: accessKey,
		secret:    secret,
		bucket:    bucket,
		objects:   map[string][]byte{key: body},
		clk:       clk,
	}
	srv := httptest.NewServer(v)
	defer srv.Close()

	cli, err := New(Config{
		AccessKey: accessKey,
		SecretKey: secret,
		Bucket:    bucket,
		Endpoint:  srv.URL,
		Now:       clk.Now,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	presigned, ok, err := cli.Presign(t.Context(), key, ttl)
	if err != nil || !ok {
		t.Fatalf("Presign: ok=%v err=%v", ok, err)
	}
	t.Logf("presigned URL = %s", presigned)

	// fetch meniru curl -H 'Range: ...' "$URL" dan melaporkan "code size" seperti
	// %{http_code} %{size_download}.
	fetch := func(t *testing.T, rawurl, rangeHdr string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, rawurl, nil)
		if err != nil {
			t.Fatalf("susun request: %v", err)
		}
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 0, 4096)
		tmp := make([]byte, 4096)
		for {
			n, rerr := resp.Body.Read(tmp)
			buf = append(buf, tmp[:n]...)
			if rerr != nil {
				break
			}
		}
		t.Logf("curl -H 'Range: %s' \"$URL\"  ->  %d %d  (Content-Range: %q)",
			rangeHdr, resp.StatusCode, len(buf), resp.Header.Get("Content-Range"))
		return resp.StatusCode, buf
	}

	t.Run("1_range_awal_206_1024", func(t *testing.T) {
		code, got := fetch(t, presigned, "bytes=0-1023")
		if code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", code)
		}
		if len(got) != 1024 {
			t.Fatalf("size_download = %d, mau 1024", len(got))
		}
		if string(got[:4]) != "fLaC" {
			t.Fatalf("magic = %x, mau 664c6143", got[:4])
		}
	})

	t.Run("2_range_tengah_206_256", func(t *testing.T) {
		code, got := fetch(t, presigned, "bytes=200000-200255")
		if code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", code)
		}
		if len(got) != 256 {
			t.Fatalf("size_download = %d, mau 256", len(got))
		}
		if string(got) != string(body[200000:200256]) {
			t.Fatalf("byte di offset 200000 tidak cocok — Range salah alamat")
		}
	})

	t.Run("4_magic_flac", func(t *testing.T) {
		code, got := fetch(t, presigned, "bytes=0-3")
		if code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", code)
		}
		if hexOf := hex.EncodeToString(got); hexOf != "664c6143" {
			t.Fatalf("xxd -p = %s, mau 664c6143", hexOf)
		}
	})

	t.Run("3_kedaluwarsa_403", func(t *testing.T) {
		// Lebih dari BANKSAL_PRESIGN_TTL (900 dtk) — tanpa sleep.
		clk.Advance(ttl + time.Second)
		code, _ := fetch(t, presigned, "bytes=0-0")
		if code != http.StatusForbidden {
			t.Fatalf("status = %d setelah TTL lewat, mau 403", code)
		}
		// URL baru harus hidup lagi: kesalahan TTL tidak boleh menempel.
		fresh, _, err := cli.Presign(t.Context(), key, ttl)
		if err != nil {
			t.Fatalf("Presign ulang: %v", err)
		}
		if code, _ := fetch(t, fresh, "bytes=0-0"); code != http.StatusPartialContent {
			t.Fatalf("URL segar = %d, mau 206", code)
		}
	})

	// Diagnosis yang diminta kartu: 404 berarti kunci objek DB != path bucket.
	t.Run("diagnosa_404_kunci_beda", func(t *testing.T) {
		clk.Advance(-(ttl + time.Second)) // kembalikan jam
		missing, _, err := cli.Presign(t.Context(), "Folder/Salah/99 - Hantu.flac", ttl)
		if err != nil {
			t.Fatalf("Presign: %v", err)
		}
		if code, _ := fetch(t, missing, "bytes=0-3"); code != http.StatusNotFound {
			t.Fatalf("status = %d untuk kunci yang tidak ada, mau 404", code)
		}
	})

	// Secret salah harus 403, bukan 200: kalau verifikator ini terlalu longgar,
	// tiga uji di atas tidak membuktikan apa pun.
	t.Run("secret_salah_403", func(t *testing.T) {
		bad, err := New(Config{
			AccessKey: accessKey, SecretKey: "secret-yang-salah", Bucket: bucket,
			Endpoint: srv.URL, Now: clk.Now,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		u, _, err := bad.Presign(t.Context(), key, ttl)
		if err != nil {
			t.Fatalf("Presign: %v", err)
		}
		if code, _ := fetch(t, u, "bytes=0-3"); code != http.StatusForbidden {
			t.Fatalf("status = %d dengan secret salah, mau 403 (verifikator bocor)", code)
		}
	})
}
