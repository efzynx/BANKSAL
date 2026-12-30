// Package r2 adalah klien Cloudflare R2 (S3 API) tanpa SDK.
//
// Repo ini sengaja minimal: hanya golang.org/x/crypto dan modernc.org/sqlite.
// Karena itu SigV4 diimplementasikan sendiri, dan diuji terhadap vektor resmi
// AWS (lihat sigv4_test.go) — bukan terhadap dirinya sendiri.
//
// Yang dipakai addon hanya tiga hal: presign GET (klien mengambil byte langsung
// dari R2), HEAD (importer melewati objek yang sudah ada), dan PUT (unggahan).
package r2

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/storage"
)

const (
	algorithm = "AWS4-HMAC-SHA256"
	service   = "s3"
	// unsignedPayload dipakai untuk presigned URL: byte yang diambil klien tidak
	// pernah melewati server ini, jadi tidak ada yang bisa di-hash.
	unsignedPayload = "UNSIGNED-PAYLOAD"
	// defaultRegion: R2 memakai "auto"; S3 asli butuh region sebenarnya.
	defaultRegion = "auto"
)

// Config adalah kredensial dan alamat bucket.
type Config struct {
	AccountID string // R2_ACCOUNT_ID
	AccessKey string // R2_ACCESS_KEY_ID
	SecretKey string // R2_SECRET_ACCESS_KEY
	Bucket    string // R2_BUCKET
	Endpoint  string // R2_ENDPOINT — kosong = https://<account>.r2.cloudflarestorage.com
	Prefix    string // R2_PREFIX — awalan key objek, opsional
	Region    string // kosong = auto
	// HTTP boleh nil. Untuk presign tidak dipakai sama sekali.
	HTTP *http.Client
	// Now mengganti jam (test). Nilai harus UTC.
	Now func() time.Time
}

// Client adalah implementasi storage.Store di atas R2.
type Client struct {
	cfg        Config
	endpoint   *url.URL
	http       *http.Client
	streamHTTP *http.Client
}

// New memvalidasi konfigurasi dan menyiapkan klien. Kredensial kosong adalah
// error: pemanggil harus memilih storage lain secara eksplisit.
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.AccessKey) == "" || strings.TrimSpace(cfg.SecretKey) == "" {
		return nil, errors.New("r2: R2_ACCESS_KEY_ID dan R2_SECRET_ACCESS_KEY wajib diisi")
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errors.New("r2: R2_BUCKET wajib diisi")
	}
	raw := strings.TrimSpace(cfg.Endpoint)
	if raw == "" {
		if strings.TrimSpace(cfg.AccountID) == "" {
			return nil, errors.New("r2: R2_ACCOUNT_ID wajib diisi bila R2_ENDPOINT kosong")
		}
		raw = "https://" + cfg.AccountID + ".r2.cloudflarestorage.com"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("r2: R2_ENDPOINT %q tidak valid", cfg.Endpoint)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("r2: R2_ENDPOINT %q harus http(s)", cfg.Endpoint)
	}
	if cfg.Region == "" {
		cfg.Region = defaultRegion
	}
	var streamHTTP *http.Client
	if cfg.HTTP == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.MaxIdleConns = 64
		tr.MaxIdleConnsPerHost = 32
		tr.IdleConnTimeout = 90 * time.Second
		tr.ResponseHeaderTimeout = 30 * time.Second
		cfg.HTTP = &http.Client{
			Timeout:   5 * time.Minute,
			Transport: tr,
		}
		// Streaming responses (Stream/StreamRange/Open) must not share a fixed
		// whole-body deadline, otherwise playback > 5 minutes is cut off.
		streamHTTP = &http.Client{
			Timeout:   0,
			Transport: tr,
		}
	} else {
		cp := *cfg.HTTP
		cp.Timeout = 0
		streamHTTP = &cp
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Client{cfg: cfg, endpoint: u, http: cfg.HTTP, streamHTTP: streamHTTP}, nil
}

