package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BackupTo membuat salinan konsisten SQLite ke berkas dest memakai
// `VACUUM INTO`. Aman dijalankan saat layanan hidup (tanpa menyalin .db-wal
// secara manual) dan hasilnya sudah ter-compact dalam satu berkas .db.
//
// dest tidak boleh sudah ada (mencegah menimpa backup lama tanpa sengaja).
// Direktori tujuan dibuat otomatis dengan izin 0700 dan berkas hasil 0600
// karena memuat hash sandi, token terenkripsi, dan metadata pustaka.
func BackupTo(db *sql.DB, dest string) error {
	if db == nil {
		return errors.New("store: BackupTo: db nil")
	}
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return fmt.Errorf("%w: tujuan backup kosong", ErrInvalid)
	}
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("%w: %s sudah ada, pilih nama lain", ErrInvalid, dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: cek tujuan backup: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("store: buat direktori backup: %w", err)
	}
	// VACUUM INTO tidak mendukung parameter bind; escape tanda kutip tunggal.
	quoted := "'" + strings.ReplaceAll(dest, "'", "''") + "'"
	if _, err := db.Exec("VACUUM INTO " + quoted); err != nil {
		_ = os.Remove(dest)
		return fmt.Errorf("store: backup database: %w", err)
	}
	if err := os.Chmod(dest, 0o600); err != nil {
		return fmt.Errorf("store: set izin backup: %w", err)
	}
	return nil
}
