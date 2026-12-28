package console

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/storage"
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
	// apiMaxDeleteKeys adalah batas maksimum objek dalam satu permintaan hapus.
	apiMaxDeleteKeys = 200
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
	Title       string `json:"title,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	MetaSource  string `json:"meta_source,omitempty"` // "tag" | "inferred"
	CoverHash   string `json:"cover_hash,omitempty"`
	Codec       string `json:"codec,omitempty"`
	SampleRate  int    `json:"sample_rate,omitempty"`
	BitDepth    int    `json:"bit_depth,omitempty"`
	Duration    int64  `json:"duration,omitempty"`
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
	R2Storage  *apiR2StorageUsage `json:"r2_storage,omitempty"`
}

// handleAPIStorageList mendaftar isi bucket (folder semu, objek, status katalog).
func (s *server) handleAPIStorageList(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "belum" && status != "sudah" {
		status = ""
	}

	vm, err := s.storagePageSearch(r.Context(), q.Get("prefix"), q.Get("after"), status, q.Get("q"))
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{Error: "storage list failed", Detail: err.Error()})
		return
	}
	if !vm.Available && vm.Reason != "" {
		if s.blob == nil || !s.cfg.R2Configured() {
			vm.Reason = trReq(
				r,
				"Storage explorer is only available when R2 is configured. In disk mode, files are read directly from this machine without object keys.",
				"Penjelajah hanya tersedia saat R2 terkonfigurasi. Pada mode disk, berkas dibaca dari mesin ini dan tidak punya kunci objek.",
			)
		} else if _, ok := s.blob.(storage.Browser); !ok {
			vm.Reason = trReq(
				r,
				"The active storage backend does not support browsing (not R2).",
				"Storage yang aktif tidak mendukung penelusuran (bukan R2).",
			)
		}
	}
	var r2Usage *apiR2StorageUsage
	if u, err := s.r2StorageUsage(); err != nil {
		slogError(r, err)
	} else {
		r2Usage = &u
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
			Title:       o.Title,
			Artist:      o.Artist,
			Album:       o.Album,
			MetaSource:  o.MetaSource,
			CoverHash:   o.CoverHash,
			Codec:       o.Codec,
			SampleRate:  o.SampleRate,
			BitDepth:    o.BitDepth,
			Duration:    o.Duration,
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
		R2Storage:  r2Usage,
	})
}

type apiStorageDeleteFailure struct {
	Key   string `json:"key"`
	Error string `json:"error"`
}

// handleAPIStorageDelete menghapus satu atau banyak objek dari bucket R2
// (secara default) serta menghapus entri katalog SQLite dan memangkas sampul
// yatim. Bila delete_file=false, hanya entri katalog SQLite yang dihapus.
func (s *server) handleAPIStorageDelete(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "storage unavailable",
			Detail: trReq(r, "Object deletion is only available when R2 is configured.", "Penghapusan objek hanya tersedia saat R2 terkonfigurasi."),
		})
		return
	}

	var body struct {
		Keys       []string `json:"keys"`
		DeleteFile *bool    `json:"delete_file"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	deleteFile := true
	if body.DeleteFile != nil {
		deleteFile = *body.DeleteFile
	}

	var deleter storage.Deleter
	if deleteFile {
		d, ok := s.blob.(storage.Deleter)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, apiError{
				Error:  "storage delete unsupported",
				Detail: trReq(r, "The active storage backend does not support object deletion.", "Storage yang aktif tidak mendukung penghapusan objek."),
			})
			return
		}
		deleter = d
	}

	keys := dedupeObjectKeys(body.Keys)
	if len(keys) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "keys required",
			Field:  "keys",
			Detail: trReq(r, "Select at least one file to delete.", "Pilih minimal satu berkas untuk dihapus."),
		})
		return
	}
	if len(keys) > apiMaxDeleteKeys {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "too many keys",
			Field: "keys",
			Detail: trReq(
				r,
				fmt.Sprintf("At most %d files per delete request.", apiMaxDeleteKeys),
				fmt.Sprintf("Maksimal %d berkas dalam satu permintaan hapus.", apiMaxDeleteKeys),
			),
		})
		return
	}
	for _, k := range keys {
		if strings.Contains(k, "..") {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid key",
				Field:  "keys",
				Detail: trReq(r, "Object keys must not contain '..'.", "Key objek tidak boleh memuat '..'."),
			})
			return
		}
	}

	deleted := make([]string, 0, len(keys))
	failed := make([]apiStorageDeleteFailure, 0)
	for _, key := range keys {
		if deleteFile {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			err := deleter.Delete(ctx, key)
			cancel()
			if err != nil {
				slog.Warn("console: hapus objek R2 gagal", "key", key, "err", err.Error())
				failed = append(failed, apiStorageDeleteFailure{Key: key, Error: err.Error()})
				continue
			}
		}
		if err := store.DeleteTrackByPath(s.db, key); err != nil {
			slog.Warn("console: hapus track katalog gagal", "key", key, "err", err.Error())
			failed = append(failed, apiStorageDeleteFailure{Key: key, Error: err.Error()})
			continue
		}
		deleted = append(deleted, key)
	}

	var prunedCovers int64
	if len(deleted) > 0 {
		if n, err := store.PruneOrphanCovers(s.db); err == nil {
			prunedCovers = n
		}
		uid := sess.Identity.UserID
		if len(deleted) == 1 {
			store.LogEventUser(s.db, "object_delete", &uid, nil, nil, deleted[0])
		} else {
			store.LogEventUser(s.db, "object_delete_bulk", &uid, nil, nil, fmt.Sprintf("%d objek dihapus", len(deleted)))
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       deleted,
		"failed":        failed,
		"deleted_count": len(deleted),
		"failed_count":  len(failed),
		"pruned_covers": prunedCovers,
	})
}

