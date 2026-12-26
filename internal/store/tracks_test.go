package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newTrackDB membuka DB sementara yang sudah dimigrasi ke skema terbaru.
func newTrackDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "tracks.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

// trackFixture adalah satu baris siap tulis.
func trackFixture(path, title, artist, album string) Track {
	return Track{
		Path:        path,
		Title:       title,
		Artist:      artist,
		Album:       album,
		Codec:       "flac",
		SampleRate:  96000,
		BitDepth:    24,
		Channels:    2,
		DurationMS:  180000,
		SizeBytes:   50_000_000,
		ContentHash: "hash-" + path,
	}
}

func mustUpsert(t *testing.T, db *sql.DB, tr Track) UpsertOutcome {
	t.Helper()
	got, err := UpsertTrack(db, tr)
	if err != nil {
		t.Fatalf("UpsertTrack(%s): %v", tr.Path, err)
	}
	return got
}

// TestSearchTracksFollowsInsertUpdateDelete adalah inti janji FTS: pencarian
// harus mengikuti tabel tracks pada ketiga operasi, bukan hanya saat INSERT.
// Trigger yang lupa satu operasi membuat hasil pencarian basi tanpa error apa pun.
func TestSearchTracksFollowsInsertUpdateDelete(t *testing.T) {
	db := newTrackDB(t)

	if out := mustUpsert(t, db, trackFixture("Tulus/Kelana/02. Kelana.flac", "Kelana", "Tulus", "Kelana")); out != TrackInserted {
		t.Fatalf("outcome = %v, mau baru", out)
	}
	mustUpsert(t, db, trackFixture("Hindia/Ruang/01. Evaluasi.flac", "Evaluasi", "Hindia", "Ruang"))

	hits, err := SearchTracks(db, "kelana", 10)
	if err != nil {
		t.Fatalf("SearchTracks: %v", err)
	}
	if len(hits) != 1 || hits[0].Title != "Kelana" {
		t.Fatalf("hasil = %+v, mau satu Kelana", hits)
	}
	if hits[0].DurationSeconds() != 180 {
		t.Errorf("durasi detik = %d, mau 180", hits[0].DurationSeconds())
	}

	// UPDATE: judul lagu berubah, kata lama tidak boleh lagi menemukannya.
	tr := hits[0]
	tr.Title = "Kelana (Remastered)"
	mustUpsert(t, db, tr)
	if got, _ := SearchTracks(db, "kelana", 10); len(got) != 1 || got[0].ID != tr.ID {
		t.Fatalf("setelah update: %+v", got)
	}

	// Pencarian di kolom artis dan album juga harus jalan.
	for _, q := range []string{"tulus", "hindia", "ruang"} {
		if got, err := SearchTracks(db, q, 10); err != nil || len(got) == 0 {
			t.Errorf("cari %q: %d hasil, err=%v", q, len(got), err)
		}
	}

	// DELETE: baris hilang dari indeks.
	if err := DeleteTrackByPath(db, "Tulus/Kelana/02. Kelana.flac"); err != nil {
		t.Fatalf("DeleteTrackByPath: %v", err)
	}
	if got, _ := SearchTracks(db, "kelana", 10); len(got) != 0 {
		t.Fatalf("setelah hapus masih ada hasil: %+v", got)
	}
}

func TestUpsertTrackIsIdempotent(t *testing.T) {
	db := newTrackDB(t)
	tr := trackFixture("Tulus/Gaia/01. Dan.flac", "Dan", "Tulus", "Gaia")

	if out := mustUpsert(t, db, tr); out != TrackInserted {
		t.Fatalf("pertama = %v", out)
	}
	first, err := SearchTracks(db, "dan", 10)
	if err != nil || len(first) != 1 {
		t.Fatalf("cari: %v %d", err, len(first))
	}

	// Impor ulang dengan isi identik: tidak menyentuh apa pun, id tetap.
	if out := mustUpsert(t, db, tr); out != TrackUnchanged {
		t.Fatalf("kedua = %v, mau tetap", out)
	}
	if n, _ := CountTracks(db); n != 1 {
		t.Fatalf("jumlah track = %d, mau 1", n)
	}

	// Isi berubah (hash beda): baris diperbarui, id dipertahankan supaya URL
	// /stream yang sudah beredar tidak menunjuk track yang hilang.
	tr.ContentHash = "hash-baru"
	tr.SizeBytes += 1024
	if out := mustUpsert(t, db, tr); out != TrackUpdated {
		t.Fatalf("ketiga = %v, mau diperbarui", out)
	}
	again, err := SearchTracks(db, "dan", 10)
	if err != nil || len(again) != 1 {
		t.Fatalf("cari setelah update: %v %d", err, len(again))
	}
	if again[0].ID != first[0].ID {
		t.Errorf("id berubah %s → %s", first[0].ID, again[0].ID)
	}
	if again[0].SizeBytes != tr.SizeBytes {
		t.Errorf("size belum diperbarui: %d", again[0].SizeBytes)
	}
}

