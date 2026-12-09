// Package store membuka database SQLite (modernc, pure Go) dan menjalankan
// migrasi forward-only berbasis PRAGMA user_version.
//
// Skema acuan: docs/ARCHITECTURE.md §5.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // driver "sqlite", pure Go (CGO_ENABLED=0)
)

// DriverName adalah nama driver database/sql untuk modernc.org/sqlite.
const DriverName = "sqlite"

// SchemaVersion adalah versi skema terakhir yang dikenal paket ini.
const SchemaVersion = 2

// pragmas dipasang setelah open (dan lewat DSN agar tiap koneksi pool ikut).
var pragmas = []struct {
	name  string
	value string
}{
	{"journal_mode", "WAL"},
	{"busy_timeout", "5000"},
	{"synchronous", "NORMAL"},
	{"foreign_keys", "ON"},
}

// migrations[i] membawa skema dari versi i ke versi i+1.
var migrations = []string{
	// → versi 1 (docs/ARCHITECTURE.md §5).
	`
CREATE TABLE keys (
  id            INTEGER PRIMARY KEY,
  hash          TEXT NOT NULL UNIQUE,
  hint          TEXT NOT NULL,
  password_hash TEXT,
  note          TEXT,
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL,
  revoked_at    INTEGER,
  unlimited     INTEGER NOT NULL DEFAULT 0,
  daily_mb      INTEGER,
  daily_tracks  INTEGER,
  slots         INTEGER,
  ip_hash       TEXT
);

CREATE TABLE usage (
  key_id INTEGER NOT NULL,
  day    TEXT NOT NULL,
  bytes  INTEGER NOT NULL DEFAULT 0,
  tracks INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (key_id, day)
);

CREATE TABLE usage_ip (
  day     TEXT NOT NULL,
  ip_hash TEXT NOT NULL,
  tracks  INTEGER NOT NULL DEFAULT 0,
  bytes   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, ip_hash)
);

CREATE TABLE settings (k TEXT PRIMARY KEY, v TEXT NOT NULL);

CREATE TABLE events (
  id      INTEGER PRIMARY KEY,
  at      INTEGER NOT NULL,
  kind    TEXT NOT NULL,
  key_id  INTEGER,
  ip_hash TEXT,
  detail  TEXT
);
CREATE INDEX events_at    ON events(at DESC);
CREATE INDEX usage_ip_day ON usage_ip(day, ip_hash);
`,
	// → versi 2: indeks `usage(day)` untuk grafik 7 hari dan rekap per key.
	// `usage` ber-PK (key_id, day) sehingga query yang hanya memfilter day
	// tidak bisa memakai PK; indeks ini menutupnya (audit §5.8).
	`
CREATE INDEX IF NOT EXISTS usage_day ON usage(day);
`,
}

// Open membuka database di path, membuat direktorinya bila perlu, memasang
// PRAGMA yang diwajibkan §1, dan menyiapkan pool 4 koneksi.
func Open(path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("store: path database kosong")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("store: buat direktori %s: %w", dir, err)
		}
	}

	db, err := sql.Open(DriverName, dsn(path))
	if err != nil {
		return nil, fmt.Errorf("store: buka %s: %w", path, err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	for _, p := range pragmas {
		stmt := "PRAGMA " + p.name + "=" + p.value
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: %s: %w", stmt, err)
		}
	}
	return db, nil
}

// dsn menyusun DSN modernc.org/sqlite dengan PRAGMA per koneksi, supaya koneksi
// baru dari pool juga mendapat busy_timeout/foreign_keys (PRAGMA Exec hanya
// berlaku untuk koneksi yang dipakai saat itu).
func dsn(path string) string {
	params := make([]string, 0, len(pragmas))
	for _, p := range pragmas {
		params = append(params, "_pragma="+url.QueryEscape(p.name+"("+p.value+")"))
	}
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + strings.Join(params, "&")
}

// Migrate menjalankan migrasi yang belum diterapkan. Idempoten: user_version
// yang sudah terbaru tidak melakukan apa pun. Tiap langkah berjalan dalam satu
// transaksi bersama kenaikan user_version-nya.
func Migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("store: baca user_version: %w", err)
	}
	switch {
	case version < 0:
		return fmt.Errorf("store: user_version %d tidak valid", version)
	case version > len(migrations):
		return fmt.Errorf("store: user_version %d lebih baru dari yang dikenal (%d); binary terlalu lama", version, len(migrations))
	}

	for v := version; v < len(migrations); v++ {
		if err := apply(db, v+1, migrations[v]); err != nil {
			return err
		}
	}
	return nil
}

// apply menjalankan satu migrasi + set user_version dalam satu transaksi.
func apply(db *sql.DB, version int, ddl string) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: mulai transaksi migrasi %d: %w", version, err)
	}
	if _, err := tx.Exec(ddl); err != nil {
		tx.Rollback()
		return fmt.Errorf("store: DDL migrasi %d: %w", version, err)
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
		tx.Rollback()
		return fmt.Errorf("store: set user_version=%d: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit migrasi %d: %w", version, err)
	}
	return nil
}
