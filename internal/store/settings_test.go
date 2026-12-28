package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"testing"
	"time"
)

func TestLoadSettingsSeedsFromConfig(t *testing.T) {
	db := newTestDB(t)
	cfg := testCfg()
	cfg.DailyTracksPerIP = 111
	cfg.DailyBudgetGB = 9
	cfg.MediaConcurrency = 4
	cfg.KeyTTLDays = 30
	cfg.KeyMaxDailyTracks = 44
	cfg.KeyCreatePerHour = 7

	s, err := LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	want := Settings{
		DurasiMaksimalKey:       30,
		KuotaPerIP:              111,
		KuotaMaksPerKey:         44,
		BudgetHarian:            9,
		StreamBersamaan:         4,
		BuatKeyPerJam:           7,
		StreamFree:              1,
		StreamPro:               1,
		StreamPremium:           1,
		DownloadFree:            0,
		DownloadPro:             1,
		DownloadPremium:         1,
		AllowRegistration:       1,
		AllowNeverExpireKeys:    1,
		TierFreeKeyDays:         DefaultSettings.TierFreeKeyDays,
		TierFreeDailyTracks:     DefaultSettings.TierFreeDailyTracks,
		TierFreeDailyMB:         DefaultSettings.TierFreeDailyMB,
		TierFreeSlots:           DefaultSettings.TierFreeSlots,
		TierFreeUnlimited:       DefaultSettings.TierFreeUnlimited,
		TierFreeVaultQuotaGB:    DefaultSettings.TierFreeVaultQuotaGB,
		TierFreeBYOEnabled:      DefaultSettings.TierFreeBYOEnabled,
		TierProKeyDays:          DefaultSettings.TierProKeyDays,
		TierProDailyTracks:      DefaultSettings.TierProDailyTracks,
		TierProDailyMB:          DefaultSettings.TierProDailyMB,
		TierProSlots:            DefaultSettings.TierProSlots,
		TierProUnlimited:        DefaultSettings.TierProUnlimited,
		TierProVaultQuotaGB:     DefaultSettings.TierProVaultQuotaGB,
		TierProBYOEnabled:       DefaultSettings.TierProBYOEnabled,
		TierPremiumKeyDays:      DefaultSettings.TierPremiumKeyDays,
		TierPremiumDailyTracks:  DefaultSettings.TierPremiumDailyTracks,
		TierPremiumDailyMB:      DefaultSettings.TierPremiumDailyMB,
		TierPremiumSlots:        DefaultSettings.TierPremiumSlots,
		TierPremiumUnlimited:    DefaultSettings.TierPremiumUnlimited,
		TierPremiumVaultQuotaGB: DefaultSettings.TierPremiumVaultQuotaGB,
		TierPremiumBYOEnabled:   DefaultSettings.TierPremiumBYOEnabled,
	}
	if s != want {
		t.Fatalf("Settings = %+v, mau %+v", s, want)
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
		t.Fatalf("hitung settings: %v", err)
	}
	if n != 35 {
		t.Fatalf("baris settings = %d, mau 35", n)
	}

	if _, err := LoadSettings(nil, cfg); err == nil {
		t.Fatal("LoadSettings dengan db nil tidak error")
	}
	if _, err := LoadSettings(db, nil); err == nil {
		t.Fatal("LoadSettings dengan config nil tidak error")
	}
}

func TestSettingsSeedOnce(t *testing.T) {
	db := newTestDB(t)

	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if err := SetSettings(db, map[string]string{SettingKuotaPerIP: "200"}); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}

	// Boot ulang dengan env berbeda: nilai admin harus bertahan (INSERT OR IGNORE).
	cfg2 := testCfg()
	cfg2.DailyTracksPerIP = 999
	Invalidate()
	s, err := LoadSettings(db, cfg2)
	if err != nil {
		t.Fatalf("LoadSettings ulang: %v", err)
	}
	if s.KuotaPerIP != 200 {
		t.Fatalf("kuota_per_ip = %d setelah reload, mau 200 (env tidak boleh menimpa)", s.KuotaPerIP)
	}
	// Setelan lain yang belum diubah tetap nilai seed.
	if s.KuotaMaksPerKey != 60 || s.DurasiMaksimalKey != 30 {
		t.Fatalf("setelan seed berubah tak semestinya: %+v", s)
	}

	var raw string
	if err := db.QueryRow(`SELECT v FROM settings WHERE k = ?`, SettingKuotaPerIP).Scan(&raw); err != nil {
		t.Fatalf("baca settings: %v", err)
	}
	if raw != "200" {
		t.Fatalf("nilai tersimpan %q, mau \"200\"", raw)
	}
}

