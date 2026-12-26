package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

// writeFile menulis fixture ke dalam root (membuat direktori induknya).
func writeFile(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatalf("tulis %s: %v", rel, err)
	}
	return full
}

// newLibraryDB menyiapkan DB kosong dengan skema terbaru.
func newLibraryDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "lib.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func flacFixture(t *testing.T, tail string) []byte {
	return makeFLAC(t, 96000, 24, 2, 96000*120, [][2]string{
		{"TITLE", "Kelana"},
		{"ARTIST", "Tulus"},
		{"ALBUM", "Kelana"},
		{"TRACKNUMBER", "2"},
	}, tail)
}

// TestImportIsIdempotentAndPrunes menjalankan satu siklus impor lengkap:
// pertama menambah, kedua tidak mengubah apa pun, ketiga memangkas baris yang
// berkasnya sudah hilang.
func TestImportIsIdempotentAndPrunes(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)

	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio-1"))
	writeFile(t, root, "Hindia/Ruang/01. Evaluasi.m4a",
		makeMP4(t, "alac", 44100, 16, 2, 200000, map[string]string{
			"\xa9nam": "Evaluasi", "\xa9ART": "Hindia", "\xa9alb": "Ruang",
		}, "audio-2"))

	stats, err := Import(context.Background(), db, ImportOptions{Dir: root})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Scanned != 2 || stats.Inserted != 2 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, mau 2 dipindai 2 baru", stats)
	}

	hits, err := store.SearchTracks(db, "kelana", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("cari kelana: %v %d", err, len(hits))
	}
	if hits[0].Path != "Tulus/Kelana/02. Kelana.flac" {
		t.Errorf("path = %q (harus kunci objek ber-slash)", hits[0].Path)
	}
	if hits[0].Bitrate <= 0 {
		t.Errorf("bitrate tidak dihitung: %d", hits[0].Bitrate)
	}
	if hits[0].SampleRate != 96000 || hits[0].BitDepth != 24 {
		t.Errorf("kualitas = %d/%d", hits[0].SampleRate, hits[0].BitDepth)
	}

	// Impor kedua: tidak ada perubahan.
	stats, err = Import(context.Background(), db, ImportOptions{Dir: root})
	if err != nil {
		t.Fatalf("Import kedua: %v", err)
	}
	if stats.Unchanged != 2 || stats.Inserted != 0 {
		t.Fatalf("impor kedua = %+v, mau 2 tetap", stats)
	}

	// Hapus satu berkas lalu impor dengan --prune.
	if err := os.Remove(filepath.Join(root, "Tulus/Kelana/02. Kelana.flac")); err != nil {
		t.Fatalf("hapus berkas: %v", err)
	}
	stats, err = Import(context.Background(), db, ImportOptions{Dir: root, Prune: true})
	if err != nil {
		t.Fatalf("Import prune: %v", err)
	}
	if stats.Pruned != 1 {
		t.Fatalf("prune = %d, mau 1", stats.Pruned)
	}
	if hits, _ := store.SearchTracks(db, "kelana", 10); len(hits) != 0 {
		t.Fatalf("track yang berkasnya hilang masih ada di katalog")
	}
	if n, _ := store.CountTracks(db); n != 1 {
		t.Fatalf("sisa track = %d, mau 1", n)
	}
}

func TestImportDryRunWritesNothing(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)
	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio"))

	stats, err := Import(context.Background(), db, ImportOptions{Dir: root, DryRun: true})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Ready != 1 {
		t.Fatalf("ready = %d, mau 1", stats.Ready)
	}
	if n, _ := store.CountTracks(db); n != 0 {
		t.Fatalf("dry-run menulis %d baris", n)
	}
}

// Berkas tanpa tag tetap masuk, dengan judul dari nama berkas dan artis dari
// nama folder — dan fakta itu dicatat di events supaya bisa ditemukan lagi.
func TestImportWithoutTagsRecordsEvent(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)

	// FLAC tanpa VORBIS_COMMENT: STREAMINFO saja.
	bare := makeFLAC(t, 44100, 16, 2, 44100*60, nil, "audio")
	writeFile(t, root, "Band Lain/Album/03 - Lagu Tanpa Tag.flac", bare)

	stats, err := Import(context.Background(), db, ImportOptions{Dir: root})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Inserted != 1 || stats.NoTag != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	hits, err := store.SearchTracks(db, "lagu", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("cari: %v %d", err, len(hits))
	}
	if hits[0].Title != "Lagu Tanpa Tag" {
		t.Errorf("judul = %q, mau dari nama berkas tanpa nomor track", hits[0].Title)
	}
	if hits[0].Artist != "Album" {
		t.Errorf("artis = %q, mau nama folder induk", hits[0].Artist)
	}

	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'import_notag'`).Scan(&events); err != nil {
		t.Fatalf("hitung events: %v", err)
	}
	if events != 1 {
		t.Errorf("events import_notag = %d, mau 1", events)
	}
}

// Berkas rusak dilewati, bukan menghentikan impor.
func TestImportSkipsBrokenFile(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)
	writeFile(t, root, "Rusak/broken.flac", []byte("bukan flac sama sekali"))
	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio"))

	stats, err := Import(context.Background(), db, ImportOptions{Dir: root})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Failed != 1 || stats.Inserted != 1 {
		t.Fatalf("stats = %+v, mau 1 gagal 1 masuk", stats)
	}
}

func TestImportRejectsMissingDir(t *testing.T) {
	db := newLibraryDB(t)
	if _, err := Import(context.Background(), db, ImportOptions{Dir: ""}); err == nil {
		t.Fatal("--dir kosong harus error")
	}
	if _, err := Import(context.Background(), db, ImportOptions{Dir: filepath.Join(t.TempDir(), "tidak-ada")}); err == nil {
		t.Fatal("direktori tidak ada harus error")
	}
}

func TestPrimaryAlbumArtistCollab(t *testing.T) {
	cases := []struct {
		artist, albumArtist, title, want string
	}{
		{"Linkin Park, Kiiara", "", "Heavy (feat. Kiiara)", "Linkin Park"},
		{"Linkin Park, Kiiara", "Linkin Park, Kiiara", "Heavy (feat. Kiiara)", "Linkin Park"},
		{"Linkin Park, Pusha T, Stormzy", "", "Good Goodbye (feat. Pusha T and Stormzy)", "Linkin Park"},
		{"Linkin Park feat. Kiiara", "", "Heavy", "Linkin Park"},
		{"Tyler, The Creator", "", "EARFQUAKE", ""},
		{"Tyler, The Creator", "Tyler, The Creator", "EARFQUAKE", "Tyler, The Creator"},
		{"Various Artists", "Various Artists", "Compilation Track", "Various Artists"},
		{"Kiiara", "Linkin Park", "Heavy", "Linkin Park"},
	}
	for _, tc := range cases {
		if got := primaryAlbumArtist(tc.artist, tc.albumArtist, tc.title); got != tc.want {
			t.Errorf("primaryAlbumArtist(%q, %q, %q) = %q, want %q", tc.artist, tc.albumArtist, tc.title, got, tc.want)
		}
	}
}