func TestUpsertTrackSkipsDuplicateAudio(t *testing.T) {
	db := newTrackDB(t)
	a := trackFixture("Tulus/Lain/01. A.flac", "A", "Tulus", "Lain")
	b := trackFixture("Salinan/01. A (copy).flac", "A copy", "Tulus", "Lain")
	b.ContentHash = a.ContentHash // audio identik, path berbeda

	if out := mustUpsert(t, db, a); out != TrackInserted {
		t.Fatalf("a = %v", out)
	}
	if out := mustUpsert(t, db, b); out != TrackDuplicate {
		t.Fatalf("b = %v, mau duplikat", out)
	}
	if n, _ := CountTracks(db); n != 1 {
		t.Fatalf("jumlah track = %d, mau 1", n)
	}
}

// GetTrack mengembalikan ErrTrackNotFound untuk id yang tidak ada — handler
// /stream memetakannya ke 404 yang sama dengan key salah.
func TestGetTrackNotFound(t *testing.T) {
	db := newTrackDB(t)
	if _, err := GetTrack(db, "tidak-ada"); err != ErrTrackNotFound {
		t.Fatalf("err = %v, mau ErrTrackNotFound", err)
	}
}

// Query pencarian dari URL tidak boleh bisa menyelipkan operator FTS.
func TestFTSQuerySanitizesInput(t *testing.T) {
	cases := map[string]string{
		"tulus":              `"tulus"*`,
		"Tulus Kelana":       `"tulus"* AND "kelana"*`,
		`" OR 1=1 --`:        `"or"* AND "1"* AND "1"*`,
		"kelana*":            `"kelana"*`,
		"NEAR(tulus hindia)": `"near"* AND "tulus"* AND "hindia"*`,
	}
	for in, want := range cases {
		if got := ftsQuery(in); got != want {
			t.Errorf("ftsQuery(%q) = %q, mau %q", in, got, want)
		}
	}
	if got := ftsQuery("   "); got != "" {
		t.Errorf("query kosong = %q, mau string kosong", got)
	}
	db := newTrackDB(t)
	if got, err := SearchTracks(db, "!!", 10); err != nil || len(got) != 0 {
		t.Errorf("query tanpa huruf: %v %d", err, len(got))
	}
}

// TestTracksVersionBumps: generasi katalog harus naik pada insert/update/hapus,
// dan tidak berubah untuk upsert yang isinya sama. Cache pencarian memakai
// angka ini sebagai penanda.
func TestTracksVersionBumps(t *testing.T) {
	db := newTestDB(t)

	start := TracksVersion()
	if _, err := UpsertTrack(db, Track{Path: "a.flac", Title: "A", Artist: "X", Codec: "flac", ContentHash: "h1"}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}
	if got := TracksVersion(); got <= start {
		t.Fatalf("versi tidak naik setelah insert: %d -> %d", start, got)
	}

	afterInsert := TracksVersion()
	if out, err := UpsertTrack(db, Track{Path: "a.flac", Title: "A", Artist: "X", Codec: "flac", ContentHash: "h1"}); err != nil {
		t.Fatalf("UpsertTrack kedua: %v", err)
	} else if out != TrackUnchanged {
		t.Fatalf("outcome = %s, mau tetap", out)
	}
	if got := TracksVersion(); got != afterInsert {
		t.Fatalf("versi naik untuk upsert tanpa perubahan: %d -> %d", afterInsert, got)
	}

	if err := DeleteTrackByPath(db, "a.flac"); err != nil {
		t.Fatalf("DeleteTrackByPath: %v", err)
	}
	if got := TracksVersion(); got <= afterInsert {
		t.Fatalf("versi tidak naik setelah hapus: %d -> %d", afterInsert, got)
	}
}

