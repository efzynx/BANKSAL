package addon

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

const (
	testAudioSize = 300 << 10
	testSecret    = "0123456789abcdef0123456789abcdef"
	// testIP adalah RemoteAddr bawaan httptest.NewRequest.
	testIP = "192.0.2.1"
)

// fakeCatalogue adalah katalog palsu untuk test handler: /search, /release/<id>,
// /track/<id> dengan Range, dan mode kegagalan yang bisa disetel.
type fakeCatalogue struct {
	srv  *httptest.Server
	data []byte

	mu          sync.Mutex
	mode        string
	tracks      int
	searchHits  int
	releaseHits int
	blockHits   int
}

func newFakeCatalogue(t testing.TB) *fakeCatalogue {
	t.Helper()
	f := &fakeCatalogue{data: fakeAudioBytes(testAudioSize), tracks: 20}
	mux := http.NewServeMux()
	mux.HandleFunc("/search", f.handleSearch)
	mux.HandleFunc("/release/", f.handleRelease)
	mux.HandleFunc("/track/", f.handleTrack)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCatalogue) setMode(m string) {
	f.mu.Lock()
	f.mode = m
	f.mu.Unlock()
}

func (f *fakeCatalogue) resetCounts() {
	f.mu.Lock()
	f.searchHits, f.releaseHits, f.blockHits = 0, 0, 0
	f.mu.Unlock()
}

func (f *fakeCatalogue) searchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.searchHits
}

