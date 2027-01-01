package console

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/storage/r2"
	"github.com/efzynx/banksal/internal/store"
)

// ---- Cache klien BYO R2 per user (SSRF-safe) ------------------------------

type cachedBYOClient struct {
	updatedAt int64
	client    storage.Store
}

type byoClientCache struct {
	mu      sync.RWMutex
	entries map[string]cachedBYOClient
	factory func(store.UserStorage, string, string) (storage.Store, error)
}

func newBYOClientCache(factory func(store.UserStorage, string, string) (storage.Store, error)) *byoClientCache {
	if factory == nil {
		factory = defaultBYOStoreFactory
	}
	return &byoClientCache{
		entries: make(map[string]cachedBYOClient),
		factory: factory,
	}
}

func defaultBYOStoreFactory(cfg store.UserStorage, ak, sk string) (storage.Store, error) {
	if _, err := secretbox.ValidateStorageEndpoint(cfg.Endpoint, false); err != nil {
		return nil, err
	}
	return r2.New(r2.Config{
		AccessKey: ak,
		SecretKey: sk,
		Bucket:    cfg.Bucket,
		Endpoint:  cfg.Endpoint,
		Prefix:    cfg.Prefix,
		Region:    cfg.Region,
		HTTP:      secretbox.SafeHTTPClient(5 * time.Minute),
	})
}

func (c *byoClientCache) get(db *sql.DB, st store.UserStorage, encKey []byte) (storage.Store, error) {
	c.mu.RLock()
	if cur, ok := c.entries[st.ID]; ok && cur.updatedAt == st.UpdatedAt {
		c.mu.RUnlock()
		return cur.client, nil
	}
	c.mu.RUnlock()

	ak, sk, err := openAndResealBYOSecrets(db, st, encKey)
	if err != nil {
		return nil, err
	}
	client, err := c.factory(st, string(ak), string(sk))
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	if len(c.entries) >= 256 {
		c.entries = make(map[string]cachedBYOClient, 64)
	}
	c.entries[st.ID] = cachedBYOClient{updatedAt: st.UpdatedAt, client: client}
	c.mu.Unlock()
	return client, nil
}

