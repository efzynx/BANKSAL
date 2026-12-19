package console

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

const avatarMaxBytes = 1 << 20 // 1 MiB

// handleAPIMeProfileGet mengembalikan profil akun aktif.
func (s *server) handleAPIMeProfileGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserFor(u)})
}

// handleAPIMeProfilePatch memperbarui display_name, bio, dan email.
func (s *server) handleAPIMeProfilePatch(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		DisplayName *string `json:"display_name"`
		Bio         *string `json:"bio"`
		Email       *string `json:"email"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	display := u.DisplayName
	bio := u.Bio
	email := u.Email
	if body.DisplayName != nil {
		display = *body.DisplayName
	}
	if body.Bio != nil {
		bio = *body.Bio
	}
	if body.Email != nil {
		email = *body.Email
	}
	if err := store.UpdateUserProfile(s.db, u.ID, display, bio, email); err != nil {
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
	writeJSON(w, http.StatusOK, map[string]any{"user": s.apiUserFor(fresh)})
}

// handleAPIMePasswordChange mengganti kata sandi dengan verifikasi sandi lama.
func (s *server) handleAPIMePasswordChange(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if body.CurrentPassword == "" || !auth.VerifyPassword(u.PasswordHash, body.CurrentPassword) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "invalid current password", Field: "current_password", Detail: "Kata sandi saat ini tidak cocok."})
		return
	}
	if err := store.UpdateUserPassword(s.db, u.ID, body.NewPassword); err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update password"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func detectAvatarMime(data []byte, headerType string) string {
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
	if strings.HasPrefix(headerType, "image/jpeg") || strings.HasPrefix(headerType, "image/png") || strings.HasPrefix(headerType, "image/webp") {
		return strings.TrimSpace(strings.Split(headerType, ";")[0])
	}
	return ""
}

// handleAPIMeAvatarPut menyimpan avatar (raw body, maksimal 1 MiB).
func (s *server) handleAPIMeAvatarPut(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	limited := http.MaxBytesReader(w, r.Body, avatarMaxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "avatar too large", Detail: "Ukuran avatar maksimal 1 MB."})
		return
	}
	if len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "empty avatar"})
		return
	}
	if len(data) > avatarMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "avatar too large", Detail: "Ukuran avatar maksimal 1 MB."})
		return
	}
	mime := detectAvatarMime(data, r.Header.Get("Content-Type"))
	if mime == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unsupported image", Detail: "Avatar harus JPEG, PNG, atau WebP."})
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
// lewat setelan allow_registration). Langsung membuat sesi setelah berhasil.
func (s *server) handleAPIRegister(w http.ResponseWriter, r *http.Request) {
	if s.settings().AllowRegistration == 0 {
		writeJSON(w, http.StatusForbidden, apiError{Error: "registration_disabled", Detail: "Pendaftaran akun sedang ditutup."})
		return
	}
	ip := s.clientIP(r)
	if wait := s.login.Locked(ip); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(wait/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: "Terlalu banyak percobaan. Coba lagi nanti."})
		return
	}
	var body struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	username := strings.TrimSpace(body.Username)
	email := strings.TrimSpace(body.Email)
	if email != "" && (len(email) > store.MaxEmailLen || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n")) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: "Format email tidak valid."})
		return
	}
	display := strings.TrimSpace(body.DisplayName)
	if display == "" {
		display = username
	}
	u, err := store.CreateUser(s.db, store.CreateUserInput{
		Username:    username,
		DisplayName: display,
		Password:    body.Password,
		Role:        store.RoleMember,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUserExists):
			s.login.Failed(ip)
			writeJSON(w, http.StatusConflict, apiError{Error: "username_taken", Field: "username", Detail: "Username sudah dipakai."})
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
	sess := s.sess.NewSessionFor(w, r, auth.Identity{
		UserID:   u.ID,
		Username: u.Username,
		Role:     string(u.Role),
	})
	_ = store.TouchUserLogin(s.db, u.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, s.sessionPayloadFor(sess, true))
}