// objectPath menyusun path gaya S3 (/<bucket>/<prefix><key>) dan meng-encode
// setiap segmen. Kunci objek berasal dari nama berkas, jadi bisa berisi spasi
// atau karakter non-ASCII.
func (c *Client) objectPath(key string) string {
	key = strings.TrimPrefix(key, "/")
	if p := strings.Trim(c.cfg.Prefix, "/"); p != "" {
		key = p + "/" + key
	}
	return "/" + c.cfg.Bucket + "/" + uriEncode(key, false)
}

// Presign membuat URL GET bertanda tangan dengan masa berlaku ttl.
//
// ok selalu true bila tidak ada error: R2 memang bisa memberi URL langsung.
func (c *Client) Presign(_ context.Context, key string, ttl time.Duration) (string, bool, error) {
	u, err := c.presign(http.MethodGet, key, ttl)
	if err != nil {
		return "", false, err
	}
	return u, true, nil
}

// presign membangun URL bertanda tangan untuk satu objek.
func (c *Client) presign(method, key string, ttl time.Duration) (string, error) {
	enc := c.objectPath(key)
	q, err := c.presignQuery(method, enc, c.endpoint.Host, ttl)
	if err != nil {
		return "", err
	}
	// Path di canonical request sudah ter-encode sekali (itu yang ditandatangani).
	// url.URL.Path berisi bentuk ter-decode, sedangkan RawPath menyimpan bentuk
	// ter-encode; mengisi Path dengan string ber-% membuat String() meng-escape
	// ulang menjadi %2520 dan signature tidak lagi cocok dengan path yang
	// dikirim — R2 menjawab 403 tanpa menjelaskan sebabnya.
	decoded, err := url.PathUnescape(enc)
	if err != nil {
		return "", fmt.Errorf("r2: pathobjek %q tidak bisa di-decode: %w", key, err)
	}
	u := *c.endpoint
	u.Path = decoded
	u.RawPath = enc
	u.RawQuery = q
	return u.String(), nil
}

// presignQuery menghasilkan query bertanda tangan untuk host+path tertentu.
// host dipisahkan supaya vektor uji resmi AWS (yang memakai virtual-host style)
// bisa dibuktikan terhadap fungsi yang sama dengan yang menandatangani R2.
func (c *Client) presignQuery(method, path, host string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.New("r2: ttl presign harus > 0")
	}
	// Batas keras S3: 7 hari. BANKSAL sendiri memakai 900 detik.
	if ttl > 7*24*time.Hour {
		return "", errors.New("r2: ttl presign maksimal 7 hari")
	}
	now := c.cfg.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	scope := dateStamp + "/" + c.cfg.Region + "/" + service + "/aws4_request"

	q := url.Values{}
	q.Set("X-Amz-Algorithm", algorithm)
	q.Set("X-Amz-Credential", c.cfg.AccessKey+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", fmt.Sprintf("%d", int(ttl/time.Second)))
	q.Set("X-Amz-SignedHeaders", "host")

	canonicalHeaders := "host:" + host + "\n"
	canonicalRequest := strings.Join([]string{
		method,
		path,
		canonicalQuery(q),
		canonicalHeaders,
		"host",
		unsignedPayload,
	}, "\n")

	sig := sign(c.cfg.SecretKey, c.cfg.Region, dateStamp, amzDate, canonicalRequest)
	q.Set("X-Amz-Signature", sig)
	return canonicalQuery(q), nil
}

// Head mengembalikan ukuran objek.
func (c *Client) Head(ctx context.Context, key string) (int64, error) {
	resp, err := c.do(ctx, http.MethodHead, key, nil, 0, "", "")
	if err != nil {
		return 0, err
	}
	defer drainClose(resp)
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.ContentLength, nil
	case http.StatusNotFound:
		return 0, storage.ErrNotExist
	default:
		return 0, statusError("HEAD", key, resp)
	}
}

