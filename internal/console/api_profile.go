package console

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

const (
	avatarMaxBytes      = 1 << 20 // 1 MiB
	registerMaxPerHour  = 5
	usernameCheckPerMin = 60
)

// handleAPIMeUsernameCheck memeriksa ketersediaan username untuk akun aktif
// (debounce live check saat pengguna mengetik username baru).
func (s *server) handleAPIMeUsernameCheck(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if ok, wait := s.userCheck.Allow("u:"+itoa64(u.ID), usernameCheckPerMin, time.Minute); !ok {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many username checks. Please wait a moment.", "Terlalu banyak pengecekan username. Tunggu sebentar.")})
		return
	}
	raw := r.URL.Query().Get("username")
	clean, available, valid, reason, err := store.UsernameAvailable(s.db, raw, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check username"})
		return
	}
	unchanged := valid && clean == u.Username
	writeJSON(w, http.StatusOK, map[string]any{
		"username":  clean,
		"valid":     valid,
		"available": available,
		"unchanged": unchanged,
		"reason":    reason,
	})
}

// handleAPIMeUsernamePatch mengganti username akun aktif dengan konfirmasi
// kata sandi saat ini. User ID acak tetap permanen sebagai kredensial utama.
func (s *server) handleAPIMeUsernamePatch(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Username        string `json:"username"`
		CurrentPassword string `json:"current_password"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if !s.verifyCurrentPasswordWithLimit(w, r, u, body.CurrentPassword) {
		return
	}
	if _, err := store.UpdateUsername(s.db, u.ID, body.Username); err != nil {
		switch {
		case errors.Is(err, store.ErrUserExists):
			writeJSON(w, http.StatusConflict, apiError{Error: "username_taken", Field: "username", Detail: trReq(r, "Username is already taken.", "Username sudah dipakai.")})
		case errors.Is(err, store.ErrInvalid):
			msg := strings.TrimPrefix(err.Error(), store.ErrInvalid.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_username", Field: "username", Detail: msg})
		default:
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update username"})
		}
		return
	}
	s.pwFail.Reset(itoa64(u.ID))
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": s.apiUserFor(fresh),
	})
}

// handleAPIMeProfileGet mengembalikan profil akun aktif dengan kapabilitas tier
// yang mengikuti scope token Bearer (jika ada).
func (s *server) handleAPIMeProfileGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserForAccess(u, hasAdminAccess(r, u))})
}

// handleAPIMeProfilePatch memperbarui display_name dan bio. Perubahan atau
// penghapusan email yang sudah terverifikasi wajib menyertakan kata sandi saat
// ini, dan alamat email baru selalu melewati verifikasi OTP terlebih dahulu.
func (s *server) handleAPIMeProfilePatch(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		DisplayName     *string `json:"display_name"`
		Bio             *string `json:"bio"`
		Email           *string `json:"email"`
		CurrentPassword string  `json:"current_password"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	display := u.DisplayName
	bio := u.Bio
	if body.DisplayName != nil {
		display = *body.DisplayName
	}
	if body.Bio != nil {
		bio = *body.Bio
	}

	nextEmail := u.Email
	emailChanged := false
	clearingEmail := false
	if body.Email != nil {
		trimmed := strings.TrimSpace(*body.Email)
		if !strings.EqualFold(trimmed, strings.TrimSpace(u.Email)) {
			if trimmed == "" {
				nextEmail = ""
				clearingEmail = true
			} else {
				emailChanged = true
				nextEmail = trimmed
			}
		}
	}

	if u.EmailVerifiedAt > 0 && (emailChanged || clearingEmail) {
		if !s.verifyCurrentPasswordWithLimit(w, r, u, body.CurrentPassword) {
			return
		}
	}

	if emailChanged {
		trimmedDisplay := strings.TrimSpace(display)
		if trimmedDisplay == "" || utf8.RuneCountInString(trimmedDisplay) > store.MaxDisplayLen {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid profile", Field: "display_name", Detail: trReq(r, "Display name is required (max 60 characters).", "Nama tampilan wajib diisi (maksimal 60 karakter).")})
			return
		}
		if utf8.RuneCountInString(strings.TrimSpace(bio)) > store.MaxBioLen {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid profile", Field: "bio", Detail: trReq(r, "Bio must be at most 300 characters.", "Bio maksimal 300 karakter.")})
			return
		}
		exp, ok := s.beginEmailBind(w, r, u, nextEmail)
		if !ok {
			return
		}
		if err := store.UpdateUserProfile(s.db, u.ID, display, bio, u.Email); err != nil {
			if errors.Is(err, store.ErrInvalid) {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid profile", Detail: err.Error()})
				return
			}
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update profile"})
			return
		}
		fresh, err := store.UserByID(s.db, u.ID)
		if err != nil {
			fresh = u
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"user":              s.apiUserFor(fresh),
			"verification_sent": true,
			"pending_email":     nextEmail,
			"expires_at":        exp,
		})
		return
	}

	if err := store.UpdateUserProfile(s.db, u.ID, display, bio, nextEmail); err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid profile", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update profile"})
		return
	}
	if clearingEmail {
		if err := store.ClearUserEmail(s.db, u.ID, s.now()); err != nil {
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to clear email"})
			return
		}
	}
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserFor(fresh)})
}

