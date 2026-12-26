package console

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// ---- Fase 3: API pengguna, pengaturan, statistik, & event (owner-only) ----

type apiUserDetail struct {
	ID                int64  `json:"id"`
	Username          string `json:"username"`
	Display           string `json:"display"`
	Role              string `json:"role"`
	RoleText          string `json:"role_text"`
	Initial           string `json:"initial"`
	AvatarURL         string `json:"avatar_url,omitempty"`
	Tier              string `json:"tier"`
	TierName          string `json:"tier_name,omitempty"`
	TierColor         string `json:"tier_color,omitempty"`
	QuotaUnlimited    bool   `json:"quota_unlimited,omitempty"`
	StorageQuotaBytes int64  `json:"storage_quota_bytes"`
	StorageUsedBytes  int64  `json:"storage_used_bytes"`
	BYOStorageEnabled bool   `json:"byo_storage_enabled"`
	BYOActive         bool   `json:"byo_active"`
	BYOExpiresAt      *int64 `json:"byo_expires_at,omitempty"`
	Disabled          bool   `json:"disabled"`
	CreatedAt         int64  `json:"created_at"`
	Created           string `json:"created"`
	LastLoginAt       *int64 `json:"last_login_at,omitempty"`
	LastLogin         string `json:"last_login"`
	IsSelf            bool   `json:"is_self"`
	KeyCount          int    `json:"key_count"`
	ActiveKeys        int    `json:"active_keys"`
}

func (s *server) toAPIUserDetail(u *store.User, selfID int64) apiUserDetail {
	row := userRow(u)
	row.IsSelf = u.ID == selfID
	nowUnix := s.now().Unix()
	if keys, err := store.KeysByUser(s.db, u.ID); err == nil {
		row.KeyCount = len(keys)
		for _, k := range keys {
			if store.StatusOf(k, nowUnix) == store.Aktif {
				row.ActiveKeys++
			}
		}
	}
	avatarURL := ""
	if u.AvatarUpdatedAt > 0 {
		avatarURL = "/api/v1/users/" + strconv.FormatInt(u.ID, 10) + "/avatar?v=" + strconv.FormatInt(u.AvatarUpdatedAt, 10)
	}
	tierDef := store.ResolveTier(s.db, s.settings(), u.Tier)
	return apiUserDetail{
		ID:                row.ID,
		Username:          row.Username,
		Display:           row.Display,
		Role:              row.Role,
		RoleText:          row.RoleText,
		Initial:           row.Initial,
		AvatarURL:         avatarURL,
		Tier:              string(u.Tier),
		TierName:          tierDef.Name,
		TierColor:         tierDef.BadgeColor,
		QuotaUnlimited:    u.IsOwner() || tierDef.VaultUnlimited,
		StorageQuotaBytes: u.StorageQuotaBytes,
		StorageUsedBytes:  u.StorageUsedBytes,
		BYOStorageEnabled: u.BYOStorageEnabled || u.IsOwner(),
		BYOActive:         u.BYOActive(nowUnix),
		BYOExpiresAt:      u.BYOExpiresAt,
		Disabled:          row.Disabled,
		CreatedAt:         row.CreatedAt,
		Created:           row.Created,
		LastLoginAt:       u.LastLoginAt,
		LastLogin:         row.LastLogin,
		IsSelf:            row.IsSelf,
		KeyCount:          row.KeyCount,
		ActiveKeys:        row.ActiveKeys,
	}
}

// handleAPIUsersList mengembalikan daftar semua akun beserta ringkasannya.
func (s *server) handleAPIUsersList(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	users, err := store.ListUsers(s.db)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list users"})
		return
	}

	out := make([]apiUserDetail, 0, len(users))
	var active, owners, members int
	for _, u := range users {
		item := s.toAPIUserDetail(u, sess.Identity.UserID)
		if !item.Disabled {
			active++
		}
		if u.Role == store.RoleOwner {
			owners++
		} else {
			members++
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users": out,
		"summary": map[string]int{
			"count":   len(out),
			"active":  active,
			"owners":  owners,
			"members": members,
		},
		"self_id": sess.Identity.UserID,
	})
}

