package console_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// memR2Store adalah tiruan bucket R2 dalam memori yang memenuhi Store, Browser,
// Deleter, dan Streamer untuk menguji Vault Pribadi dan BYO R2 tanpa jaringan.
type memR2Store struct {
	mu               sync.Mutex
	objects          map[string][]byte
	openCalls        int
	streamCalls      int
	streamRangeCalls int
}

func newMemR2Store() *memR2Store {
	return &memR2Store{objects: make(map[string][]byte)}
}

func (m *memR2Store) seed(key string, data []byte) {
	m.mu.Lock()
	m.objects[key] = append([]byte(nil), data...)
	m.mu.Unlock()
}

func (m *memR2Store) Presign(_ context.Context, key string, _ time.Duration) (string, bool, error) {
	return "https://r2.signed.example/" + key, true, nil
}

func (m *memR2Store) Open(_ context.Context, key string, _ int64) (io.ReadSeekCloser, error) {
	m.mu.Lock()
	m.openCalls++
	data, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotExist
	}
	return &memReadSeekCloser{Reader: bytes.NewReader(data)}, nil
}

func (m *memR2Store) Stream(_ context.Context, key string) (io.ReadCloser, int64, error) {
	m.mu.Lock()
	m.streamCalls++
	data, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return nil, 0, storage.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (m *memR2Store) StreamRange(_ context.Context, key string, start, end int64) (*storage.RangeStreamResult, error) {
	m.mu.Lock()
	m.streamRangeCalls++
	data, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return nil, storage.ErrNotExist
	}
	total := int64(len(data))
	if start < 0 || start >= total || (end >= 0 && end < start) {
		return &storage.RangeStreamResult{
			StatusCode:   http.StatusRequestedRangeNotSatisfiable,
			ContentRange: fmt.Sprintf("bytes */%d", total),
			TotalSize:    total,
		}, storage.ErrRangeNotSatisfiable
	}
	if end < 0 || end >= total {
		end = total - 1
	}
	slice := data[start : end+1]
	return &storage.RangeStreamResult{
		Body:          io.NopCloser(bytes.NewReader(slice)),
		StatusCode:    http.StatusPartialContent,
		ContentRange:  fmt.Sprintf("bytes %d-%d/%d", start, end, total),
		ContentLength: int64(len(slice)),
		TotalSize:     total,
	}, nil
}

func (m *memR2Store) Head(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	data, ok := m.objects[key]
	m.mu.Unlock()
	if !ok {
		return 0, storage.ErrNotExist
	}
	return int64(len(data)), nil
}

func (m *memR2Store) Put(_ context.Context, key string, r io.Reader, _ int64, _, _ string) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.objects[key] = raw
	m.mu.Unlock()
	return nil
}

func (m *memR2Store) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	delete(m.objects, key)
	m.mu.Unlock()
	return nil
}

func (m *memR2Store) List(_ context.Context, prefix, _, _ string, max int) (storage.ListPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.objects))
	for k := range m.objects {
		if prefix == "" || strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if max > 0 && len(keys) > max {
		keys = keys[:max]
	}
	objs := make([]storage.ObjectInfo, 0, len(keys))
	for _, k := range keys {
		objs = append(objs, storage.ObjectInfo{
			Key:          k,
			Size:         int64(len(m.objects[k])),
			LastModified: time.Now(),
		})
	}
	return storage.ListPage{Objects: objs}, nil
}

type memReadSeekCloser struct{ *bytes.Reader }

func (memReadSeekCloser) Close() error { return nil }

func buildTestFLAC(t *testing.T, title, artist, album, lyrics string) []byte {
	t.Helper()
	comments := []string{
		"TITLE=" + title,
		"ARTIST=" + artist,
		"ALBUM=" + album,
	}
	if lyrics != "" {
		comments = append(comments, "LYRICS="+lyrics)
	}
	var vc bytes.Buffer
	vendor := []byte("banksal-test")
	_ = binary.Write(&vc, binary.LittleEndian, uint32(len(vendor)))
	vc.Write(vendor)
	_ = binary.Write(&vc, binary.LittleEndian, uint32(len(comments)))
	for _, c := range comments {
		_ = binary.Write(&vc, binary.LittleEndian, uint32(len(c)))
		vc.WriteString(c)
	}

	var out bytes.Buffer
	out.WriteString("fLaC")
	si := make([]byte, 34)
	packed := uint64(96000)<<44 | uint64(1)<<41 | uint64(23)<<36 | uint64(96000*180)
	binary.BigEndian.PutUint64(si[10:18], packed)
	out.Write([]byte{0x00, 0x00, 0x00, 34})
	out.Write(si)

	vcBytes := vc.Bytes()
	out.Write([]byte{0x84, byte(len(vcBytes) >> 16), byte(len(vcBytes) >> 8), byte(len(vcBytes))})
	out.Write(vcBytes)
	out.Write(bytes.Repeat([]byte{0x55}, 4096))
	return out.Bytes()
}

