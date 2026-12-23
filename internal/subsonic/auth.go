package subsonic

import (
	"crypto/md5"
	"crypto/subtle"
	"database/sql"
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
// Nilai boolean kedua (isAdmin) hanya true untuk App Password milik owner atau
// Bearer/apiKey yang memiliki scope "admin". Kata sandi utama web (argon2id)
// tidak pernah diterima di endpoint /rest/*.
func (s *Server) authenticate(params paramBag) (*store.User, bool, int, string) {
	apiKey := strings.TrimSpace(params.get("apiKey"))
	username := strings.TrimSpace(params.get("u"))
	token := strings.TrimSpace(params.get("t"))
	salt := params.get("s")
	password := params.get("p")

	hasUserAuth := username != "" || token != "" || salt != "" || password != ""
	if apiKey != "" && hasUserAuth {
		return nil, false, ErrConflictingAuth, "Multiple conflicting authentication mechanisms provided"
	}

	if apiKey != "" {
		tok, err := store.FindAPIToken(s.db, apiKey)
		if err != nil {
			return nil, false, ErrInvalidAPIKey, "Invalid API key"
		}
		if !tok.HasScope("player") && !tok.HasScope("admin") {
			return nil, false, ErrInvalidAPIKey, "Invalid API key"
		}
		u, err := store.UserByID(s.db, tok.UserID)
		if err != nil || !u.Active() {
			return nil, false, ErrInvalidAPIKey, "Invalid API key"
		}
		store.TouchAPIToken(s.db, tok.ID)
		return u, u.IsOwner() && tok.HasScope("admin"), 0, ""
	}

	if username == "" {
		return nil, false, ErrMissingParam, "Required parameter 'u' or 'apiKey' is missing"
	}
	if token != "" && password != "" {
		return nil, false, ErrConflictingAuth, "Provide either token/salt or password, not both"
	}
	if token == "" && password == "" {
		return nil, false, ErrMissingParam, "Required authentication parameter ('t'/'s' or 'p') is missing"
	}
	if token != "" && salt == "" {
		return nil, false, ErrMissingParam, "Required parameter 's' is missing"
	}

	subTok, err := store.GetSubsonicTokenByUsername(s.db, username)
	if err != nil {
		return nil, false, ErrWrongCredentials, "Wrong username or password"
	}
	encKey, err := s.encryptionKey()
	if err != nil {
		return nil, false, ErrGeneric, "Server encryption key is not configured"
	}
	secretBytes, err := openAndResealSubsonicSecret(s.db, encKey, subTok.UserID, subTok.SecretEnc)
	if err != nil {
		return nil, false, ErrWrongCredentials, "Wrong username or password"
	}
	secret := string(secretBytes)

	if token != "" {
		sum := md5.Sum([]byte(secret + salt))
		expected := hex.EncodeToString(sum[:])
		got := strings.ToLower(token)
		if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			return nil, false, ErrWrongCredentials, "Wrong username or password"
		}
	} else {
		plainPass, ok := decodeSubsonicPassword(password)
		if !ok {
			return nil, false, ErrWrongCredentials, "Wrong username or password"
		}
		if len(plainPass) != len(secret) || subtle.ConstantTimeCompare([]byte(plainPass), []byte(secret)) != 1 {
			return nil, false, ErrWrongCredentials, "Wrong username or password"
		}
	}

	u, err := store.UserByID(s.db, subTok.UserID)
	if err != nil || !u.Active() {
		return nil, false, ErrWrongCredentials, "Wrong username or password"
	}
	store.TouchSubsonicToken(s.db, subTok.UserID)
	return u, u.IsOwner(), 0, ""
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

func subsonicSecretAAD(userID int64) []byte {
	return []byte(fmt.Sprintf("user:%d:subsonic_secret", userID))
}

// openAndResealSubsonicSecret membuka App Password OpenSubsonic dengan AAD ID aktif;
// bila gagal dan akun berasal dari migrasi v10, mencoba AAD ID lama lalu me-reseal.
func openAndResealSubsonicSecret(db *sql.DB, encKey []byte, userID int64, ct []byte) ([]byte, error) {
	if plain, err := secretbox.Open(encKey, ct, subsonicSecretAAD(userID)); err == nil {
		return plain, nil
	} else if db == nil {
		return nil, err
	} else {
		oldID, ok, lerr := store.LegacyUserID(db, userID)
		if lerr != nil || !ok {
			return nil, err
		}
		plain, oerr := secretbox.Open(encKey, ct, subsonicSecretAAD(oldID))
		if oerr != nil {
			return nil, err
		}
		if resealed, serr := secretbox.Seal(encKey, plain, subsonicSecretAAD(userID)); serr == nil {
			_ = store.UpdateSubsonicTokenSecret(db, userID, resealed)
		}
		return plain, nil
	}
}

func resealLegacySubsonicSecrets(db *sql.DB, encKey []byte) {
	remaps, err := store.ListUserIDRemaps(db)
	if err != nil || len(remaps) == 0 {
		return
	}
	for _, rm := range remaps {
		tok, err := store.GetSubsonicTokenByUser(db, rm.NewID)
		if err != nil {
			continue
		}
		_, _ = openAndResealSubsonicSecret(db, encKey, tok.UserID, tok.SecretEnc)
	}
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

func (s *Server) handleGetUser(w http.ResponseWriter, _ *http.Request, params paramBag, u *store.User, isAdmin bool) {
	reqUser := strings.TrimSpace(params.get("username"))
	if reqUser != "" && !strings.EqualFold(reqUser, u.Username) && !isAdmin {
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
	st, err := store.LoadSettings(s.db, s.cfg)
	var targetTier store.TierDef
	if err != nil {
		st = store.DefaultSettings
		st.DownloadFree = 0
		st.StreamFree = 0
		targetTier = store.TierDef{CanStream: false, CanDownload: false}
	} else {
		targetTier = store.ResolveTier(s.db, st, target.Tier)
	}
	targetIsAdmin := (target.ID == u.ID && isAdmin) || (target.ID != u.ID && target.IsOwner())
	resp := s.okResponse()
	resp.User = &UserInfo{
		Username:          target.Username,
		ScrobblingEnabled: true,
		AdminRole:         targetIsAdmin,
		SettingsRole:      targetIsAdmin,
		DownloadRole:      targetIsAdmin || targetTier.CanDownload,
		UploadRole:        false,
		PlaylistRole:      true,
		CoverArtRole:      false,
		CommentRole:       false,
		PodcastRole:       false,
		StreamRole:        targetIsAdmin || targetTier.CanStream,
		JukeboxRole:       false,
		ShareRole:         false,
		Folders:           []int{folderAll, folderGlobal, folderPersonal},
	}
	s.writeOK(w, params, resp)
}