// handleAPIUsersCreate membuat akun baru (khusus owner).
func (s *server) handleAPIUsersCreate(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	var body struct {
		Username string `json:"username"`
		Display  string `json:"display"`
		Role     string `json:"role"`
		Password string `json:"password"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	role := store.Role(strings.TrimSpace(body.Role))
	if role == "" {
		role = store.RoleMember
	}
	if !role.Valid() {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid role", Field: "role", Detail: "Peran harus owner atau member."})
		return
	}

	defTier, terr := store.DefaultTier(s.db)
	if terr != nil || defTier == nil {
		fallback := store.ResolveTier(s.db, s.settings(), store.TierFree)
		defTier = &fallback
	}
	defQuotaBytes := int64(defTier.VaultQuotaGB) * (1 << 30)
	defBYO := defTier.BYOEnabled || role == store.RoleOwner
	created, err := store.CreateUser(s.db, store.CreateUserInput{
		Username:          body.Username,
		DisplayName:       body.Display,
		Password:          body.Password,
		Role:              role,
		Tier:              store.Tier(defTier.Slug),
		StorageQuotaBytes: &defQuotaBytes,
		BYOStorageEnabled: &defBYO,
	})
	if err != nil {
		if errors.Is(err, store.ErrUserExists) {
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "username already exists",
				Field:  "username",
				Detail: "Username itu sudah dipakai. Pilih yang lain.",
			})
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid user", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create user"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"user": s.toAPIUserDetail(created, sess.Identity.UserID),
	})
}

// handleAPIUsersQuotaPatch mengatur tier, kuota GB Vault Pribadi, serta toggle
// unlock BYO R2 untuk satu akun (khusus owner).
func (s *server) handleAPIUsersQuotaPatch(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	var body struct {
		Tier              *string  `json:"tier"`
		StorageQuotaBytes *int64   `json:"storage_quota_bytes"`
		StorageQuotaGB    *float64 `json:"storage_quota_gb"`
		BYOStorageEnabled *bool    `json:"byo_storage_enabled"`
		BYOExpiresAt      *int64   `json:"byo_expires_at"`
		ClearBYOExpiry    bool     `json:"clear_byo_expiry"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	targetUser, err := store.UserByID(s.db, id)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load user"})
		return
	}

	st := s.settings()
	var patch store.UserQuotaPatch
	var targetTierDef store.TierDef
	if body.Tier != nil {
		rawTier := store.NormalizeTierSlug(*body.Tier)
		t := store.Tier(rawTier)
		td, terr := store.TierBySlug(s.db, rawTier)
		if terr != nil {
			if errors.Is(terr, store.ErrTierNotFound) {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid tier", Field: "tier", Detail: "Tier tidak ditemukan."})
				return
			}
			slogError(r, terr)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load tier"})
			return
		}
		targetTierDef = *td
		t = store.Tier(td.Slug)
		patch.Tier = &t
	}
	if body.StorageQuotaBytes != nil {
		v := *body.StorageQuotaBytes
		patch.StorageQuotaBytes = &v
	} else if body.StorageQuotaGB != nil {
		if *body.StorageQuotaGB < 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid storage_quota_gb", Field: "storage_quota_gb"})
			return
		}
		v := int64(*body.StorageQuotaGB * float64(1<<30))
		patch.StorageQuotaBytes = &v
	} else if patch.Tier != nil && !targetUser.IsOwner() {
		v := int64(targetTierDef.VaultQuotaGB) * (1 << 30)
		patch.StorageQuotaBytes = &v
	}
	if body.BYOStorageEnabled != nil {
		v := *body.BYOStorageEnabled
		patch.BYOStorageEnabled = &v
	} else if patch.Tier != nil && !targetUser.IsOwner() {
		v := targetTierDef.BYOEnabled
		patch.BYOStorageEnabled = &v
		if !body.ClearBYOExpiry && body.BYOExpiresAt == nil {
			var nilPtr *int64
			patch.BYOExpiresAt = &nilPtr
		}
	}
	if body.ClearBYOExpiry {
		var nilPtr *int64
		patch.BYOExpiresAt = &nilPtr
	} else if body.BYOExpiresAt != nil {
		v := *body.BYOExpiresAt
		p := &v
		patch.BYOExpiresAt = &p
	}

	if patch.Tier != nil && !targetUser.IsOwner() {
		patch.SyncActiveKeys = targetTierDef.TierKeySync(st, s.now().Unix())
	}

	if err := store.UpdateUserQuota(s.db, id, patch); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
			return
		}
		if errors.Is(err, store.ErrTierNotFound) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid tier", Field: "tier", Detail: "Tier tidak ditemukan."})
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid quota", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update quota"})
		return
	}
	updated, err := store.UserByID(s.db, id)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load user"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": s.toAPIUserDetail(updated, sess.Identity.UserID),
	})
}

