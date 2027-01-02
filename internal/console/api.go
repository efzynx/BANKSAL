package console

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/store"
)

// ---- API JSON untuk frontend SPA (fase migrasi) ---------------------------
//
// Konsol SSR tetap jalan apa adanya. Endpoint di sini adalah fondasi frontend
// baru: autentikasi lewat cookie sesi yang sama, CSRF lewat header
// X-CSRF-Token, dan CORS hanya untuk origin yang didaftarkan di
// BANKSAL_WEB_ORIGINS (frontend di-host terpisah).
//
// Aturan yang dipegang: endpoint API tidak pernah merender HTML, tidak pernah
// mengembalikan 302, dan pesan error tidak membocorkan data (username sama).

type apiSessionAccount struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Display   string `json:"display"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Role      string `json:"role"`
	Tier      string `json:"tier"`
	TierName  string `json:"tier_name,omitempty"`
	TierColor string `json:"tier_color,omitempty"`
	Active    bool   `json:"active"`
}

type apiSession struct {
	Authenticated bool                `json:"authenticated"`
	CSRF          string              `json:"csrf,omitempty"`
	User          *apiUser            `json:"user,omitempty"`
	Accounts      []apiSessionAccount `json:"accounts,omitempty"`
	Server        apiServer           `json:"server"`
}

type apiUser struct {
	ID                int64  `json:"id"`
	Username          string `json:"username"`
	Display           string `json:"display"`
	Bio               string `json:"bio"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	PendingEmail      string `json:"pending_email,omitempty"`
	AvatarURL         string `json:"avatar_url,omitempty"`
	Role              string `json:"role"`
	Tier              string `json:"tier"`
	TierName          string `json:"tier_name,omitempty"`
	TierColor         string `json:"tier_color,omitempty"`
	TierSource        string `json:"tier_source,omitempty"`
	CanStream         bool   `json:"can_stream"`
	CanDownload       bool   `json:"can_download"`
	StorageQuotaBytes int64  `json:"storage_quota_bytes"`
	StorageUsedBytes  int64  `json:"storage_used_bytes"`
	BYOStorageEnabled bool   `json:"byo_storage_enabled"`
	BYOActive         bool   `json:"byo_active"`
	BYOPurchased      bool   `json:"byo_purchased"`
	BYOPurchasedAt    int64  `json:"byo_purchased_at,omitempty"`
	BYOSource         string `json:"byo_source,omitempty"`
}

// apiUserFor menyusun payload user + kapabilitas tier sesuai kebijakan admin.
func (s *server) apiUserFor(u *store.User) *apiUser {
	return s.apiUserForAccess(u, u.IsOwner())
}

// apiUserForAccess sama seperti apiUserFor namun menerima status hak admin yang
// sudah disesuaikan dengan scope Bearer token (mis. token player milik owner).
func (s *server) apiUserForAccess(u *store.User, isAdmin bool) *apiUser {
	if u == nil {
		return nil
	}
	st := s.settings()
	tierDef := store.ResolveTier(s.db, st, u.Tier)
	avatarURL := ""
	if u.AvatarUpdatedAt > 0 {
		avatarURL = "/api/v1/users/" + strconv.FormatInt(u.ID, 10) + "/avatar?v=" + strconv.FormatInt(u.AvatarUpdatedAt, 10)
	}
	return &apiUser{
		ID:                u.ID,
		Username:          u.Username,
		Display:           u.DisplayName,
		Bio:               u.Bio,
		Email:             u.Email,
		EmailVerified:     u.EmailVerifiedAt > 0,
		PendingEmail:      u.PendingEmail,
		AvatarURL:         avatarURL,
		Role:              string(u.Role),
		Tier:              string(u.Tier),
		TierName:          tierDef.Name,
		TierColor:         tierDef.BadgeColor,
		TierSource:        u.TierSource,
		CanStream:         isAdmin || tierDef.CanStream,
		CanDownload:       isAdmin || tierDef.CanDownload,
		StorageQuotaBytes: u.StorageQuotaBytes,
		StorageUsedBytes:  u.StorageUsedBytes,
		BYOStorageEnabled: u.BYOStorageEnabled || u.BYOPurchasedAt > 0 || u.IsOwner(),
		BYOActive:         u.BYOActive(s.now().Unix()),
		BYOPurchased:      u.BYOPurchasedAt > 0,
		BYOPurchasedAt:    u.BYOPurchasedAt,
		BYOSource:         u.BYOSource(tierDef.BYOEnabled, s.now().Unix()),
	}
}

