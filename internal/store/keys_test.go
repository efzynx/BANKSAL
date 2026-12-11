package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
)

// newTestDB membuka file SQLite sementara dan menjalankan migrasi.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	t.Cleanup(func() {
		Invalidate()
		db.Close()
	})
	return db
}

// testCfg adalah config minimal untuk seed settings.
func testCfg() *config.Config {
	return &config.Config{
		DailyTracksPerIP:  120,
		DailyBudgetGB:     20,
		MediaConcurrency:  3,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 60,
		KeyCreatePerHour:  5,
	}
}

func intPtr(v int) *int { return &v }

var keyPattern = regexp.MustCompile(`^bks_live_[a-z2-7]{26}$`)

func TestNewKeyFormat(t *testing.T) {
	seen := make(map[string]bool, 100)
	for i := 0; i < 100; i++ {
		plain, hint, err := NewKey()
		if err != nil {
			t.Fatalf("NewKey: %v", err)
		}
		if !keyPattern.MatchString(plain) {
			t.Fatalf("key %q tidak cocok %s", plain, keyPattern)
		}
		if len(plain) != len(KeyPrefix)+keyLen {
			t.Fatalf("panjang key = %d, mau %d (%q)", len(plain), len(KeyPrefix)+keyLen, plain)
		}
		if len(hint) != hintLen {
			t.Fatalf("panjang hint = %d, mau %d", len(hint), hintLen)
		}
		if hint != plain[len(KeyPrefix):len(KeyPrefix)+hintLen] {
			t.Fatalf("hint %q bukan 6 char pertama setelah prefix dari %q", hint, plain)
		}
		if seen[plain] {
			t.Fatalf("key duplikat: %q", plain)
		}
		seen[plain] = true
	}
}

