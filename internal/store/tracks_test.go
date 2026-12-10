package store

import (
	"database/sql"
	"path/filepath"
	"testing"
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