type apiServer struct {
	Version          string `json:"version"`
	Library          string `json:"library_mode"`
	Storage          string `json:"storage"`
	Dashboard        string `json:"dashboard,omitempty"`
	RegistrationOpen bool   `json:"registration_open"`
	EmailConfigured  bool   `json:"email_configured"`
	BillingEnabled   bool   `json:"billing_enabled"`
}

type apiError struct {
	Error  string `json:"error"`
	Field  string `json:"field,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// apiCORS menambahkan header CORS untuk origin yang diizinkan. Preflight
// dijawab 204; origin asing tidak mendapat header apa pun (browser yang
// menolak, bukan server yang berpura-pura).
func (s *server) apiCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && s.webOriginAllowed(origin) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token, Accept-Language, X-Banksal-Client")
			h.Set("Access-Control-Max-Age", "600")
			// Retry-After dipakai saat 429 login; Content-Length dan Content-Type
			// dipakai frontend saat menghitung progres unduhan offline PWA.
			h.Set("Access-Control-Expose-Headers", "Retry-After, Content-Length, Content-Type")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// webOriginAllowed mencocokkan Origin persis dengan BANKSAL_WEB_ORIGINS.
func (s *server) webOriginAllowed(origin string) bool {
	for _, allowed := range s.cfg.WebOrigins {
		if strings.EqualFold(strings.TrimSpace(allowed), origin) {
			return true
		}
	}
	return false
}

// apiIdentity mengambil identitas sesi tanpa menulis respons.
func (s *server) apiIdentity(r *http.Request) (auth.Session, bool) {
	if sess, ok := auth.FromContext(r.Context()); ok {
		return sess, true
	}
	return s.sess.Get(r)
}

// handleAPISessionGet melaporkan status sesi + token CSRF untuk permintaan
// mutasi berikutnya. 200 selalu, dengan authenticated=false bila belum masuk.
func (s *server) handleAPISessionGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sessionPayload(r))
}

// sessionPayload menyusun respons sesi dari request (GET).
func (s *server) sessionPayload(r *http.Request) apiSession {
	if sess, ok := s.apiIdentity(r); ok {
		return s.sessionPayloadFor(sess, true)
	}
	if rec, ok := s.sess.GetRecoverable(r); ok {
		return s.recoverableSessionPayload(rec)
	}
	return s.sessionPayloadFor(auth.Session{}, false)
}

func (s *server) recoverableSessionPayload(sess auth.Session) apiSession {
	out := s.sessionPayloadFor(auth.Session{}, false)
	st := s.settings()
	accounts := make([]apiSessionAccount, 0, len(sess.Accounts))
	seen := make(map[int64]bool, len(sess.Accounts))
	for _, slot := range sess.Accounts {
		uid := slot.Who.UserID
		if uid <= 0 || seen[uid] {
			continue
		}
		acctUser, err := store.UserByID(s.db, uid)
		if err != nil || !acctUser.Active() {
			continue
		}
		seen[uid] = true
		tierDef := store.ResolveTier(s.db, st, acctUser.Tier)
		accounts = append(accounts, apiSessionAccount{
			ID:        acctUser.ID,
			Username:  acctUser.Username,
			Display:   acctUser.DisplayName,
			AvatarURL: s.apiUserFor(acctUser).AvatarURL,
			Role:      string(acctUser.Role),
			Tier:      string(acctUser.Tier),
			TierName:  tierDef.Name,
			TierColor: tierDef.BadgeColor,
			Active:    false,
		})
	}
	if len(accounts) > 0 {
		out.CSRF = sess.CSRF
		out.Accounts = accounts
	}
	return out
}

// sessionPayloadFor menyusun respons sesi dari sesi yang sudah diketahui.
// POST login memakai ini karena cookie baru belum ada di request yang sama.
func (s *server) sessionPayloadFor(sess auth.Session, ok bool) apiSession {
	out := apiSession{
		Server: apiServer{
			Version:          Version,
			Library:          config.LibraryLocal,
			Storage:          storageNameForAPI(s.cfg),
			RegistrationOpen: s.registrationOpen(),
			EmailConfigured:  s.mail != nil,
			BillingEnabled:   s.billing != nil && s.billing.Enabled(),
		},
	}
	if !ok {
		return out
	}
	u, err := store.UserByID(s.db, sess.Identity.UserID)
	if err != nil || !u.Active() {
		return out
	}
	out.Authenticated = true
	out.CSRF = sess.CSRF
	out.User = s.apiUserFor(u)
	out.Server.Dashboard = s.homePath(sess)
	st := s.settings()
	accounts := make([]apiSessionAccount, 0, max(1, len(sess.Accounts)))
	seen := make(map[int64]bool, len(sess.Accounts))
	if len(sess.Accounts) == 0 {
		tierDef := store.ResolveTier(s.db, st, u.Tier)
		accounts = append(accounts, apiSessionAccount{
			ID:        u.ID,
			Username:  u.Username,
			Display:   u.DisplayName,
			AvatarURL: out.User.AvatarURL,
			Role:      string(u.Role),
			Tier:      string(u.Tier),
			TierName:  tierDef.Name,
			TierColor: tierDef.BadgeColor,
			Active:    true,
		})
	} else {
		for _, slot := range sess.Accounts {
			uid := slot.Who.UserID
			if uid <= 0 || seen[uid] {
				continue
			}
			var acctUser *store.User
			if uid == u.ID {
				acctUser = u
			} else {
				var gerr error
				acctUser, gerr = store.UserByID(s.db, uid)
				if gerr != nil || !acctUser.Active() {
					continue
				}
			}
			seen[uid] = true
			tierDef := store.ResolveTier(s.db, st, acctUser.Tier)
			avatarURL := ""
			if acctUser.AvatarUpdatedAt > 0 {
				avatarURL = "/api/v1/users/" + strconv.FormatInt(acctUser.ID, 10) + "/avatar?v=" + strconv.FormatInt(acctUser.AvatarUpdatedAt, 10)
			}
			accounts = append(accounts, apiSessionAccount{
				ID:        acctUser.ID,
				Username:  acctUser.Username,
				Display:   acctUser.DisplayName,
				AvatarURL: avatarURL,
				Role:      string(acctUser.Role),
				Tier:      string(acctUser.Tier),
				TierName:  tierDef.Name,
				TierColor: tierDef.BadgeColor,
				Active:    uid == u.ID,
			})
		}
	}
	out.Accounts = accounts
	return out
}

// handleAPISessionAddAccount menambahkan akun terverifikasi baru ke sesi browser
// aktif tanpa menghapus akun sebelumnya (khusus cookie sesi + CSRF).
func (s *server) handleAPISessionAddAccount(w http.ResponseWriter, r *http.Request) {
	if isBearerRequest(r) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "cookie_session_required", Detail: trReq(r, "Multi-account switching is only available in browser sessions.", "Multi-akun hanya tersedia untuk sesi browser.")})
		return
	}
	curSess, ok := s.sess.Get(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized", Detail: trReq(r, "No active session. Please sign in first.", "Sesi belum aktif. Silakan masuk terlebih dahulu.")})
		return
	}
	if !apiCheckCSRF(r, curSess) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
		return
	}
	ip := s.clientIP(r)
	if wait := s.login.Locked(ip); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(wait/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts"})
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	u, ok := s.loginAttempt(w, r, strings.TrimSpace(body.Username), body.Password)
	if !ok {
		s.login.Failed(ip)
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "invalid credentials", Detail: trReq(r, "Incorrect username or password.", "Username atau kata sandi salah.")})
		return
	}
	s.login.Reset(ip)
	nextSess, err := s.sess.AddOrSwitchAccount(w, r, curSess.Token, auth.Identity{
		UserID:   u.ID,
		Username: u.Username,
		Role:     string(u.Role),
	})
	if err != nil {
		if errors.Is(err, auth.ErrSessionAccountLimit) {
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
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	_ = store.TouchUserLogin(s.db, u.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.sessionPayloadFor(nextSess, true))
}

// handleAPISessionSwitch mengganti akun aktif pada sesi browser saat ini.
func (s *server) handleAPISessionSwitch(w http.ResponseWriter, r *http.Request) {
	if isBearerRequest(r) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "cookie_session_required", Detail: trReq(r, "Multi-account switching is only available in browser sessions.", "Multi-akun hanya tersedia untuk sesi browser.")})
		return
	}
	curSess, ok := s.sess.Get(r)
	if !ok {
		curSess, ok = s.sess.GetRecoverable(r)
	}
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	if !apiCheckCSRF(r, curSess) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
		return
	}
	var body struct {
		UserID int64 `json:"user_id"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil || body.UserID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid user_id"})
		return
	}
	target, err := store.UserByID(s.db, body.UserID)
	if err != nil || !target.Active() {
		nextSess, hasMore, rerr := s.sess.RemoveAccount(w, r, curSess.Token, body.UserID)
		if rerr != nil {
			if errors.Is(rerr, auth.ErrSessionAccountNotFound) {
				writeJSON(w, http.StatusNotFound, apiError{Error: "account_not_in_session", Detail: trReq(r, "This account is not signed in to this session.", "Akun belum masuk pada sesi ini.")})
				return
			}
			if errors.Is(rerr, auth.ErrSessionNotFound) {
				writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
				return
			}
			slogError(r, rerr)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to switch account"})
			return
		}
		if !hasMore {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "account_unavailable", Detail: trReq(r, "This account is no longer active.", "Akun tidak lagi aktif.")})
			return
		}
		payload := s.recoverableSessionPayload(nextSess)
		if nextSess.Identity.UserID > 0 {
			payload = s.sessionPayloadFor(nextSess, true)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "account_unavailable",
			"detail":  trReq(r, "This account has been disabled or deleted.", "Akun sudah dinonaktifkan atau dihapus."),
			"session": payload,
		})
		return
	}
	nextSess, err := s.sess.SwitchAccount(w, r, curSess.Token, body.UserID)
	if err != nil {
		if errors.Is(err, auth.ErrSessionAccountNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "account_not_in_session", Detail: trReq(r, "This account is not signed in to this session.", "Akun belum masuk pada sesi ini.")})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.sessionPayloadFor(nextSess, true))
}