// TestAPIPlayerHybridAndPersonalCollections menguji endpoint player v2:
// browse album/artis/track, filter scope, isolasi lintas user, stream/lyrics,
// playlist/favorit/history, dan autentikasi Bearer token (klien native Rust).
func TestAPIPlayerHybridAndPersonalCollections(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fakeMain := newMemR2Store()
	h := newHarnessWith(t, func(c *config.Config) {
		c.EncryptionKey = encKey
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "main-bucket"
	}, fakeMain)

	alice := h.newMember("alice", "rahasia-alice-123")
	bob := h.newMember("bob", "rahasia-bob-123")

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-g1", Path: "Global/Midnight.flac", Title: "Midnight Global",
		Artist: "Nils Frahm", Album: "Spaces", Codec: "flac", SampleRate: 96000,
		BitDepth: 24, Channels: 2, SizeBytes: 40 << 20, ContentHash: "h-g1",
		LyricsText: "[00:02.50]Quiet piano\n[00:10.00]Deep echo", LyricsSynced: true,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-a1", Path: "vault/alice/Secret.flac", Title: "Midnight Secret Alice",
		Artist: "Ariana Grande", Album: "eternal sunshine", Codec: "flac",
		SampleRate: 96000, BitDepth: 24, Channels: 2, SizeBytes: 30 << 20,
		ContentHash: "h-a1", Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-b1", Path: "vault/bob/Secret.flac", Title: "Midnight Secret Bob",
		Artist: "Bill Evans", Album: "Blue Note", Codec: "flac",
		SizeBytes: 25 << 20, ContentHash: "h-b1", Scope: store.TrackScopePersonal, OwnerUserID: &bob.ID,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-a-pub-stream", Path: "vault/alice/PublicStream.flac", Title: "Midnight Public Stream",
		Artist: "Public Artist", Album: "Public Single", Codec: "flac",
		SizeBytes: 22 << 20, ContentHash: "h-a-pub-stream", Scope: store.TrackScopePersonal,
		OwnerUserID: &alice.ID,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-a-pub-download", Path: "vault/alice/PublicDownload.flac", Title: "Midnight Public Download",
		Artist: "Public Artist", Album: "Public Single", Codec: "flac",
		SizeBytes: 24 << 20, ContentHash: "h-a-pub-download", Scope: store.TrackScopePersonal,
		OwnerUserID: &alice.ID,
	})
	if _, err := store.SetTracksVisibility(h.db, alice.ID, []string{"tr-a-pub-stream"}, store.TrackVisibilityPublicStream); err != nil {
		t.Fatalf("publish public_stream: %v", err)
	}
	if _, err := store.SetTracksVisibility(h.db, alice.ID, []string{"tr-a-pub-download"}, store.TrackVisibilityPublicDownload); err != nil {
		t.Fatalf("publish public_download: %v", err)
	}

	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")
	cBob := newAPIClient(t, h)
	cBob.login("bob", "rahasia-bob-123")

	// 1. Alice browse albums & artists & tracks (Global + Vault Alice, TIDAK boleh lihat Bob).
	resp, body := cAlice.do(http.MethodGet, "/api/v1/library/albums?scope=all", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "eternal sunshine") || !strings.Contains(body, "Spaces") || strings.Contains(body, "Blue Note") {
		t.Fatalf("albums alice = %d %s", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/artists?scope=personal", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Ariana Grande") || strings.Contains(body, "Nils Frahm") || strings.Contains(body, "Bill Evans") {
		t.Fatalf("artists personal alice = %d %s", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks?scope=all&q=Midnight", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "tr-g1") || !strings.Contains(body, "tr-a1") || strings.Contains(body, "tr-b1") {
		t.Fatalf("search tracks alice bocor/kurang = %d %s", resp.StatusCode, body)
	}

	// 1b. Kredit pemilik hanya muncul untuk track Vault yang dipublikasikan.
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks?scope=global&q=Midnight", nil, nil)
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, `"id":"tr-a-pub-stream"`) ||
		!strings.Contains(body, `"id":"tr-a-pub-download"`) ||
		!strings.Contains(body, `"owner_user_id":`+strconv.FormatInt(alice.ID, 10)) ||
		!strings.Contains(body, `"owner_username":"alice"`) ||
		!strings.Contains(body, `"owner_display":"Alice"`) {
		t.Fatalf("kredit vault publik bob = %d %s", resp.StatusCode, body)
	}
	if strings.Count(body, `"owner_username":"alice"`) != 2 {
		t.Fatalf("kredit vault publik harus untuk 2 track alice = %s", body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-a1", nil, nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "owner_username") {
		t.Fatalf("track vault privat tidak boleh membawa kredit = %d %s", resp.StatusCode, body)
	}
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-g1", nil, nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "owner_username") {
		t.Fatalf("track global tidak boleh membawa kredit vault = %d %s", resp.StatusCode, body)
	}

	// 2. Alice stream track miliknya OK, tapi track Bob harus 404.
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-a1/stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"direct":true`) {
		t.Fatalf("stream tr-a1 = %d %s", resp.StatusCode, body)
	}
	resp, _ = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-b1/stream", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("alice stream track bob = %d, mau 404", resp.StatusCode)
	}
	resp, _ = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-b1/lyrics", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("alice lyrics track bob = %d, mau 404", resp.StatusCode)
	}

	// 3. Lyrics LRC parsing untuk tr-g1.
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-g1/lyrics", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"synced":true`) || !strings.Contains(body, `"time_ms":2500`) {
		t.Fatalf("lyrics tr-g1 = %d %s", resp.StatusCode, body)
	}

	// 4. Playlist, Favorite, PlayHistory + isolasi lintas user.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/playlists", map[string]any{"name": "Mix Lossless"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create playlist = %d %s", resp.StatusCode, body)
	}
	var plResp struct {
		Playlist struct {
			ID string `json:"id"`
		} `json:"playlist"`
	}
	_ = json.Unmarshal([]byte(body), &plResp)

	resp, _ = cAlice.do(http.MethodPost, "/api/v1/playlists/"+plResp.Playlist.ID+"/tracks", map[string]any{"track_id": "tr-g1"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add global track to playlist = %d", resp.StatusCode)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/playlists/"+plResp.Playlist.ID, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get playlist = %d %s", resp.StatusCode, body)
	}
	var plDetail struct {
		Tracks []struct {
			ID               string `json:"id"`
			PlaylistPosition *int   `json:"playlist_position"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(body), &plDetail); err != nil {
		t.Fatalf("decode playlist detail: %v", err)
	}
	if len(plDetail.Tracks) != 1 || plDetail.Tracks[0].PlaylistPosition == nil || *plDetail.Tracks[0].PlaylistPosition != 0 {
		t.Fatalf("expected playlist_position=0 for first track, got %+v", plDetail.Tracks)
	}
	// Make Bob's track temporarily public, insert at pos 0 (shifting tr-g1 to pos 1) via a fresh playlist,
	// then turn Bob's track private again and verify playlist_position preserves the persisted DB position (1).
	if _, err := h.db.Exec(`UPDATE tracks SET visibility = 'public_stream' WHERE id = 'tr-b1'`); err != nil {
		t.Fatalf("publish tr-b1: %v", err)
	}
	resp, body = cAlice.do(http.MethodPost, "/api/v1/playlists", map[string]any{"name": "Position Test"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create pos playlist = %d %s", resp.StatusCode, body)
	}
	var posPlResp struct {
		Playlist struct {
			ID string `json:"id"`
		} `json:"playlist"`
	}
	_ = json.Unmarshal([]byte(body), &posPlResp)
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/playlists/"+posPlResp.Playlist.ID+"/tracks", map[string]any{"track_id": "tr-b1"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add public tr-b1 = %d", resp.StatusCode)
	}
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/playlists/"+posPlResp.Playlist.ID+"/tracks", map[string]any{"track_id": "tr-g1"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add tr-g1 at pos 1 = %d", resp.StatusCode)
	}
	if _, err := h.db.Exec(`UPDATE tracks SET visibility = 'private' WHERE id = 'tr-b1'`); err != nil {
		t.Fatalf("hide tr-b1: %v", err)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/playlists/"+posPlResp.Playlist.ID, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get filtered playlist = %d %s", resp.StatusCode, body)
	}
	plDetail.Tracks = nil
	if err := json.Unmarshal([]byte(body), &plDetail); err != nil {
		t.Fatalf("decode filtered playlist detail: %v", err)
	}
	if len(plDetail.Tracks) != 1 || plDetail.Tracks[0].ID != "tr-g1" || plDetail.Tracks[0].PlaylistPosition == nil || *plDetail.Tracks[0].PlaylistPosition != 1 {
		t.Fatalf("expected hidden pos 0 to preserve playlist_position=1 for tr-g1, got %+v", plDetail.Tracks)
	}
	resp, _ = cAlice.do(http.MethodDelete, "/api/v1/playlists/"+posPlResp.Playlist.ID+"/tracks/1", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete tr-g1 by persisted position 1 = %d", resp.StatusCode)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/playlists/"+posPlResp.Playlist.ID, nil, nil)
	plDetail.Tracks = nil
	_ = json.Unmarshal([]byte(body), &plDetail)
	if len(plDetail.Tracks) != 0 {
		t.Fatalf("expected tr-g1 removed after deleting persisted position 1, got %+v", plDetail.Tracks)
	}
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/playlists/"+plResp.Playlist.ID+"/tracks", map[string]any{"track_id": "tr-b1"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("add bob track to alice playlist = %d, mau 404", resp.StatusCode)
	}
	resp, _ = cBob.do(http.MethodGet, "/api/v1/playlists/"+plResp.Playlist.ID, nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bob read alice playlist = %d, mau 404", resp.StatusCode)
	}

	resp, _ = cAlice.do(http.MethodPut, "/api/v1/favorites/tr-a1", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("favorite tr-a1 = %d", resp.StatusCode)
	}
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/history", map[string]any{"track_id": "tr-a1", "duration_played_ms": 60000, "source_client": "pwa"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("record history = %d", resp.StatusCode)
	}

	// 5. Subsonic App Password + Native Bearer Token (tanpa cookie/CSRF).
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/subsonic-token", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"app_password"`) {
		t.Fatalf("create subsonic token = %d %s", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/tokens", map[string]any{"name": "Rust Desktop"}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create api token = %d %s", resp.StatusCode, body)
	}
	var tokResp struct {
		Plain string `json:"plain"`
	}
	_ = json.Unmarshal([]byte(body), &tokResp)
	if !strings.HasPrefix(tokResp.Plain, store.APITokenPrefix) {
		t.Fatalf("token plain = %q", tokResp.Plain)
	}

	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/api/v1/playlists", strings.NewReader(`{"name":"Dari Rust"}`))
	req.Header.Set("Authorization", "Bearer "+tokResp.Plain)
	req.Header.Set("Content-Type", "application/json")
	rawResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("bearer request: %v", err)
	}
	rawResp.Body.Close()
	if rawResp.StatusCode != http.StatusCreated {
		t.Fatalf("bearer POST playlist = %d, mau 201", rawResp.StatusCode)
	}
}

