package console

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/store"
)

const (
	// uploadChunkSize adalah ukuran chunk unggahan (16 MiB) — aman jauh di bawah
	// batas 100 MB per request Cloudflare Tunnel sekaligus cepat selesai per potongan.
	uploadChunkSize int64 = 16 << 20
	// uploadMaxFileSize membatasi ukuran satu berkas audio yang boleh diunggah (512 MiB).
	uploadMaxFileSize int64 = 512 << 20
	// uploadSessionTTL adalah batas umur sesi unggahan menganggur sebelum berkas
	// sementaranya dibersihkan otomatis dari /tmp.
	uploadSessionTTL = 30 * time.Minute
	// uploadMaxActivePerSession mencegah penumpukan berkas sementara dari satu sesi.
	uploadMaxActivePerSession = 4
	// uploadCompleteTimeout memberi waktu cukup untuk baca tag + unggah ke R2.
	uploadCompleteTimeout = 10 * time.Minute
)

type uploadSession struct {
	id           string
	sessionToken string
	userID       int64
	filename     string
	prefix       string
	autoOrganize bool
	totalSize    int64
	received     int64
	tmpPath      string
	createdAt    time.Time
	updatedAt    time.Time
	busy         bool
	canceled     bool
}

type uploadManager struct {
	mu       sync.Mutex
	sessions map[string]*uploadSession
	ttl      time.Duration
	now      func() time.Time
}

func newUploadManager(now func() time.Time) *uploadManager {
	if now == nil {
		now = time.Now
	}
	return &uploadManager{
		sessions: make(map[string]*uploadSession),
		ttl:      uploadSessionTTL,
		now:      now,
	}
}

func (m *uploadManager) sweepLocked(now time.Time) {
	for id, u := range m.sessions {
		if !u.busy && now.Sub(u.updatedAt) >= m.ttl {
			_ = os.Remove(u.tmpPath)
			delete(m.sessions, id)
		}
	}
}