// TestLegacyBDLiveKeyStillAuthenticates memastikan key lama berprefix bd_live_
// yang sudah ada di SQLite tetap ditemukan FindByKey setelah prefix baru bks_live_.
func TestLegacyBDLiveKeyStillAuthenticates(t *testing.T) {
	db := newTestDB(t)
	legacyPlain := LegacyKeyPrefix + "abcdefghijklmnopqrstuvwxyz"
	now := time.Now().Unix()
	if _, err := db.Exec(
		`INSERT INTO keys (hash, hint, note, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		HashKey(legacyPlain), "abcdef", "key lama", now, now+86400,
	); err != nil {
		t.Fatalf("insert legacy key: %v", err)
	}
	found, err := FindByKey(db, legacyPlain)
	if err != nil {
		t.Fatalf("FindByKey legacy: %v", err)
	}
	if found.Note != "key lama" || !Live(found, now) {
		t.Fatalf("key legacy tidak cocok: %+v", found)
	}
}

func TestCreateKeyStoresHashOnly(t *testing.T) {
	db := newTestDB(t)

	created, err := CreateKey(db, CreateOpts{Note: "AudioBridge Pro"})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if !keyPattern.MatchString(created.Plain) {
		t.Fatalf("key mentah %q tidak sesuai pola", created.Plain)
	}
	if created.Hint != created.Plain[len(KeyPrefix):len(KeyPrefix)+hintLen] {
		t.Fatalf("hint hasil %q tidak cocok dengan key %q", created.Hint, created.Plain)
	}

	var storedHash, storedHint, storedNote string
	if err := db.QueryRow(
		`SELECT hash, hint, note FROM keys WHERE id = ?`, created.ID,
	).Scan(&storedHash, &storedHint, &storedNote); err != nil {
		t.Fatalf("baca baris key: %v", err)
	}
	if storedHash == created.Plain {
		t.Fatal("database menyimpan key mentah, seharusnya sha256")
	}
	if storedHash != HashKey(created.Plain) {
		t.Fatalf("hash tersimpan %q != sha256(key) %q", storedHash, HashKey(created.Plain))
	}
	if len(storedHash) != 64 {
		t.Fatalf("panjang hash = %d, mau 64 hex", len(storedHash))
	}
	if storedHint != created.Hint {
		t.Fatalf("hint tersimpan %q != %q", storedHint, created.Hint)
	}
	if storedNote != "AudioBridge Pro" {
		t.Fatalf("note tersimpan %q", storedNote)
	}

	// SHA-256 deterministik: key yang sama selalu menghasilkan hash yang sama.
	if HashKey(created.Plain) != HashKey(created.Plain) {
		t.Fatal("HashKey tidak deterministik")
	}
	again := HashKey(created.Plain)
	if again != storedHash {
		t.Fatalf("hash kedua %q != hash tersimpan %q", again, storedHash)
	}

	k, err := FindByKey(db, created.Plain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if k.ID != created.ID || k.Hash != storedHash {
		t.Fatalf("FindByKey mengembalikan baris salah: %+v", k)
	}
	if _, err := FindByKey(db, "bd_live_aaaaaaaaaaaaaaaaaaaaaaaaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindByKey key asing = %v, mau ErrNotFound", err)
	}
	if _, err := FindByKey(db, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindByKey kosong = %v, mau ErrNotFound", err)
	}
}

func TestCreateKeyExpiry(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	def, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey default: %v", err)
	}
	if got := def.ExpiresAt - def.CreatedAt; got != 30*DaySeconds {
		t.Fatalf("default days = %d detik, mau %d", got, 30*DaySeconds)
	}

	week, err := CreateKey(db, CreateOpts{Days: 7})
	if err != nil {
		t.Fatalf("CreateKey Days=7: %v", err)
	}
	if got := week.ExpiresAt - week.CreatedAt; got != 7*DaySeconds {
		t.Fatalf("Days=7 → %d detik, mau %d", got, 7*DaySeconds)
	}
	k, err := FindByID(db, week.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.ExpiresAt != k.CreatedAt+7*DaySeconds {
		t.Fatalf("expires_at tersimpan %d, mau created_at+7h", k.ExpiresAt)
	}

	if _, err := CreateKey(db, CreateOpts{Days: 31}); !errors.Is(err, ErrOverMaxDays) {
		t.Fatalf("Days=31 = %v, mau ErrOverMaxDays", err)
	}
	if _, err := CreateKey(db, CreateOpts{Days: -1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Days=-1 = %v, mau ErrInvalid", err)
	}
}

func TestCreateKeyPassword(t *testing.T) {
	db := newTestDB(t)

	withPw, err := CreateKey(db, CreateOpts{Password: "kata-sandi"})
	if err != nil {
		t.Fatalf("CreateKey berpassword: %v", err)
	}
	k, err := FindByID(db, withPw.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.PasswordHash == nil {
		t.Fatal("password_hash NULL untuk key berpassword")
	}
	if *k.PasswordHash == "kata-sandi" {
		t.Fatal("password disimpan plaintext")
	}
	if !strings.HasPrefix(*k.PasswordHash, "$argon2id$") {
		t.Fatalf("password_hash bukan argon2id PHC: %q", *k.PasswordHash)
	}
	if !auth.VerifyPassword(*k.PasswordHash, "kata-sandi") {
		t.Fatal("VerifyPassword menolak password benar")
	}
	if auth.VerifyPassword(*k.PasswordHash, "salah-sekali") {
		t.Fatal("VerifyPassword menerima password salah")
	}

	admin, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey admin: %v", err)
	}
	ak, err := FindByID(db, admin.ID)
	if err != nil {
		t.Fatalf("FindByID admin: %v", err)
	}
	if ak.PasswordHash != nil {
		t.Fatalf("key admin punya password_hash %q, mau NULL", *ak.PasswordHash)
	}

	if _, err := CreateKey(db, CreateOpts{Password: "pendek"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("password 6 char = %v, mau ErrInvalid", err)
	}
}

func TestCreateKeyOverrides(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	ok, err := CreateKey(db, CreateOpts{
		DailyMB: intPtr(512), DailyTracks: intPtr(60), Slots: intPtr(2),
	})
	if err != nil {
		t.Fatalf("CreateKey override sah: %v", err)
	}
	k, err := FindByID(db, ok.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.DailyMB == nil || *k.DailyMB != 512 || k.DailyTracks == nil || *k.DailyTracks != 60 ||
		k.Slots == nil || *k.Slots != 2 {
		t.Fatalf("override tidak tersimpan: %+v", k)
	}

	if _, err := CreateKey(db, CreateOpts{DailyTracks: intPtr(61)}); !errors.Is(err, ErrOverMaxTracks) {
		t.Fatalf("daily_tracks 61 = %v, mau ErrOverMaxTracks", err)
	}
	if _, err := CreateKey(db, CreateOpts{DailyTracks: intPtr(0)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("daily_tracks 0 = %v, mau ErrInvalid", err)
	}
	if _, err := CreateKey(db, CreateOpts{DailyMB: intPtr(0)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("daily_mb 0 = %v, mau ErrInvalid", err)
	}
	if _, err := CreateKey(db, CreateOpts{Slots: intPtr(0)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("slots 0 = %v, mau ErrInvalid", err)
	}
}

func TestKeyStatusTriState(t *testing.T) {
	db := newTestDB(t)
	now := time.Now().Unix()

	created, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	k, err := FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got := StatusOf(k, now); got != Aktif {
		t.Fatalf("status awal = %q, mau %q", got, Aktif)
	}
	if !Live(k, now) {
		t.Fatal("key baru tidak Live")
	}

	if err := RevokeByID(db, k.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	k, err = FindByID(db, k.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt == nil {
		t.Fatal("revoked_at NULL setelah cabut")
	}
	if got := StatusOf(k, now); got != Dicabut {
		t.Fatalf("status setelah cabut = %q, mau %q", got, Dicabut)
	}
	if Live(k, now) {
		t.Fatal("key dicabut masih Live")
	}
	// Cabut dua kali idempoten.
	if err := RevokeByID(db, k.ID); err != nil {
		t.Fatalf("RevokeByID kedua: %v", err)
	}

	if err := RestoreByID(db, k.ID); err != nil {
		t.Fatalf("RestoreByID: %v", err)
	}
	k, err = FindByID(db, k.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt != nil {
		t.Fatal("revoked_at tidak NULL setelah pulihkan")
	}
	if got := StatusOf(k, now); got != Aktif {
		t.Fatalf("status setelah pulih = %q, mau %q", got, Aktif)
	}

	// Kedaluwarsa: expires_at di masa lalu. Kedaluwarsa menang bila tidak dicabut.
	if _, err := db.Exec(`UPDATE keys SET expires_at = ? WHERE id = ?`, now-1, k.ID); err != nil {
		t.Fatalf("set expires_at: %v", err)
	}
	k, err = FindByID(db, k.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got := StatusOf(k, now); got != Kedaluwarsa {
		t.Fatalf("status = %q, mau %q", got, Kedaluwarsa)
	}
	if Live(k, now) {
		t.Fatal("key kedaluwarsa masih Live")
	}

	// Dicabut menang atas kedaluwarsa (§2).
	if err := RevokeByID(db, k.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	k, err = FindByID(db, k.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got := StatusOf(k, now); got != Dicabut {
		t.Fatalf("status key expired+dicabut = %q, mau %q", got, Dicabut)
	}

	if err := RevokeByID(db, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokeByID id asing = %v, mau ErrNotFound", err)
	}
	if err := RestoreByID(db, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestoreByID id asing = %v, mau ErrNotFound", err)
	}
}

func TestMatchesIP(t *testing.T) {
	db := newTestDB(t)
	created, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	k, err := FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}

	if !MatchesIP(k, "hash-apa-saja") {
		t.Fatal("key tanpa ip_hash harus bebas IP")
	}

	ipHash := "abcdef0123456789abcdef0123456789"
	if _, err := db.Exec(`UPDATE keys SET ip_hash = ? WHERE id = ?`, ipHash, k.ID); err != nil {
		t.Fatalf("set ip_hash: %v", err)
	}
	k, err = FindByID(db, k.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.IPHash == nil || *k.IPHash != ipHash {
		t.Fatalf("ip_hash tersimpan salah: %+v", k.IPHash)
	}
	if !MatchesIP(k, ipHash) {
		t.Fatal("IP yang cocok ditolak")
	}
	if MatchesIP(k, "hash-lain") {
		t.Fatal("IP yang tidak cocok diterima")
	}
}

func TestRevokeWithPassword(t *testing.T) {
	db := newTestDB(t)

	created, err := CreateKey(db, CreateOpts{Password: "rahasia-123"})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	if err := RevokeWithPassword(db, "bd_live_aaaaaaaaaaaaaaaaaaaaaaaaaa", "rahasia-123"); !errors.Is(err, ErrAuth) {
		t.Fatalf("key tak dikenal = %v, mau ErrAuth", err)
	}

	admin, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey admin: %v", err)
	}
	if err := RevokeWithPassword(db, admin.Plain, "apa saja"); !errors.Is(err, ErrAuth) {
		t.Fatalf("key admin = %v, mau ErrAuth", err)
	}

	// Password salah: revoked_at tidak berubah.
	if err := RevokeWithPassword(db, created.Plain, "password-salah"); !errors.Is(err, ErrAuth) {
		t.Fatalf("password salah = %v, mau ErrAuth", err)
	}
	k, err := FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt != nil {
		t.Fatal("revoked_at berubah setelah password salah")
	}

	// Password benar: tercabut.
	if err := RevokeWithPassword(db, created.Plain, "rahasia-123"); err != nil {
		t.Fatalf("RevokeWithPassword benar: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt == nil {
		t.Fatal("revoked_at NULL setelah cabut portal")
	}
	firstRevoke := *k.RevokedAt

	// Sudah dicabut + password benar → idempoten, tidak error, timestamp tetap.
	if err := RevokeWithPassword(db, created.Plain, "rahasia-123"); err != nil {
		t.Fatalf("RevokeWithPassword ulang: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt == nil || *k.RevokedAt != firstRevoke {
		t.Fatalf("revoked_at berubah pada cabut ulang: %+v", k.RevokedAt)
	}

	// Sudah dicabut + password salah → tetap ErrAuth.
	if err := RevokeWithPassword(db, created.Plain, "password-salah"); !errors.Is(err, ErrAuth) {
		t.Fatalf("cabut ulang password salah = %v, mau ErrAuth", err)
	}
}

func TestDeleteRemovesUsage(t *testing.T) {
	db := newTestDB(t)

	created, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	day := config.WIBDay(time.Now())
	if _, err := db.Exec(
		`INSERT INTO usage (key_id, day, bytes, tracks) VALUES (?, ?, ?, ?)`,
		created.ID, day, 1234, 7,
	); err != nil {
		t.Fatalf("insert usage: %v", err)
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM usage WHERE key_id = ?`, created.ID).Scan(&n); err != nil {
		t.Fatalf("hitung usage: %v", err)
	}
	if n != 1 {
		t.Fatalf("usage awal = %d baris, mau 1", n)
	}

	if err := DeleteByID(db, created.ID); err != nil {
		t.Fatalf("DeleteByID: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM usage WHERE key_id = ?`, created.ID).Scan(&n); err != nil {
		t.Fatalf("hitung usage: %v", err)
	}
	if n != 0 {
		t.Fatalf("usage tersisa %d baris setelah delete", n)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM keys WHERE id = ?`, created.ID).Scan(&n); err != nil {
		t.Fatalf("hitung keys: %v", err)
	}
	if n != 0 {
		t.Fatalf("key masih ada %d baris setelah delete", n)
	}
	if _, err := FindByID(db, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindByID setelah delete = %v, mau ErrNotFound", err)
	}
	if err := DeleteByID(db, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteByID ulang = %v, mau ErrNotFound", err)
	}
}

func TestRevokeAll(t *testing.T) {
	db := newTestDB(t)
	var ids []int64
	for i := 0; i < 3; i++ {
		c, err := CreateKey(db, CreateOpts{})
		if err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		ids = append(ids, c.ID)
	}
	if err := RevokeByID(db, ids[0]); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	first, err := FindByID(db, ids[0])
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	before := *first.RevokedAt

	n, err := RevokeAll(db)
	if err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	if n != 2 {
		t.Fatalf("RevokeAll mencabut %d key, mau 2 (yang sudah dicabut tidak dihitung)", n)
	}
	for _, id := range ids {
		k, err := FindByID(db, id)
		if err != nil {
			t.Fatalf("FindByID %d: %v", id, err)
		}
		if k.RevokedAt == nil {
			t.Fatalf("key #%d belum dicabut", id)
		}
		if id == ids[0] && *k.RevokedAt != before {
			t.Fatalf("revoked_at key yang sudah dicabut berubah: %d → %d", before, *k.RevokedAt)
		}
	}
	if n, err := RevokeAll(db); err != nil || n != 0 {
		t.Fatalf("RevokeAll kedua = (%d, %v), mau (0, nil)", n, err)
	}
}

func TestUpdateKey(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	created, err := CreateKey(db, CreateOpts{})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	longNote := strings.Repeat("n", 60)
	if err := UpdateKey(db, created.ID, KeyPatch{Note: &longNote}); err != nil {
		t.Fatalf("UpdateKey note: %v", err)
	}
	k, err := FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if len([]rune(k.Note)) != MaxNoteLen {
		t.Fatalf("note panjang %d rune, mau %d", len([]rune(k.Note)), MaxNoteLen)
	}

	seven := 7
	if err := UpdateKey(db, created.ID, KeyPatch{Days: &seven}); err != nil {
		t.Fatalf("UpdateKey days: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.ExpiresAt != k.CreatedAt+7*DaySeconds {
		t.Fatalf("expires_at = %d, mau created_at+7h (%d)", k.ExpiresAt, k.CreatedAt+7*DaySeconds)
	}
	if k.CreatedAt != created.CreatedAt {
		t.Fatalf("created_at berubah: %d → %d", created.CreatedAt, k.CreatedAt)
	}

	tooLong := 31
	if err := UpdateKey(db, created.ID, KeyPatch{Days: &tooLong}); !errors.Is(err, ErrOverMaxDays) {
		t.Fatalf("UpdateKey days=31 = %v, mau ErrOverMaxDays", err)
	}
	zeroDays := 0
	if err := UpdateKey(db, created.ID, KeyPatch{Days: &zeroDays}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateKey days=0 = %v, mau ErrInvalid", err)
	}

	unlimited := true
	if err := UpdateKey(db, created.ID, KeyPatch{Unlimited: &unlimited}); err != nil {
		t.Fatalf("UpdateKey unlimited: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if !k.Unlimited {
		t.Fatal("unlimited tidak tersimpan")
	}
	// unlimited tidak mengubah aturan kedaluwarsa (§2).
	if k.ExpiresAt != k.CreatedAt+7*DaySeconds {
		t.Fatalf("unlimited mengubah expires_at: %d", k.ExpiresAt)
	}

	over := 61
	if err := UpdateKey(db, created.ID, KeyPatch{DailyTracks: &over}); !errors.Is(err, ErrOverMaxTracks) {
		t.Fatalf("UpdateKey daily_tracks=61 = %v, mau ErrOverMaxTracks", err)
	}
	max := 60
	zero := 0
	if err := UpdateKey(db, created.ID, KeyPatch{DailyTracks: &max, DailyMB: intPtr(256), Slots: intPtr(3)}); err != nil {
		t.Fatalf("UpdateKey override: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.DailyTracks == nil || *k.DailyTracks != 60 {
		t.Fatalf("daily_tracks = %+v, mau 60", k.DailyTracks)
	}
	// 0 = hapus override (NULL = ikut global, §7.3).
	if err := UpdateKey(db, created.ID, KeyPatch{DailyMB: &zero}); err != nil {
		t.Fatalf("UpdateKey clear daily_mb: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.DailyMB != nil {
		t.Fatalf("daily_mb = %d, mau NULL setelah 0", *k.DailyMB)
	}

	revoked := Dicabut
	if err := UpdateKey(db, created.ID, KeyPatch{Status: &revoked}); err != nil {
		t.Fatalf("UpdateKey status dicabut: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt == nil {
		t.Fatal("revoked_at NULL setelah status dicabut")
	}
	aktif := Aktif
	if err := UpdateKey(db, created.ID, KeyPatch{Status: &aktif}); err != nil {
		t.Fatalf("UpdateKey status aktif: %v", err)
	}
	k, err = FindByID(db, created.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if k.RevokedAt != nil {
		t.Fatal("revoked_at tidak NULL setelah status aktif")
	}
	derived := Kedaluwarsa
	if err := UpdateKey(db, created.ID, KeyPatch{Status: &derived}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateKey status kedaluwarsa = %v, mau ErrInvalid", err)
	}
	if err := UpdateKey(db, 9999, KeyPatch{Note: &longNote}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateKey id asing = %v, mau ErrNotFound", err)
	}

	// Event tercatat: create/revoke/restore.
	events, err := RecentEvents(db, 50)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	kinds := make(map[string]bool, len(events))
	for _, e := range events {
		kinds[e.Kind] = true
	}
	for _, want := range []string{"create", "revoke", "restore", "update"} {
		if !kinds[want] {
			t.Errorf("event %q tidak tercatat (ada: %v)", want, kindList(events))
		}
	}
}

// kindList membantu pesan error.
func kindList(events []Event) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

func TestListKeys(t *testing.T) {
	db := newTestDB(t)

	for _, note := range []string{"Alpha Pod", "beta box", "Gamma Set"} {
		if _, err := CreateKey(db, CreateOpts{Note: note}); err != nil {
			t.Fatalf("CreateKey %q: %v", note, err)
		}
	}
	// Satu key dicabut untuk filter status.
	all, total, err := ListKeys(db, ListOpts{})
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("total=%d len=%d, mau 3/3", total, len(all))
	}
	if err := RevokeByID(db, all[0].ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}

	cases := []struct {
		name  string
		opts  ListOpts
		want  int
		total int
	}{
		{"semua", ListOpts{}, 3, 3},
		{"query huruf kecil", ListOpts{Query: "alpha"}, 1, 1},
		{"query huruf besar", ListOpts{Query: "BETA"}, 1, 1},
		{"query tanpa hasil", ListOpts{Query: "zzz"}, 0, 0},
		{"status aktif", ListOpts{Status: Aktif}, 2, 2},
		{"status dicabut", ListOpts{Status: Dicabut}, 1, 1},
		{"status kedaluwarsa", ListOpts{Status: Kedaluwarsa}, 0, 0},
		{"limit", ListOpts{Limit: 2}, 2, 3},
		{"offset", ListOpts{Limit: 2, Offset: 2}, 1, 3},
	}
	for _, tc := range cases {
		got, tot, err := ListKeys(db, tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) != tc.want || tot != tc.total {
			t.Errorf("%s: len=%d total=%d, mau %d/%d", tc.name, len(got), tot, tc.want, tc.total)
		}
	}

	byName, _, err := ListKeys(db, ListOpts{Sort: "nama"})
	if err != nil {
		t.Fatalf("ListKeys sort nama: %v", err)
	}
	if len(byName) != 3 || byName[0].Note != "Alpha Pod" || byName[1].Note != "beta box" || byName[2].Note != "Gamma Set" {
		t.Fatalf("urut nama salah: %q, %q, %q", byName[0].Note, byName[1].Note, byName[2].Note)
	}

	oldest, _, err := ListKeys(db, ListOpts{Sort: "terlama"})
	if err != nil {
		t.Fatalf("ListKeys sort terlama: %v", err)
	}
	if oldest[0].ID != all[2].ID {
		t.Fatalf("urut terlama mulai dari id %d, mau %d", oldest[0].ID, all[2].ID)
	}

	if _, _, err := ListKeys(db, ListOpts{Sort: "acak"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sort asing = %v, mau ErrInvalid", err)
	}
	if _, _, err := ListKeys(db, ListOpts{Status: "ngawur"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("status asing = %v, mau ErrInvalid", err)
	}
}

func TestEvents(t *testing.T) {
	db := newTestDB(t)

	created, err := CreateKey(db, CreateOpts{Note: "uji"})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := RevokeByID(db, created.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}

	events, err := RecentEvents(db, 10)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("jumlah event = %d, mau 2: %v", len(events), kindList(events))
	}
	if events[0].Kind != "revoke" || events[1].Kind != "create" {
		t.Fatalf("urutan event = %v, mau [revoke create]", kindList(events))
	}
	if events[1].KeyID == nil || *events[1].KeyID != created.ID {
		t.Fatalf("key_id event create = %+v", events[1].KeyID)
	}
	if events[1].Detail == nil || *events[1].Detail != "uji" {
		t.Fatalf("detail event create = %+v", events[1].Detail)
	}

	// Best-effort: db nil / kind kosong tidak panic.
	LogEvent(nil, "create", nil, nil, "")
	LogEvent(db, "", nil, nil, "")
}