// handleAPIUsersPatch menonaktifkan akun atau mereset kata sandinya (khusus owner).
// Mendukung format eksplisit {"action":"disable"|"reset_password","password":"..."}
// maupun deklaratif {"disabled":true} / {"password":"..."}.
func (s *server) handleAPIUsersPatch(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	var body struct {
		Action   string  `json:"action"`
		Disabled *bool   `json:"disabled"`
		Password *string `json:"password"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	action := strings.TrimSpace(body.Action)
	if action == "" {
		switch {
		case body.Disabled != nil && *body.Disabled:
			action = "disable"
		case body.Password != nil:
			action = "reset_password"
		}
	}

	switch action {
	case "disable", "nonaktifkan":
		if id == sess.Identity.UserID {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "cannot disable self",
				Detail: "Akun sendiri tidak bisa dinonaktifkan dari halaman ini.",
			})
			return
		}
		if err := store.DisableUser(s.db, id); err != nil {
			s.writeAPIUserUpdateErr(w, r, err)
			return
		}
		s.sess.DestroyUser(id)

	case "reset_password", "reset":
		if body.Password == nil {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "password required",
				Field:  "password",
				Detail: "Kata sandi baru wajib diisi.",
			})
			return
		}
		if err := store.SetUserPassword(s.db, id, *body.Password); err != nil {
			s.writeAPIUserUpdateErr(w, r, err)
			return
		}
		s.sess.DestroyUser(id)

	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid action", Detail: "Aksi harus disable atau reset_password."})
		return
	}

	updated, err := store.UserByID(s.db, id)
	if err != nil {
		s.writeAPIUserUpdateErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": s.toAPIUserDetail(updated, sess.Identity.UserID),
	})
}

// handleAPIUsersDelete menghapus akun secara permanen beserta seluruh data
// Vault pribadi, playlist, favorit, riwayat, token API, dan mencabut key miliknya.
func (s *server) handleAPIUsersDelete(w http.ResponseWriter, r *http.Request, sess auth.Session, _ *store.User) {
	id := atoi64(r.PathValue("id"))
	if id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	if id == sess.Identity.UserID {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "cannot delete self",
			Detail: "Akun sendiri tidak bisa dihapus permanen dari halaman ini.",
		})
		return
	}

	actorID := sess.Identity.UserID
	cleanup, err := store.DeleteUserPermanent(s.db, id, &actorID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUserNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		case errors.Is(err, store.ErrLastOwner):
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "last owner",
				Detail: "Tidak dapat menghapus owner aktif terakhir.",
			})
		default:
			slogError(r, fmt.Errorf("console: api hapus user permanen: %w", err))
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete user"})
		}
		return
	}

	s.sess.DestroyUser(id)
	if s.vaultJobs != nil {
		s.vaultJobs.cancelAllForUser(id)
	}
	if s.jobs != nil {
		s.jobs.cancelAllForUser(id)
	}
	if s.vaultUploads != nil {
		removed := s.vaultUploads.purgeUser(id)
		if len(removed) > 0 {
			s.vaultUploadMetaMu.Lock()
			for _, upID := range removed {
				delete(s.vaultUploadMeta, upID)
			}
			s.vaultUploadMetaMu.Unlock()
		}
	}
	if s.uploads != nil {
		_ = s.uploads.purgeUser(id)
	}
	if s.byoClients != nil {
		for _, sid := range cleanup.StorageIDs {
			s.byoClients.invalidate(sid)
		}
	}
	var failedPaths []string
	cleanupRetryable := false
	if len(cleanup.PrimaryVaultPaths) > 0 {
		del, ok := s.blob.(storage.Deleter)
		if s.blob == nil || !ok {
			reason := "storage deleter unavailable"
			for _, objPath := range cleanup.PrimaryVaultPaths {
				if inUse, ierr := store.TrackPathInUse(s.db, objPath); ierr == nil && inUse {
					_ = store.DeletePendingBlobDeleteByPath(s.db, objPath)
					continue
				}
				if qerr := store.TouchPendingBlobDeleteErrorByPath(s.db, objPath, reason); qerr != nil {
					slogError(r, fmt.Errorf("console: update antrean blob vault %s: %w", objPath, qerr))
				}
				failedPaths = append(failedPaths, objPath)
			}
		} else {
			baseCtx := context.WithoutCancel(r.Context())
			for _, objPath := range cleanup.PrimaryVaultPaths {
				if inUse, ierr := store.TrackPathInUse(s.db, objPath); ierr != nil {
					failedPaths = append(failedPaths, objPath)
					cleanupRetryable = true
					continue
				} else if inUse {
					_ = store.DeletePendingBlobDeleteByPath(s.db, objPath)
					continue
				}
				delCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
				derr := del.Delete(delCtx, objPath)
				cancel()
				if derr != nil {
					slogError(r, fmt.Errorf("console: hapus blob vault %s: %w", objPath, derr))
					if qerr := store.TouchPendingBlobDeleteErrorByPath(s.db, objPath, derr.Error()); qerr != nil {
						slogError(r, fmt.Errorf("console: update antrean blob vault %s: %w", objPath, qerr))
					}
					failedPaths = append(failedPaths, objPath)
					cleanupRetryable = true
					continue
				}
				if cerr := store.DeletePendingBlobDeleteByPath(s.db, objPath); cerr != nil {
					slogError(r, fmt.Errorf("console: bersihkan antrean blob vault %s: %w", objPath, cerr))
				}
			}
		}
	}

	resp := map[string]any{
		"deleted":  true,
		"username": cleanup.Username,
	}
	if len(failedPaths) > 0 {
		resp["cleanup_incomplete"] = true
		resp["cleanup_retryable"] = cleanupRetryable
		resp["failed_blob_paths"] = failedPaths
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) writeAPIUserUpdateErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
	case errors.Is(err, store.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "invalid password",
			Field:  "password",
			Detail: "Kata sandi terlalu pendek. Minimal 8 karakter.",
		})
	default:
		slogError(r, fmt.Errorf("console: api ubah user: %w", err))
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update user"})
	}
}

// ---- pengaturan (/api/v1/settings) ----------------------------------------

type apiSettingsValues struct {
	DurasiMaksimalKey int `json:"durasi_maksimal_key"`
	KuotaPerIP        int `json:"kuota_per_ip"`
	KuotaMaksPerKey   int `json:"kuota_maks_per_key"`
	BudgetHarian      int `json:"budget_harian"`
	StreamBersamaan   int `json:"stream_bersamaan"`
	BuatKeyPerJam     int `json:"buat_key_per_jam"`
	StreamFree        int `json:"stream_free"`
	StreamPro         int `json:"stream_pro"`
	StreamPremium     int `json:"stream_premium"`
	DownloadFree      int `json:"download_free"`
	DownloadPro       int `json:"download_pro"`
	DownloadPremium   int `json:"download_premium"`
	AllowRegistration int `json:"allow_registration"`
}

type apiTierTemplate struct {
	KeyDays      int  `json:"key_days"`
	DailyTracks  int  `json:"daily_tracks"`
	DailyMB      int  `json:"daily_mb"`
	Slots        int  `json:"slots"`
	Unlimited    bool `json:"unlimited"`
	VaultQuotaGB int  `json:"vault_quota_gb"`
	BYOEnabled   bool `json:"byo_enabled"`
}

type apiTierTemplates struct {
	Free    apiTierTemplate `json:"free"`
	Pro     apiTierTemplate `json:"pro"`
	Premium apiTierTemplate `json:"premium"`
}

func toAPITierTemplate(tpl store.TierTemplate) apiTierTemplate {
	return apiTierTemplate{
		KeyDays:      tpl.KeyDays,
		DailyTracks:  tpl.DailyTracks,
		DailyMB:      tpl.DailyMB,
		Slots:        tpl.Slots,
		Unlimited:    tpl.Unlimited,
		VaultQuotaGB: tpl.VaultQuotaGB,
		BYOEnabled:   tpl.BYOEnabled,
	}
}

func (s *server) settingsPayload() map[string]any {
	st := s.settings()
	lim := limitsOf(st)
	day := wibDay(s.now())
	used := s.budgetUsed(day)
	return map[string]any{
		"settings": apiSettingsValues{
			DurasiMaksimalKey: st.DurasiMaksimalKey,
			KuotaPerIP:        st.KuotaPerIP,
			KuotaMaksPerKey:   st.KuotaMaksPerKey,
			BudgetHarian:      st.BudgetHarian,
			StreamBersamaan:   st.StreamBersamaan,
			BuatKeyPerJam:     st.BuatKeyPerJam,
			StreamFree:        st.StreamFree,
			StreamPro:         st.StreamPro,
			StreamPremium:     st.StreamPremium,
			DownloadFree:      st.DownloadFree,
			DownloadPro:       st.DownloadPro,
			DownloadPremium:   st.DownloadPremium,
			AllowRegistration: st.AllowRegistration,
		},
		"tier_templates": apiTierTemplates{
			Free:    toAPITierTemplate(store.ResolveTier(s.db, st, store.TierFree).Template()),
			Pro:     toAPITierTemplate(store.ResolveTier(s.db, st, store.TierPro).Template()),
			Premium: toAPITierTemplate(store.ResolveTier(s.db, st, store.TierPremium).Template()),
		},
		"tiers": func() []store.TierDef {
			list, err := store.ListTiers(s.db)
			if err != nil {
				return []store.TierDef{}
			}
			return list
		}(),
		"budget_used":            used,
		"budget_total":           lim.BudgetBytes,
		"pending_billing_review": store.CountPendingManualBillingOrders(s.db),
	}
}

// handleAPISettingsGet mengembalikan setelan runtime, template tier, + pemakaian budget hari ini.
func (s *server) handleAPISettingsGet(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	writeJSON(w, http.StatusOK, s.settingsPayload())
}

// handleAPISettingsPut memvalidasi dan menyimpan setelan runtime & template tier
// secara atomik, menggunakan aturan validasi yang sama persis dengan form SSR.
func (s *server) handleAPISettingsPut(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	type tierTemplatePatch struct {
		KeyDays      *int  `json:"key_days"`
		DailyTracks  *int  `json:"daily_tracks"`
		DailyMB      *int  `json:"daily_mb"`
		Slots        *int  `json:"slots"`
		Unlimited    *bool `json:"unlimited"`
		VaultQuotaGB *int  `json:"vault_quota_gb"`
		BYOEnabled   *bool `json:"byo_enabled"`
	}
	var body struct {
		DurasiMaksimalKey *int `json:"durasi_maksimal_key"`
		KuotaPerIP        *int `json:"kuota_per_ip"`
		KuotaMaksPerKey   *int `json:"kuota_maks_per_key"`
		BudgetHarian      *int `json:"budget_harian"`
		StreamBersamaan   *int `json:"stream_bersamaan"`
		BuatKeyPerJam     *int `json:"buat_key_per_jam"`
		StreamFree        *int `json:"stream_free"`
		StreamPro         *int `json:"stream_pro"`
		StreamPremium     *int `json:"stream_premium"`
		DownloadFree      *int `json:"download_free"`
		DownloadPro       *int `json:"download_pro"`
		DownloadPremium   *int `json:"download_premium"`
		AllowRegistration *int `json:"allow_registration"`
		TierTemplates     *struct {
			Free    *tierTemplatePatch `json:"free"`
			Pro     *tierTemplatePatch `json:"pro"`
			Premium *tierTemplatePatch `json:"premium"`
		} `json:"tier_templates"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	inputs := []struct {
		key string
		val *int
	}{
		{store.SettingDurasiMaksimalKey, body.DurasiMaksimalKey},
		{store.SettingKuotaPerIP, body.KuotaPerIP},
		{store.SettingKuotaMaksPerKey, body.KuotaMaksPerKey},
		{store.SettingBudgetHarian, body.BudgetHarian},
		{store.SettingStreamBersamaan, body.StreamBersamaan},
		{store.SettingBuatKeyPerJam, body.BuatKeyPerJam},
		{store.SettingStreamFree, body.StreamFree},
		{store.SettingStreamPro, body.StreamPro},
		{store.SettingStreamPremium, body.StreamPremium},
		{store.SettingDownloadFree, body.DownloadFree},
		{store.SettingDownloadPro, body.DownloadPro},
		{store.SettingDownloadPremium, body.DownloadPremium},
		{store.SettingAllowRegistration, body.AllowRegistration},
	}

	values := make(map[string]string, len(inputs))
	for _, in := range inputs {
		if in.val == nil {
			if store.IsBooleanSetting(in.key) {
				// Klien lama boleh tidak mengirim policy baru; nilai tersimpan dipertahankan.
				continue
			}
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid setting", Field: in.key, Detail: "Nilai wajib diisi."})
			return
		}
		if store.IsBooleanSetting(in.key) {
			v := *in.val
			if v != 0 && v != 1 {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid setting", Field: in.key, Detail: "Nilai harus 0 atau 1."})
				return
			}
			values[in.key] = strconv.Itoa(v)
			continue
		}
		if *in.val < 1 {
			detail := "Nilai tidak valid."
			if f, ok := flashFieldText[in.key]; ok {
				detail = f.Text
			}
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid setting",
				Field:  in.key,
				Detail: detail,
			})
			return
		}
		if in.key == store.SettingDurasiMaksimalKey && *in.val > 30 {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid setting",
				Field:  in.key,
				Detail: flashFieldText[store.SettingDurasiMaksimalKey].Text,
			})
			return
		}
		values[in.key] = strconv.Itoa(*in.val)
	}

	if body.TierTemplates != nil {
		addTpl := func(prefix string, p *tierTemplatePatch) bool {
			if p == nil {
				return true
			}
			checkRange := func(suffix string, v *int, minV, maxV int) bool {
				if v == nil {
					return true
				}
				if *v < minV || *v > maxV {
					writeJSON(w, http.StatusBadRequest, apiError{
						Error:  "invalid setting",
						Field:  "tier_templates." + prefix + "." + suffix,
						Detail: fmt.Sprintf("Nilai harus antara %d dan %d.", minV, maxV),
					})
					return false
				}
				values["tier_"+prefix+"_"+suffix] = strconv.Itoa(*v)
				return true
			}
			if !checkRange("key_days", p.KeyDays, 1, 30) ||
				!checkRange("daily_tracks", p.DailyTracks, 0, 1000) ||
				!checkRange("daily_mb", p.DailyMB, 0, 1024000) ||
				!checkRange("slots", p.Slots, 0, 64) ||
				!checkRange("vault_quota_gb", p.VaultQuotaGB, 0, 10000) {
				return false
			}
			if p.Unlimited != nil {
				if *p.Unlimited {
					values["tier_"+prefix+"_unlimited"] = "1"
				} else {
					values["tier_"+prefix+"_unlimited"] = "0"
				}
			}
			if p.BYOEnabled != nil {
				if *p.BYOEnabled {
					values["tier_"+prefix+"_byo_enabled"] = "1"
				} else {
					values["tier_"+prefix+"_byo_enabled"] = "0"
				}
			}
			return true
		}
		if !addTpl("free", body.TierTemplates.Free) ||
			!addTpl("pro", body.TierTemplates.Pro) ||
			!addTpl("premium", body.TierTemplates.Premium) {
			return
		}
	}

	if err := store.SetSettings(s.db, values); err != nil {
		slogWarn(r, err)
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "invalid setting",
			Detail: err.Error(),
		})
		return
	}
	store.Invalidate()
	writeJSON(w, http.StatusOK, s.settingsPayload())
}

