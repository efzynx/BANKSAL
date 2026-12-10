package upstream

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/bd-addon/internal/config"
)

// fakeMode adalah perilaku yang bisa disetel pada katalog palsu.
const (
	modeOK    = ""
	mode404   = "404"
	mode429   = "429"
	mode502   = "502"
	mode401   = "401"
	modeStall = "stall"
)

// fakeCatalog adalah katalog palsu: /search, /release/<id>, /track/<id>
// (Range), dengan mode kegagalan yang bisa diganti saat test berjalan.
type fakeCatalog struct {
	srv *httptest.Server

	mu          sync.Mutex
	mode        string
	retryAfter  string
	trackHits   int
	searchHits  int
	releaseHits int
	ranges      []string
	sParams     []string
	data        []byte
	pluralOnly  bool
}

func newFakeCatalog(t *testing.T, size int) *fakeCatalog {
	t.Helper()
	f := &fakeCatalog{data: fakeAudio(size, 96000, 2, 24), retryAfter: "7"}
	mux := http.NewServeMux()
	mux.HandleFunc("/search", f.handleSearch)
	mux.HandleFunc("/release/", f.handleRelease)
	mux.HandleFunc("/releases/", f.handleRelease)
	mux.HandleFunc("/track/", f.handleTrack)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCatalog) setMode(m string) {
	f.mu.Lock()
	f.mode = m
	f.mu.Unlock()
}

func (f *fakeCatalog) currentMode() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mode
}

func (f *fakeCatalog) hits(hit func(*fakeCatalog) *int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *hit(f)
}

func (f *fakeCatalog) recordedRanges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.ranges))
	copy(out, f.ranges)
	return out
}

