package console

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/store"
)

// ---- Fase 4: API storage (/api/v1/storage) + job indeks asinkron ----------

const (
	// indexJobRetention adalah lama job yang sudah selesai disimpan di memori
	// supaya frontend masih bisa membaca ringkasan akhir setelah selesai.
	indexJobRetention = 30 * time.Minute
	// indexJobItemTimeout membatasi unduh+baca tag satu objek di worker.
	indexJobItemTimeout = 5 * time.Minute
	// apiMaxIndexJobKeys adalah batas maksimum objek dalam satu job indeks.
	apiMaxIndexJobKeys = 500
)

type apiStorageCrumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type apiStorageFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type apiStorageObject struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Size        string `json:"size"`
	SizeBytes   int64  `json:"size_bytes"`
	Modified    string `json:"modified"`
	DownloadURL string `json:"download_url"`
	TrackID     string `json:"track_id"`
}

type apiStorageResponse struct {
	Available  bool               `json:"available"`
	Reason     string             `json:"reason,omitempty"`
	Bucket     string             `json:"bucket"`
	Prefix     string             `json:"prefix"`
	Status     string             `json:"status"`
	Next       string             `json:"next"`
	Truncated  bool               `json:"truncated"`
	CountSudah int                `json:"count_sudah"`
	CountBelum int                `json:"count_belum"`
	Segments   []apiStorageCrumb  `json:"segments"`
	Folders    []apiStorageFolder `json:"folders"`
	Objects    []apiStorageObject `json:"objects"`
}

// handleAPIStorageList mendaftar isi bucket (folder semu, objek, status katalog).
func (s *server) handleAPIStorageList(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "belum" && status != "sudah" {
		status = ""
	}

	vm, err := s.storagePage(r.Context(), q.Get("prefix"), q.Get("after"), status)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{Error: "storage list failed", Detail: err.Error()})
		return
	}

	segments := make([]apiStorageCrumb, 0, len(vm.Segments))
	for _, seg := range vm.Segments {
		segments = append(segments, apiStorageCrumb{Name: seg.Name, Path: seg.Path})
	}
	folders := make([]apiStorageFolder, 0, len(vm.Folders))
	for _, f := range vm.Folders {
		folders = append(folders, apiStorageFolder{Name: f.Name, Path: f.Path})
	}
	objects := make([]apiStorageObject, 0, len(vm.Objects))
	for _, o := range vm.Objects {
		objects = append(objects, apiStorageObject{
			Key:         o.Key,
			Name:        o.Name,
			Size:        o.Size,
			SizeBytes:   o.SizeBytes,
			Modified:    o.Modified,
			DownloadURL: o.DownloadURL,
			TrackID:     o.TrackID,
		})
	}

	writeJSON(w, http.StatusOK, apiStorageResponse{
		Available:  vm.Available,
		Reason:     vm.Reason,
		Bucket:     vm.Bucket,
		Prefix:     vm.Prefix,
		Status:     vm.Status,
		Next:       vm.Next,
		Truncated:  vm.Truncated,
		CountSudah: vm.CountSudah,
		CountBelum: vm.CountBelum,
		Segments:   segments,
		Folders:    folders,
		Objects:    objects,
	})
}

// ---- job indeks asinkron --------------------------------------------------