// ---- statistik (/api/v1/stats) & event (/api/v1/events) -------------------

type apiChartPoint struct {
	Label string `json:"label"`
	Value int64  `json:"value"`
	Bar   int    `json:"bar"`
	Tone  string `json:"tone"`
	Today bool   `json:"today"`
}

type apiTopIP struct {
	ID     string `json:"id"`
	Full   string `json:"full"`
	Tracks int64  `json:"tracks"`
	Cap    int64  `json:"cap"`
	Pct    int    `json:"pct"`
	Tone   string `json:"tone"`
}

type apiR2StorageUsage struct {
	Configured   bool   `json:"configured"`
	Bucket       string `json:"bucket,omitempty"`
	ServerBytes  int64  `json:"server_bytes"`
	ServerTracks int64  `json:"server_tracks"`
	GlobalBytes  int64  `json:"global_bytes"`
	GlobalTracks int64  `json:"global_tracks"`
	VaultBytes   int64  `json:"vault_bytes"`
	VaultTracks  int64  `json:"vault_tracks"`
	BYOBytes     int64  `json:"byo_bytes"`
	BYOTracks    int64  `json:"byo_tracks"`
}

func (s *server) r2StorageUsage() (apiR2StorageUsage, error) {
	u, err := store.GetStorageUsage(s.db)
	if err != nil {
		return apiR2StorageUsage{}, err
	}
	configured := s.cfg.R2Configured()
	bucket := ""
	if configured {
		bucket = s.cfg.R2Bucket
	}
	return apiR2StorageUsage{
		Configured:   configured,
		Bucket:       bucket,
		ServerBytes:  u.GlobalBytes + u.VaultBytes,
		ServerTracks: u.GlobalTracks + u.VaultTracks,
		GlobalBytes:  u.GlobalBytes,
		GlobalTracks: u.GlobalTracks,
		VaultBytes:   u.VaultBytes,
		VaultTracks:  u.VaultTracks,
		BYOBytes:     u.BYOBytes,
		BYOTracks:    u.BYOTracks,
	}, nil
}

