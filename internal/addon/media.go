package addon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/efzynx/banksal/internal/upstream"
)

// handleMedia adalah range proxy bertanda tangan (§8.5).
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	key, raw, ipHash, ok := s.authorize(r)
	if !ok {
		s.notFound(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || !s.verifyMediaFor(r, raw, id) {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "link expired or invalid"})
		return
	}

	if s.lib != nil {
		s.handleMediaLocal(w, r, key, ipHash, id)
		return
	}

	release, slotOK := s.limits.AcquireMedia(ipHash, key, id)
	if !slotOK {
		writePlain(w, http.StatusTooManyRequests, "rate-limit", mediaSlotRetryAfter)
		return
	}
	defer release()

	job, err := s.cache.Open(id)
	if err != nil {
		writeUnavailable(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), mediaTotalWait)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		if errors.Is(err, upstream.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown track"})
			return
		}
		writeUnavailable(w, err)
		return
	}

	start, end, status, ok := parseRange(r.Header.Get("Range"), total)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}

	mime := job.Mime(r.Context())
	length := end - start + 1

	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if status == http.StatusPartialContent {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}

	body := job.Stream(r.Context(), start, end)
	defer body.Close()
	_, _ = io.Copy(&countingWriter{w: w, add: func(n int64) {
		// Byte yang benar-benar ditulis, bukan Content-Length (§7.2); HEAD = 0.
		s.limits.AddBytes(ipHash, key, n)
	}}, body)
}

// verifyMediaFor memeriksa signature terhadap path yang dipakai klien. Path
// hasil EscapedPath diutamakan (§8.4), dengan bentuk kanonik sebagai cadangan
// bila ServeMux sudah meng-unescape segmen.
func (s *Server) verifyMediaFor(r *http.Request, rawKey, id string) bool {
	exp := r.URL.Query().Get("exp")
	sig := r.URL.Query().Get("sig")
	if s.verifyMedia(r.URL.EscapedPath(), exp, sig) {
		return true
	}
	canonical := mediaPath(rawKey, id)
	return canonical != r.URL.EscapedPath() && s.verifyMedia(canonical, exp, sig)
}

// parseRange menerjemahkan header Range menjadi byte [start, end]. ok=false
// berarti 416: Range tidak bisa diparse, end < start, atau start di luar file.
func parseRange(header string, total int64) (start, end int64, status int, ok bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		if total <= 0 {
			return 0, 0, 0, false
		}
		return 0, total - 1, http.StatusOK, true
	}
	if total <= 0 || !strings.HasPrefix(header, "bytes=") {
		return 0, 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(header, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, 0, false
	}
	first, last, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, 0, false
	}
	first, last = strings.TrimSpace(first), strings.TrimSpace(last)

	switch {
	case first == "" && last == "":
		return 0, 0, 0, false
	case first == "":
		// bytes=-N: N byte terakhir.
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, 0, false
		}
		if n > total {
			n = total
		}
		return total - n, total - 1, http.StatusPartialContent, true
	default:
		start, err := strconv.ParseInt(first, 10, 64)
		if err != nil || start < 0 {
			return 0, 0, 0, false
		}
		end := total - 1
		if last != "" {
			v, err := strconv.ParseInt(last, 10, 64)
			if err != nil || v < 0 {
				return 0, 0, 0, false
			}
			end = v
		}
		if end >= total {
			end = total - 1
		}
		if end < start || start >= total {
			return 0, 0, 0, false
		}
		return start, end, http.StatusPartialContent, true
	}
}

// countingWriter menghitung byte yang berhasil ditulis ke klien.
type countingWriter struct {
	w   io.Writer
	add func(int64)
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 && c.add != nil {
		c.add(int64(n))
	}
	return n, err
}