func (c *byoClientCache) invalidate(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

func byoAAD(userID int64, field string) []byte {
	return []byte(fmt.Sprintf("user:%d:byo:%s", userID, field))
}

func openAndResealBYOSecrets(db *sql.DB, st store.UserStorage, encKey []byte) ([]byte, []byte, error) {
	ak, akErr := secretbox.Open(encKey, st.AccessKeyEnc, byoAAD(st.UserID, "access_key"))
	sk, skErr := secretbox.Open(encKey, st.SecretKeyEnc, byoAAD(st.UserID, "secret_key"))
	if akErr == nil && skErr == nil {
		return ak, sk, nil
	}
	if db == nil {
		if akErr != nil {
			return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", akErr)
		}
		return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", skErr)
	}
	oldID, ok, lerr := store.LegacyUserID(db, st.UserID)
	if lerr != nil || !ok {
		if akErr != nil {
			return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", akErr)
		}
		return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", skErr)
	}
	ak, akOldErr := secretbox.Open(encKey, st.AccessKeyEnc, byoAAD(oldID, "access_key"))
	if akOldErr != nil {
		return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", akOldErr)
	}
	sk, skOldErr := secretbox.Open(encKey, st.SecretKeyEnc, byoAAD(oldID, "secret_key"))
	if skOldErr != nil {
		return nil, nil, fmt.Errorf("dekripsi kredensial BYO gagal: %w", skOldErr)
	}
	if akNew, err1 := secretbox.Seal(encKey, ak, byoAAD(st.UserID, "access_key")); err1 == nil {
		if skNew, err2 := secretbox.Seal(encKey, sk, byoAAD(st.UserID, "secret_key")); err2 == nil {
			_ = store.UpdateUserStorageSecrets(db, st.UserID, st.ID, akNew, skNew)
		}
	}
	return ak, sk, nil
}

// resealLegacyUserSecrets proaktif me-reseal blob Subsonic & BYO R2 milik akun
// hasil migrasi v10 pada startup bila BANKSAL_ENCRYPTION_KEY tersedia, lalu
// membersihkan user_id_remap hanya jika seluruh blob akun tersebut sudah aman.
func resealLegacyUserSecrets(db *sql.DB, encKey []byte) {
	remaps, err := store.ListUserIDRemaps(db)
	if err != nil || len(remaps) == 0 {
		return
	}
	for _, rm := range remaps {
		allOK := true
		if tok, err := store.GetSubsonicTokenByUser(db, rm.NewID); err == nil {
			if plain, oerr := secretbox.Open(encKey, tok.SecretEnc, []byte(fmt.Sprintf("user:%d:subsonic_secret", rm.NewID))); oerr != nil {
				if plainOld, oerr2 := secretbox.Open(encKey, tok.SecretEnc, []byte(fmt.Sprintf("user:%d:subsonic_secret", rm.OldID))); oerr2 == nil {
					if sealed, serr := secretbox.Seal(encKey, plainOld, []byte(fmt.Sprintf("user:%d:subsonic_secret", rm.NewID))); serr == nil {
						if uerr := store.UpdateSubsonicTokenSecret(db, rm.NewID, sealed); uerr != nil {
							allOK = false
						}
					} else {
						allOK = false
					}
				} else {
					allOK = false
				}
			} else {
				_ = plain
			}
		} else if !errors.Is(err, store.ErrTokenNotFound) && !errors.Is(err, sql.ErrNoRows) {
			allOK = false
		}
		storages, serr := store.ListUserStorages(db, rm.NewID)
		if serr != nil {
			allOK = false
		} else {
			for _, st := range storages {
				if _, _, oerr := openAndResealBYOSecrets(db, st, encKey); oerr != nil {
					allOK = false
				}
			}
		}
		if allOK {
			_ = store.DeleteUserIDRemap(db, rm.NewID)
		}
	}
}

func (s *server) encryptionKey() ([]byte, error) {
	if s.cfg == nil || strings.TrimSpace(s.cfg.EncryptionKey) == "" {
		return nil, secretbox.ErrInvalidKey
	}
	return secretbox.ParseKey(s.cfg.EncryptionKey)
}

// resolveTrackStore memilih storage.Store yang tepat untuk satu track:
// storage utama server (storage_id == nil) atau BYO R2 milik pemilik track.
func (s *server) resolveTrackStore(u *store.User, t *store.Track) (storage.Store, error) {
	if t.StorageID == nil || *t.StorageID == "" {
		if s.blob == nil {
			return nil, errors.New("storage utama belum terkonfigurasi")
		}
		return s.blob, nil
	}
	owner := u
	if t.OwnerUserID != nil && *t.OwnerUserID > 0 && (owner == nil || owner.ID != *t.OwnerUserID) {
		loaded, err := store.UserByID(s.db, *t.OwnerUserID)
		if err != nil {
			return nil, errors.New("pemilik BYO R2 tidak ditemukan")
		}
		owner = loaded
	}
	if owner == nil || !owner.BYOActive(s.now().Unix()) {
		return nil, errors.New("akses BYO R2 sedang tidak aktif")
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		return nil, errors.New("BANKSAL_ENCRYPTION_KEY belum diatur")
	}
	stCfg, err := store.GetUserStorage(s.db, owner.ID, *t.StorageID)
	if err != nil {
		return nil, err
	}
	return s.byoClients.get(s.db, *stCfg, encKey)
}

// ---- Personal Vault API (/api/v1/me/vault/*) ------------------------------

type apiBYOStorageSummary struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Bucket     string `json:"bucket"`
	Prefix     string `json:"prefix,omitempty"`
	Status     string `json:"status"`
	UsedBytes  int64  `json:"used_bytes"`
	TrackCount int64  `json:"track_count"`
}