// handleAPIStats mengembalikan KPI ringkasan, seri 7 hari, dan IP paling aktif
// dari view model yang sama dengan halaman /admin.
func (s *server) handleAPIStats(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	v := s.views()
	p, err := v.ringkasan(r)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load stats"})
		return
	}
	r2Usage, err := s.r2StorageUsage()
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load storage usage"})
		return
	}
	vm := p.Ringkasan
	s.freshenStats(v.day(), &vm.BudgetUsed, &vm.TracksToday, &vm.UniqueIPs)
	vm.HasTraffic = vm.TracksToday > 0

	expired := vm.Total - vm.Aktif - vm.Dicabut
	if expired < 0 {
		expired = 0
	}

	series := make([]apiChartPoint, 0, len(vm.Series))
	for _, pt := range vm.Series {
		series = append(series, apiChartPoint{
			Label: pt.Label,
			Value: pt.Value,
			Bar:   pt.Bar,
			Tone:  pt.Tone,
			Today: pt.Today,
		})
	}
	topIPs := make([]apiTopIP, 0, len(vm.Top))
	for _, ip := range vm.Top {
		topIPs = append(topIPs, apiTopIP{
			ID:     ip.ID,
			Full:   ip.Full,
			Tracks: ip.Tracks,
			Cap:    ip.Cap,
			Pct:    ip.Pct,
			Tone:   ip.Tone,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"keys": map[string]int64{
			"total":   vm.Total,
			"active":  vm.Aktif,
			"revoked": vm.Dicabut,
			"expired": expired,
		},
		"today": map[string]any{
			"day":          v.day(),
			"tracks":       vm.TracksToday,
			"unique_ips":   vm.UniqueIPs,
			"budget_used":  vm.BudgetUsed,
			"budget_total": vm.BudgetTotal,
			"budget_pct":   pct(vm.BudgetUsed, vm.BudgetTotal),
		},
		"limits":      toAPILimits(vm.Limits),
		"series":      series,
		"peak":        vm.Peak,
		"has_traffic": vm.HasTraffic,
		"top_ips":     topIPs,
		"r2_storage":  r2Usage,
		"uptime":      uptimeText(s.now().Sub(s.startAt)),
	})
}

