package addon

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/store"
)

// writeFLACFixture menulis satu berkas FLAC ber-tag ke dalam akar pustaka.
// Byte audio-nya dibuat di kode: repo tidak menyimpan berkas biner.
func writeFLACFixture(t *testing.T, root, rel, title, artist string, seconds int) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	const rate, channels, bits = 96000, 2, 24
	si := make([]byte, 34)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 |
		uint64(rate*seconds)
	binary.BigEndian.PutUint64(si[10:18], packed)

	comments := [][2]string{{"TITLE", title}, {"ARTIST", artist}, {"ALBUM", "Kelana"}}
	vendor := "banksal-test"
	vb := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	out := []byte("fLaC")
	out = append(out, 0x00, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	out = append(out, 0x84, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	// "audio" palsu: cukup berbeda dari berkas lain dan cukup besar untuk Range.
	for i := 0; i < 4096; i++ {
		out = append(out, byte(i*7))
	}
	if err := os.WriteFile(full, out, 0o644); err != nil {
		t.Fatalf("tulis fixture: %v", err)
	}
	return full
}

// newLocalEnv merakit server dalam LIBRARY_MODE=local dengan satu track terimpor.
func newLocalEnv(t *testing.T) (*testEnv, store.Track) {
	t.Helper()
	var libDir string
	env := newTestEnv(t, func(cfg *config.Config) {
		libDir = filepath.Join(cfg.DBPath, "..", "library")
		cfg.LibraryMode = config.LibraryLocal
		cfg.LibraryDir = libDir
	})
	writeFLACFixture(t, libDir, "Tulus/Kelana/02. Kelana.flac", "Kelana", "Tulus", 180)

	if _, err := library.Import(context.Background(), env.db, library.ImportOptions{Dir: libDir}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	hits, err := store.SearchTracks(env.db, "kelana", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("cari setelah impor: %v %d", err, len(hits))
	}
	return env, hits[0]
}

// TestSearchLocalShape memastikan bentuk respons /search mode local identik
// dengan mode upstream — BitChord membaca field yang sama.
func TestSearchLocalShape(t *testing.T) {
	env, track := newLocalEnv(t)

	rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=tulus")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Tracks []map[string]any `json:"tracks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if len(doc.Tracks) != 1 {
		t.Fatalf("tracks = %d, mau 1: %s", len(doc.Tracks), rec.Body.String())
	}
	got := doc.Tracks[0]
	for _, field := range []string{"id", "title", "artist", "album", "duration", "artworkURL", "format", "audioQuality", "isrc"} {
		if _, ok := got[field]; !ok {
			t.Fatalf("field %q tidak ada di respons: %v", field, got)
		}
	}
	if got["id"] != track.ID || got["title"] != "Kelana" || got["artist"] != "Tulus" {
		t.Fatalf("isi = %v", got)
	}
	// Durasi dalam DETIK, bukan milidetik: 180000 ms → 180.
	if got["duration"] != float64(180) {
		t.Fatalf("duration = %v, mau 180 (detik)", got["duration"])
	}
	if got["format"] != "flac" || got["audioQuality"] != "LOSSLESS" {
		t.Fatalf("format/quality = %v/%v", got["format"], got["audioQuality"])
	}
}

// TestStreamLocalReturnsRealMetadata: kualitas di /stream berasal dari tag yang
// benar-benar dibaca, bukan label tetap.
func TestStreamLocalReturnsRealMetadata(t *testing.T) {
	env, track := newLocalEnv(t)

	rec := env.do(t, http.MethodGet, "/"+env.key+"/stream/"+track.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if doc["codec"] != "flac" || doc["container"] != "flac" || doc["mimeType"] != "audio/flac" {
		t.Fatalf("codec = %v/%v/%v", doc["codec"], doc["container"], doc["mimeType"])
	}
	if doc["sampleRate"] != float64(96000) || doc["bitDepth"] != float64(24) || doc["channels"] != float64(2) {
		t.Fatalf("kualitas = %v/%v/%v", doc["sampleRate"], doc["bitDepth"], doc["channels"])
	}
	url, _ := doc["url"].(string)
	if !strings.Contains(url, "/media/"+track.ID) || !strings.Contains(url, "sig=") {
		t.Fatalf("url = %q, mau media bertanda tangan untuk mode disk", url)
	}
}

// TestMediaLocalServesRange: /media mode local menjawab 206 dengan byte asli
// (magic fLaC), termasuk saat Range di tengah berkas (seek).
func TestMediaLocalServesRange(t *testing.T) {
	env, track := newLocalEnv(t)
	path := env.mediaURL(track.ID)

	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Range", "bytes=0-1023")
	rec := env.doReq(t, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, mau 206: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 1024 {
		t.Fatalf("panjang = %d, mau 1024", rec.Body.Len())
	}
	if got := rec.Body.Bytes()[:4]; string(got) != "fLaC" {
		t.Fatalf("byte awal = %x, mau 664c6143", got)
	}

	// Range di tengah berkas.
	mid := httptest.NewRequest(http.MethodGet, path, nil)
	mid.Header.Set("Range", "bytes=2000-2255")
	rec = env.doReq(t, mid)
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 256 {
		t.Fatalf("range tengah = %d/%d", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Range"); !strings.HasPrefix(got, "bytes 2000-2255/") {
		t.Fatalf("Content-Range = %q", got)
	}

	// Tanpa signature: 403, bukan 200.
	bad := env.do(t, http.MethodGet, "/"+env.key+"/media/"+track.ID)
	if bad.Code != http.StatusForbidden {
		t.Fatalf("media tanpa sig = %d, mau 403", bad.Code)
	}
}

// TestLocalUnknownTrackIs404: id yang tidak ada di katalog = 404, sama seperti
// key yang tidak dikenal.
func TestLocalUnknownTrackIs404(t *testing.T) {
	env, _ := newLocalEnv(t)
	rec := env.do(t, http.MethodGet, "/"+env.key+"/stream/tidakada")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
	}
}

// TestHealthzReportsLocalMode: operator harus bisa membedakan mode dari /healthz.
func TestHealthzReportsLocalMode(t *testing.T) {
	env, _ := newLocalEnv(t)
	rec := env.do(t, http.MethodGet, "/"+env.key+"/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if doc["catalogue"] != "local" {
		t.Fatalf("catalogue = %v, mau local", doc["catalogue"])
	}
	if doc["cached"] != float64(1) {
		t.Fatalf("cached = %v, mau jumlah track (1)", doc["cached"])
	}
}

// TestSearchCacheInvalidatedByCatalogChange: hasil kosong yang sudah di-cache
// tidak boleh bertahan setelah katalog berubah. Tanpa invalidasi, track yang
// baru diindeks dari R2 tidak muncul sampai TTL 10 menit habis — persis gejala
// "sudah diindeks tapi search masih kosong".
func TestSearchCacheInvalidatedByCatalogChange(t *testing.T) {
	env, _ := newLocalEnv(t)

	// Query yang belum punya hasil: di-cache sebagai daftar kosong.
	rec := env.do(t, http.MethodGet, "/"+env.key+"/search?q=teh")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Cache"); got != "MISS" {
		t.Fatalf("X-Cache pertama = %q, mau MISS", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"tracks":[]`) {
		t.Fatalf("hasil pertama = %s, mau kosong", body)
	}

	// Katalog berubah (setara indeks objek R2).
	if _, err := store.UpsertTrack(env.db, store.Track{
		Path:       "Tulus/Teh Hijau.flac",
		Title:      "Teh Hijau",
		Artist:     "Tulus",
		Codec:      "flac",
		SampleRate: 48000,
		BitDepth:   24,
		Channels:   2,
		DurationMS: 180000,
		SizeBytes:  45147034,
	}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}

	rec = env.do(t, http.MethodGet, "/"+env.key+"/search?q=teh")
	if got := rec.Header().Get("X-Cache"); got != "MISS" {
		t.Fatalf("X-Cache setelah perubahan = %q, mau MISS (cache lama harus dibuang)", got)
	}
	if body := rec.Body.String(); !strings.Contains(body, "Teh Hijau") {
		t.Fatalf("hasil setelah indeks = %s, mau memuat 'Teh Hijau'", body)
	}
}
