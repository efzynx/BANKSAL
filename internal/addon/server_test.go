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
)

// fakeAudioBytes membuat data deterministik berheader FLAC valid.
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

// testEnv adalah satu server addon lengkap dengan DB, key, dan pustaka lokal.
type testEnv struct {
	srv  *Server
	db   *sql.DB
	data []byte
	key  string
	cfg  *config.Config
	dir  string
}

// newTestEnv merakit server addon dengan 20 track FLAC lokal (tr-00..tr-19).
func newTestEnv(t testing.TB, tweak ...func(*config.Config)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	libDir := filepath.Join(dir, "music")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatalf("mkdir music: %v", err)
	}

	cfg := &config.Config{
		DBPath:            filepath.Join(dir, "test.db"),
		MediaSecret:       testSecret,
		AddonAuthMode:     "log",
		LibraryMode:       config.LibraryLocal,
		LibraryDir:        libDir,
		PresignTTLSeconds: 900,
		DailyTracksPerIP:  120,
		DailyBudgetGB:     20,
		MediaConcurrency:  3,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 60,
		KeyCreatePerHour:  5,
		StreamTTLSeconds:  3600,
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

	audio := fakeAudioBytes(testAudioSize)
	if cfg.LibraryDir == libDir {
		now := time.Now().Unix()
		for i := 0; i < 20; i++ {
			id := fmt.Sprintf("tr-%02d", i)
			rel := fmt.Sprintf("%s.flac", id)
			if err := os.WriteFile(filepath.Join(libDir, rel), audio, 0o600); err != nil {
				t.Fatalf("write %s: %v", rel, err)
			}
			_, err := store.UpsertTrack(db, store.Track{
				ID:          id,
				Path:        rel,
				Title:       fmt.Sprintf("Judul %02d", i),
				Artist:      "Artis Utama, Artis Pendukung",
				Album:       fmt.Sprintf("Album rel-%d", i%8),
				DurationMS:  int64(215000 + i*1000),
				Codec:       "flac",
				SampleRate:  96000,
				BitDepth:    24,
				Channels:    2,
				Bitrate:     4608000,
				SizeBytes:   int64(len(audio)),
				ContentHash: fmt.Sprintf("hash-%02d", i),
				ISRC:        fmt.Sprintf("ID%04d", i),
				AddedAt:     now,
				UpdatedAt:   now,
			})
			if err != nil {
				t.Fatalf("UpsertTrack %s: %v", id, err)
			}
		}
	}

	lib := library.New(db, storage.NewLocal(cfg.LibraryDir))
	srv := NewServerWith(db, cfg, Deps{Library: lib})
	env := &testEnv{srv: srv, db: db, data: audio, key: cred.Plain, cfg: cfg, dir: dir}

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
			env := newTestEnv(t, func(c *config.Config) { c.AddonAuthMode = mode })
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
			if first["key"] != "quality" || first["default"] != "original" || first["type"] != "select" {
				t.Fatalf("setelan quality salah: %v", first)
			}
		})
	}
}

func TestUnknownKeyIs404(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(t, http.MethodGet, "/bks_live_tidakada/manifest.json")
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
		if row.ID == "" || row.Title == "" || row.Artist != "Artis Utama, Artis Pendukung" {
			t.Fatalf("track %d tidak lengkap: %+v", i, row)
		}
		if !strings.HasPrefix(row.Album, "Album rel-") {
			t.Fatalf("album track %d kosong: %+v", i, row)
		}
		if row.Format != "flac" || row.AudioQuality != "LOSSLESS" {
			t.Fatalf("format/quality track %d = %s/%s", i, row.Format, row.AudioQuality)
		}
		if row.ISRC == "" {
			t.Fatalf("isrc track %d kosong: %+v", i, row)
		}
	}

	second := env.do(t, http.MethodGet, "/"+env.key+"/search?q=judul")
	if got := second.Header().Get("X-Cache"); got != "HIT" {
		t.Fatalf("X-Cache = %q, mau HIT (query case-insensitive)", got)
	}
	if !bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
		t.Fatal("badan HIT berbeda dari MISS")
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
	if !bytes.Equal(rec.Body.Bytes(), env.data) {
		t.Fatalf("body %d byte, mau %d", rec.Body.Len(), len(env.data))
	}
}