// handleAPISessionAccountDelete mengeluarkan satu akun dari sesi browser aktif.
func (s *server) handleAPISessionAccountDelete(w http.ResponseWriter, r *http.Request) {
	if isBearerRequest(r) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "cookie_session_required"})
		return
	}
	curSess, ok := s.sess.Get(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	if !apiCheckCSRF(r, curSess) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
		return
	}
	userID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || userID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid user_id"})
		return
	}
	nextSess, hasMore, err := s.sess.RemoveAccount(w, r, curSess.Token, userID)
	if err != nil {
		if errors.Is(err, auth.ErrSessionAccountNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "account_not_in_session"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !hasMore {
		writeJSON(w, http.StatusOK, apiSession{Authenticated: false, Server: apiServer{
			Version:          Version,
			Library:          config.LibraryLocal,
			Storage:          storageNameForAPI(s.cfg),
			RegistrationOpen: s.registrationOpen(),
			EmailConfigured:  s.mail != nil,
			BillingEnabled:   s.billing != nil && s.billing.Enabled(),
		}})
		return
	}
	writeJSON(w, http.StatusOK, s.sessionPayloadFor(nextSess, true))
}

// handleAPISessionPost menukar username+kata sandi dengan sesi. Rate limit
// login per IP dipakai bersama dengan form SSR.
func (s *server) handleAPISessionPost(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if wait := s.login.Locked(ip); wait > 0 {
		w.Header().Set("Retry-After", itoa64(int64(wait/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "too many attempts"})
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}

	u, ok := s.loginAttempt(w, r, strings.TrimSpace(body.Username), body.Password)
	if !ok {
		// Satu pesan untuk semua kegagalan: username tidak dikenal, akun
		// nonaktif, dan sandi salah tidak dibedakan.
		s.login.Failed(ip)
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "invalid credentials"})
		return
	}

	s.login.Reset(ip)
	sess := s.sess.NewSessionFor(w, r, auth.Identity{
		UserID:   u.ID,
		Username: u.Username,
		Role:     string(u.Role),
	})
	_ = store.TouchUserLogin(s.db, u.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.sessionPayloadFor(sess, true))
}