func TestSetSettingsValidation(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	bad := []struct {
		name   string
		values map[string]string
	}{
		{"bukan angka", map[string]string{SettingKuotaPerIP: "banyak"}},
		{"kosong", map[string]string{SettingKuotaPerIP: ""}},
		{"pecahan", map[string]string{SettingKuotaPerIP: "1.5"}},
		{"durasi 0", map[string]string{SettingDurasiMaksimalKey: "0"}},
		{"durasi 31", map[string]string{SettingDurasiMaksimalKey: "31"}},
		{"durasi negatif", map[string]string{SettingDurasiMaksimalKey: "-1"}},
		{"kuota_per_ip 0", map[string]string{SettingKuotaPerIP: "0"}},
		{"kuota_per_ip 10001", map[string]string{SettingKuotaPerIP: "10001"}},
		{"kuota_maks 0", map[string]string{SettingKuotaMaksPerKey: "0"}},
		{"kuota_maks 1001", map[string]string{SettingKuotaMaksPerKey: "1001"}},
		{"budget 0", map[string]string{SettingBudgetHarian: "0"}},
		{"budget 10001", map[string]string{SettingBudgetHarian: "10001"}},
		{"stream 0", map[string]string{SettingStreamBersamaan: "0"}},
		{"stream 65", map[string]string{SettingStreamBersamaan: "65"}},
		{"buat_key 0", map[string]string{SettingBuatKeyPerJam: "0"}},
		{"buat_key 121", map[string]string{SettingBuatKeyPerJam: "121"}},
		{"kunci asing", map[string]string{"apa_ini": "5"}},
		// Satu sah + satu tidak sah: tidak ada yang boleh ditulis.
		{"campuran", map[string]string{SettingKuotaPerIP: "200", SettingStreamBersamaan: "999"}},
	}
	for _, tc := range bad {
		if err := SetSettings(db, tc.values); err == nil {
			t.Errorf("%s: SetSettings tidak error", tc.name)
		}
	}

	Invalidate()
	s, err := LoadSettings(db, testCfg())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.KuotaPerIP != 120 || s.StreamBersamaan != 3 || s.DurasiMaksimalKey != 30 ||
		s.KuotaMaksPerKey != 60 || s.BudgetHarian != 20 || s.BuatKeyPerJam != 5 {
		t.Fatalf("settings berubah setelah input tidak sah: %+v", s)
	}

	// Semua nilai sah di batas ekstrem.
	good := map[string]string{
		SettingDurasiMaksimalKey: "1",
		SettingKuotaPerIP:        "10000",
		SettingKuotaMaksPerKey:   "1000",
		SettingBudgetHarian:      "10000",
		SettingStreamBersamaan:   "64",
		SettingBuatKeyPerJam:     "120",
	}
	if err := SetSettings(db, good); err != nil {
		t.Fatalf("SetSettings batas sah: %v", err)
	}
	s, err = LoadSettings(db, testCfg())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.DurasiMaksimalKey != 1 || s.KuotaPerIP != 10000 || s.KuotaMaksPerKey != 1000 ||
		s.BudgetHarian != 10000 || s.StreamBersamaan != 64 || s.BuatKeyPerJam != 120 {
		t.Fatalf("nilai batas tidak tersimpan: %+v", s)
	}

	if err := SetSettings(db, nil); err != nil {
		t.Fatalf("SetSettings peta kosong: %v", err)
	}
}

func TestLoadSettingsClampsOutOfRange(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	// Tulis langsung ke tabel (melewati SetSettings): nilai di luar rentang
	// harus di-clamp supaya "30 hari maksimum" tetap dipaksa server.
	for k, v := range map[string]string{
		SettingDurasiMaksimalKey: "45",
		SettingStreamBersamaan:   "999",
		SettingKuotaPerIP:        "0",
	} {
		if _, err := db.Exec(`UPDATE settings SET v = ? WHERE k = ?`, v, k); err != nil {
			t.Fatalf("update %s: %v", k, err)
		}
	}
	Invalidate()

	s, err := LoadSettings(db, testCfg())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.DurasiMaksimalKey != 30 {
		t.Fatalf("durasi_maksimal_key = %d, mau clamp 30", s.DurasiMaksimalKey)
	}
	if s.StreamBersamaan != 64 {
		t.Fatalf("stream_bersamaan = %d, mau clamp 64", s.StreamBersamaan)
	}
	if s.KuotaPerIP != 1 {
		t.Fatalf("kuota_per_ip = %d, mau clamp 1", s.KuotaPerIP)
	}

	// Konsekuensinya key 31 hari tetap ditolak.
	if _, err := CreateKey(db, CreateOpts{Days: 31}); !errors.Is(err, ErrOverMaxDays) {
		t.Fatalf("CreateKey Days=31 setelah clamp = %v, mau ErrOverMaxDays", err)
	}
}

