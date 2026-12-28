package addon

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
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

// writeFLACWithCoverFixture menulis FLAC dengan blok PICTURE (front cover) + ISRC.
func writeFLACWithCoverFixture(t *testing.T, root, rel, title, artist, isrc string) []byte {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 240, G: 50, B: 80, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	art := jpg.Bytes()

	const rate, channels, bits, seconds = 48000, 2, 24, 165
	si := make([]byte, 34)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 | uint64(rate*seconds)
	binary.BigEndian.PutUint64(si[10:18], packed)

	comments := [][2]string{{"TITLE", title}, {"ARTIST", artist}, {"ALBUM", "eternal sunshine"}, {"ISRC", isrc}}
	vendor := "banksal-test"
	vb := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	pic := make([]byte, 0, 32+len("image/jpeg")+len(art))
	pic = binary.BigEndian.AppendUint32(pic, 3) // Cover (front)
	pic = binary.BigEndian.AppendUint32(pic, uint32(len("image/jpeg")))
	pic = append(pic, "image/jpeg"...)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, 0)
	pic = binary.BigEndian.AppendUint32(pic, uint32(len(art)))
	pic = append(pic, art...)

	out := []byte("fLaC")
	out = append(out, 0x00, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	out = append(out, 0x04, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	out = append(out, 0x86, byte(len(pic)>>16), byte(len(pic)>>8), byte(len(pic)))
	out = append(out, pic...)
	out = append(out, []byte("audio-bytes-cover-test")...)

	if err := os.WriteFile(full, out, 0o644); err != nil {
		t.Fatalf("tulis fixture: %v", err)
	}
	return art
}

// TestSearchLocalArtworkAndCoverEndpoint membuktikan:
// 1) /search mengembalikan artworkURL + isrc,
// 2) cache pencarian tidak membocorkan key antar pengguna (key B mendapat URL milik key B),
// 3) /{key}/cover/{hash} menyajikan JPEG + ETag 304, dan menolak key/hash tidak sah dengan 404.
func TestSearchLocalArtworkAndCoverEndpoint(t *testing.T) {
	var libDir string
	env := newTestEnv(t, func(cfg *config.Config) {
		libDir = filepath.Join(cfg.DBPath, "..", "library")
		cfg.LibraryMode = config.LibraryLocal
		cfg.LibraryDir = libDir
	})
	art := writeFLACWithCoverFixture(t, libDir, "Ariana/bye.flac", "bye", "Ariana Grande", "USUM72401001")
	if _, err := library.Import(context.Background(), env.db, library.ImportOptions{Dir: libDir}); err != nil {
		t.Fatalf("Import: %v", err)
	}

	// Buat key kedua untuk menguji isolasi key pada cache /search.
	credB, err := store.CreateKey(env.db, store.CreateOpts{
		Note: "Anggota B",
		Days: 30,
	})
	if err != nil {
		t.Fatalf("CreateKey B: %v", err)
	}
	keyB := credB.Plain

	recA := env.do(t, http.MethodGet, "/"+env.key+"/search?q=ariana")
	if recA.Code != http.StatusOK || recA.Header().Get("X-Cache") != "MISS" {
		t.Fatalf("search A = %d cache=%q: %s", recA.Code, recA.Header().Get("X-Cache"), recA.Body.String())
	}
	var docA searchResponse
	if err := json.Unmarshal(recA.Body.Bytes(), &docA); err != nil || len(docA.Tracks) != 1 {
		t.Fatalf("decode A: err=%v tracks=%d", err, len(docA.Tracks))
	}
	if docA.Tracks[0].ISRC != "USUM72401001" {
		t.Fatalf("ISRC = %q, mau USUM72401001", docA.Tracks[0].ISRC)
	}
	if !strings.Contains(docA.Tracks[0].ArtworkURL, "/"+env.key+"/cover/") {
		t.Fatalf("artworkURL A = %q, harus memuat key A", docA.Tracks[0].ArtworkURL)
	}

	// Key B mencari query sama (X-Cache: HIT) — artworkURL WAJIB memakai key B, bukan key A.
	recB := env.do(t, http.MethodGet, "/"+keyB+"/search?q=ariana")
	if recB.Code != http.StatusOK || recB.Header().Get("X-Cache") != "HIT" {
		t.Fatalf("search B = %d cache=%q", recB.Code, recB.Header().Get("X-Cache"))
	}
	var docB searchResponse
	if err := json.Unmarshal(recB.Body.Bytes(), &docB); err != nil || len(docB.Tracks) != 1 {
		t.Fatalf("decode B: err=%v tracks=%d", err, len(docB.Tracks))
	}
	if !strings.Contains(docB.Tracks[0].ArtworkURL, "/"+keyB+"/cover/") {
		t.Fatalf("artworkURL B = %q, bocor key A atau tidak memakai key B!", docB.Tracks[0].ArtworkURL)
	}
	if strings.Contains(docB.Tracks[0].ArtworkURL, env.key) {
		t.Fatalf("artworkURL B membocorkan key A: %q", docB.Tracks[0].ArtworkURL)
	}

	// Ambil gambar sampul lewat URL yang dikembalikan.
	u, err := url.Parse(docA.Tracks[0].ArtworkURL)
	if err != nil {
		t.Fatalf("parse artworkURL: %v", err)
	}
	cov := env.do(t, http.MethodGet, u.RequestURI())
	if cov.Code != http.StatusOK {
		t.Fatalf("GET cover = %d: %s", cov.Code, cov.Body.String())
	}
	if ct := cov.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("Content-Type = %q, mau image/jpeg", ct)
	}
	if cc := cov.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control = %q, mau immutable", cc)
	}
	if !bytes.Equal(cov.Body.Bytes(), art) {
		t.Fatalf("byte sampul berbeda (%d vs %d)", cov.Body.Len(), len(art))
	}

	// If-None-Match cocok → 304 Not Modified.
	etag := cov.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
	req304.Header.Set("If-None-Match", etag)
	res304 := env.doReq(t, req304)
	if res304.Code != http.StatusNotModified || res304.Body.Len() != 0 {
		t.Fatalf("If-None-Match = %d len=%d, mau 304 kosong", res304.Code, res304.Body.Len())
	}

	// Key salah atau hash tidak valid → 404.
	if bad := env.do(t, http.MethodGet, "/key-palsu/cover/"+strings.Repeat("a", 64)); bad.Code != http.StatusNotFound {
		t.Fatalf("key palsu = %d, mau 404", bad.Code)
	}
	if bad := env.do(t, http.MethodGet, "/"+env.key+"/cover/bukan-hex"); bad.Code != http.StatusNotFound {
		t.Fatalf("hash tidak valid = %d, mau 404", bad.Code)
	}
	if bad := env.do(t, http.MethodGet, "/"+env.key+"/cover/"+strings.Repeat("0", 64)); bad.Code != http.StatusNotFound {
		t.Fatalf("hash tidak ada = %d, mau 404", bad.Code)
	}
}