// handleAPISessionDelete mengakhiri sesi cookie dan mencabut Bearer token aktif bila ada.
func (s *server) handleAPISessionDelete(w http.ResponseWriter, r *http.Request) {
	if rawAuth := strings.TrimSpace(r.Header.Get("Authorization")); len(rawAuth) > 7 && strings.EqualFold(rawAuth[:7], "Bearer ") {
		plain := strings.TrimSpace(rawAuth[7:])
		if tok, err := store.FindAPIToken(s.db, plain); err == nil {
			if rerr := store.RevokeAPIToken(s.db, tok.UserID, tok.ID); rerr != nil && !errors.Is(rerr, store.ErrTokenNotFound) {
				slogError(r, rerr)
				writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to revoke token"})
				return
			}
		} else if !errors.Is(err, store.ErrTokenNotFound) {
			slogError(r, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to revoke token"})
			return
		}
	}
	s.sess.Destroy(w, r)
	writeJSON(w, http.StatusOK, apiSession{Authenticated: false, Server: apiServer{
		Version:          Version,
		Library:          config.LibraryLocal,
		Storage:          storageNameForAPI(s.cfg),
		RegistrationOpen: s.registrationOpen(),
		EmailConfigured:  s.mail != nil,
		BillingEnabled:   s.billing != nil && s.billing.Enabled(),
	}})
}

// storageNameForAPI mencetak sumber byte untuk ditampilkan frontend.
func storageNameForAPI(cfg *config.Config) string {
	if cfg != nil && cfg.R2Configured() {
		return "r2"
	}
	return "disk"
}

// ---- middleware & helper API JSON -----------------------------------------

// apiMaxJSONBytes membatasi ukuran badan JSON yang diterima endpoint API.
const apiMaxJSONBytes int64 = 64 << 10

type apiAuthHandler func(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User)

type apiTokenCtxKey struct{}

func apiTokenFromContext(ctx context.Context) *store.APIToken {
	tok, _ := ctx.Value(apiTokenCtxKey{}).(*store.APIToken)
	return tok
}

// hasAdminAccess melaporkan apakah pemanggil berperan owner melalui sesi browser konsol.
// Token API Bearer tidak lagi diizinkan mengakses endpoint admin.
func hasAdminAccess(r *http.Request, u *store.User) bool {
	if !u.IsOwner() {
		return false
	}
	if apiTokenFromContext(r.Context()) != nil || isBearerRequest(r) {
		return false
	}
	return true
}

// apiPlayerGET mewajibkan sesi aktif atau Bearer token dengan scope "player"
// untuk endpoint katalog, playback, lirik, playlist, favorit, riwayat, statistik,
// dan pembacaan read-only profil/kuota Vault.
func (s *server) apiPlayerGET(h apiAuthHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, u, tok, ok := s.apiAuthenticate(w, r)
		if !ok {
			return
		}
		if tok != nil {
			if !tok.HasScope("player") {
				writeJSON(w, http.StatusForbidden, apiError{
					Error:  "insufficient scope",
					Detail: trReq(r, "This token does not have permission to access player endpoints.", "Token ini tidak memiliki izin untuk mengakses endpoint player."),
				})
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), apiTokenCtxKey{}, tok))
		}
		h(w, r, sess, u)
	})
}

