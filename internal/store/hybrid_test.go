package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMigrateV6ToV7PreservesTracksAndFTS membuktikan upgrade DB produksi v6 → v7
// mempertahankan seluruh track, sampul, dan pencarian FTS5 tanpa kehilangan data.
func TestMigrateV6ToV7PreservesTracksAndFTS(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v6.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	// Terapkan migrasi 1..6 saja (kondisi sebelum v7).
	for v := 0; v < 6; v++ {
		if err := apply(db, v+1, migrations[v].ddl); err != nil {
			t.Fatalf("apply v%d: %v", v+1, err)
		}
	}

	now := time.Now().Unix()
	coverHash := strings.Repeat("a", 64)
	if _, err := db.Exec(
		`INSERT INTO covers (hash, mime, data, created_at) VALUES (?, 'image/jpeg', ?, ?)`,
		coverHash, []byte("jpeg-bytes"), now,
	); err != nil {
		t.Fatalf("insert cover v6: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO tracks (id, path, title, artist, album, codec, size_bytes, content_hash, cover_hash, isrc, added_at, updated_at)
		VALUES ('tr-v6', 'Ariana/dandelion.flac', 'Dandelion', 'Ariana Grande', 'eternal sunshine', 'flac', 123456, 'hash-v6', ?, 'US1234', ?, ?)`,
		coverHash, now, now,
	); err != nil {
		t.Fatalf("insert track v6: %v", err)
	}

	// Jalankan Migrate ke v7.
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v6→v7: %v", err)
	}

	got, err := GetTrack(db, "tr-v6")
	if err != nil {
		t.Fatalf("GetTrack setelah v7: %v", err)
	}
	if got.Scope != TrackScopeGlobal || got.OwnerUserID != nil || got.StorageID != nil {
		t.Fatalf("track lama harus jadi global tanpa owner/storage: %+v", got)
	}
	if got.CoverHash != coverHash || got.ISRC != "US1234" {
		t.Fatalf("metadata cover/isrc hilang: %+v", got)
	}

	hits, err := SearchTracks(db, "dandelion", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "tr-v6" {
		t.Fatalf("FTS5 setelah rebuild gagal menemukan track v6: err=%v hits=%+v", err, hits)
	}
}

// TestHybridVaultIsolation membuktikan isolasi ketat antar akun:
//   - User A dan User B boleh mengunggah file dengan content_hash identik di Vault masing-masing.
//   - User A tidak pernah bisa melihat, mencari, memutar, atau menghapus track pribadi User B.
//   - Jalur Global (dipakai Addon :8081) tidak pernah membocorkan track Vault Pribadi.
func TestHybridVaultIsolation(t *testing.T) {
	db := newTestDB(t)

	userA, err := CreateUser(db, CreateUserInput{Username: "alice", Password: "password-alice-123"})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	userB, err := CreateUser(db, CreateUserInput{Username: "bob", Password: "password-bob-123"})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	// 1 track global + 2 track pribadi dengan content_hash yang SAMA persis (file beli resmi identik).
	sharedHash := "deadbeef-identical-flac-purchase"
	if out, err := UpsertTrack(db, Track{
		ID:          "tr-global",
		Path:        "Global/Sunset.flac",
		Title:       "Sunset Horizon",
		Artist:      "Band Global",
		Codec:       "flac",
		SizeBytes:   50 << 20,
		ContentHash: "hash-global",
	}); err != nil || out != TrackInserted {
		t.Fatalf("insert global: out=%v err=%v", out, err)
	}

	if out, err := UpsertTrack(db, Track{
		ID:           "tr-alice",
		Path:         "vault/alice/Sunset.flac",
		Title:        "Sunset Private Alice",
		Artist:       "Artis Khusus",
		Codec:        "flac",
		SizeBytes:    40 << 20,
		ContentHash:  sharedHash,
		Scope:        TrackScopePersonal,
		OwnerUserID:  &userA.ID,
		LyricsText:   "[00:01.00]Private lyric",
		LyricsSynced: true,
	}); err != nil || out != TrackInserted {
		t.Fatalf("insert alice: out=%v err=%v", out, err)
	}

	if out, err := UpsertTrack(db, Track{
		ID:          "tr-bob",
		Path:        "vault/bob/Sunset.flac",
		Title:       "Sunset Private Bob",
		Artist:      "Artis Khusus",
		Codec:       "flac",
		SizeBytes:   40 << 20,
		ContentHash: sharedHash, // sama persis dengan milik Alice!
		Scope:       TrackScopePersonal,
		OwnerUserID: &userB.ID,
	}); err != nil || out != TrackInserted {
		t.Fatalf("insert bob dengan hash sama harus berhasil: out=%v err=%v", out, err)
	}

	// Addon / Global search tidak boleh menampilkan track pribadi siapa pun.
	globalHits, err := SearchTracks(db, "sunset", 20)
	if err != nil || len(globalHits) != 1 || globalHits[0].ID != "tr-global" {
		t.Fatalf("SearchTracks global bocor: err=%v hits=%+v", err, globalHits)
	}
	if _, err := GetGlobalTrack(db, "tr-alice"); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("GetGlobalTrack(tr-alice) = %v, mau ErrTrackNotFound", err)
	}

	// Visibilitas per user.
	if _, err := GetTrackVisible(db, "tr-alice", userA.ID); err != nil {
		t.Fatalf("alice harus bisa baca tr-alice: %v", err)
	}
	if _, err := GetTrackVisible(db, "tr-global", userA.ID); err != nil {
		t.Fatalf("alice harus bisa baca tr-global: %v", err)
	}
	if _, err := GetTrackVisible(db, "tr-bob", userA.ID); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("alice TIDAK boleh baca tr-bob: %v", err)
	}

	// Pencarian scoped untuk Alice.
	aliceAll, err := SearchTracksScoped(db, userA.ID, ScopeAll, "sunset", 20)
	if err != nil || len(aliceAll) != 2 {
		t.Fatalf("alice ScopeAll = %d (%v), mau 2 (global + alice)", len(aliceAll), err)
	}
	for _, tr := range aliceAll {
		if tr.ID == "tr-bob" {
			t.Fatal("track milik Bob bocor ke pencarian Alice!")
		}
	}
	alicePersonal, err := SearchTracksScoped(db, userA.ID, ScopePersonal, "sunset", 20)
	if err != nil || len(alicePersonal) != 1 || alicePersonal[0].ID != "tr-alice" {
		t.Fatalf("alice ScopePersonal = %+v, mau hanya tr-alice", alicePersonal)
	}

	// Bob tidak boleh menghapus track Alice.
	if err := DeleteTrackByIDForOwner(db, "tr-alice", userB.ID); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("bob hapus track alice = %v, mau ErrTrackNotFound", err)
	}
	// Alice tidak boleh menghapus track global lewat jalur personal.
	if err := DeleteTrackByIDForOwner(db, "tr-global", userA.ID); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("alice hapus track global lewat jalur personal = %v, mau ErrTrackNotFound", err)
	}
}

// TestQuotaBYOAndPersonalCollections menguji tier/kuota, BYO storage cascade,
// playlist/favorit/riwayat putar lintas scope, dan token Subsonic/API.
func TestQuotaBYOAndPersonalCollections(t *testing.T) {
	db := newTestDB(t)

	alice, _ := CreateUser(db, CreateUserInput{Username: "alice", Password: "password-alice-123"})
	bob, _ := CreateUser(db, CreateUserInput{Username: "bob", Password: "password-bob-123"})

	// Update tier + kuota + unlock BYO R2.
	pro := TierPro
	quota5GB := int64(5 << 30)
	byoOn := true
	exp := time.Now().Add(30 * 24 * time.Hour).Unix()
	expPtr := &exp
	if err := UpdateUserQuota(db, alice.ID, UserQuotaPatch{
		Tier:              &pro,
		StorageQuotaBytes: &quota5GB,
		BYOStorageEnabled: &byoOn,
		BYOExpiresAt:      &expPtr,
	}); err != nil {
		t.Fatalf("UpdateUserQuota: %v", err)
	}
	reloaded, err := UserByID(db, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Tier != TierPro || reloaded.StorageQuotaBytes != quota5GB || !reloaded.BYOActive(time.Now().Unix()) {
		t.Fatalf("kuota user tidak tersimpan: %+v", reloaded)
	}

	// Simpan BYO storage milik Alice.
	st, err := UpsertUserStorage(db, UserStorage{
		UserID:       alice.ID,
		Label:        "R2 Pribadi Alice",
		Endpoint:     "https://acc123.r2.cloudflarestorage.com",
		Bucket:       "alice-flac",
		AccessKeyEnc: []byte("enc-ak"),
		SecretKeyEnc: []byte("enc-sk"),
	})
	if err != nil {
		t.Fatalf("UpsertUserStorage: %v", err)
	}
	if _, err := GetUserStorage(db, bob.ID, st.ID); !errors.Is(err, ErrStorageNotFound) {
		t.Fatalf("Bob tidak boleh membaca BYO storage Alice: %v", err)
	}

	// Masukkan 1 track Vault utama (30 MB) + 1 track BYO R2 (100 MB) untuk Alice.
	_, _ = UpsertTrack(db, Track{
		ID: "tr-vault-a", Path: "vault/1/a.flac", Title: "Lagu Vault", Artist: "A",
		Codec: "flac", SizeBytes: 30 << 20, Scope: TrackScopePersonal, OwnerUserID: &alice.ID,
	})
	_, _ = UpsertTrack(db, Track{
		ID: "tr-byo-a", Path: "a.flac", Title: "Lagu BYO", Artist: "A",
		Codec: "flac", SizeBytes: 100 << 20, Scope: TrackScopePersonal, OwnerUserID: &alice.ID, StorageID: &st.ID,
	})
	_, _ = UpsertTrack(db, Track{
		ID: "tr-vault-b", Path: "vault/2/b.flac", Title: "Lagu Bob", Artist: "B",
		Codec: "flac", SizeBytes: 20 << 20, Scope: TrackScopePersonal, OwnerUserID: &bob.ID,
	})

	// RecalcUserStorageUsed hanya menghitung storage utama (30 MB), bukan BYO (100 MB).
	used, err := RecalcUserStorageUsed(db, alice.ID)
	if err != nil {
		t.Fatalf("RecalcUserStorageUsed: %v", err)
	}
	if used != 30<<20 {
		t.Fatalf("storage_used_bytes = %d, mau %d (BYO tidak boleh dihitung)", used, 30<<20)
	}

	// Playlist, Favorit, Riwayat Putar.
	pl, err := CreatePlaylist(db, alice.ID, "Malam Santai", "Koleksi lossless")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := AddPlaylistTrack(db, alice.ID, pl.ID, "tr-vault-a"); err != nil {
		t.Fatalf("AddPlaylistTrack vault: %v", err)
	}
	if err := AddPlaylistTrack(db, alice.ID, pl.ID, "tr-byo-a"); err != nil {
		t.Fatalf("AddPlaylistTrack byo: %v", err)
	}
	if err := AddPlaylistTrack(db, alice.ID, pl.ID, "tr-vault-b"); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("Alice tidak boleh memasukkan track Bob ke playlist: %v", err)
	}
	if _, err := ListPlaylistTracks(db, bob.ID, pl.ID); !errors.Is(err, ErrPlaylistNotFound) {
		t.Fatalf("Bob tidak boleh membaca playlist Alice: %v", err)
	}
	if err := RemovePlaylistTrack(db, alice.ID, pl.ID, 0); err != nil {
		t.Fatalf("RemovePlaylistTrack: %v", err)
	}
	plTracks, err := ListPlaylistTracks(db, alice.ID, pl.ID)
	if err != nil || len(plTracks) != 1 || plTracks[0].ID != "tr-byo-a" {
		t.Fatalf("isi playlist setelah hapus posisi 0 = %+v", plTracks)
	}

	if err := AddFavorite(db, alice.ID, "tr-vault-a"); err != nil {
		t.Fatalf("AddFavorite: %v", err)
	}
	if err := AddFavorite(db, alice.ID, "tr-vault-b"); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("Alice tidak boleh memfavoritkan track Bob: %v", err)
	}
	favs, err := ListFavorites(db, alice.ID, 10, 0)
	if err != nil || len(favs) != 1 || favs[0].ID != "tr-vault-a" {
		t.Fatalf("ListFavorites = %+v", favs)
	}

	if err := RecordPlay(db, alice.ID, "tr-vault-a", 120000, "pwa"); err != nil {
		t.Fatalf("RecordPlay: %v", err)
	}
	hist, err := ListPlayHistory(db, alice.ID, 10)
	if err != nil || len(hist) != 1 || hist[0].Track.ID != "tr-vault-a" || hist[0].SourceClient != "pwa" {
		t.Fatalf("ListPlayHistory = %+v", hist)
	}

	// Token Subsonic & API Native.
	if err := UpsertSubsonicToken(db, alice.ID, "alice", []byte("enc-subsonic")); err != nil {
		t.Fatalf("UpsertSubsonicToken: %v", err)
	}
	stTok, err := GetSubsonicTokenByUsername(db, "ALICE")
	if err != nil || stTok.UserID != alice.ID {
		t.Fatalf("GetSubsonicTokenByUsername = %+v err=%v", stTok, err)
	}
	apiTok, plainTok, err := CreateAPIToken(db, alice.ID, "Linux Desktop", "player")
	if err != nil || !strings.HasPrefix(plainTok, APITokenPrefix) {
		t.Fatalf("CreateAPIToken = %+v plain=%q err=%v", apiTok, plainTok, err)
	}
	if found, err := FindAPIToken(db, plainTok); err != nil || found.UserID != alice.ID {
		t.Fatalf("FindAPIToken = %+v err=%v", found, err)
	}
	if err := RevokeAPIToken(db, alice.ID, apiTok.ID); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	if _, err := FindAPIToken(db, plainTok); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("token yang dicabut harus ditolak: %v", err)
	}

	// Hapus BYO storage → track BYO cascade terhapus.
	if err := DeleteUserStorage(db, alice.ID, st.ID); err != nil {
		t.Fatalf("DeleteUserStorage: %v", err)
	}
	if _, err := GetTrack(db, "tr-byo-a"); !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("track BYO harus terhapus saat BYO storage dihapus: %v", err)
	}

	// Track M4A Vault tanpa tag album ("") muncul sebagai DefaultAlbumLabel dan
	// harus ditemukan kembali saat ListTracksScoped difilter dengan album=DefaultAlbumLabel.
	_, err = UpsertTrack(db, Track{
		ID: "tr-m4a-noalbum", Path: "vault/alice/Single.m4a", Title: "Single M4A",
		Artist: "Hearts2Hearts", Album: "", Codec: "alac",
		Scope: TrackScopePersonal, OwnerUserID: &alice.ID, ContentHash: "h-m4a-1",
	})
	if err != nil {
		t.Fatalf("UpsertTrack m4a: %v", err)
	}
	gotTracks, total, err := ListTracksScoped(db, alice.ID, TrackListOpts{
		Scope:  ScopeAll,
		Artist: "Hearts2Hearts",
		Album:  DefaultAlbumLabel,
		Limit:  50,
	})
	if err != nil || total != 1 || len(gotTracks) != 1 || gotTracks[0].ID != "tr-m4a-noalbum" {
		t.Fatalf("ListTracksScoped album=%q -> (%+v, total=%d, err=%v), mau 1 track tr-m4a-noalbum", DefaultAlbumLabel, gotTracks, total, err)
	}
}

func TestGetStorageUsageBreakdown(t *testing.T) {
	db := newTestDB(t)

	alice, err := CreateUser(db, CreateUserInput{Username: "alice-usage", Password: "password-alice-123"})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	st, err := UpsertUserStorage(db, UserStorage{
		UserID:       alice.ID,
		Label:        "Alice R2",
		Endpoint:     "https://acct.r2.cloudflarestorage.com",
		Bucket:       "alice-bucket",
		AccessKeyEnc: []byte("enc-ak"),
		SecretKeyEnc: []byte("enc-sk"),
	})
	if err != nil {
		t.Fatalf("UpsertUserStorage: %v", err)
	}

	if _, err := UpsertTrack(db, Track{
		ID: "tr-u-global-1", Path: "Global/a.flac", Title: "G1", Artist: "A",
		Codec: "flac", SizeBytes: 40 << 20, Scope: TrackScopeGlobal, ContentHash: "u-h1",
	}); err != nil {
		t.Fatalf("upsert global: %v", err)
	}
	if _, err := UpsertTrack(db, Track{
		ID: "tr-u-vault-1", Path: "vault/alice/b.flac", Title: "V1", Artist: "B",
		Codec: "flac", SizeBytes: 25 << 20, Scope: TrackScopePersonal, OwnerUserID: &alice.ID, ContentHash: "u-h2",
	}); err != nil {
		t.Fatalf("upsert vault: %v", err)
	}
	if _, err := UpsertTrack(db, Track{
		ID: "tr-u-byo-1", Path: "byo/c.flac", Title: "B1", Artist: "C",
		Codec: "flac", SizeBytes: 60 << 20, Scope: TrackScopePersonal, OwnerUserID: &alice.ID, StorageID: &st.ID, ContentHash: "u-h3",
	}); err != nil {
		t.Fatalf("upsert byo: %v", err)
	}

	got, err := GetStorageUsage(db)
	if err != nil {
		t.Fatalf("GetStorageUsage: %v", err)
	}
	if got.GlobalBytes != 40<<20 || got.GlobalTracks != 1 ||
		got.VaultBytes != 25<<20 || got.VaultTracks != 1 ||
		got.BYOBytes != 60<<20 || got.BYOTracks != 1 {
		t.Fatalf("GetStorageUsage = %+v, mau global=40MiB/1 vault=25MiB/1 byo=60MiB/1", got)
	}
}