func TestPublicBasePrefersAddonHostAndOverride(t *testing.T) {
	trusted, err := httpx.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}

	// 1) Host cocok ADDON_HOSTS dari proxy tepercaya → memakai host addon + X-Forwarded-Proto.
	env := newTestEnv(t, func(cfg *config.Config) {
		cfg.PublicBaseURL = "https://api.banksal.example"
		cfg.AddonHosts = []string{"addon1.banksal.example", "addon2.banksal.example:8443"}
		cfg.TrustedNets = trusted
	})
	reqAddon := httptest.NewRequest(http.MethodGet, "http://addon1.banksal.example/test", nil)
	reqAddon.Host = "addon1.banksal.example"
	reqAddon.RemoteAddr = "127.0.0.1:54321"
	reqAddon.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqAddon); got != "https://addon1.banksal.example" {
		t.Fatalf("publicBase addon host = %q, mau https://addon1.banksal.example", got)
	}

	// Direct HTTPS dengan X-Forwarded-Proto: http palsu dari client tidak tepercaya harus tetap https.
	reqForgedHTTP := httptest.NewRequest(http.MethodGet, "https://addon1.banksal.example/test", nil)
	reqForgedHTTP.Host = "addon1.banksal.example"
	reqForgedHTTP.RemoteAddr = "203.0.113.10:54321"
	reqForgedHTTP.TLS = &tls.ConnectionState{}
	reqForgedHTTP.Header.Set("X-Forwarded-Proto", "http")
	if got := env.srv.publicBase(reqForgedHTTP); got != "https://addon1.banksal.example" {
		t.Fatalf("publicBase forged http downgrade = %q, mau https://addon1.banksal.example", got)
	}

	// Direct plain HTTP dengan X-Forwarded-Proto: https palsu dari client tidak tepercaya harus tetap http.
	reqForgedHTTPS := httptest.NewRequest(http.MethodGet, "http://addon1.banksal.example/test", nil)
	reqForgedHTTPS.Host = "addon1.banksal.example"
	reqForgedHTTPS.RemoteAddr = "203.0.113.10:54321"
	reqForgedHTTPS.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqForgedHTTPS); got != "http://addon1.banksal.example" {
		t.Fatalf("publicBase forged https = %q, mau http://addon1.banksal.example", got)
	}

	// Port default 443 di HTTPS dinormalisasi ke otoritas kanonik tanpa port.
	reqDefaultPort := httptest.NewRequest(http.MethodGet, "https://addon1.banksal.example:443/test", nil)
	reqDefaultPort.Host = "addon1.banksal.example:443"
	reqDefaultPort.RemoteAddr = "127.0.0.1:54321"
	reqDefaultPort.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqDefaultPort); got != "https://addon1.banksal.example" {
		t.Fatalf("publicBase default port = %q, mau https://addon1.banksal.example", got)
	}

	// Port tidak terdaftar di ADDON_HOSTS ditolak dan fallback ke PublicBaseURL.
	reqBadPort := httptest.NewRequest(http.MethodGet, "http://addon1.banksal.example:1234/test", nil)
	reqBadPort.Host = "addon1.banksal.example:1234"
	reqBadPort.RemoteAddr = "127.0.0.1:54321"
	reqBadPort.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqBadPort); got != "https://api.banksal.example" {
		t.Fatalf("publicBase unvalidated port = %q, mau https://api.banksal.example", got)
	}

	// Port eksplisit yang terdaftar di ADDON_HOSTS diterima; port lain atau tanpa port ditolak.
	reqExplicitPort := httptest.NewRequest(http.MethodGet, "http://addon2.banksal.example:8443/test", nil)
	reqExplicitPort.Host = "addon2.banksal.example:8443"
	reqExplicitPort.RemoteAddr = "127.0.0.1:54321"
	reqExplicitPort.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqExplicitPort); got != "https://addon2.banksal.example:8443" {
		t.Fatalf("publicBase explicit port = %q, mau https://addon2.banksal.example:8443", got)
	}
	reqMissingExplicitPort := httptest.NewRequest(http.MethodGet, "http://addon2.banksal.example/test", nil)
	reqMissingExplicitPort.Host = "addon2.banksal.example"
	reqMissingExplicitPort.RemoteAddr = "127.0.0.1:54321"
	reqMissingExplicitPort.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqMissingExplicitPort); got != "https://api.banksal.example" {
		t.Fatalf("publicBase missing explicit port = %q, mau https://api.banksal.example", got)
	}

	// Host tidak ada di ADDON_HOSTS (mencegah spoof Host header) → fallback ke PublicBaseURL.
	reqSpoof := httptest.NewRequest(http.MethodGet, "http://evil.example/test", nil)
	reqSpoof.Host = "evil.example"
	reqSpoof.RemoteAddr = "127.0.0.1:54321"
	reqSpoof.Header.Set("X-Forwarded-Proto", "https")
	if got := env.srv.publicBase(reqSpoof); got != "https://api.banksal.example" {
		t.Fatalf("publicBase spoofed host = %q, mau https://api.banksal.example", got)
	}

	// 2) BANKSAL_ADDON_PUBLIC_BASE_URL eksplisit selalu menang (termasuk path prefix).
	env2 := newTestEnv(t, func(cfg *config.Config) {
		cfg.PublicBaseURL = "https://api.banksal.example"
		cfg.AddonPublicBaseURL = "https://cdn-addon.banksal.example/addon/"
		cfg.AddonHosts = []string{"addon1.banksal.example"}
	})
	if got := env2.srv.publicBase(reqAddon); got != "https://cdn-addon.banksal.example/addon" {
		t.Fatalf("publicBase override = %q, mau https://cdn-addon.banksal.example/addon", got)
	}
}