// apiPlayerMutate mewajibkan sesi aktif (+ CSRF untuk cookie) atau Bearer token
// (scope "player").
func (s *server) apiPlayerMutate(h apiAuthHandler) http.Handler {
	return s.apiPlayerGET(func(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
		if !isBearerRequest(r) && !apiCheckCSRF(r, sess) {
			writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
			return
		}
		h(w, r, sess, u)
	})
}

// apiAccountGET mewajibkan sesi cookie aktif atau Bearer token dengan scope
// "player" atau "account" untuk membaca/mengelola profil dan Vault pribadi.
// Operasi sensitif (ganti sandi, email terverifikasi, username) tetap memvalidasi
// kata sandi/OTP di handler, sedangkan manajemen key, token, BYO R2, dan admin
// dibatasi khusus sesi browser konsol.
func (s *server) apiAccountGET(h apiAuthHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, u, tok, ok := s.apiAuthenticate(w, r)
		if !ok {
			return
		}
		if tok != nil {
			if !tok.HasScope("player") && !tok.HasScope("account") {
				writeJSON(w, http.StatusForbidden, apiError{
					Error:  "insufficient scope",
					Detail: trReq(r, "This token does not have permission to access account data.", "Token ini tidak memiliki izin untuk mengakses data akun."),
				})
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), apiTokenCtxKey{}, tok))
		}
		h(w, r, sess, u)
	})
}

