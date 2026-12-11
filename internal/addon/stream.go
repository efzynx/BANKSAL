package addon

import (
	"io"
	"net/http"
	"strconv"
	"strings"
)

// streamDoc adalah badan JSON /stream/<id>.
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

// handleStream memverifikasi key, kuota, dan slot, lalu menyajikan metadata
// track dari SQLite beserta URL stream (presigned R2 atau /media bertanda tangan).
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
	if s.lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "library unavailable"})
		return
	}
	s.handleStreamLocal(w, r, key, raw, ipHash, id)
}

// mimeFor memetakan codec dan container ke MIME type HTTP.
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

// writeQuotaDenied menulis 403 body teks polos + Retry-After.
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