// ---- job indeks asinkron --------------------------------------------------

// apiIndexJobItem adalah status satu berkas dalam job indeks atau auto-sync folder.
type apiIndexJobItem struct {
	Key        string `json:"key"`
	TargetKey  string `json:"target_key,omitempty"`
	Status     string `json:"status"` // queued | running | ok | failed | canceled
	Percent    int    `json:"percent"`
	BytesDone  int64  `json:"bytes_done,omitempty"`
	BytesTotal int64  `json:"bytes_total,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	TrackID    string `json:"track_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// apiIndexJob adalah snapshot status satu job storage (indeks / auto-sync) yang aman diserialisasi.
type apiIndexJob struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind,omitempty"` // index | organize
	Status     string            `json:"status"`         // running | done | partial | failed | canceled
	Percent    int               `json:"percent"`
	Total      int               `json:"total"`
	Done       int               `json:"done"`
	OK         int               `json:"ok"`
	Failed     int               `json:"failed"`
	Canceled   int               `json:"canceled,omitempty"`
	CreatedAt  int64             `json:"created_at"`
	FinishedAt int64             `json:"finished_at,omitempty"`
	Items      []apiIndexJobItem `json:"items"`
}

type indexJobRecord struct {
	id            string
	kind          string
	sessionToken  string
	userID        int64
	prefix        string
	status        string
	done          int
	ok            int
	failed        int
	canceledCount int
	canceled      bool
	ctx           context.Context
	cancel        context.CancelFunc
	createdAt     time.Time
	finishedAt    time.Time
	items         []apiIndexJobItem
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

	percent := 0
	if n := len(items); n > 0 {
		if j.status == "done" || j.status == "partial" || j.status == "failed" {
			percent = 100
		} else {
			var progress float64
			for _, it := range items {
				switch it.Status {
				case "ok", "failed":
					progress += 1
				case "running":
					if it.BytesTotal > 0 && it.BytesDone > 0 {
						frac := float64(it.BytesDone) / float64(it.BytesTotal)
						if frac > 0.99 {
							frac = 0.99
						}
						progress += frac
					}
				}
			}
			percent = int(math.Round(progress / float64(n) * 100))
			if percent < 0 {
				percent = 0
			}
			if percent > 100 {
				percent = 100
			}
		}
	}

	kind := j.kind
	if kind == "" {
		kind = "index"
	}
	return apiIndexJob{
		ID:         j.id,
		Kind:       kind,
		Status:     j.status,
		Percent:    percent,
		Total:      len(items),
		Done:       j.done,
		OK:         j.ok,
		Failed:     j.failed,
		Canceled:   j.canceledCount,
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
	ctx, cancel := context.WithCancel(context.Background())
	rec = &indexJobRecord{
		id:           newIndexJobID(),
		kind:         "index",
		sessionToken: sessionToken,
		userID:       userID,
		prefix:       prefix,
		status:       "running",
		ctx:          ctx,
		cancel:       cancel,
		createdAt:    now,
		items:        items,
	}
	m.jobs[rec.id] = rec
	return rec, rec.snapshot(), ""
}

// createOrganize membuat job auto-sync folder dengan mutual exclusion yang sama
// terhadap job indeks aktif pada sesi ini.
func (m *indexJobManager) createOrganize(sessionToken string, userID int64, prefix string, moves []library.OrganizeMove) (rec *indexJobRecord, snap apiIndexJob, existingID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	m.sweepLocked(now)

	for _, j := range m.jobs {
		if j.sessionToken == sessionToken && j.active() {
			return nil, apiIndexJob{}, j.id
		}
	}

	items := make([]apiIndexJobItem, len(moves))
	for i, mv := range moves {
		items[i] = apiIndexJobItem{
			Key:       mv.From,
			TargetKey: mv.To,
			TrackID:   mv.TrackID,
			Status:    "queued",
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	rec = &indexJobRecord{
		id:           newIndexJobID(),
		kind:         "organize",
		sessionToken: sessionToken,
		userID:       userID,
		prefix:       prefix,
		status:       "running",
		ctx:          ctx,
		cancel:       cancel,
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

// getForUser mengambil snapshot job hanya bila dimiliki oleh userID.
func (m *indexJobManager) getForUser(id string, userID int64) (apiIndexJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sweepLocked(m.now())
	j, ok := m.jobs[id]
	if !ok || j.userID != userID {
		return apiIndexJob{}, false
	}
	return j.snapshot(), true
}

// cancelJobForUser membatalkan job hanya bila dimiliki oleh userID.
func (m *indexJobManager) cancelJobForUser(id string, userID int64) (apiIndexJob, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	owned := ok && j.userID == userID
	m.mu.Unlock()
	if !owned {
		return apiIndexJob{}, false
	}
	return m.cancelJob(id)
}

// cancelAllForUser membatalkan seluruh job indeks milik userID yang sedang berjalan.
func (m *indexJobManager) cancelAllForUser(userID int64) {
	m.mu.Lock()
	var ids []string
	for id, j := range m.jobs {
		if j.userID == userID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.cancelJob(id)
	}
}

// currentForSession mengembalikan job yang sedang berjalan untuk sesi ini,
// atau job terakhir yang baru selesai dalam jendela retensi.
func (m *indexJobManager) currentForSession(sessionToken string) (apiIndexJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sweepLocked(m.now())
	var latest *indexJobRecord
	for _, j := range m.jobs {
		if j.sessionToken != sessionToken {
			continue
		}
		if j.active() {
			return j.snapshot(), true
		}
		if latest == nil || j.createdAt.After(latest.createdAt) {
			latest = j
		}
	}
	if latest == nil {
		return apiIndexJob{}, false
	}
	return latest.snapshot(), true
}

func (m *indexJobManager) markRunning(rec *indexJobRecord, idx int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.canceled {
		return false
	}
	rec.items[idx].Status = "running"
	rec.items[idx].Percent = 0
	return true
}

func (m *indexJobManager) updateItemProgress(rec *indexJobRecord, idx int, done, total int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.canceled || rec.items[idx].Status != "running" {
		return
	}
	rec.items[idx].BytesDone = done
	rec.items[idx].BytesTotal = total
	if total > 0 {
		p := int(math.Round(float64(done) / float64(total) * 100))
		if p < 0 {
			p = 0
		}
		if p > 99 {
			p = 99
		}
		rec.items[idx].Percent = p
	}
}

func (m *indexJobManager) markItemDone(rec *indexJobRecord, idx int, outcome, trackID string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if rec.canceled || errors.Is(err, context.Canceled) {
			if rec.items[idx].Status != "canceled" {
				rec.items[idx].Status = "canceled"
				rec.canceledCount++
			}
			return
		}
		rec.items[idx].Status = "failed"
		rec.items[idx].Percent = 100
		rec.items[idx].Error = err.Error()
		rec.failed++
		rec.done++
		return
	}
	rec.items[idx].Status = "ok"
	rec.items[idx].Percent = 100
	rec.items[idx].Outcome = outcome
	rec.items[idx].TrackID = trackID
	rec.ok++
	rec.done++
}

func (m *indexJobManager) cancelJob(id string) (apiIndexJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sweepLocked(m.now())
	j, ok := m.jobs[id]
	if !ok {
		return apiIndexJob{}, false
	}
	if j.active() {
		j.canceled = true
		if j.cancel != nil {
			j.cancel()
		}
		for i := range j.items {
			if j.items[i].Status == "queued" || j.items[i].Status == "running" {
				j.items[i].Status = "canceled"
				j.canceledCount++
			}
		}
		j.status = "canceled"
		j.finishedAt = m.now()
	}
	return j.snapshot(), true
}

func (m *indexJobManager) finish(rec *indexJobRecord) (okCount, failCount int, wasCanceled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.canceled {
		for i := range rec.items {
			if rec.items[i].Status == "queued" || rec.items[i].Status == "running" {
				rec.items[i].Status = "canceled"
				rec.canceledCount++
			}
		}
		rec.status = "canceled"
		if rec.finishedAt.IsZero() {
			rec.finishedAt = m.now()
		}
		return rec.ok, rec.failed, true
	}
	switch {
	case rec.failed == 0:
		rec.status = "done"
	case rec.ok > 0:
		rec.status = "partial"
	default:
		rec.status = "failed"
	}
	rec.finishedAt = m.now()
	return rec.ok, rec.failed, false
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
			Detail: trReq(r, "Storage explorer is only available when R2 is configured.", "Penjelajah hanya tersedia saat R2 terkonfigurasi."),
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
			Detail: trReq(r, "No objects selected or remaining unindexed.", "Tidak ada objek yang dipilih atau belum terindeks."),
		})
		return
	}
	if len(unique) > apiMaxIndexJobKeys {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "too many keys",
			Detail: trReq(
				r,
				fmt.Sprintf("At most %d objects per indexing job.", apiMaxIndexJobKeys),
				fmt.Sprintf("Maksimal %d objek dalam satu job indeks.", apiMaxIndexJobKeys),
			),
		})
		return
	}

	rec, snap, existingID := s.jobs.create(sess.Token, u.ID, strings.TrimSpace(body.Prefix), unique)
	if existingID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "job already running",
			"job_id": existingID,
			"detail": trReq(r, "An indexing job is already running for this session.", "Masih ada proses indeks yang sedang berjalan untuk sesi ini."),
		})
		return
	}

	go s.runIndexJob(rec)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": rec.id,
		"job":    snap,
	})
}

