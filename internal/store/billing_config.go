package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	SettingBillingMayarEnabled      = "billing_mayar_enabled"
	SettingBillingQRISManualEnabled = "billing_qris_manual_enabled"
	SettingBillingQRISStaticPayload = "billing_qris_static_payload"
	SettingBillingQRISUniqueCode    = "billing_qris_unique_code"
	SettingBillingQRISTTLMinutes    = "billing_qris_ttl_minutes"
	SettingBillingQRISInjectMeta    = "billing_qris_inject_meta"

	DefaultQRISTTLMinutes = 15
	MinQRISTTLMinutes     = 5
	MaxQRISTTLMinutes     = 120
)

// BillingRuntimeConfig menyimpan konfigurasi provider billing dinamis dari tabel settings.
// Kredensial sensitif (MAYAR_API_KEY, MAYAR_WEBHOOK_SECRET) tetap di env server.
type BillingRuntimeConfig struct {
	MayarEnabled      bool
	QRISManualEnabled bool
	QRISStaticPayload string
	QRISUniqueCode    bool
	QRISTTLMinutes    int
	QRISInjectMeta    bool
}

// DefaultBillingRuntimeConfig mengembalikan default aman: Mayar aktif bila env tersedia,
// QRIS Mandiri nonaktif sampai owner mengisi payload QRIS statis dan mengaktifkannya.
func DefaultBillingRuntimeConfig() BillingRuntimeConfig {
	return BillingRuntimeConfig{
		MayarEnabled:      true,
		QRISManualEnabled: false,
		QRISStaticPayload: "",
		QRISUniqueCode:    true,
		QRISTTLMinutes:    DefaultQRISTTLMinutes,
		QRISInjectMeta:    false,
	}
}

// LoadBillingConfig membaca konfigurasi billing runtime dari tabel settings.
func LoadBillingConfig(db *sql.DB) (BillingRuntimeConfig, error) {
	cfg := DefaultBillingRuntimeConfig()
	if db == nil {
		return cfg, nil
	}
	rows, err := db.Query(`
		SELECT k, v FROM settings
		WHERE k IN (?, ?, ?, ?, ?, ?)`,
		SettingBillingMayarEnabled,
		SettingBillingQRISManualEnabled,
		SettingBillingQRISStaticPayload,
		SettingBillingQRISUniqueCode,
		SettingBillingQRISTTLMinutes,
		SettingBillingQRISInjectMeta,
	)
	if err != nil {
		return cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return cfg, err
		}
		v = strings.TrimSpace(v)
		switch k {
		case SettingBillingMayarEnabled:
			cfg.MayarEnabled = v != "0" && !strings.EqualFold(v, "false")
		case SettingBillingQRISManualEnabled:
			cfg.QRISManualEnabled = v == "1" || strings.EqualFold(v, "true")
		case SettingBillingQRISStaticPayload:
			cfg.QRISStaticPayload = v
		case SettingBillingQRISUniqueCode:
			cfg.QRISUniqueCode = v != "0" && !strings.EqualFold(v, "false")
		case SettingBillingQRISTTLMinutes:
			if n, aerr := strconv.Atoi(v); aerr == nil {
				cfg.QRISTTLMinutes = clampQRISTTL(n)
			}
		case SettingBillingQRISInjectMeta:
			cfg.QRISInjectMeta = v == "1" || strings.EqualFold(v, "true")
		}
	}
	return cfg, rows.Err()
}

// SaveBillingConfig menyimpan konfigurasi billing runtime secara atomik.
func SaveBillingConfig(db *sql.DB, cfg BillingRuntimeConfig) error {
	if db == nil {
		return errors.New("store: SaveBillingConfig: db nil")
	}
	ttl := clampQRISTTL(cfg.QRISTTLMinutes)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	pairs := []struct{ k, v string }{
		{SettingBillingMayarEnabled, strconv.Itoa(boolInt(cfg.MayarEnabled))},
		{SettingBillingQRISManualEnabled, strconv.Itoa(boolInt(cfg.QRISManualEnabled))},
		{SettingBillingQRISStaticPayload, strings.TrimSpace(cfg.QRISStaticPayload)},
		{SettingBillingQRISUniqueCode, strconv.Itoa(boolInt(cfg.QRISUniqueCode))},
		{SettingBillingQRISTTLMinutes, strconv.Itoa(ttl)},
		{SettingBillingQRISInjectMeta, strconv.Itoa(boolInt(cfg.QRISInjectMeta))},
	}
	for _, p := range pairs {
		if _, err := tx.Exec(`
			INSERT INTO settings (k, v) VALUES (?, ?)
			ON CONFLICT(k) DO UPDATE SET v = excluded.v`, p.k, p.v); err != nil {
			return fmt.Errorf("store: simpan setting billing %q: %w", p.k, err)
		}
	}
	return tx.Commit()
}

func clampQRISTTL(n int) int {
	if n < MinQRISTTLMinutes {
		return MinQRISTTLMinutes
	}
	if n > MaxQRISTTLMinutes {
		return MaxQRISTTLMinutes
	}
	return n
}