func (m *uploadManager) create(sessToken string, userID int64, filename, prefix string, size int64, autoOrganize bool) (*uploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	m.sweepLocked(now)

	active := 0
	for _, u := range m.sessions {
		if u.sessionToken == sessToken {
			active++
		}
	}
	if active >= uploadMaxActivePerSession {
		return nil, errors.New("terlalu banyak sesi unggahan aktif; selesaikan atau batalkan dulu")
	}

	tmp, err := os.CreateTemp("", "banksal-upload-*")
	if err != nil {
		return nil, fmt.Errorf("siapkan berkas sementara: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	rawID := make([]byte, 12)
	if _, err := rand.Read(rawID); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	u := &uploadSession{
		id:           hex.EncodeToString(rawID),
		sessionToken: sessToken,
		userID:       userID,
		filename:     filename,
		prefix:       prefix,
		autoOrganize: autoOrganize,
		totalSize:    size,
		tmpPath:      tmpPath,
		createdAt:    now,
		updatedAt:    now,
	}
	m.sessions[u.id] = u
	return u, nil
}

// acquire mengunci sesi unggahan untuk satu operasi (PUT chunk atau complete).
func (m *uploadManager) acquire(id, sessToken string) (*uploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(m.now())
	u, ok := m.sessions[id]
	if !ok || u.sessionToken != sessToken {
		return nil, os.ErrNotExist
	}
	if u.busy {
		return nil, errUploadBusy
	}
	u.busy = true
	return u, nil
}

var errUploadBusy = errors.New("sesi unggahan sedang diproses")

func (m *uploadManager) release(id string, newReceived int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.sessions[id]; ok {
		u.busy = false
		u.received = newReceived
		u.updatedAt = m.now()
		if u.canceled {
			_ = os.Remove(u.tmpPath)
			delete(m.sessions, id)
		}
	}
}

func (m *uploadManager) isCanceled(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.sessions[id]
	return !ok || u.canceled
}

func (m *uploadManager) finish(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.sessions[id]; ok {
		_ = os.Remove(u.tmpPath)
		delete(m.sessions, id)
	}
}

// detach mengambil dan menghapus sesi dari map (pemanggil bertanggung jawab
// menghapus u.tmpPath).
func (m *uploadManager) detach(id, sessToken string) (*uploadSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(m.now())
	u, ok := m.sessions[id]
	if !ok || u.sessionToken != sessToken {
		return nil, os.ErrNotExist
	}
	if u.busy {
		return nil, errUploadBusy
	}
	delete(m.sessions, id)
	return u, nil
}

// cancelOrDetach marks busy sessions canceled so release deletes them,
// and immediately detaches idle sessions so the caller removes tmpPath.
func (m *uploadManager) cancelOrDetach(id, sessToken string) (*uploadSession, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(m.now())
	u, ok := m.sessions[id]
	if !ok || u.sessionToken != sessToken {
		return nil, false, os.ErrNotExist
	}
	if u.busy {
		u.canceled = true
		return nil, true, nil
	}
	delete(m.sessions, id)
	return u, false, nil
}

// purgeUser menandai sesi unggahan busy milik userID agar dihapus saat selesai
// dan langsung menghapus seluruh sesi non-busy beserta file sementaranya.
func (m *uploadManager) purgeUser(userID int64) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, u := range m.sessions {
		if u.userID == userID {
			if u.busy {
				u.canceled = true
				continue
			}
			_ = os.Remove(u.tmpPath)
			delete(m.sessions, id)
			ids = append(ids, id)
		}
	}
	return ids
}

// handleAPIStorageUploadInit memulai sesi unggahan berkas audio ber-chunk.
func (s *server) handleAPIStorageUploadInit(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "storage unavailable",
			Detail: trReq(r, "Web upload is only available when R2 is configured.", "Unggah web hanya tersedia saat R2 terkonfigurasi."),
		})
		return
	}

	var body struct {
		Filename     string `json:"filename"`
		SizeBytes    int64  `json:"size_bytes"`
		Prefix       string `json:"prefix"`
		AutoOrganize *bool  `json:"auto_organize"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	filename := strings.TrimSpace(body.Filename)
	if filename == "" || !library.IsAudioFilename(filename) {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "unsupported file",
			Field:  "filename",
			Detail: trReq(r, "Only .flac, .m4a, or .alac files are supported.", "Hanya berkas .flac, .m4a, atau .alac yang didukung."),
		})
		return
	}
	if body.SizeBytes <= 0 || body.SizeBytes > uploadMaxFileSize {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "invalid size",
			Field: "size_bytes",
			Detail: trReq(
				r,
				fmt.Sprintf("File size must be between 1 byte and %d MB.", uploadMaxFileSize>>20),
				fmt.Sprintf("Ukuran berkas harus antara 1 byte sampai %d MB.", uploadMaxFileSize>>20),
			),
		})
		return
	}
	prefix := strings.TrimPrefix(strings.TrimSpace(body.Prefix), "/")
	if strings.Contains(prefix, "..") {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "invalid prefix",
			Field:  "prefix",
			Detail: trReq(r, "Folder prefix must not contain '..'.", "Prefix folder tidak boleh memuat '..'."),
		})
		return
	}
	autoOrganize := true
	if body.AutoOrganize != nil {
		autoOrganize = *body.AutoOrganize
	}

	u, err := s.uploads.create(sess.Token, sess.Identity.UserID, filename, prefix, body.SizeBytes, autoOrganize)
	if err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: "upload limit", Detail: err.Error()})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"upload_id":     u.id,
		"chunk_size":    uploadChunkSize,
		"max_size":      uploadMaxFileSize,
		"auto_organize": u.autoOrganize,
	})
}

// handleAPIStorageUploadChunk menerima satu potongan biner pada offset berurutan.
func (s *server) handleAPIStorageUploadChunk(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	offsetRaw := strings.TrimSpace(r.URL.Query().Get("offset"))
	offset, err := strconv.ParseInt(offsetRaw, 10, 64)
	if err != nil || offset < 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid offset", Detail: trReq(r, "Invalid offset parameter.", "Parameter offset tidak valid.")})
		return
	}

	u, err := s.uploads.acquire(id, sess.Token)
	if err != nil {
		if errors.Is(err, errUploadBusy) {
			writeJSON(w, http.StatusConflict, apiError{Error: "upload busy", Detail: trReq(r, "The previous chunk is still being processed.", "Potongan sebelumnya masih diproses.")})
			return
		}
		writeJSON(w, http.StatusNotFound, apiError{Error: "upload not found"})
		return
	}

	received := u.received
	defer func() {
		s.uploads.release(id, received)
	}()

	if offset != u.received {
		writeJSON(w, http.StatusConflict, apiError{
			Error: "offset mismatch",
			Detail: trReq(
				r,
				fmt.Sprintf("Expected offset %d, received %d.", u.received, offset),
				fmt.Sprintf("Offset diharapkan %d, diterima %d.", u.received, offset),
			),
		})
		return
	}

	remaining := u.totalSize - u.received
	maxRead := uploadChunkSize
	if remaining < maxRead {
		maxRead = remaining
	}

	// Perpanjang deadline baca khusus endpoint chunk unggahan agar ReadTimeout
	// server 15 dtk tidak memutus koneksi internet rumah yang lambat.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))

	f, err := os.OpenFile(u.tmpPath, os.O_WRONLY, 0o600)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "upload write failed"})
		return
	}
	defer f.Close()

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "upload seek failed"})
		return
	}

	n, err := io.Copy(f, io.LimitReader(r.Body, maxRead+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "upload stream interrupted", Detail: err.Error()})
		return
	}
	if n == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "empty chunk", Detail: trReq(r, "Upload chunk is empty.", "Potongan unggahan kosong.")})
		return
	}
	if n > maxRead {
		_ = f.Truncate(offset)
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{
			Error:  "chunk too large",
			Detail: trReq(r, "Chunk exceeds the maximum chunk size or total file size.", "Potongan melebihi batas ukuran chunk atau ukuran total berkas."),
		})
		return
	}

	received = offset + n
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id":  u.id,
		"received":   received,
		"total_size": u.totalSize,
	})
}

// handleAPIStorageUploadComplete memverifikasi ukuran penuh, membaca tag + cover,
// mengunggah ke R2, menyimpan ke katalog SQLite, lalu menghapus berkas sementara.
func (s *server) handleAPIStorageUploadComplete(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if s.blob == nil || !s.cfg.R2Configured() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "storage unavailable"})
		return
	}

	u, err := s.uploads.detach(id, sess.Token)
	if err != nil {
		if errors.Is(err, errUploadBusy) {
			writeJSON(w, http.StatusConflict, apiError{Error: "upload busy", Detail: trReq(r, "A chunk is still being written; wait for it to finish and try again.", "Potongan masih ditulis; tunggu selesai lalu coba lagi.")})
			return
		}
		writeJSON(w, http.StatusNotFound, apiError{Error: "upload not found"})
		return
	}
	defer os.Remove(u.tmpPath)

	if u.received != u.totalSize {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "incomplete upload",
			Detail: trReq(
				r,
				fmt.Sprintf("Upload is incomplete (%d of %d bytes).", u.received, u.totalSize),
				fmt.Sprintf("Unggahan belum lengkap (%d dari %d byte).", u.received, u.totalSize),
			),
		})
		return
	}

	f, err := os.Open(u.tmpPath)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "upload file missing"})
		return
	}
	defer f.Close()

	ctx, cancel := context.WithTimeout(r.Context(), uploadCompleteTimeout)
	defer cancel()

	track, outcome, err := library.UploadAndIndexFile(
		ctx, s.db, s.blob, f, u.totalSize, u.prefix, u.filename, u.autoOrganize,
	)
	if err != nil {
		if errors.Is(err, library.ErrUnsupported) {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{
				Error:  "unsupported audio",
				Detail: err.Error(),
			})
			return
		}
		slog.Warn("console: unggah & indeks gagal", "file", u.filename, "err", err.Error())
		writeJSON(w, http.StatusBadGateway, apiError{
			Error:  "upload index failed",
			Detail: err.Error(),
		})
		return
	}

	uid := u.userID
	store.LogEventUser(s.db, "object_upload", &uid, nil, nil, track.Path)

	writeJSON(w, http.StatusOK, map[string]any{
		"key":     track.Path,
		"outcome": outcome.String(),
		"track": map[string]any{
			"id":          track.ID,
			"title":       track.Title,
			"artist":      track.Artist,
			"album":       track.Album,
			"cover_hash":  track.CoverHash,
			"isrc":        track.ISRC,
			"codec":       track.Codec,
			"sample_rate": track.SampleRate,
			"bit_depth":   track.BitDepth,
			"duration":    track.DurationSeconds(),
		},
	})
}

// handleAPIStorageUploadCancel membatalkan sesi unggahan dan menghapus berkas sementaranya.
func (s *server) handleAPIStorageUploadCancel(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	u, err := s.uploads.detach(id, sess.Token)
	if err != nil {
		if errors.Is(err, errUploadBusy) {
			writeJSON(w, http.StatusConflict, apiError{Error: "upload busy"})
			return
		}
		writeJSON(w, http.StatusNotFound, apiError{Error: "upload not found"})
		return
	}
	_ = os.Remove(u.tmpPath)
	w.WriteHeader(http.StatusNoContent)
}
