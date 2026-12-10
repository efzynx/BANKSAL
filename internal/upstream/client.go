// Package upstream adalah klien HTTP katalog: pencarian, judul album, ukuran
// track, dan badan audio ber-Range (docs/ARCHITECTURE.md §8.6).
//
// Satu Client dipakai bersama oleh handler addon (search/release) dan oleh cache
// blok (ukuran + badan audio). Semua kegagalan diterjemahkan ke error bertipe
// supaya handler bisa memetakan 404/429/503 tanpa memeriksa string.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/bd-addon/internal/config"
)

const (
	// requestTimeout adalah batas satu permintaan JSON/ukuran (§8.6).
	requestTimeout = 15 * time.Second
	// titleTTL adalah umur cache judul album (§8.2, §8.6).
	titleTTL = 10 * time.Minute
	// maxBody membatasi badan JSON yang mau dibaca (katalog normalnya < 1 MiB).
	maxBody = 8 << 20
	// defaultRetryAfter dipakai bila upstream 429 tanpa Retry-After yang jelas.
	defaultRetryAfter = 5
	// defaultUserAgent dipakai bila config kosong.
	defaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// probeRange adalah jumlah byte yang diminta TrackSize (Range 0-0).
	probeRange = "bytes=0-0"
)

// ErrNotFound menandai track/release yang memang tidak ada di katalog (404).
var ErrNotFound = errors.New("upstream: tidak ditemukan")

// ErrUpstream menandai kegagalan upstream yang layak dicoba ulang: 5xx,
// timeout, koneksi putus, badan bukan JSON. Selalu dibungkus dengan detail.
var ErrUpstream = errors.New("upstream: gagal")

// ErrRateLimited adalah 429 dari upstream beserta detik tunggu yang diminta.
type ErrRateLimited struct {
	RetryAfter int
}

// ErrSessionRejected menandai 401/403 dari endpoint audio upstream: token `s`
// tidak ada, kedaluwarsa, atau ditolak. Tidak layak dicoba ulang di base lain
// karena gerbangnya ada di sesi, bukan di host.
var ErrSessionRejected = errors.New("upstream: sesi audio ditolak")

// Error memenuhi error.
func (e *ErrRateLimited) Error() string {
	return fmt.Sprintf("upstream: dibatasi (%d detik)", e.RetryAfter)
}

// Track adalah satu track mentah dari katalog. Bentuknya mengikuti apa yang
// dikirim upstream (trackId/id, artistNames, durasi milidetik).
type Track struct {
	ID          string
	Title       string
	ArtistNames []string
	DurationMS  float64 // milidetik, seperti di katalog
	Artwork     string
	ReleaseID   string
	ISRC        string
	Playable    bool // default true; hanya false bila upstream bilang begitu
}

// SearchPayload adalah hasil satu pencarian.
type SearchPayload struct {
	Tracks []Track
}