// handleAPIStorageJobsCurrent mengembalikan job indeks aktif (atau terbaru
// dalam masa retensi) milik sesi ini agar frontend tetap sinkron setelah
// pindah halaman maupun reload.
func (s *server) handleAPIStorageJobsCurrent(w http.ResponseWriter, _ *http.Request, sess auth.Session, _ *store.User) {
	snap, ok := s.jobs.currentForSession(sess.Token)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"job": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": snap})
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

// handleAPIStorageJobCancel membatalkan job indeks yang sedang berjalan.
// Berkas yang sudah selesai sebelumnya tetap tersimpan di katalog.
func (s *server) handleAPIStorageJobCancel(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "job not found"})
		return
	}
	snap, ok := s.jobs.cancelJob(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, apiError{Error: "job not found"})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// runIndexJob menjalankan library.IndexObjectProgress berurutan untuk setiap
// objek dalam job. Kegagalan satu berkas dicatat per item tanpa menghentikan
// sisanya; pembatalan menghentikan unduhan aktif dan sisa antrean segera.
func (s *server) runIndexJob(rec *indexJobRecord) {
	defer rec.cancel()
	total := len(rec.items)
	for i := 0; i < total; i++ {
		if rec.ctx.Err() != nil {
			break
		}
		key := rec.items[i].Key
		if !s.jobs.markRunning(rec, i) {
			break
		}

		ctx, cancel := context.WithTimeout(rec.ctx, indexJobItemTimeout)
		_, outcome, err := library.IndexObjectProgress(ctx, s.db, s.blob, key, func(done, total int64) {
			s.jobs.updateItemProgress(rec, i, done, total)
		})
		cancel()

		if err != nil {
			s.jobs.markItemDone(rec, i, "", "", err)
			if rec.ctx.Err() != nil {
				break
			}
			continue
		}
		var trackID string
		if byPath, perr := store.TracksByPath(s.db, []string{key}); perr == nil {
			trackID = byPath[key]
		}
		s.jobs.markItemDone(rec, i, outcome.String(), trackID, nil)
	}

	okCount, failCount, wasCanceled := s.jobs.finish(rec)
	uid := rec.userID
	if okCount > 0 {
		if total > 1 {
			detail := fmt.Sprintf("%d objek · %s", okCount, prefixOrRoot(rec.prefix))
			if wasCanceled {
				detail += " (dibatalkan)"
			}
			store.LogEventUser(s.db, "object_index_bulk", &uid, nil, nil, detail)
		} else {
			store.LogEventUser(s.db, "object_index", &uid, nil, nil, rec.items[0].Key)
		}
	}
	if failCount > 0 {
		slog.Warn("console: api indeks job selesai dengan kegagalan",
			"job_id", rec.id, "ok", okCount, "failed", failCount)
	}
}

