package console

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/mailer"
	"github.com/efzynx/banksal/internal/store"
)

const (
	emailRequestMaxPerHour   = 5
	emailRequestIPMaxPerHour = 10
	resetRequestIPMaxPerHour = 10
	resetRequestEmailMax     = 3
	resetRequestEmailWindow  = 15 * time.Minute
)

func maskEmail(addr string) string {
	addr = strings.TrimSpace(addr)
	local, dom, ok := strings.Cut(addr, "@")
	if !ok || local == "" || dom == "" {
		return ""
	}
	r := []rune(local)
	if len(r) <= 2 {
		return string(r[0]) + "***@" + dom
	}
	return string(r[0]) + strings.Repeat("*", min(len(r)-2, 4)) + string(r[len(r)-1]) + "@" + dom
}

func (s *server) sendEmailOTP(ctx context.Context, purpose, to, recipientName, code string) error {
	if s.mail == nil {
		return errors.New("smtp not configured")
	}
	ttlMin := int(store.EmailCodeTTL / time.Minute)
	subject, textBody, htmlBody := mailer.BuildOTPEmail(purpose, recipientName, code, ttlMin)
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.mail.Send(sendCtx, mailer.Message{
		To:       to,
		Subject:  subject,
		TextBody: textBody,
		HTMLBody: htmlBody,
	})
}

func (s *server) beginEmailBind(w http.ResponseWriter, r *http.Request, u *store.User, email string) (int64, bool) {
	email = strings.TrimSpace(email)
	if s.mail == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "smtp_not_configured",
			Detail: trReq(r, "Email server (SMTP) is not configured by the admin yet, so emails cannot be verified.", "Server email (SMTP) belum dikonfigurasi oleh admin sehingga email belum dapat diverifikasi."),
		})
		return 0, false
	}
	if email == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Email address is required.", "Alamat email wajib diisi.")})
		return 0, false
	}
	if err := store.ValidateEmail(email); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Invalid email format.", "Format email tidak valid.")})
		return 0, false
	}
	if strings.EqualFold(email, u.Email) && u.EmailVerifiedAt > 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "already_verified", Field: "email", Detail: trReq(r, "This email is already verified on your account.", "Email ini sudah terverifikasi pada akun Anda.")})
		return 0, false
	}
	taken, err := store.VerifiedEmailTaken(s.db, email, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to check email"})
		return 0, false
	}
	if taken {
		writeJSON(w, http.StatusConflict, apiError{Error: "email_taken", Field: "email", Detail: trReq(r, "This email is already verified by another account.", "Email sudah diverifikasi oleh akun lain.")})
		return 0, false
	}

	userKey := "u:" + itoa64(u.ID)
	ipKey := "ip:" + s.clientIP(r)
	if ok, wait := s.emailReq.Allow(ipKey, emailRequestIPMaxPerHour, time.Hour); !ok {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many verification code requests. Try again later.", "Terlalu banyak permintaan kode verifikasi. Coba lagi nanti.")})
		return 0, false
	}
	if ok, wait := s.emailReq.Allow(userKey, emailRequestMaxPerHour, time.Hour); !ok {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many verification code requests for this account. Try again later.", "Terlalu banyak permintaan kode verifikasi untuk akun ini. Coba lagi nanti.")})
		return 0, false
	}

	if err := store.SetPendingEmail(s.db, u.ID, email); err != nil {
		if errors.Is(err, store.ErrEmailTaken) {
			writeJSON(w, http.StatusConflict, apiError{Error: "email_taken", Field: "email", Detail: trReq(r, "This email is already verified by another account.", "Email sudah diverifikasi oleh akun lain.")})
			return 0, false
		}
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Invalid email format.", "Format email tidak valid.")})
			return 0, false
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to set pending email"})
		return 0, false
	}
	code, exp, err := store.CreateEmailVerification(s.db, u.ID, store.PurposeVerifyEmail, email, s.now())
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create verification code"})
		return 0, false
	}
	if err := s.sendEmailOTP(r.Context(), store.PurposeVerifyEmail, email, u.DisplayName, code); err != nil {
		_ = store.ClearPendingEmail(s.db, u.ID, s.now())
		slogError(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{
			Error:  "email_send_failed",
			Detail: trReq(r, "Failed to send verification email. Check the server SMTP configuration.", "Gagal mengirim email verifikasi. Periksa konfigurasi SMTP server."),
		})
		return 0, false
	}
	return exp, true
}

