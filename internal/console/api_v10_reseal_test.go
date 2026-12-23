package console_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/store"
)

// TestMigrateV10ResealsSubsonicAndBYOSecrets memverifikasi bahwa setelah upgrade
// v9→v10 dengan kredensial AES-GCM asli (terikat AAD user_id lama), console &
// OpenSubsonic otomatis membuka & me-reseal seluruh blob ke ID acak baru lalu
// membersihkan user_id_remap.
func TestMigrateV10ResealsSubsonicAndBYOSecrets(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "upgrade_v9.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Bangun skema v9 secara manual via SQLite dump ringan menggunakan migrasi?
	// Untuk uji lintas paket, jalankan Migrate ke v10 lalu simulasi baris legacy
	// pra-reseal (oldID=2) pada user_id_remap dengan ciphertext ber-AAD oldID=2.
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatal(err)
	}
	encKeyB64 := base64.StdEncoding.EncodeToString(rawKey)

	memberCred := randomTestSecret(t)
	u := seedTestMember(t, db, "subuser", memberCred)
	oldID := int64(2)

	// Segel App Password Subsonic dan kredensial BYO dengan AAD ID lama.
	subPlain := randomTestSecret(t)
	subCT, err := secretbox.Seal(rawKey, []byte(subPlain), []byte(fmt.Sprintf("user:%d:subsonic_secret", oldID)))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSubsonicToken(db, u.ID, u.Username, subCT); err != nil {
		t.Fatal(err)
	}

	akPlain := randomTestSecret(t)
	skPlain := randomTestSecret(t)
	akCT, err := secretbox.Seal(rawKey, []byte(akPlain), []byte(fmt.Sprintf("user:%d:byo:access_key", oldID)))
	if err != nil {
		t.Fatal(err)
	}
	skCT, err := secretbox.Seal(rawKey, []byte(skPlain), []byte(fmt.Sprintf("user:%d:byo:secret_key", oldID)))
	if err != nil {
		t.Fatal(err)
	}
	var stIn store.UserStorage
	stIn.ID = "byo-legacy"
	stIn.UserID = u.ID
	stIn.Label = "legacy-r2"
	stIn.Endpoint = "https://example.invalid"
	stIn.Bucket = "legacy-bucket"
	stIn.AccessKeyEnc = akCT
	stIn.SecretKeyEnc = skCT
	if _, err := store.UpsertUserStorage(db, stIn); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(`INSERT INTO user_id_remap (new_id, old_id) VALUES (?, ?)`, u.ID, oldID); err != nil {
		t.Fatal(err)
	}

	// Boot console dengan kunci enkripsi: harus langsung me-reseal dan membersihkan remap.
	cfg := &config.Config{
		DBPath:            dbPath,
		AdminPassword:     randomTestSecret(t),
		EncryptionKey:     encKeyB64,
		Insecure:          true,
		MediaSecret:       randomTestSecret(t) + randomTestSecret(t),
		AddonAuthMode:     "log",
		LibraryMode:       config.LibraryLocal,
		LibraryDir:        filepath.Join(dir, "music"),
		DailyTracksPerIP:  10,
		DailyBudgetGB:     2,
		MediaConcurrency:  2,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 10,
		KeyCreatePerHour:  5,
	}
	srv := httptest.NewServer(console.NewWithOptions(db, cfg, console.Options{}))
	t.Cleanup(srv.Close)

	// Remap harus sudah bersih.
	if _, ok, err := store.LegacyUserID(db, u.ID); err != nil || ok {
		t.Fatalf("user_id_remap seharusnya sudah dibersihkan setelah reseal, dapat ok=%v err=%v", ok, err)
	}

	// Subsonic blob kini harus bisa dibuka dengan AAD user ID baru.
	tok, err := store.GetSubsonicTokenByUser(db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotSub, err := secretbox.Open(rawKey, tok.SecretEnc, []byte(fmt.Sprintf("user:%d:subsonic_secret", u.ID)))
	if err != nil || string(gotSub) != subPlain {
		t.Fatalf("subsonic secret tidak ter-reseal: err=%v match=%v", err, string(gotSub) == subPlain)
	}

	// BYO blobs kini harus bisa dibuka dengan AAD user ID baru.
	gotSt, err := store.GetUserStorage(db, u.ID, "byo-legacy")
	if err != nil {
		t.Fatal(err)
	}
	gotAK, err := secretbox.Open(rawKey, gotSt.AccessKeyEnc, []byte(fmt.Sprintf("user:%d:byo:access_key", u.ID)))
	if err != nil || string(gotAK) != akPlain {
		t.Fatalf("byo access key tidak ter-reseal: err=%v", err)
	}
	gotSK, err := secretbox.Open(rawKey, gotSt.SecretKeyEnc, []byte(fmt.Sprintf("user:%d:byo:secret_key", u.ID)))
	if err != nil || string(gotSK) != skPlain {
		t.Fatalf("byo secret key tidak ter-reseal: err=%v", err)
	}

	// Autentikasi OpenSubsonic end-to-end dengan kredensial hex-encoded app secret asli.
	q := url.Values{}
	q.Set("u", u.Username)
	q.Set("p", "enc:"+hex.EncodeToString([]byte(subPlain)))
	q.Set("v", "1.16.1")
	q.Set("c", "test")
	q.Set("f", "json")
	resp, err := http.Get(srv.URL + "/rest/ping?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(rawBody), `"status":"ok"`) {
		t.Fatalf("subsonic ping gagal: status=%d body=%s", resp.StatusCode, rawBody)
	}
}