// apiAccountMutate mewajibkan sesi cookie (+ CSRF) atau Bearer token berscope
// "player" atau "account".
func (s *server) apiAccountMutate(h apiAuthHandler) http.Handler {
	return s.apiAccountGET(func(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
		if !isBearerRequest(r) && !apiCheckCSRF(r, sess) {
			writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
			return
		}
		h(w, r, sess, u)
	})
}

// apiUserGET mewajibkan sesi cookie browser aktif. Token API Bearer (termasuk
// token lama dengan scope "admin") ditolak agar manajemen key, token, dan BYO R2
// hanya dapat dilakukan lewat web console.
func (s *server) apiUserGET(h apiAuthHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, u, tok, ok := s.apiAuthenticate(w, r)
		if !ok {
			return
		}
		if tok != nil || isBearerRequest(r) {
			writeJSON(w, http.StatusForbidden, apiError{
				Error:  "cookie_session_required",
				Detail: trReq(r, "This endpoint is only accessible from a browser session in the web console.", "Endpoint ini hanya dapat diakses melalui sesi browser di web console."),
			})
			return
		}
		h(w, r, sess, u)
	})
}

// apiUserMutate mewajibkan sesi cookie aktif + header X-CSRF-Token.
func (s *server) apiUserMutate(h apiAuthHandler) http.Handler {
	return s.apiUserGET(func(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
		if !apiCheckCSRF(r, sess) {
			writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
			return
		}
		h(w, r, sess, u)
	})
}

// apiOwnerGET mewajibkan sesi cookie browser aktif berperan owner. Token API
// Bearer (termasuk token lama dengan scope "admin") selalu ditolak.
func (s *server) apiOwnerGET(h apiAuthHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, u, tok, ok := s.apiAuthenticate(w, r)
		if !ok {
			return
		}
		if !u.IsOwner() {
			slogWarn(r, errNotOwner)
			writeJSON(w, http.StatusForbidden, apiError{Error: "forbidden"})
			return
		}
		if tok != nil || isBearerRequest(r) {
			writeJSON(w, http.StatusForbidden, apiError{
				Error:  "cookie_session_required",
				Detail: trReq(r, "Admin access is only available from a browser session in the web console.", "Akses admin hanya tersedia melalui sesi browser di web console."),
			})
			return
		}
		h(w, r, sess, u)
	})
}

// apiOwnerMutate mewajibkan sesi cookie aktif berperan owner + header X-CSRF-Token.
func (s *server) apiOwnerMutate(h apiAuthHandler) http.Handler {
	return s.apiOwnerGET(func(w http.ResponseWriter, r *http.Request, sess auth.Session, u *store.User) {
		if !apiCheckCSRF(r, sess) {
			writeJSON(w, http.StatusForbidden, apiError{Error: "invalid csrf token"})
			return
		}
		h(w, r, sess, u)
	})
}

// isBearerRequest melaporkan apakah request membawa header Authorization: Bearer.
func isBearerRequest(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Authorization"))), "bearer ")
}