func (s *server) handleAPIVaultQuota(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	used, err := store.RecalcUserStorageUsed(s.db, u.ID)
	if err != nil {
		used = u.StorageUsedBytes
	}
	rem := u.StorageQuotaBytes - used
	if rem < 0 {
		rem = 0
	}
	isOwner := u.IsOwner()
	tierDef := store.ResolveTier(s.db, s.settings(), u.Tier)
	quotaUnlimited := isOwner || tierDef.VaultUnlimited
	byoSummaries := make([]apiBYOStorageSummary, 0)
	if items, lerr := store.ListUserStorages(s.db, u.ID); lerr != nil {
		slogError(r, lerr)
	} else {
		usageMap, uerr := store.GetUserBYOStorageUsage(s.db, u.ID)
		if uerr != nil {
			slogError(r, uerr)
		}
		for _, it := range items {
			stUsage := usageMap[it.ID]
			byoSummaries = append(byoSummaries, apiBYOStorageSummary{
				ID:         it.ID,
				Label:      it.Label,
				Bucket:     it.Bucket,
				Prefix:     it.Prefix,
				Status:     it.Status,
				UsedBytes:  stUsage.UsedBytes,
				TrackCount: stUsage.TrackCount,
			})
		}
	}
	nowUnix := s.now().Unix()
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":             string(u.Tier),
		"tier_name":        tierDef.Name,
		"tier_color":       tierDef.BadgeColor,
		"quota_bytes":      u.StorageQuotaBytes,
		"quota_unlimited":  quotaUnlimited,
		"used_bytes":       used,
		"remaining_bytes":  rem,
		"byo_enabled":      u.BYOStorageEnabled || u.BYOPurchasedAt > 0 || isOwner,
		"byo_active":       u.BYOActive(nowUnix),
		"byo_purchased":    u.BYOPurchasedAt > 0,
		"byo_purchased_at": u.BYOPurchasedAt,
		"byo_source":       u.BYOSource(tierDef.BYOEnabled, nowUnix),
		"byo_expires_at":   u.BYOExpiresAt,
		"byo_storages":     byoSummaries,
	})
}