type apiEvent struct {
	ID     int64  `json:"id"`
	AtUnix int64  `json:"at_unix"`
	At     string `json:"at"`
	Kind   string `json:"kind"`
	Tone   string `json:"tone"`
	Detail string `json:"detail"`
	Actor  string `json:"actor,omitempty"`
}

// handleAPIEvents mengembalikan daftar event audit terbaru dengan label manusia
// (bukan kode mentah). Default 50 event, maksimal 200.
func (s *server) handleAPIEvents(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	limit := eventsLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid limit"})
			return
		}
		if n > 200 {
			n = 200
		}
		limit = n
	}

	events, err := store.RecentEvents(s.db, limit)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load events"})
		return
	}

	names := make(map[int64]string, 4)
	out := make([]apiEvent, 0, len(events))
	for _, e := range events {
		label, tone := eventLabel(e.Kind)
		detail := ""
		if e.Detail != nil {
			detail = *e.Detail
		}
		actor := ""
		if e.UserID != nil && (!strings.HasPrefix(e.Kind, "user_") || e.Kind == "user_delete") {
			name, ok := names[*e.UserID]
			if !ok {
				if u, err := store.UserByID(s.db, *e.UserID); err == nil {
					name = u.Username
				}
				names[*e.UserID] = name
			}
			actor = name
		}
		if e.Kind == "user_delete" {
			if target, savedActor, ok := parseDeleteAuditDetail(detail); ok {
				detail = target
				if actor == "" {
					actor = savedActor
				}
			}
		}
		if e.KeyID != nil && detail == "" {
			detail = fmt.Sprintf("key #%d", *e.KeyID)
		}
		if strings.HasPrefix(detail, "user #") {
			detail = ""
		}
		out = append(out, apiEvent{
			ID:     e.ID,
			AtUnix: e.At,
			At:     eventTime(e.At),
			Kind:   label,
			Tone:   tone,
			Detail: detail,
			Actor:  actor,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}