// TestAPIVaultUploadQuotaAndBYOR2 menguji alur penuh Vault Pribadi:
// batas kuota GB, unggah chunked pribadi, hapus pribadi, unlock BYO R2 oleh Admin,
// validasi anti-SSRF, tes koneksi, dan sync asinkron BYO R2.
func TestAPIVaultUploadQuotaAndBYOR2(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fakeMain := newMemR2Store()
	fakeBYO := newMemR2Store()
	flacBytes := buildTestFLAC(t, "Dandelion", "Ariana Grande", "eternal sunshine", "[00:05.00]Hello")
	fakeBYO.seed("BYO/Dandelion.flac", flacBytes)

	h := newHarnessWith(t, func(c *config.Config) {
		c.EncryptionKey = encKey
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "main-bucket"
	}, fakeMain)
	h.srv.Config.Handler = console.NewWithOptions(h.db, h.cfg, console.Options{
		Limits:  h.lim,
		Storage: fakeMain,
		BYOStorageFactor: func(_ store.UserStorage, _, _ string) (storage.Store, error) {
			return fakeBYO, nil
		},
		Now: h.clock.Now,
	})

	alice := h.newMember("alice", "rahasia-alice-123")
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")

	aliceID := strconv.FormatInt(alice.ID, 10)

	// 1. Batasi kuota Alice ke 100 byte -> unggah FLAC harus ditolak 403.
	resp, body := owner.do(http.MethodPatch, "/api/v1/users/"+aliceID+"/quota", map[string]any{
		"tier":                "free",
		"storage_quota_bytes": 100,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin patch quota = %d %s", resp.StatusCode, body)
	}
	resp, _ = cAlice.do(http.MethodPost, "/api/v1/me/vault/uploads", map[string]any{
		"filename":   "Dandelion.flac",
		"size_bytes": len(flacBytes),
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("upload melebihi kuota = %d, mau 403", resp.StatusCode)
	}

	// 2. Admin naikkan kuota Alice ke Pro 1 GB + unlock BYO R2.
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+aliceID+"/quota", map[string]any{
		"tier":                "pro",
		"storage_quota_gb":    1,
		"byo_storage_enabled": true,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"tier":"pro"`) || !strings.Contains(body, `"byo_active":true`) {
		t.Fatalf("upgrade pro + byo = %d %s", resp.StatusCode, body)
	}

	// 3. Alice unggah chunked ke Vault Pribadi -> tersimpan di vault/<id>/... & used_bytes naik.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/vault/uploads", map[string]any{
		"filename":   "Dandelion.flac",
		"size_bytes": len(flacBytes),
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("init vault upload = %d %s", resp.StatusCode, body)
	}
	var initResp struct {
		UploadID string `json:"upload_id"`
	}
	_ = json.Unmarshal([]byte(body), &initResp)

	chunkReq, _ := http.NewRequest(http.MethodPut, h.srv.URL+"/api/v1/me/vault/uploads/"+initResp.UploadID+"?offset=0", bytes.NewReader(flacBytes))
	chunkReq.Header.Set("X-CSRF-Token", cAlice.csrf)
	chunkResp, err := cAlice.client.Do(chunkReq)
	if err != nil {
		t.Fatalf("PUT chunk: %v", err)
	}
	chunkResp.Body.Close()
	if chunkResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT chunk = %d, mau 200", chunkResp.StatusCode)
	}

	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/vault/uploads/"+initResp.UploadID+"/complete", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"scope":"personal"`) || !strings.Contains(body, `"lyrics_synced":true`) {
		t.Fatalf("complete vault upload = %d %s", resp.StatusCode, body)
	}
	var compResp struct {
		Track struct {
			ID string `json:"id"`
		} `json:"track"`
		UsedBytes int64 `json:"used_bytes"`
	}
	_ = json.Unmarshal([]byte(body), &compResp)
	if compResp.UsedBytes != int64(len(flacBytes)) {
		t.Fatalf("used_bytes = %d, mau %d", compResp.UsedBytes, len(flacBytes))
	}

	// 4. Hapus track pribadi -> used_bytes kembali 0.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/vault/delete", map[string]any{
		"track_ids": []string{compResp.Track.ID},
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"used_bytes":0`) {
		t.Fatalf("delete vault track = %d %s", resp.StatusCode, body)
	}

	// 5. BYO R2: tolak endpoint SSRF, terima endpoint R2 valid.
	resp, _ = cAlice.do(http.MethodPut, "/api/v1/me/byo-storage", map[string]any{
		"endpoint":   "https://169.254.169.254",
		"bucket":     "bad",
		"access_key": "ak",
		"secret_key": "sk",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("endpoint SSRF = %d, mau 400", resp.StatusCode)
	}

	resp, body = cAlice.do(http.MethodPut, "/api/v1/me/byo-storage", map[string]any{
		"label":      "R2 Alice",
		"endpoint":   "https://acc999.r2.cloudflarestorage.com",
		"bucket":     "alice-flac",
		"access_key": "my-ak",
		"secret_key": "my-sk",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "my-sk") {
		t.Fatalf("put byo = %d %s (secret tidak boleh bocor!)", resp.StatusCode, body)
	}
	var byoResp struct {
		Storage struct {
			ID string `json:"id"`
		} `json:"storage"`
	}
	_ = json.Unmarshal([]byte(body), &byoResp)

	// Uji koneksi BYO R2.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/byo-storage/"+byoResp.Storage.ID+"/test", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"verified"`) {
		t.Fatalf("test byo = %d %s", resp.StatusCode, body)
	}

	// Sync asinkron BYO R2 -> poll sampai done -> track BYO masuk pustaka personal Alice.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/byo-storage/"+byoResp.Storage.ID+"/sync", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("sync byo = %d %s", resp.StatusCode, body)
	}
	var syncResp struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal([]byte(body), &syncResp)

	done := false
	for i := 0; i < 40; i++ {
		_, jbody := cAlice.do(http.MethodGet, "/api/v1/me/byo-storage/jobs/"+syncResp.JobID, nil, nil)
		if strings.Contains(jbody, `"status":"done"`) {
			done = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !done {
		t.Fatal("job sync BYO R2 tidak selesai tepat waktu")
	}

	resp, body = cAlice.do(http.MethodGet, "/api/v1/me/vault/tracks?storage_id="+byoResp.Storage.ID, nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Dandelion") {
		t.Fatalf("track BYO belum muncul = %d %s", resp.StatusCode, body)
	}

	resp, body = cAlice.do(http.MethodGet, "/api/v1/me/vault/quota", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET quota = %d %s", resp.StatusCode, body)
	}
	var quotaResp struct {
		BYOStorages []struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			UsedBytes  int64  `json:"used_bytes"`
			TrackCount int64  `json:"track_count"`
		} `json:"byo_storages"`
	}
	if err := json.Unmarshal([]byte(body), &quotaResp); err != nil {
		t.Fatalf("decode quota: %v (%s)", err, body)
	}
	if len(quotaResp.BYOStorages) != 1 || quotaResp.BYOStorages[0].ID != byoResp.Storage.ID ||
		quotaResp.BYOStorages[0].Status != "verified" || quotaResp.BYOStorages[0].TrackCount != 1 ||
		quotaResp.BYOStorages[0].UsedBytes <= 0 {
		t.Fatalf("byo_storages usage tidak sesuai di quota: %s", body)
	}
	if strings.Contains(body, "endpoint") || strings.Contains(body, "access_key") || strings.Contains(body, "secret_key") {
		t.Fatalf("quota membocorkan kredensial BYO: %s", body)
	}

	// 6. Integrasi penuh OpenSubsonic (/rest/*) dengan Subsonic App Password & BYO R2 stream 302.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/subsonic-token", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("buat subsonic token = %d %s", resp.StatusCode, body)
	}
	var subTokResp struct {
		AppPassword string `json:"app_password"`
	}
	_ = json.Unmarshal([]byte(body), &subTokResp)

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	srResp, err := noRedirect.Get(h.srv.URL + "/rest/search3.view?u=alice&p=" + subTokResp.AppPassword + "&query=%22%22&f=json")
	if err != nil {
		t.Fatalf("GET /rest/search3.view: %v", err)
	}
	srBytes, _ := io.ReadAll(srResp.Body)
	srResp.Body.Close()
	if srResp.StatusCode != http.StatusOK || !strings.Contains(string(srBytes), `"Dandelion"`) {
		t.Fatalf("search3 BYO track gagal: %d %s", srResp.StatusCode, string(srBytes))
	}
	var srParsed struct {
		Subsonic struct {
			SearchResult3 struct {
				Song []struct {
					ID string `json:"id"`
				} `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	_ = json.Unmarshal(srBytes, &srParsed)
	if len(srParsed.Subsonic.SearchResult3.Song) == 0 {
		t.Fatalf("tidak ada track pada searchResult3: %s", string(srBytes))
	}
	byoTrackID := srParsed.Subsonic.SearchResult3.Song[0].ID

	stResp, err := noRedirect.Get(h.srv.URL + "/rest/stream.view?u=alice&p=" + subTokResp.AppPassword + "&id=" + byoTrackID)
	if err != nil {
		t.Fatalf("GET /rest/stream.view: %v", err)
	}
	stResp.Body.Close()
	if stResp.StatusCode != http.StatusFound || !strings.Contains(stResp.Header.Get("Location"), "BYO/Dandelion.flac") {
		t.Fatalf("stream BYO via OpenSubsonic = %d loc=%q, mau 302 ke BYO/Dandelion.flac", stResp.StatusCode, stResp.Header.Get("Location"))
	}
}

// TestAPILibraryTrackMediaProxyFallback memastikan endpoint /media tetap redirect
// 302 secara default, sementara ?proxy=1 melayani byte audio lewat CORS API
// memakai Stream() tunggal (tanpa Open/Range berulang) serta menjaga isolasi akun.
func TestAPILibraryTrackMediaProxyFallback(t *testing.T) {
	fakeMain := newMemR2Store()
	audioPayload := []byte("fLaC-mock-audio-stream-payload-1234567890")
	fakeMain.seed("Global/Billie.flac", audioPayload)
	fakeMain.seed("vault/bob/Private.flac", []byte("fLaC-bob-secret"))

	h := newHarnessWith(t, func(c *config.Config) {
		c.WebOrigins = []string{"https://banksal.my.id"}
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "bank-music-flac"
	}, fakeMain)

	alice := h.newMember("alice", "rahasia-alice-123")
	bob := h.newMember("bob", "rahasia-bob-123")

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-proxy-g1", Path: "Global/Billie.flac", Title: "Getting Older",
		Artist: "Billie Eilish", Album: "Happier Than Ever", Codec: "flac",
		SampleRate: 44100, BitDepth: 16, Channels: 2,
		SizeBytes: int64(len(audioPayload)), ContentHash: "h-proxy-g1",
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-proxy-bob", Path: "vault/bob/Private.flac", Title: "Bob Only",
		Artist: "Bob", Album: "Private", Codec: "flac",
		SizeBytes: 15, ContentHash: "h-proxy-bob",
		Scope: store.TrackScopePersonal, OwnerUserID: &bob.ID,
	})

	tierPro := store.TierPro
	if err := store.UpdateUserQuota(h.db, alice.ID, store.UserQuotaPatch{Tier: &tierPro}); err != nil {
		t.Fatalf("UpdateUserQuota pro: %v", err)
	}
	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")

	// Default tanpa ?proxy=1: 302 ke presigned R2 URL.
	resp, _ := cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-proxy-g1/media", nil, nil)
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "Global/Billie.flac") {
		t.Fatalf("default media = %d loc=%q, mau 302", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Dengan ?proxy=1 dan Origin SPA: 200 OK + CORS header + Stream() tunggal (bukan Open Range).
	resp, body := cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-proxy-g1/media?proxy=1", nil, map[string]string{
		"Origin": "https://banksal.my.id",
	})
	if resp.StatusCode != http.StatusOK || body != string(audioPayload) {
		t.Fatalf("proxy media = %d len=%d, mau 200 len=%d", resp.StatusCode, len(body), len(audioPayload))
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://banksal.my.id" {
		t.Fatalf("Access-Control-Allow-Origin = %q, mau https://banksal.my.id", got)
	}
	if exposed := resp.Header.Get("Access-Control-Expose-Headers"); !strings.Contains(exposed, "Content-Length") {
		t.Fatalf("Access-Control-Expose-Headers = %q, harus mengekspos Content-Length", exposed)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(audioPayload)) {
		t.Fatalf("Content-Length = %q, mau %d", cl, len(audioPayload))
	}
	if fakeMain.streamCalls != 1 || fakeMain.openCalls != 0 {
		t.Fatalf("streamCalls=%d openCalls=%d, mau 1 stream tunggal tanpa Open Range", fakeMain.streamCalls, fakeMain.openCalls)
	}

	// Range request tetap memakai Open/ServeContent (206 Partial Content).
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-proxy-g1/media?proxy=1", nil, map[string]string{
		"Range": "bytes=0-3",
	})
	if resp.StatusCode != http.StatusPartialContent || body != "fLaC" {
		t.Fatalf("proxy range = %d %q, mau 206 'fLaC'", resp.StatusCode, body)
	}

	// Isolasi lintas akun tetap berlaku.
	resp, _ = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-proxy-bob/media?proxy=1", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("alice proxy track bob = %d, mau 404", resp.StatusCode)
	}
}

// TestAPILibraryTrackStreamEnforcesDailyQuotaAndExemptsVaultAndVVIP memastikan
// kuota harian dan slot stream aktif pada Web/Native Player & OpenSubsonic untuk
// katalog Global akun Free, sedangkan Vault Pribadi & tier VVIP/Owner bebas batas.
func TestAPILibraryTrackStreamEnforcesDailyQuotaAndExemptsVaultAndVVIP(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fakeMain := newMemR2Store()
	fakeMain.seed("Global/One.flac", []byte("fLaC-one"))
	fakeMain.seed("Global/Two.flac", []byte("fLaC-two"))
	fakeMain.seed("vault/alice/Own.flac", []byte("fLaC-own"))

	h := newHarnessWith(t, func(c *config.Config) {
		c.EncryptionKey = encKey
		c.DailyTracksPerIP = 1
		c.MediaConcurrency = 2
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "bank-music-flac"
	}, fakeMain)

	alice := h.newMember("alice", "rahasia-alice-123")
	vvip := h.newMember("sultan", "rahasia-sultan-123")
	tierVVIP := store.TierVVIP
	if err := store.UpdateUserQuota(h.db, vvip.ID, store.UserQuotaPatch{Tier: &tierVVIP}); err != nil {
		t.Fatalf("UpdateUserQuota vvip: %v", err)
	}

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-lim-g1", Path: "Global/One.flac", Title: "One",
		Artist: "Band", Album: "Album", Codec: "flac",
		SizeBytes: 2048, ContentHash: "h-lim-g1", Scope: store.TrackScopeGlobal,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-lim-g2", Path: "Global/Two.flac", Title: "Two",
		Artist: "Band", Album: "Album", Codec: "flac",
		SizeBytes: 4096, ContentHash: "h-lim-g2", Scope: store.TrackScopeGlobal,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-lim-vault", Path: "vault/alice/Own.flac", Title: "Own",
		Artist: "Alice", Album: "Vault", Codec: "flac",
		SizeBytes: 8192, ContentHash: "h-lim-v1",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})

	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")

	// 1. Track Global pertama (akun Free -> proxy /media) sukses (200), mencatat 1 track,
	// lalu byte dihitung akurat saat /media mengirim payload audio.
	resp, body := cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-lim-g1/stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"direct":false`) {
		t.Fatalf("stream global #1 = %d body=%s, mau 200 dengan direct:false", resp.StatusCode, body)
	}
	if snap := h.lim.Snapshot(); snap.TotalTracks != 1 || snap.GlobalBytes != 0 {
		t.Fatalf("snapshot tepat setelah /stream #1 = (bytes=%d, tracks=%d), mau (0, 1)", snap.GlobalBytes, snap.TotalTracks)
	}
	reqMedia, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/library/tracks/tr-lim-g1/media?proxy=1", nil)
	reqMedia.Header.Set("Range", "bytes=0-7")
	respMedia, err := cAlice.client.Do(reqMedia)
	if err != nil {
		t.Fatalf("media global #1: %v", err)
	}
	mediaBytes, _ := io.ReadAll(respMedia.Body)
	respMedia.Body.Close()
	if respMedia.StatusCode != http.StatusPartialContent || string(mediaBytes) != "fLaC-one" {
		t.Fatalf("media global #1 = %d %q, mau 206 'fLaC-one'", respMedia.StatusCode, string(mediaBytes))
	}
	if snap := h.lim.Snapshot(); snap.GlobalBytes != 8 || snap.TotalTracks != 1 {
		t.Fatalf("snapshot setelah /media #1 = (bytes=%d, tracks=%d), mau (8, 1)", snap.GlobalBytes, snap.TotalTracks)
	}

	// 2. Replay track yang sama tetap 200 & tidak menggandakan byte saat /stream dipanggil ulang.
	resp, _ = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-lim-g1/stream", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replay global #1 = %d, mau 200", resp.StatusCode)
	}
	if snap := h.lim.Snapshot(); snap.GlobalBytes != 8 {
		t.Fatalf("replay /stream menggandakan GlobalBytes menjadi %d, mau tetap 8", snap.GlobalBytes)
	}

	// 3. Track Global kedua melebihi kuota_per_ip=1 -> 429 Too Many Requests.
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-lim-g2/stream", nil, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("stream global #2 = %d body=%s, mau 429", resp.StatusCode, body)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 harus menyertakan header Retry-After")
	}

	// 4. Vault Pribadi milik Alice tetap bebas kuota (200 OK).
	resp, _ = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-lim-vault/stream", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream vault pribadi = %d, mau 200 (bebas kuota)", resp.StatusCode)
	}

	// 5. OpenSubsonic /rest/stream bagi Alice untuk Global #2 ditolak, sedangkan Vault tetap 302.
	resp, body = cAlice.do(http.MethodPost, "/api/v1/me/subsonic-token", nil, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mint subsonic token = %d %s", resp.StatusCode, body)
	}
	var subTok struct {
		AppPassword string `json:"app_password"`
	}
	_ = json.Unmarshal([]byte(body), &subTok)
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	subGlobalReq, err := http.NewRequest(http.MethodGet, h.srv.URL+"/rest/stream.view?u=alice&p="+subTok.AppPassword+"&id=tr-lim-g2&f=json", nil)
	if err != nil {
		t.Fatalf("new req subsonic global #2: %v", err)
	}
	subGlobalReq.Header.Set("Range", "bytes=0-3")
	subGlobalResp, err := noRedirect.Do(subGlobalReq)
	if err != nil {
		t.Fatalf("subsonic global #2: %v", err)
	}
	subGlobalBody, _ := io.ReadAll(subGlobalResp.Body)
	subGlobalResp.Body.Close()
	if !strings.Contains(string(subGlobalBody), "Daily track quota exceeded") {
		t.Fatalf("subsonic global #2 body = %s, mau mengandung Daily track quota exceeded", string(subGlobalBody))
	}
	subVaultResp, err := noRedirect.Get(h.srv.URL + "/rest/stream.view?u=alice&p=" + subTok.AppPassword + "&id=tr-lim-vault")
	if err != nil {
		t.Fatalf("subsonic vault: %v", err)
	}
	subVaultResp.Body.Close()
	if subVaultResp.StatusCode != http.StatusFound {
		t.Fatalf("subsonic vault status = %d, mau 302", subVaultResp.StatusCode)
	}

	// 6. Akun VVIP bebas kuota untuk seluruh katalog Global.
	cVVIP := newAPIClient(t, h)
	cVVIP.login("sultan", "rahasia-sultan-123")
	for _, tid := range []string{"tr-lim-g1", "tr-lim-g2"} {
		resp, _ = cVVIP.do(http.MethodGet, "/api/v1/library/tracks/"+tid+"/stream", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("vvip stream %s = %d, mau 200", tid, resp.StatusCode)
		}
	}
}

