package addon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/efzynx/banksal/internal/addon/cache"
	"github.com/efzynx/banksal/internal/upstream"
)

// streamDoc adalah badan JSON /stream/<id> (§6.3).
type streamDoc struct {
	URL        string `json:"url"`
	Format     string `json:"format"`
	Quality    string `json:"quality"`
	Codec      string `json:"codec"`
	Container  string `json:"container"`
	MimeType   string `json:"mimeType"`
	Manifest   string `json:"manifest"`
	Encrypted  bool   `json:"encrypted"`
	SampleRate int    `json:"sampleRate,omitempty"`
	BitDepth   int    `json:"bitDepth,omitempty"`
	Bitrate    int64  `json:"bitrate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
}

// handleStream menjalankan urutan §8.3: key → kuota → slot → job cache → probe
// → booking → JSON metadata dengan signed URL.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	key, raw, ipHash, ok := s.authorize(r)
	if !ok {
		s.notFound(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
		return
	}

	// Mode local: metadata dari baris tracks, byte dari storage.
	if s.lib != nil {
		s.handleStreamLocal(w, r, key, raw, ipHash, id)
		return
	}

	// 2. Kuota harian: 403 teks polos, bukan JSON (§6.4).
	if reason, retry := s.limits.Verdict(ipHash, key, id); reason != "" {
		writeQuotaDenied(w, reason, retry)
		return
	}

	// 3. Slot stream bersamaan: satu response /stream memegang slot sampai
	// selesai, sama seperti /media (§7.4).
	release, slotOK := s.limits.AcquireMedia(ipHash, key, id)
	if !slotOK {
		writePlain(w, http.StatusTooManyRequests, "rate-limit", mediaSlotRetryAfter)
		return
	}
	defer release()

	// 4. Pastikan job cache berjalan; /stream memanaskannya sebelum pemutar
	// meminta byte pertama.
	job, err := s.cache.Open(id)
	if err != nil {
		writeUnavailable(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), streamProbeWait)
	info, perr := job.Probe(ctx)
	cancel()

	codec, container, mime := info.Codec, info.Container, info.Mime
	if perr != nil {
		switch {
		case errors.Is(perr, upstream.ErrNotFound):
			// 5. Track memang tidak ada: 404 tanpa booking (§7.1).
			writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
			return
		case errors.Is(perr, cache.ErrNotReady), errors.Is(perr, cache.ErrTimeout),
			errors.Is(perr, context.DeadlineExceeded):
			// Probe belum siap: jawab sekarang dari hint pencarian, tetap 200.
			codec, container, mime = s.hintFor(id)
		default:
			var rl *upstream.ErrRateLimited
			if errors.As(perr, &rl) {
				w.Header().Set("Retry-After", strconv.Itoa(rl.RetryAfter))
				writeJSON(w, http.StatusTooManyRequests, errorBody{Error: "upstream rate limited"})
				return
			}
			if errors.Is(perr, upstream.ErrSessionRejected) {
				writeUnavailable(w, perr)
				return
			}
			// 6. Upstream gagal: 503 + Retry-After 3.
			w.Header().Set("Retry-After", "3")
			writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "upstream unavailable"})
			return
		}
	}

	if codec == "" {
		codec = "flac"
	}
	if container == "" {
		container = codec
	}
	if mime == "" || mime == "application/octet-stream" {
		mime = mimeFor(codec, container)
	}

	path := mediaPath(raw, id)
	exp, sig := s.signMedia(path)
	doc := streamDoc{
		URL:       fmt.Sprintf("%s%s?exp=%d&sig=%s", s.publicBase(r), path, exp, sig),
		Format:    container,
		Quality:   qualityFor(codec),
		Codec:     codec,
		Container: container,
		MimeType:  mime,
		Manifest:  "none",
		Encrypted: false,
	}
	if perr == nil {
		doc.SampleRate = info.SampleRate
		doc.BitDepth = info.BitDepth
		doc.Bitrate = info.Bitrate
		doc.Channels = info.Channels
	}

	// 7. Booking unit track, hanya saat akan menjawab 200 (§7.1).
	s.limits.Book(ipHash, key, id)
	writeJSON(w, http.StatusOK, doc)
}

// qualityFor memberi label kualitas seperti contoh §6.3.
func qualityFor(codec string) string {
	switch codec {
	case "flac", "alac":
		return "LOSSLESS"
	default:
		return "HIGH"
	}
}

// mimeFor adalah cadangan ketika byte awal tidak terbaca (§8.5).
func mimeFor(codec, container string) string {
	switch {
	case codec == "flac":
		return "audio/flac"
	case codec == "alac", container == "mp4", codec == "aac":
		return "audio/mp4"
	case codec == "mp3":
		return "audio/mpeg"
	case codec == "opus", container == "ogg":
		return "audio/ogg"
	case container == "wav":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}

// writeQuotaDenied menulis 403 body teks polos + Retry-After (§6.4).
func writeQuotaDenied(w http.ResponseWriter, reason string, retry int) {
	writePlain(w, http.StatusForbidden, reason, retry)
}

// writePlain menulis status dengan body teks polos (bukan JSON) dan
// Cache-Control: no-store.
func writePlain(w http.ResponseWriter, status int, body string, retry int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// writeUnavailable memetakan kegagalan cache/upstream ke 503 (§8.3).
func writeUnavailable(w http.ResponseWriter, err error) {
	if errors.Is(err, upstream.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
		return
	}
	if errors.Is(err, upstream.ErrSessionRejected) {
		// Gerbang sesi upstream: bukan gangguan, bukan juga kesalahan klien.
		// 502 dengan pesan sendiri supaya operator tahu yang harus diperbarui
		// adalah token `s`, bukan menarik ulang cache.
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusBadGateway, errorBody{Error: "upstream session expired"})
		return
	}
	var rl *upstream.ErrRateLimited
	if errors.As(err, &rl) {
		w.Header().Set("Retry-After", strconv.Itoa(rl.RetryAfter))
		writeJSON(w, http.StatusTooManyRequests, errorBody{Error: "upstream rate limited"})
		return
	}
	w.Header().Set("Retry-After", "3")
	writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "upstream unavailable"})
}
