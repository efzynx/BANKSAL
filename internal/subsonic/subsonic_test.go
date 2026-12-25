package subsonic_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/subsonic"
)

type fakeStore struct {
	presignPrefix string
	files         map[string][]byte
}

func (f *fakeStore) Open(_ context.Context, path string, _ int64) (io.ReadSeekCloser, error) {
	b, ok := f.files[path]
	if !ok {
		return nil, storage.ErrNotExist
	}
	return nopReadSeekCloser{bytes.NewReader(b)}, nil
}

func (f *fakeStore) Presign(_ context.Context, path string, _ time.Duration) (string, bool, error) {
	if f.presignPrefix == "" {
		return "", false, nil
	}
	return f.presignPrefix + path, true, nil
}

func (f *fakeStore) Head(_ context.Context, path string) (int64, error) {
	b, ok := f.files[path]
	if !ok {
		return 0, storage.ErrNotExist
	}
	return int64(len(b)), nil
}

func (f *fakeStore) Put(_ context.Context, path string, r io.Reader, _ int64, _, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.files[path] = b
	return nil
}

type nopReadSeekCloser struct{ *bytes.Reader }

func (nopReadSeekCloser) Close() error { return nil }

type testEnv struct {
	db          *sql.DB
	handler     http.Handler
	encKey      []byte
	owner       *store.User
	alice       *store.User
	bob         *store.User
	ownerPass   string
	alicePass   string
	bobPass     string
	aliceAPIKey string
	mainStore   *fakeStore
	byoStore    *fakeStore
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "subsonic.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	keyHex, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	encKey, err := secretbox.ParseKey(keyHex)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}

	owner, err := store.CreateUser(db, store.CreateUserInput{
		Username: "owner", Password: "owner-web-password-123", Role: store.RoleOwner,
	})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	alice, err := store.CreateUser(db, store.CreateUserInput{
		Username: "alice", Password: "alice-web-password-123", Role: store.RoleMember,
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := store.CreateUser(db, store.CreateUserInput{
		Username: "bob", Password: "bob-web-password-123", Role: store.RoleMember,
	})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	setSubPass := func(u *store.User, appPass string) {
		aad := []byte(fmt.Sprintf("user:%d:subsonic_secret", u.ID))
		ct, err := secretbox.Seal(encKey, []byte(appPass), aad)
		if err != nil {
			t.Fatalf("seal subsonic pass: %v", err)
		}
		if err := store.UpsertSubsonicToken(db, u.ID, u.Username, ct); err != nil {
			t.Fatalf("upsert subsonic token: %v", err)
		}
	}
	ownerPass := "sub-owner-secret-01"
	alicePass := "sub-alice-secret-02"
	bobPass := "sub-bob-secret-03"
	setSubPass(owner, ownerPass)
	setSubPass(alice, alicePass)
	setSubPass(bob, bobPass)

	_, aliceAPIKey, err := store.CreateAPIToken(db, alice.ID, "Symfonium", "player")
	if err != nil {
		t.Fatalf("create api token: %v", err)
	}

	mainStore := &fakeStore{
		presignPrefix: "https://main-r2.example.com/",
		files:         map[string][]byte{},
	}
	byoStore := &fakeStore{
		presignPrefix: "https://alice-byo-r2.example.com/",
		files:         map[string][]byte{},
	}

	cfg := &config.Config{
		EncryptionKey:     keyHex,
		PresignTTLSeconds: 600,
	}
	h := subsonic.New(db, cfg, subsonic.Options{
		Version: "2.0.0-test",
		ResolveStore: func(_ *store.User, tr *store.Track) (storage.Store, error) {
			if tr.StorageID != nil && *tr.StorageID != "" {
				return byoStore, nil
			}
			return mainStore, nil
		},
	})

	return &testEnv{
		db:          db,
		handler:     h,
		encKey:      encKey,
		owner:       owner,
		alice:       alice,
		bob:         bob,
		ownerPass:   ownerPass,
		alicePass:   alicePass,
		bobPass:     bobPass,
		aliceAPIKey: aliceAPIKey,
		mainStore:   mainStore,
		byoStore:    byoStore,
	}
}

func (e *testEnv) authTokenParams(username, appPass string) url.Values {
	salt := "banksalsalt"
	sum := md5.Sum([]byte(appPass + salt))
	v := url.Values{}
	v.Set("u", username)
	v.Set("t", hex.EncodeToString(sum[:]))
	v.Set("s", salt)
	v.Set("v", "1.16.1")
	v.Set("c", "symfonium-test")
	v.Set("f", "json")
	return v
}

func (e *testEnv) getJSON(t *testing.T, endpoint string, q url.Values) subsonic.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/rest/"+endpoint+"?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: expected HTTP 200, got %d (%s)", endpoint, rec.Code, rec.Body.String())
	}
	var wrap struct {
		R subsonic.Response `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wrap); err != nil {
		t.Fatalf("%s: invalid json: %v\nbody=%s", endpoint, err, rec.Body.String())
	}
	return wrap.R
}

func mustInsertCover(t *testing.T, db *sql.DB, content string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	if err := store.UpsertCover(db, store.Cover{
		Hash: hash,
		Mime: "image/jpeg",
		Data: []byte(content),
	}); err != nil {
		t.Fatalf("upsert cover: %v", err)
	}
	return hash
}

func mustInsertTrack(t *testing.T, db *sql.DB, tr store.Track) store.Track {
	t.Helper()
	if tr.ID == "" {
		id, err := store.NewTrackID()
		if err != nil {
			t.Fatalf("new track id: %v", err)
		}
		tr.ID = id
	}
	if _, err := store.UpsertTrack(db, tr); err != nil {
		t.Fatalf("upsert track %s: %v", tr.Title, err)
	}
	return tr
}

func TestOpenSubsonicAuthAndFormats(t *testing.T) {
	env := newTestEnv(t)

	// 1. getOpenSubsonicExtensions (JSON & XML, dengan .view)
	r := env.getJSON(t, "getOpenSubsonicExtensions.view", url.Values{"f": {"json"}})
	if r.Status != "ok" || !r.OpenSubsonic || r.Type != "BANKSAL" {
		t.Fatalf("unexpected extensions response: %+v", r)
	}
	if len(r.OpenSubsonicExtensions) < 3 {
		t.Fatalf("expected >=3 extensions, got %+v", r.OpenSubsonicExtensions)
	}

	// XML default format
	xmlReq := httptest.NewRequest(http.MethodGet, "/rest/ping.view?"+func() string {
		q := env.authTokenParams("alice", env.alicePass)
		q.Del("f")
		return q.Encode()
	}(), nil)
	xmlRec := httptest.NewRecorder()
	env.handler.ServeHTTP(xmlRec, xmlReq)
	if !strings.Contains(xmlRec.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("expected xml content-type, got %q", xmlRec.Header().Get("Content-Type"))
	}
	var xmlResp subsonic.Response
	if err := xml.Unmarshal(xmlRec.Body.Bytes(), &xmlResp); err != nil {
		t.Fatalf("invalid xml: %v\nbody=%s", err, xmlRec.Body.String())
	}
	if xmlResp.Status != "ok" || !xmlResp.OpenSubsonic || xmlResp.ServerVersion != "2.0.0-test" {
		t.Fatalf("unexpected xml ping: %+v", xmlResp)
	}

	// 2. Auth via POST formPost (u + p=enc:<hex>)
	form := url.Values{}
	form.Set("u", "alice")
	form.Set("p", "enc:"+hex.EncodeToString([]byte(env.alicePass)))
	form.Set("f", "json")
	postReq := httptest.NewRequest(http.MethodPost, "/rest/getLicense", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRec := httptest.NewRecorder()
	env.handler.ServeHTTP(postRec, postReq)
	var licWrap struct {
		R subsonic.Response `json:"subsonic-response"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &licWrap); err != nil || licWrap.R.Status != "ok" || licWrap.R.License == nil || !licWrap.R.License.Valid {
		t.Fatalf("expected valid license via POST form, got %s", postRec.Body.String())
	}

	// 3. Auth via OpenSubsonic apiKey + tokenInfo + getUser
	apiQ := url.Values{"apiKey": {env.aliceAPIKey}, "f": {"json"}}
	ti := env.getJSON(t, "tokenInfo", apiQ)
	if ti.Status != "ok" || ti.TokenInfo == nil || ti.TokenInfo.Username != "alice" {
		t.Fatalf("unexpected tokenInfo: %+v", ti)
	}
	gu := env.getJSON(t, "getUser", apiQ)
	if gu.Status != "ok" || gu.User == nil || gu.User.Username != "alice" || len(gu.User.Folders) != 3 {
		t.Fatalf("unexpected getUser: %+v", gu)
	}

	// 4. Reject main web argon2id password on /rest/* (must use Subsonic App Password)
	badWebPass := env.getJSON(t, "ping", url.Values{
		"u": {"alice"}, "p": {"alice-web-password-123"}, "f": {"json"},
	})
	if badWebPass.Status != "failed" || badWebPass.Error == nil || badWebPass.Error.Code != subsonic.ErrWrongCredentials {
		t.Fatalf("expected code 40 for web password, got %+v", badWebPass)
	}

	// 5. Reject invalid apiKey (code 44) & conflicting auth (code 43)
	badKey := env.getJSON(t, "ping", url.Values{"apiKey": {"bks_pat_invalid"}, "f": {"json"}})
	if badKey.Error == nil || badKey.Error.Code != subsonic.ErrInvalidAPIKey {
		t.Fatalf("expected code 44, got %+v", badKey)
	}
	conflict := env.getJSON(t, "ping", url.Values{"apiKey": {env.aliceAPIKey}, "u": {"alice"}, "f": {"json"}})
	if conflict.Error == nil || conflict.Error.Code != subsonic.ErrConflictingAuth {
		t.Fatalf("expected code 43, got %+v", conflict)
	}

	// 6. JSONP response with valid callback
	jpQ := env.authTokenParams("alice", env.alicePass)
	jpQ.Set("f", "jsonp")
	jpQ.Set("callback", "cb_test")
	jpReq := httptest.NewRequest(http.MethodGet, "/rest/ping?"+jpQ.Encode(), nil)
	jpRec := httptest.NewRecorder()
	env.handler.ServeHTTP(jpRec, jpReq)
	if !strings.HasPrefix(jpRec.Body.String(), "cb_test(") {
		t.Fatalf("expected jsonp wrapper, got %s", jpRec.Body.String())
	}
}

