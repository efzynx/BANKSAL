package addon

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// File ini berisi jalur HTTP untuk LIBRARY_MODE=local: pencarian dari SQLite,
// metadata dari tabel tracks, dan byte dari storage. Bentuk respons JSON-nya
// sama persis dengan jalur upstream — BitChord tidak tahu mode mana yang aktif.

// presignTTL mengembalikan umur presigned URL dari konfigurasi.
func (s *Server) presignTTL() time.Duration {
	ttl := 900
	if s.cfg != nil && s.cfg.PresignTTLSeconds > 0 {
		ttl = s.cfg.PresignTTLSeconds
	}
	return time.Duration(ttl) * time.Second
}

// containerOf memetakan codec ke nama container yang dipakai protokol.
func containerOf(codec string) string {
	switch codec {
	case "alac", "aac":
		return "mp4"
	case "":
		return "flac"
	default:
		return codec
	}
}

// qualityOf memberi label kualitas dari codec sebenarnya, bukan dari tebakan.
func qualityOf(codec string) string {
	switch codec {
	case "flac", "alac":
		return "LOSSLESS"
	default:
		return "HIGH"
	}
}

// handleSearchLocal menjawab /{key}/search dari indeks FTS5.
func (s *Server) handleSearchLocal(w http.ResponseWriter, r *http.Request, q string) {
	// Cache pencarian dipakai bersama jalur upstream; prefix "local:" menjaga
	// hasil kedua mode tidak pernah tercampur setelah restart dengan mode lain.
	cacheKey := "local:" + strings.ToLower(q)
	if entry, ok := s.searchGet(cacheKey); ok {
		w.Header().Set("X-Cache", "HIT")
		writeJSON(w, http.StatusOK, searchResponse{Tracks: entry.tracks})
		return
	}

	tracks, err := s.lib.Search(q, maxSearchTracks)
	if err != nil {
		slog.Error("addon: pencarian pustaka gagal", "err", err.Error())
		writeJSON(w, http.StatusInternalServerError,
			searchError{Tracks: []searchTrack{}, Error: "library unavailable"})
		return
	}

	rows := make([]searchTrack, 0, len(tracks))
	for _, t := range tracks {
		container := containerOf(t.Codec)
		rows = append(rows, searchTrack{
			ID:           t.ID,
			Title:        t.Title,
			Artist:       t.Artist,
			Album:        t.Album,
			Duration:     t.DurationSeconds(),
			ArtworkURL:   "",
			Format:       container,
			AudioQuality: qualityOf(t.Codec),
			ISRC:         "",
		})
	}
	s.searchPut(cacheKey, rows)
	w.Header().Set("X-Cache", "MISS")
	writeJSON(w, http.StatusOK, searchResponse{Tracks: rows})
}

