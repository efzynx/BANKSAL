package addon

import (
	"net/http"
	"strings"

	"github.com/efzynx/banksal/internal/store"
)

// searchTrack adalah satu baris hasil pencarian untuk antarmuka addon kompatibel.
type searchTrack struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	Album        string `json:"album"`
	Duration     int64  `json:"duration"`
	ArtworkURL   string `json:"artworkURL"`
	Format       string `json:"format"`
	AudioQuality string `json:"audioQuality"`
	ISRC         string `json:"isrc"`
	// CoverHash disimpan di cache pencarian (tidak diserialisasi) supaya
	// artworkURL selalu disusun per request memakai key peminta, bukan key
	// milik pengguna pertama yang menghangatkan cache.
	CoverHash string `json:"-"`
}

// searchResponse adalah badan sukses /search.
type searchResponse struct {
	Tracks []searchTrack `json:"tracks"`
}

// searchError adalah badan gagal: tracks kosong plus alasan.
type searchError struct {
	Tracks []searchTrack `json:"tracks"`
	Error  string        `json:"error"`
}

// handleSearch mencari katalog SQLite FTS5 dan memetakan hasilnya ke bentuk addon.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	_, raw, _, ok := s.authorize(r)
	if !ok {
		s.notFound(w)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, searchError{Tracks: []searchTrack{}, Error: "q is required"})
		return
	}

	if s.lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, searchError{Tracks: []searchTrack{}, Error: "library unavailable"})
		return
	}

	s.handleSearchLocal(w, r, raw, q)
}

// searchGet mengembalikan hasil cache yang belum kedaluwarsa.
func (s *Server) searchGet(key string) (searchEntry, bool) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	entry, ok := s.searches[key]
	if !ok {
		return searchEntry{}, false
	}
	if entry.gen != store.TracksVersion() {
		delete(s.searches, key)
		return searchEntry{}, false
	}
	if s.now().Sub(entry.at) >= searchTTL {
		delete(s.searches, key)
		return searchEntry{}, false
	}
	return entry, true
}

// searchPut menyimpan hasil pencarian (case-insensitive).
func (s *Server) searchPut(key string, tracks []searchTrack) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if _, exists := s.searches[key]; !exists && len(s.searches) >= searchMaxEntries {
		s.evictSearchLocked()
	}
	s.searches[key] = searchEntry{at: s.now(), tracks: tracks, gen: store.TracksVersion()}
}

// evictSearchLocked membuang entri paling lama supaya peta tidak tumbuh terus.
func (s *Server) evictSearchLocked() {
	var (
		oldestKey string
		oldestAt  = s.now()
	)
	for k, e := range s.searches {
		if e.at.Before(oldestAt) || oldestKey == "" {
			oldestKey, oldestAt = k, e.at
		}
	}
	delete(s.searches, oldestKey)
}