func TestOpenSubsonicBrowseIsolationMediaLyricsAndCollections(t *testing.T) {
	env := newTestEnv(t)

	// Setup BYO storage record for Alice
	akEnc, _ := secretbox.Seal(env.encKey, []byte("ak"), []byte(fmt.Sprintf("user:%d:byo:access_key", env.alice.ID)))
	skEnc, _ := secretbox.Seal(env.encKey, []byte("sk"), []byte(fmt.Sprintf("user:%d:byo:secret_key", env.alice.ID)))
	byoRec, err := store.UpsertUserStorage(env.db, store.UserStorage{
		UserID:       env.alice.ID,
		Label:        "R2 Alice",
		Endpoint:     "https://123456.r2.cloudflarestorage.com",
		Bucket:       "alice-music",
		AccessKeyEnc: akEnc,
		SecretKeyEnc: skEnc,
	})
	if err != nil {
		t.Fatalf("upsert byo storage: %v", err)
	}

	globalCover := mustInsertCover(t, env.db, "global-cover-bytes")
	aliceCover := mustInsertCover(t, env.db, "alice-private-cover-bytes")
	bobCover := mustInsertCover(t, env.db, "bob-private-cover-bytes")

	aliceID := env.alice.ID
	bobID := env.bob.ID
	byoID := byoRec.ID

	globalTrack := mustInsertTrack(t, env.db, store.Track{
		Path:         "global/Niki/Nicole/01-HighSchool.flac",
		Title:        "High School in Jakarta",
		Artist:       "NIKI",
		Album:        "Nicole",
		AlbumArtist:  "NIKI",
		TrackNo:      1,
		DiscNo:       1,
		Year:         2022,
		DurationMS:   219000,
		Codec:        "flac",
		SampleRate:   96000,
		BitDepth:     24,
		Channels:     2,
		Bitrate:      2840000,
		SizeBytes:    40 << 20,
		ContentHash:  "hash-global-1",
		CoverHash:    globalCover,
		Scope:        store.TrackScopeGlobal,
		LyricsText:   "[00:05.50]First line\n[00:12.00]Second line",
		LyricsSynced: true,
	})
	aliceVaultTrack := mustInsertTrack(t, env.db, store.Track{
		Path:         fmt.Sprintf("vault/%d/Ariana/01-Bye.flac", aliceID),
		Title:        "Bye",
		Artist:       "Ariana Grande",
		Album:        "Eternal Sunshine",
		AlbumArtist:  "Ariana Grande",
		TrackNo:      1,
		Year:         2024,
		DurationMS:   165000,
		Codec:        "flac",
		SampleRate:   48000,
		BitDepth:     24,
		Channels:     2,
		Bitrate:      1500000,
		SizeBytes:    25 << 20,
		ContentHash:  "hash-alice-vault-1",
		CoverHash:    aliceCover,
		Scope:        store.TrackScopePersonal,
		OwnerUserID:  &aliceID,
		LyricsText:   "Plain line one\nPlain line two",
		LyricsSynced: false,
	})
	aliceBYOTrack := mustInsertTrack(t, env.db, store.Track{
		Path:        "DaftPunk/RAM/01-GiveLife.flac",
		Title:       "Give Life Back to Music",
		Artist:      "Daft Punk",
		Album:       "Random Access Memories",
		AlbumArtist: "Daft Punk",
		TrackNo:     1,
		Year:        2013,
		DurationMS:  274000,
		Codec:       "flac",
		SampleRate:  88200,
		BitDepth:    24,
		Channels:    2,
		SizeBytes:   55 << 20,
		ContentHash: "hash-alice-byo-1",
		Scope:       store.TrackScopePersonal,
		OwnerUserID: &aliceID,
		StorageID:   &byoID,
	})
	bobVaultTrack := mustInsertTrack(t, env.db, store.Track{
		Path:        fmt.Sprintf("vault/%d/Secret/01-Bob.flac", bobID),
		Title:       "Bob Secret Demo",
		Artist:      "Bob Solo",
		Album:       "Bob Tape",
		AlbumArtist: "Bob Solo",
		TrackNo:     1,
		Year:        2025,
		DurationMS:  120000,
		Codec:       "flac",
		SizeBytes:   12 << 20,
		ContentHash: "hash-bob-vault-1",
		CoverHash:   bobCover,
		Scope:       store.TrackScopePersonal,
		OwnerUserID: &bobID,
	})

	// 1. getMusicFolders
	mf := env.getJSON(t, "getMusicFolders", env.authTokenParams("alice", env.alicePass))
	if mf.MusicFolders == nil || len(mf.MusicFolders.MusicFolder) != 3 {
		t.Fatalf("expected 3 music folders, got %+v", mf.MusicFolders)
	}

	// 2. getArtists per musicFolderId + strict isolation (Alice sees 3 artists, Bob sees 2)
	aliceAll := env.getJSON(t, "getArtists", env.authTokenParams("alice", env.alicePass))
	countArtists := func(r subsonic.Response) int {
		n := 0
		for _, idx := range r.Artists.Index {
			n += len(idx.Artist)
		}
		return n
	}
	if got := countArtists(aliceAll); got != 3 {
		t.Fatalf("expected Alice to see 3 artists (Global+Vault+BYO), got %d", got)
	}

	qGlobal := env.authTokenParams("alice", env.alicePass)
	qGlobal.Set("musicFolderId", "2")
	if got := countArtists(env.getJSON(t, "getArtists", qGlobal)); got != 1 {
		t.Fatalf("expected 1 global artist in folder 2, got %d", got)
	}

	qPersonal := env.authTokenParams("alice", env.alicePass)
	qPersonal.Set("musicFolderId", "3")
	if got := countArtists(env.getJSON(t, "getArtists", qPersonal)); got != 2 {
		t.Fatalf("expected 2 personal artists in folder 3, got %d", got)
	}

	bobAll := env.getJSON(t, "getArtists", env.authTokenParams("bob", env.bobPass))
	if got := countArtists(bobAll); got != 2 {
		t.Fatalf("expected Bob to see 2 artists (Global+Bob), got %d", got)
	}

	// 3. getArtist -> getAlbum -> getSong
	var nikiArtistID string
	for _, idx := range aliceAll.Artists.Index {
		for _, a := range idx.Artist {
			if a.Name == "NIKI" {
				nikiArtistID = a.ID
			}
		}
	}
	if nikiArtistID == "" {
		t.Fatalf("NIKI artist not found")
	}
	qArtist := env.authTokenParams("alice", env.alicePass)
	qArtist.Set("id", nikiArtistID)
	artistResp := env.getJSON(t, "getArtist", qArtist)
	if artistResp.Artist == nil || len(artistResp.Artist.Album) != 1 {
		t.Fatalf("expected 1 album for NIKI, got %+v", artistResp.Artist)
	}
	albumID := artistResp.Artist.Album[0].ID

	qAlbum := env.authTokenParams("alice", env.alicePass)
	qAlbum.Set("id", albumID)
	albumResp := env.getJSON(t, "getAlbum", qAlbum)
	if albumResp.Album == nil || len(albumResp.Album.Song) != 1 || albumResp.Album.Song[0].ID != globalTrack.ID {
		t.Fatalf("unexpected getAlbum: %+v", albumResp.Album)
	}

	// Bob CANNOT fetch Alice's track via getSong (code 70)
	qBobSpy := env.authTokenParams("bob", env.bobPass)
	qBobSpy.Set("id", aliceVaultTrack.ID)
	spyResp := env.getJSON(t, "getSong", qBobSpy)
	if spyResp.Status != "failed" || spyResp.Error == nil || spyResp.Error.Code != subsonic.ErrNotFound {
		t.Fatalf("expected code 70 when Bob queries Alice's song, got %+v", spyResp)
	}

	// 4. search3 with query="" (Symfonium full sync) & keyword search
	qSync := env.authTokenParams("alice", env.alicePass)
	qSync.Set("query", `""`)
	syncResp := env.getJSON(t, "search3", qSync)
	if syncResp.SearchResult3 == nil || len(syncResp.SearchResult3.Song) != 3 {
		t.Fatalf("expected 3 songs on empty search3 sync for Alice, got %+v", syncResp.SearchResult3)
	}
	qKw := env.authTokenParams("bob", env.bobPass)
	qKw.Set("query", "Ariana")
	kwResp := env.getJSON(t, "search3", qKw)
	if len(kwResp.SearchResult3.Song) != 0 || len(kwResp.SearchResult3.Artist) != 0 {
		t.Fatalf("Bob must not see Alice's artist/song in search3: %+v", kwResp.SearchResult3)
	}

	// 5. stream: policy enforcement (Free tier must use Range proxy, no 302 presign);
	//    Owner App Password and own BYO Vault still get 302 redirect.
	qStreamMain := env.authTokenParams("alice", env.alicePass)
	qStreamMain.Set("id", globalTrack.ID)
	recMainNoRange := httptest.NewRecorder()
	env.handler.ServeHTTP(recMainNoRange, httptest.NewRequest(http.MethodGet, "/rest/stream?"+qStreamMain.Encode(), nil))
	if recMainNoRange.Code == http.StatusFound || !strings.Contains(recMainNoRange.Body.String(), `"code":50`) {
		t.Fatalf("expected Free tier un-ranged stream denied (code 50), got %d body=%s", recMainNoRange.Code, recMainNoRange.Body.String())
	}
	env.mainStore.files[globalTrack.Path] = []byte("fLaC0123456789")
	reqMainRange := httptest.NewRequest(http.MethodGet, "/rest/stream?"+qStreamMain.Encode(), nil)
	reqMainRange.Header.Set("Range", "bytes=0-3")
	recMainRange := httptest.NewRecorder()
	env.handler.ServeHTTP(recMainRange, reqMainRange)
	if recMainRange.Code != http.StatusPartialContent || recMainRange.Body.String() != "fLaC" {
		t.Fatalf("expected Free tier ranged stream proxied 206 'fLaC', got %d body=%q", recMainRange.Code, recMainRange.Body.String())
	}

	qStreamOwner := env.authTokenParams("owner", env.ownerPass)
	qStreamOwner.Set("id", globalTrack.ID)
	recOwner := httptest.NewRecorder()
	env.handler.ServeHTTP(recOwner, httptest.NewRequest(http.MethodGet, "/rest/stream?"+qStreamOwner.Encode(), nil))
	if recOwner.Code != http.StatusFound || recOwner.Header().Get("Location") != "https://main-r2.example.com/"+globalTrack.Path {
		t.Fatalf("expected 302 to main R2 for owner App Password, got %d loc=%q", recOwner.Code, recOwner.Header().Get("Location"))
	}

	qStreamBYO := env.authTokenParams("alice", env.alicePass)
	qStreamBYO.Set("id", aliceBYOTrack.ID)
	recBYO := httptest.NewRecorder()
	env.handler.ServeHTTP(recBYO, httptest.NewRequest(http.MethodGet, "/rest/stream?"+qStreamBYO.Encode(), nil))
	if recBYO.Code != http.StatusFound || recBYO.Header().Get("Location") != "https://alice-byo-r2.example.com/"+aliceBYOTrack.Path {
		t.Fatalf("expected 302 to Alice BYO R2, got %d loc=%q", recBYO.Code, recBYO.Header().Get("Location"))
	}

	// Owner menggunakan apiKey scope "player" diperlakukan sebagai member (tier free).
	ownerPlayerTok, ownerPlayerKey, err := store.CreateAPIToken(env.db, env.owner.ID, "Owner Player", "player")
	if err != nil {
		t.Fatalf("create owner player token: %v", err)
	}
	_ = ownerPlayerTok
	qOwnerPlayer := url.Values{"apiKey": {ownerPlayerKey}, "f": {"json"}, "id": {globalTrack.ID}}
	guOwnerPlayer := env.getJSON(t, "getUser", qOwnerPlayer)
	if guOwnerPlayer.User == nil || guOwnerPlayer.User.AdminRole || guOwnerPlayer.User.DownloadRole {
		t.Fatalf("owner player apiKey must not have admin/download role: %+v", guOwnerPlayer.User)
	}
	dlOwnerPlayer := env.getJSON(t, "download", qOwnerPlayer)
	if dlOwnerPlayer.Error == nil || dlOwnerPlayer.Error.Code != subsonic.ErrNotAuthorized {
		t.Fatalf("owner player apiKey download Global must be denied (code 50), got %+v", dlOwnerPlayer)
	}
	qOwnerPlayerOther := url.Values{"apiKey": {ownerPlayerKey}, "f": {"json"}, "username": {"alice"}}
	guOwnerPlayerOther := env.getJSON(t, "getUser", qOwnerPlayerOther)
	if guOwnerPlayerOther.Error == nil || guOwnerPlayerOther.Error.Code != subsonic.ErrNotAuthorized {
		t.Fatalf("owner player apiKey getUser(alice) must be denied (code 50), got %+v", guOwnerPlayerOther)
	}

	// Token lama berscope "admin" (baik murni maupun campuran) wajib ditolak di /rest/*.
	_, ownerAdminKey, err := store.CreateAPIToken(env.db, env.owner.ID, "Legacy Admin", "admin")
	if err != nil {
		t.Fatalf("create legacy admin token: %v", err)
	}
	for _, ep := range []string{"getUser", "download"} {
		qLegacyAdmin := url.Values{"apiKey": {ownerAdminKey}, "f": {"json"}, "id": {globalTrack.ID}}
		resLegacy := env.getJSON(t, ep, qLegacyAdmin)
		if resLegacy.Error == nil || resLegacy.Error.Code != subsonic.ErrInvalidAPIKey {
			t.Fatalf("legacy admin apiKey %s must be denied (code %d), got %+v", ep, subsonic.ErrInvalidAPIKey, resLegacy)
		}
	}

	// public_stream Vault track milik Alice: Bob tidak boleh mengunduh maupun mendapat 302.
	pubStreamTrack := mustInsertTrack(t, env.db, store.Track{
		Path:        "vault/alice/pubstream.flac",
		Title:       "Stream Only Song",
		Artist:      "Alice Indie",
		Album:       "Public EP",
		Codec:       "flac",
		SizeBytes:   16,
		ContentHash: "hash-pubstream-1",
		Scope:       store.TrackScopePersonal,
		Visibility:  store.TrackVisibilityPublicStream,
		OwnerUserID: &aliceID,
		UpdatedAt:   time.Now().Unix(),
	})
	if _, err := store.SetTracksVisibility(env.db, env.alice.ID, []string{pubStreamTrack.ID}, store.TrackVisibilityPublicStream); err != nil {
		t.Fatalf("set track visibility: %v", err)
	}
	env.mainStore.files[pubStreamTrack.Path] = []byte("fLaCstreamonly12")
	qBobPub := env.authTokenParams("bob", env.bobPass)
	qBobPub.Set("id", pubStreamTrack.ID)
	dlBobPub := env.getJSON(t, "download", qBobPub)
	if dlBobPub.Error == nil || dlBobPub.Error.Code != subsonic.ErrNotAuthorized {
		t.Fatalf("Bob must be denied downloading public_stream track, got %+v", dlBobPub)
	}
	recBobPubStream := httptest.NewRecorder()
	env.handler.ServeHTTP(recBobPubStream, httptest.NewRequest(http.MethodGet, "/rest/stream?"+qBobPub.Encode(), nil))
	if recBobPubStream.Code == http.StatusFound || !strings.Contains(recBobPubStream.Body.String(), `"code":50`) {
		t.Fatalf("Bob un-ranged stream on public_stream must not return 302, got %d body=%s", recBobPubStream.Code, recBobPubStream.Body.String())
	}

	// Bob streaming Alice's track -> Subsonic error 70
	recBobStream := httptest.NewRecorder()
	env.handler.ServeHTTP(recBobStream, httptest.NewRequest(http.MethodGet, "/rest/stream?"+qBobSpy.Encode(), nil))
	if recBobStream.Code == http.StatusFound {
		t.Fatalf("Bob must NOT get redirect for Alice's private track")
	}

	// 6. download policy: Alice (member) denied on Global (code 50), allowed on own Vault (302); Owner allowed on Global (302)
	dlGlobalMember := env.getJSON(t, "download", qStreamMain)
	if dlGlobalMember.Error == nil || dlGlobalMember.Error.Code != subsonic.ErrNotAuthorized {
		t.Fatalf("expected code 50 for member downloading global track, got %+v", dlGlobalMember)
	}
	qDlOwn := env.authTokenParams("alice", env.alicePass)
	qDlOwn.Set("id", aliceVaultTrack.ID)
	recDlOwn := httptest.NewRecorder()
	env.handler.ServeHTTP(recDlOwn, httptest.NewRequest(http.MethodGet, "/rest/download?"+qDlOwn.Encode(), nil))
	if recDlOwn.Code != http.StatusFound {
		t.Fatalf("expected 302 for Alice downloading her own Vault track, got %d", recDlOwn.Code)
	}
	qDlOwner := env.authTokenParams("owner", env.ownerPass)
	qDlOwner.Set("id", globalTrack.ID)
	recDlOwner := httptest.NewRecorder()
	env.handler.ServeHTTP(recDlOwner, httptest.NewRequest(http.MethodGet, "/rest/download?"+qDlOwner.Encode(), nil))
	if recDlOwner.Code != http.StatusFound {
		t.Fatalf("expected 302 for owner downloading global track, got %d", recDlOwner.Code)
	}

	// 7. getCoverArt: ETag 304 + private cover isolation
	qCovAlice := env.authTokenParams("alice", env.alicePass)
	qCovAlice.Set("id", aliceCover)
	recCov := httptest.NewRecorder()
	env.handler.ServeHTTP(recCov, httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?"+qCovAlice.Encode(), nil))
	if recCov.Code != http.StatusOK || recCov.Body.String() != "alice-private-cover-bytes" {
		t.Fatalf("expected Alice cover bytes, got %d %q", recCov.Code, recCov.Body.String())
	}
	etag := recCov.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, "/rest/getCoverArt?"+qCovAlice.Encode(), nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	env.handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec304.Code)
	}
	// Bob requesting Alice's private cover hash -> error 70
	qCovBobSpy := env.authTokenParams("bob", env.bobPass)
	qCovBobSpy.Set("id", aliceCover)
	covSpyResp := env.getJSON(t, "getCoverArt", qCovBobSpy)
	if covSpyResp.Error == nil || covSpyResp.Error.Code != subsonic.ErrNotFound {
		t.Fatalf("expected code 70 when Bob requests Alice's private cover hash, got %+v", covSpyResp)
	}

	// 8. getLyricsBySongId (synced LRC + unsynced)
	qLyr := env.authTokenParams("alice", env.alicePass)
	qLyr.Set("id", globalTrack.ID)
	lyrResp := env.getJSON(t, "getLyricsBySongId", qLyr)
	if lyrResp.LyricsList == nil || len(lyrResp.LyricsList.StructuredLyrics) != 1 {
		t.Fatalf("expected 1 structuredLyrics, got %+v", lyrResp.LyricsList)
	}
	sl := lyrResp.LyricsList.StructuredLyrics[0]
	if !sl.Synced || len(sl.Line) != 2 || sl.Line[0].Start == nil || *sl.Line[0].Start != 5500 || sl.Line[0].Value != "First line" {
		t.Fatalf("unexpected synced lyrics: %+v", sl)
	}

	// 9. Playlists CRUD + descending multi-index removal + cross-user isolation
	qCreate := env.authTokenParams("alice", env.alicePass)
	qCreate.Set("name", "Roadtrip Lossless")
	qCreate.Add("songId", globalTrack.ID)
	qCreate.Add("songId", aliceVaultTrack.ID)
	qCreate.Add("songId", aliceBYOTrack.ID)
	qCreate.Add("songId", bobVaultTrack.ID) // harus diabaikan (isolasi!)
	plResp := env.getJSON(t, "createPlaylist", qCreate)
	if plResp.Playlist == nil || plResp.Playlist.SongCount != 3 || len(plResp.Playlist.Entry) != 3 {
		t.Fatalf("expected 3 visible songs in playlist, got %+v", plResp.Playlist)
	}
	plID := plResp.Playlist.ID

	// Update playlist: hapus indeks 0 dan 2 sekaligus (harus menyisakan aliceVaultTrack di posisi 0)
	qUpd := env.authTokenParams("alice", env.alicePass)
	qUpd.Set("playlistId", plID)
	qUpd.Set("name", "Roadtrip v2")
	qUpd.Set("comment", "Hi-Res Only")
	qUpd.Add("songIndexToRemove", "0")
	qUpd.Add("songIndexToRemove", "2")
	if updResp := env.getJSON(t, "updatePlaylist", qUpd); updResp.Status != "ok" {
		t.Fatalf("updatePlaylist failed: %+v", updResp)
	}
	qGetPl := env.authTokenParams("alice", env.alicePass)
	qGetPl.Set("id", plID)
	gotPl := env.getJSON(t, "getPlaylist", qGetPl)
	if gotPl.Playlist == nil || gotPl.Playlist.Name != "Roadtrip v2" || len(gotPl.Playlist.Entry) != 1 || gotPl.Playlist.Entry[0].ID != aliceVaultTrack.ID {
		t.Fatalf("expected only aliceVaultTrack remaining, got %+v", gotPl.Playlist)
	}

	// Bob cannot view Alice's playlist
	qBobPl := env.authTokenParams("bob", env.bobPass)
	qBobPl.Set("id", plID)
	bobPlResp := env.getJSON(t, "getPlaylist", qBobPl)
	if bobPlResp.Error == nil || bobPlResp.Error.Code != subsonic.ErrNotFound {
		t.Fatalf("expected code 70 for Bob reading Alice's playlist, got %+v", bobPlResp)
	}

	// Delete playlist
	if delResp := env.getJSON(t, "deletePlaylist", qGetPl); delResp.Status != "ok" {
		t.Fatalf("deletePlaylist failed: %+v", delResp)
	}

	// 10. star / getStarred2 / unstar
	qStar := env.authTokenParams("alice", env.alicePass)
	qStar.Add("id", globalTrack.ID)
	qStar.Add("id", aliceVaultTrack.ID)
	if r := env.getJSON(t, "star", qStar); r.Status != "ok" {
		t.Fatalf("star failed: %+v", r)
	}
	starred := env.getJSON(t, "getStarred2", env.authTokenParams("alice", env.alicePass))
	if starred.Starred2 == nil || len(starred.Starred2.Song) != 2 {
		t.Fatalf("expected 2 starred songs, got %+v", starred.Starred2)
	}
	qUnstar := env.authTokenParams("alice", env.alicePass)
	qUnstar.Set("id", globalTrack.ID)
	_ = env.getJSON(t, "unstar", qUnstar)
	starredAfter := env.getJSON(t, "getStarred2", env.authTokenParams("alice", env.alicePass))
	if len(starredAfter.Starred2.Song) != 1 || starredAfter.Starred2.Song[0].ID != aliceVaultTrack.ID {
		t.Fatalf("expected 1 starred song left, got %+v", starredAfter.Starred2)
	}

	// 11. scrobble: submission=false ignored, submission=true writes play_history + recent albumList2
	qNowPlaying := env.authTokenParams("alice", env.alicePass)
	qNowPlaying.Set("id", globalTrack.ID)
	qNowPlaying.Set("submission", "false")
	_ = env.getJSON(t, "scrobble", qNowPlaying)
	hist, err := store.ListPlayHistory(env.db, env.alice.ID, 10)
	if err != nil || len(hist) != 0 {
		t.Fatalf("submission=false should not record play_history, got %d", len(hist))
	}

	qScrob := env.authTokenParams("alice", env.alicePass)
	qScrob.Set("id", globalTrack.ID)
	qScrob.Set("submission", "true")
	_ = env.getJSON(t, "scrobble", qScrob)
	hist, err = store.ListPlayHistory(env.db, env.alice.ID, 10)
	if err != nil || len(hist) != 1 || hist[0].SourceClient != "opensubsonic" || hist[0].Track.ID != globalTrack.ID {
		t.Fatalf("expected 1 opensubsonic play_history entry, got %+v (err=%v)", hist, err)
	}

	qRecent := env.authTokenParams("alice", env.alicePass)
	qRecent.Set("type", "recent")
	recentAlb := env.getJSON(t, "getAlbumList2", qRecent)
	if recentAlb.AlbumList2 == nil || len(recentAlb.AlbumList2.Album) != 1 || recentAlb.AlbumList2.Album[0].Name != "Nicole" {
		t.Fatalf("expected Nicole in recent albumList2, got %+v", recentAlb.AlbumList2)
	}
}

func TestOpenSubsonicLocalDiskRangeStream(t *testing.T) {
	env := newTestEnv(t)
	// Switch mainStore to non-presign (disk) mode
	env.mainStore.presignPrefix = ""
	payload := []byte("fLaC0123456789abcdef")
	env.mainStore.files["disk/song.flac"] = payload

	tr := mustInsertTrack(t, env.db, store.Track{
		Path:        "disk/song.flac",
		Title:       "Disk Track",
		Artist:      "Disk Artist",
		Album:       "Disk Album",
		Codec:       "flac",
		SizeBytes:   int64(len(payload)),
		ContentHash: "hash-disk-1",
		Scope:       store.TrackScopeGlobal,
		UpdatedAt:   time.Now().Unix(),
	})

	q := env.authTokenParams("alice", env.alicePass)
	q.Set("id", tr.ID)
	req := httptest.NewRequest(http.MethodGet, "/rest/stream?"+q.Encode(), nil)
	req.Header.Set("Range", "bytes=0-3")
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "fLaC" || rec.Header().Get("Content-Type") != "audio/flac" {
		t.Fatalf("expected 206 Partial Content 'fLaC', got %d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}