// handleStreamLocal menjawab /{key}/stream/{id} dengan metadata dari baris
// tracks dan URL byte dari storage. Bila storage tidak bisa memberi presigned
// URL (disk lokal), URL menunjuk /media bertanda tangan seperti jalur upstream.
func (s *Server) handleStreamLocal(w http.ResponseWriter, r *http.Request, key *store.Key, raw, ipHash, id string) {
	if reason, retry := s.limits.Verdict(ipHash, key, id); reason != "" {
		writeQuotaDenied(w, reason, retry)
		return
	}
	release, slotOK := s.limits.AcquireMedia(ipHash, key, id)
	if !slotOK {
		writePlain(w, http.StatusTooManyRequests, "rate-limit", mediaSlotRetryAfter)
		return
	}
	defer release()

	t, err := s.lib.Get(id)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			// Track tidak ada: 404 tanpa booking, sama seperti jalur upstream.
			writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
			return
		}
		slog.Error("addon: baca track gagal", "id", id, "err", err.Error())
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "library unavailable"})
		return
	}

	url := ""
	if presigned, ok, perr := s.lib.Presign(r.Context(), t.Path, s.presignTTL()); perr != nil {
		// Storage jarak jauh gagal menandatangani: jangan menutupinya dengan
		// fallback diam-diam ke disk, karena berkasnya mungkin tidak ada di sana.
		slog.Error("addon: presign gagal", "id", id, "err", perr.Error())
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "storage unavailable"})
		return
	} else if ok {
		url = presigned
	}
	if url == "" {
		path := mediaPath(raw, id)
		exp, sig := s.signMedia(path)
		url = fmt.Sprintf("%s%s?exp=%d&sig=%s", s.publicBase(r), path, exp, sig)
	}

	container := containerOf(t.Codec)
	doc := streamDoc{
		URL:        url,
		Format:     container,
		Quality:    qualityOf(t.Codec),
		Codec:      t.Codec,
		Container:  container,
		MimeType:   mimeFor(t.Codec, container),
		Manifest:   "none",
		Encrypted:  false,
		SampleRate: t.SampleRate,
		BitDepth:   t.BitDepth,
		Bitrate:    t.Bitrate,
		Channels:   t.Channels,
	}

	// Booking hanya saat akan menjawab 200 (§7.1).
	s.limits.Book(ipHash, key, id)
	writeJSON(w, http.StatusOK, doc)
}

// handleMediaLocal menyajikan byte dari storage dengan dukungan Range. Untuk
// disk lokal ini jalur sungguhan; untuk R2 ini cadangan bila presigned URL
// tidak dipakai.
func (s *Server) handleMediaLocal(w http.ResponseWriter, r *http.Request, key *store.Key, ipHash, id string) {
	t, err := s.lib.Get(id)
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "library unavailable"})
		return
	}

	// Storage jarak jauh: byte tidak pernah melewati server ini. 302 ke
	// presigned URL, dan tidak ada slot/kuota byte yang dipakai di sini —
	// byte-nya keluar dari R2, bukan dari kita.
	if presigned, ok, perr := s.lib.Presign(r.Context(), t.Path, s.presignTTL()); perr != nil {
		slog.Error("addon: presign media gagal", "id", id, "err", perr.Error())
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "storage unavailable"})
		return
	} else if ok {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, presigned, http.StatusFound)
		return
	}

	release, slotOK := s.limits.AcquireMedia(ipHash, key, id)
	if !slotOK {
		writePlain(w, http.StatusTooManyRequests, "rate-limit", mediaSlotRetryAfter)
		return
	}
	defer release()

	st := s.lib.Storage()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "storage unavailable"})
		return
	}

	f, err := st.Open(r.Context(), t.Path, t.SizeBytes)
	if err != nil {
		if errors.Is(err, storage.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
			return
		}
		slog.Error("addon: buka objek gagal", "id", id, "err", err.Error())
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "storage unavailable"})
		return
	}
	defer f.Close()

	container := containerOf(t.Codec)
	// Content-Type menentukan extractor di klien, jadi diambil dari codec yang
	// benar-benar tercatat saat impor — bukan ditebak dari nama berkas.
	w.Header().Set("Content-Type", mimeFor(t.Codec, container))
	w.Header().Set("Cache-Control", "private, max-age=3600")

	// ServeContent menangani Range, 206, 416, HEAD, dan If-Range dengan benar;
	// menghitung byte yang benar-benar ditulis dilakukan pembungkus di bawah.
	cw := &countingResponseWriter{ResponseWriter: w, add: func(n int64) {
		s.limits.AddBytes(ipHash, key, n)
	}}
	http.ServeContent(cw, r, "", time.Unix(t.UpdatedAt, 0), f)
}

// countingResponseWriter meneruskan seluruh ResponseWriter (Header, WriteHeader,
// Flush) dan menghitung byte body yang benar-benar ditulis — angka yang sama
// dengan yang dicatat /media pada jalur upstream.
type countingResponseWriter struct {
	http.ResponseWriter
	add func(int64)
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	if n > 0 && c.add != nil {
		c.add(int64(n))
	}
	return n, err
}