// apiIndexJobItem adalah status satu berkas dalam job indeks.
type apiIndexJobItem struct {
	Key     string `json:"key"`
	Status  string `json:"status"` // queued | running | ok | failed
	Outcome string `json:"outcome,omitempty"`
	TrackID string `json:"track_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

// apiIndexJob adalah snapshot status satu job indeks yang aman diserialisasi.
type apiIndexJob struct {
	ID         string            `json:"id"`
	Status     string            `json:"status"` // running | done | partial | failed
	Total      int               `json:"total"`
	Done       int               `json:"done"`
	OK         int               `json:"ok"`
	Failed     int               `json:"failed"`
	CreatedAt  int64             `json:"created_at"`
	FinishedAt int64             `json:"finished_at,omitempty"`
	Items      []apiIndexJobItem `json:"items"`
}

type indexJobRecord struct {
	id           string
	sessionToken string
	userID       int64
	prefix       string
	status       string
	done         int
	ok           int
	failed       int
	createdAt    time.Time
	finishedAt   time.Time
	items        []apiIndexJobItem
}

func (j *indexJobRecord) active() bool {
	return j.status == "queued" || j.status == "running"
}

func (j *indexJobRecord) snapshot() apiIndexJob {
	items := make([]apiIndexJobItem, len(j.items))
	copy(items, j.items)
	var fin int64
	if !j.finishedAt.IsZero() {
		fin = j.finishedAt.Unix()
	}
	return apiIndexJob{
		ID:         j.id,
		Status:     j.status,
		Total:      len(items),
		Done:       j.done,
		OK:         j.ok,
		Failed:     j.failed,
		CreatedAt:  j.createdAt.Unix(),
		FinishedAt: fin,
		Items:      items,
	}
}

// indexJobManager menyimpan job indeks di memori dengan retensi terbatas dan
// batas maksimal 1 job aktif per sesi.
type indexJobManager struct {
	mu        sync.Mutex
	jobs      map[string]*indexJobRecord
	retention time.Duration
	now       func() time.Time
}

func newIndexJobManager(now func() time.Time) *indexJobManager {
	if now == nil {
		now = time.Now
	}
	return &indexJobManager{
		jobs:      make(map[string]*indexJobRecord),
		retention: indexJobRetention,
		now:       now,
	}
}

// sweepLocked membuang job yang sudah selesai lebih lama dari retention.
// Pemanggil wajib memegang m.mu.
func (m *indexJobManager) sweepLocked(now time.Time) {
	for id, j := range m.jobs {
		if !j.finishedAt.IsZero() && now.Sub(j.finishedAt) >= m.retention {
			delete(m.jobs, id)
		}
	}
}

// create membuat job baru bila sesi belum punya job aktif. Mengembalikan
// existingID non-kosong bila sesi sudah punya job yang sedang berjalan.
func (m *indexJobManager) create(sessionToken string, userID int64, prefix string, keys []string) (rec *indexJobRecord, snap apiIndexJob, existingID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	m.sweepLocked(now)

	for _, j := range m.jobs {
		if j.sessionToken == sessionToken && j.active() {
			return nil, apiIndexJob{}, j.id
		}
	}

	items := make([]apiIndexJobItem, len(keys))
	for i, k := range keys {
		items[i] = apiIndexJobItem{Key: k, Status: "queued"}
	}
	rec = &indexJobRecord{
		id:           newIndexJobID(),
		sessionToken: sessionToken,
		userID:       userID,
		prefix:       prefix,
		status:       "running",
		createdAt:    now,
		items:        items,
	}
	m.jobs[rec.id] = rec
	return rec, rec.snapshot(), ""
}

// get mengambil snapshot job berdasarkan id (false bila tidak ada / kedaluwarsa).
func (m *indexJobManager) get(id string) (apiIndexJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sweepLocked(m.now())
	j, ok := m.jobs[id]
	if !ok {
		return apiIndexJob{}, false
	}
	return j.snapshot(), true
}

func (m *indexJobManager) markRunning(rec *indexJobRecord, idx int) {
	m.mu.Lock()
	rec.items[idx].Status = "running"
	m.mu.Unlock()
}

func (m *indexJobManager) markItemDone(rec *indexJobRecord, idx int, outcome, trackID string, err error) {
	m.mu.Lock()
	if err != nil {
		rec.items[idx].Status = "failed"
		rec.items[idx].Error = err.Error()
		rec.failed++
	} else {
		rec.items[idx].Status = "ok"
		rec.items[idx].Outcome = outcome
		rec.items[idx].TrackID = trackID
		rec.ok++
	}
	rec.done++
	m.mu.Unlock()
}

func (m *indexJobManager) finish(rec *indexJobRecord) (okCount, failCount int) {
	m.mu.Lock()
	switch {
	case rec.failed == 0:
		rec.status = "done"
	case rec.ok > 0:
		rec.status = "partial"
	default:
		rec.status = "failed"
	}
	rec.finishedAt = m.now()
	okCount, failCount = rec.ok, rec.failed
	m.mu.Unlock()
	return okCount, failCount
}

func newIndexJobID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// handleAPIStorageIndexStart memulai job indeks asinkron dan langsung menjawab
// 202 Accepted dengan {job_id, job}. Worker menjalankan library.IndexObject
// berurutan di latar belakang agar request HTTP tidak pernah menggantung.
func (s *server) handleAPIStorageIndexStart(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusConflict, apiError{
			Error:  "storage unavailable",
			Detail: "Penjelajah hanya tersedia pada LIBRARY_MODE=local dengan R2 terkonfigurasi.",
		})
		return
	}

	var body struct {
		Keys   []string `json:"keys"`
		Mode   string   `json:"mode"`
		Prefix string   `json:"prefix"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	keys := body.Keys
	if strings.TrimSpace(body.Mode) == "belum" {
		collected, err := s.collectUnindexedKeys(r.Context(), body.Prefix, apiMaxIndexJobKeys)
		if err != nil {
			slogError(r, err)
			writeJSON(w, http.StatusBadGateway, apiError{Error: "storage list failed", Detail: err.Error()})
			return
		}
		keys = collected
	}

	unique := dedupeObjectKeys(keys)
	if len(unique) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "no keys provided",
			Detail: "Tidak ada objek yang dipilih atau belum terindeks.",
		})
		return
	}
	if len(unique) > apiMaxIndexJobKeys {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "too many keys",
			Detail: fmt.Sprintf("Maksimal %d objek dalam satu job indeks.", apiMaxIndexJobKeys),
		})
		return
	}

	rec, snap, existingID := s.jobs.create(sess.Token, u.ID, strings.TrimSpace(body.Prefix), unique)
	if existingID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "job already running",
			"job_id": existingID,
			"detail": "Masih ada proses indeks yang sedang berjalan untuk sesi ini.",
		})
		return
	}

	go s.runIndexJob(rec)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": rec.id,
		"job":    snap,
	})
}