func (s *server) handleAPIVaultTracks(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	q := r.URL.Query()
	limit := clampInt(atoiDefault(q.Get("limit"), 100), 1, 500)
	offset := clampInt(atoiDefault(q.Get("offset"), 0), 0, 1_000_000)
	tracks, total, err := store.ListTracksScoped(s.db, u.ID, store.TrackListOpts{
		Scope:     store.ScopePersonal,
		StorageID: q.Get("storage_id"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list vault tracks"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tracks": s.toAPIPlayerTracks(r, u, tracks),
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// vaultUploadMeta menyimpan target storage untuk sesi unggahan Vault Pribadi.
type vaultUploadMeta struct {
	storageID string // "" = storage utama server (vault/<user_id>/...)
}

func (s *server) vaultSessionKey(userID int64) string {
	return fmt.Sprintf("vault:%d", userID)
}

func (s *server) handleAPIVaultUploadInit(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Filename     string `json:"filename"`
		SizeBytes    int64  `json:"size_bytes"`
		StorageID    string `json:"storage_id"`
		AutoOrganize *bool  `json:"auto_organize"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	filename := strings.TrimSpace(body.Filename)
	if filename == "" || !library.IsAudioFilename(filename) {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "unsupported format",
			Detail: trReq(r, "Only .flac, .m4a, or .alac audio files are accepted.", "Hanya menerima berkas audio .flac, .m4a, atau .alac."),
		})
		return
	}
	if body.SizeBytes <= 0 || body.SizeBytes > uploadMaxFileSize {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error: "invalid size",
			Detail: trReq(
				r,
				fmt.Sprintf("File size must be between 1 byte and %d MiB.", uploadMaxFileSize>>20),
				fmt.Sprintf("Ukuran berkas harus 1 byte hingga %d MiB.", uploadMaxFileSize>>20),
			),
		})
		return
	}

	storageID := strings.TrimSpace(body.StorageID)
	prefix := fmt.Sprintf("vault/%d", u.ID)
	if storageID == "" {
		if s.blob == nil || !s.cfg.R2Configured() {
			writeJSON(w, http.StatusServiceUnavailable, apiError{
				Error:  "storage unavailable",
				Detail: trReq(r, "Personal Vault uploads require an active primary R2 storage backend.", "Unggah Vault Pribadi membutuhkan storage R2 utama yang aktif."),
			})
			return
		}
		used, err := store.RecalcUserStorageUsed(s.db, u.ID)
		if err != nil {
			used = u.StorageUsedBytes
		}
		tierDef := store.ResolveTier(s.db, s.settings(), u.Tier)
		if !u.IsOwner() && !tierDef.VaultUnlimited && used+body.SizeBytes > u.StorageQuotaBytes {
			writeJSON(w, http.StatusForbidden, apiError{
				Error:  "quota exceeded",
				Detail: trReq(r, "Your Personal Vault storage quota is insufficient. Upgrade your tier or use BYO R2.", "Kuota penyimpanan Vault Pribadi Anda tidak mencukupi. Upgrade tier atau gunakan BYO R2."),
			})
			return
		}
	} else {
		if !u.BYOActive(s.now().Unix()) {
			writeJSON(w, http.StatusForbidden, apiError{
				Error:  "byo not enabled",
				Detail: trReq(r, "BYO R2 is not enabled on your account.", "Fitur BYO R2 belum aktif pada akun Anda."),
			})
			return
		}
		if _, err := store.GetUserStorage(s.db, u.ID, storageID); err != nil {
			writeJSON(w, http.StatusNotFound, apiError{Error: "storage not found"})
			return
		}
		prefix = ""
	}

	autoOrg := true
	if body.AutoOrganize != nil {
		autoOrg = *body.AutoOrganize
	}
	sessKey := s.vaultSessionKey(u.ID)
	up, err := s.vaultUploads.create(sessKey, u.ID, filename, prefix, body.SizeBytes, autoOrg)
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "upload limit", Detail: err.Error()})
		return
	}
	s.vaultUploadMetaMu.Lock()
	s.vaultUploadMeta[up.id] = vaultUploadMeta{storageID: storageID}
	s.vaultUploadMetaMu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"upload_id":  up.id,
		"chunk_size": uploadChunkSize,
		"size_bytes": up.totalSize,
	})
}

func (s *server) handleAPIVaultUploadChunk(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	up, err := s.vaultUploads.acquire(id, s.vaultSessionKey(u.ID))
	if err != nil {
		if errors.Is(err, errUploadBusy) {
			writeJSON(w, http.StatusConflict, apiError{Error: "upload busy"})
			return
		}
		writeJSON(w, http.StatusNotFound, apiError{Error: "upload not found"})
		return
	}
	newReceived := up.received
	defer func() {
		s.vaultUploads.release(up.id, newReceived)
		if s.vaultUploads.isCanceled(up.id) {
			s.vaultUploadMetaMu.Lock()
			delete(s.vaultUploadMeta, up.id)
			s.vaultUploadMetaMu.Unlock()
		}
	}()

	offset, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("offset")), 10, 64)
	if err != nil || offset != up.received {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "offset mismatch",
			"detail": trReq(
				r,
				fmt.Sprintf("Expected offset %d.", up.received),
				fmt.Sprintf("Offset diharapkan %d.", up.received),
			),
			"received": up.received,
		})
		return
	}
	remaining := up.totalSize - up.received
	maxRead := uploadChunkSize
	if remaining < maxRead {
		maxRead = remaining
	}

	// Extend read deadline so the 15s global ReadTimeout does not drop slower chunk uploads.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))

	f, err := os.OpenFile(up.tmpPath, os.O_WRONLY, 0o600)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to open temp file"})
		return
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to seek temp file"})
		return
	}

	n, err := io.Copy(f, io.LimitReader(r.Body, maxRead+1))
	if err != nil {
		_ = f.Truncate(offset)
		var ne net.Error
		if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, io.ErrUnexpectedEOF) {
			writeJSON(w, http.StatusRequestTimeout, apiError{Error: "upload timeout", Detail: err.Error()})
			return
		}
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
	newReceived = up.received + n
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id": up.id,
		"received":  newReceived,
		"total":     up.totalSize,
	})
}

func (s *server) handleAPIVaultUploadComplete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	// Pertahankan sesi di dalam map dengan busy=true sepanjang proses agar purgeUser
	// saat penghapusan akun tetap melihat dan menandai pembatalan sesi ini.
	up, err := s.vaultUploads.acquire(id, s.vaultSessionKey(u.ID))
	if err != nil {
		if errors.Is(err, errUploadBusy) {
			writeJSON(w, http.StatusConflict, apiError{Error: "upload busy"})
			return
		}
		writeJSON(w, http.StatusNotFound, apiError{Error: "upload not found"})
		return
	}
	s.vaultUploadMetaMu.Lock()
	meta := s.vaultUploadMeta[up.id]
	s.vaultUploadMetaMu.Unlock()
	defer func() {
		s.vaultUploadMetaMu.Lock()
		delete(s.vaultUploadMeta, up.id)
		s.vaultUploadMetaMu.Unlock()
		s.vaultUploads.finish(up.id)
	}()

	if up.received != up.totalSize {
		writeJSON(w, http.StatusConflict, apiError{Error: "upload incomplete"})
		return
	}
	if s.vaultUploads.isCanceled(up.id) {
		writeJSON(w, http.StatusGone, apiError{Error: "upload canceled"})
		return
	}
	if curUser, uerr := store.UserByID(s.db, u.ID); uerr != nil || !curUser.Active() {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	var (
		targetStore storage.Store
		storagePtr  *string
	)
	if meta.storageID == "" {
		used, _ := store.RecalcUserStorageUsed(s.db, u.ID)
		tierDef := store.ResolveTier(s.db, s.settings(), u.Tier)
		if !u.IsOwner() && !tierDef.VaultUnlimited && used+up.totalSize > u.StorageQuotaBytes {
			writeJSON(w, http.StatusForbidden, apiError{Error: "quota exceeded"})
			return
		}
		targetStore = s.blob
	} else {
		if curUser, uerr := store.UserByID(s.db, u.ID); uerr != nil || !curUser.BYOActive(s.now().Unix()) {
			writeJSON(w, http.StatusForbidden, apiError{
				Error:  "byo not enabled",
				Detail: trReq(r, "BYO R2 is not enabled on your account.", "Fitur BYO R2 belum aktif pada akun Anda."),
			})
			return
		}
		encKey, err := s.encryptionKey()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "encryption unavailable"})
			return
		}
		stCfg, err := store.GetUserStorage(s.db, u.ID, meta.storageID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, apiError{Error: "storage not found"})
			return
		}
		targetStore, err = s.byoClients.get(s.db, *stCfg, encKey)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, apiError{Error: "byo storage error", Detail: err.Error()})
			return
		}
		sid := meta.storageID
		storagePtr = &sid
	}

	if s.vaultUploads.isCanceled(up.id) {
		writeJSON(w, http.StatusGone, apiError{Error: "upload canceled"})
		return
	}
	f, err := os.Open(up.tmpPath)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to open temp file"})
		return
	}
	defer f.Close()

	ctx, cancel := context.WithTimeout(r.Context(), uploadCompleteTimeout)
	defer cancel()

	ownerID := u.ID
	track, outcome, err := library.UploadAndIndexFileScoped(
		ctx, s.db, targetStore, f, up.totalSize, up.prefix, up.filename, up.autoOrganize,
		library.TrackOwnership{
			Scope:       store.TrackScopePersonal,
			OwnerUserID: &ownerID,
			StorageID:   storagePtr,
		},
	)
	if err != nil {
		if errors.Is(err, library.ErrUnsupported) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "unsupported audio", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{Error: "upload failed", Detail: err.Error()})
		return
	}

	used, _ := store.RecalcUserStorageUsed(s.db, u.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"outcome":    outcome.String(),
		"track":      s.toAPIPlayerTrack(r, u, track, false),
		"used_bytes": used,
	})
}

func (s *server) handleAPIVaultUploadCancel(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if up, _, err := s.vaultUploads.cancelOrDetach(id, s.vaultSessionKey(u.ID)); err == nil && up != nil {
		s.vaultUploadMetaMu.Lock()
		delete(s.vaultUploadMeta, up.id)
		s.vaultUploadMetaMu.Unlock()
		_ = os.Remove(up.tmpPath)
	}
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

func (s *server) handleAPIVaultDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		TrackIDs   []string `json:"track_ids"`
		DeleteFile *bool    `json:"delete_file"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if len(body.TrackIDs) == 0 || len(body.TrackIDs) > 100 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid track_ids"})
		return
	}
	deleteFile := true
	if body.DeleteFile != nil {
		deleteFile = *body.DeleteFile
	}

	deleted := 0
	for _, id := range body.TrackIDs {
		t, err := store.GetTrack(s.db, strings.TrimSpace(id))
		if err != nil || t.Scope != store.TrackScopePersonal || t.OwnerUserID == nil || *t.OwnerUserID != u.ID {
			continue
		}
		if deleteFile {
			if st, serr := s.resolveTrackStore(u, t); serr == nil {
				if del, ok := st.(storage.Deleter); ok {
					_ = del.Delete(r.Context(), t.Path)
				}
			}
		}
		if err := store.DeleteTrackByIDForOwner(s.db, t.ID, u.ID); err == nil {
			deleted++
		}
	}
	_, _ = store.PruneOrphanCovers(s.db)
	used, _ := store.RecalcUserStorageUsed(s.db, u.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    deleted,
		"used_bytes": used,
	})
}

// ---- BYO R2 Management API (/api/v1/me/byo-storage/*) ---------------------

type apiBYOStorage struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Provider       string `json:"provider"`
	Endpoint       string `json:"endpoint"`
	Bucket         string `json:"bucket"`
	Region         string `json:"region"`
	Prefix         string `json:"prefix"`
	Status         string `json:"status"`
	UsedBytes      int64  `json:"used_bytes"`
	TrackCount     int64  `json:"track_count"`
	LastVerifiedAt *int64 `json:"last_verified_at,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

func toAPIBYOStorage(st store.UserStorage) apiBYOStorage {
	return apiBYOStorage{
		ID:             st.ID,
		Label:          st.Label,
		Provider:       st.Provider,
		Endpoint:       st.Endpoint,
		Bucket:         st.Bucket,
		Region:         st.Region,
		Prefix:         st.Prefix,
		Status:         st.Status,
		LastVerifiedAt: st.LastVerifiedAt,
		CreatedAt:      st.CreatedAt,
		UpdatedAt:      st.UpdatedAt,
	}
}

func (s *server) handleAPIBYOList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	items, err := store.ListUserStorages(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list byo storages"})
		return
	}
	usageMap, uerr := store.GetUserBYOStorageUsage(s.db, u.ID)
	if uerr != nil {
		slogError(r, uerr)
	}
	out := make([]apiBYOStorage, len(items))
	for i, it := range items {
		dto := toAPIBYOStorage(it)
		stUsage := usageMap[it.ID]
		dto.UsedBytes = stUsage.UsedBytes
		dto.TrackCount = stUsage.TrackCount
		out[i] = dto
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"byo_active": u.BYOActive(s.now().Unix()),
		"storages":   out,
	})
}

func (s *server) handleAPIBYOPut(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if !u.BYOActive(s.now().Unix()) {
		writeJSON(w, http.StatusForbidden, apiError{
			Error:  "byo not enabled",
			Detail: trReq(r, "BYO R2 is not enabled on your account.", "Fitur BYO R2 belum aktif pada akun Anda."),
		})
		return
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "encryption unavailable",
			Detail: trReq(r, "The server has not configured BANKSAL_ENCRYPTION_KEY.", "Server belum mengatur BANKSAL_ENCRYPTION_KEY."),
		})
		return
	}

	var body struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		Endpoint  string `json:"endpoint"`
		Bucket    string `json:"bucket"`
		Region    string `json:"region"`
		Prefix    string `json:"prefix"`
		AccessKey string `json:"access_key"`
		SecretKey string `json:"secret_key"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	uEndpoint, err := secretbox.ValidateStorageEndpoint(body.Endpoint, false)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid endpoint", Field: "endpoint", Detail: err.Error()})
		return
	}
	bucket := strings.TrimSpace(body.Bucket)
	ak := strings.TrimSpace(body.AccessKey)
	sk := strings.TrimSpace(body.SecretKey)
	if bucket == "" || ak == "" || sk == "" {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "incomplete credentials",
			Detail: trReq(r, "bucket, access_key, and secret_key are required.", "bucket, access_key, dan secret_key wajib diisi."),
		})
		return
	}

	akEnc, err := secretbox.Seal(encKey, []byte(ak), byoAAD(u.ID, "access_key"))
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "encrypt failed"})
		return
	}
	skEnc, err := secretbox.Seal(encKey, []byte(sk), byoAAD(u.ID, "secret_key"))
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "encrypt failed"})
		return
	}

	saved, err := store.UpsertUserStorage(s.db, store.UserStorage{
		ID:           strings.TrimSpace(body.ID),
		UserID:       u.ID,
		Label:        strings.TrimSpace(body.Label),
		Provider:     "r2",
		Endpoint:     uEndpoint.String(),
		Bucket:       bucket,
		Region:       strings.TrimSpace(body.Region),
		Prefix:       strings.TrimSpace(body.Prefix),
		AccessKeyEnc: akEnc,
		SecretKeyEnc: skEnc,
		Status:       "active",
	})
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to save byo storage"})
		return
	}
	s.byoClients.invalidate(saved.ID)
	writeJSON(w, http.StatusOK, map[string]any{"storage": toAPIBYOStorage(*saved)})
}