func TestSettingsCache(t *testing.T) {
	db := newTestDB(t)
	if _, err := LoadSettings(db, testCfg()); err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	start := time.Now()

	if _, err := db.Exec(`UPDATE settings SET v = '444' WHERE k = ?`, SettingKuotaPerIP); err != nil {
		t.Fatalf("update langsung: %v", err)
	}

	// Dalam 1 detik, cache mengembalikan nilai lama.
	if time.Since(start) < 500*time.Millisecond {
		s, err := LoadSettings(db, testCfg())
		if err != nil {
			t.Fatalf("LoadSettings: %v", err)
		}
		if s.KuotaPerIP != 120 {
			t.Fatalf("nilai cache = %d, mau 120 (cache 1 detik)", s.KuotaPerIP)
		}
	}

	Invalidate()
	s, err := LoadSettings(db, testCfg())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.KuotaPerIP != 444 {
		t.Fatalf("nilai setelah Invalidate = %d, mau 444", s.KuotaPerIP)
	}

	// SetSettings menginvalidasi cache sendiri.
	if err := SetSettings(db, map[string]string{SettingBudgetHarian: "7"}); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	s, err = LoadSettings(db, testCfg())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.BudgetHarian != 7 {
		t.Fatalf("budget setelah SetSettings = %d, mau 7", s.BudgetHarian)
	}
}

func TestIPSaltAndHashIP(t *testing.T) {
	db := newTestDB(t)

	salt, err := IPSalt(db)
	if err != nil {
		t.Fatalf("IPSalt: %v", err)
	}
	hexRe := regexp.MustCompile(`^[0-9a-f]{32}$`)
	if !hexRe.MatchString(salt) {
		t.Fatalf("salt %q bukan 32 hex", salt)
	}
	if _, err := hex.DecodeString(salt); err != nil {
		t.Fatalf("salt bukan hex: %v", err)
	}

	again, err := IPSalt(db)
	if err != nil {
		t.Fatalf("IPSalt kedua: %v", err)
	}
	if again != salt {
		t.Fatalf("salt berubah: %q → %q", salt, again)
	}

	var stored string
	if err := db.QueryRow(`SELECT v FROM settings WHERE k = ?`, SettingIPSalt).Scan(&stored); err != nil {
		t.Fatalf("baca ip_salt: %v", err)
	}
	if stored != salt {
		t.Fatalf("salt tersimpan %q != %q", stored, salt)
	}

	got := HashIP(salt, "203.0.113.9")
	sum := sha256.Sum256([]byte(salt + "|203.0.113.9"))
	if want := hex.EncodeToString(sum[:])[:32]; got != want {
		t.Fatalf("HashIP = %q, mau %q", got, want)
	}
	if len(got) != 32 {
		t.Fatalf("panjang HashIP = %d, mau 32", len(got))
	}
	if HashIP(salt, "203.0.113.9") != got {
		t.Fatal("HashIP tidak deterministik")
	}
	if HashIP(salt, "203.0.113.10") == got {
		t.Fatal("IP berbeda menghasilkan hash sama")
	}
	if HashIP(salt+"x", "203.0.113.9") == got {
		t.Fatal("salt berbeda menghasilkan hash sama")
	}

	if _, err := IPSalt(nil); err == nil {
		t.Fatal("IPSalt dengan db nil tidak error")
	}
}

// TestLoadSettingsIgnoresNonNumericRows memastikan baris seperti ip_salt tidak
// membuat pembacaan settings gagal (tabel settings menyimpan nilai bukan angka).
func TestLoadSettingsIgnoresNonNumericRows(t *testing.T) {
	db := newTestDB(t)
	cfg := testCfg()
	if _, err := LoadSettings(db, cfg); err != nil {
		t.Fatalf("LoadSettings awal: %v", err)
	}
	if _, err := IPSalt(db); err != nil {
		t.Fatalf("IPSalt: %v", err)
	}
	Invalidate()

	got, err := LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("LoadSettings setelah ip_salt: %v", err)
	}
	if got.KuotaPerIP != cfg.DailyTracksPerIP || got.StreamBersamaan != cfg.MediaConcurrency {
		t.Fatalf("settings = %+v, mau seed dari config", got)
	}
}

// TestCreateKeyBeforeLoadSettingsStillSeeds memastikan LoadSettings tetap menulis
// baris seed walau CreateKey sudah lebih dulu memuat settings ke cache.
func TestCreateKeyBeforeLoadSettingsStillSeeds(t *testing.T) {
	db := newTestDB(t)
	cfg := testCfg()
	cfg.DailyTracksPerIP = 7
	cfg.MediaConcurrency = 2

	if _, err := CreateKey(db, CreateOpts{Note: "awal"}); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	got, err := LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if got.KuotaPerIP != 7 {
		t.Fatalf("kuota_per_ip = %d, mau 7 (baris seed tidak tertulis)", got.KuotaPerIP)
	}
	if got.StreamBersamaan != 2 {
		t.Fatalf("stream_bersamaan = %d, mau 2", got.StreamBersamaan)
	}
}