// handleAPIMeEmailRequest mengirim OTP verifikasi ke alamat email yang ingin
// ditautkan/diganti (atau email yang belum terverifikasi pada akun saat ini).
func (s *server) handleAPIMeEmailRequest(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Email           string `json:"email"`
		CurrentPassword string `json:"current_password"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	target := strings.TrimSpace(body.Email)
	if target == "" {
		target = strings.TrimSpace(u.PendingEmail)
	}
	if target == "" {
		target = strings.TrimSpace(u.Email)
	}
	if u.EmailVerifiedAt > 0 && !strings.EqualFold(target, strings.TrimSpace(u.Email)) {
		if !s.verifyCurrentPasswordWithLimit(w, r, u, body.CurrentPassword) {
			return
		}
	}
	exp, ok := s.beginEmailBind(w, r, u, target)
	if !ok {
		return
	}
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"pending_email": target,
		"expires_at":    exp,
		"user":          s.apiUserFor(fresh),
	})
}

// handleAPIMeEmailConfirm memverifikasi kode OTP 6 digit dan mengaktifkan pending_email.
func (s *server) handleAPIMeEmailConfirm(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	key := "u:" + itoa64(u.ID)
	if wait := s.emailFail.Locked(key); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many invalid code attempts. Try again later.", "Terlalu banyak percobaan kode salah. Coba lagi nanti.")})
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	updated, err := store.ConfirmPendingEmail(s.db, u.ID, body.Code, s.now())
	if err != nil {
		switch {
		case errors.Is(err, store.ErrEmailCodeInvalid):
			s.emailFail.Failed(key)
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_code", Field: "code", Detail: trReq(r, "Verification code is invalid or expired.", "Kode verifikasi salah atau kedaluwarsa.")})
		case errors.Is(err, store.ErrEmailTaken):
			writeJSON(w, http.StatusConflict, apiError{Error: "email_taken", Detail: trReq(r, "This email is already verified by another account.", "Email sudah diverifikasi oleh akun lain.")})
		default:
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to verify email"})
		}
		return
	}
	s.emailFail.Reset(key)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": s.apiUserFor(updated),
	})
}

// handleAPIMeEmailPendingDelete membatalkan permintaan perubahan/verifikasi email.
func (s *server) handleAPIMeEmailPendingDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if err := store.ClearPendingEmail(s.db, u.ID, s.now()); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to cancel pending email"})
		return
	}
	fresh, err := store.UserByID(s.db, u.ID)
	if err != nil {
		fresh = u
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": s.apiUserFor(fresh),
	})
}

// handleAPIMePasswordCode mengirim kode OTP konfirmasi ganti kata sandi ke email terverifikasi user.
func (s *server) handleAPIMePasswordCode(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if s.mail == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "smtp_not_configured",
			Detail: trReq(r, "Email server (SMTP) is not configured by the admin.", "Server email (SMTP) belum dikonfigurasi oleh admin."),
		})
		return
	}
	if u.EmailVerifiedAt <= 0 || strings.TrimSpace(u.Email) == "" {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "email_not_verified",
			Detail: trReq(r, "Verify your email address first before requesting a confirmation code.", "Verifikasi alamat email Anda terlebih dahulu sebelum meminta kode konfirmasi."),
		})
		return
	}
	if ok, wait := s.emailReq.Allow("pwcode:"+itoa64(u.ID), emailRequestMaxPerHour, time.Hour); !ok {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many code requests. Try again later.", "Terlalu banyak permintaan kode. Coba lagi nanti.")})
		return
	}
	code, exp, err := store.CreateEmailVerification(s.db, u.ID, store.PurposeChangePassword, u.Email, s.now())
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to create code"})
		return
	}
	if err := s.sendEmailOTP(r.Context(), store.PurposeChangePassword, u.Email, u.DisplayName, code); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{
			Error:  "email_send_failed",
			Detail: trReq(r, "Failed to send confirmation code. Check the server SMTP configuration.", "Gagal mengirim kode konfirmasi. Periksa konfigurasi SMTP server."),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"expires_at":   exp,
		"email_masked": maskEmail(u.Email),
	})
}

// handleAPIPasswordResetRequest menerima permintaan lupa kata sandi (publik).
// Respons selalu netral (anti-enumerasi) baik email terdaftar maupun tidak.
func (s *server) handleAPIPasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	if s.mail == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "smtp_not_configured",
			Detail: trReq(r, "Password reset via email is not configured on this server.", "Layanan reset kata sandi via email belum dikonfigurasi pada server ini."),
		})
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.webOriginAllowed(origin) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "origin_not_allowed", Detail: trReq(r, "Origin is not allowed.", "Origin tidak diizinkan.")})
		return
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, apiError{Error: "unsupported_media_type", Detail: trReq(r, "Use Content-Type: application/json.", "Gunakan Content-Type: application/json.")})
		return
	}
	ip := s.clientIP(r)
	if ok, wait := s.resetReq.Allow("ip:"+ip, resetRequestIPMaxPerHour, time.Hour); !ok {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many password reset requests. Try again later.", "Terlalu banyak permintaan reset kata sandi. Coba lagi nanti.")})
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	email := strings.TrimSpace(body.Email)
	if email == "" || store.ValidateEmail(email) != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Invalid email format.", "Format email tidak valid.")})
		return
	}

	neutralMsg := trReq(r, "If this email is registered and verified, a reset code has been sent.", "Jika email terdaftar dan terverifikasi, kode reset telah dikirim.")
	// Batas per email dijawab netral 200 agar tidak membocorkan status registrasi.
	if ok, _ := s.resetReq.Allow("em:"+strings.ToLower(email), resetRequestEmailMax, resetRequestEmailWindow); !ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
		return
	}
	u, err := store.UserByVerifiedEmail(s.db, email)
	if err == nil && u.Active() {
		code, _, cerr := store.CreateEmailVerification(s.db, u.ID, store.PurposeResetPassword, u.Email, s.now())
		if cerr != nil {
			slogError(r, cerr)
		} else {
			// Kirim SMTP secara asinkron agar latensi respons tidak membocorkan
			// apakah alamat email terdaftar & terverifikasi.
			toEmail, dispName, otpCode := u.Email, u.DisplayName, code
			select {
			case s.resetMailSem <- struct{}{}:
				go func() {
					defer func() { <-s.resetMailSem }()
					if serr := s.sendEmailOTP(context.Background(), store.PurposeResetPassword, toEmail, dispName, otpCode); serr != nil {
						slog.Warn("console: kirim email reset sandi gagal", "err", serr.Error())
					}
				}()
			default:
				slog.Warn("console: antrean kirim email reset penuh, melewatkan pengiriman")
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
}

// handleAPIPasswordResetConfirm menyelesaikan reset kata sandi memakai OTP 6 digit
// dan segera mencabut semua sesi lama milik akun tersebut.
func (s *server) handleAPIPasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.webOriginAllowed(origin) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "origin_not_allowed", Detail: trReq(r, "Origin is not allowed.", "Origin tidak diizinkan.")})
		return
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, apiError{Error: "unsupported_media_type", Detail: trReq(r, "Use Content-Type: application/json.", "Gunakan Content-Type: application/json.")})
		return
	}
	ipKey := "ip:" + s.clientIP(r)
	if wait := s.resetFail.Locked(ipKey); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(max(wait/time.Second, 1))))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts", Detail: trReq(r, "Too many failed attempts. Try again later.", "Terlalu banyak percobaan gagal. Coba lagi nanti.")})
		return
	}
	var body struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeStrictAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	email := strings.TrimSpace(body.Email)
	if email == "" || store.ValidateEmail(email) != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid email", Field: "email", Detail: trReq(r, "Invalid email format.", "Format email tidak valid.")})
		return
	}
	if utf8.RuneCountInString(body.NewPassword) < store.MinPasswordLen {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: trReq(r, "Password must be at least 8 characters.", "Kata sandi minimal 8 karakter.")})
		return
	}
	u, err := store.UserByVerifiedEmail(s.db, email)
	if err != nil || !u.Active() {
		s.resetFail.Failed(ipKey)
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_code", Detail: trReq(r, "Email or reset code is invalid or expired.", "Email atau kode reset tidak valid atau kedaluwarsa.")})
		return
	}
	if err := store.ConsumeEmailVerification(s.db, u.ID, store.PurposeResetPassword, u.Email, body.Code, s.now()); err != nil {
		if errors.Is(err, store.ErrEmailCodeInvalid) {
			s.resetFail.Failed(ipKey)
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_code", Detail: trReq(r, "Email or reset code is invalid or expired.", "Email atau kode reset tidak valid atau kedaluwarsa.")})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to verify reset code"})
		return
	}
	if err := store.SetUserPassword(s.db, u.ID, body.NewPassword); err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid password", Field: "new_password", Detail: err.Error()})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to reset password"})
		return
	}
	s.resetFail.Reset(ipKey)
	s.pwFail.Reset(itoa64(u.ID))
	s.sess.DestroyUser(u.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