func (f *fakeCatalogue) handleSearch(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.searchHits++
	mode := f.mode
	tracks := f.tracks
	f.mu.Unlock()
	if f.fail(w, mode) {
		return
	}
	rows := make([]map[string]any, 0, tracks)
	for i := 0; i < tracks; i++ {
		rows = append(rows, map[string]any{
			"trackId":     fmt.Sprintf("tr-%02d", i),
			"title":       fmt.Sprintf("Judul %02d", i),
			"artistNames": []string{"Artis Utama", "Artis Pendukung"},
			"duration":    215000 + i*1000,
			"artwork":     fmt.Sprintf("https://img.example/%02d.jpg", i),
			"releaseId":   fmt.Sprintf("rel-%d", i%8),
			"isrc":        fmt.Sprintf("ID%04d", i),
			"playable":    i != 5, // satu track tidak playable
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tracks": rows})
}

func (f *fakeCatalogue) handleRelease(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.releaseHits++
	mode := f.mode
	f.mu.Unlock()
	if f.fail(w, mode) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/release/")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"title": "Album " + id})
}

func (f *fakeCatalogue) handleTrack(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	mode := f.mode
	if rh := r.Header.Get("Range"); rh != "" && rh != "bytes=0-0" {
		f.blockHits++
	}
	f.mu.Unlock()
	if mode == "stall" {
		// Header datang, badan tidak: klien menunggu byte yang tidak pernah tiba.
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
		w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(f.data)
		return
	}
	spec := strings.TrimPrefix(rh, "bytes=")
	first, last, _ := strings.Cut(spec, "-")
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	end := total - 1
	if last != "" {
		if v, err := strconv.ParseInt(last, 10, 64); err == nil {
			end = v
		}
	}
	if end >= total {
		end = total - 1
	}
	if start >= total || end < start {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	body := f.data[start : end+1]
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(body)
}

func (f *fakeCatalogue) fail(w http.ResponseWriter, mode string) bool {
	switch mode {
	case "404":
		http.Error(w, "gone", http.StatusNotFound)
		return true
	case "429":
		w.Header().Set("Retry-After", "9")
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return true
	case "502":
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return true
	case "401":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"SESSION_REQUIRED"}`))
		return true
	}
	return false
}

// fakeAudioBytes membuat data 300 KiB deterministik berheader FLAC.
func fakeAudioBytes(n int) []byte {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = byte(i*11 + 7)
	}
	copy(buf[0:4], "fLaC")
	buf[4], buf[5], buf[6], buf[7] = 0x80, 0x00, 0x00, 0x22
	for i := 8; i < 42; i++ {
		buf[i] = 0
	}
	const rate, channels, bits = 96000, 2, 24
	samples := uint64(n) / uint64(rate*channels*(bits/8)) * uint64(rate)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 | (samples & ((1 << 36) - 1))
	binary.BigEndian.PutUint64(buf[18:26], packed)
	return buf
}

// testEnv adalah satu server addon lengkap dengan DB, key, dan katalog palsu.
type testEnv struct {
	srv  *Server
	db   *sql.DB
	cat  *fakeCatalogue
	key  string
	cfg  *config.Config
	dir  string
	mu   sync.Mutex
	stop chan struct{}
}

// newTestEnv merakit server dengan layout blok kecil supaya test cepat.
func newTestEnv(t testing.TB, tweak ...func(*config.Config)) *testEnv {
	t.Helper()
	cat := newFakeCatalogue(t)
	dir := t.TempDir()

	cfg := &config.Config{
		DBPath:               filepath.Join(dir, "test.db"),
		CacheDir:             filepath.Join(dir, "cache"),
		MediaSecret:          testSecret,
		BitchordAuthMode:     "log",
		CatalogBase:          cat.srv.URL,
		StreamBase:           []string{cat.srv.URL},
		UpstreamUserAgent:    "banksal-test",
		DailyTracksPerIP:     120,
		DailyBudgetGB:        20,
		MediaConcurrency:     3,
		KeyTTLDays:           30,
		KeyMaxDailyTracks:    60,
		KeyCreatePerHour:     5,
		StreamTTLSeconds:     3600,
		DownloadConnections:  3,
		DownloadBlockKB:      32,
		DownloadFirstKB:      8,
		DownloadAheadSeconds: 45,
		DownloadAheadMaxMB:   48,
		DownloadIdleMS:       5000,
		UpstreamStallMS:      3000,
		CacheMaxMB:           64,
		CachePruneMS:         60000,
	}
	for _, fn := range tweak {
		fn(cfg)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	cred, err := store.CreateKey(db, store.CreateOpts{Note: "test"})
	if err != nil {
		t.Fatalf("store.CreateKey: %v", err)
	}

	// Mode local memakai katalog SQLite + storage disk; mode upstream membiarkan
	// Library nil supaya jalur lama yang diuji.
	deps := Deps{}
	if cfg.LibraryMode == config.LibraryLocal {
		deps.Library = library.New(db, storage.NewLocal(cfg.LibraryDir))
	}
	srv := NewServerWith(db, cfg, deps)
	env := &testEnv{srv: srv, db: db, cat: cat, key: cred.Plain, cfg: cfg, dir: dir}

	t.Cleanup(func() {
		store.Invalidate()
		env.srv.Close()
		db.Close()
	})
	return env
}

// do menjalankan satu request terhadap handler tanpa jaringan.
func (e *testEnv) do(t testing.TB, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	return e.doReq(t, httptest.NewRequest(method, path, nil))
}

func (e *testEnv) doReq(t testing.TB, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, req)
	return rec
}

// mediaURL menyusun path media bertanda tangan untuk satu track.
func (e *testEnv) mediaURL(id string) string {
	path := mediaPath(e.key, id)
	exp, sig := e.srv.signMedia(path)
	return fmt.Sprintf("%s?exp=%d&sig=%s", path, exp, sig)
}

// mediaURLExp menyusun path media dengan exp pilihan (untuk test kedaluwarsa).
func (e *testEnv) mediaURLExp(id string, exp int64) string {
	path := mediaPath(e.key, id)
	mac := hmac.New(sha256.New, e.srv.secret)
	mac.Write([]byte(path + "." + strconv.FormatInt(exp, 10)))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s?exp=%d&sig=%s", path, exp, sig)
}

// streamURL adalah path /stream untuk satu track.
func (e *testEnv) streamURL(id string) string {
	return "/" + e.key + "/stream/" + id
}

// decodeStream membaca badan /stream.
func decodeStream(t *testing.T, rec *httptest.ResponseRecorder) streamDoc {
	t.Helper()
	var doc streamDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("badan /stream bukan JSON: %v (%s)", err, rec.Body.String())
	}
	return doc
}

// TestManifestVersionFromDeps memastikan satu sumber versi: nilai yang dirakit
// main (console.Version lewat -ldflags) muncul apa adanya di manifest.
func TestManifestVersionFromDeps(t *testing.T) {
	env := newTestEnv(t)
	env.srv.version = "9.9.9-uji"

	rec := env.do(t, http.MethodGet, "/"+env.key+"/manifest.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest = %d, mau 200", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("manifest bukan JSON: %v", err)
	}
	if got := raw["version"]; got != "9.9.9-uji" {
		t.Fatalf("version manifest = %v, mau 9.9.9-uji", got)
	}
}

func TestManifestAuthModes(t *testing.T) {
	for _, mode := range []string{"off", "log", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			env := newTestEnv(t, func(c *config.Config) { c.BitchordAuthMode = mode })
			rec := env.do(t, http.MethodGet, "/"+env.key+"/manifest.json")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, mau 200 (%s)", rec.Code, rec.Body.String())
			}
			if cc := rec.Header().Get("Cache-Control"); cc != manifestMaxAge {
				t.Fatalf("Cache-Control = %q, mau %q", cc, manifestMaxAge)
			}

			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("manifest bukan JSON: %v", err)
			}
			_, hasFlag := raw["bitchordAuth"]
			if mode == "enforce" {
				if v, _ := raw["bitchordAuth"].(bool); !v || !hasFlag {
					t.Fatalf("enforce harus mengirim bitchordAuth:true, dapat %v", raw["bitchordAuth"])
				}
			} else if hasFlag {
				t.Fatalf("%s tidak boleh mengirim flag bitchordAuth, dapat %v", mode, raw["bitchordAuth"])
			}

			if raw["id"] != manifestID || raw["version"] != "dev" || raw["name"] != manifestName {
				t.Fatalf("identitas manifest salah: %v", raw)
			}
			resources, _ := raw["resources"].([]any)
			if len(resources) != 2 || resources[0] != "search" || resources[1] != "stream" {
				t.Fatalf("resources = %v, mau [search stream]", raw["resources"])
			}
			if raw["allowDownloads"] != float64(0) || raw["checkValidLossless"] != float64(0) {
				t.Fatalf("allowDownloads/checkValidLossless harus 0: %v", raw)
			}
			settings, _ := raw["settings"].([]any)
			if len(settings) != 1 {
				t.Fatalf("settings = %v", raw["settings"])
			}
			first, _ := settings[0].(map[string]any)
			// Bank pribadi menyajikan byte asli, jadi hanya satu pilihan
			// kualitas: label yang mengaku beberapa tingkat adalah kebohongan.
			if first["key"] != "quality" || first["default"] != "original" || first["type"] != "select" {
				t.Fatalf("setelan quality salah: %v", first)
			}
			opts, _ := first["options"].([]any)
			if len(opts) != 1 {
				t.Fatalf("opsi quality = %v, mau satu (original)", first["options"])
			}
			if opt, _ := opts[0].(map[string]any); opt["value"] != "original" {
				t.Fatalf("nilai opsi quality = %v, mau original", opts[0])
			}
		})
	}
}

func TestUnknownKeyIs404(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/bd_live_tidakada/manifest.json")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("badan 404 bukan JSON: %v", err)
	}
	if body["error"] != "not found" {
		t.Fatalf("body = %v", body)
	}
}

func TestRevokedKeyIs404(t *testing.T) {
	env := newTestEnv(t)
	key, err := store.FindByKey(env.db, env.key)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if err := store.RevokeByID(env.db, key.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=x")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404 untuk key dicabut", rec.Code)
	}
}

func TestSearchMapsAndCaches(t *testing.T) {
	env := newTestEnv(t)

	first := env.do(t, http.MethodGet, "/"+env.key+"/search?q=Judul")
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", first.Code, first.Body.String())
	}
	if got := first.Header().Get("X-Cache"); got != "MISS" {
		t.Fatalf("X-Cache = %q, mau MISS", got)
	}
	var payload searchResponse
	if err := json.Unmarshal(first.Body.Bytes(), &payload); err != nil {
		t.Fatalf("badan search bukan JSON: %v", err)
	}
	if len(payload.Tracks) != maxSearchTracks {
		t.Fatalf("track = %d, mau %d", len(payload.Tracks), maxSearchTracks)
	}
	for i, row := range payload.Tracks {
		if row.ID == "tr-05" {
			t.Fatalf("track yang playable=false tidak boleh lolos (%d)", i)
		}
		if row.ID == "" || row.Title == "" || row.Artist != "Artis Utama, Artis Pendukung" {
			t.Fatalf("track %d tidak lengkap: %+v", i, row)
		}
		if !strings.HasPrefix(row.Album, "Album rel-") {
			t.Fatalf("album track %d kosong: %+v", i, row)
		}
		if row.Format != "flac" || row.AudioQuality != "LOSSLESS" {
			t.Fatalf("format/quality track %d = %s/%s", i, row.Format, row.AudioQuality)
		}
		var idx int
		if _, err := fmt.Sscanf(row.ID, "tr-%02d", &idx); err != nil {
			t.Fatalf("id track %d tidak terbaca: %q", i, row.ID)
		}
		// Katalog mengirim durasi 215000 ms + 1000 ms per track.
		if row.Duration != int64(215+idx) {
			t.Fatalf("duration track %d = %d, mau %d", i, row.Duration, 215+idx)
		}
		if !strings.HasPrefix(row.ArtworkURL, "https://img.example/") || row.ISRC == "" {
			t.Fatalf("artwork/isrc track %d: %+v", i, row)
		}
	}

	second := env.do(t, http.MethodGet, "/"+env.key+"/search?q=judul")
	if got := second.Header().Get("X-Cache"); got != "HIT" {
		t.Fatalf("X-Cache = %q, mau HIT (query case-insensitive)", got)
	}
	if env.cat.searchCount() != 1 {
		t.Fatalf("upstream search dipanggil %d kali, mau 1", env.cat.searchCount())
	}
	if !bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
		t.Fatal("badan HIT berbeda dari MISS")
	}
}

func TestSearchUpstreamFailure(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("502")

	rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=x")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, mau 502", rec.Code)
	}
	var body searchError
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if body.Error != "catalogue unreachable" || len(body.Tracks) != 0 {
		t.Fatalf("body = %+v", body)
	}
}

func TestSearchRateLimited(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("429")

	rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=x")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, mau 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "9" {
		t.Fatalf("Retry-After = %q, mau 9", got)
	}
}

func TestStreamReturnsSignedURL(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodGet, env.streamURL("tr-01"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	doc := decodeStream(t, rec)
	if doc.Manifest != "none" || doc.Encrypted {
		t.Fatalf("manifest/encrypted = %q/%v", doc.Manifest, doc.Encrypted)
	}
	if doc.Codec != "flac" || doc.Container != "flac" || doc.Format != "flac" {
		t.Fatalf("codec/container/format = %q/%q/%q", doc.Codec, doc.Container, doc.Format)
	}
	if doc.Quality != "LOSSLESS" || doc.MimeType != "audio/flac" {
		t.Fatalf("quality/mime = %q/%q", doc.Quality, doc.MimeType)
	}
	if doc.SampleRate != 96000 || doc.BitDepth != 24 || doc.Channels != 2 || doc.Bitrate != 4608000 {
		t.Fatalf("metadata audio = %+v", doc)
	}

	u, err := parseURL(doc.URL)
	if err != nil {
		t.Fatalf("url tidak valid: %v (%s)", err, doc.URL)
	}
	if u.Path != mediaPath(env.key, "tr-01") {
		t.Fatalf("path url = %q, mau %q", u.Path, mediaPath(env.key, "tr-01"))
	}
	expRaw, sig := u.Query().Get("exp"), u.Query().Get("sig")
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil {
		t.Fatalf("exp bukan angka: %q", expRaw)
	}
	wantExp := time.Now().Unix() + int64(env.cfg.StreamTTLSeconds)
	if exp < wantExp-5 || exp > wantExp+5 {
		t.Fatalf("exp = %d, mau sekitar %d", exp, wantExp)
	}
	if !env.srv.verifyMedia(u.Path, expRaw, sig) {
		t.Fatalf("signature URL tidak terverifikasi: %s", doc.URL)
	}
}

func TestStreamQuotaExceeded(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.DailyTracksPerIP = 1 })

	if rec := env.do(t, http.MethodGet, env.streamURL("tr-01")); rec.Code != http.StatusOK {
		t.Fatalf("stream pertama = %d (%s)", rec.Code, rec.Body.String())
	}

	rec := env.do(t, http.MethodGet, env.streamURL("tr-02"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, mau 403", rec.Code)
	}
	if body := rec.Body.String(); body != limits.ReasonDailyTracks {
		t.Fatalf("body = %q, mau %q byte-for-byte", body, limits.ReasonDailyTracks)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, mau text/plain", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	retry, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || retry <= 0 {
		t.Fatalf("Retry-After = %q, mau > 0", rec.Header().Get("Retry-After"))
	}
}

func TestStreamUnknownTrack(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("404")

	rec := env.do(t, http.MethodGet, env.streamURL("tr-hilang"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404 (%s)", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if body.Error != "unknown track" {
		t.Fatalf("body = %+v", body)
	}
	if n := env.srv.limits.Snapshot().CachedTracks; n != 0 {
		t.Fatalf("track tidak ada tidak boleh dibooking, CachedTracks = %d", n)
	}
}

func TestStreamUpstreamDown(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("502")

	rec := env.do(t, http.MethodGet, env.streamURL("tr-01"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, mau 503 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "3" {
		t.Fatalf("Retry-After = %q, mau 3", got)
	}
}

// TestStreamSessionExpired memastikan gerbang sesi upstream dipetakan ke 502
// dengan pesan sendiri, bukan 503 "upstream unavailable": 503 mengundang
// retry yang tidak akan pernah berhasil sampai token `s` diganti.
func TestStreamSessionExpired(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("401")

	rec := env.do(t, http.MethodGet, env.streamURL("tr-01"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, mau 502 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, mau 60", got)
	}
	if !strings.Contains(rec.Body.String(), "session expired") {
		t.Fatalf("body = %s, mau memuat session expired", rec.Body.String())
	}
}

// holdWriter menahan body response supaya slot stream tetap dipegang.
type holdWriter struct {
	mu      sync.Mutex
	header  http.Header
	status  int
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func newHoldWriter() *holdWriter {
	return &holdWriter{
		header:  make(http.Header),
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (w *holdWriter) Header() http.Header { return w.header }

func (w *holdWriter) WriteHeader(code int) {
	w.mu.Lock()
	if w.status == 0 {
		w.status = code
	}
	w.mu.Unlock()
}

func (w *holdWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return len(p), nil
}

func (w *holdWriter) Status() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

func TestMediaSlotFullIs429(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.MediaConcurrency = 1 })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, env.mediaURL("tr-01"), nil).WithContext(ctx)
	writer := newHoldWriter()
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.srv.ServeHTTP(writer, req)
	}()

	select {
	case <-writer.started:
	case <-time.After(10 * time.Second):
		t.Fatal("media tidak pernah mulai menulis body")
	}

	// Track lain dari IP yang sama: slot stream bersamaan sudah penuh.
	rec := env.do(t, http.MethodGet, env.streamURL("tr-02"))
	if rec.Code != http.StatusTooManyRequests {
		close(writer.release)
		<-done
		t.Fatalf("status = %d, mau 429 (%s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "rate-limit" {
		close(writer.release)
		<-done
		t.Fatalf("body = %q, mau rate-limit", body)
	}
	if got := rec.Header().Get("Retry-After"); got != "5" {
		close(writer.release)
		<-done
		t.Fatalf("Retry-After = %q, mau 5", got)
	}

	close(writer.release)
	<-done
}

func TestMediaNoRangeIsFullBody(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodGet, env.mediaURL("tr-01"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(testAudioSize) {
		t.Fatalf("Content-Length = %q", got)
	}
	if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("Accept-Ranges = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=3600" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "audio/flac" {
		t.Fatalf("Content-Type = %q", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), env.cat.data) {
		t.Fatalf("body %d byte, mau %d", rec.Body.Len(), len(env.cat.data))
	}
}

func TestMediaRanges(t *testing.T) {
	env := newTestEnv(t)
	url := env.mediaURL("tr-01")

	t.Run("206 untuk 100-199", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Range", "bytes=100-199")
		rec := env.doReq(t, req)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", rec.Code)
		}
		if got := rec.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 100-199/%d", testAudioSize) {
			t.Fatalf("Content-Range = %q", got)
		}
		if got := rec.Header().Get("Content-Length"); got != "100" {
			t.Fatalf("Content-Length = %q", got)
		}
		if !bytes.Equal(rec.Body.Bytes(), env.cat.data[100:200]) {
			t.Fatal("byte range tidak sesuai")
		}
	})

	t.Run("suffix bytes=-100", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Range", "bytes=-100")
		rec := env.doReq(t, req)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", rec.Code)
		}
		want := fmt.Sprintf("bytes %d-%d/%d", testAudioSize-100, testAudioSize-1, testAudioSize)
		if got := rec.Header().Get("Content-Range"); got != want {
			t.Fatalf("Content-Range = %q, mau %q", got, want)
		}
		if !bytes.Equal(rec.Body.Bytes(), env.cat.data[testAudioSize-100:]) {
			t.Fatal("suffix range tidak sesuai")
		}
	})

	t.Run("416 untuk bytes=abc", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Range", "bytes=abc")
		rec := env.doReq(t, req)
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, mau 416", rec.Code)
		}
		if got := rec.Header().Get("Content-Range"); got != fmt.Sprintf("bytes */%d", testAudioSize) {
			t.Fatalf("Content-Range = %q", got)
		}
	})

	t.Run("416 untuk start di luar file", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", testAudioSize+10))
		rec := env.doReq(t, req)
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, mau 416", rec.Code)
		}
	})

	t.Run("416 untuk end < start", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Range", "bytes=200-100")
		rec := env.doReq(t, req)
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, mau 416", rec.Code)
		}
	})

	t.Run("HEAD tanpa body", func(t *testing.T) {
		rec := env.do(t, http.MethodHead, url)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, mau 200", rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD mengirim %d byte body", rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(testAudioSize) {
			t.Fatalf("Content-Length = %q", got)
		}
	})
}

func TestMediaSignature(t *testing.T) {
	env := newTestEnv(t)

	t.Run("sig salah", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, mediaPath(env.key, "tr-01")+"?exp=99999999999&sig=salah")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, mau 403", rec.Code)
		}
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("bukan JSON: %v", err)
		}
		if body.Error != "link expired or invalid" {
			t.Fatalf("body = %+v", body)
		}
	})

	t.Run("sig tanpa exp", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, mediaPath(env.key, "tr-01")+"?sig=abc")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, mau 403", rec.Code)
		}
	})

	t.Run("sig kedaluwarsa", func(t *testing.T) {
		exp := time.Now().Add(-time.Minute).Unix()
		rec := env.do(t, http.MethodGet, env.mediaURLExp("tr-01", exp))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, mau 403", rec.Code)
		}
	})

	t.Run("sig untuk track lain ditolak", func(t *testing.T) {
		other := env.mediaURL("tr-99") // ditandatangani untuk tr-99
		path := mediaPath(env.key, "tr-01")
		idx := strings.Index(other, "?")
		rec := env.do(t, http.MethodGet, path+other[idx:])
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, mau 403", rec.Code)
		}
	})
}

func TestMediaUnknownKeyIs404(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/bd_live_bukan/"+env.key+"/media/tr-01")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
	}
}

// TestStreamUsesHintWhenProbeSlow memastikan /stream tetap 200 walau probe belum
// siap: pemutar butuh URL, bukan metadata sempurna (§8.3).
func TestStreamUsesHintWhenProbeSlow(t *testing.T) {
	env := newTestEnv(t)

	// Isi cache pencarian supaya hint tersedia (format flac).
	if rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=hint"); rec.Code != http.StatusOK {
		t.Fatalf("search = %d", rec.Code)
	}
	env.cat.setMode("stall")

	start := time.Now()
	rec := env.do(t, http.MethodGet, env.streamURL("tr-01"))
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, mau 200 (%s)", rec.Code, rec.Body.String())
	}
	doc := decodeStream(t, rec)
	if doc.Codec != "flac" || doc.MimeType != "audio/flac" || doc.Container != "flac" {
		t.Fatalf("hint = %s/%s/%s, mau flac/audio/flac", doc.Codec, doc.Container, doc.MimeType)
	}
	if doc.URL == "" || !strings.Contains(doc.URL, "sig=") {
		t.Fatalf("url tidak bertanda tangan: %q", doc.URL)
	}
	if elapsed < streamProbeWait-200*time.Millisecond {
		t.Fatalf("menjawab setelah %v, seharusnya menunggu probe ~%v", elapsed, streamProbeWait)
	}
	if elapsed > streamProbeWait+3*time.Second {
		t.Fatalf("menjawab setelah %v, terlalu lama", elapsed)
	}
}

func TestByteAccountingCountsWrittenBytes(t *testing.T) {
	env := newTestEnv(t)

	req := httptest.NewRequest(http.MethodGet, env.mediaURL("tr-01"), nil)
	req.Header.Set("Range", "bytes=100-199")
	rec := env.doReq(t, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if got := env.srv.limits.Snapshot().GlobalBytes; got != 100 {
		t.Fatalf("GlobalBytes = %d setelah 100 byte ditulis, mau 100 (bukan Content-Length)", got)
	}

	// HEAD tidak boleh menambah byte apa pun.
	env.do(t, http.MethodHead, env.mediaURL("tr-01"))
	if got := env.srv.limits.Snapshot().GlobalBytes; got != 100 {
		t.Fatalf("GlobalBytes = %d setelah HEAD, mau tetap 100", got)
	}

	// Baca seluruh track: pertambahan = panjang body.
	full := env.do(t, http.MethodGet, env.mediaURL("tr-02"))
	if !bytes.Equal(full.Body.Bytes(), env.cat.data) {
		t.Fatal("body penuh tidak identik")
	}
	if got := env.srv.limits.Snapshot().GlobalBytes; got != 100+int64(testAudioSize) {
		t.Fatalf("GlobalBytes = %d, mau %d", got, 100+testAudioSize)
	}
}

func TestBudgetExhaustedBlocksNewStream(t *testing.T) {
	// Override daily_mb = 1 MiB: setelah byte melewati cap, track baru ditolak.
	env := newTestEnv(t)
	oneMB := 1
	cred, err := store.CreateKey(env.db, store.CreateOpts{Note: "kecil", DailyMB: &oneMB})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	env.key = cred.Plain

	for i := 0; i < 5; i++ {
		rec := env.do(t, http.MethodGet, env.mediaURL(fmt.Sprintf("tr-%02d", i)))
		if rec.Code != http.StatusOK {
			t.Fatalf("media %d = %d (%s)", i, rec.Code, rec.Body.String())
		}
	}
	used := env.srv.limits.Snapshot().GlobalBytes
	if used <= int64(oneMB)<<20 {
		t.Fatalf("byte terpakai = %d, mau > %d", used, int64(oneMB)<<20)
	}

	rec := env.do(t, http.MethodGet, env.streamURL("tr-77"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, mau 403 (%s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != limits.ReasonDailyBudget {
		t.Fatalf("body = %q, mau %q", body, limits.ReasonDailyBudget)
	}
}

func TestHealthzShape(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodGet, "/"+env.key+"/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	for _, field := range []string{"ok", "auth", "hosts", "catalogue", "cached", "key", "unlimited", "upstream_session", "daily", "keyDaily"} {
		if _, ok := raw[field]; !ok {
			t.Fatalf("field %q tidak ada di healthz: %v", field, raw)
		}
	}
	if raw["ok"] != true || raw["auth"] != "log" {
		t.Fatalf("ok/auth = %v/%v", raw["ok"], raw["auth"])
	}
	if hosts, ok := raw["hosts"].([]any); !ok || len(hosts) != 0 {
		t.Fatalf("hosts = %v, mau array kosong", raw["hosts"])
	}
	if raw["upstream_session"] != false {
		t.Fatalf("upstream_session = %v, mau false saat sesi belum disetel", raw["upstream_session"])
	}
	daily, _ := raw["daily"].(map[string]any)
	if daily == nil {
		t.Fatalf("daily bukan objek: %v", raw["daily"])
	}
	wantDay := config.WIBDay(time.Now())
	if daily["day"] != wantDay {
		t.Fatalf("daily.day = %v, mau %s", daily["day"], wantDay)
	}
	wantBudget := float64(env.cfg.DailyBudgetGB) * (1 << 30)
	if daily["budget_bytes"] != wantBudget {
		t.Fatalf("budget_bytes = %v, mau %v", daily["budget_bytes"], wantBudget)
	}
	if daily["tracks_per_ip"] != float64(env.cfg.DailyTracksPerIP) {
		t.Fatalf("tracks_per_ip = %v", daily["tracks_per_ip"])
	}
	keyDaily, _ := raw["keyDaily"].(map[string]any)
	if keyDaily == nil {
		t.Fatalf("keyDaily bukan objek: %v", raw["keyDaily"])
	}
	if keyDaily["cap_bytes"] != nil {
		t.Fatalf("cap_bytes = %v, mau null tanpa override", keyDaily["cap_bytes"])
	}
	if keyDaily["tracks_cap"] != float64(env.cfg.KeyMaxDailyTracks) {
		t.Fatalf("tracks_cap = %v", keyDaily["tracks_cap"])
	}
	if keyDaily["slots"] != float64(env.cfg.MediaConcurrency) {
		t.Fatalf("slots = %v", keyDaily["slots"])
	}
	if _, err := os.Stat(filepath.Join(env.dir, "cache")); err != nil {
		t.Fatalf("direktori cache tidak dibuat: %v", err)
	}
}

func TestNotFoundForUnknownPath(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/"+env.key+"/tidak-ada")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if body.Error != "not found" {
		t.Fatalf("body = %+v", body)
	}
	// POST ke route GET juga 404 (bukan 405), supaya bentuknya seragam.
	rec = env.do(t, http.MethodPost, "/"+env.key+"/search")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST status = %d, mau 404", rec.Code)
	}
}

// TestClientIPTrustedProxyPolicy membuktikan aturan satu arah audit §3.3:
// header proxy hanya dipercaya bila RemoteAddr ada di TRUSTED_PROXIES.
// Daftar kosong = tidak ada header yang dipercaya, sehingga satu klien tidak
// bisa memalsukan IP per request dan menghapus kuota per-IP.
func TestClientIPTrustedProxyPolicy(t *testing.T) {
	headers := map[string]string{
		"CF-Connecting-IP": "203.0.113.9",
		"X-Forwarded-For":  "198.51.100.7, 10.0.0.2",
	}

	t.Run("tanpa TRUSTED_PROXIES header diabaikan", func(t *testing.T) {
		env := newTestEnv(t)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "192.0.2.5:5555"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if got, want := env.srv.ipHash(req), store.HashIP(env.srv.ipSalt, "192.0.2.5"); got != want {
			t.Fatalf("ipHash = %q, mau hash RemoteAddr 192.0.2.5 (header harus diabaikan)", got)
		}
	})

	t.Run("RemoteAddr di luar daftar tetap diabaikan", func(t *testing.T) {
		env := newTestEnv(t, trustedLoopback)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "192.0.2.5:5555"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if got, want := env.srv.ipHash(req), store.HashIP(env.srv.ipSalt, "192.0.2.5"); got != want {
			t.Fatalf("ipHash = %q, mau hash RemoteAddr (proxy tak tepercaya tidak boleh menyuntik IP)", got)
		}
	})

	t.Run("proxy tepercaya: CF menang, lalu XFF pertama", func(t *testing.T) {
		env := newTestEnv(t, trustedLoopback)

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if got, want := env.srv.ipHash(req), store.HashIP(env.srv.ipSalt, "203.0.113.9"); got != want {
			t.Fatalf("ipHash = %q, mau hash CF-Connecting-IP", got)
		}

		req.Header.Del("CF-Connecting-IP")
		if got, want := env.srv.ipHash(req), store.HashIP(env.srv.ipSalt, "198.51.100.7"); got != want {
			t.Fatalf("ipHash = %q, mau hash XFF[0]", got)
		}

		req.Header.Del("X-Forwarded-For")
		if got, want := env.srv.ipHash(req), store.HashIP(env.srv.ipSalt, "127.0.0.1"); got != want {
			t.Fatalf("ipHash = %q, mau hash RemoteAddr saat tanpa header", got)
		}
	})
}

// trustedLoopback mengisi TRUSTED_PROXIES di config test seperti yang dilakukan
// config.Load: daftar mentah + jaringan yang sudah diparse.
func trustedLoopback(c *config.Config) {
	nets, err := httpx.ParseTrustedProxies([]string{"127.0.0.1/32", "::1/128"})
	if err != nil {
		panic(err)
	}
	c.TrustedProxies = []string{"127.0.0.1/32", "::1/128"}
	c.TrustedNets = nets
}

// TestKeyIPBindingOnlyWhenSet membuktikan keputusan audit §3.6: key tanpa
// ip_hash (semua key portal baru) sah dari alamat mana pun, sedangkan baris
// lama yang memang punya ip_hash tetap ditegakkan persis seperti sebelumnya.
func TestKeyIPBindingOnlyWhenSet(t *testing.T) {
	env := newTestEnv(t)

	manifest := func(ip string) int {
		req := httptest.NewRequest(http.MethodGet, "/"+env.key+"/manifest.json", nil)
		req.RemoteAddr = ip + ":4321"
		return env.doReq(t, req).Code
	}

	for _, ip := range []string{"198.51.100.10", "203.0.113.20"} {
		if code := manifest(ip); code != http.StatusOK {
			t.Fatalf("key tanpa ip_hash dari %s = %d, mau 200", ip, code)
		}
	}

	key, err := store.FindByKey(env.db, env.key)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if key.IPHash != nil {
		t.Fatalf("key baru punya ip_hash = %q, mau NULL", *key.IPHash)
	}

	// Baris lama dengan ip_hash (mis. dibuat sebelum keputusan §3.6) tetap
	// hanya sah dari IP yang tercatat.
	bound := store.HashIP(env.srv.ipSalt, "198.51.100.10")
	if _, err := env.db.Exec(`UPDATE keys SET ip_hash = ? WHERE id = ?`, bound, key.ID); err != nil {
		t.Fatalf("UPDATE ip_hash: %v", err)
	}
	// Tulisan di luar API store: beri tahu cache supaya tidak menunggu TTL 5 s.
	store.InvalidateKeys()
	if code := manifest("198.51.100.10"); code != http.StatusOK {
		t.Fatalf("baris ber-ip_hash dari IP yang cocok = %d, mau 200", code)
	}
	if code := manifest("203.0.113.20"); code != http.StatusNotFound {
		t.Fatalf("baris ber-ip_hash dari IP lain = %d, mau 404", code)
	}
}

// TestMediaUnknownTrack404 memastikan track yang tidak ada di katalog dijawab
// 404 (bukan 503) lewat jalur media, sehingga BitChord bisa pindah sumber.
func TestMediaUnknownTrack404(t *testing.T) {
	env := newTestEnv(t)
	env.cat.setMode("404")

	rec := env.do(t, http.MethodGet, env.mediaURL("tr-hilang"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404 (%s)", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if body.Error != "unknown track" {
		t.Fatalf("body = %+v", body)
	}
}

// TestMediaSameTrackRangeFreeUnderSlotCap membuktikan §7.4: range request untuk
// track yang SAMA tidak menambah slot stream bersamaan. Dengan cap 1 dan satu
// response track itu masih berjalan, request range kedua untuk track yang sama
// harus tetap 206 — kalau tidak, seek pemutar akan ditolak 429 di tengah lagu.
func TestMediaSameTrackRangeFreeUnderSlotCap(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.MediaConcurrency = 1 })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, env.mediaURL("tr-01"), nil).WithContext(ctx)
	writer := newHoldWriter()
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.srv.ServeHTTP(writer, req)
	}()
	select {
	case <-writer.started:
	case <-time.After(10 * time.Second):
		t.Fatal("media pertama tidak pernah mulai menulis body")
	}

	second := httptest.NewRequest(http.MethodGet, env.mediaURL("tr-01"), nil)
	second.Header.Set("Range", "bytes=0-99")
	rec := env.doReq(t, second)
	if rec.Code != http.StatusPartialContent {
		close(writer.release)
		<-done
		t.Fatalf("range track yang sama = %d, mau 206 (%s)", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), env.cat.data[:100]) {
		close(writer.release)
		<-done
		t.Fatal("byte range track yang sama tidak sesuai")
	}

	close(writer.release)
	<-done
}

// parseURL adalah pembungkus kecil supaya test tidak mengimpor net/url dua kali.
func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}
