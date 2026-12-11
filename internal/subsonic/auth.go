package subsonic

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/store"
)

// authenticate memverifikasi permintaan OpenSubsonic melalui tiga jalur sah:
//  1. Ekstensi apiKey (OpenSubsonic apiKeyAuthentication v1: token bks_pat_*)
//  2. Token MD5 Subsonic (u + t + s, dengan t = md5(appPassword + s))
//  3. Password langsung atau hex-encoded (u + p / p=enc:<hex>) terhadap App Password
//
// Kata sandi utama web (argon2id) tidak pernah diterima di endpoint /rest/*;
// pengguna harus membuat Subsonic App Password khusus atau API token native.
func (s *Server) authenticate(params paramBag) (*store.User, int, string) {
	apiKey := strings.TrimSpace(params.get("apiKey"))
	username := strings.TrimSpace(params.get("u"))
	token := strings.TrimSpace(params.get("t"))
	salt := params.get("s")
	password := params.get("p")

	hasUserAuth := username != "" || token != "" || salt != "" || password != ""
	if apiKey != "" && hasUserAuth {
		return nil, ErrConflictingAuth, "Multiple conflicting authentication mechanisms provided"
	}

	if apiKey != "" {
		tok, err := store.FindAPIToken(s.db, apiKey)
		if err != nil {
			return nil, ErrInvalidAPIKey, "Invalid API key"
		}
		u, err := store.UserByID(s.db, tok.UserID)
		if err != nil || !u.Active() {
			return nil, ErrInvalidAPIKey, "Invalid API key"
		}
		store.TouchAPIToken(s.db, tok.ID)
		return u, 0, ""
	}

	if username == "" {
		return nil, ErrMissingParam, "Required parameter 'u' or 'apiKey' is missing"
	}
	if token != "" && password != "" {
		return nil, ErrConflictingAuth, "Provide either token/salt or password, not both"
	}
	if token == "" && password == "" {
		return nil, ErrMissingParam, "Required authentication parameter ('t'/'s' or 'p') is missing"
	}
	if token != "" && salt == "" {
		return nil, ErrMissingParam, "Required parameter 's' is missing"
	}

	subTok, err := store.GetSubsonicTokenByUsername(s.db, username)
	if err != nil {
		return nil, ErrWrongCredentials, "Wrong username or password"
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		return nil, ErrGeneric, "Server encryption key is not configured"
	}
	aad := []byte(fmt.Sprintf("user:%d:subsonic_secret", subTok.UserID))
	secretBytes, err := secretbox.Open(encKey, subTok.SecretEnc, aad)
	if err != nil {
		return nil, ErrWrongCredentials, "Wrong username or password"
	}
	secret := string(secretBytes)

	if token != "" {
		sum := md5.Sum([]byte(secret + salt))
		expected := hex.EncodeToString(sum[:])
		got := strings.ToLower(token)
		if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			return nil, ErrWrongCredentials, "Wrong username or password"
		}
	} else {
		plainPass, ok := decodeSubsonicPassword(password)
		if !ok {
			return nil, ErrWrongCredentials, "Wrong username or password"
		}
		if len(plainPass) != len(secret) || subtle.ConstantTimeCompare([]byte(plainPass), []byte(secret)) != 1 {
			return nil, ErrWrongCredentials, "Wrong username or password"
		}
	}

	u, err := store.UserByID(s.db, subTok.UserID)
	if err != nil || !u.Active() {
		return nil, ErrWrongCredentials, "Wrong username or password"
	}
	store.TouchSubsonicToken(s.db, subTok.UserID)
	return u, 0, ""
}

func decodeSubsonicPassword(raw string) (string, bool) {
	if strings.HasPrefix(raw, "enc:") {
		b, err := hex.DecodeString(strings.TrimPrefix(raw, "enc:"))
		if err != nil {
			return "", false
		}
		return string(b), true
	}
	return raw, true
}

func (s *Server) encryptionKey() ([]byte, error) {
	if s.cfg == nil || strings.TrimSpace(s.cfg.EncryptionKey) == "" {
		return nil, errors.New("subsonic: encryption key kosong")
	}
	return secretbox.ParseKey(s.cfg.EncryptionKey)
}

// ---- Endpoint Sistem & Auth -----------------------------------------------

func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request, params paramBag, _ *store.User) {
	s.writeOK(w, params, s.okResponse())
}

func (s *Server) handleGetLicense(w http.ResponseWriter, _ *http.Request, params paramBag, _ *store.User) {
	resp := s.okResponse()
	resp.License = &License{Valid: true}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetOpenSubsonicExtensions(w http.ResponseWriter, _ *http.Request, params paramBag, _ *store.User) {
	resp := s.okResponse()
	resp.OpenSubsonicExtensions = []OpenSubsonicExtension{
		{Name: "apiKeyAuthentication", Versions: []int{1}},
		{Name: "formPost", Versions: []int{1}},
		{Name: "songLyrics", Versions: []int{1}},
	}
	s.writeOK(w, params, resp)
}

func (s *Server) handleTokenInfo(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	resp := s.okResponse()
	resp.TokenInfo = &TokenInfo{Username: u.Username}
	s.writeOK(w, params, resp)
}

func (s *Server) handleGetUser(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User) {
	reqUser := strings.TrimSpace(params.get("username"))
	if reqUser != "" && !strings.EqualFold(reqUser, u.Username) && !u.IsOwner() {
		s.writeError(w, params, ErrNotAuthorized, "User is not authorized to view other accounts")
		return
	}
	target := u
	if reqUser != "" && !strings.EqualFold(reqUser, u.Username) {
		found, err := store.UserByName(s.db, reqUser)
		if err != nil {
			s.writeError(w, params, ErrNotFound, "User not found")
			return
		}
		target = found
	}
	resp := s.okResponse()
	resp.User = &UserInfo{
		Username:          target.Username,
		ScrobblingEnabled: true,
		AdminRole:         target.IsOwner(),
		SettingsRole:      target.IsOwner(),
		DownloadRole:      true,
		UploadRole:        false,
		PlaylistRole:      true,
		CoverArtRole:      false,
		CommentRole:       false,
		PodcastRole:       false,
		StreamRole:        true,
		JukeboxRole:       false,
		ShareRole:         false,
		Folders:           []int{folderAll, folderGlobal, folderPersonal},
	}
	s.writeOK(w, params, resp)
}