// Put mengunggah objek. sha256Hex wajib: S3 menandatangani hash body, dan
// importer sudah menghitungnya saat membaca berkas (tidak ada pembacaan kedua).
func (c *Client) Put(ctx context.Context, key string, r io.Reader, size int64, contentType, sha256Hex string) error {
	if sha256Hex == "" {
		return errors.New("r2: Put membutuhkan sha256 isi objek")
	}
	resp, err := c.do(ctx, http.MethodPut, key, io.LimitReader(r, size), size, contentType, strings.ToLower(sha256Hex))
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode/100 != 2 {
		return statusError("PUT", key, resp)
	}
	return nil
}

// Delete menghapus objek.
func (c *Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, 0, "", emptySHA256)
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return statusError("DELETE", key, resp)
	}
	return nil
}

// Copy menyalin objek sisi server di dalam bucket yang sama (S3 CopyObject)
// tanpa mengalirkan byte audio lewat server konsol.
func (c *Client) Copy(ctx context.Context, srcKey, dstKey string) error {
	extra := map[string]string{
		"x-amz-copy-source": c.objectPath(srcKey),
	}
	resp, err := c.signedDoExtra(ctx, http.MethodPut, c.objectPath(dstKey), nil, nil, 0, "", emptySHA256, extra)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("r2: COPY %s -> %s: HTTP %d: %s", srcKey, dstKey, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// Sesuai spesifikasi S3, CopyObject bisa mengembalikan HTTP 200 dengan
	// elemen <Error> bila penyalinan gagal di tengah jalan.
	if strings.Contains(string(body), "<Error>") {
		return fmt.Errorf("r2: COPY %s -> %s gagal: %s", srcKey, dstKey, strings.TrimSpace(string(body)))
	}
	return nil
}

// Open mengembalikan reader untuk proxy Range. Implementasinya melakukan satu
// GET ber-Range per Read: cukup benar untuk cadangan, tapi jalur utama R2 adalah
// presigned URL (klien mengambil langsung), jadi ini tidak dipakai rutin.
func (c *Client) Open(ctx context.Context, key string, size int64) (io.ReadSeekCloser, error) {
	if size <= 0 {
		n, err := c.Head(ctx, key)
		if err != nil {
			return nil, err
		}
		size = n
	}
	return &objectReader{ctx: ctx, c: c, key: key, size: size}, nil
}

// Stream membuka satu koneksi GET penuh ke R2 (1 operasi Class B, tanpa HEAD
// terpisah dan tanpa ratusan Range 32 KiB). Pemanggil wajib menutup reader.
func (c *Client) Stream(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	resp, err := c.doWithClient(c.streamHTTP, ctx, http.MethodGet, key, nil, 0, "", emptySHA256)
	if err != nil {
		return nil, 0, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, resp.ContentLength, nil
	case http.StatusNotFound:
		drainClose(resp)
		return nil, 0, storage.ErrNotExist
	default:
		defer drainClose(resp)
		return nil, 0, statusError("GET", key, resp)
	}
}

// StreamRange membuka tepat 1 permintaan GET Range ke R2 untuk rentang
// [start, end] inklusif (atau bytes=start- bila end < 0).
func (c *Client) StreamRange(ctx context.Context, key string, start, end int64) (*storage.RangeStreamResult, error) {
	if start < 0 || (end >= 0 && end < start) {
		return nil, storage.ErrRangeNotSatisfiable
	}
	rangeVal := fmt.Sprintf("bytes=%d-", start)
	if end >= start {
		rangeVal = fmt.Sprintf("bytes=%d-%d", start, end)
	}
	resp, err := c.doRange(ctx, key, rangeVal)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		cr := resp.Header.Get("Content-Range")
		rs, re, total, ok := parseContentRange(cr)
		if !ok || rs != start || (end >= start && re > end) {
			drainClose(resp)
			return nil, fmt.Errorf("r2: invalid Content-Range %q for %s (requested %d-%d)", cr, key, start, end)
		}
		length := re - rs + 1
		if resp.ContentLength >= 0 && resp.ContentLength != length {
			drainClose(resp)
			return nil, fmt.Errorf("r2: Content-Length %d mismatch Content-Range %q for %s", resp.ContentLength, cr, key)
		}
		return &storage.RangeStreamResult{
			Body:          resp.Body,
			StatusCode:    http.StatusPartialContent,
			ContentRange:  cr,
			ContentLength: length,
			TotalSize:     total,
		}, nil
	case http.StatusOK:
		// Upstream ignored Range; do not forward an untrimmed full track as a range response.
		drainClose(resp)
		return nil, storage.ErrRangeUnsupported
	case http.StatusNotFound:
		drainClose(resp)
		return nil, storage.ErrNotExist
	case http.StatusRequestedRangeNotSatisfiable:
		cr := resp.Header.Get("Content-Range")
		total := parseContentRangeTotal(cr)
		drainClose(resp)
		return &storage.RangeStreamResult{
			StatusCode:   http.StatusRequestedRangeNotSatisfiable,
			ContentRange: cr,
			TotalSize:    total,
		}, storage.ErrRangeNotSatisfiable
	default:
		defer drainClose(resp)
		return nil, statusError("GET", key, resp)
	}
}

