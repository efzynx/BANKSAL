package console

import (
	"encoding/json"
	"net/http"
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

type apiSession struct {
	Authenticated bool      `json:"authenticated"`
	CSRF          string    `json:"csrf,omitempty"`
	User          *apiUser  `json:"user,omitempty"`
	Server        apiServer `json:"server"`
}

type apiUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Display  string `json:"display"`
	Role     string `json:"role"`
}

type apiServer struct {
	Version   string `json:"version"`
	Library   string `json:"library_mode"`
	Storage   string `json:"storage"`
	Dashboard string `json:"dashboard,omitempty"`
}

type apiError struct {
	Error  string `json:"error"`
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
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token")
			h.Set("Access-Control-Max-Age", "600")
			// Retry-After dibaca frontend saat 429 login supaya bisa menampilkan
			// hitung mundur, bukan angka karangan.
			h.Set("Access-Control-Expose-Headers", "Retry-After")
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
	sess, ok := s.apiIdentity(r)
	return s.sessionPayloadFor(sess, ok)
}

// sessionPayloadFor menyusun respons sesi dari sesi yang sudah diketahui.
// POST login memakai ini karena cookie baru belum ada di request yang sama.
func (s *server) sessionPayloadFor(sess auth.Session, ok bool) apiSession {
	out := apiSession{
		Server: apiServer{
			Version: Version,
			Library: s.cfg.LibraryMode,
			Storage: storageNameForAPI(s.cfg),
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
	out.User = &apiUser{ID: u.ID, Username: u.Username, Display: u.DisplayName, Role: string(u.Role)}
	out.Server.Dashboard = s.homePath(sess)
	return out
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

	u, err := store.UserByName(s.db, strings.TrimSpace(body.Username))
	if err != nil || u == nil || !u.Active() || !auth.VerifyPassword(u.PasswordHash, body.Password) {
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

// handleAPISessionDelete mengakhiri sesi.
func (s *server) handleAPISessionDelete(w http.ResponseWriter, r *http.Request) {
	s.sess.Destroy(w, r)
	writeJSON(w, http.StatusOK, apiSession{Authenticated: false, Server: apiServer{
		Version: Version, Library: s.cfg.LibraryMode, Storage: storageNameForAPI(s.cfg),
	}})
}

// storageNameForAPI mencetak sumber byte untuk ditampilkan frontend.
func storageNameForAPI(cfg *config.Config) string {
	if cfg.LibraryMode != config.LibraryLocal {
		return "upstream"
	}
	if cfg.R2Configured() {
		return "r2"
	}
	return "disk"
}
