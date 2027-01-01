package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	// ErrTierNotFound: baris tiers tidak ditemukan.
	ErrTierNotFound = errors.New("store: tier tidak ditemukan")
	// ErrTierExists: slug tier sudah ada.
	ErrTierExists = errors.New("store: slug tier sudah dipakai")
	// ErrTierInUse: tier masih dipakai oleh satu atau lebih akun.
	ErrTierInUse = errors.New("store: tier masih dipakai akun")
	// ErrDefaultTier: tier default tidak boleh dihapus.
	ErrDefaultTier = errors.New("store: tier default tidak bisa dihapus")
)

var tierSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidTierColors adalah daftar preset warna badge tier yang didukung Web, Desktop, dan Android.
var ValidTierColors = []string{"neutral", "blue", "gold", "emerald", "violet", "rose"}

// IsValidTierColor melaporkan apakah color termasuk preset badge yang dikenal.
func IsValidTierColor(color string) bool {
	c := strings.ToLower(strings.TrimSpace(color))
	for _, v := range ValidTierColors {
		if c == v {
			return true
		}
	}
	return false
}

// NormalizeTierSlug merapikan slug menjadi huruf kecil ter-trim.
func NormalizeTierSlug(slug string) string {
	return strings.ToLower(strings.TrimSpace(slug))
}

// IsValidTierSlug melaporkan apakah slug valid (`^[a-z0-9][a-z0-9_-]{0,31}$`).
func IsValidTierSlug(slug string) bool {
	return tierSlugRe.MatchString(NormalizeTierSlug(slug))
}

