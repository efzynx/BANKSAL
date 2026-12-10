package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// userVersion membaca PRAGMA user_version.
func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatalf("baca user_version: %v", err)
	}
	return v
}

// indexExists melaporkan apakah index bernama ada di skema.
func indexExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatalf("cek index %s: %v", name, err)
	}
	return n > 0
}

// TestMigrateV1ToV2UsageDay membuktikan migrasi forward-only dari skema v1 ke
// v2 menambahkan indeks usage(day) dan idempoten (audit §5.8).
func TestMigrateV1ToV2UsageDay(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v1.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	// Terapkan hanya migrasi versi 1, seperti DB yang dibuat sebelum audit.
	if err := apply(db, 1, migrations[0]); err != nil {
		t.Fatalf("apply v1: %v", err)
	}
	if got := userVersion(t, db); got != 1 {
		t.Fatalf("user_version awal = %d, mau 1", got)
	}
	if indexExists(t, db, "usage_day") {
		t.Fatal("usage_day sudah ada di v1, tidak bisa membuktikan migrasi")
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v1→v2: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d (SchemaVersion)", got, SchemaVersion)
	}
	if SchemaVersion < 2 {
		t.Fatalf("SchemaVersion = %d, mau minimal 2", SchemaVersion)
	}
	if !indexExists(t, db, "usage_day") {
		t.Fatal("usage_day tidak dibuat oleh migrasi v2")
	}

	// Query yang hanya memfilter day harus memakai indeks baru, bukan PK.
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT COALESCE(SUM(bytes), 0) FROM usage WHERE day = ?`, "2026-12-09")
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan.WriteString(detail + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterasi plan: %v", err)
	}
	if !strings.Contains(plan.String(), "usage_day") {
		t.Fatalf("query plan tidak memakai usage_day:\n%s", plan.String())
	}

	// Idempoten: migrasi kedua tidak melakukan apa pun dan tidak gagal.
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version setelah Migrate ulang = %d, mau %d", got, SchemaVersion)
	}
}

// TestPruneEvents membuktikan retensi 90 hari benar-benar menghapus baris lama.
func TestPruneEvents(t *testing.T) {
	db := newTestDB(t)

	old := time.Now().Add(-100 * 24 * time.Hour).Unix()
	fresh := time.Now().Add(-1 * time.Hour).Unix()
	for _, at := range []int64{old, old, fresh} {
		if _, err := db.Exec(
			`INSERT INTO events (at, kind, detail) VALUES (?, 'create', 'x')`, at); err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}

	n, err := PruneEvents(db, time.Now().Add(-90*24*time.Hour).Unix())
	if err != nil {
		t.Fatalf("PruneEvents: %v", err)
	}
	if n != 2 {
		t.Fatalf("PruneEvents menghapus %d baris, mau 2", n)
	}
	left, err := RecentEvents(db, 10)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	if len(left) != 1 || left[0].At != fresh {
		t.Fatalf("event tersisa = %+v, mau 1 baris baru", left)
	}
}

// TestMigrateV2ToV3IsAdditive membuktikan instance lama (keys, usage, settings
// sudah berisi) naik ke skema pustaka tanpa kehilangan satu baris pun.
func TestMigrateV2ToV3IsAdditive(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v2.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	// Terapkan v1 + v2 seperti instance yang berjalan sebelum rename.
	if err := apply(db, 1, migrations[0]); err != nil {
		t.Fatalf("apply v1: %v", err)
	}
	if err := apply(db, 2, migrations[1]); err != nil {
		t.Fatalf("apply v2: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO keys (hash, hint, note, created_at, expires_at)
		VALUES ('abc', 'bd_live_abc', 'lama', 1, 9999999999)`); err != nil {
		t.Fatalf("insert key lama: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO usage (key_id, day, bytes, tracks) VALUES (1, '2026-12-09', 100, 1)`); err != nil {
		t.Fatalf("insert usage lama: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v2→v3: %v", err)
	}
	if got := userVersion(t, db); got != 3 {
		t.Fatalf("user_version = %d, mau 3", got)
	}
	var keys int
	if err := db.QueryRow(`SELECT COUNT(*) FROM keys`).Scan(&keys); err != nil || keys != 1 {
		t.Fatalf("baris keys hilang: %d (%v)", keys, err)
	}
	var bytes int64
	if err := db.QueryRow(`SELECT bytes FROM usage WHERE day = '2026-12-09'`).Scan(&bytes); err != nil || bytes != 100 {
		t.Fatalf("baris usage hilang: %d (%v)", bytes, err)
	}

	// Tabel pustaka dan indeksnya harus benar-benar dipakai dari awal.
	tr := trackFixture("Tulus/Kelana/02. Kelana.flac", "Kelana", "Tulus", "Kelana")
	if out := mustUpsert(t, db, tr); out != TrackInserted {
		t.Fatalf("upsert setelah migrasi = %v", out)
	}
	if hits, err := SearchTracks(db, "kelana", 5); err != nil || len(hits) != 1 {
		t.Fatalf("FTS setelah migrasi: %v %d", err, len(hits))
	}
}
