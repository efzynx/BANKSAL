package addon

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/upstream"
)

// searchTrack adalah satu baris hasil pencarian, bentuknya persis §8.2.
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

// searchResponse adalah badan sukses §8.2.
type searchResponse struct {
	Tracks []searchTrack `json:"tracks"`
}

// searchError adalah badan gagal: tracks kosong plus alasan.
type searchError struct {
	Tracks []searchTrack `json:"tracks"`
	Error  string        `json:"error"`
}

// handleSearch mem-proxy katalog dan memetakan hasilnya ke bentuk BitChord.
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

	if s.lib != nil {
		s.handleSearchLocal(w, r, raw, q)
		return
	}

	cacheKey := strings.ToLower(q)
	if entry, ok := s.searchGet(cacheKey); ok {
		w.Header().Set("X-Cache", "HIT")
		writeJSON(w, http.StatusOK, searchResponse{Tracks: entry.tracks})
		return
	}

	payload, err := s.up.Search(r.Context(), q)
	if err != nil {
		var rl *upstream.ErrRateLimited
		if errors.As(err, &rl) {
			w.Header().Set("Retry-After", strconv.Itoa(rl.RetryAfter))
			writeJSON(w, http.StatusTooManyRequests,
				searchError{Tracks: []searchTrack{}, Error: "upstream rate limited"})
			return
		}
		writeJSON(w, http.StatusBadGateway,
			searchError{Tracks: []searchTrack{}, Error: "catalogue unreachable"})
		return
	}

	rows := s.buildTracks(r.Context(), payload.Tracks)
	s.searchPut(cacheKey, rows)
	w.Header().Set("X-Cache", "MISS")
	writeJSON(w, http.StatusOK, searchResponse{Tracks: rows})
}

// buildTracks membuang track yang tidak playable, memotong ke 15, dan mengisi
// judul album untuk maksimal 8 release (paralel 4).
func (s *Server) buildTracks(ctx context.Context, raw []upstream.Track) []searchTrack {
	kept := make([]upstream.Track, 0, maxSearchTracks)
	for _, t := range raw {
		if !t.Playable || strings.TrimSpace(t.ID) == "" {
			continue
		}
		kept = append(kept, t)
		if len(kept) >= maxSearchTracks {
			break
		}
	}

	ids := make([]string, 0, maxReleaseTitles)
	seen := make(map[string]struct{}, maxReleaseTitles)
	for _, t := range kept {
		if t.ReleaseID == "" {
			continue
		}
		if _, ok := seen[t.ReleaseID]; ok {
			continue
		}
		seen[t.ReleaseID] = struct{}{}
		ids = append(ids, t.ReleaseID)
		if len(ids) >= maxReleaseTitles {
			break
		}
	}
	albums := s.releaseTitles(ctx, ids)

	out := make([]searchTrack, 0, len(kept))
	for _, t := range kept {
		// Container yang sudah diketahui dari probe sebelumnya gratis; selain itu
		// katalog hampir selalu menyimpan FLAC dan probing di sini berarti satu
		// range request per hasil (§8.2).
		container := "flac"
		if p, ok := s.cache.Known(t.ID); ok && p.Container != "" {
			container = p.Container
		}
		quality := "LOSSLESS"
		if container == "mp4" {
			quality = "HIGH"
		}
		out = append(out, searchTrack{
			ID:           t.ID,
			Title:        t.Title,
			Artist:       artistNames(t.ArtistNames),
			Album:        albums[t.ReleaseID],
			Duration:     secondsOf(t.DurationMS),
			ArtworkURL:   t.Artwork,
			Format:       container,
			AudioQuality: quality,
			ISRC:         t.ISRC,
		})
	}
	return out
}

// releaseTitles mengambil judul album dengan paralelisme terbatas (§8.2).
func (s *Server) releaseTitles(ctx context.Context, ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out
	}
	workers := releaseWorkers
	if workers > len(ids) {
		workers = len(ids)
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	queue := make(chan string)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for id := range queue {
				title, err := s.up.ReleaseTitle(ctx, id)
				if err != nil {
					continue
				}
				mu.Lock()
				out[id] = title
				mu.Unlock()
			}
		}()
	}
	for _, id := range ids {
		queue <- id
	}
	close(queue)
	wg.Wait()
	return out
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

// searchPut menyimpan hasil pencarian (case-insensitive, §8.2) dan memperbarui
// indeks trackID → format yang dipakai hintFor (§5.5).
func (s *Server) searchPut(key string, tracks []searchTrack) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if _, exists := s.searches[key]; !exists && len(s.searches) >= searchMaxEntries {
		s.evictSearchLocked()
	}
	if old, exists := s.searches[key]; exists {
		s.dropFormatsLocked(old.tracks)
	}
	s.searches[key] = searchEntry{at: s.now(), tracks: tracks, gen: store.TracksVersion()}
	for _, row := range tracks {
		if row.ID == "" {
			continue
		}
		s.trackFormatRef[row.ID]++
		if row.Format != "" {
			s.trackFormats[row.ID] = row.Format
		}
	}
}

// dropFormatsLocked melepas satu hasil pencarian dari indeks format. Refcount
// mencegah entri terhapus saat track yang sama masih muncul di query lain.
func (s *Server) dropFormatsLocked(tracks []searchTrack) {
	for _, row := range tracks {
		if row.ID == "" {
			continue
		}
		n := s.trackFormatRef[row.ID] - 1
		if n <= 0 {
			delete(s.trackFormatRef, row.ID)
			delete(s.trackFormats, row.ID)
			continue
		}
		s.trackFormatRef[row.ID] = n
	}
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
	if e, ok := s.searches[oldestKey]; ok {
		s.dropFormatsLocked(e.tracks)
	}
	delete(s.searches, oldestKey)
}

// hintFor menebak codec dari indeks pencarian O(1). Dipakai /stream ketika probe
// belum siap: pemutar butuh URL, bukan metadata yang sempurna (§8.3).
func (s *Server) hintFor(id string) (codec, container, mime string) {
	s.searchMu.Lock()
	format := s.trackFormats[id]
	s.searchMu.Unlock()
	if format == "mp4" {
		return "aac", "mp4", "audio/mp4"
	}
	return "flac", "flac", "audio/flac"
}

// artistNames menggabungkan daftar artis atau memberi label netral.
func artistNames(names []string) string {
	cleaned := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			cleaned = append(cleaned, n)
		}
	}
	if len(cleaned) == 0 {
		return "Unknown Artist"
	}
	return strings.Join(cleaned, ", ")
}

// secondsOf mengubah durasi milidetik katalog menjadi detik (§8.2).
func secondsOf(ms float64) int64 {
	if ms <= 0 {
		return 0
	}
	return int64(math.Round(ms / 1000))
}