func (s *server) handleAPIBYODelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := store.DeleteUserStorage(s.db, u.ID, id); err != nil {
		if errors.Is(err, store.ErrStorageNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete byo storage"})
		return
	}
	s.byoClients.invalidate(id)
	_, _ = store.PruneOrphanCovers(s.db)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *server) handleAPIBYOTest(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if !u.BYOActive(s.now().Unix()) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "byo not enabled"})
		return
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "encryption unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	stCfg, err := store.GetUserStorage(s.db, u.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrStorageNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load byo storage"})
		return
	}
	client, err := s.byoClients.get(s.db, *stCfg, encKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apiError{Error: "connection failed", Detail: err.Error()})
		return
	}
	browser, ok := client.(storage.Browser)
	if !ok {
		writeJSON(w, http.StatusBadGateway, apiError{Error: "storage not browsable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if _, err := browser.List(ctx, "", "", "", 1); err != nil {
		_ = store.MarkUserStorageVerified(s.db, u.ID, id, "error")
		writeJSON(w, http.StatusBadGateway, apiError{Error: "connection failed", Detail: err.Error()})
		return
	}
	_ = store.MarkUserStorageVerified(s.db, u.ID, id, "verified")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "verified"})
}

// handleAPIBYOSync memulai job asinkron untuk mengindeks file audio pada bucket
// BYO R2 milik user ke tabel tracks (scope='personal', storage_id=id).
func (s *server) handleAPIBYOSync(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if !u.BYOActive(s.now().Unix()) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "byo not enabled"})
		return
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "encryption unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	stCfg, err := store.GetUserStorage(s.db, u.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrStorageNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load byo storage"})
		return
	}
	client, err := s.byoClients.get(s.db, *stCfg, encKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apiError{Error: "connection failed", Detail: err.Error()})
		return
	}
	browser, ok := client.(storage.Browser)
	if !ok {
		writeJSON(w, http.StatusBadGateway, apiError{Error: "storage not browsable"})
		return
	}

	keys, err := collectAudioKeys(r.Context(), browser, "", 500)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apiError{Error: "list failed", Detail: err.Error()})
		return
	}
	if len(keys) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"job_id": "", "total": 0})
		return
	}

	job, snap, existingID := s.vaultJobs.create(fmt.Sprintf("byo:%d", u.ID), u.ID, id, keys)
	if existingID != "" {
		existing, _ := s.vaultJobs.getForUser(existingID, u.ID)
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "job already running",
			"job_id": existingID,
			"job":    existing,
		})
		return
	}
	ownerID := u.ID
	storageID := id
	go func() {
		defer s.vaultJobs.finish(job)
		for idx, k := range keys {
			if !s.vaultJobs.markRunning(job, idx) {
				return
			}
			itemCtx, cancel := context.WithTimeout(job.ctx, indexJobItemTimeout)
			tr, out, ierr := library.IndexObjectScoped(
				itemCtx, s.db, client, k,
				library.TrackOwnership{
					Scope:       store.TrackScopePersonal,
					OwnerUserID: &ownerID,
					StorageID:   &storageID,
				},
				func(done, total int64) {
					s.vaultJobs.updateItemProgress(job, idx, done, total)
				},
			)
			cancel()
			s.vaultJobs.markItemDone(job, idx, out.String(), tr.ID, ierr)
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": job.id,
		"job":    snap,
	})
}