func TestAddonStreamRecordsEventsAndIgnoresHead(t *testing.T) {
	env, track := newLocalEnv(t)
	now := time.Unix(1_700_000_000, 0)
	env.srv.now = func() time.Time { return now }
	if _, err := env.db.Exec(`UPDATE keys SET unlimited = 1`); err != nil {
		t.Fatalf("mark key unlimited: %v", err)
	}

	countEvents := func() int {
		t.Helper()
		var n int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM addon_stream_events WHERE track_id = ?`, track.ID).Scan(&n); err != nil {
			t.Fatalf("count addon_stream_events: %v", err)
		}
		return n
	}

	if rec := env.do(t, http.MethodHead, "/"+env.key+"/stream/"+track.ID); rec.Code != http.StatusOK {
		t.Fatalf("HEAD stream = %d", rec.Code)
	}
	if n := countEvents(); n != 0 {
		t.Fatalf("HEAD must not record addon event, got %d", n)
	}

	if rec := env.do(t, http.MethodGet, "/"+env.key+"/stream/"+track.ID); rec.Code != http.StatusOK {
		t.Fatalf("GET stream #1 = %d %s", rec.Code, rec.Body.String())
	}
	if n := countEvents(); n != 1 {
		t.Fatalf("first GET must record 1 addon event on unlimited key, got %d", n)
	}

	now = now.Add(15 * time.Second)
	if rec := env.do(t, http.MethodGet, "/"+env.key+"/stream/"+track.ID); rec.Code != http.StatusOK {
		t.Fatalf("GET stream retry = %d", rec.Code)
	}
	if n := countEvents(); n != 1 {
		t.Fatalf("retry within dedupe window must not inflate count, got %d", n)
	}

	now = now.Add(3 * time.Minute)
	if rec := env.do(t, http.MethodGet, "/"+env.key+"/stream/"+track.ID); rec.Code != http.StatusOK {
		t.Fatalf("GET stream replay = %d", rec.Code)
	}
	if n := countEvents(); n != 2 {
		t.Fatalf("replay after dedupe window must record 2nd event, got %d", n)
	}
}