func (c *Client) doRange(ctx context.Context, key, rangeVal string) (*http.Response, error) {
	path := c.objectPath(key)
	now := c.cfg.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	scope := dateStamp + "/" + c.cfg.Region + "/" + service + "/aws4_request"

	headers := map[string]string{
		"host":                 c.endpoint.Host,
		"range":                rangeVal,
		"x-amz-content-sha256": emptySHA256,
		"x-amz-date":           amzDate,
	}
	canonicalRequest := strings.Join([]string{
		http.MethodGet, path, "", canonicalHeaders(headers), signedHeaders(headers), emptySHA256,
	}, "\n")
	sig := sign(c.cfg.SecretKey, c.cfg.Region, dateStamp, amzDate, canonicalRequest)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.endpoint.Scheme+"://"+c.endpoint.Host+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", rangeVal)
	req.Header.Set("x-amz-content-sha256", emptySHA256)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("Authorization", fmt.Sprintf(
		"%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		algorithm, c.cfg.AccessKey, scope, signedHeaders(headers), sig))

	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("r2: GET range %s: %w", key, err)
	}
	return resp, nil
}

func parseContentRange(cr string) (start, end, total int64, ok bool) {
	cr = strings.TrimSpace(cr)
	if !strings.HasPrefix(cr, "bytes ") {
		return 0, 0, 0, false
	}
	spec := strings.TrimSpace(cr[len("bytes "):])
	slash := strings.IndexByte(spec, '/')
	if slash <= 0 {
		return 0, 0, 0, false
	}
	rangePart := strings.TrimSpace(spec[:slash])
	totalPart := strings.TrimSpace(spec[slash+1:])
	dash := strings.IndexByte(rangePart, '-')
	if dash <= 0 {
		return 0, 0, 0, false
	}
	s, err := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	if err != nil || s < 0 {
		return 0, 0, 0, false
	}
	e, err := strconv.ParseInt(strings.TrimSpace(rangePart[dash+1:]), 10, 64)
	if err != nil || e < s {
		return 0, 0, 0, false
	}
	if totalPart == "*" {
		return s, e, 0, true
	}
	tot, err := strconv.ParseInt(totalPart, 10, 64)
	if err != nil || tot <= e {
		return 0, 0, 0, false
	}
	return s, e, tot, true
}

func parseContentRangeTotal(cr string) int64 {
	slash := strings.LastIndexByte(cr, '/')
	if slash < 0 {
		return 0
	}
	raw := strings.TrimSpace(cr[slash+1:])
	if raw == "" || raw == "*" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// objectRoot adalah path bucket tanpa objek, dipakai operasi tingkat bucket
// seperti ListObjectsV2. Tanpa garis miring akhir: itu bentuk yang
// ditandatangani S3.
func (c *Client) objectRoot() string { return "/" + c.cfg.Bucket }

// List mendaftar objek di bawah prefix (relatif terhadap R2_PREFIX).
// delimiter "/" mengelompokkan satu tingkat (folder semu).
//
// Key yang dikembalikan sudah dipotong dari R2_PREFIX, jadi UI tidak pernah
// melihat awalan bucket — dan tombol "indeks" memakai key yang sama dengan
// kolom tracks.path.
func (c *Client) List(ctx context.Context, prefix, delimiter, token string, max int) (storage.ListPage, error) {
	var page storage.ListPage
	if max <= 0 || max > 1000 {
		max = 200
	}
	if strings.Contains(prefix, "..") {
		return page, fmt.Errorf("r2: prefix %q tidak boleh memuat '..'", prefix)
	}
	q := url.Values{}
	q.Set("list-type", "2")
	q.Set("max-keys", strconv.Itoa(max))
	if delimiter != "" {
		q.Set("delimiter", delimiter)
	}
	if token != "" {
		q.Set("continuation-token", token)
	}
	if full := c.fullPrefix(prefix); full != "" {
		q.Set("prefix", full)
	}

	resp, err := c.signedDo(ctx, http.MethodGet, c.objectRoot(), q, nil, 0, "", "")
	if err != nil {
		return page, err
	}
	defer drainClose(resp)
	if resp.StatusCode != http.StatusOK {
		return page, statusError("LIST", prefix, resp)
	}
	var doc listBucketResult
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc); err != nil {
		return page, fmt.Errorf("r2: baca daftar objek: %w", err)
	}
	for _, o := range doc.Contents {
		page.Objects = append(page.Objects, storage.ObjectInfo{
			Key:          c.trimPrefix(o.Key),
			Size:         o.Size,
			LastModified: parseS3Time(o.LastModified),
		})
	}
	for _, p := range doc.CommonPrefixes {
		page.Prefixes = append(page.Prefixes, c.trimPrefix(p.Prefix))
	}
	if doc.IsTruncated {
		page.Next = doc.NextContinuationToken
	}
	return page, nil
}

// fullPrefix menggabungkan R2_PREFIX dengan prefix relatif dari UI.
func (c *Client) fullPrefix(prefix string) string {
	p := strings.Trim(c.cfg.Prefix, "/")
	prefix = strings.TrimPrefix(prefix, "/")
	switch {
	case p == "":
		return prefix
	case prefix == "":
		return p + "/"
	default:
		return p + "/" + prefix
	}
}

// trimPrefix memotong R2_PREFIX dari key S3 supaya cocok dengan tracks.path.
func (c *Client) trimPrefix(key string) string {
	p := strings.Trim(c.cfg.Prefix, "/")
	if p == "" {
		return key
	}
	return strings.TrimPrefix(key, p+"/")
}

// Do menjalankan satu request bertanda tangan header (SigV4 Authorization).
func (c *Client) do(ctx context.Context, method, key string, body io.Reader, size int64, contentType, payloadHash string) (*http.Response, error) {
	return c.signedDoWithClient(c.http, ctx, method, c.objectPath(key), nil, body, size, contentType, payloadHash, nil)
}

func (c *Client) doWithClient(hc *http.Client, ctx context.Context, method, key string, body io.Reader, size int64, contentType, payloadHash string) (*http.Response, error) {
	return c.signedDoWithClient(hc, ctx, method, c.objectPath(key), nil, body, size, contentType, payloadHash, nil)
}

// signedDo adalah inti request bertanda tangan. Query dipisahkan supaya operasi
// tingkat bucket (ListObjectsV2) bisa menandatangani parameter yang dikirim,
// bukan path objek.
func (c *Client) signedDo(ctx context.Context, method, path string, query url.Values, body io.Reader, size int64, contentType, payloadHash string) (*http.Response, error) {
	return c.signedDoWithClient(c.http, ctx, method, path, query, body, size, contentType, payloadHash, nil)
}

func (c *Client) signedDoExtra(ctx context.Context, method, path string, query url.Values, body io.Reader, size int64, contentType, payloadHash string, extra map[string]string) (*http.Response, error) {
	return c.signedDoWithClient(c.http, ctx, method, path, query, body, size, contentType, payloadHash, extra)
}

func (c *Client) signedDoWithClient(hc *http.Client, ctx context.Context, method, path string, query url.Values, body io.Reader, size int64, contentType, payloadHash string, extra map[string]string) (*http.Response, error) {
	if payloadHash == "" {
		payloadHash = emptySHA256
	}
	now := c.cfg.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	scope := dateStamp + "/" + c.cfg.Region + "/" + service + "/aws4_request"

	headers := map[string]string{
		"host":                 c.endpoint.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if contentType != "" {
		headers["content-type"] = contentType
	}
	for k, v := range extra {
		headers[strings.ToLower(k)] = v
	}

	canonicalRequest := strings.Join([]string{
		method,
		path,
		canonicalQuery(query),
		canonicalHeaders(headers),
		signedHeaders(headers),
		payloadHash,
	}, "\n")
	sig := sign(c.cfg.SecretKey, c.cfg.Region, dateStamp, amzDate, canonicalRequest)

	rawURL := c.endpoint.Scheme + "://" + c.endpoint.Host + path
	if len(query) > 0 {
		rawURL += "?" + canonicalQuery(query)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("r2: susun request: %w", err)
	}
	if size > 0 {
		req.ContentLength = size
	}
	for k, v := range headers {
		if k == "host" {
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", fmt.Sprintf(
		"%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		algorithm, c.cfg.AccessKey, scope, signedHeaders(headers), sig))

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("r2: %s %s: %w", method, path, err)
	}
	return resp, nil
}

// ---- SigV4 -----------------------------------------------------------------

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// listBucketResult adalah subset ListBucketResult S3 yang kita pakai.
type listBucketResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
	CommonPrefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
}

// parseS3Time membaca waktu ISO-8601 S3. Waktu yang tidak terbaca menjadi nol
// (UI menampilkan "—"), bukan error yang menggagalkan seluruh daftar.
func parseS3Time(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// sign menghitung signature SigV4 untuk service s3.
func sign(secret, region, dateStamp, amzDate, canonicalRequest string) string {
	return signWithService(secret, region, service, dateStamp, amzDate, canonicalRequest)
}

// signWithService adalah inti SigV4. service diparameterkan supaya vektor uji
// resmi AWS (yang memakai service "service") bisa dipakai apa adanya.
func signWithService(secret, region, svc, dateStamp, amzDate, canonicalRequest string) string {
	scope := dateStamp + "/" + region + "/" + svc + "/aws4_request"
	stringToSign := strings.Join([]string{
		algorithm,
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	key := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, svc)
	key = hmacSHA256(key, "aws4_request")
	return hex.EncodeToString(hmacSHA256(key, stringToSign))
}

// canonicalQuery menyusun query kanonik: nama dan nilai di-encode RFC 3986,
// diurutkan berdasarkan nama lalu nilai.
func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		values := append([]string(nil), q[k]...)
		sort.Strings(values)
		for j, v := range values {
			if i > 0 || j > 0 {
				b.WriteByte('&')
			}
			b.WriteString(uriEncode(k, true))
			b.WriteByte('=')
			b.WriteString(uriEncode(v, true))
		}
	}
	return b.String()
}

// canonicalHeaders menyusun "name:value\n" terurut. Nama header sudah lowercase,
// dan nilai dinormalisasi: spasi/tab berurutan di dalam nilai diciutkan menjadi
// satu spasi. Vektor resmi AWS get-header-value-trim membuktikannya
// ("a   b   c" → "a b c"); tanpa penciutan, signature berbeda dari yang AWS
// hitung dan R2 menjawab 403 tanpa menjelaskan sebabnya.
func canonicalHeaders(h map[string]string) string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		b.WriteString(k)
		b.WriteByte(':')
		b.WriteString(normalizeHeaderValue(h[k]))
		b.WriteByte('\n')
	}
	return b.String()
}