func (s *server) handleAPIBYOJobGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	snap, ok := s.vaultJobs.getForUser(id, u.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": snap})
}

func (s *server) handleAPIBYOJobCancel(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	snap, ok := s.vaultJobs.cancelJobForUser(id, u.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": snap})
}

func collectAudioKeys(ctx context.Context, browser storage.Browser, prefix string, maxKeys int) ([]string, error) {
	var (
		out   []string
		token string
	)
	for len(out) < maxKeys {
		page, err := browser.List(ctx, prefix, "", token, 200)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Objects {
			if library.IsAudioFilename(obj.Key) {
				out = append(out, obj.Key)
				if len(out) >= maxKeys {
					break
				}
			}
		}
		if page.Next == "" {
			break
		}
		token = page.Next
	}
	return out, nil
}

// handleAPIVaultVisibility mengubah visibilitas banyak track Vault Pribadi
// sekaligus: private, public_stream (hanya stream), atau public_download.
func (s *server) handleAPIVaultVisibility(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		TrackIDs   []string `json:"track_ids"`
		Visibility string   `json:"visibility"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if !store.ValidTrackVisibility(body.Visibility) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid visibility", Field: "visibility", Detail: trReq(r, "Visibility must be private, public_stream, or public_download.", "Visibilitas harus private, public_stream, atau public_download.")})
		return
	}
	changed, err := store.SetTracksVisibility(s.db, u.ID, body.TrackIDs, body.Visibility)
	if err != nil {
		if errors.Is(err, store.ErrBYOStreamOnly) {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "byo_stream_only_unsupported",
				Field:  "visibility",
				Detail: trReq(r, "BYO R2 tracks do not support Public stream-only. Use Private or Public download.", "Lagu di BYO R2 tidak mendukung Public stream-only. Gunakan Private atau Public download."),
			})
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid visibility", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update visibility"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":    changed,
		"visibility": store.NormalizeTrackVisibility(body.Visibility),
	})
}

type optionalNullableInt struct {
	present bool
	value   *int
}

func (o *optionalNullableInt) UnmarshalJSON(data []byte) error {
	o.present = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.value = nil
		return nil
	}
	var v int
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	o.value = &v
	return nil
}

// handleAPIVaultTrackPatch memperbarui metadata dasar satu track Vault Pribadi
// milik pemilik sesi. Track global maupun milik user lain dijawab 404.
func (s *server) handleAPIVaultTrackPatch(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Title       *string             `json:"title"`
		Artist      *string             `json:"artist"`
		Album       *string             `json:"album"`
		AlbumArtist *string             `json:"album_artist"`
		TrackNo     optionalNullableInt `json:"track_no"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	updated, err := store.UpdatePersonalTrackMetadata(s.db, u.ID, id, store.TrackMetadataPatch{
		Title:        body.Title,
		Artist:       body.Artist,
		Album:        body.Album,
		AlbumArtist:  body.AlbumArtist,
		TrackNo:      body.TrackNo.value,
		ClearTrackNo: body.TrackNo.present && body.TrackNo.value == nil,
	})
	if err != nil {
		if errors.Is(err, store.ErrTrackNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid metadata", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update metadata"})
		return
	}
	favs, _ := store.FavoriteIDSet(s.db, u.ID, []string{updated.ID})
	writeJSON(w, http.StatusOK, map[string]any{
		"track": s.toAPIPlayerTrack(r, u, *updated, favs[updated.ID]),
	})
}