// wireTrack adalah bentuk JSON katalog. Beberapa kunci diterima dalam dua
// ejaan karena katalog tidak konsisten antar endpoint.
type wireTrack struct {
	TrackID     string   `json:"trackId"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	ArtistNames []string `json:"artistNames"`
	Artists     []string `json:"artists"`
	Artist      string   `json:"artist"`
	Duration    float64  `json:"duration"`
	Artwork     string   `json:"artwork"`
	ArtworkURL  string   `json:"artworkURL"`
	ArtworkURL2 string   `json:"artworkUrl"`
	ReleaseID   string   `json:"releaseId"`
	ReleaseID2  string   `json:"releaseID"`
	ISRC        string   `json:"isrc"`
	Playable    *bool    `json:"playable"`
}

type wireSearch struct {
	Tracks []wireTrack `json:"tracks"`
}

// toTrack menormalkan satu baris katalog.
func (w wireTrack) toTrack() Track {
	t := Track{
		ID:          firstNonEmpty(w.TrackID, w.ID),
		Title:       w.Title,
		ArtistNames: w.ArtistNames,
		DurationMS:  w.Duration,
		Artwork:     firstNonEmpty(w.Artwork, w.ArtworkURL, w.ArtworkURL2),
		ReleaseID:   firstNonEmpty(w.ReleaseID, w.ReleaseID2),
		ISRC:        w.ISRC,
		Playable:    true,
	}
	if len(t.ArtistNames) == 0 && len(w.Artists) > 0 {
		t.ArtistNames = w.Artists
	}
	if len(t.ArtistNames) == 0 && w.Artist != "" {
		t.ArtistNames = []string{w.Artist}
	}
	if w.Playable != nil {
		t.Playable = *w.Playable
	}
	return t
}

// Client adalah klien katalog. Aman dipakai bersamaan.
type Client struct {
	base        string
	fallbacks   []string
	streamBases []string
	ua          string

	// session menyediakan token `s` untuk endpoint audio. Nil jika operator
	// tidak mengonfigurasi sesi (URL dikirim apa adanya).
	session *sessionProvider

	// http dipakai untuk permintaan kecil (JSON, ukuran) dan punya timeout
	// total 15 detik.
	http *http.Client
	// stream dipakai untuk badan audio: tanpa timeout total, karena satu track
	// bisa berjam-jam; batasnya ctx pemanggil + watchdog stall.
	stream *http.Client

	mu     sync.Mutex
	titles map[string]titleEntry
	now    func() time.Time
}

type titleEntry struct {
	title string
	exp   time.Time
}

// New merakit Client dari config. Base kosong jatuh ke default §4.
func New(cfg *config.Config) *Client {
	if cfg == nil {
		cfg = &config.Config{}
	}
	base := normalizeBase(cfg.CatalogBase)
	if base == "" {
		base = "https://tracks.monochrome.st"
	}
	fallbacks := normalizeBases(cfg.UpstreamFallbacks)
	streams := normalizeBases(cfg.StreamBase)
	if len(streams) == 0 {
		streams = append([]string{base}, fallbacks...)
	}
	ua := strings.TrimSpace(cfg.UpstreamUserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: requestTimeout,
		ForceAttemptHTTP2:     true,
	}

	return &Client{
		base:        base,
		fallbacks:   fallbacks,
		streamBases: streams,
		ua:          ua,
		session:     newSessionProvider(cfg.UpstreamSession, cfg.UpstreamSessionFile),
		http:        &http.Client{Timeout: requestTimeout, Transport: transport},
		stream:      &http.Client{Transport: transport},
		titles:      make(map[string]titleEntry),
		now:         time.Now,
	}
}

// Search menjalankan pencarian katalog. 429 dikembalikan apa adanya (tanpa
// mencoba fallback): batas upstream berlaku untuk semua base.
func (c *Client) Search(ctx context.Context, q string) (SearchPayload, error) {
	var lastErr error
	for _, base := range c.catalogBases() {
		rawURL := base + "/search?q=" + url.QueryEscape(q)
		resp, err := c.do(ctx, c.http, rawURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		payload, err := decodeSearch(resp)
		if err != nil {
			if fatal(err) {
				return SearchPayload{}, err
			}
			lastErr = err
			continue
		}
		return payload, nil
	}
	return SearchPayload{}, wrapLast(lastErr, "search")
}

// ReleaseTitle mengambil judul satu release. Hasil sukses di-cache 10 menit;
// kegagalan tidak di-cache supaya rilis baru tetap bisa muncul.
//
// Path yang diminta adalah /release/<id> (§8.6). Katalog produksi hari ini
// melayani bentuk jamak /releases/<id>, jadi bentuk itu dicoba setelah yang
// pertama 404 — sumber daya yang sama, ejaan yang dipakai upstream.
func (c *Client) ReleaseTitle(ctx context.Context, id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", nil
	}
	now := c.now()
	c.mu.Lock()
	if e, ok := c.titles[id]; ok && now.Before(e.exp) {
		c.mu.Unlock()
		return e.title, nil
	}
	c.mu.Unlock()

	var lastErr error
	for _, base := range c.catalogBases() {
		for _, path := range releasePaths(id) {
			resp, err := c.do(ctx, c.http, base+path, nil)
			if err != nil {
				lastErr = err
				break
			}
			title, err := decodeTitle(resp)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					lastErr = err
					continue
				}
				if fatal(err) {
					return "", err
				}
				lastErr = err
				break
			}
			c.mu.Lock()
			c.titles[id] = titleEntry{title: title, exp: now.Add(titleTTL)}
			if len(c.titles) > 4096 {
				c.pruneTitlesLocked(now)
			}
			c.mu.Unlock()
			return title, nil
		}
	}
	return "", wrapLast(lastErr, "release")
}

// releasePaths mengembalikan ejaan path release yang dicoba, berurutan.
func releasePaths(id string) []string {
	esc := url.PathEscape(id)
	return []string{"/release/" + esc, "/releases/" + esc}
}

// SessionConfigured melaporkan apakah operator sudah menitipkan token `s`.
// Handler memakainya untuk membedakan "belum disetel" dari "kedaluwarsa".
func (c *Client) SessionConfigured() bool {
	return c != nil && c.session.enabled()
}

// audioURL merakit URL audio `<base>/track/<id>` dan menempelkan `?s=<token>`
// bila sesi dikonfigurasi. Tanpa token, URL dikirim apa adanya (perilaku lama).
func (c *Client) audioURL(base, id string) string {
	raw := base + "/track/" + url.PathEscape(id)
	tok := c.session.token()
	if c.session.consumeReadErr() {
		slog.Warn("upstream: file sesi audio tidak terbaca; token lama dipertahankan",
			"path", c.session.file)
	}
	if tok == "" {
		return raw
	}
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + "s=" + url.QueryEscape(tok)
}

// classifyAudio seperti classify, tetapi 401/403 diterjemahkan menjadi
// ErrSessionRejected: gerbang audio upstream memang berbasis sesi.
func (c *Client) classifyAudio(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		c.session.noteRejected()
		if c.session.consumeRejected() {
			configured := c.session.enabled()
			slog.Warn("upstream: endpoint audio menolak sesi",
				"status", resp.StatusCode, "sesi_dikonfigurasi", configured)
		}
		return fmt.Errorf("%w: HTTP %d", ErrSessionRejected, resp.StatusCode)
	}
	return classify(resp)
}

// TrackSize mengembalikan ukuran satu track lewat Range 0-0 dan Content-Range,
// dengan fallback base berurutan. Content-Length dipakai bila Content-Range
// tidak ada.
func (c *Client) TrackSize(ctx context.Context, id string) (int64, error) {
	var lastErr error
	for _, base := range c.streamBases {
		rawURL := c.audioURL(base, id)
		header := http.Header{}
		header.Set("Range", probeRange)
		header.Set("Accept", "*/*")
		resp, err := c.do(ctx, c.http, rawURL, header)
		if err != nil {
			lastErr = err
			continue
		}
		cerr := c.classifyAudio(resp)
		if cerr != nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if fatal(cerr) {
				return 0, cerr
			}
			lastErr = cerr
			continue
		}
		total := totalFrom(resp)
		// Badan tidak perlu dibaca: ukuran sudah ada di header, dan men-drain
		// body membuat TrackSize ikut menunggu upstream yang diam.
		resp.Body.Close()
		if total > 0 {
			return total, nil
		}
		lastErr = fmt.Errorf("%w: ukuran tidak diketahui", ErrUpstream)
	}
	return 0, wrapLast(lastErr, "track size")
}

// OpenTrack membuka badan audio [from, to] (inklusif). Status 200/206 dianggap
// sukses; selain itu dikembalikan sebagai error bertipe dengan body ditutup.
func (c *Client) OpenTrack(ctx context.Context, id string, from, to int64) (io.ReadCloser, int, error) {
	var lastErr error
	for _, base := range c.streamBases {
		rawURL := c.audioURL(base, id)
		header := http.Header{}
		header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
		header.Set("Accept", "*/*")
		resp, err := c.do(ctx, c.stream, rawURL, header)
		if err != nil {
			lastErr = err
			continue
		}
		switch {
		case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent:
			return resp.Body, resp.StatusCode, nil
		case resp.StatusCode == http.StatusNotFound:
			resp.Body.Close()
			return nil, resp.StatusCode, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests:
			ra := retryAfterSeconds(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			return nil, resp.StatusCode, &ErrRateLimited{RetryAfter: ra}
		default:
			cerr := c.classifyAudio(resp)
			resp.Body.Close()
			lastErr = cerr
			if fatal(cerr) {
				return nil, resp.StatusCode, cerr
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: tidak ada base audio", ErrUpstream)
	}
	return nil, 0, lastErr
}

// catalogBases mengembalikan CATALOG_BASE lalu UPSTREAM_FALLBACKS.
func (c *Client) catalogBases() []string {
	out := make([]string, 0, 1+len(c.fallbacks))
	if c.base != "" {
		out = append(out, c.base)
	}
	return append(out, c.fallbacks...)
}

// do menjalankan satu GET dengan UA + header tambahan.
func (c *Client) do(ctx context.Context, hc *http.Client, rawURL string, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	if header != nil {
		for k, vs := range header {
			for _, v := range vs {
				req.Header.Set(k, v)
			}
		}
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return resp, nil
}

// decodeSearch membaca badan search jadi SearchPayload.
func decodeSearch(resp *http.Response) (SearchPayload, error) {
	defer resp.Body.Close()
	if err := classify(resp); err != nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return SearchPayload{}, err
	}
	var doc wireSearch
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxBody))
	if err := dec.Decode(&doc); err != nil {
		return SearchPayload{}, fmt.Errorf("%w: badan search bukan JSON: %v", ErrUpstream, err)
	}
	out := SearchPayload{Tracks: make([]Track, 0, len(doc.Tracks))}
	for _, w := range doc.Tracks {
		out.Tracks = append(out.Tracks, w.toTrack())
	}
	return out, nil
}

// decodeTitle membaca judul release dari beberapa bentuk JSON yang mungkin.
func decodeTitle(resp *http.Response) (string, error) {
	defer resp.Body.Close()
	if err := classify(resp); err != nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", err
	}
	var doc struct {
		Title   string `json:"title"`
		Name    string `json:"name"`
		Release *struct {
			Title string `json:"title"`
			Name  string `json:"name"`
		} `json:"release"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxBody))
	if err := dec.Decode(&doc); err != nil {
		return "", fmt.Errorf("%w: badan release bukan JSON: %v", ErrUpstream, err)
	}
	if doc.Title != "" {
		return doc.Title, nil
	}
	if doc.Name != "" {
		return doc.Name, nil
	}
	if doc.Release != nil {
		return firstNonEmpty(doc.Release.Title, doc.Release.Name), nil
	}
	return "", nil
}