// TierDef merepresentasikan satu definisi tier dinamis pada tabel `tiers` (skema v12/v13).
type TierDef struct {
	Slug                 string `json:"slug"`
	Name                 string `json:"name"`
	BadgeColor           string `json:"badge_color"`
	SortOrder            int    `json:"sort_order"`
	IsDefault            bool   `json:"is_default"`
	CanStream            bool   `json:"can_stream"`
	CanDownload          bool   `json:"can_download"`
	ExemptStreamQuota    bool   `json:"exempt_stream_quota"`
	BYOEnabled           bool   `json:"byo_enabled"`
	VaultQuotaGB         int    `json:"vault_quota_gb"`
	VaultUnlimited       bool   `json:"vault_unlimited"`
	KeyDays              int    `json:"key_days"`
	DailyTracks          int    `json:"daily_tracks"`
	DailyTracksUnlimited bool   `json:"daily_tracks_unlimited"`
	DailyMB              int    `json:"daily_mb"`
	DailyMBUnlimited     bool   `json:"daily_mb_unlimited"`
	Slots                int    `json:"slots"`
	SlotsUnlimited       bool   `json:"slots_unlimited"`
	KeyUnlimited         bool   `json:"key_unlimited"`
	PriceMonthlyIDR      int64  `json:"price_monthly_idr"`
	PriceYearlyIDR       int64  `json:"price_yearly_idr"`
	IsPurchasable        bool   `json:"is_purchasable"`
	Description          string `json:"description"`
	UserCount            int    `json:"user_count"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
}

// Template mengekspor batas pembuatan key & Vault dalam bentuk TierTemplate.
func (d TierDef) Template() TierTemplate {
	tracks := d.DailyTracks
	if d.DailyTracksUnlimited {
		tracks = 0
	}
	mb := d.DailyMB
	if d.DailyMBUnlimited {
		mb = 0
	}
	slots := d.Slots
	if d.SlotsUnlimited {
		slots = 0
	}
	return TierTemplate{
		KeyDays:      d.KeyDays,
		DailyTracks:  tracks,
		DailyMB:      mb,
		Slots:        slots,
		Unlimited:    d.KeyUnlimited,
		VaultQuotaGB: d.VaultQuotaGB,
		BYOEnabled:   d.BYOEnabled,
	}
}

// TierKeySync mengonversi batas key aktif milik member untuk satu tier.
// Opsi *_unlimited menghasilkan KeyLimitUnlimited (-1) agar hanya dimensi
// tersebut yang dilepas dari batas global tanpa mengaktifkan unlimited penuh.
func (d TierDef) TierKeySync(st Settings, nowUnix int64) *UserKeySyncLimits {
	sync := &UserKeySyncLimits{NowUnix: nowUnix}
	if d.DailyTracksUnlimited {
		v := KeyLimitUnlimited
		sync.DailyTracks = &v
	} else if d.DailyTracks > 0 {
		v := min(d.DailyTracks, st.KuotaMaksPerKey)
		sync.DailyTracks = &v
	}
	if d.DailyMBUnlimited {
		v := KeyLimitUnlimited
		sync.DailyMB = &v
	} else if d.DailyMB > 0 {
		if v := min(d.DailyMB, st.BudgetHarian*1024); v > 0 {
			sync.DailyMB = &v
		}
	}
	if d.SlotsUnlimited {
		v := KeyLimitUnlimited
		sync.Slots = &v
	} else if d.Slots > 0 {
		v := d.Slots
		sync.Slots = &v
	}
	return sync
}

// TierInput dipakai untuk membuat atau memperbarui satu tier kustom.
type TierInput struct {
	Slug                 string
	Name                 string
	BadgeColor           string
	SortOrder            int
	IsDefault            bool
	CanStream            bool
	CanDownload          bool
	ExemptStreamQuota    bool
	BYOEnabled           bool
	VaultQuotaGB         int
	VaultUnlimited       bool
	KeyDays              int
	DailyTracks          int
	DailyTracksUnlimited bool
	DailyMB              int
	DailyMBUnlimited     bool
	Slots                int
	SlotsUnlimited       bool
	KeyUnlimited         bool
	PriceMonthlyIDR      int64
	PriceYearlyIDR       int64
	IsPurchasable        bool
	Description          string
}

const tierTTL = time.Second

type cachedTiers struct {
	at   time.Time
	list []TierDef
	byID map[string]TierDef
}

var (
	tiersMu    sync.Mutex
	tiersCache = make(map[*sql.DB]cachedTiers)
)

// InvalidateTiers membuang cache definisi tier.
func InvalidateTiers() {
	tiersMu.Lock()
	tiersCache = make(map[*sql.DB]cachedTiers)
	tiersMu.Unlock()
}

func tierFromLegacySettings(st Settings, slug string) TierDef {
	s := NormalizeTierSlug(slug)
	if s == "vvip" {
		s = string(TierPremium)
	}
	t := Tier(s)
	tpl := st.TemplateFor(t)
	name := strings.ToUpper(s)
	color := "neutral"
	sortOrder := 10
	isDefault := false
	exempt := false
	switch t {
	case TierPro:
		name = "Pro"
		color = "blue"
		sortOrder = 20
	case TierPremium:
		name = "Premium"
		color = "gold"
		sortOrder = 30
		exempt = true
	default:
		s = string(TierFree)
		name = "Free"
		color = "neutral"
		sortOrder = 10
		isDefault = true
	}
	return TierDef{
		Slug:                 s,
		Name:                 name,
		BadgeColor:           color,
		SortOrder:            sortOrder,
		IsDefault:            isDefault,
		CanStream:            st.StreamAllowed(t),
		CanDownload:          st.DownloadAllowed(t),
		ExemptStreamQuota:    exempt,
		BYOEnabled:           tpl.BYOEnabled,
		VaultQuotaGB:         tpl.VaultQuotaGB,
		VaultUnlimited:       false,
		KeyDays:              max(1, tpl.KeyDays),
		DailyTracks:          tpl.DailyTracks,
		DailyTracksUnlimited: tpl.DailyTracks == 0,
		DailyMB:              tpl.DailyMB,
		DailyMBUnlimited:     tpl.DailyMB == 0,
		Slots:                tpl.Slots,
		SlotsUnlimited:       tpl.Slots == 0,
		KeyUnlimited:         tpl.Unlimited,
	}
}

const tierColumns = `slug, name, badge_color, sort_order, is_default,
  can_stream, can_download, exempt_stream_quota, byo_enabled,
  vault_quota_gb, vault_unlimited, key_days,
  daily_tracks, daily_tracks_unlimited,
  daily_mb, daily_mb_unlimited,
  slots, slots_unlimited, key_unlimited,
  price_monthly_idr, price_yearly_idr, is_purchasable, description,
  created_at, updated_at`

func scanTier(row scanner) (TierDef, error) {
	var (
		d                                           TierDef
		isDef, canStr, canDl, exempt, byo, vaultUnl int
		tracksUnl, mbUnl, slotsUnl, keyUnl          int
		purchasable                                 int
	)
	if err := row.Scan(
		&d.Slug, &d.Name, &d.BadgeColor, &d.SortOrder, &isDef,
		&canStr, &canDl, &exempt, &byo,
		&d.VaultQuotaGB, &vaultUnl, &d.KeyDays,
		&d.DailyTracks, &tracksUnl,
		&d.DailyMB, &mbUnl,
		&d.Slots, &slotsUnl, &keyUnl,
		&d.PriceMonthlyIDR, &d.PriceYearlyIDR, &purchasable, &d.Description,
		&d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return TierDef{}, err
	}
	d.IsDefault = isDef != 0
	d.CanStream = canStr != 0
	d.CanDownload = canDl != 0
	d.ExemptStreamQuota = exempt != 0
	d.BYOEnabled = byo != 0
	d.VaultUnlimited = vaultUnl != 0
	d.DailyTracksUnlimited = tracksUnl != 0
	d.DailyMBUnlimited = mbUnl != 0
	d.SlotsUnlimited = slotsUnl != 0
	d.KeyUnlimited = keyUnl != 0
	d.IsPurchasable = purchasable != 0
	return d, nil
}

func loadTiersCached(db *sql.DB) ([]TierDef, map[string]TierDef, error) {
	if db == nil {
		return nil, nil, errors.New("store: loadTiersCached: db nil")
	}
	tiersMu.Lock()
	if c, ok := tiersCache[db]; ok && time.Since(c.at) < tierTTL {
		tiersMu.Unlock()
		return c.list, c.byID, nil
	}
	tiersMu.Unlock()

	rows, err := db.Query(`SELECT ` + tierColumns + ` FROM tiers ORDER BY sort_order ASC, slug ASC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var list []TierDef
	byID := make(map[string]TierDef)
	for rows.Next() {
		d, serr := scanTier(rows)
		if serr != nil {
			return nil, nil, serr
		}
		list = append(list, d)
		byID[d.Slug] = d
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	tiersMu.Lock()
	tiersCache[db] = cachedTiers{at: time.Now(), list: list, byID: byID}
	tiersMu.Unlock()
	return list, byID, nil
}

// ListTiers mengembalikan seluruh tier terurut beserta jumlah akun pemakainya.
func ListTiers(db *sql.DB) ([]TierDef, error) {
	if db == nil {
		return nil, errors.New("store: ListTiers: db nil")
	}
	rows, err := db.Query(`
		SELECT t.slug, t.name, t.badge_color, t.sort_order, t.is_default,
		       t.can_stream, t.can_download, t.exempt_stream_quota, t.byo_enabled,
		       t.vault_quota_gb, t.vault_unlimited, t.key_days,
		       t.daily_tracks, t.daily_tracks_unlimited,
		       t.daily_mb, t.daily_mb_unlimited,
		       t.slots, t.slots_unlimited, t.key_unlimited,
		       t.price_monthly_idr, t.price_yearly_idr, t.is_purchasable, t.description,
		       t.created_at, t.updated_at,
		       (SELECT COUNT(*) FROM users u WHERE LOWER(u.tier) = LOWER(t.slug)) AS user_count
		FROM tiers t
		ORDER BY t.sort_order ASC, t.slug ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: daftar tier: %w", err)
	}
	defer rows.Close()

	var out []TierDef
	for rows.Next() {
		var (
			d                                           TierDef
			isDef, canStr, canDl, exempt, byo, vaultUnl int
			tracksUnl, mbUnl, slotsUnl, keyUnl          int
			purchasable                                 int
		)
		if err := rows.Scan(
			&d.Slug, &d.Name, &d.BadgeColor, &d.SortOrder, &isDef,
			&canStr, &canDl, &exempt, &byo,
			&d.VaultQuotaGB, &vaultUnl, &d.KeyDays,
			&d.DailyTracks, &tracksUnl,
			&d.DailyMB, &mbUnl,
			&d.Slots, &slotsUnl, &keyUnl,
			&d.PriceMonthlyIDR, &d.PriceYearlyIDR, &purchasable, &d.Description,
			&d.CreatedAt, &d.UpdatedAt,
			&d.UserCount,
		); err != nil {
			return nil, fmt.Errorf("store: scan tier: %w", err)
		}
		d.IsDefault = isDef != 0
		d.CanStream = canStr != 0
		d.CanDownload = canDl != 0
		d.ExemptStreamQuota = exempt != 0
		d.BYOEnabled = byo != 0
		d.VaultUnlimited = vaultUnl != 0
		d.DailyTracksUnlimited = tracksUnl != 0
		d.DailyMBUnlimited = mbUnl != 0
		d.SlotsUnlimited = slotsUnl != 0
		d.KeyUnlimited = keyUnl != 0
		d.IsPurchasable = purchasable != 0
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterasi tier: %w", err)
	}
	return out, nil
}

// TierBySlug membaca satu definisi tier dari database beserta jumlah pemakainya.
func TierBySlug(db *sql.DB, slug string) (*TierDef, error) {
	if db == nil {
		return nil, errors.New("store: TierBySlug: db nil")
	}
	norm := NormalizeTierSlug(slug)
	if norm == "vvip" {
		norm = string(TierPremium)
	}
	if norm == "" {
		return nil, ErrTierNotFound
	}
	row := db.QueryRow(`SELECT `+tierColumns+` FROM tiers WHERE slug = ?`, norm)
	d, err := scanTier(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTierNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: baca tier %q: %w", norm, err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM users WHERE LOWER(tier) = LOWER(?)`, d.Slug).Scan(&d.UserCount)
	return &d, nil
}

// DefaultTier mengembalikan tier yang ditandai is_default=1 (fallback ke free).
func DefaultTier(db *sql.DB) (*TierDef, error) {
	if db == nil {
		return nil, errors.New("store: DefaultTier: db nil")
	}
	row := db.QueryRow(`SELECT ` + tierColumns + ` FROM tiers WHERE is_default = 1 ORDER BY sort_order ASC, slug ASC LIMIT 1`)
	d, err := scanTier(row)
	if errors.Is(err, sql.ErrNoRows) {
		return TierBySlug(db, string(TierFree))
	}
	if err != nil {
		return nil, fmt.Errorf("store: baca tier default: %w", err)
	}
	return &d, nil
}

// ResolveTier mengembalikan kebijakan efektif untuk satu slug tier memakai cache 1 detik.
// Fallback aman ke settings warisan bila DB nil atau tabel tiers belum ada.
func ResolveTier(db *sql.DB, st Settings, tier Tier) TierDef {
	slug := NormalizeTierSlug(string(tier))
	if slug == "vvip" {
		slug = string(TierPremium)
	}
	if db != nil {
		if list, byID, err := loadTiersCached(db); err == nil && len(list) > 0 {
			if d, ok := byID[slug]; ok {
				return d
			}
			for _, d := range list {
				if d.IsDefault {
					return d
				}
			}
			return list[0]
		}
	}
	return tierFromLegacySettings(st, slug)
}

func validateTierInput(in *TierInput, requireSlug bool) error {
	in.Slug = NormalizeTierSlug(in.Slug)
	if requireSlug {
		if !IsValidTierSlug(in.Slug) {
			return fmt.Errorf("%w: slug tier harus huruf kecil, angka, '-' atau '_' (1–32 karakter)", ErrInvalid)
		}
		if in.Slug == "vvip" {
			return fmt.Errorf("%w: slug \"vvip\" dicadangkan sebagai alias kompatibilitas ke premium", ErrInvalid)
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 40 {
		return fmt.Errorf("%w: nama tier harus 1–40 karakter", ErrInvalid)
	}
	in.BadgeColor = strings.ToLower(strings.TrimSpace(in.BadgeColor))
	if in.BadgeColor == "" {
		in.BadgeColor = "neutral"
	}
	if !IsValidTierColor(in.BadgeColor) {
		return fmt.Errorf("%w: warna badge tidak didukung", ErrInvalid)
	}
	if in.SortOrder < 0 || in.SortOrder > 9999 {
		return fmt.Errorf("%w: sort_order harus 0..9999", ErrInvalid)
	}
	if in.VaultQuotaGB < 0 || in.VaultQuotaGB > 10000 {
		return fmt.Errorf("%w: vault_quota_gb harus 0..10000", ErrInvalid)
	}
	if in.KeyDays < 1 || in.KeyDays > 30 {
		return fmt.Errorf("%w: key_days harus 1..30", ErrInvalid)
	}
	if in.DailyTracks < 0 || in.DailyTracks > 1000 {
		return fmt.Errorf("%w: daily_tracks harus 0..1000", ErrInvalid)
	}
	if in.DailyMB < 0 || in.DailyMB > 1024000 {
		return fmt.Errorf("%w: daily_mb harus 0..1024000", ErrInvalid)
	}
	if in.Slots < 0 || in.Slots > 64 {
		return fmt.Errorf("%w: slots harus 0..64", ErrInvalid)
	}
	if in.PriceMonthlyIDR < 0 || in.PriceMonthlyIDR > 100_000_000 {
		return fmt.Errorf("%w: price_monthly_idr harus 0..100000000", ErrInvalid)
	}
	if in.PriceYearlyIDR < 0 || in.PriceYearlyIDR > 1_000_000_000 {
		return fmt.Errorf("%w: price_yearly_idr harus 0..1000000000", ErrInvalid)
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 300 {
		return fmt.Errorf("%w: description maksimal 300 karakter", ErrInvalid)
	}
	if in.IsPurchasable && in.PriceMonthlyIDR <= 0 && in.PriceYearlyIDR <= 0 {
		return fmt.Errorf("%w: aktifkan is_purchasable hanya jika harga bulanan atau tahunan > 0", ErrInvalid)
	}
	return nil
}

// CreateTier menambahkan tier kustom baru ke tabel `tiers`.
func CreateTier(db *sql.DB, in TierInput) (*TierDef, error) {
	if db == nil {
		return nil, errors.New("store: CreateTier: db nil")
	}
	if err := validateTierInput(&in, true); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("store: mulai transaksi buat tier: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if in.IsDefault {
		if _, err := tx.Exec(`UPDATE tiers SET is_default = 0 WHERE is_default = 1`); err != nil {
			return nil, fmt.Errorf("store: reset tier default: %w", err)
		}
	}
	_, err = tx.Exec(`
		INSERT INTO tiers (
			slug, name, badge_color, sort_order, is_default,
			can_stream, can_download, exempt_stream_quota, byo_enabled,
			vault_quota_gb, vault_unlimited, key_days,
			daily_tracks, daily_tracks_unlimited,
			daily_mb, daily_mb_unlimited,
			slots, slots_unlimited, key_unlimited,
			price_monthly_idr, price_yearly_idr, is_purchasable, description,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Slug, in.Name, in.BadgeColor, in.SortOrder, boolInt(in.IsDefault),
		boolInt(in.CanStream), boolInt(in.CanDownload), boolInt(in.ExemptStreamQuota), boolInt(in.BYOEnabled),
		in.VaultQuotaGB, boolInt(in.VaultUnlimited), in.KeyDays,
		in.DailyTracks, boolInt(in.DailyTracksUnlimited),
		in.DailyMB, boolInt(in.DailyMBUnlimited),
		in.Slots, boolInt(in.SlotsUnlimited), boolInt(in.KeyUnlimited),
		in.PriceMonthlyIDR, in.PriceYearlyIDR, boolInt(in.IsPurchasable), in.Description,
		now, now,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: %q", ErrTierExists, in.Slug)
		}
		return nil, fmt.Errorf("store: simpan tier %q: %w", in.Slug, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: commit buat tier %q: %w", in.Slug, err)
	}
	InvalidateTiers()
	LogEvent(db, "tier_create", nil, nil, in.Slug)
	return TierBySlug(db, in.Slug)
}

// UpdateTier memperbarui konfigurasi tier yang sudah ada. Slug tidak diubah.
func UpdateTier(db *sql.DB, slug string, in TierInput) (*TierDef, error) {
	if db == nil {
		return nil, errors.New("store: UpdateTier: db nil")
	}
	norm := NormalizeTierSlug(slug)
	if norm == "" {
		return nil, ErrTierNotFound
	}
	if err := validateTierInput(&in, false); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("store: mulai transaksi ubah tier: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		curDefault, oldVaultGB, oldVaultUnl, oldBYO int
		oldTracks, oldTracksUnl, oldMB, oldMBUnl    int
		oldSlots, oldSlotsUnl, oldKeyUnl            int
	)
	if err := tx.QueryRow(`
		SELECT is_default, vault_quota_gb, vault_unlimited, byo_enabled,
		       daily_tracks, daily_tracks_unlimited,
		       daily_mb, daily_mb_unlimited,
		       slots, slots_unlimited, key_unlimited
		FROM tiers WHERE slug = ?`, norm).Scan(
		&curDefault, &oldVaultGB, &oldVaultUnl, &oldBYO,
		&oldTracks, &oldTracksUnl, &oldMB, &oldMBUnl,
		&oldSlots, &oldSlotsUnl, &oldKeyUnl,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTierNotFound
		}
		return nil, fmt.Errorf("store: baca tier %q: %w", norm, err)
	}
	if curDefault != 0 && !in.IsDefault {
		return nil, fmt.Errorf("%w: pilih tier default lain terlebih dahulu", ErrDefaultTier)
	}
	if in.IsDefault {
		if _, err := tx.Exec(`UPDATE tiers SET is_default = 0 WHERE is_default = 1 AND slug != ?`, norm); err != nil {
			return nil, fmt.Errorf("store: reset tier default: %w", err)
		}
	}
	if _, err := tx.Exec(`
		UPDATE tiers SET
			name = ?, badge_color = ?, sort_order = ?, is_default = ?,
			can_stream = ?, can_download = ?, exempt_stream_quota = ?, byo_enabled = ?,
			vault_quota_gb = ?, vault_unlimited = ?, key_days = ?,
			daily_tracks = ?, daily_tracks_unlimited = ?,
			daily_mb = ?, daily_mb_unlimited = ?,
			slots = ?, slots_unlimited = ?, key_unlimited = ?,
			price_monthly_idr = ?, price_yearly_idr = ?, is_purchasable = ?, description = ?,
			updated_at = ?
		WHERE slug = ?`,
		in.Name, in.BadgeColor, in.SortOrder, boolInt(in.IsDefault),
		boolInt(in.CanStream), boolInt(in.CanDownload), boolInt(in.ExemptStreamQuota), boolInt(in.BYOEnabled),
		in.VaultQuotaGB, boolInt(in.VaultUnlimited), in.KeyDays,
		in.DailyTracks, boolInt(in.DailyTracksUnlimited),
		in.DailyMB, boolInt(in.DailyMBUnlimited),
		in.Slots, boolInt(in.SlotsUnlimited), boolInt(in.KeyUnlimited),
		in.PriceMonthlyIDR, in.PriceYearlyIDR, boolInt(in.IsPurchasable), in.Description,
		now, norm,
	); err != nil {
		return nil, fmt.Errorf("store: ubah tier %q: %w", norm, err)
	}

	// Propagasikan perubahan kuota/BYO/key ke member non-owner yang sudah memakai tier ini.
	if oldVaultGB != in.VaultQuotaGB || (oldVaultUnl != 0) != in.VaultUnlimited {
		quotaBytes := int64(in.VaultQuotaGB) * (1 << 30)
		if _, err := tx.Exec(
			`UPDATE users SET storage_quota_bytes = ? WHERE LOWER(tier) = LOWER(?) AND role != 'owner'`,
			quotaBytes, norm,
		); err != nil {
			return nil, fmt.Errorf("store: propagasi kuota vault tier %q: %w", norm, err)
		}
	}
	if (oldBYO != 0) != in.BYOEnabled {
		if _, err := tx.Exec(
			`UPDATE users
			 SET byo_storage_enabled = CASE WHEN byo_purchased_at > 0 THEN 1 ELSE ? END,
			     byo_expires_at = NULL
			 WHERE LOWER(tier) = LOWER(?) AND role != 'owner'`,
			boolInt(in.BYOEnabled), norm,
		); err != nil {
			return nil, fmt.Errorf("store: propagasi BYO tier %q: %w", norm, err)
		}
	}
	var syncedKeys int64
	keyLimitsChanged := oldTracks != in.DailyTracks ||
		(oldTracksUnl != 0) != in.DailyTracksUnlimited ||
		oldMB != in.DailyMB ||
		(oldMBUnl != 0) != in.DailyMBUnlimited ||
		oldSlots != in.Slots ||
		(oldSlotsUnl != 0) != in.SlotsUnlimited ||
		(oldKeyUnl != 0) != in.KeyUnlimited
	if keyLimitsChanged {
		st := DefaultSettings
		srows, serr := tx.Query(`SELECT k, v FROM settings WHERE k IN (?, ?)`, SettingKuotaMaksPerKey, SettingBudgetHarian)
		if serr == nil {
			for srows.Next() {
				var k, v string
				if scErr := srows.Scan(&k, &v); scErr == nil {
					if n, aerr := strconv.Atoi(strings.TrimSpace(v)); aerr == nil {
						switch k {
						case SettingKuotaMaksPerKey:
							st.KuotaMaksPerKey = clampSetting(k, n)
						case SettingBudgetHarian:
							st.BudgetHarian = clampSetting(k, n)
						}
					}
				}
			}
			srows.Close()
		}
		updatedDef := TierDef{
			DailyTracks:          in.DailyTracks,
			DailyTracksUnlimited: in.DailyTracksUnlimited,
			DailyMB:              in.DailyMB,
			DailyMBUnlimited:     in.DailyMBUnlimited,
			Slots:                in.Slots,
			SlotsUnlimited:       in.SlotsUnlimited,
			KeyUnlimited:         in.KeyUnlimited,
		}
		sync := updatedDef.TierKeySync(st, now)
		var tracks, mb, slots any
		if sync.DailyTracks != nil && (*sync.DailyTracks == KeyLimitUnlimited || *sync.DailyTracks > 0) {
			tracks = *sync.DailyTracks
		}
		if sync.DailyMB != nil && (*sync.DailyMB == KeyLimitUnlimited || *sync.DailyMB > 0) {
			mb = *sync.DailyMB
		}
		if sync.Slots != nil && (*sync.Slots == KeyLimitUnlimited || *sync.Slots > 0) {
			slots = *sync.Slots
		}
		res, err := tx.Exec(
			`UPDATE keys
			 SET unlimited = 0,
			     daily_tracks = ?,
			     daily_mb = ?,
			     slots = ?
			 WHERE user_id IN (SELECT id FROM users WHERE LOWER(tier) = LOWER(?) AND role != 'owner')
			   AND `+ActiveKeyWhere+``,
			tracks, mb, slots, norm, now,
		)
		if err != nil {
			return nil, fmt.Errorf("store: sinkron key aktif tier %q: %w", norm, err)
		}
		syncedKeys, _ = res.RowsAffected()
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: commit ubah tier %q: %w", norm, err)
	}
	if syncedKeys > 0 {
		bumpKeysVersion()
	}
	InvalidateTiers()
	LogEvent(db, "tier_update", nil, nil, norm)
	return TierBySlug(db, norm)
}

// DeleteTier menghapus tier kustom bila bukan tier default dan tidak dipakai user mana pun.
func DeleteTier(db *sql.DB, slug string) error {
	if db == nil {
		return errors.New("store: DeleteTier: db nil")
	}
	norm := NormalizeTierSlug(slug)
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: mulai transaksi hapus tier: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var isDef int
	if err := tx.QueryRow(`SELECT is_default FROM tiers WHERE slug = ?`, norm).Scan(&isDef); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTierNotFound
		}
		return fmt.Errorf("store: baca tier %q: %w", norm, err)
	}
	if isDef != 0 {
		return ErrDefaultTier
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE LOWER(tier) = LOWER(?)`, norm).Scan(&count); err != nil {
		return fmt.Errorf("store: hitung user tier %q: %w", norm, err)
	}
	if count > 0 {
		return fmt.Errorf("%w: %d akun masih memakai tier %q", ErrTierInUse, count, norm)
	}
	if _, err := tx.Exec(`DELETE FROM tiers WHERE slug = ?`, norm); err != nil {
		return fmt.Errorf("store: hapus tier %q: %w", norm, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit hapus tier %q: %w", norm, err)
	}
	InvalidateTiers()
	LogEvent(db, "tier_delete", nil, nil, norm)
	return nil
}

// syncLegacySettingsToTiersTx menyelaraskan HANYA nilai settings warisan yang
// benar-benar berubah dari nilai tersimpan sebelumnya ke baris `free`/`pro`/`premium`
// di tabel `tiers`. Tidak menginferensi *_unlimited dari nilai 0 (0 = ikut global).
func syncLegacySettingsToTiersTx(tx *sql.Tx, prev, parsed map[string]int) error {
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='tiers'`).Scan(&exists); err != nil || exists == 0 {
		return nil
	}
	now := time.Now().Unix()
	for _, prefix := range []string{"free", "pro", "premium"} {
		var (
			sets []string
			args []any
		)
		add := func(settingKey, col string) {
			if v, ok := parsed[settingKey]; ok {
				if pv, existed := prev[settingKey]; existed && pv == v {
					return
				}
				sets = append(sets, col+" = ?")
				args = append(args, v)
			}
		}
		add("stream_"+prefix, "can_stream")
		add("download_"+prefix, "can_download")
		add("tier_"+prefix+"_key_days", "key_days")
		add("tier_"+prefix+"_vault_quota_gb", "vault_quota_gb")
		add("tier_"+prefix+"_unlimited", "key_unlimited")
		add("tier_"+prefix+"_byo_enabled", "byo_enabled")
		add("tier_"+prefix+"_daily_tracks", "daily_tracks")
		add("tier_"+prefix+"_daily_mb", "daily_mb")
		add("tier_"+prefix+"_slots", "slots")
		if len(sets) == 0 {
			continue
		}
		sets = append(sets, "updated_at = ?")
		args = append(args, now, prefix)
		if _, err := tx.Exec(`UPDATE tiers SET `+strings.Join(sets, ", ")+` WHERE slug = ?`, args...); err != nil {
			return fmt.Errorf("store: sinkron tier %s dari settings: %w", prefix, err)
		}
	}
	return nil
}

// migrateV12CustomTiers membuat tabel `tiers` dan melakukan seed `free`, `pro`,
// dan `premium` dari baris `settings` yang sudah ada tanpa kehilangan konfigurasi operator.
func migrateV12CustomTiers(db *sql.DB) error {
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: mulai transaksi migrasi 12: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS tiers (
  slug                   TEXT PRIMARY KEY,
  name                   TEXT NOT NULL,
  badge_color            TEXT NOT NULL DEFAULT 'neutral',
  sort_order             INTEGER NOT NULL DEFAULT 0,
  is_default             INTEGER NOT NULL DEFAULT 0,
  can_stream             INTEGER NOT NULL DEFAULT 1,
  can_download           INTEGER NOT NULL DEFAULT 0,
  exempt_stream_quota    INTEGER NOT NULL DEFAULT 0,
  byo_enabled            INTEGER NOT NULL DEFAULT 0,
  vault_quota_gb         INTEGER NOT NULL DEFAULT 1,
  vault_unlimited        INTEGER NOT NULL DEFAULT 0,
  key_days               INTEGER NOT NULL DEFAULT 30,
  daily_tracks           INTEGER NOT NULL DEFAULT 0,
  daily_tracks_unlimited INTEGER NOT NULL DEFAULT 0,
  daily_mb               INTEGER NOT NULL DEFAULT 0,
  daily_mb_unlimited     INTEGER NOT NULL DEFAULT 0,
  slots                  INTEGER NOT NULL DEFAULT 0,
  slots_unlimited        INTEGER NOT NULL DEFAULT 0,
  key_unlimited          INTEGER NOT NULL DEFAULT 0,
  created_at             INTEGER NOT NULL,
  updated_at             INTEGER NOT NULL
);`); err != nil {
		return fmt.Errorf("store: buat tabel tiers migrasi 12: %w", err)
	}

	raw := make(map[string]int)
	rows, err := tx.Query(`SELECT k, v FROM settings`)
	if err == nil {
		for rows.Next() {
			var k, v string
			if serr := rows.Scan(&k, &v); serr == nil {
				if n, aerr := strconv.Atoi(strings.TrimSpace(v)); aerr == nil {
					raw[k] = n
				}
			}
		}
		rows.Close()
	}
	pick := func(k string, fallback int) int {
		if v, ok := raw[k]; ok {
			return clampSetting(k, v)
		}
		return fallback
	}

	seeds := []TierDef{
		{
			Slug:                 "free",
			Name:                 "Free",
			BadgeColor:           "neutral",
			SortOrder:            10,
			IsDefault:            true,
			CanStream:            pick(SettingStreamFree, DefaultSettings.StreamFree) != 0,
			CanDownload:          pick(SettingDownloadFree, DefaultSettings.DownloadFree) != 0,
			ExemptStreamQuota:    false,
			BYOEnabled:           pick(SettingTierFreeBYOEnabled, DefaultSettings.TierFreeBYOEnabled) != 0,
			VaultQuotaGB:         pick(SettingTierFreeVaultQuotaGB, DefaultSettings.TierFreeVaultQuotaGB),
			VaultUnlimited:       false,
			KeyDays:              pick(SettingTierFreeKeyDays, DefaultSettings.TierFreeKeyDays),
			DailyTracks:          pick(SettingTierFreeDailyTracks, DefaultSettings.TierFreeDailyTracks),
			DailyTracksUnlimited: false,
			DailyMB:              pick(SettingTierFreeDailyMB, DefaultSettings.TierFreeDailyMB),
			DailyMBUnlimited:     false,
			Slots:                pick(SettingTierFreeSlots, DefaultSettings.TierFreeSlots),
			SlotsUnlimited:       false,
			KeyUnlimited:         pick(SettingTierFreeUnlimited, DefaultSettings.TierFreeUnlimited) != 0,
		},
		{
			Slug:                 "pro",
			Name:                 "Pro",
			BadgeColor:           "blue",
			SortOrder:            20,
			IsDefault:            false,
			CanStream:            pick(SettingStreamPro, DefaultSettings.StreamPro) != 0,
			CanDownload:          pick(SettingDownloadPro, DefaultSettings.DownloadPro) != 0,
			ExemptStreamQuota:    false,
			BYOEnabled:           pick(SettingTierProBYOEnabled, DefaultSettings.TierProBYOEnabled) != 0,
			VaultQuotaGB:         pick(SettingTierProVaultQuotaGB, DefaultSettings.TierProVaultQuotaGB),
			VaultUnlimited:       false,
			KeyDays:              pick(SettingTierProKeyDays, DefaultSettings.TierProKeyDays),
			DailyTracks:          pick(SettingTierProDailyTracks, DefaultSettings.TierProDailyTracks),
			DailyTracksUnlimited: false,
			DailyMB:              pick(SettingTierProDailyMB, DefaultSettings.TierProDailyMB),
			DailyMBUnlimited:     false,
			Slots:                pick(SettingTierProSlots, DefaultSettings.TierProSlots),
			SlotsUnlimited:       false,
			KeyUnlimited:         pick(SettingTierProUnlimited, DefaultSettings.TierProUnlimited) != 0,
		},
		{
			Slug:                 "premium",
			Name:                 "Premium",
			BadgeColor:           "gold",
			SortOrder:            30,
			IsDefault:            false,
			CanStream:            pick(SettingStreamPremium, DefaultSettings.StreamPremium) != 0,
			CanDownload:          pick(SettingDownloadPremium, DefaultSettings.DownloadPremium) != 0,
			ExemptStreamQuota:    true,
			BYOEnabled:           pick(SettingTierPremiumBYOEnabled, DefaultSettings.TierPremiumBYOEnabled) != 0,
			VaultQuotaGB:         pick(SettingTierPremiumVaultQuotaGB, DefaultSettings.TierPremiumVaultQuotaGB),
			VaultUnlimited:       false,
			KeyDays:              pick(SettingTierPremiumKeyDays, DefaultSettings.TierPremiumKeyDays),
			DailyTracks:          pick(SettingTierPremiumDailyTracks, DefaultSettings.TierPremiumDailyTracks),
			DailyTracksUnlimited: false,
			DailyMB:              pick(SettingTierPremiumDailyMB, DefaultSettings.TierPremiumDailyMB),
			DailyMBUnlimited:     false,
			Slots:                pick(SettingTierPremiumSlots, DefaultSettings.TierPremiumSlots),
			SlotsUnlimited:       false,
			KeyUnlimited:         pick(SettingTierPremiumUnlimited, DefaultSettings.TierPremiumUnlimited) != 0,
		},
	}

	for _, d := range seeds {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO tiers (
				slug, name, badge_color, sort_order, is_default,
				can_stream, can_download, exempt_stream_quota, byo_enabled,
				vault_quota_gb, vault_unlimited, key_days,
				daily_tracks, daily_tracks_unlimited,
				daily_mb, daily_mb_unlimited,
				slots, slots_unlimited, key_unlimited,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.Slug, d.Name, d.BadgeColor, d.SortOrder, boolInt(d.IsDefault),
			boolInt(d.CanStream), boolInt(d.CanDownload), boolInt(d.ExemptStreamQuota), boolInt(d.BYOEnabled),
			d.VaultQuotaGB, boolInt(d.VaultUnlimited), d.KeyDays,
			d.DailyTracks, boolInt(d.DailyTracksUnlimited),
			d.DailyMB, boolInt(d.DailyMBUnlimited),
			d.Slots, boolInt(d.SlotsUnlimited), boolInt(d.KeyUnlimited),
			now, now,
		); err != nil {
			return fmt.Errorf("store: seed tier %s migrasi 12: %w", d.Slug, err)
		}
	}

	// Normalisasi nilai lama vvip bila masih tersisa di tabel users.
	_, _ = tx.Exec(`UPDATE users SET tier = 'premium' WHERE LOWER(tier) = 'vvip'`)

	if _, err := tx.Exec(`PRAGMA user_version=12`); err != nil {
		return fmt.Errorf("store: set user_version=12: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit migrasi 12: %w", err)
	}
	InvalidateTiers()
	return nil
}