func TestAPIMeStatsUncappedAndLossyExcluded(t *testing.T) {
	h := newHarness(t)
	owner := h.newMember("ownerstat", "rahasia-owner-123")

	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "tr-stat-hires",
		Path:        "stat/hires.flac",
		Title:       "Master Track",
		Artist:      "Ariana Grande",
		Album:       "Eternal",
		DurationMS:  180_000,
		Codec:       "flac",
		SampleRate:  96000,
		BitDepth:    24,
		ContentHash: "h-stat-hires",
		Scope:       store.TrackScopeGlobal,
	}); err != nil {
		t.Fatalf("UpsertTrack hires: %v", err)
	}
	if _, err := store.UpsertTrack(h.db, store.Track{
		ID:          "tr-stat-aac",
		Path:        "stat/lossy.m4a",
		Title:       "Lossy Track",
		Artist:      "Linkin Park",
		Album:       "Single",
		DurationMS:  120_000,
		Codec:       "aac",
		SampleRate:  48000,
		BitDepth:    24, // sengaja 24 agar memastikan codec lossy tetap TIDAK dihitung Hi-Res
		ContentHash: "h-stat-aac",
		Scope:       store.TrackScopeGlobal,
	}); err != nil {
		t.Fatalf("UpsertTrack aac: %v", err)
	}

	// Masukkan 250 riwayat putar (150 Hi-Res FLAC + 100 lossy AAC) melampaui batas 200 /api/v1/history.
	for i := 0; i < 150; i++ {
		if err := store.RecordPlay(h.db, owner.ID, "tr-stat-hires", 180_000, "rust"); err != nil {
			t.Fatalf("RecordPlay hires %d: %v", i, err)
		}
	}
	for i := 0; i < 100; i++ {
		if err := store.RecordPlay(h.db, owner.ID, "tr-stat-aac", 120_000, "rust"); err != nil {
			t.Fatalf("RecordPlay aac %d: %v", i, err)
		}
	}

	c := newAPIClient(t, h)
	c.login("ownerstat", "rahasia-owner-123")
	resp, body := c.do(http.MethodGet, "/api/v1/me/stats?limit=5", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/me/stats = %d body=%s", resp.StatusCode, body)
	}
	var got struct {
		TotalPlays    int64  `json:"total_plays"`
		UniqueTracks  int64  `json:"unique_tracks"`
		TotalListenMS int64  `json:"total_listen_ms"`
		UniqueArtists int64  `json:"unique_artists"`
		HiResPct      int    `json:"hires_pct"`
		HistoryCapped bool   `json:"history_capped"`
		TopAlbum      string `json:"top_album"`
		TopAlbumPlays int64  `json:"top_album_plays"`
		TopArtists    []struct {
			Artist string  `json:"artist"`
			Plays  int64   `json:"plays"`
			Ratio  float64 `json:"ratio"`
		} `json:"top_artists"`
		TopSongs []struct {
			Plays int64          `json:"plays"`
			Track map[string]any `json:"track"`
		} `json:"top_songs"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode stats: %v body=%s", err, body)
	}
	if got.TotalPlays != 250 {
		t.Fatalf("total_plays = %d, mau 250", got.TotalPlays)
	}
	if got.HistoryCapped {
		t.Fatalf("history_capped = true, mau false")
	}
	if got.UniqueTracks != 2 || got.UniqueArtists != 2 {
		t.Fatalf("unique tracks/artists = %d/%d, mau 2/2", got.UniqueTracks, got.UniqueArtists)
	}
	wantListen := int64(150*180_000 + 100*120_000)
	if got.TotalListenMS != wantListen {
		t.Fatalf("total_listen_ms = %d, mau %d", got.TotalListenMS, wantListen)
	}
	if got.HiResPct != 60 {
		t.Fatalf("hires_pct = %d, mau 60 (AAC harus dikecualikan)", got.HiResPct)
	}
	if got.TopAlbum != "Eternal" || got.TopAlbumPlays != 150 {
		t.Fatalf("top_album = %q (%d), mau Eternal (150)", got.TopAlbum, got.TopAlbumPlays)
	}
	if len(got.TopArtists) != 2 || got.TopArtists[0].Artist != "Ariana Grande" || got.TopArtists[0].Plays != 150 {
		t.Fatalf("top_artists = %+v", got.TopArtists)
	}
	if len(got.TopSongs) != 2 || got.TopSongs[0].Plays != 150 || got.TopSongs[0].Track["id"] != "tr-stat-hires" {
		t.Fatalf("top_songs = %+v", got.TopSongs)
	}

	// Cek endpoint periode grafik: day (24), week (7), month (30), year (12).
	for _, tc := range []struct {
		period string
		wantN  int
	}{
		{"day", 24},
		{"week", 7},
		{"month", 30},
		{"year", 12},
	} {
		resp, body = c.do(http.MethodGet, "/api/v1/me/stats?limit=5&period="+tc.period+"&tz=Asia/Jakarta&tz_offset=420", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/me/stats?period=%s = %d body=%s", tc.period, resp.StatusCode, body)
		}
		var per struct {
			Period        string `json:"period"`
			TotalPlays    int64  `json:"total_plays"`
			HistoryCapped bool   `json:"history_capped"`
			Series        []struct {
				Key   string `json:"key"`
				Label string `json:"label"`
				Plays int64  `json:"plays"`
			} `json:"series"`
		}
		if err := json.Unmarshal([]byte(body), &per); err != nil {
			t.Fatalf("decode period=%s: %v", tc.period, err)
		}
		if per.Period != tc.period || per.HistoryCapped || len(per.Series) != tc.wantN || per.TotalPlays != 250 {
			t.Fatalf("period=%s mismatch: period=%q capped=%v len=%d plays=%d", tc.period, per.Period, per.HistoryCapped, len(per.Series), per.TotalPlays)
		}
	}
}

func TestPublicStreamAllowsOwnerDownloadOnly(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fakeMain := newMemR2Store()
	payload := []byte("fLaC-owner-stream-only-download-test")
	fakeMain.seed("vault/alice/PubStream.flac", payload)

	h := newHarnessWith(t, func(c *config.Config) {
		c.EncryptionKey = encKey
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "main-bucket"
	}, fakeMain)

	alice := h.newMember("alice", "rahasia-alice-123")
	_ = h.newMember("bob", "rahasia-bob-123")

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-pub-stream-own", Path: "vault/alice/PubStream.flac", Title: "Own Stream",
		Artist: "Alice", Album: "Singles", Codec: "flac",
		SizeBytes: int64(len(payload)), ContentHash: "h-pub-stream-own",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	if _, err := store.SetTracksVisibility(h.db, alice.ID, []string{"tr-pub-stream-own"}, store.TrackVisibilityPublicStream); err != nil {
		t.Fatalf("publish public_stream: %v", err)
	}

	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")
	cBob := newAPIClient(t, h)
	cBob.login("bob", "rahasia-bob-123")
	cOwner := newAPIClient(t, h)
	cOwner.login(testOwnerUsername, testAdminPassword)

	// 1. Alice (pemilik Vault) boleh mengunduh track public_stream miliknya sendiri.
	resp, body := cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":true`) {
		t.Fatalf("alice track detail = %d %s, mau download_allowed:true", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/me/vault/tracks", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":true`) {
		t.Fatalf("alice vault tracks = %d %s, mau download_allowed:true", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"direct":true`) {
		t.Fatalf("alice stream = %d %s, mau direct:true", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/media?proxy=1&download=1", nil, nil)
	if resp.StatusCode != http.StatusOK || body != string(payload) {
		t.Fatalf("alice media download = %d len=%d, mau 200", resp.StatusCode, len(body))
	}

	// 2. Bob (non-pemilik) hanya boleh Range stream, tidak boleh download.
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) {
		t.Fatalf("bob track detail = %d %s, mau download_allowed:false", resp.StatusCode, body)
	}
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"direct":false`) {
		t.Fatalf("bob stream = %d %s, mau direct:false", resp.StatusCode, body)
	}
	resp, _ = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/media?proxy=1&download=1", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bob media download=1 = %d, mau 403", resp.StatusCode)
	}
	resp, _ = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/media?proxy=1", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bob media non-range = %d, mau 403", resp.StatusCode)
	}
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/media?proxy=1", nil, map[string]string{
		"Range": "bytes=0-3",
	})
	if resp.StatusCode != http.StatusPartialContent || body != "fLaC" {
		t.Fatalf("bob media range = %d %q, mau 206 'fLaC'", resp.StatusCode, body)
	}

	// 3. Owner server (bukan pemilik Vault Alice) juga tidak boleh mengunduh track public_stream Alice.
	resp, body = cOwner.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) {
		t.Fatalf("owner track detail = %d %s, mau download_allowed:false", resp.StatusCode, body)
	}
	resp, _ = cOwner.do(http.MethodGet, "/api/v1/library/tracks/tr-pub-stream-own/media?proxy=1&download=1", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("owner media download=1 = %d, mau 403", resp.StatusCode)
	}
}

func TestAPIVaultTrackMetadataPatchAndIsolation(t *testing.T) {
	h := newHarness(t)
	alice := h.newMember("alice", "rahasia-alice-123")
	bob := h.newMember("bob", "rahasia-bob-123")

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-meta-a", Path: "vault/alice/Numb.flac", Title: "Numb / Encore",
		Artist: "Jay Z, Jay-Z, LINKIN PARK", Album: "Papercuts",
		AlbumArtist: "Jay Z, Jay-Z, LINKIN PARK", TrackNo: 3, Codec: "flac",
		SizeBytes: 30 << 20, ContentHash: "h-meta-a",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-meta-b", Path: "vault/bob/Other.flac", Title: "Other",
		Artist: "Bob", Album: "Bob Album", Codec: "flac",
		SizeBytes: 10 << 20, ContentHash: "h-meta-b",
		Scope: store.TrackScopePersonal, OwnerUserID: &bob.ID,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-meta-global", Path: "Global/Song.flac", Title: "Global Song",
		Artist: "Global Artist", Album: "Global Album", Codec: "flac",
		SizeBytes: 12 << 20, ContentHash: "h-meta-g",
		Scope: store.TrackScopeGlobal,
	})

	cAlice := newAPIClient(t, h)
	cAlice.login("alice", "rahasia-alice-123")
	cBob := newAPIClient(t, h)
	cBob.login("bob", "rahasia-bob-123")

	// 1. Alice perbarui artis + album (track_no=0 harus mempertahankan nilai lama = 3).
	resp, body := cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"title":    "Numb / Encore",
		"artist":   "Linkin Park",
		"album":    "Papercuts",
		"track_no": 0,
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, `"artist":"Linkin Park"`) ||
		!strings.Contains(body, `"album_artist":"Linkin Park"`) ||
		!strings.Contains(body, `"track_no":3`) {
		t.Fatalf("alice patch metadata = %d %s", resp.StatusCode, body)
	}

	// 2. Pengelompokan album & pencarian FTS5 ikut terbarui.
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/albums?scope=personal", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"artist":"Linkin Park"`) || strings.Contains(body, "Jay Z") {
		t.Fatalf("albums personal setelah patch = %d %s", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodGet, "/api/v1/library/tracks?scope=personal&q=Linkin", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"id":"tr-meta-a"`) {
		t.Fatalf("fts5 search setelah patch = %d %s", resp.StatusCode, body)
	}

	// 3. Validasi title / artist kosong (hanya spasi) -> 400.
	resp, _ = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"title": "   ",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty title = %d, mau 400", resp.StatusCode)
	}
	resp, _ = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"artist": "   ",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty artist = %d, mau 400", resp.StatusCode)
	}

	// 4. Isolasi lintas user & katalog global -> 404.
	resp, _ = cBob.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"artist": "Hacked",
	}, cBob.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bob patch alice track = %d, mau 404", resp.StatusCode)
	}
	resp, _ = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-global", map[string]any{
		"artist": "Hacked",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("alice patch global track = %d, mau 404", resp.StatusCode)
	}

	// 5. track_no > 0 memperbarui nomor track.
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"track_no": 5,
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"track_no":5`) {
		t.Fatalf("update track_no = %d %s", resp.StatusCode, body)
	}

	// 6. Edit title pada track kompilasi (artist sama) tidak menimpa album_artist.
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-meta-comp", Path: "vault/alice/Comp.flac", Title: "Orig Comp",
		Artist: "Daft Punk", Album: "OST Mix", AlbumArtist: "Various Artists",
		TrackNo: 0, Codec: "flac", SizeBytes: 10 << 20, ContentHash: "h-meta-comp",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	if _, err := h.db.Exec(`UPDATE tracks SET track_no = NULL WHERE id = 'tr-meta-comp'`); err != nil {
		t.Fatalf("set track_no null: %v", err)
	}
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-comp", map[string]any{
		"title":    "Renamed Comp",
		"artist":   "Daft Punk",
		"track_no": 0,
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, `"title":"Renamed Comp"`) ||
		!strings.Contains(body, `"album_artist":"Various Artists"`) {
		t.Fatalf("compilation edit overwrote album_artist = %d %s", resp.StatusCode, body)
	}
	var trackNoNull int
	if err := h.db.QueryRow(`SELECT CASE WHEN track_no IS NULL THEN 1 ELSE 0 END FROM tracks WHERE id = 'tr-meta-comp'`).Scan(&trackNoNull); err != nil {
		t.Fatalf("check track_no null: %v", err)
	}
	if trackNoNull != 1 {
		t.Fatalf("track_no NULL berubah menjadi non-NULL setelah edit metadata lain")
	}

	// 7. track_no: null menghapus nomor track yang sudah ada secara eksplisit.
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/vault/tracks/tr-meta-a", map[string]any{
		"track_no": nil,
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `"track_no":5`) {
		t.Fatalf("clear track_no = %d %s", resp.StatusCode, body)
	}
	var clearedNull int
	if err := h.db.QueryRow(`SELECT CASE WHEN track_no IS NULL THEN 1 ELSE 0 END FROM tracks WHERE id = 'tr-meta-a'`).Scan(&clearedNull); err != nil {
		t.Fatalf("check cleared track_no null: %v", err)
	}
	if clearedNull != 1 {
		t.Fatalf("track_no=null gagal mengosongkan kolom track_no di DB")
	}
}