// apiAuthenticate memeriksa Bearer token (untuk klien native Rust) atau cookie
// sesi, lalu memverifikasi status aktif akun di DB. Gagal selalu 401 JSON.
func (s *server) apiAuthenticate(w http.ResponseWriter, r *http.Request) (auth.Session, *store.User, *store.APIToken, bool) {
	if rawAuth := strings.TrimSpace(r.Header.Get("Authorization")); len(rawAuth) > 7 && strings.EqualFold(rawAuth[:7], "Bearer ") {
		plain := strings.TrimSpace(rawAuth[7:])
		tok, err := store.FindAPIToken(s.db, plain)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
			return auth.Session{}, nil, nil, false
		}
		u, err := store.UserByID(s.db, tok.UserID)
		if err != nil || !u.Active() {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
			return auth.Session{}, nil, nil, false
		}
		store.TouchAPIToken(s.db, tok.ID)
		return auth.Session{
			Identity: auth.Identity{
				UserID:   u.ID,
				Username: u.Username,
				Role:     string(u.Role),
			},
		}, u, tok, true
	}

	sess, ok := s.apiIdentity(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return auth.Session{}, nil, nil, false
	}
	u, err := store.UserByID(s.db, sess.Identity.UserID)
	if err != nil || !u.Active() {
		s.sess.Destroy(w, r)
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return auth.Session{}, nil, nil, false
	}
	return sess, u, nil, true
}

// apiCheckCSRF membandingkan header X-CSRF-Token dengan token milik sesi secara
// constant time.
func apiCheckCSRF(r *http.Request, sess auth.Session) bool {
	if sess.CSRF == "" {
		return false
	}
	got := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) == 1
}

// decodeAPIJSON membaca badan JSON dengan batas ukuran. Mengembalikan error
// bila badan bukan JSON sah atau melebihi batas.
func decodeAPIJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, apiMaxJSONBytes))
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return err
		}
		return err
	}
	return nil
}

// decodeStrictAPIJSON membaca satu objek JSON ketat: menolak field tidak dikenal
// dan menolak token tambahan di belakang objek.
func decodeStrictAPIJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, apiMaxJSONBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

// views membuat helper view model dengan jam milik server (konsisten dengan test).
func (s *server) views() *views {
	return &views{db: s.db, cfg: s.cfg, now: s.now()}
}

// homePath returns the default app path per role: owner to /app/admin, member to /app/profile.
func (s *server) homePath(sess auth.Session) string {
	if sess.IsOwner() {
		return "/app/admin"
	}
	return "/app/profile"
}

// loginAttempt memverifikasi satu percobaan login dan mengembalikan akun yang
// lolos (nil, false bila gagal). Username yang tidak ada tetap melewati satu
// verifikasi argon2id terhadap hash tiruan agar waktu respons seragam.
func (s *server) loginAttempt(_ http.ResponseWriter, _ *http.Request, username, password string) (*store.User, bool) {
	u, err := store.UserByName(s.db, username)
	if err != nil || u == nil || !u.Active() {
		auth.VerifyPassword(s.dummyPHC, password)
		return nil, false
	}
	if !auth.VerifyPassword(u.PasswordHash, password) {
		return nil, false
	}
	return u, true
}

// freshenBudget menaikkan angka pemakaian ke snapshot limits bila snapshot
// lebih baru (tidak pernah menjumlahkan: keduanya total hari itu).
func (s *server) freshenBudget(day string, dst *int64) {
	if dst == nil {
		return
	}
	if used := s.budgetUsed(day); used > *dst {
		*dst = used
	}
}

// freshenStats menyegarkan budget, jumlah track, dan jumlah IP unik hari ini
// dari snapshot memori limits agar dashboard tidak tertinggal menunggu flusher 5 dtk.
func (s *server) freshenStats(day string, budget, tracks, uniqueIPs *int64) {
	if s.lim == nil {
		return
	}
	snap := s.lim.Snapshot()
	if snap.Day != day {
		return
	}
	if budget != nil && snap.GlobalBytes > *budget {
		*budget = snap.GlobalBytes
	}
	if tracks != nil && snap.TotalTracks > *tracks {
		*tracks = snap.TotalTracks
	}
	if uniqueIPs != nil && int64(snap.PerIPCount) > *uniqueIPs {
		*uniqueIPs = int64(snap.PerIPCount)
	}
}

// itoa64 memformat id akun untuk kunci rate limit.
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }
