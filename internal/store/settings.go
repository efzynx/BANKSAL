package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/config"
)

// Kunci tabel settings.
const (
	SettingDurasiMaksimalKey = "durasi_maksimal_key"
	SettingKuotaPerIP        = "kuota_per_ip"
	SettingKuotaMaksPerKey   = "kuota_maks_per_key"
	SettingBudgetHarian      = "budget_harian"
	SettingStreamBersamaan   = "stream_bersamaan"
	SettingBuatKeyPerJam     = "buat_key_per_jam"
	SettingIPSalt            = "ip_salt"

	// Kebijakan akses per tier (0/1). Bisa diubah admin di Pengaturan.
	SettingStreamFree           = "stream_free"
	SettingStreamPro            = "stream_pro"
	SettingStreamPremium        = "stream_premium"
	SettingDownloadFree         = "download_free"
	SettingDownloadPro          = "download_pro"
	SettingDownloadPremium      = "download_premium"
	SettingAllowRegistration    = "allow_registration"
	SettingAllowNeverExpireKeys = "allow_never_expire_keys"

	// Template key & kuota Vault bawaan per tier (dipakai otomatis saat buat key & ubah tier).
	SettingTierFreeKeyDays      = "tier_free_key_days"
	SettingTierFreeDailyTracks  = "tier_free_daily_tracks"
	SettingTierFreeDailyMB      = "tier_free_daily_mb"
	SettingTierFreeSlots        = "tier_free_slots"
	SettingTierFreeUnlimited    = "tier_free_unlimited"
	SettingTierFreeVaultQuotaGB = "tier_free_vault_quota_gb"
	SettingTierFreeBYOEnabled   = "tier_free_byo_enabled"

	SettingTierProKeyDays      = "tier_pro_key_days"
	SettingTierProDailyTracks  = "tier_pro_daily_tracks"
	SettingTierProDailyMB      = "tier_pro_daily_mb"
	SettingTierProSlots        = "tier_pro_slots"
	SettingTierProUnlimited    = "tier_pro_unlimited"
	SettingTierProVaultQuotaGB = "tier_pro_vault_quota_gb"
	SettingTierProBYOEnabled   = "tier_pro_byo_enabled"

	SettingTierPremiumKeyDays      = "tier_premium_key_days"
	SettingTierPremiumDailyTracks  = "tier_premium_daily_tracks"
	SettingTierPremiumDailyMB      = "tier_premium_daily_mb"
	SettingTierPremiumSlots        = "tier_premium_slots"
	SettingTierPremiumUnlimited    = "tier_premium_unlimited"
	SettingTierPremiumVaultQuotaGB = "tier_premium_vault_quota_gb"
	SettingTierPremiumBYOEnabled   = "tier_premium_byo_enabled"
)

// TierTemplate adalah aturan key dan kuota Vault bawaan untuk satu tier.
// Nilai 0 pada DailyTracks/DailyMB/Slots berarti mengikuti batas global server.
type TierTemplate struct {
	KeyDays      int
	DailyTracks  int
	DailyMB      int
	Slots        int
	Unlimited    bool
	VaultQuotaGB int
	BYOEnabled   bool
}

// DefaultSettings dipakai sebagai cadangan bila baris settings belum di-seed
// (mis. pemanggil memakai DB yang belum lewat LoadSettings). Nilainya sama
// dengan default env §4.
var DefaultSettings = Settings{
	DurasiMaksimalKey:    30,
	KuotaPerIP:           120,
	KuotaMaksPerKey:      60,
	BudgetHarian:         20,
	StreamBersamaan:      3,
	BuatKeyPerJam:        5,
	StreamFree:           1,
	StreamPro:            1,
	StreamPremium:        1,
	DownloadFree:         0,
	DownloadPro:          1,
	DownloadPremium:      1,
	AllowRegistration:    1,
	AllowNeverExpireKeys: 1,

	TierFreeKeyDays:      7,
	TierFreeDailyTracks:  20,
	TierFreeDailyMB:      1024,
	TierFreeSlots:        1,
	TierFreeUnlimited:    0,
	TierFreeVaultQuotaGB: 1,
	TierFreeBYOEnabled:   0,

	TierProKeyDays:      30,
	TierProDailyTracks:  60,
	TierProDailyMB:      5120,
	TierProSlots:        2,
	TierProUnlimited:    0,
	TierProVaultQuotaGB: 10,
	TierProBYOEnabled:   1,

	TierPremiumKeyDays:      30,
	TierPremiumDailyTracks:  0,
	TierPremiumDailyMB:      0,
	TierPremiumSlots:        0,
	TierPremiumUnlimited:    0,
	TierPremiumVaultQuotaGB: 20,
	TierPremiumBYOEnabled:   1,
}

// Settings adalah angka runtime yang boleh diubah admin. Sumber kebenaran
// adalah tabel settings, bukan env; env hanya nilai seed saat boot.
type Settings struct {
	DurasiMaksimalKey    int // hari, 1..30 — default dan maksimum masa berlaku key
	KuotaPerIP           int // distinct track per IP per hari
	KuotaMaksPerKey      int // batas atas override daily_tracks per key
	BudgetHarian         int // GB byte global per hari
	StreamBersamaan      int // slot stream bersamaan per IP
	BuatKeyPerJam        int // pembuatan key portal per IP per jam
	StreamFree           int // izin stream katalog global untuk tier free (0/1)
	StreamPro            int // izin stream katalog global untuk tier pro (0/1)
	StreamPremium        int // izin stream katalog global untuk tier premium (0/1)
	DownloadFree         int // izin unduh/offline untuk tier free (0/1)
	DownloadPro          int // izin unduh/offline untuk tier pro (0/1)
	DownloadPremium      int // izin unduh/offline untuk tier premium (0/1)
	AllowRegistration    int // izin pendaftaran akun publik (0/1)
	AllowNeverExpireKeys int // izin member membuat addon key tanpa kedaluwarsa (0/1)

	TierFreeKeyDays      int
	TierFreeDailyTracks  int
	TierFreeDailyMB      int
	TierFreeSlots        int
	TierFreeUnlimited    int
	TierFreeVaultQuotaGB int
	TierFreeBYOEnabled   int

	TierProKeyDays      int
	TierProDailyTracks  int
	TierProDailyMB      int
	TierProSlots        int
	TierProUnlimited    int
	TierProVaultQuotaGB int
	TierProBYOEnabled   int

	TierPremiumKeyDays      int
	TierPremiumDailyTracks  int
	TierPremiumDailyMB      int
	TierPremiumSlots        int
	TierPremiumUnlimited    int
	TierPremiumVaultQuotaGB int
	TierPremiumBYOEnabled   int
}

// TemplateFor mengembalikan template key & kuota Vault untuk tier tertentu.
func (s Settings) TemplateFor(t Tier) TierTemplate {
	switch t {
	case TierPro:
		return TierTemplate{
			KeyDays:      s.TierProKeyDays,
			DailyTracks:  s.TierProDailyTracks,
			DailyMB:      s.TierProDailyMB,
			Slots:        s.TierProSlots,
			Unlimited:    s.TierProUnlimited != 0,
			VaultQuotaGB: s.TierProVaultQuotaGB,
			BYOEnabled:   s.TierProBYOEnabled != 0,
		}
	case TierPremium:
		return TierTemplate{
			KeyDays:      s.TierPremiumKeyDays,
			DailyTracks:  s.TierPremiumDailyTracks,
			DailyMB:      s.TierPremiumDailyMB,
			Slots:        s.TierPremiumSlots,
			Unlimited:    s.TierPremiumUnlimited != 0,
			VaultQuotaGB: s.TierPremiumVaultQuotaGB,
			BYOEnabled:   s.TierPremiumBYOEnabled != 0,
		}
	default:
		return TierTemplate{
			KeyDays:      s.TierFreeKeyDays,
			DailyTracks:  s.TierFreeDailyTracks,
			DailyMB:      s.TierFreeDailyMB,
			Slots:        s.TierFreeSlots,
			Unlimited:    s.TierFreeUnlimited != 0,
			VaultQuotaGB: s.TierFreeVaultQuotaGB,
			BYOEnabled:   s.TierFreeBYOEnabled != 0,
		}
	}
}

// StreamAllowed melaporkan apakah tier boleh streaming katalog global.
func (s Settings) StreamAllowed(t Tier) bool {
	switch t {
	case TierPro:
		return s.StreamPro != 0
	case TierPremium:
		return s.StreamPremium != 0
	default:
		return s.StreamFree != 0
	}
}

// DownloadAllowed melaporkan apakah tier boleh mengunduh/offline.
func (s Settings) DownloadAllowed(t Tier) bool {
	switch t {
	case TierPro:
		return s.DownloadPro != 0
	case TierPremium:
		return s.DownloadPremium != 0
	default:
		return s.DownloadFree != 0
	}
}

// bound adalah rentang sah tiap setelan (tiket Fase 1 / §6.1).
type bound struct{ min, max int }

var settingBounds = map[string]bound{
	SettingDurasiMaksimalKey:    {1, 30},
	SettingKuotaPerIP:           {1, 10000},
	SettingKuotaMaksPerKey:      {1, 1000},
	SettingBudgetHarian:         {1, 10000},
	SettingStreamBersamaan:      {1, 64},
	SettingBuatKeyPerJam:        {1, 120},
	SettingStreamFree:           {0, 1},
	SettingStreamPro:            {0, 1},
	SettingStreamPremium:        {0, 1},
	SettingDownloadFree:         {0, 1},
	SettingDownloadPro:          {0, 1},
	SettingDownloadPremium:      {0, 1},
	SettingAllowRegistration:    {0, 1},
	SettingAllowNeverExpireKeys: {0, 1},

	SettingTierFreeKeyDays:      {1, 30},
	SettingTierFreeDailyTracks:  {0, 1000},
	SettingTierFreeDailyMB:      {0, 1024000},
	SettingTierFreeSlots:        {0, 64},
	SettingTierFreeUnlimited:    {0, 1},
	SettingTierFreeVaultQuotaGB: {0, 10000},
	SettingTierFreeBYOEnabled:   {0, 1},

	SettingTierProKeyDays:      {1, 30},
	SettingTierProDailyTracks:  {0, 1000},
	SettingTierProDailyMB:      {0, 1024000},
	SettingTierProSlots:        {0, 64},
	SettingTierProUnlimited:    {0, 1},
	SettingTierProVaultQuotaGB: {0, 10000},
	SettingTierProBYOEnabled:   {0, 1},

	SettingTierPremiumKeyDays:      {1, 30},
	SettingTierPremiumDailyTracks:  {0, 1000},
	SettingTierPremiumDailyMB:      {0, 1024000},
	SettingTierPremiumSlots:        {0, 64},
	SettingTierPremiumUnlimited:    {0, 1},
	SettingTierPremiumVaultQuotaGB: {0, 10000},
	SettingTierPremiumBYOEnabled:   {0, 1},
}

// IsBooleanSetting melaporkan apakah setelan adalah flag 0/1.
func IsBooleanSetting(name string) bool {
	switch name {
	case SettingStreamFree, SettingStreamPro, SettingStreamPremium,
		SettingDownloadFree, SettingDownloadPro, SettingDownloadPremium,
		SettingAllowRegistration, SettingAllowNeverExpireKeys,
		SettingTierFreeUnlimited, SettingTierProUnlimited, SettingTierPremiumUnlimited,
		SettingTierFreeBYOEnabled, SettingTierProBYOEnabled, SettingTierPremiumBYOEnabled:
		return true
	}
	return false
}

// clampSetting memaksa nilai masuk rentang sah kunci tersebut. Dipakai saat
// membaca settings supaya batas produk berlaku walau tabel ditulis langsung.
func clampSetting(name string, n int) int {
	b, ok := settingBounds[name]
	if !ok {
		return n
	}
	return min(max(n, b.min), b.max)
}

// settingSeedFn memetakan nama setelan ke nilai env pada Config.
var settingSeedFn = map[string]func(*config.Config) int{
	SettingDurasiMaksimalKey:    func(c *config.Config) int { return c.KeyTTLDays },
	SettingKuotaPerIP:           func(c *config.Config) int { return c.DailyTracksPerIP },
	SettingKuotaMaksPerKey:      func(c *config.Config) int { return c.KeyMaxDailyTracks },
	SettingBudgetHarian:         func(c *config.Config) int { return c.DailyBudgetGB },
	SettingStreamBersamaan:      func(c *config.Config) int { return c.MediaConcurrency },
	SettingBuatKeyPerJam:        func(c *config.Config) int { return c.KeyCreatePerHour },
	SettingStreamFree:           func(*config.Config) int { return 1 },
	SettingStreamPro:            func(*config.Config) int { return 1 },
	SettingStreamPremium:        func(*config.Config) int { return 1 },
	SettingDownloadFree:         func(*config.Config) int { return 0 },
	SettingDownloadPro:          func(*config.Config) int { return 1 },
	SettingDownloadPremium:      func(*config.Config) int { return 1 },
	SettingAllowRegistration:    func(*config.Config) int { return 1 },
	SettingAllowNeverExpireKeys: func(*config.Config) int { return 1 },

	SettingTierFreeKeyDays:      func(*config.Config) int { return DefaultSettings.TierFreeKeyDays },
	SettingTierFreeDailyTracks:  func(*config.Config) int { return DefaultSettings.TierFreeDailyTracks },
	SettingTierFreeDailyMB:      func(*config.Config) int { return DefaultSettings.TierFreeDailyMB },
	SettingTierFreeSlots:        func(*config.Config) int { return DefaultSettings.TierFreeSlots },
	SettingTierFreeUnlimited:    func(*config.Config) int { return DefaultSettings.TierFreeUnlimited },
	SettingTierFreeVaultQuotaGB: func(*config.Config) int { return DefaultSettings.TierFreeVaultQuotaGB },
	SettingTierFreeBYOEnabled:   func(*config.Config) int { return DefaultSettings.TierFreeBYOEnabled },

	SettingTierProKeyDays:      func(*config.Config) int { return DefaultSettings.TierProKeyDays },
	SettingTierProDailyTracks:  func(*config.Config) int { return DefaultSettings.TierProDailyTracks },
	SettingTierProDailyMB:      func(*config.Config) int { return DefaultSettings.TierProDailyMB },
	SettingTierProSlots:        func(*config.Config) int { return DefaultSettings.TierProSlots },
	SettingTierProUnlimited:    func(*config.Config) int { return DefaultSettings.TierProUnlimited },
	SettingTierProVaultQuotaGB: func(*config.Config) int { return DefaultSettings.TierProVaultQuotaGB },
	SettingTierProBYOEnabled:   func(*config.Config) int { return DefaultSettings.TierProBYOEnabled },

	SettingTierPremiumKeyDays:      func(*config.Config) int { return DefaultSettings.TierPremiumKeyDays },
	SettingTierPremiumDailyTracks:  func(*config.Config) int { return DefaultSettings.TierPremiumDailyTracks },
	SettingTierPremiumDailyMB:      func(*config.Config) int { return DefaultSettings.TierPremiumDailyMB },
	SettingTierPremiumSlots:        func(*config.Config) int { return DefaultSettings.TierPremiumSlots },
	SettingTierPremiumUnlimited:    func(*config.Config) int { return DefaultSettings.TierPremiumUnlimited },
	SettingTierPremiumVaultQuotaGB: func(*config.Config) int { return DefaultSettings.TierPremiumVaultQuotaGB },
	SettingTierPremiumBYOEnabled:   func(*config.Config) int { return DefaultSettings.TierPremiumBYOEnabled },
}

// TTL cache settings: perubahan admin berlaku untuk request berikutnya, dengan
// toleransi satu detik.
const settingsTTL = time.Second

type cachedSettings struct {
	at time.Time
	s  Settings
	// seeded menandai cache yang berasal dari LoadSettings (baris settings sudah
	// di-seed). Cache dari loadSettings saja tidak boleh dipakai ulang sebelum
	// seed, atau panggilan pertama yang datang dari CreateKey membuat LoadSettings
	// berikutnya mengembalikan DefaultSettings dan barisnya tidak pernah dibuat.
	seeded bool
}

var (
	settingsMu    sync.Mutex
	settingsCache = make(map[*sql.DB]cachedSettings)
)

// Invalidate membuang cache settings. Panggil setelah admin menulis setelan
// (SetSettings sudah melakukannya sendiri).
func Invalidate() {
	settingsMu.Lock()
	settingsCache = make(map[*sql.DB]cachedSettings)
	settingsMu.Unlock()
}

// LoadSettings men-seed baris settings dari config (INSERT OR IGNORE, sehingga
// nilai yang sudah ada tidak pernah ditimpa env), lalu membaca keenam nilai.
// Hasilnya di-cache 1 detik per *sql.DB — termasuk seed-nya, supaya jalur
// request tidak menulis (dan tidak mengunci WAL) tiap panggilan.
func LoadSettings(db *sql.DB, cfg *config.Config) (Settings, error) {
	if db == nil {
		return Settings{}, errors.New("store: LoadSettings: db nil")
	}
	if cfg == nil {
		return Settings{}, errors.New("store: LoadSettings: config nil")
	}
	if s, ok := cachedSettingsFor(db); ok {
		return s, nil
	}
	if err := seedSettings(db, cfg); err != nil {
		return Settings{}, err
	}
	s, err := loadSettings(db)
	if err != nil {
		return Settings{}, err
	}
	settingsMu.Lock()
	settingsCache[db] = cachedSettings{at: time.Now(), s: s, seeded: true}
	settingsMu.Unlock()
	return s, nil
}

// cachedSettingsFor mengembalikan cache yang belum kedaluwarsa untuk db. Cache
// yang belum lewat seed diabaikan (lihat cachedSettings.seeded).
func cachedSettingsFor(db *sql.DB) (Settings, bool) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if c, ok := settingsCache[db]; ok && c.seeded && time.Since(c.at) < settingsTTL {
		return c.s, true
	}
	return Settings{}, false
}

// seedSettings menulis nilai env hanya untuk kunci yang belum ada.
func seedSettings(db *sql.DB, cfg *config.Config) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: seed settings: %w", err)
	}
	defer tx.Rollback()

	for name, pick := range settingSeedFn {
		b := settingBounds[name]
		// Env di luar rentang di-clamp, bukan disimpan apa adanya: settings
		// harus selalu berisi nilai yang sah.
		v := min(max(pick(cfg), b.min), b.max)
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO settings (k, v) VALUES (?, ?)`,
			name, strconv.Itoa(v),
		); err != nil {
			return fmt.Errorf("store: seed settings %s: %w", name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit seed settings: %w", err)
	}
	return nil
}

// loadSettings membaca settings dengan cache 1 detik. Baris yang hilang jatuh
// ke DefaultSettings; nilai di luar rentang di-clamp supaya batas produk tetap
// berlaku walau tabel ditulis langsung; nilai bukan bilangan bulat = error.
func loadSettings(db *sql.DB) (Settings, error) {
	if db == nil {
		return Settings{}, errors.New("store: loadSettings: db nil")
	}
	if s, ok := cachedSettingsFor(db); ok {
		return s, nil
	}

	rows, err := db.Query(`SELECT k, v FROM settings`)
	if err != nil {
		return Settings{}, fmt.Errorf("store: baca settings: %w", err)
	}
	defer rows.Close()

	s := DefaultSettings
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Settings{}, fmt.Errorf("store: scan settings: %w", err)
		}
		// ip_salt dan kunci non-numerik lain (mis. yang ditambahkan di masa
		// depan) dilewati sebelum parsing: tabel settings juga menyimpan nilai
		// bukan angka, dan satu baris seperti itu tidak boleh membuat seluruh
		// pembacaan gagal.
		if _, numeric := settingBounds[k]; !numeric {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Settings{}, fmt.Errorf("store: settings %s bukan bilangan bulat: %q", k, v)
		}
		n = clampSetting(k, n)
		switch k {
		case SettingDurasiMaksimalKey:
			s.DurasiMaksimalKey = n
		case SettingKuotaPerIP:
			s.KuotaPerIP = n
		case SettingKuotaMaksPerKey:
			s.KuotaMaksPerKey = n
		case SettingBudgetHarian:
			s.BudgetHarian = n
		case SettingStreamBersamaan:
			s.StreamBersamaan = n
		case SettingBuatKeyPerJam:
			s.BuatKeyPerJam = n
		case SettingStreamFree:
			s.StreamFree = n
		case SettingStreamPro:
			s.StreamPro = n
		case SettingStreamPremium:
			s.StreamPremium = n
		case SettingDownloadFree:
			s.DownloadFree = n
		case SettingDownloadPro:
			s.DownloadPro = n
		case SettingDownloadPremium:
			s.DownloadPremium = n
		case SettingAllowRegistration:
			s.AllowRegistration = n
		case SettingAllowNeverExpireKeys:
			s.AllowNeverExpireKeys = n
		case SettingTierFreeKeyDays:
			s.TierFreeKeyDays = n
		case SettingTierFreeDailyTracks:
			s.TierFreeDailyTracks = n
		case SettingTierFreeDailyMB:
			s.TierFreeDailyMB = n
		case SettingTierFreeSlots:
			s.TierFreeSlots = n
		case SettingTierFreeUnlimited:
			s.TierFreeUnlimited = n
		case SettingTierFreeVaultQuotaGB:
			s.TierFreeVaultQuotaGB = n
		case SettingTierFreeBYOEnabled:
			s.TierFreeBYOEnabled = n
		case SettingTierProKeyDays:
			s.TierProKeyDays = n
		case SettingTierProDailyTracks:
			s.TierProDailyTracks = n
		case SettingTierProDailyMB:
			s.TierProDailyMB = n
		case SettingTierProSlots:
			s.TierProSlots = n
		case SettingTierProUnlimited:
			s.TierProUnlimited = n
		case SettingTierProVaultQuotaGB:
			s.TierProVaultQuotaGB = n
		case SettingTierProBYOEnabled:
			s.TierProBYOEnabled = n
		case SettingTierPremiumKeyDays:
			s.TierPremiumKeyDays = n
		case SettingTierPremiumDailyTracks:
			s.TierPremiumDailyTracks = n
		case SettingTierPremiumDailyMB:
			s.TierPremiumDailyMB = n
		case SettingTierPremiumSlots:
			s.TierPremiumSlots = n
		case SettingTierPremiumUnlimited:
			s.TierPremiumUnlimited = n
		case SettingTierPremiumVaultQuotaGB:
			s.TierPremiumVaultQuotaGB = n
		case SettingTierPremiumBYOEnabled:
			s.TierPremiumBYOEnabled = n
		}
	}
	if err := rows.Err(); err != nil {
		return Settings{}, fmt.Errorf("store: iterasi settings: %w", err)
	}

	settingsMu.Lock()
	settingsCache[db] = cachedSettings{at: time.Now(), s: s, seeded: false}
	settingsMu.Unlock()
	return s, nil
}

// SetSettings memvalidasi semua nilai lebih dulu, lalu menulis semuanya dalam
// satu transaksi. Satu nilai tidak sah → error dan tidak ada yang berubah.
func SetSettings(db *sql.DB, values map[string]string) error {
	if db == nil {
		return errors.New("store: SetSettings: db nil")
	}
	if len(values) == 0 {
		return nil
	}

	parsed := make(map[string]int, len(values))
	for k, raw := range values {
		b, known := settingBounds[k]
		if !known {
			return fmt.Errorf("store: setelan tidak dikenal: %q", k)
		}
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("store: setelan %s bukan bilangan bulat: %q", k, raw)
		}
		if n < b.min || n > b.max {
			return fmt.Errorf("store: setelan %s di luar rentang %d..%d: %d", k, b.min, b.max, n)
		}
		parsed[k] = n
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: SetSettings: %w", err)
	}
	defer tx.Rollback()

	prev := make(map[string]int, len(parsed))
	rows, err := tx.Query(`SELECT k, v FROM settings`)
	if err != nil {
		return fmt.Errorf("store: baca setelan lama: %w", err)
	}
	for rows.Next() {
		var k, v string
		if serr := rows.Scan(&k, &v); serr == nil {
			if n, aerr := strconv.Atoi(strings.TrimSpace(v)); aerr == nil {
				prev[k] = n
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("store: iterasi setelan lama: %w", err)
	}
	rows.Close()
	for k, n := range parsed {
		if _, err := tx.Exec(
			`INSERT INTO settings (k, v) VALUES (?, ?)
			 ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
			k, strconv.Itoa(n),
		); err != nil {
			return fmt.Errorf("store: tulis setelan %s: %w", k, err)
		}
	}
	if err := syncLegacySettingsToTiersTx(tx, prev, parsed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit setelan: %w", err)
	}
	Invalidate()
	InvalidateTiers()
	return nil
}

// IPSalt mengembalikan salt per instalasi dari settings (kunci `ip_salt`),
// membuat 16 byte acak dalam hex bila belum ada.
func IPSalt(db *sql.DB) (string, error) {
	if db == nil {
		return "", errors.New("store: IPSalt: db nil")
	}
	var salt string
	err := db.QueryRow(`SELECT v FROM settings WHERE k = ?`, SettingIPSalt).Scan(&salt)
	switch {
	case err == nil && strings.TrimSpace(salt) != "":
		return strings.TrimSpace(salt), nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("store: baca ip_salt: %w", err)
	}

	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("store: baca salt acak: %w", err)
	}
	candidate := hex.EncodeToString(raw)
	// INSERT OR IGNORE: bila proses lain menang balapan, nilai dialah yang sah.
	if _, err := db.Exec(
		`INSERT OR IGNORE INTO settings (k, v) VALUES (?, ?)`,
		SettingIPSalt, candidate,
	); err != nil {
		return "", fmt.Errorf("store: tulis ip_salt: %w", err)
	}
	if err := db.QueryRow(`SELECT v FROM settings WHERE k = ?`, SettingIPSalt).Scan(&salt); err != nil {
		return "", fmt.Errorf("store: baca ulang ip_salt: %w", err)
	}
	return strings.TrimSpace(salt), nil
}

// HashIP mengembalikan 32 karakter hex pertama dari sha256(salt+"|"+ip).
// IP mentah tidak pernah disimpan.
func HashIP(salt, ip string) string {
	sum := sha256.Sum256([]byte(salt + "|" + ip))
	return hex.EncodeToString(sum[:])[:32]
}