func TestAPIRegisterSecurityAndHardening(t *testing.T) {
	h := newHarnessWith(t, func(c *config.Config) {
		c.WebOrigins = []string{"https://app.contoh.test"}
	})
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	validPW := strings.Repeat("p", store.MinPasswordLen)

	// 1. Matikan registrasi publik -> session melaporkan false & POST /api/v1/register wajib 403.
	resp, body := owner.do(http.MethodPut, "/api/v1/settings", map[string]any{
		"durasi_maksimal_key": 30,
		"kuota_per_ip":        120,
		"kuota_maks_per_key":  60,
		"budget_harian":       20,
		"stream_bersamaan":    3,
		"buat_key_per_jam":    5,
		"allow_registration":  0,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable registration = %d %s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, h, http.MethodGet, "/api/v1/session", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"registration_open":false`) {
		t.Fatalf("GET session saat ditutup = %d %s", resp.StatusCode, body)
	}
	// Simulasi Postman/Insomnia langsung ke endpoint registrasi (tanpa cookie/Origin).
	resp, body = doJSON(t, h, http.MethodPost, "/api/v1/register", map[string]any{
		"username": "intruder",
		"password": validPW,
	}, nil)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"registration_disabled"`) {
		t.Fatalf("POST register saat ditutup = %d %s, mau 403 registration_disabled", resp.StatusCode, body)
	}

	// 2. Buka kembali registrasi -> cek Origin asing, Content-Type non-JSON, email ketat, trailing JSON, dan rate limit.
	resp, body = owner.do(http.MethodPut, "/api/v1/settings", map[string]any{
		"durasi_maksimal_key": 30,
		"kuota_per_ip":        120,
		"kuota_maks_per_key":  60,
		"budget_harian":       20,
		"stream_bersamaan":    3,
		"buat_key_per_jam":    5,
		"allow_registration":  1,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable registration = %d %s", resp.StatusCode, body)
	}

	regBody := func(name, cred, email string) map[string]any {
		m := map[string]any{"username": name}
		if email != "" {
			m["email"] = email
		}
		m["password"] = cred
		return m
	}

	resp, _ = doJSON(t, h, http.MethodPost, "/api/v1/register", regBody("badorg", validPW, ""), map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("register origin asing = %d, mau 403", resp.StatusCode)
	}

	formVals := url.Values{}
	formVals.Set("username", "form")
	formVals.Set("password", validPW)
	reqForm, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/api/v1/register", strings.NewReader(formVals.Encode()))
	reqForm.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	respForm, err := h.web.Do(reqForm)
	if err != nil {
		t.Fatalf("form register: %v", err)
	}
	respForm.Body.Close()
	if respForm.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("register form content-type = %d, mau 415", respForm.StatusCode)
	}

	// Percobaan 1: email tanpa domain bertitik -> 400.
	resp, _ = doJSON(t, h, http.MethodPost, "/api/v1/register", regBody("bademail", validPW, "user@localhost"), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("register email invalid = %d, mau 400", resp.StatusCode)
	}

	// Percobaan 2: trailing JSON garbage -> 400.
	trailPayload, err := json.Marshal(regBody("trail", validPW, ""))
	if err != nil {
		t.Fatal(err)
	}
	trailPayload = append(trailPayload, []byte(" {}")...)
	reqTrail, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/api/v1/register", bytes.NewReader(trailPayload))
	reqTrail.Header.Set("Content-Type", "application/json")
	respTrail, err := h.web.Do(reqTrail)
	if err != nil {
		t.Fatalf("trailing json register: %v", err)
	}
	respTrail.Body.Close()
	if respTrail.StatusCode != http.StatusBadRequest {
		t.Fatalf("register trailing json = %d, mau 400", respTrail.StatusCode)
	}

	// Percobaan 3: registrasi valid -> 201.
	resp, body = doJSON(t, h, http.MethodPost, "/api/v1/register", regBody("newmember", validPW, "member@banksal.test"), nil)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"email":"member@banksal.test"`) {
		t.Fatalf("register valid = %d %s", resp.StatusCode, body)
	}

	// Percobaan 4 & 5 masih di bawah batas 5/jam; percobaan ke-6 wajib 429.
	for i := 0; i < 2; i++ {
		_, _ = doJSON(t, h, http.MethodPost, "/api/v1/register", regBody("spam"+strconv.Itoa(i), validPW, ""), nil)
	}
	resp, _ = doJSON(t, h, http.MethodPost, "/api/v1/register", regBody("spamlimit", validPW, ""), nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("register ke-6 dalam 1 jam = %d, mau 429", resp.StatusCode)
	}

	// 3. Avatar upload menolak HTML yang menyamar sebagai Content-Type: image/png.
	fakeReq, _ := http.NewRequest(http.MethodPut, h.srv.URL+"/api/v1/me/avatar", strings.NewReader("<html><script>alert(1)</script></html>"))
	fakeReq.Header.Set("Content-Type", "image/png")
	fakeReq.Header.Set("X-CSRF-Token", owner.csrf)
	fakeResp, err := owner.client.Do(fakeReq)
	if err != nil {
		t.Fatalf("spoof avatar: %v", err)
	}
	fakeResp.Body.Close()
	if fakeResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("spoofed avatar html = %d, mau 400", fakeResp.StatusCode)
	}

	// 4. Rate limit brute force ganti kata sandi.
	for i := 0; i < 5; i++ {
		resp, _ = owner.do(http.MethodPost, "/api/v1/me/password", map[string]any{
			"current_password": strings.Repeat("w", store.MinPasswordLen),
			"new_password":     validPW,
		}, owner.csrfHeader())
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("wrong current password %d = %d, mau 403", i, resp.StatusCode)
		}
	}
	resp, _ = owner.do(http.MethodPost, "/api/v1/me/password", map[string]any{
		"current_password": testAdminPassword,
		"new_password":     validPW,
	}, owner.csrfHeader())
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("password change setelah 5 salah = %d, mau 429", resp.StatusCode)
	}
}

func TestAPIDownloadDenyReasonDistinction(t *testing.T) {
	encKey, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fakeMain := newMemR2Store()
	payload := []byte("fLaC-download-reason-test")
	fakeMain.seed("global/Song.flac", payload)
	fakeMain.seed("vault/alice/PubStream.flac", payload)

	h := newHarnessWith(t, func(c *config.Config) {
		c.EncryptionKey = encKey
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "main-bucket"
	}, fakeMain)

	pwAlice := strings.Repeat("a", store.MinPasswordLen)
	pwFree := strings.Repeat("f", store.MinPasswordLen)
	pwPro := strings.Repeat("p", store.MinPasswordLen)
	alice := h.newMember("dlalice", pwAlice)
	_ = h.newMember("dlfree", pwFree)
	pro := h.newMember("dlpro", pwPro)

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-dl-global", Path: "global/Song.flac", Title: "Global Song",
		Artist: "Global", Album: "Catalog", Codec: "flac",
		SizeBytes: int64(len(payload)), ContentHash: "h-dl-global",
		Scope: store.TrackScopeGlobal,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-dl-owner-stream", Path: "vault/alice/PubStream.flac", Title: "Stream Only Song",
		Artist: "Alice", Album: "Vault", Codec: "flac",
		SizeBytes: int64(len(payload)), ContentHash: "h-dl-owner-stream",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	if _, err := store.SetTracksVisibility(h.db, alice.ID, []string{"tr-dl-owner-stream"}, store.TrackVisibilityPublicStream); err != nil {
		t.Fatalf("publish public_stream: %v", err)
	}

	cOwner := newAPIClient(t, h)
	cOwner.login(testOwnerUsername, testAdminPassword)
	cFree := newAPIClient(t, h)
	cFree.login("dlfree", pwFree)
	cPro := newAPIClient(t, h)
	cPro.login("dlpro", pwPro)

	// Upgrade dlpro ke tier pro.
	resp, body := cOwner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(pro.ID, 10)+"/quota", map[string]any{
		"tier": "pro",
	}, cOwner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upgrade pro = %d %s", resp.StatusCode, body)
	}

	// Free user pada track Global -> tier_upgrade_required, direct:false, media?download=1 -> 403 tier_download_disabled.
	resp, body = cFree.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-global", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) || !strings.Contains(body, `"download_deny_reason":"tier_upgrade_required"`) {
		t.Fatalf("free global track = %d %s", resp.StatusCode, body)
	}
	resp, body = cFree.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-global/stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"direct":false`) {
		t.Fatalf("free global stream must proxy = %d %s", resp.StatusCode, body)
	}
	resp, body = cFree.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-global/media?proxy=1&download=1", nil, nil)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"tier_download_disabled"`) {
		t.Fatalf("free global download = %d %s", resp.StatusCode, body)
	}
	// Tanpa download=1 dan tanpa Range: tetap wajib 403 (bukan 302 presigned atau unduh penuh proxy).
	noRedirect := &http.Client{
		Jar: cFree.client.Jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	for _, path := range []string{
		"/api/v1/library/tracks/tr-dl-global/media",
		"/api/v1/library/tracks/tr-dl-global/media?proxy=1",
	} {
		req, _ := http.NewRequest(http.MethodGet, h.srv.URL+path, nil)
		r, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden || !strings.Contains(string(raw), `"tier_download_disabled"`) {
			t.Fatalf("free %s tanpa Range = %d %s, mau 403 tier_download_disabled", path, r.StatusCode, string(raw))
		}
	}
	// Dengan Range header: streaming bertahap tetap diizinkan (206), tanpa 302 presigned.
	reqRange, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/library/tracks/tr-dl-global/media", nil)
	reqRange.Header.Set("Range", "bytes=0-3")
	rRange, err := noRedirect.Do(reqRange)
	if err != nil {
		t.Fatalf("free range stream: %v", err)
	}
	rangeBody, _ := io.ReadAll(rRange.Body)
	rRange.Body.Close()
	if rRange.StatusCode != http.StatusPartialContent || string(rangeBody) != "fLaC" {
		t.Fatalf("free range stream = %d %q, mau 206 'fLaC'", rRange.StatusCode, string(rangeBody))
	}

	// Free user pada track public_stream milik Alice -> owner_stream_only (prioritas pemilik di atas tier!).
	resp, body = cFree.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-owner-stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":false`) || !strings.Contains(body, `"download_deny_reason":"owner_stream_only"`) {
		t.Fatalf("free owner stream_only track = %d %s", resp.StatusCode, body)
	}
	resp, body = cFree.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-owner-stream/media?proxy=1&download=1", nil, nil)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"stream_only"`) {
		t.Fatalf("free owner stream_only download = %d %s", resp.StatusCode, body)
	}

	// Pro user pada track Global -> boleh download (download_allowed:true, tanpa download_deny_reason).
	resp, body = cPro.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-global", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":true`) || strings.Contains(body, "download_deny_reason") {
		t.Fatalf("pro global track = %d %s", resp.StatusCode, body)
	}
	// Pro user pada track public_stream milik Alice -> tetap owner_stream_only!
	resp, body = cPro.do(http.MethodGet, "/api/v1/library/tracks/tr-dl-owner-stream", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_deny_reason":"owner_stream_only"`) {
		t.Fatalf("pro owner stream_only track = %d %s", resp.StatusCode, body)
	}
}