func TestMediaRanges(t *testing.T) {
	env := newTestEnv(t)
	u := env.mediaURL("tr-01")

	t.Run("206 untuk 100-199", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, u, nil)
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
		if !bytes.Equal(rec.Body.Bytes(), env.data[100:200]) {
			t.Fatal("byte range tidak sesuai")
		}
	})

	t.Run("suffix bytes=-100", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("Range", "bytes=-100")
		rec := env.doReq(t, req)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, mau 206", rec.Code)
		}
		want := fmt.Sprintf("bytes %d-%d/%d", testAudioSize-100, testAudioSize-1, testAudioSize)
		if got := rec.Header().Get("Content-Range"); got != want {
			t.Fatalf("Content-Range = %q, mau %q", got, want)
		}
		if !bytes.Equal(rec.Body.Bytes(), env.data[testAudioSize-100:]) {
			t.Fatal("suffix range tidak sesuai")
		}
	})

	t.Run("416 untuk start di luar file", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", testAudioSize+10))
		rec := env.doReq(t, req)
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, mau 416", rec.Code)
		}
	})

	t.Run("HEAD tanpa body", func(t *testing.T) {
		rec := env.do(t, http.MethodHead, u)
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
		other := env.mediaURL("tr-99")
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
	rec := env.do(t, http.MethodGet, "/bks_live_bukan/"+env.key+"/media/tr-01")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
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
		t.Fatalf("GlobalBytes = %d setelah 100 byte ditulis, mau 100", got)
	}

	env.do(t, http.MethodHead, env.mediaURL("tr-01"))
	if got := env.srv.limits.Snapshot().GlobalBytes; got != 100 {
		t.Fatalf("GlobalBytes = %d setelah HEAD, mau tetap 100", got)
	}

	full := env.do(t, http.MethodGet, env.mediaURL("tr-02"))
	if !bytes.Equal(full.Body.Bytes(), env.data) {
		t.Fatal("body penuh tidak identik")
	}
	if got := env.srv.limits.Snapshot().GlobalBytes; got != 100+int64(testAudioSize) {
		t.Fatalf("GlobalBytes = %d, mau %d", got, 100+testAudioSize)
	}
}

func TestBudgetExhaustedBlocksNewStream(t *testing.T) {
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

	rec := env.do(t, http.MethodGet, env.streamURL("tr-19"))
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
	for _, field := range []string{"ok", "auth", "hosts", "catalogue", "cached", "key", "unlimited", "daily", "keyDaily"} {
		if _, ok := raw[field]; !ok {
			t.Fatalf("field %q tidak ada di healthz: %v", field, raw)
		}
	}
	if raw["ok"] != true || raw["auth"] != "log" || raw["catalogue"] != "local" {
		t.Fatalf("ok/auth/catalogue = %v/%v/%v", raw["ok"], raw["auth"], raw["catalogue"])
	}
	if raw["cached"] != float64(20) {
		t.Fatalf("cached = %v, mau 20", raw["cached"])
	}
	if hosts, ok := raw["hosts"].([]any); !ok || len(hosts) != 0 {
		t.Fatalf("hosts = %v, mau array kosong", raw["hosts"])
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
	keyDaily, _ := raw["keyDaily"].(map[string]any)
	if keyDaily == nil || keyDaily["cap_bytes"] != nil {
		t.Fatalf("keyDaily = %v", raw["keyDaily"])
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
	rec = env.do(t, http.MethodPost, "/"+env.key+"/search")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST status = %d, mau 404", rec.Code)
	}
}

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
			t.Fatalf("ipHash = %q, mau hash RemoteAddr 192.0.2.5", got)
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
			t.Fatalf("ipHash = %q, mau hash RemoteAddr", got)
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

func trustedLoopback(c *config.Config) {
	nets, err := httpx.ParseTrustedProxies([]string{"127.0.0.1/32", "::1/128"})
	if err != nil {
		panic(err)
	}
	c.TrustedProxies = []string{"127.0.0.1/32", "::1/128"}
	c.TrustedNets = nets
}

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

	bound := store.HashIP(env.srv.ipSalt, "198.51.100.10")
	if _, err := env.db.Exec(`UPDATE keys SET ip_hash = ? WHERE id = ?`, bound, key.ID); err != nil {
		t.Fatalf("UPDATE ip_hash: %v", err)
	}
	store.InvalidateKeys()
	if code := manifest("198.51.100.10"); code != http.StatusOK {
		t.Fatalf("baris ber-ip_hash dari IP yang cocok = %d, mau 200", code)
	}
	if code := manifest("203.0.113.20"); code != http.StatusNotFound {
		t.Fatalf("baris ber-ip_hash dari IP lain = %d, mau 404", code)
	}
}

func TestMediaUnknownTrack404(t *testing.T) {
	env := newTestEnv(t)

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
	if !bytes.Equal(rec.Body.Bytes(), env.data[:100]) {
		close(writer.release)
		<-done
		t.Fatal("byte range track yang sama tidak sesuai")
	}

	close(writer.release)
	<-done
}

func TestAuthorizeRejectsInactiveOwnerKey(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.AddonAuthMode = "enforce" })
	pw := strings.Join([]string{"addon", "inactive", "pw"}, "-")
	u, err := store.CreateUser(env.db, store.CreateUserInput{
		Username: "nonaktif",
		Password: pw,
		Role:     store.RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	cred, err := store.CreateKey(env.db, store.CreateOpts{
		Note:   "milik member",
		Days:   1,
		UserID: &u.ID,
	})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	userKey := cred.Plain
	// Sebelum dinonaktifkan, key aktif.
	if rec := env.do(t, http.MethodGet, "/"+userKey+"/manifest.json"); rec.Code != http.StatusOK {
		t.Fatalf("manifest aktif = %d, mau 200", rec.Code)
	}
	// Setelah user dinonaktifkan langsung lewat SQL (bypassing key revocation),
	// authorize tetap wajib menolak key karena status owner tidak aktif.
	if _, err := env.db.Exec(`UPDATE users SET disabled_at = ? WHERE id = ?`, time.Now().Unix(), u.ID); err != nil {
		t.Fatal(err)
	}
	if rec := env.do(t, http.MethodGet, "/"+userKey+"/manifest.json"); rec.Code != http.StatusNotFound {
		t.Fatalf("manifest user nonaktif = %d, mau 404", rec.Code)
	}
}

func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}