type apiOrganizeItem struct {
	TrackID string `json:"track_id"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Album   string `json:"album"`
	From    string `json:"from"`
	To      string `json:"to"`
}

// handleAPIStorageOrganizePreview memindai track terindeks yang belum masuk ke
// struktur folder <Artis>/<Album>/<nama> tanpa mengubah R2/DB.
func (s *server) handleAPIStorageOrganizePreview(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "storage unavailable",
			Detail: trReq(r, "Folder auto-sync is only available when R2 is configured.", "Auto-sync folder hanya tersedia saat R2 terkonfigurasi."),
		})
		return
	}
	if _, ok := s.blob.(storage.Copier); !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "storage copy unsupported",
			Detail: trReq(r, "The active storage backend does not support server-side object moves.", "Storage aktif tidak mendukung pemindahan objek sisi server."),
		})
		return
	}
	prefix := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("prefix")), "/")
	if strings.Contains(prefix, "..") {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid prefix"})
		return
	}
	moves, total, alreadyOK, err := library.OrganizePlan(s.db, prefix)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "organize plan failed", Detail: err.Error()})
		return
	}

	pending := make([]apiOrganizeItem, 0, len(moves))
	for _, m := range moves {
		pending = append(pending, apiOrganizeItem{
			TrackID: m.TrackID,
			Title:   m.Title,
			Artist:  m.Artist,
			Album:   m.Album,
			From:    m.From,
			To:      m.To,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total_tracks":      total,
		"already_organized": alreadyOK,
		"pending_count":     len(pending),
		"pending":           pending,
	})
}

// handleAPIStorageOrganizeStart memulai job asinkron auto-sync folder R2.
func (s *server) handleAPIStorageOrganizeStart(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "storage unavailable",
			Detail: trReq(r, "Folder auto-sync is only available when R2 is configured.", "Auto-sync folder hanya tersedia saat R2 terkonfigurasi."),
		})
		return
	}
	if _, ok := s.blob.(storage.Copier); !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage copy unsupported"})
		return
	}
	if _, ok := s.blob.(storage.Deleter); !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage delete unsupported"})
		return
	}

	var body struct {
		Prefix string `json:"prefix"`
	}
	if r.ContentLength > 0 {
		if err := decodeAPIJSON(w, r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
			return
		}
	}
	prefix := strings.TrimPrefix(strings.TrimSpace(body.Prefix), "/")
	if strings.Contains(prefix, "..") {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid prefix"})
		return
	}

	moves, total, alreadyOK, err := library.OrganizePlan(s.db, prefix)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "organize plan failed", Detail: err.Error()})
		return
	}
	if len(moves) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"job_id":            "",
			"already_organized": true,
			"total_tracks":      total,
			"already_count":     alreadyOK,
			"message":           trReq(r, "All indexed tracks are already organized into Artist / Album folders.", "Semua lagu terindeks sudah rapi di folder Artis / Album."),
		})
		return
	}
	if len(moves) > apiMaxIndexJobKeys {
		moves = moves[:apiMaxIndexJobKeys]
	}

	rec, snap, existingID := s.jobs.createOrganize(sess.Token, sess.Identity.UserID, prefix, moves)
	if existingID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "job already running",
			"detail": trReq(r, "A storage job is already running for this session. Wait for it to finish or cancel it first.", "Masih ada job penyimpanan yang berjalan di sesi ini. Tunggu selesai atau batalkan dulu."),
			"job_id": existingID,
		})
		return
	}

	go s.runOrganizeJob(rec, moves)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": rec.id,
		"job":    snap,
	})
}

func (s *server) runOrganizeJob(rec *indexJobRecord, moves []library.OrganizeMove) {
	for i, mv := range moves {
		if !s.jobs.markRunning(rec, i) {
			break
		}
		itemCtx, cancel := context.WithTimeout(rec.ctx, 60*time.Second)
		err := library.MoveTrackObject(itemCtx, s.db, s.blob, mv)
		cancel()
		if err != nil {
			if errors.Is(err, context.Canceled) || rec.ctx.Err() != nil {
				break
			}
			s.jobs.markItemDone(rec, i, "", mv.TrackID, err)
			continue
		}
		s.jobs.markItemDone(rec, i, "dipindahkan", mv.TrackID, nil)
	}

	okCount, failCount, wasCanceled := s.jobs.finish(rec)
	if okCount > 0 {
		uid := rec.userID
		detail := fmt.Sprintf("%d objek dirapikan ke folder Artis/Album", okCount)
		if wasCanceled {
			detail += " (dibatalkan)"
		}
		store.LogEventUser(s.db, "object_organize", &uid, nil, nil, detail)
	}
	if failCount > 0 {
		slog.Warn("console: auto-sync folder selesai dengan kegagalan",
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

// ---- penjelajah objek R2 (dipakai /api/v1/storage & worker indeks) --------

type storageObjectVM struct {
	Key         string
	Name        string
	Size        string
	SizeBytes   int64
	Modified    string
	DownloadURL string
	TrackID     string
	Title       string
	Artist      string
	Album       string
	MetaSource  string
	CoverHash   string
	Codec       string
	SampleRate  int
	BitDepth    int
	Duration    int64
}

type storageCrumb struct {
	Name string
	Path string
}

type storageFolderVM struct {
	Name string
	Path string
}

type storageVM struct {
	Available  bool
	Reason     string
	Prefix     string
	Segments   []storageCrumb
	Folders    []storageFolderVM
	Objects    []storageObjectVM
	Next       string
	Bucket     string
	Status     string
	CountSudah int
	CountBelum int
	Truncated  bool
}

func (s *server) storagePage(ctx context.Context, prefix, token, status string) (*storageVM, error) {
	return s.storagePageSearch(ctx, prefix, token, status, "")
}

const searchCursorPrefix = "v1:"

func encodeSearchCursor(pageToken string, skip int) string {
	if skip <= 0 {
		return pageToken
	}
	return searchCursorPrefix + strconv.Itoa(skip) + ":" + pageToken
}

func decodeSearchCursor(token string) (pageToken string, skip int) {
	if !strings.HasPrefix(token, searchCursorPrefix) {
		return token, 0
	}
	rest := strings.TrimPrefix(token, searchCursorPrefix)
	idx := strings.IndexByte(rest, ':')
	if idx <= 0 {
		return "", 0
	}
	n, err := strconv.Atoi(rest[:idx])
	if err != nil || n < 0 {
		return "", 0
	}
	return rest[idx+1:], n
}

func (s *server) storagePageSearch(ctx context.Context, prefix, token, status, query string) (*storageVM, error) {
	queryLower := strings.ToLower(strings.TrimSpace(query))
	if queryLower == "" {
		return s.storagePageBrowse(ctx, prefix, token, status)
	}
	vm := &storageVM{Prefix: prefix, Available: false, Status: status}
	if s.blob == nil || !s.cfg.R2Configured() {
		vm.Reason = "Storage explorer is only available when R2 is configured. " +
			"In disk mode, files are read directly from this machine without object keys."
		return vm, nil
	}
	browser, ok := s.blob.(storage.Browser)
	if !ok {
		vm.Reason = "The active storage backend does not support browsing (not R2)."
		return vm, nil
	}

	prefix = strings.TrimPrefix(strings.TrimSpace(prefix), "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	vm.Available = true
	vm.Prefix = prefix
	vm.Bucket = s.cfg.R2Bucket
	parts := strings.Split(strings.Trim(prefix, "/"), "/")
	cur := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		cur += p + "/"
		vm.Segments = append(vm.Segments, storageCrumb{Name: p, Path: cur})
	}

	// Recursive scan capped at 5000 objects / 200 matches per request with resumable cursor.
	const (
		maxScan    = 5000
		maxMatches = 200
	)
	pageToken, skipInPage := decodeSearchCursor(strings.TrimSpace(token))
	scanned := 0
	seenFolders := make(map[string]struct{})
	defer func() {
		sort.Slice(vm.Folders, func(i, j int) bool {
			return strings.ToLower(vm.Folders[i].Name) < strings.ToLower(vm.Folders[j].Name)
		})
	}()
	for {
		page, err := browser.List(ctx, prefix, "", pageToken, 500)
		if err != nil {
			return vm, err
		}
		rawObjs := make([]storage.ObjectInfo, 0, len(page.Objects))
		paths := make([]string, 0, len(page.Objects))
		for _, o := range page.Objects {
			if o.Key == "" {
				continue
			}
			rawObjs = append(rawObjs, o)
			paths = append(paths, o.Key)
		}
		if skipInPage >= len(rawObjs) {
			skipInPage = 0
			if page.Next == "" {
				break
			}
			pageToken = page.Next
			continue
		}
		indexed, err := store.TracksMetaByPath(s.db, paths[skipInPage:])
		if err != nil {
			return vm, err
		}
		for i := skipInPage; i < len(rawObjs); i++ {
			o := rawObjs[i]
			scanned++
			name := strings.TrimPrefix(o.Key, prefix)
			if slash := strings.IndexByte(name, '/'); slash > 0 {
				subName := name[:slash]
				if strings.Contains(strings.ToLower(subName), queryLower) {
					subPath := prefix + subName + "/"
					if _, exists := seenFolders[subPath]; !exists {
						seenFolders[subPath] = struct{}{}
						vm.Folders = append(vm.Folders, storageFolderVM{Name: subName, Path: subPath})
					}
				}
			}
			tr := indexed[o.Key]
			trackID := tr.ID
			title, artist, album := tr.Title, tr.Artist, tr.Album
			searchTitle, searchArtist, searchAlbum := title, artist, album
			metaSource := "tag"
			if trackID == "" {
				title, artist, album = inferMetaFromKey(o.Key)
				searchTitle, searchArtist, searchAlbum = inferMetaFromKey(name)
				if artist != "" || album != "" {
					metaSource = "inferred"
				} else {
					metaSource = ""
				}
			}
			// Match only against relative name and non-prefix metadata so searching the current prefix does not return every child object.
			matched := strings.Contains(strings.ToLower(name), queryLower) ||
				strings.Contains(strings.ToLower(searchTitle), queryLower) ||
				strings.Contains(strings.ToLower(searchArtist), queryLower) ||
				strings.Contains(strings.ToLower(searchAlbum), queryLower)
			if !matched {
				continue
			}
			include := true
			switch status {
			case "belum":
				include = trackID == ""
			case "sudah":
				include = trackID != ""
			}
			if include && len(vm.Objects) >= maxMatches {
				vm.Truncated = true
				vm.Next = encodeSearchCursor(pageToken, i)
				return vm, nil
			}
			if trackID != "" {
				vm.CountSudah++
			} else {
				vm.CountBelum++
			}
			if !include {
				continue
			}
			item := storageObjectVM{
				Key:        o.Key,
				Name:       name,
				Size:       humanBytes(o.Size),
				SizeBytes:  o.Size,
				Modified:   objectTime(o.LastModified),
				TrackID:    trackID,
				Title:      title,
				Artist:     artist,
				Album:      album,
				MetaSource: metaSource,
			}
			if trackID != "" {
				item.CoverHash = tr.CoverHash
				item.Codec = tr.Codec
				item.SampleRate = tr.SampleRate
				item.BitDepth = tr.BitDepth
				item.Duration = tr.DurationSeconds()
			}
			if u, ok, err := s.blob.Presign(ctx, o.Key, 5*time.Minute); err == nil && ok {
				item.DownloadURL = u
			}
			vm.Objects = append(vm.Objects, item)
		}
		skipInPage = 0
		if page.Next == "" || scanned >= maxScan {
			if page.Next != "" {
				vm.Truncated = true
				vm.Next = page.Next
			}
			break
		}
		pageToken = page.Next
	}
	return vm, nil
}

func (s *server) storagePageBrowse(ctx context.Context, prefix, token, status string) (*storageVM, error) {
	vm := &storageVM{Prefix: prefix, Available: false, Status: status}
	if s.blob == nil || !s.cfg.R2Configured() {
		vm.Reason = "Storage explorer is only available when R2 is configured. " +
			"In disk mode, files are read directly from this machine without object keys."
		return vm, nil
	}
	browser, ok := s.blob.(storage.Browser)
	if !ok {
		vm.Reason = "The active storage backend does not support browsing (not R2)."
		return vm, nil
	}

	prefix = strings.TrimPrefix(strings.TrimSpace(prefix), "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	page, err := browser.List(ctx, prefix, "/", token, 200)
	if err != nil {
		return vm, err
	}

	vm.Available = true
	vm.Prefix = prefix
	vm.Bucket = s.cfg.R2Bucket
	vm.Next = page.Next

	parts := strings.Split(strings.Trim(prefix, "/"), "/")
	cur := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		cur += p + "/"
		vm.Segments = append(vm.Segments, storageCrumb{Name: p, Path: cur})
	}
	for _, f := range page.Prefixes {
		name := strings.TrimSuffix(strings.TrimPrefix(f, prefix), "/")
		vm.Folders = append(vm.Folders, storageFolderVM{Name: name, Path: f})
	}

	objects := page.Objects[:0]
	for _, o := range page.Objects {
		if o.Key != "" {
			objects = append(objects, o)
		}
	}
	page.Objects = objects

	paths := make([]string, 0, len(page.Objects))
	for _, o := range page.Objects {
		paths = append(paths, o.Key)
	}
	indexed, err := store.TracksMetaByPath(s.db, paths)
	if err != nil {
		return vm, err
	}

	for _, o := range page.Objects {
		if indexed[o.Key].ID != "" {
			vm.CountSudah++
		} else {
			vm.CountBelum++
		}
	}
	vm.Truncated = page.Next != ""

	for _, o := range page.Objects {
		tr := indexed[o.Key]
		trackID := tr.ID
		switch status {
		case "belum":
			if trackID != "" {
				continue
			}
		case "sudah":
			if trackID == "" {
				continue
			}
		}
		item := storageObjectVM{
			Key:       o.Key,
			Name:      strings.TrimPrefix(o.Key, prefix),
			Size:      humanBytes(o.Size),
			SizeBytes: o.Size,
			Modified:  objectTime(o.LastModified),
			TrackID:   trackID,
		}
		if trackID != "" {
			item.Title = tr.Title
			item.Artist = tr.Artist
			item.Album = tr.Album
			item.MetaSource = "tag"
			item.CoverHash = tr.CoverHash
			item.Codec = tr.Codec
			item.SampleRate = tr.SampleRate
			item.BitDepth = tr.BitDepth
			item.Duration = tr.DurationSeconds()
		} else {
			title, artist, album := inferMetaFromKey(o.Key)
			item.Title = title
			item.Artist = artist
			item.Album = album
			if artist != "" || album != "" {
				item.MetaSource = "inferred"
			}
		}
		if u, ok, err := s.blob.Presign(ctx, o.Key, 5*time.Minute); err == nil && ok {
			item.DownloadURL = u
		}
		vm.Objects = append(vm.Objects, item)
	}
	return vm, nil
}

// inferMetaFromKey mendeteksi judul, artis, dan album dari struktur folder R2
// ("Artis/Album/01 - Judul.flac") atau pola nama berkas ("Artis - Judul.flac")
// untuk berkas yang belum terindeks ke SQLite.
func inferMetaFromKey(key string) (title, artist, album string) {
	clean := strings.Trim(strings.ReplaceAll(key, "\\", "/"), "/")
	if clean == "" {
		return "", "", ""
	}
	segs := strings.Split(clean, "/")
	base := segs[len(segs)-1]
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		base = base[:dot]
	}
	base = strings.TrimSpace(base)

	if len(segs) >= 3 {
		artist = strings.TrimSpace(segs[len(segs)-3])
		album = strings.TrimSpace(segs[len(segs)-2])
	} else if len(segs) == 2 {
		artist = strings.TrimSpace(segs[0])
	}

	// Pola umum berkas musik: "Artis - Judul" (atau "01 - Artis - Judul").
	title = stripLeadingTrackNo(base)
	if artist == "" {
		if left, right, ok := strings.Cut(title, " - "); ok {
			left, right = strings.TrimSpace(left), strings.TrimSpace(right)
			if left != "" && right != "" {
				artist = left
				title = right
			}
		}
	}
	return title, artist, album
}

func stripLeadingTrackNo(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 3 {
		return s
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < 4 {
		rest := strings.TrimLeft(s[i:], " -._")
		if rest != "" && len(s[i:]) > len(rest) {
			return rest
		}
	}
	return s
}

func prefixOrRoot(prefix string) string {
	if prefix == "" {
		return "akar bucket"
	}
	return prefix
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func objectTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	tt := t.In(config.WIB)
	return fmt.Sprintf("%d %s %d, %02d:%02d", tt.Day(), monthID[int(tt.Month())-1], tt.Year(), tt.Hour(), tt.Minute())
}