func strPtrTest(s string) *string { return &s }

// TestUpdatePersonalTrackMetadataConcurrentPartialUpdate memverifikasi bahwa dua
// pembaruan paralel pada field berbeda yang keduanya sudah membaca baris awal
// sebelum salah satunya menulis tetap mempertahankan kedua perubahan.
func TestUpdatePersonalTrackMetadataConcurrentPartialUpdate(t *testing.T) {
	db := newTrackDB(t)
	owner, err := CreateUser(db, CreateUserInput{
		Username: "alice",
		Password: strings.Repeat("x", MinPasswordLen),
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	mustUpsert(t, db, Track{
		ID:          "tr-conc-partial",
		Path:        "vault/alice/Song.flac",
		Title:       "Orig Title",
		Artist:      "Orig Artist",
		Album:       "Orig Album",
		AlbumArtist: "Orig Artist",
		Codec:       "flac",
		SizeBytes:   10 << 20,
		ContentHash: "h-conc-partial",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner.ID,
	})

	var arrived atomic.Int32
	bothRead := make(chan struct{})
	release := make(chan struct{})
	testHookBeforeMetadataUpdate = func() {
		if arrived.Add(1) == 2 {
			close(bothRead)
		}
		<-release
	}
	t.Cleanup(func() { testHookBeforeMetadataUpdate = nil })

	var (
		wg         sync.WaitGroup
		err1, err2 error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err1 = UpdatePersonalTrackMetadata(db, owner.ID, "tr-conc-partial", TrackMetadataPatch{
			Title: strPtrTest("Concurrent Title"),
		})
	}()
	go func() {
		defer wg.Done()
		_, err2 = UpdatePersonalTrackMetadata(db, owner.ID, "tr-conc-partial", TrackMetadataPatch{
			Album: strPtrTest("Concurrent Album"),
		})
	}()

	<-bothRead
	close(release)
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("concurrent partial update err1=%v err2=%v", err1, err2)
	}
	got, err := GetTrack(db, "tr-conc-partial")
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if got.Title != "Concurrent Title" || got.Album != "Concurrent Album" {
		t.Fatalf("lost update: title=%q album=%q", got.Title, got.Album)
	}
}

// TestUpdatePersonalTrackMetadataConcurrentArtistSync memastikan keputusan
// penyelarasan album_artist dievaluasi secara atomik saat UPDATE, bukan dari
// pembacaan awal yang bisa basi akibat edit paralel lain.
func TestUpdatePersonalTrackMetadataConcurrentArtistSync(t *testing.T) {
	db := newTrackDB(t)
	owner, err := CreateUser(db, CreateUserInput{
		Username: "bob",
		Password: strings.Repeat("x", MinPasswordLen),
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	mustUpsert(t, db, Track{
		ID:          "tr-conc-artist",
		Path:        "vault/bob/Race.flac",
		Title:       "Orig",
		Artist:      "Artist X",
		Album:       "Mix",
		AlbumArtist: "Artist X",
		Codec:       "flac",
		SizeBytes:   10 << 20,
		ContentHash: "h-conc-artist",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner.ID,
	})

	var hookCalls atomic.Int32
	reqARead := make(chan struct{})
	releaseA := make(chan struct{})
	testHookBeforeMetadataUpdate = func() {
		// Hanya jeda panggilan pertama (Request A) tepat setelah membaca artist="Artist X".
		if hookCalls.Add(1) == 1 {
			close(reqARead)
			<-releaseA
		}
	}
	t.Cleanup(func() { testHookBeforeMetadataUpdate = nil })

	var (
		wg   sync.WaitGroup
		errA error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		// Request A mengirim artist="Artist X" (sama dengan nilai awal) tanpa album_artist.
		_, errA = UpdatePersonalTrackMetadata(db, owner.ID, "tr-conc-artist", TrackMetadataPatch{
			Title:  strPtrTest("From A"),
			Artist: strPtrTest("Artist X"),
		})
	}()

	<-reqARead
	// Request B menyela dan mengubah artist + album_artist menjadi "Artist Y".
	if _, err := UpdatePersonalTrackMetadata(db, owner.ID, "tr-conc-artist", TrackMetadataPatch{
		Artist: strPtrTest("Artist Y"),
	}); err != nil {
		t.Fatalf("request B failed: %v", err)
	}

	close(releaseA)
	wg.Wait()

	if errA != nil {
		t.Fatalf("request A failed: %v", errA)
	}
	got, err := GetTrack(db, "tr-conc-artist")
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if got.Artist != "Artist X" || got.AlbumArtist != "Artist X" || got.Title != "From A" {
		t.Fatalf("concurrent artist race misgrouped: title=%q artist=%q album_artist=%q", got.Title, got.Artist, got.AlbumArtist)
	}
}

func TestGetUserListeningStatsForPeriod(t *testing.T) {
	db := newTrackDB(t)
	alice, err := CreateUser(db, CreateUserInput{
		Username: "statalice",
		Password: strings.Repeat("x", MinPasswordLen),
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser alice: %v", err)
	}
	bob, err := CreateUser(db, CreateUserInput{
		Username: "statbob",
		Password: strings.Repeat("y", MinPasswordLen),
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser bob: %v", err)
	}

	mustUpsert(t, db, Track{
		ID:          "tr-per-hires",
		Path:        "global/HiRes.flac",
		Title:       "HiRes Song",
		Artist:      "Tulus",
		Album:       "Monokrom",
		Codec:       "flac",
		BitDepth:    24,
		SampleRate:  96000,
		DurationMS:  200_000,
		ContentHash: "h-per-hires",
		Scope:       TrackScopeGlobal,
	})
	mustUpsert(t, db, Track{
		ID:          "tr-per-aac",
		Path:        "global/Lossy.m4a",
		Title:       "Lossy Song",
		Artist:      "Hindia",
		Album:       "Lagipula",
		Codec:       "aac",
		BitDepth:    24, // tidak boleh dihitung Hi-Res karena codec lossy
		SampleRate:  48000,
		DurationMS:  120_000,
		ContentHash: "h-per-aac",
		Scope:       TrackScopeGlobal,
	})
	mustUpsert(t, db, Track{
		ID:          "tr-per-bob-priv",
		Path:        "vault/bob/Secret.flac",
		Title:       "Secret",
		Artist:      "Bob",
		Album:       "Private",
		Codec:       "flac",
		BitDepth:    24,
		SampleRate:  96000,
		DurationMS:  180_000,
		ContentHash: "h-per-bob",
		Scope:       TrackScopePersonal,
		OwnerUserID: &bob.ID,
	})

	// Simulasikan waktu sekarang: 2026-12-23 04:30 WIB (UTC+7 -> tzOffset = +420 menit).
	wib := time.FixedZone("WIB", 7*3600)
	now := time.Date(2026, 12, 23, 4, 30, 0, 0, wib)

	insertPlay := func(uid int64, trackID string, ts time.Time, durMS int64) {
		t.Helper()
		if _, err := db.Exec(
			`INSERT INTO play_history (user_id, track_id, played_at, duration_played_ms, source_client)
			 VALUES (?, ?, ?, ?, 'test')`,
			uid, trackID, ts.Unix(), durMS,
		); err != nil {
			t.Fatalf("insert play_history: %v", err)
		}
	}

	// 1. Hari ini pukul 00:15 WIB (di UTC masih 22 Des 17:15 -> harus masuk bucket 2026-12-23T00!).
	insertPlay(alice.ID, "tr-per-hires", time.Date(2026, 12, 23, 0, 15, 0, 0, wib), 200_000)
	// 2. Hari ini pukul 03:45 WIB (lossy AAC -> tidak masuk hires_plays).
	insertPlay(alice.ID, "tr-per-aac", time.Date(2026, 12, 23, 3, 45, 0, 0, wib), 120_000)
	// 3. 3 hari lalu (masuk week, month, year).
	insertPlay(alice.ID, "tr-per-hires", time.Date(2026, 12, 20, 14, 0, 0, 0, wib), 200_000)
	// 4. 15 hari lalu (masuk month, year; tidak masuk week).
	insertPlay(alice.ID, "tr-per-hires", time.Date(2026, 12, 8, 10, 0, 0, 0, wib), 200_000)
	// 5. 4 bulan lalu (masuk year; tidak masuk month).
	insertPlay(alice.ID, "tr-per-hires", time.Date(2026, 8, 15, 9, 0, 0, 0, wib), 200_000)
	// 6. 2 tahun lalu (hanya masuk all).
	insertPlay(alice.ID, "tr-per-hires", time.Date(2024, 5, 1, 12, 0, 0, 0, wib), 200_000)
	// 7. Riwayat milik Bob & track private Bob tidak boleh muncul di statistik Alice.
	insertPlay(bob.ID, "tr-per-bob-priv", time.Date(2026, 12, 23, 2, 0, 0, 0, wib), 180_000)

	dayStats, err := GetUserListeningStatsForPeriod(db, alice.ID, 5, StatsPeriodDay, 420, now)
	if err != nil {
		t.Fatalf("day stats: %v", err)
	}
	if len(dayStats.Series) != 24 || dayStats.TotalPlays != 2 || dayStats.HiResPct != 50 {
		t.Fatalf("day stats mismatch: len=%d plays=%d hires=%d%%", len(dayStats.Series), dayStats.TotalPlays, dayStats.HiResPct)
	}
	if dayStats.Series[0].Key != "2026-12-23T00" || dayStats.Series[0].Plays != 1 || dayStats.Series[0].HiResPlays != 1 || dayStats.Series[0].HiResListenMS != 200_000 {
		t.Fatalf("day bucket 00 = %+v", dayStats.Series[0])
	}
	if dayStats.Series[3].Key != "2026-12-23T03" || dayStats.Series[3].Plays != 1 || dayStats.Series[3].HiResPlays != 0 || dayStats.Series[3].HiResListenMS != 0 {
		t.Fatalf("day bucket 03 = %+v", dayStats.Series[3])
	}

	weekStats, err := GetUserListeningStatsForPeriod(db, alice.ID, 5, StatsPeriodWeek, 420, now)
	if err != nil {
		t.Fatalf("week stats: %v", err)
	}
	if len(weekStats.Series) != 7 || weekStats.TotalPlays != 3 {
		t.Fatalf("week stats mismatch: len=%d plays=%d", len(weekStats.Series), weekStats.TotalPlays)
	}
	if weekStats.Series[6].Key != "2026-12-23" || weekStats.Series[6].Plays != 2 {
		t.Fatalf("week last bucket = %+v", weekStats.Series[6])
	}

	monthStats, err := GetUserListeningStatsForPeriod(db, alice.ID, 5, StatsPeriodMonth, 420, now)
	if err != nil {
		t.Fatalf("month stats: %v", err)
	}
	if len(monthStats.Series) != 30 || monthStats.TotalPlays != 4 {
		t.Fatalf("month stats mismatch: len=%d plays=%d", len(monthStats.Series), monthStats.TotalPlays)
	}

	yearStats, err := GetUserListeningStatsForPeriod(db, alice.ID, 5, StatsPeriodYear, 420, now)
	if err != nil {
		t.Fatalf("year stats: %v", err)
	}
	if len(yearStats.Series) != 12 || yearStats.TotalPlays != 5 {
		t.Fatalf("year stats mismatch: len=%d plays=%d", len(yearStats.Series), yearStats.TotalPlays)
	}
	if yearStats.Series[11].Key != "2026-12" || yearStats.Series[11].Plays != 4 {
		t.Fatalf("year last bucket = %+v", yearStats.Series[11])
	}

	allStats, err := GetUserListeningStats(db, alice.ID, 5)
	if err != nil {
		t.Fatalf("all stats: %v", err)
	}
	if allStats.TotalPlays != 6 {
		t.Fatalf("all stats total_plays = %d, mau 6", allStats.TotalPlays)
	}

	// Uji DST historis: klien di America/New_York pada Desember (EST UTC-5),
	// pemutaran pada 1 Juli 04:30 UTC (00:30 EDT lokal) harus masuk bucket 2026-07, bukan 2026-06!
	nyLoc := ResolveStatsLocation("America/New_York", -300)
	insertPlay(alice.ID, "tr-per-hires", time.Date(2026, 7, 1, 4, 30, 0, 0, time.UTC), 200_000)
	nyNow := time.Date(2026, 12, 23, 12, 0, 0, 0, nyLoc)
	nyYear, err := GetUserListeningStatsForPeriodInLocation(db, alice.ID, 5, StatsPeriodYear, nyLoc, nyNow)
	if err != nil {
		t.Fatalf("ny year stats: %v", err)
	}
	var junePlays, julyPlays int64
	for _, pt := range nyYear.Series {
		switch pt.Key {
		case "2026-06":
			junePlays = pt.Plays
		case "2026-07":
			julyPlays = pt.Plays
		}
	}
	if junePlays != 0 || julyPlays != 1 {
		t.Fatalf("DST America/New_York misbucketed: 2026-06=%d 2026-07=%d (want 0 and 1)", junePlays, julyPlays)
	}
}

func TestReconcileCollabAlbumArtist(t *testing.T) {
	db := newTrackDB(t)
	user, err := CreateUser(db, CreateUserInput{
		Username: "collabuser",
		Password: strings.Repeat("x", MinPasswordLen),
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	owner := user.ID
	collab := Track{
		ID:          "tr-collab-1",
		Path:        "vault/collab/Heavy.flac",
		Title:       "Heavy (feat. Kiiara)",
		Artist:      "Linkin Park, Kiiara",
		AlbumArtist: "Linkin Park, Kiiara",
		Album:       "One More Light",
		Codec:       "flac",
		ContentHash: "h-heavy",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner,
	}
	mustUpsert(t, db, collab)
	if err := ReconcileCollabAlbumArtist(db, &collab); err != nil {
		t.Fatal(err)
	}

	lead := Track{
		ID:          "tr-lead-1",
		Path:        "vault/collab/OneMoreLight.flac",
		Title:       "One More Light",
		Artist:      "Linkin Park",
		Album:       "One More Light",
		Codec:       "flac",
		ContentHash: "h-oml",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner,
	}
	mustUpsert(t, db, lead)
	if err := ReconcileCollabAlbumArtist(db, &lead); err != nil {
		t.Fatal(err)
	}

	gotCollab, err := GetTrack(db, "tr-collab-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotCollab.AlbumArtist != "Linkin Park" || gotCollab.Artist != "Linkin Park, Kiiara" {
		t.Fatalf("got collab artist=%q album_artist=%q", gotCollab.Artist, gotCollab.AlbumArtist)
	}

	albums, total, err := ListAlbumsScoped(db, owner, ScopePersonal, "", "name", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(albums) != 1 || albums[0].Artist != "Linkin Park" || albums[0].TrackCount != 2 {
		t.Fatalf("albums = %+v (total=%d), want single merged One More Light album", albums, total)
	}

	// Ensure band names with commas and ordinary titles containing "With" stay untouched.
	if got := CollabPrimaryArtist("Artist, You", "With You"); got != "" {
		t.Fatalf("CollabPrimaryArtist(Artist, You / With You) = %q, want empty", got)
	}
	tyler := Track{
		ID:          "tr-tyler-1",
		Path:        "vault/collab/Earfquake.flac",
		Title:       "EARFQUAKE",
		Artist:      "Tyler, The Creator",
		Album:       "IGOR",
		Codec:       "flac",
		ContentHash: "h-igor",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner,
	}
	tylerSolo := Track{
		ID:          "tr-tyler-2",
		Path:        "vault/collab/TylerSolo.flac",
		Title:       "Intro",
		Artist:      "Tyler",
		Album:       "IGOR",
		Codec:       "flac",
		ContentHash: "h-igor-2",
		Scope:       TrackScopePersonal,
		OwnerUserID: &owner,
	}
	mustUpsert(t, db, tyler)
	mustUpsert(t, db, tylerSolo)
	if err := ReconcileCollabAlbumArtist(db, &tylerSolo); err != nil {
		t.Fatal(err)
	}
	gotTyler, err := GetTrack(db, "tr-tyler-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotTyler.AlbumArtist != "" || gotTyler.Artist != "Tyler, The Creator" {
		t.Fatalf("tyler unexpectedly modified: artist=%q album_artist=%q", gotTyler.Artist, gotTyler.AlbumArtist)
	}
}