// handleAPIStorageJobGet melaporkan status progres per berkas satu job indeks.
func (s *server) handleAPIStorageJobGet(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "job not found"})
		return
	}
	snap, ok := s.jobs.get(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, apiError{Error: "job not found"})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// runIndexJob menjalankan library.IndexObject berurutan untuk setiap objek
// dalam job. Kegagalan satu berkas dicatat per item tanpa menghentikan sisanya.
func (s *server) runIndexJob(rec *indexJobRecord) {
	total := len(rec.items)
	for i := 0; i < total; i++ {
		key := rec.items[i].Key
		s.jobs.markRunning(rec, i)

		ctx, cancel := context.WithTimeout(context.Background(), indexJobItemTimeout)
		_, outcome, err := library.IndexObject(ctx, s.db, s.blob, key)
		cancel()

		if err != nil {
			s.jobs.markItemDone(rec, i, "", "", err)
			continue
		}
		var trackID string
		if byPath, perr := store.TracksByPath(s.db, []string{key}); perr == nil {
			trackID = byPath[key]
		}
		s.jobs.markItemDone(rec, i, outcome.String(), trackID, nil)
	}

	okCount, failCount := s.jobs.finish(rec)
	uid := rec.userID
	if total > 1 {
		store.LogEventUser(s.db, "object_index_bulk", &uid, nil, nil,
			fmt.Sprintf("%d objek · %s", okCount, prefixOrRoot(rec.prefix)))
	} else if okCount == 1 {
		store.LogEventUser(s.db, "object_index", &uid, nil, nil, rec.items[0].Key)
	}
	if failCount > 0 {
		slog.Warn("console: api indeks job selesai dengan kegagalan",
			"job_id", rec.id, "ok", okCount, "failed", failCount)
	}
}

// collectUnindexedKeys mengumpulkan hingga max objek yang belum terindeks
// di bawah prefix, menelusuri halaman bucket bila perlu.
func (s *server) collectUnindexedKeys(ctx context.Context, prefix string, max int) ([]string, error) {
	var out []string
	token := ""
	for len(out) < max {
		vm, err := s.storagePage(ctx, prefix, token, "")
		if err != nil {
			return nil, err
		}
		for _, o := range vm.Objects {
			if o.TrackID == "" {
				out = append(out, o.Key)
				if len(out) >= max {
					break
				}
			}
		}
		if vm.Next == "" || vm.Next == token {
			break
		}
		token = vm.Next
	}
	return out, nil
}

// dedupeObjectKeys menormalisasi dan membuang duplikat/key kosong.
func dedupeObjectKeys(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	unique := make([]string, 0, len(keys))
	for _, k := range keys {
		k = strings.TrimPrefix(strings.TrimSpace(k), "/")
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		unique = append(unique, k)
	}
	return unique
}
