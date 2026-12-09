package addon

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/efzynx/bd-addon/internal/store"
)

// TestKeyCacheServesFromMemory membuktikan /manifest tidak lagi melakukan
// SELECT per request: setelah satu request mengisi cache, DB ditutup dan
// request berikutnya tetap 200 (audit §5.2).
func TestKeyCacheServesFromMemory(t *testing.T) {
	env := newTestEnv(t)

	rec := env.do(t, http.MethodGet, "/"+env.key+"/manifest.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("request pertama = %d, mau 200", rec.Code)
	}
	env.srv.keyMu.RLock()
	cached := len(env.srv.keyCache)
	env.srv.keyMu.RUnlock()
	if cached != 1 {
		t.Fatalf("keyCache berisi %d entri, mau 1", cached)
	}

	// Tutup DB: jalur cache tidak boleh menyentuhnya lagi.
	if err := env.db.Close(); err != nil {
		t.Fatalf("tutup DB: %v", err)
	}
	rec = env.do(t, http.MethodGet, "/"+env.key+"/manifest.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("request kedua dengan DB tertutup = %d (%s), mau 200", rec.Code, rec.Body.String())
	}
}

// TestKeyCacheInvalidatedOnRevoke memastikan perubahan lewat API store langsung
// terlihat: cabut key → request berikutnya 404 tanpa menunggu TTL 5 detik.
func TestKeyCacheInvalidatedOnRevoke(t *testing.T) {
	env := newTestEnv(t)

	found, err := store.FindByKey(env.db, env.key)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if rec := env.do(t, http.MethodGet, "/"+env.key+"/manifest.json"); rec.Code != http.StatusOK {
		t.Fatalf("manifest sebelum cabut = %d, mau 200", rec.Code)
	}
	if err := store.RevokeByID(env.db, found.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	if rec := env.do(t, http.MethodGet, "/"+env.key+"/manifest.json"); rec.Code != http.StatusNotFound {
		t.Fatalf("manifest setelah cabut = %d, mau 404", rec.Code)
	}
}

// TestKeyCacheNegativeEntry memastikan key acak juga di-cache sebagai negatif,
// supaya percobaan brute force tidak menjadi satu SELECT per request.
func TestKeyCacheNegativeEntry(t *testing.T) {
	env := newTestEnv(t)

	bogus := "/bd_live_aaaaaaaaaaaaaaaaaaaaaaaaaa/manifest.json"
	for i := 0; i < 3; i++ {
		if rec := env.do(t, http.MethodGet, bogus); rec.Code != http.StatusNotFound {
			t.Fatalf("request %d key asing = %d, mau 404", i, rec.Code)
		}
	}
	env.srv.keyMu.RLock()
	entry, ok := env.srv.keyCache[store.HashKey("bd_live_aaaaaaaaaaaaaaaaaaaaaaaaaa")]
	env.srv.keyMu.RUnlock()
	if !ok || entry.key != nil {
		t.Fatalf("negative cache tidak terisi: ok=%v entry=%+v", ok, entry)
	}
}

// TestHintForUsesIndex membuktikan hintFor membaca indeks trackID → format,
// termasuk saat hasil pencarian diganti dan entri lama dievict.
func TestHintForUsesIndex(t *testing.T) {
	env := newTestEnv(t)

	env.srv.searchPut("q1", []searchTrack{
		{ID: "t-flac", Format: "flac"},
		{ID: "t-mp4", Format: "mp4"},
	})
	if _, container, _ := env.srv.hintFor("t-mp4"); container != "mp4" {
		t.Fatalf("hintFor(t-mp4) container = %q, mau mp4", container)
	}
	if _, container, _ := env.srv.hintFor("t-flac"); container != "flac" {
		t.Fatalf("hintFor(t-flac) container = %q, mau flac", container)
	}

	// Query yang sama ditimpa: track lama harus hilang dari indeks.
	env.srv.searchPut("q1", []searchTrack{{ID: "t-new", Format: "flac"}})
	if _, container, _ := env.srv.hintFor("t-mp4"); container != "flac" {
		t.Fatalf("hintFor setelah timpa = %q, mau default flac", container)
	}
	env.srv.searchMu.Lock()
	refs := len(env.srv.trackFormats)
	env.srv.searchMu.Unlock()
	if refs != 1 {
		t.Fatalf("trackFormats berisi %d track, mau 1", refs)
	}
}

// BenchmarkResolveKeySQL adalah pembanding "sebelum": satu sha256 + SELECT per
// request, persis jalur authorize() lama (audit §5.2).
func BenchmarkResolveKeySQL(b *testing.B) {
	db := benchDB(b)
	cred, err := store.CreateKey(db, store.CreateOpts{Note: "bench"})
	if err != nil {
		b.Fatalf("CreateKey: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.FindByKey(db, cred.Plain); err != nil {
			b.Fatalf("FindByKey: %v", err)
		}
	}
}

// BenchmarkResolveKeyCached adalah "sesudah": lookup dari map memori tanpa SQL.
func BenchmarkResolveKeyCached(b *testing.B) {
	env := newTestEnv(b)
	if rec := env.do(b, http.MethodGet, "/"+env.key+"/manifest.json"); rec.Code != http.StatusOK {
		b.Fatalf("pemanasan cache = %d, mau 200", rec.Code)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := env.srv.lookupKey(env.key); !ok {
			b.Fatal("lookupKey gagal")
		}
	}
}

// benchDB menyiapkan DB sementara untuk benchmark.
func benchDB(b *testing.B) *sql.DB {
	b.Helper()
	db, err := store.Open(b.TempDir() + "/bench.db")
	if err != nil {
		b.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(db); err != nil {
		b.Fatalf("Migrate: %v", err)
	}
	b.Cleanup(func() { db.Close() })
	return db
}