func (f *fakeCatalog) handleSearch(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.searchHits++
	mode := f.mode
	f.mu.Unlock()
	if f.fail(w, mode) {
		return
	}
	tracks := make([]map[string]any, 0, 3)
	for i := 0; i < 3; i++ {
		tracks = append(tracks, map[string]any{
			"trackId":     fmt.Sprintf("tr-%d", i),
			"title":       fmt.Sprintf("Judul %d", i),
			"artistNames": []string{"Artis A", "Artis B"},
			"duration":    215000 + i,
			"artwork":     fmt.Sprintf("https://img/%d.jpg", i),
			"releaseId":   fmt.Sprintf("rel-%d", i%2),
			"isrc":        fmt.Sprintf("ISRC%04d", i),
			"playable":    i != 1,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tracks": tracks})
}

func (f *fakeCatalog) handleRelease(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.releaseHits++
	mode := f.mode
	pluralOnly := f.pluralOnly
	f.mu.Unlock()
	if f.fail(w, mode) {
		return
	}
	if pluralOnly && strings.HasPrefix(r.URL.Path, "/release/") {
		// Katalog produksi hanya punya ejaan jamak.
		http.Error(w, `{"error":"NOT_FOUND"}`, http.StatusNotFound)
		return
	}
	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/releases/"), "/release/")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"title": "Album " + id})
}

func (f *fakeCatalog) handleTrack(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.trackHits++
	mode := f.mode
	if rh := r.Header.Get("Range"); rh != "" {
		f.ranges = append(f.ranges, rh)
	}
	f.sParams = append(f.sParams, r.URL.Query().Get("s"))
	f.mu.Unlock()

	if mode == modeStall {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(f.data)))
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusPartialContent)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	if f.fail(w, mode) {
		return
	}

	total := int64(len(f.data))
	rh := r.Header.Get("Range")
	if rh == "" {
		w.Header().Set("Content-Type", "audio/flac")
		w.Header().Set("Content-Length", fmt.Sprint(total))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(f.data)
		return
	}

	spec := strings.TrimPrefix(rh, "bytes=")
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	var start, end int64
	if _, err := fmt.Sscanf(first, "%d", &start); err != nil {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	end = total - 1
	if last != "" {
		if _, err := fmt.Sscanf(last, "%d", &end); err != nil {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
	}
	if start >= total || end < start {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if end >= total {
		end = total - 1
	}
	w.Header().Set("Content-Type", "audio/flac")
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(f.data[start : end+1])
}

// fail menulis status kegagalan sesuai mode; true berarti sudah menjawab.
func (f *fakeCatalog) fail(w http.ResponseWriter, mode string) bool {
	switch mode {
	case mode404:
		http.Error(w, "not found", http.StatusNotFound)
		return true
	case mode429:
		f.mu.Lock()
		ra := f.retryAfter
		f.mu.Unlock()
		w.Header().Set("Retry-After", ra)
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return true
	case mode502:
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return true
	case mode401:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"SESSION_REQUIRED"}`))
		return true
	}
	return false
}

// fakeAudio menghasilkan data audio deterministik dengan header FLAC sah
// (STREAMINFO di byte 8–42) supaya probe bisa diperiksa.
func fakeAudio(n, rate, channels, bits int) []byte {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = byte(i*7 + 13)
	}
	copy(buf[0:4], "fLaC")
	buf[4] = 0x80 // metadata terakhir, tipe 0 (STREAMINFO)
	buf[5], buf[6], buf[7] = 0x00, 0x00, 0x22
	for i := 8; i < 42 && i < len(buf); i++ {
		buf[i] = 0
	}
	bytesPerSec := rate * channels * (bits / 8)
	samples := uint64(0)
	if bytesPerSec > 0 {
		samples = uint64(n) / uint64(bytesPerSec) * uint64(rate)
	}
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 | (samples & ((1 << 36) - 1))
	if len(buf) >= 26 {
		binary.BigEndian.PutUint64(buf[18:26], packed)
	}
	return buf
}

// testConfig merakit config minimal untuk klien.
func testConfig(base string, fallbacks ...string) *config.Config {
	return &config.Config{
		CatalogBase:       base,
		UpstreamFallbacks: fallbacks,
		UpstreamUserAgent: "bd-addon-test",
	}
}

func TestSearchParsesTracks(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	c := New(testConfig(f.srv.URL))

	payload, err := c.Search(context.Background(), "judul")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(payload.Tracks) != 3 {
		t.Fatalf("tracks = %d, mau 3", len(payload.Tracks))
	}
	got := payload.Tracks[0]
	if got.ID != "tr-0" || got.Title != "Judul 0" {
		t.Fatalf("track[0] = %+v", got)
	}
	if len(got.ArtistNames) != 2 || got.ArtistNames[0] != "Artis A" {
		t.Fatalf("artistNames = %v", got.ArtistNames)
	}
	if got.DurationMS != 215000 {
		t.Fatalf("duration = %v, mau 215000", got.DurationMS)
	}
	if got.ReleaseID != "rel-0" || got.Artwork != "https://img/0.jpg" || got.ISRC != "ISRC0000" {
		t.Fatalf("field lain = %+v", got)
	}
	if !got.Playable {
		t.Fatal("track[0] harus playable")
	}
	if payload.Tracks[1].Playable {
		t.Fatal("track[1] seharusnya playable=false")
	}
}

func TestSearchRateLimited(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode429)
	c := New(testConfig(f.srv.URL))

	_, err := c.Search(context.Background(), "x")
	var rl *ErrRateLimited
	if !errors.As(err, &rl) {
		t.Fatalf("err = %v, mau ErrRateLimited", err)
	}
	if rl.RetryAfter != 7 {
		t.Fatalf("RetryAfter = %d, mau 7", rl.RetryAfter)
	}
}

func TestSearchUpstreamFailure(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode502)
	c := New(testConfig(f.srv.URL))

	_, err := c.Search(context.Background(), "x")
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, mau ErrUpstream", err)
	}
}

func TestSearchUsesFallbackBase(t *testing.T) {
	bad := newFakeCatalog(t, 1024)
	bad.setMode(mode502)
	good := newFakeCatalog(t, 1024)
	c := New(testConfig(bad.srv.URL, good.srv.URL))

	payload, err := c.Search(context.Background(), "x")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(payload.Tracks) != 3 {
		t.Fatalf("tracks = %d, mau 3", len(payload.Tracks))
	}
	if got := bad.hits(func(f *fakeCatalog) *int { return &f.searchHits }); got != 1 {
		t.Fatalf("base pertama dipanggil %d kali, mau 1", got)
	}
	if got := good.hits(func(f *fakeCatalog) *int { return &f.searchHits }); got != 1 {
		t.Fatalf("fallback dipanggil %d kali, mau 1", got)
	}
}

func TestReleaseTitleCached(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	c := New(testConfig(f.srv.URL))

	title, err := c.ReleaseTitle(context.Background(), "rel-1")
	if err != nil {
		t.Fatalf("ReleaseTitle: %v", err)
	}
	if title != "Album rel-1" {
		t.Fatalf("title = %q", title)
	}
	if _, err := c.ReleaseTitle(context.Background(), "rel-1"); err != nil {
		t.Fatalf("ReleaseTitle kedua: %v", err)
	}
	if got := f.hits(func(f *fakeCatalog) *int { return &f.releaseHits }); got != 1 {
		t.Fatalf("release diambil %d kali, mau 1 (cache 10 menit)", got)
	}

	// Lewat 10 menit: cache kedaluwarsa.
	base := time.Now()
	c.now = func() time.Time { return base.Add(11 * time.Minute) }
	if _, err := c.ReleaseTitle(context.Background(), "rel-1"); err != nil {
		t.Fatalf("ReleaseTitle ketiga: %v", err)
	}
	if got := f.hits(func(f *fakeCatalog) *int { return &f.releaseHits }); got != 2 {
		t.Fatalf("release diambil %d kali, mau 2 setelah TTL", got)
	}
}

func TestReleaseTitleFallsBackToPluralPath(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.mu.Lock()
	f.pluralOnly = true
	f.mu.Unlock()
	c := New(testConfig(f.srv.URL))

	title, err := c.ReleaseTitle(context.Background(), "rel-9")
	if err != nil {
		t.Fatalf("ReleaseTitle: %v", err)
	}
	if title != "Album rel-9" {
		t.Fatalf("title = %q, mau Album rel-9", title)
	}
}

func TestTrackSizeFromContentRange(t *testing.T) {
	f := newFakeCatalog(t, 300<<10)
	c := New(testConfig(f.srv.URL, ""))
	c.streamBases = []string{f.srv.URL}

	total, err := c.TrackSize(context.Background(), "tr-1")
	if err != nil {
		t.Fatalf("TrackSize: %v", err)
	}
	if total != int64(300<<10) {
		t.Fatalf("total = %d, mau %d", total, 300<<10)
	}
	ranges := f.recordedRanges()
	if len(ranges) == 0 || ranges[0] != "bytes=0-0" {
		t.Fatalf("Range = %v, mau bytes=0-0", ranges)
	}
}

func TestTrackSizeFallsBack(t *testing.T) {
	bad := newFakeCatalog(t, 1024)
	bad.setMode(mode502)
	good := newFakeCatalog(t, 300<<10)
	cfg := testConfig(bad.srv.URL)
	cfg.StreamBase = []string{bad.srv.URL, good.srv.URL}
	c := New(cfg)

	total, err := c.TrackSize(context.Background(), "tr-1")
	if err != nil {
		t.Fatalf("TrackSize: %v", err)
	}
	if total != int64(300<<10) {
		t.Fatalf("total = %d, mau %d", total, 300<<10)
	}
}

func TestTrackSizeNotFound(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode404)
	c := New(testConfig(f.srv.URL))

	if _, err := c.TrackSize(context.Background(), "hilang"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, mau ErrNotFound", err)
	}
}

func TestOpenTrackRange(t *testing.T) {
	f := newFakeCatalog(t, 300<<10)
	c := New(testConfig(f.srv.URL))

	body, status, err := c.OpenTrack(context.Background(), "tr-1", 100, 199)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	defer body.Close()
	if status != http.StatusPartialContent {
		t.Fatalf("status = %d, mau 206", status)
	}
	got := make([]byte, 100)
	if _, err := io.ReadFull(body, got); err != nil {
		t.Fatalf("baca: %v", err)
	}
	want := f.data[100:200]
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("byte ke-%d = %d, mau %d", i, got[i], want[i])
		}
	}
	ranges := f.recordedRanges()
	if len(ranges) == 0 || ranges[0] != "bytes=100-199" {
		t.Fatalf("Range = %v, mau bytes=100-199", ranges)
	}
}

func TestOpenTrackNotFound(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode404)
	c := New(testConfig(f.srv.URL))

	if _, _, err := c.OpenTrack(context.Background(), "hilang", 0, 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, mau ErrNotFound", err)
	}
}

func TestOpenTrackStallHonoursContext(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(modeStall)
	c := New(testConfig(f.srv.URL))

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	body, _, err := c.OpenTrack(ctx, "tr-1", 0, 9)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	defer body.Close()

	start := time.Now()
	buf := make([]byte, 1)
	_, err = body.Read(buf)
	if err == nil {
		t.Fatal("baca dari upstream yang diam seharusnya error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("menunggu %v, ctx tidak dihormati", elapsed)
	}
}