// classify menerjemahkan status non-2xx menjadi error bertipe.
func classify(resp *http.Response) error {
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return &ErrRateLimited{RetryAfter: retryAfterSeconds(resp.Header.Get("Retry-After"))}
	default:
		return fmt.Errorf("%w: HTTP %d", ErrUpstream, resp.StatusCode)
	}
}

// fatal melaporkan error yang tidak layak dicoba di base lain.
func fatal(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrSessionRejected) {
		return true
	}
	var rl *ErrRateLimited
	return errors.As(err, &rl)
}

// wrapLast memastikan error terakhir selalu bertipe ErrUpstream.
func wrapLast(err error, what string) error {
	if err == nil {
		return fmt.Errorf("%w: %s: tidak ada base", ErrUpstream, what)
	}
	return err
}

// totalFrom membaca ukuran dari Content-Range (`bytes 0-0/TOTAL`) atau
// Content-Length.
func totalFrom(resp *http.Response) int64 {
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if v, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil && v > 0 {
				return v
			}
		}
	}
	if resp.ContentLength > 0 {
		return resp.ContentLength
	}
	if v, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil && v > 0 {
		return v
	}
	return 0
}

// retryAfterSeconds membaca Retry-After dalam detik (bentuk tanggal jatuh ke
// default).
func retryAfterSeconds(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultRetryAfter
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return defaultRetryAfter
	}
	return n
}

// pruneTitlesLocked membuang cache judul yang sudah kedaluwarsa.
func (c *Client) pruneTitlesLocked(now time.Time) {
	for k, e := range c.titles {
		if now.After(e.exp) {
			delete(c.titles, k)
		}
	}
}

// normalizeBase membuang spasi + garis miring di ujung.
func normalizeBase(v string) string {
	return strings.TrimRight(strings.TrimSpace(v), "/")
}

// normalizeBases menormalkan daftar base dan membuang entri kosong/duplikat.
func normalizeBases(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, v := range in {
		b := normalizeBase(v)
		if b == "" {
			continue
		}
		if _, ok := seen[b]; ok {
			continue
		}
		seen[b] = struct{}{}
		out = append(out, b)
	}
	return out
}

// firstNonEmpty mengembalikan nilai pertama yang tidak kosong.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
