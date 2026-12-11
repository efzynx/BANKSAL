package addon

import (
	"net/http"
	"strings"
)

// handleMedia menyajikan byte audio bertanda tangan dari storage lokal atau
// 302 redirect ke presigned URL R2.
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
	if s.lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "library unavailable"})
		return
	}
	s.handleMediaLocal(w, r, key, ipHash, id)
}

// verifyMediaFor memeriksa signature terhadap path yang dipakai klien. Path
// hasil EscapedPath diutamakan, dengan bentuk kanonik sebagai cadangan bila
// ServeMux sudah meng-unescape segmen.
func (s *Server) verifyMediaFor(r *http.Request, rawKey, id string) bool {
	exp := r.URL.Query().Get("exp")
	sig := r.URL.Query().Get("sig")
	if s.verifyMedia(r.URL.EscapedPath(), exp, sig) {
		return true
	}
	canonical := mediaPath(rawKey, id)
	return canonical != r.URL.EscapedPath() && s.verifyMedia(canonical, exp, sig)
}