// normalizeHeaderValue memotong spasi pinggir dan menciutkan spasi/tab
// berurutan di tengah nilai menjadi satu spasi.
func normalizeHeaderValue(v string) string {
	v = strings.TrimSpace(v)
	if !strings.ContainsAny(v, "\t\n\r  ") {
		return v
	}
	var b strings.Builder
	b.Grow(len(v))
	space := false
	for _, r := range v {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// signedHeaders mengembalikan daftar nama header terurut dipisah ';'.
func signedHeaders(h map[string]string) string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ";")
}

// uriEncode meng-encode sesuai RFC 3986: hanya A-Z a-z 0-9 - _ . ~ yang
// dibiarkan. encodeSlash=false mempertahankan '/' (path objek).
func uriEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	b.Grow(len(s) + len(s)/4)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.', ch == '~':
			b.WriteByte(ch)
		case ch == '/' && !encodeSlash:
			b.WriteByte(ch)
		default:
			const hexDigits = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hexDigits[ch>>4])
			b.WriteByte(hexDigits[ch&0x0f])
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// statusError mengubah respons gagal menjadi error yang menyebut operasi dan
// key, dengan potongan body untuk diagnosis (R2 mengirim XML <Error>).
func statusError(op, key string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("r2: %s %s: HTTP %d: %s", op, key, resp.StatusCode, strings.TrimSpace(string(body)))
}

