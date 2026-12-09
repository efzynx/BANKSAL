package console

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// staticAsset adalah satu berkas /static yang sudah dibaca ke memori saat boot.
// Aset embed tidak punya ModTime sendiri, jadi Last-Modified memakai waktu
// proses start: stabil selama proses hidup, dan ETag berbasis isi membuat
// validasi tetap benar antar build.
type staticAsset struct {
	name  string
	data  []byte
	gz    []byte
	ctype string
	etag  string
	mod   time.Time
}

// minGzipBytes: berkas lebih kecil dari ini tidak layak dikompresi.
const minGzipBytes = 512

// staticModTime mengembalikan waktu modifikasi yang dipakai semua aset embed.
func staticModTime(start time.Time) time.Time {
	if start.IsZero() {
		return time.Now()
	}
	return start
}

// loadStaticAssets membaca seluruh isi FS statis sekali, menghitung ETag dari
// sha256 isi, dan menyiapkan varian gzip untuk aset teks (audit §4.7).
func loadStaticAssets(fsys fs.FS, mod time.Time) map[string]*staticAsset {
	out := make(map[string]*staticAsset)
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		ctype := mime.TypeByExtension(path.Ext(p))
		if ctype == "" {
			ctype = http.DetectContentType(data)
		}
		sum := sha256.Sum256(data)
		a := &staticAsset{
			name:  path.Base(p),
			data:  data,
			ctype: ctype,
			etag:  `"` + hex.EncodeToString(sum[:8]) + `"`,
			mod:   mod,
		}
		if compressible(ctype) && len(data) >= minGzipBytes {
			if gz, err := gzipBytes(data); err == nil {
				a.gz = gz
			}
		}
		out[p] = a
		return nil
	})
	return out
}

// gzipBytes mengompres data dengan level terbaik; aset statis dibaca sekali,
// jadi ukuran lebih penting daripada waktu CPU.
func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// compressible melaporkan apakah tipe konten layak dikompresi. Font dan gambar
// sudah terkompresi; meng-gzip-nya hanya membakar CPU.
func compressible(ctype string) bool {
	base, _, _ := strings.Cut(ctype, ";")
	base = strings.TrimSpace(base)
	switch {
	case strings.HasPrefix(base, "text/"):
		return true
	case base == "application/javascript", base == "application/json",
		base == "application/xml", base == "image/svg+xml",
		base == "application/manifest+json":
		return true
	}
	return false
}

// acceptsGzip melaporkan apakah klien menerima gzip.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(enc), "gzip") {
			continue
		}
		if q, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok && strings.TrimSpace(q) == "0" {
			return false
		}
		return true
	}
	return false
}

// handleStatic menyajikan aset embed dari memori: Cache-Control per jenis,
// ETag + Last-Modified lewat http.ServeContent, dan gzip untuk aset teks.
// ServeContent menangani If-None-Match/If-Modified-Since → 304 tanpa body.
func (s *server) handleStatic() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		asset, ok := s.assets[name]
		if !ok || name == "" {
			http.NotFound(w, r)
			return
		}

		h := w.Header()
		if strings.HasPrefix(name, "fonts/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "public, max-age=3600")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Vary", "Accept-Encoding")
		h.Set("Content-Type", asset.ctype)

		body := asset.data
		etag := asset.etag
		// Range + gzip = range atas byte terkompresi, yang bukan yang diminta
		// klien; biarkan varian identitas untuk request ber-Range.
		if asset.gz != nil && acceptsGzip(r) && r.Header.Get("Range") == "" {
			h.Set("Content-Encoding", "gzip")
			etag = strings.TrimSuffix(asset.etag, `"`) + `-gzip"`
			body = asset.gz
		}
		h.Set("ETag", etag)
		http.ServeContent(w, r, asset.name, asset.mod, bytes.NewReader(body))
	})
}

// assetCount melaporkan jumlah aset statis yang dimuat (dipakai test).
func (s *server) assetCount() int { return len(s.assets) }

// assetETag mengembalikan ETag varian identitas satu aset (dipakai test).
func (s *server) assetETag(name string) (string, bool) {
	a, ok := s.assets[name]
	if !ok {
		return "", false
	}
	return a.etag, true
}

// fmtAsset menormalkan nama aset untuk pesan error.
func fmtAsset(name string) string { return fmt.Sprintf("/static/%s", name) }