// verifyCurrentPasswordWithLimit memverifikasi kata sandi saat ini dengan
// rate-limit lockout per akun (dipakai ganti sandi & ubah/hapus email terverifikasi).
func (s *server) verifyCurrentPasswordWithLimit(w http.ResponseWriter, r *http.Request, u *store.User, current string) bool {
	pwKey := itoa64(u.ID)
	if wait := s.pwFail.Locked(pwKey); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many incorrect password attempts. Try again later.", "Terlalu banyak percobaan kata sandi salah. Coba lagi nanti.")})
		return false
	}
	if current == "" || !auth.VerifyPassword(u.PasswordHash, current) {
		s.pwFail.Failed(pwKey)
		writeJSON(w, http.StatusForbidden, apiError{Error: "invalid current password", Field: "current_password", Detail: trReq(r, "Current password is incorrect.", "Kata sandi saat ini tidak cocok.")})
		return false
	}
	return true
}

// handleAPIMePasswordChange mengganti kata sandi dengan verifikasi sandi lama,
// validasi sandi baru sebelum mengonsumsi OTP email (bila email sudah diverifikasi
// dan SMTP aktif), serta pencabutan seluruh sesi & token API native lama.
func (s *server) handleAPIMePasswordChange(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	pwKey := itoa64(u.ID)
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
		Code            string `json:"code"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if !s.verifyCurrentPasswordWithLimit(w, r, u, body.CurrentPassword) {
		return
	}
	// Validasi panjang sandi baru sebelum membakar kode OTP sekali pakai.
	if utf8.RuneCountInString(body.NewPassword) < store.MinPasswordLen {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: trReq(r, "Password must be at least 8 characters.", "Kata sandi minimal 8 karakter.")})
		return
	}
	if u.EmailVerifiedAt > 0 && s.mail != nil {
		if strings.TrimSpace(body.Code) == "" {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "code_required",
				Field:  "code",
				Detail: trReq(r, "Enter the 6-digit confirmation code sent to your email.", "Masukkan kode konfirmasi 6 digit yang dikirim ke email Anda."),
			})
			return
		}
		if err := store.ConsumeEmailVerification(s.db, u.ID, store.PurposeChangePassword, u.Email, body.Code, s.now()); err != nil {
			if errors.Is(err, store.ErrEmailCodeInvalid) {
				s.pwFail.Failed(pwKey)
				writeJSON(w, http.StatusBadRequest, apiError{
					Error:  "invalid_code",
					Field:  "code",
					Detail: trReq(r, "Confirmation code is invalid or expired.", "Kode konfirmasi salah atau kedaluwarsa."),
				})
				return
			}
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to verify code"})
			return
		}
	}
	isBearer := isBearerRequest(r)
	out := map[string]any{"ok": true}
	if isBearer {
		reqTok := apiTokenFromContext(r.Context())
		if reqTok == nil {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
			return
		}
		plain, err := store.SetUserPasswordAndRotateToken(s.db, u.ID, body.NewPassword, reqTok.Name, reqTok.Scopes)
		if err != nil {
			if errors.Is(err, store.ErrInvalid) {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: err.Error()})
				return
			}
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update password"})
			return
		}
		s.pwFail.Reset(pwKey)
		s.sess.DestroyUser(u.ID)
		out["token"] = plain
	} else {
		if err := store.SetUserPassword(s.db, u.ID, body.NewPassword); err != nil {
			if errors.Is(err, store.ErrInvalid) {
				writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: err.Error()})
				return
			}
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update password"})
			return
		}
		s.pwFail.Reset(pwKey)
		s.sess.DestroyUser(u.ID)
		freshSess := s.sess.NewSessionFor(w, r, auth.Identity{
			UserID:   u.ID,
			Username: u.Username,
			Role:     string(u.Role),
		})
		out["csrf"] = freshSess.CSRF
	}
	writeJSON(w, http.StatusOK, out)
}

func detectAvatarMime(data []byte) string {
	sniff := http.DetectContentType(data)
	for _, allowed := range []string{"image/jpeg", "image/png", "image/webp"} {
		if sniff == allowed {
			return allowed
		}
	}
	// Sebagian implementasi DetectContentType belum mengenali WebP.
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	return ""
}

// handleAPIMeAvatarPut menyimpan avatar (raw body, maksimal 1 MiB).
func (s *server) handleAPIMeAvatarPut(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	limited := http.MaxBytesReader(w, r.Body, avatarMaxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "avatar too large", Detail: trReq(r, "Maximum avatar size is 1 MB.", "Ukuran avatar maksimal 1 MB.")})
		return
	}
	if len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "empty avatar"})
		return
	}
	if len(data) > avatarMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "avatar too large", Detail: trReq(r, "Maximum avatar size is 1 MB.", "Ukuran avatar maksimal 1 MB.")})
		return
	}
	mime := detectAvatarMime(data)
	if mime == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unsupported image", Detail: trReq(r, "Avatar must be JPEG, PNG, or WebP.", "Avatar harus JPEG, PNG, atau WebP.")})
		return
	}
	if err := store.SetUserAvatar(s.db, u.ID, mime, data); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to save avatar"})
		return
	}
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserFor(fresh)})
}

// handleAPIMeAvatarDelete menghapus avatar akun.
func (s *server) handleAPIMeAvatarDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if err := store.DeleteUserAvatar(s.db, u.ID); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete avatar"})
		return
	}
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserFor(fresh)})
}

// handleAPIUserAvatarGet menyajikan bytes avatar user (publik untuk <img>).
func (s *server) handleAPIUserAvatarGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	mime, data, updated, err := store.GetUserAvatar(s.db, id)
	if err != nil || len(data) == 0 || mime == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("ETag", "\""+strconv.FormatInt(updated, 10)+"\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleAPIRegister mendaftarkan akun member baru (publik, bisa ditutup admin
// lewat setelan allow_registration). Selalu fail-closed saat status gagal dibaca,
// menolak origin browser tak terdaftar, mewajibkan JSON ketat, dan membatasi laju per IP.
func (s *server) handleAPIRegister(w http.ResponseWriter, r *http.Request) {
	st, err := store.LoadSettings(s.db, s.cfg)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "service_unavailable", Detail: trReq(r, "Failed to check registration status.", "Gagal memeriksa status pendaftaran.")})
		return
	}
	if st.AllowRegistration == 0 {
		writeJSON(w, http.StatusForbidden, apiError{Error: "registration_disabled", Detail: trReq(r, "Account registration is currently closed.", "Pendaftaran akun sedang ditutup.")})
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.webOriginAllowed(origin) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "origin_not_allowed", Detail: trReq(r, "Origin is not allowed for registration.", "Origin tidak diizinkan untuk pendaftaran.")})
		return
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, apiError{Error: "unsupported_media_type", Detail: trReq(r, "Use Content-Type: application/json.", "Gunakan Content-Type: application/json.")})
		return
	}
	ip := s.clientIP(r)
	if wait := s.login.Locked(ip); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(wait/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many attempts. Try again later.", "Terlalu banyak percobaan. Coba lagi nanti.")})
		return
	}
	if ok, wait := s.reg.Allow(ip, registerMaxPerHour, time.Hour); !ok {
		w.Header().Set("Retry-After", itoa64(int64(wait/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many registration attempts. Try again later.", "Terlalu banyak percobaan pendaftaran. Coba lagi nanti.")})
		return
	}
	var body struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		AddAccount  bool   `json:"add_account"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	var existingSess auth.Session
	if body.AddAccount {
		if isBearerRequest(r) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "cookie_session_required", Detail: trReq(r, "Multi-account switching is only available in browser sessions.", "Multi-akun hanya tersedia untuk sesi browser.")})
			return
		}
		var ok bool
		existingSess, ok = s.sess.Get(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized", Detail: trReq(r, "No active session.", "Sesi belum aktif.")})
			return
		}
		if !apiCheckCSRF(r, existingSess) {
			writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
			return
		}
		if len(existingSess.Accounts) >= auth.MaxSessionAccounts {
			writeJSON(w, http.StatusConflict, apiError{
				Error: "account_limit_reached",
				Detail: trReq(
					r,
					"At most "+strconv.Itoa(auth.MaxSessionAccounts)+" accounts can be signed in within one browser session.",
					"Maksimal "+strconv.Itoa(auth.MaxSessionAccounts)+" akun tersimpan dalam satu sesi browser.",
				),
			})
			return
		}
	}
	username := strings.TrimSpace(body.Username)
	email := strings.TrimSpace(body.Email)
	if err := store.ValidateEmail(email); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Invalid email format.", "Format email tidak valid.")})
		return
	}
	display := strings.TrimSpace(body.DisplayName)
	if display == "" {
		display = username
	}
	defTier, terr := store.DefaultTier(s.db)
	if terr != nil || defTier == nil {
		fallback := store.ResolveTier(s.db, s.settings(), store.TierFree)
		defTier = &fallback
	}
	defQuotaBytes := int64(defTier.VaultQuotaGB) * (1 << 30)
	defBYO := defTier.BYOEnabled
	u, err := store.CreateUser(s.db, store.CreateUserInput{
		Username:          username,
		DisplayName:       display,
		Password:          body.Password,
		Role:              store.RoleMember,
		Tier:              store.Tier(defTier.Slug),
		StorageQuotaBytes: &defQuotaBytes,
		BYOStorageEnabled: &defBYO,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUserExists):
			s.login.Failed(ip)
			writeJSON(w, http.StatusConflict, apiError{Error: "username_taken", Field: "username", Detail: trReq(r, "Username is already taken.", "Username sudah dipakai.")})
		case errors.Is(err, store.ErrInvalid):
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid registration", Detail: err.Error()})
		default:
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to register"})
		}
		return
	}
	if email != "" {
		if err := store.UpdateUserProfile(s.db, u.ID, u.DisplayName, "", email); err != nil {
			slogError(r, err)
		} else if fresh, ferr := store.UserByID(s.db, u.ID); ferr == nil {
			u = fresh
		}
	}
	var sess auth.Session
	if body.AddAccount {
		var aerr error
		sess, aerr = s.sess.AddOrSwitchAccount(w, r, existingSess.Token, auth.Identity{
			UserID:   u.ID,
			Username: u.Username,
			Role:     string(u.Role),
		})
		if aerr != nil {
			if errors.Is(aerr, auth.ErrSessionAccountLimit) {
				if _, derr := store.DeleteUserPermanent(s.db, u.ID, nil); derr != nil {
					slogError(r, derr)
				}
				writeJSON(w, http.StatusConflict, apiError{
					Error: "account_limit_reached",
					Detail: trReq(
						r,
						"At most "+strconv.Itoa(auth.MaxSessionAccounts)+" accounts can be signed in within one browser session.",
						"Maksimal "+strconv.Itoa(auth.MaxSessionAccounts)+" akun tersimpan dalam satu sesi browser.",
					),
				})
				return
			}
			if errors.Is(aerr, auth.ErrSessionNotFound) {
				sess = s.sess.NewSessionFor(w, r, auth.Identity{
					UserID:   u.ID,
					Username: u.Username,
					Role:     string(u.Role),
				})
			} else {
				if _, derr := store.DeleteUserPermanent(s.db, u.ID, nil); derr != nil {
					slogError(r, derr)
				}
				slogError(r, aerr)
				writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to attach account"})
				return
			}
		}
	} else {
		sess = s.sess.NewSessionFor(w, r, auth.Identity{
			UserID:   u.ID,
			Username: u.Username,
			Role:     string(u.Role),
		})
	}
	_ = store.TouchUserLogin(s.db, u.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, s.sessionPayloadFor(sess, true))
}
