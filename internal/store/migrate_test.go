package store

import (
	"database/sql"
	"fmt"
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
	if err := apply(db, 1, migrations[0].ddl); err != nil {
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

// TestPruneRevokedAPITokens membuktikan hanya token dicabut yang lebih tua dari
// cutoff yang dihapus permanen; token aktif dan token yang baru dicabut tetap utuh.
func TestPruneRevokedAPITokens(t *testing.T) {
	db := newTestDB(t)
	u, err := CreateUser(db, CreateUserInput{
		Username: "prunetok",
		Password: "pw-" + "12345678",
		Role:     RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	oldTok, _, err := CreateAPIToken(db, u.ID, "Old Revoked", "player")
	if err != nil {
		t.Fatalf("CreateAPIToken old: %v", err)
	}
	recentTok, _, err := CreateAPIToken(db, u.ID, "Recent Revoked", "player")
	if err != nil {
		t.Fatalf("CreateAPIToken recent: %v", err)
	}
	activeTok, _, err := CreateAPIToken(db, u.ID, "Still Active", "player")
	if err != nil {
		t.Fatalf("CreateAPIToken active: %v", err)
	}

	oldAt := time.Now().Add(-10 * 24 * time.Hour).Unix()
	recentAt := time.Now().Add(-1 * time.Hour).Unix()
	if _, err := db.Exec(`UPDATE api_tokens SET revoked_at = ? WHERE id = ?`, oldAt, oldTok.ID); err != nil {
		t.Fatalf("revoke old: %v", err)
	}
	if _, err := db.Exec(`UPDATE api_tokens SET revoked_at = ? WHERE id = ?`, recentAt, recentTok.ID); err != nil {
		t.Fatalf("revoke recent: %v", err)
	}

	n, err := PruneRevokedAPITokens(db, time.Now().Add(-7*24*time.Hour).Unix())
	if err != nil {
		t.Fatalf("PruneRevokedAPITokens: %v", err)
	}
	if n != 1 {
		t.Fatalf("PruneRevokedAPITokens menghapus %d baris, mau 1", n)
	}

	items, err := ListAPITokens(db, u.ID)
	if err != nil {
		t.Fatalf("ListAPITokens: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("sisa token = %d, mau 2 (%+v)", len(items), items)
	}
	for _, it := range items {
		if it.ID == oldTok.ID {
			t.Fatalf("token lama seharusnya sudah terhapus")
		}
		if it.ID != recentTok.ID && it.ID != activeTok.ID {
			t.Fatalf("token tak dikenal tersisa: %+v", it)
		}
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
	if err := apply(db, 1, migrations[0].ddl); err != nil {
		t.Fatalf("apply v1: %v", err)
	}
	if err := apply(db, 2, migrations[1].ddl); err != nil {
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
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d (SchemaVersion)", got, SchemaVersion)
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

// tableExists melaporkan apakah tabel bernama ada di skema.
func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatalf("cek tabel %s: %v", name, err)
	}
	return n > 0
}

// columnExists melaporkan apakah tabel punya kolom bernama.
func columnExists(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatalf("pragma_table_info(%s): %v", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan kolom %s: %v", table, err)
		}
		if name == column {
			return true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterasi kolom %s: %v", table, err)
	}
	return false
}

// TestMigrateV3ToV4IsAdditive membuktikan instance v3 yang sudah berisi data
// (keys, usage, settings, events) naik ke v4 — tabel users + kolom
// keys.user_id — tanpa kehilangan satu baris pun, dan key lama tetap berfungsi
// dengan user_id NULL.
func TestMigrateV3ToV4IsAdditive(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v3.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	for i := 0; i < 3; i++ {
		if err := apply(db, i+1, migrations[i].ddl); err != nil {
			t.Fatalf("apply v%d: %v", i+1, err)
		}
	}
	if got := userVersion(t, db); got != 3 {
		t.Fatalf("user_version awal = %d, mau 3", got)
	}
	if tableExists(t, db, "users") {
		t.Fatal("tabel users sudah ada di v3, tidak bisa membuktikan migrasi")
	}

	// Data yang harus selamat: satu key, satu baris usage, satu setelan, satu event.
	if _, err := db.Exec(`INSERT INTO keys (hash, hint, note, created_at, expires_at)
		VALUES ('hash-lama', 'bd_live_lama', 'key lama', 1, 9999999999)`); err != nil {
		t.Fatalf("insert key lama: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO usage (key_id, day, bytes, tracks) VALUES (1, '2026-12-09', 4242, 7)`); err != nil {
		t.Fatalf("insert usage lama: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO settings (k, v) VALUES ('kuota_per_ip', '120')`); err != nil {
		t.Fatalf("insert setting lama: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO events (at, kind, key_id, detail) VALUES (5, 'create', 1, 'lama')`); err != nil {
		t.Fatalf("insert event lama: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v3→v4: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d", got, SchemaVersion)
	}
	if !tableExists(t, db, "users") {
		t.Fatal("tabel users tidak dibuat oleh migrasi v4")
	}
	if !columnExists(t, db, "keys", "user_id") {
		t.Fatal("kolom keys.user_id tidak dibuat oleh migrasi v4")
	}

	// Tidak ada baris yang hilang.
	var notes []string
	rows, err := db.Query(`SELECT note FROM keys`)
	if err != nil {
		t.Fatalf("baca keys: %v", err)
	}
	for rows.Next() {
		var note sql.NullString
		if err := rows.Scan(&note); err != nil {
			t.Fatalf("scan note: %v", err)
		}
		notes = append(notes, note.String)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("iterasi keys: %v", err)
	}
	if len(notes) != 1 || notes[0] != "key lama" {
		t.Fatalf("baris keys = %v, mau satu 'key lama'", notes)
	}
	var bytes, tracks int64
	if err := db.QueryRow(`SELECT bytes, tracks FROM usage WHERE day = '2026-12-09'`).Scan(&bytes, &tracks); err != nil {
		t.Fatalf("baris usage hilang: %v", err)
	}
	if bytes != 4242 || tracks != 7 {
		t.Fatalf("usage = %d/%d, mau 4242/7", bytes, tracks)
	}
	var settingValue string
	if err := db.QueryRow(`SELECT v FROM settings WHERE k = 'kuota_per_ip'`).Scan(&settingValue); err != nil {
		t.Fatalf("baris settings hilang: %v", err)
	}
	if settingValue != "120" {
		t.Fatalf("setting = %q, mau 120", settingValue)
	}
	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("baris events = %d (%v), mau 1", events, err)
	}

	// Key lama tetap terbaca dan user_id-nya NULL: deploy lama tidak mati.
	old, err := FindByID(db, 1)
	if err != nil {
		t.Fatalf("FindByID key lama: %v", err)
	}
	if old.UserID != nil {
		t.Fatalf("key lama user_id = %v, mau nil", *old.UserID)
	}
	if !Live(old, 1) {
		t.Fatal("key lama tidak lagi aktif setelah migrasi")
	}

	// Akun baru bisa langsung menaungi key baru.
	u, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-kuat"})
	if err != nil {
		t.Fatalf("CreateUser setelah migrasi: %v", err)
	}
	cred, err := CreateKey(db, CreateOpts{Note: "key bunda", UserID: &u.ID})
	if err != nil {
		t.Fatalf("CreateKey dengan user_id: %v", err)
	}
	mine, err := KeysByUser(db, u.ID)
	if err != nil {
		t.Fatalf("KeysByUser: %v", err)
	}
	if len(mine) != 1 || mine[0].ID != cred.ID {
		t.Fatalf("KeysByUser = %+v, mau satu key #%d", mine, cred.ID)
	}

	// Idempoten: migrasi kedua tidak melakukan apa pun.
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version setelah Migrate ulang = %d, mau %d", got, SchemaVersion)
	}
}

// TestMigrateV4ToV5IsAdditive: kolom events.user_id ditambahkan tanpa
// menyentuh baris lama. Event lama tetap terbaca (user_id NULL), dan event baru
// bisa mencatat akun pelaku — tanpa itu, audit "siapa mencabut key ini" tidak
// bisa dijawab setelah portal publik dihapus.
func TestMigrateV4ToV5IsAdditive(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v4.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	for i := 0; i < 4; i++ {
		if err := apply(db, i+1, migrations[i].ddl); err != nil {
			t.Fatalf("apply v%d: %v", i+1, err)
		}
	}
	if got := userVersion(t, db); got != 4 {
		t.Fatalf("user_version awal = %d, mau 4", got)
	}
	if columnExists(t, db, "events", "user_id") {
		t.Fatal("kolom events.user_id sudah ada di v4, tidak bisa membuktikan migrasi")
	}

	if _, err := db.Exec(`INSERT INTO users (username, display_name, password_hash, role, created_at)
		VALUES ('owner', 'Owner', 'x', 'owner', 1)`); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO events (at, kind, key_id, detail) VALUES (5, 'create', 1, 'lama')`); err != nil {
		t.Fatalf("insert event lama: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v4→v5: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d (SchemaVersion)", got, SchemaVersion)
	}
	if !columnExists(t, db, "events", "user_id") {
		t.Fatal("kolom events.user_id tidak dibuat oleh migrasi v5")
	}

	// Event lama: tetap ada, user_id NULL.
	events, err := RecentEvents(db, 10)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	if len(events) != 1 || events[0].UserID != nil {
		t.Fatalf("event lama = %+v, mau satu baris tanpa user_id", events)
	}

	// Event baru dengan pelaku tercatat (memakai ID acak owner setelah migrasi v10).
	owner, err := UserByName(db, "owner")
	if err != nil {
		t.Fatalf("UserByName owner: %v", err)
	}
	uid := owner.ID
	LogEventUser(db, "revoke", &uid, nil, nil, "mandiri")
	events, err = RecentEvents(db, 10)
	if err != nil {
		t.Fatalf("RecentEvents kedua: %v", err)
	}
	if len(events) != 2 || events[0].UserID == nil || *events[0].UserID != uid {
		t.Fatalf("event baru = %+v, mau user_id %d", events, uid)
	}
}

func TestMigrateV5ToV6CoversAndISRC(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v5.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	for i := 0; i < 5; i++ {
		if err := apply(db, i+1, migrations[i].ddl); err != nil {
			t.Fatalf("apply v%d: %v", i+1, err)
		}
	}
	if got := userVersion(t, db); got != 5 {
		t.Fatalf("user_version awal = %d, mau 5", got)
	}
	if _, err := db.Exec(`INSERT INTO tracks
		(id, path, title, artist, codec, size_bytes, content_hash, added_at, updated_at)
		VALUES ('trk-old', 'a.flac', 'Lama', 'Artis', 'flac', 100, 'hash-audio', 1, 1)`); err != nil {
		t.Fatalf("insert track lama: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v5→v6: %v", err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d", got, SchemaVersion)
	}
	if !columnExists(t, db, "tracks", "cover_hash") || !columnExists(t, db, "tracks", "isrc") {
		t.Fatal("kolom cover_hash/isrc tidak dibuat oleh migrasi v6")
	}

	// Simpan sampul, lalu indeks ulang track lama dengan content_hash sama:
	// harus menghasilkan TrackUpdated (bukan TrackUnchanged) dan mengisi cover_hash+isrc.
	coverHash := strings.Repeat("a", 64)
	if err := UpsertCover(db, Cover{Hash: coverHash, Mime: "image/jpeg", Data: []byte{0xff, 0xd8, 0xff}}); err != nil {
		t.Fatalf("UpsertCover: %v", err)
	}
	// Idempoten: simpan ulang hash yang sama tidak gagal.
	if err := UpsertCover(db, Cover{Hash: coverHash, Mime: "image/jpeg", Data: []byte{0xff, 0xd8, 0xff}}); err != nil {
		t.Fatalf("UpsertCover ulang: %v", err)
	}

	out, err := UpsertTrack(db, Track{
		Path:        "a.flac",
		Title:       "Lama",
		Artist:      "Artis",
		Codec:       "flac",
		SizeBytes:   100,
		ContentHash: "hash-audio",
		CoverHash:   coverHash,
		ISRC:        "USUM72401234",
	})
	if err != nil {
		t.Fatalf("UpsertTrack isi cover: %v", err)
	}
	if out != TrackUpdated {
		t.Fatalf("outcome = %v, mau TrackUpdated saat cover_hash/isrc baru terisi", out)
	}

	// Upsert kedua kali dengan cover_hash+isrc sama → TrackUnchanged.
	out, err = UpsertTrack(db, Track{
		Path:        "a.flac",
		Title:       "Lama",
		Artist:      "Artis",
		Codec:       "flac",
		SizeBytes:   100,
		ContentHash: "hash-audio",
		CoverHash:   coverHash,
		ISRC:        "USUM72401234",
	})
	if err != nil || out != TrackUnchanged {
		t.Fatalf("outcome kedua = %v err=%v, mau TrackUnchanged", out, err)
	}

	got, err := GetTrack(db, "trk-old")
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if got.CoverHash != coverHash || got.ISRC != "USUM72401234" {
		t.Fatalf("track = %+v, mau cover_hash=%s isrc=USUM72401234", got, coverHash)
	}

	c, err := GetCover(db, coverHash)
	if err != nil || c.Mime != "image/jpeg" || len(c.Data) != 3 {
		t.Fatalf("GetCover = %+v err=%v", c, err)
	}

	// PruneOrphanCovers tidak boleh menghapus sampul yang masih dirujuk,
	// tapi menghapus setelah track-nya dihapus.
	if pruned, err := PruneOrphanCovers(db); err != nil || pruned != 0 {
		t.Fatalf("PruneOrphanCovers aktif = %d err=%v, mau 0", pruned, err)
	}
	if err := DeleteTrackByPath(db, "a.flac"); err != nil {
		t.Fatalf("DeleteTrackByPath: %v", err)
	}
	if pruned, err := PruneOrphanCovers(db); err != nil || pruned != 1 {
		t.Fatalf("PruneOrphanCovers yatim = %d err=%v, mau 1", pruned, err)
	}
	if _, err := GetCover(db, coverHash); err != ErrCoverNotFound {
		t.Fatalf("GetCover setelah prune = %v, mau ErrCoverNotFound", err)
	}
}

// TestMigrateV9ToV10RandomUserIDs membuktikan users.id berurutan (1, 2) diubah
// ke ID acak unik 9 digit beserta seluruh 10 tabel FK terkait tanpa merusak integritas.
func TestMigrateV9ToV10RandomUserIDs(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v9.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	for i := 0; i < 9; i++ {
		if err := apply(db, i+1, migrations[i].ddl); err != nil {
			t.Fatalf("apply v%d: %v", i+1, err)
		}
	}
	if got := userVersion(t, db); got != 9 {
		t.Fatalf("user_version awal = %d, mau 9", got)
	}

	// Seed 2 akun berurutan + 1 baris di tiap tabel FK yang merujuk users(id).
	for _, seed := range []struct {
		id   int64
		name string
	}{
		{1, "owner_legacy"},
		{2, "member_legacy"},
	} {
		if _, err := db.Exec(`INSERT INTO users (id, username, display_name, password_hash, role, created_at)
			VALUES (?, ?, ?, 'phc-placeholder', 'member', 100)`, seed.id, seed.name, seed.name); err != nil {
			t.Fatalf("seed user %d: %v", seed.id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO keys (id, hash, hint, note, created_at, expires_at, user_id)
		VALUES (10, 'kh1', 'h1', 'k1', 100, 9999999999, 1)`); err != nil {
		t.Fatalf("seed keys: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO events (at, kind, user_id, detail) VALUES (100, 'create', 1, 'e1')`); err != nil {
		t.Fatalf("seed events: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO user_storages (id, user_id, label, endpoint, bucket, access_key_enc, secret_key_enc, created_at, updated_at)
		VALUES ('st1', 2, 'r2', 'https://r2.example', 'bkt', X'01', X'02', 100, 100)`); err != nil {
		t.Fatalf("seed user_storages: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO tracks (id, path, title, artist, codec, size_bytes, scope, owner_user_id, added_at, updated_at)
		VALUES ('trk1', 'p/1.flac', 'T', 'A', 'flac', 123, 'personal', 2, 100, 100)`); err != nil {
		t.Fatalf("seed tracks: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO playlists (id, user_id, name, created_at, updated_at)
		VALUES ('pl1', 2, 'PL', 100, 100)`); err != nil {
		t.Fatalf("seed playlists: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO favorites (user_id, track_id, created_at) VALUES (2, 'trk1', 100)`); err != nil {
		t.Fatalf("seed favorites: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO play_history (user_id, track_id, played_at) VALUES (2, 'trk1', 100)`); err != nil {
		t.Fatalf("seed play_history: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO subsonic_tokens (user_id, username, secret_enc, created_at)
		VALUES (2, 'member_legacy', X'01', 100)`); err != nil {
		t.Fatalf("seed subsonic_tokens: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO api_tokens (id, user_id, name, token_hash, created_at)
		VALUES ('tok1', 1, 'laptop', 'th1', 100)`); err != nil {
		t.Fatalf("seed api_tokens: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO email_verifications (user_id, purpose, target_email, code_hash, created_at, expires_at)
		VALUES (2, 'verify_email', 'm@example.test', 'ch1', 100, 999999)`); err != nil {
		t.Fatalf("seed email_verifications: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v9→v%d: %v", SchemaVersion, err)
	}
	if got := userVersion(t, db); got != SchemaVersion {
		t.Fatalf("user_version = %d, mau %d (SchemaVersion)", got, SchemaVersion)
	}

	u1, err := UserByName(db, "owner_legacy")
	if err != nil {
		t.Fatalf("UserByName owner_legacy: %v", err)
	}
	u2, err := UserByName(db, "member_legacy")
	if err != nil {
		t.Fatalf("UserByName member_legacy: %v", err)
	}
	for _, id := range []int64{u1.ID, u2.ID} {
		if id < minRandomUserID || id > maxRandomUserID {
			t.Fatalf("user ID hasil migrasi = %d di luar rentang [%d, %d]", id, minRandomUserID, maxRandomUserID)
		}
	}
	if u1.ID == u2.ID {
		t.Fatalf("user ID hasil migrasi bentrok: %d", u1.ID)
	}

	checks := []struct {
		q    string
		want int64
	}{
		{`SELECT user_id FROM keys WHERE id = 10`, u1.ID},
		{`SELECT user_id FROM events WHERE detail = 'e1'`, u1.ID},
		{`SELECT user_id FROM api_tokens WHERE id = 'tok1'`, u1.ID},
		{`SELECT user_id FROM user_storages WHERE id = 'st1'`, u2.ID},
		{`SELECT owner_user_id FROM tracks WHERE id = 'trk1'`, u2.ID},
		{`SELECT user_id FROM playlists WHERE id = 'pl1'`, u2.ID},
		{`SELECT user_id FROM favorites WHERE track_id = 'trk1'`, u2.ID},
		{`SELECT user_id FROM play_history WHERE track_id = 'trk1'`, u2.ID},
		{`SELECT user_id FROM subsonic_tokens WHERE username = 'member_legacy'`, u2.ID},
		{`SELECT user_id FROM email_verifications WHERE target_email = 'm@example.test'`, u2.ID},
	}
	for _, c := range checks {
		var got int64
		if err := db.QueryRow(c.q).Scan(&got); err != nil {
			t.Fatalf("cek %s: %v", c.q, err)
		}
		if got != c.want {
			t.Fatalf("cek %s = %d, mau %d", c.q, got, c.want)
		}
	}
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("ditemukan pelanggaran FK setelah migrasi v10")
	}

	// Pastikan pemetaan old_id -> new_id disimpan untuk re-seal secret AAD.
	old1, ok1, err := LegacyUserID(db, u1.ID)
	if err != nil || !ok1 || old1 != 1 {
		t.Fatalf("LegacyUserID(u1) = (%d, %v, %v), mau (1, true, nil)", old1, ok1, err)
	}
	old2, ok2, err := LegacyUserID(db, u2.ID)
	if err != nil || !ok2 || old2 != 2 {
		t.Fatalf("LegacyUserID(u2) = (%d, %v, %v), mau (2, true, nil)", old2, ok2, err)
	}
}

// TestMigrateV10ToV11TokenExpiryAndBlobQueue memastikan token admin warisan
// dicabut saat migrasi v11, token expired ditolak, dan antrean blob bekerja.
func TestMigrateV10ToV11TokenExpiryAndBlobQueue(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "v10.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	for i := 0; i < 10; i++ {
		if migrations[i].fn != nil {
			if err := migrations[i].fn(db); err != nil {
				t.Fatalf("apply v%d: %v", i+1, err)
			}
			if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := apply(db, i+1, migrations[i].ddl); err != nil {
			t.Fatalf("apply v%d: %v", i+1, err)
		}
	}

	u, err := CreateUser(db, CreateUserInput{
		Username: "owner_v10", Password: "owner-v10-pass-check", Role: RoleOwner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO api_tokens (id, user_id, name, token_hash, scopes, created_at)
		 VALUES ('legacy-admin', ?, 'Old Admin', 'hash-admin', 'admin', 100),
		        ('legacy-admin-space', ?, 'Old Admin Space', 'hash-admin-sp', 'admin player', 100),
		        ('legacy-admin-semi', ?, 'Old Admin Semi', 'hash-admin-sc', 'player;admin', 100),
		        ('legacy-player', ?, 'Old Player', 'hash-player', 'player', 100),
		        ('legacy-player-fresh', ?, 'Fresh Player', 'hash-player-fresh', 'player', ?)`,
		u.ID, u.ID, u.ID, u.ID, u.ID, time.Now().Unix()-60,
	); err != nil {
		t.Fatalf("seed legacy tokens: %v", err)
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate v10→v11: %v", err)
	}

	for _, id := range []string{"legacy-admin", "legacy-admin-space", "legacy-admin-semi"} {
		var rev sql.NullInt64
		if err := db.QueryRow(`SELECT revoked_at FROM api_tokens WHERE id = ?`, id).Scan(&rev); err != nil {
			t.Fatal(err)
		}
		if !rev.Valid {
			t.Fatalf("legacy admin token %q seharusnya otomatis dicabut pada migrasi v11", id)
		}
	}
	var playerRevoked sql.NullInt64
	var playerExp sql.NullInt64
	if err := db.QueryRow(`SELECT revoked_at, expires_at FROM api_tokens WHERE id = 'legacy-player'`).Scan(&playerRevoked, &playerExp); err != nil {
		t.Fatal(err)
	}
	if playerRevoked.Valid {
		t.Fatal("legacy player token seharusnya tetap tidak dicabut pada migrasi v11")
	}
	if !playerExp.Valid || playerExp.Int64 != 100+2592000 {
		t.Fatalf("legacy player expires_at = %+v, mau 2592100", playerExp)
	}
	var freshExp sql.NullInt64
	if err := db.QueryRow(`SELECT expires_at FROM api_tokens WHERE id = 'legacy-player-fresh'`).Scan(&freshExp); err != nil {
		t.Fatal(err)
	}
	if !freshExp.Valid || freshExp.Int64 <= time.Now().Unix() {
		t.Fatalf("fresh player expires_at seharusnya ter-backfill ke masa depan: %+v", freshExp)
	}

	tok, plain, err := CreateAPIToken(db, u.ID, "Expiring", "player")
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt == nil || *tok.ExpiresAt <= tok.CreatedAt {
		t.Fatalf("expires_at tidak diset: %+v", tok)
	}
	if _, err := FindAPIToken(db, plain); err != nil {
		t.Fatalf("token baru harus valid: %v", err)
	}
	if _, err := db.Exec(`UPDATE api_tokens SET expires_at = ? WHERE id = ?`, time.Now().Unix()-10, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := FindAPIToken(db, plain); err != ErrTokenNotFound {
		t.Fatalf("token expired harus ditolak, dapat %v", err)
	}
	// Fail-closed: token dengan expires_at NULL wajib ditolak FindAPIToken.
	if _, err := db.Exec(`UPDATE api_tokens SET expires_at = NULL WHERE id = ?`, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := FindAPIToken(db, plain); err != ErrTokenNotFound {
		t.Fatalf("token expires_at NULL harus ditolak, dapat %v", err)
	}
	if _, err := db.Exec(`UPDATE api_tokens SET expires_at = ? WHERE id = ?`, time.Now().Unix()-10, tok.ID); err != nil {
		t.Fatal(err)
	}
	pruned, err := PruneRevokedAPITokens(db, time.Now().Unix())
	if err != nil || pruned < 1 {
		t.Fatalf("PruneRevokedAPITokens = %d, %v; mau >= 1", pruned, err)
	}

	if err := EnqueuePendingBlobDelete(db, "vault/u/poison.flac", "permanent error"); err != nil {
		t.Fatal(err)
	}
	items, err := ListPendingBlobDeletes(db, 10)
	if err != nil || len(items) != 1 || items[0].Path != "vault/u/poison.flac" || items[0].Attempts != 1 {
		t.Fatalf("ListPendingBlobDeletes = %+v, %v", items, err)
	}
	if err := TouchPendingBlobDeleteError(db, items[0].ID, "still down"); err != nil {
		t.Fatal(err)
	}
	if err := EnqueuePendingBlobDelete(db, "vault/u/fresh.flac", "transient"); err != nil {
		t.Fatal(err)
	}
	// Path dengan attempts lebih rendah harus didahulukan agar poison path tidak memblokir antrean.
	items, err = ListPendingBlobDeletes(db, 10)
	if err != nil || len(items) != 2 || items[0].Path != "vault/u/fresh.flac" || items[1].Path != "vault/u/poison.flac" || items[1].Attempts != 2 {
		t.Fatalf("urutan anti-poison salah: %+v, %v", items, err)
	}
	if err := DeletePendingBlobDeleteByPath(db, "vault/u/fresh.flac"); err != nil {
		t.Fatal(err)
	}
	if err := DeletePendingBlobDelete(db, items[1].ID); err != nil {
		t.Fatal(err)
	}
	items, err = ListPendingBlobDeletes(db, 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("antrean seharusnya kosong: %+v, %v", items, err)
	}

	if _, err := UpsertTrack(db, Track{
		ID: "trk-live-path-1", Path: "vault/u/reused.flac", Title: "Reused", Artist: "A", Codec: "flac", SizeBytes: 10, Scope: TrackScopeGlobal,
	}); err != nil {
		t.Fatal(err)
	}
	if inUse, err := TrackPathInUse(db, "vault/u/reused.flac"); err != nil || !inUse {
		t.Fatalf("TrackPathInUse live = (%v, %v), mau (true, nil)", inUse, err)
	}
	if inUse, err := TrackPathInUse(db, "vault/u/gone.flac"); err != nil || inUse {
		t.Fatalf("TrackPathInUse gone = (%v, %v), mau (false, nil)", inUse, err)
	}
}

// TestSchemaVersionMatchesMigrations menjaga konsistensi konstanta SchemaVersion
// dengan slice migrations agar langkah berikutnya tidak terlewati atau panik.
func TestSchemaVersionMatchesMigrations(t *testing.T) {
	if SchemaVersion != len(migrations) {
		t.Fatalf("SchemaVersion = %d, len(migrations) = %d", SchemaVersion, len(migrations))
	}
}