func TestStreamWorkerSigningAndBYOPublicDownload(t *testing.T) {
	fakeMain := newMemR2Store()
	fakeBYO := newMemR2Store()
	payload := append([]byte("fLaC"), bytes.Repeat([]byte{9}, 64)...)
	fakeMain.seed("global/Worker.flac", payload)
	fakeBYO.seed("byo/Shared.flac", payload)

	encKeyStr, err := secretbox.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	workerSecret := strings.Join([]string{"worker", "test", "secret", "0123456789abcdef012345"}, "-")
	h := newHarnessWith(t, func(c *config.Config) {
		c.R2AccountID = "acct"
		c.R2Endpoint = "https://r2.test"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "bkt"
		c.R2Prefix = "music"
		c.EncryptionKey = encKeyStr
		c.StreamWorkerURL = "https://stream.banksal.my.id"
		c.StreamWorkerSecret = workerSecret
		c.StreamWorkerTTLSeconds = 600
		c.StreamWorkerMaxChunkBytes = 2 * 1024 * 1024
	}, fakeMain)
	h.srv.Config.Handler = console.NewWithOptions(h.db, h.cfg, console.Options{
		Limits:  h.lim,
		Storage: fakeMain,
		BYOStorageFactor: func(_ store.UserStorage, _, _ string) (storage.Store, error) {
			return fakeBYO, nil
		},
		Now: h.clock.Now,
	})

	alicePw := strings.Join([]string{"rahasia", "alice", "worker"}, "-")
	bobPw := strings.Join([]string{"rahasia", "bob", "worker"}, "-")
	alice := h.newMember("w_alice", alicePw)
	_ = h.newMember("w_bob", bobPw)
	byoOn := true
	if err := store.UpdateUserQuota(h.db, alice.ID, store.UserQuotaPatch{BYOStorageEnabled: &byoOn}); err != nil {
		t.Fatal(err)
	}
	encKey, _ := secretbox.ParseKey(encKeyStr)
	akEnc, _ := secretbox.Seal(encKey, []byte("byo-ak"), []byte("user:"+strconv.FormatInt(alice.ID, 10)+":byo:access_key"))
	skEnc, _ := secretbox.Seal(encKey, []byte("byo-sk"), []byte("user:"+strconv.FormatInt(alice.ID, 10)+":byo:secret_key"))
	byoSt, err := store.UpsertUserStorage(h.db, store.UserStorage{
		UserID: alice.ID, Label: "Alice R2", Provider: "r2",
		Endpoint: "https://alice.r2.cloudflarestorage.com", Bucket: "alice-bkt", Region: "auto",
		AccessKeyEnc: akEnc, SecretKeyEnc: skEnc,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-w-global", Path: "global/Worker.flac", Title: "Worker Song",
		Artist: "Global", Album: "Catalog", Codec: "flac",
		SizeBytes: int64(len(payload)), ContentHash: "h-w-global",
		Scope: store.TrackScopeGlobal,
	})
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-w-byo", Path: "byo/Shared.flac", Title: "BYO Song",
		Artist: "Alice", Album: "BYO", Codec: "flac",
		SizeBytes: int64(len(payload)), ContentHash: "h-w-byo",
		Scope: store.TrackScopePersonal, OwnerUserID: &alice.ID, StorageID: &byoSt.ID,
	})

	cAlice := newAPIClient(t, h)
	cAlice.login("w_alice", alicePw)
	cBob := newAPIClient(t, h)
	cBob.login("w_bob", bobPw)

	// Free user Bob streaming Global catalog must receive a valid signed Worker URL with R2Prefix.
	resp, body := cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-w-global/stream", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob global stream = %d %s", resp.StatusCode, body)
	}
	var stResp struct {
		URL       string `json:"url"`
		Direct    bool   `json:"direct"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.Unmarshal([]byte(body), &stResp); err != nil {
		t.Fatal(err)
	}
	if stResp.Direct || !strings.HasPrefix(stResp.URL, "https://stream.banksal.my.id/stream?") || stResp.ExpiresIn != 600 {
		t.Fatalf("unexpected worker stream response: %+v", stResp)
	}
	if strings.Contains(stResp.URL, "r2.signed.example") {
		t.Fatalf("raw R2 URL leaked in worker response: %s", stResp.URL)
	}
	parsed, err := url.Parse(stResp.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("key") != "music/global/Worker.flac" {
		t.Fatalf("worker key = %q, want music/global/Worker.flac", q.Get("key"))
	}
	mac := hmac.New(sha256.New, []byte(workerSecret))
	mac.Write([]byte(q.Get("key") + "\n" + q.Get("tid") + "\n" + q.Get("uid") + "\n" + q.Get("exp") + "\n" + q.Get("max")))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if q.Get("sig") != wantSig {
		t.Fatalf("worker sig = %q, want %q", q.Get("sig"), wantSig)
	}
	if fakeMain.openCalls != 0 || fakeMain.streamCalls != 0 {
		t.Fatalf("server store touched for worker stream: opens=%d streams=%d", fakeMain.openCalls, fakeMain.streamCalls)
	}

	// BYO tracks must reject public_stream and accept public_download.
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/vault/visibility", map[string]any{
		"track_ids":  []string{"tr-w-byo"},
		"visibility": "public_stream",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"byo_stream_only_unsupported"`) {
		t.Fatalf("BYO public_stream = %d %s, want 400 byo_stream_only_unsupported", resp.StatusCode, body)
	}
	resp, body = cAlice.do(http.MethodPatch, "/api/v1/me/vault/visibility", map[string]any{
		"track_ids":  []string{"tr-w-byo"},
		"visibility": "public_download",
	}, cAlice.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BYO public_download = %d %s", resp.StatusCode, body)
	}

	// Free user Bob gets direct presigned URL to Alice's BYO R2 bucket for public_download without credentials.
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-w-byo", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"download_allowed":true`) {
		t.Fatalf("bob BYO public_download track = %d %s", resp.StatusCode, body)
	}
	resp, body = cBob.do(http.MethodGet, "/api/v1/library/tracks/tr-w-byo/stream", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob BYO public_download stream = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"direct":true`) || !strings.Contains(body, "https://r2.signed.example/byo/Shared.flac") {
		t.Fatalf("bob BYO stream should be direct presigned R2, got %s", body)
	}
	if strings.Contains(body, "byo-ak") || strings.Contains(body, "byo-sk") {
		t.Fatalf("BYO credentials leaked in stream response: %s", body)
	}
	if fakeBYO.openCalls != 0 || fakeBYO.streamCalls != 0 {
		t.Fatalf("BYO store proxied on VPS: opens=%d streams=%d", fakeBYO.openCalls, fakeBYO.streamCalls)
	}
}

func TestMediaProxyUsesRangeStreamer(t *testing.T) {
	fake := newMemR2Store()
	payload := append([]byte("fLaC"), bytes.Repeat([]byte{0x5A}, 512*1024)...)
	fake.seed("global/HiRes.flac", payload)

	h := newHarnessWith(t, func(c *config.Config) {
		c.R2AccountID = "acct"
		c.R2AccessKeyID = "ak"
		c.R2SecretAccessKey = "sk"
		c.R2Bucket = "bucket"
	}, fake)
	_, _ = store.UpsertTrack(h.db, store.Track{
		ID: "tr-hr-range", Path: "global/HiRes.flac", Title: "HiRes Track",
		Artist: "Studio", Album: "Master", Codec: "flac",
		SampleRate: 192000, BitDepth: 24, Channels: 2,
		SizeBytes: int64(len(payload)), ContentHash: "h-hr-range",
		Scope: store.TrackScopeGlobal,
	})

	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	// Bounded Range request uses StreamRange directly (1 call, 0 Open calls).
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/library/tracks/tr-hr-range/media?proxy=1", nil)
	req.Header.Set("Range", "bytes=0-131071")
	resp, err := owner.client.Do(req)
	if err != nil {
		t.Fatalf("GET range: %v", err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
	if !bytes.Equal(got, payload[:131072]) {
		t.Fatalf("range body mismatch (%d bytes)", len(got))
	}
	if wantCR := fmt.Sprintf("bytes 0-131071/%d", len(payload)); resp.Header.Get("Content-Range") != wantCR {
		t.Fatalf("Content-Range = %q, want %q", resp.Header.Get("Content-Range"), wantCR)
	}
	if resp.Header.Get("Last-Modified") == "" {
		t.Fatalf("expected Last-Modified header on 206 range response")
	}
	if fake.streamRangeCalls != 1 || fake.openCalls != 0 {
		t.Fatalf("streamRangeCalls=%d openCalls=%d, want 1 and 0", fake.streamRangeCalls, fake.openCalls)
	}

	// Out-of-bounds Range returns 416 with Content-Range.
	reqBad, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/library/tracks/tr-hr-range/media?proxy=1", nil)
	reqBad.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(payload)+100))
	respBad, err := owner.client.Do(reqBad)
	if err != nil {
		t.Fatalf("GET out-of-bounds range: %v", err)
	}
	respBad.Body.Close()
	if respBad.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("out-of-bounds status = %d, want 416", respBad.StatusCode)
	}
}
