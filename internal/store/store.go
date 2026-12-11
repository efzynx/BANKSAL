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
const SchemaVersion = 6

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
	// → versi 3: katalog pustaka sendiri (docs/ARCHITECTURE.md §5, §16).
	//
	// FTS5 memakai external content: indeks tidak menyimpan salinan teks, tapi
	// membaca dari `tracks` lewat rowid. Karena `tracks` ber-PK TEXT, rowid
	// tetap ada sebagai kolom internal SQLite — itu yang dipakai FTS.
	// Trigger menjaga indeks tetap sinkron untuk INSERT/UPDATE/DELETE; tanpa
	// trigger, pencarian diam-diam basi setelah impor ulang.
	`
CREATE TABLE tracks (
  id            TEXT PRIMARY KEY,
  path          TEXT NOT NULL UNIQUE,
  title         TEXT NOT NULL,
  artist        TEXT NOT NULL,
  album         TEXT,
  album_artist  TEXT,
  track_no      INTEGER,
  disc_no       INTEGER,
  year          INTEGER,
  duration_ms   INTEGER,
  codec         TEXT NOT NULL,
  sample_rate   INTEGER,
  bit_depth     INTEGER,
  channels      INTEGER,
  bitrate       INTEGER,
  size_bytes    INTEGER NOT NULL,
  content_hash  TEXT,
  added_at      INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE INDEX tracks_artist ON tracks(artist COLLATE NOCASE);
CREATE INDEX tracks_added  ON tracks(added_at DESC);
CREATE UNIQUE INDEX tracks_hash ON tracks(content_hash) WHERE content_hash IS NOT NULL;

CREATE VIRTUAL TABLE tracks_fts USING fts5(
  title, artist, album, album_artist,
  content='tracks', content_rowid='rowid'
);

CREATE TRIGGER tracks_ai AFTER INSERT ON tracks BEGIN
  INSERT INTO tracks_fts(rowid, title, artist, album, album_artist)
  VALUES (new.rowid, new.title, new.artist, COALESCE(new.album,''), COALESCE(new.album_artist,''));
END;

CREATE TRIGGER tracks_ad AFTER DELETE ON tracks BEGIN
  INSERT INTO tracks_fts(tracks_fts, rowid, title, artist, album, album_artist)
  VALUES ('delete', old.rowid, old.title, old.artist, COALESCE(old.album,''), COALESCE(old.album_artist,''));
END;

CREATE TRIGGER tracks_au AFTER UPDATE ON tracks BEGIN
  INSERT INTO tracks_fts(tracks_fts, rowid, title, artist, album, album_artist)
  VALUES ('delete', old.rowid, old.title, old.artist, COALESCE(old.album,''), COALESCE(old.album_artist,''));
  INSERT INTO tracks_fts(rowid, title, artist, album, album_artist)
  VALUES (new.rowid, new.title, new.artist, COALESCE(new.album,''), COALESCE(new.album_artist,''));
END;
`,
	// → versi 4: akun operator (docs/ARCHITECTURE.md §5, §6).
	//
	// Aditif: tabel baru + satu kolom nullable di `keys` untuk baris lama.
	// `username` memakai COLLATE NOCASE supaya `owner` dan `Owner` adalah akun
	// yang sama — login tidak peka huruf besar/kecil, dan UNIQUE menolak
	// pendaftaran duplikat yang hanya beda kapitalisasi.
	// `user_id` NULL berarti key lama tanpa pemilik: tetap berfungsi (deploy
	// lama tidak mati) tapi tidak tampil di panel member.
	`
CREATE TABLE users (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name  TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  disabled_at   INTEGER,
  last_login_at INTEGER
);

ALTER TABLE keys ADD COLUMN user_id INTEGER REFERENCES users(id);
CREATE INDEX IF NOT EXISTS keys_user ON keys(user_id);
`,
	// v5: events mencatat akun yang menyebabkan perubahan, bila diketahui.
	// Aditif: event lama tetap punya user_id NULL, dan pembaca lama tidak
	// terpengaruh kolom baru di ujung.
	`
ALTER TABLE events ADD COLUMN user_id INTEGER REFERENCES users(id);
CREATE INDEX IF NOT EXISTS events_user ON events(user_id, at DESC);
`,
	// v6: sampul album terdeduplikasi berdasarkan sha256 + ISRC per track.
	// Aditif: baris lama tetap punya cover_hash/isrc NULL hingga diindeks ulang.
	`
CREATE TABLE covers (
  hash       TEXT PRIMARY KEY,
  mime       TEXT NOT NULL,
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL
);

ALTER TABLE tracks ADD COLUMN cover_hash TEXT REFERENCES covers(hash);
ALTER TABLE tracks ADD COLUMN isrc       TEXT;
CREATE INDEX IF NOT EXISTS tracks_cover ON tracks(cover_hash);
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