// drainClose menutup body sambil menghabiskan sisa byte supaya koneksi bisa
// dipakai ulang.
func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
}

// objectReader membaca objek lewat satu aliran GET Range berkesinambungan.
// Pembacaan sekuensial memakai ulang body HTTP yang sama (tanpa memecah
// menjadi ribuan GET 32 KiB), dan hanya membuka aliran baru bila Seek berpindah.
type objectReader struct {
	ctx     context.Context
	c       *Client
	key     string
	size    int64
	off     int64
	body    io.ReadCloser
	bodyOff int64
}

func (o *objectReader) closeBody() {
	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
}

func (o *objectReader) Read(p []byte) (int, error) {
	if o.off >= o.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	const maxResumeRetries = 3
	for attempt := 0; attempt <= maxResumeRetries; attempt++ {
		if o.body != nil && o.bodyOff != o.off {
			o.closeBody()
		}
		if o.body == nil {
			rangeVal := fmt.Sprintf("bytes=%d-", o.off)
			resp, err := o.c.doRange(o.ctx, o.key, rangeVal)
			if err != nil {
				return 0, err
			}
			if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
				defer drainClose(resp)
				if resp.StatusCode == http.StatusNotFound {
					return 0, storage.ErrNotExist
				}
				return 0, statusError("GET", o.key, resp)
			}
			if resp.StatusCode == http.StatusOK && o.off > 0 {
				if _, err := io.CopyN(io.Discard, resp.Body, o.off); err != nil {
					_ = resp.Body.Close()
					return 0, err
				}
			}
			o.body = resp.Body
			o.bodyOff = o.off
		}

		limit := int64(len(p))
		if rem := o.size - o.off; limit > rem {
			limit = rem
		}
		n, err := o.body.Read(p[:limit])
		o.off += int64(n)
		o.bodyOff += int64(n)
		if err == nil {
			return n, nil
		}
		o.closeBody()
		if err == io.EOF {
			if o.off >= o.size {
				return n, io.EOF
			}
			// Premature EOF before expected size: return bytes read so far (next Read
			// resumes at updated offset), or immediately reopen if 0 bytes arrived.
			if n > 0 {
				return n, nil
			}
			if attempt < maxResumeRetries {
				continue
			}
			return 0, io.ErrUnexpectedEOF
		}
		// Transient read error mid-stream: preserve progress if bytes arrived or retry if ctx alive.
		if n > 0 {
			return n, nil
		}
		if o.ctx.Err() == nil && attempt < maxResumeRetries {
			continue
		}
		return 0, err
	}
	return 0, io.ErrUnexpectedEOF
}

func (o *objectReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		o.off = offset
	case io.SeekCurrent:
		o.off += offset
	case io.SeekEnd:
		o.off = o.size + offset
	default:
		return 0, errors.New("r2: whence tidak dikenal")
	}
	if o.off < 0 {
		o.off = 0
	}
	return o.off, nil
}

func (o *objectReader) Close() error {
	o.closeBody()
	return nil
}
