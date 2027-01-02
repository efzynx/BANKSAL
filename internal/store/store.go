// Package store membuka database SQLite (modernc, pure Go) dan menjalankan
// migrasi forward-only berbasis PRAGMA user_version.
package store

import (
	"context"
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
const SchemaVersion = 20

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

// migrationStep adalah satu langkah migrasi forward-only dari versi v ke v+1.
// Gunakan ddl untuk skema SQL murni atau fn untuk migrasi berbasis Go.
type migrationStep struct {
	ddl string
	fn  func(*sql.DB) error
}

// migrations[i] membawa skema dari versi i ke versi i+1.
// Saat menambah migrasi baru, tambahkan satu entri di akhir slice dan naikkan
// SchemaVersion agar selalu sama dengan len(migrations).
var migrations = []migrationStep{
	// → versi 1.
	{ddl: `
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
	},
	// → versi 2: indeks `usage(day)` untuk grafik 7 hari dan rekap per key.
	// `usage` ber-PK (key_id, day) sehingga query yang hanya memfilter day
	// tidak bisa memakai PK; indeks ini menutupnya (audit §5.8).
	{ddl: `
CREATE INDEX IF NOT EXISTS usage_day ON usage(day);
`,
	},
	// → versi 3: katalog pustaka sendiri.
	//
	// FTS5 memakai external content: indeks tidak menyimpan salinan teks, tapi
	// membaca dari `tracks` lewat rowid. Karena `tracks` ber-PK TEXT, rowid
	// tetap ada sebagai kolom internal SQLite — itu yang dipakai FTS.
	// Trigger menjaga indeks tetap sinkron untuk INSERT/UPDATE/DELETE; tanpa
	// trigger, pencarian diam-diam basi setelah impor ulang.
	{ddl: `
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
	},
	// → versi 4: akun operator.
	//
	// Aditif: tabel baru + satu kolom nullable di `keys` untuk baris lama.
	// `username` memakai COLLATE NOCASE supaya `owner` dan `Owner` adalah akun
	// yang sama — login tidak peka huruf besar/kecil, dan UNIQUE menolak
	// pendaftaran duplikat yang hanya beda kapitalisasi.
	// `user_id` NULL berarti key lama tanpa pemilik: tetap berfungsi (deploy
	// lama tidak mati) tapi tidak tampil di panel member.
	{ddl: `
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
	},
	// v5: events mencatat akun yang menyebabkan perubahan, bila diketahui.
	// Aditif: event lama tetap punya user_id NULL, dan pembaca lama tidak
	// terpengaruh kolom baru di ujung.
	{ddl: `
ALTER TABLE events ADD COLUMN user_id INTEGER REFERENCES users(id);
CREATE INDEX IF NOT EXISTS events_user ON events(user_id, at DESC);
`,
	},
	// v6: sampul album terdeduplikasi berdasarkan sha256 + ISRC per track.
	// Aditif: baris lama tetap punya cover_hash/isrc NULL hingga diindeks ulang.
	{ddl: `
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
	},
	// v7: fondasi BANKSAL v2 — pustaka hybrid (Global + Vault Pribadi terisolasi),
	// tier & kuota storage per user, BYO R2 terenkripsi, lirik tertanam/LRC,
	// playlist, favorit, riwayat putar, token OpenSubsonic, dan token API native.
	{ddl: `
ALTER TABLE users ADD COLUMN tier                TEXT    NOT NULL DEFAULT 'free';
ALTER TABLE users ADD COLUMN storage_quota_bytes INTEGER NOT NULL DEFAULT 1073741824;
ALTER TABLE users ADD COLUMN storage_used_bytes  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN byo_storage_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN byo_expires_at      INTEGER;

CREATE TABLE user_storages (
  id               TEXT PRIMARY KEY,
  user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label            TEXT NOT NULL,
  provider         TEXT NOT NULL DEFAULT 'r2',
  endpoint         TEXT NOT NULL,
  bucket           TEXT NOT NULL,
  region           TEXT NOT NULL DEFAULT 'auto',
  prefix           TEXT NOT NULL DEFAULT '',
  access_key_enc   BLOB NOT NULL,
  secret_key_enc   BLOB NOT NULL,
  status           TEXT NOT NULL DEFAULT 'active',
  last_verified_at INTEGER,
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL
);
CREATE INDEX user_storages_user ON user_storages(user_id);

DROP TRIGGER IF EXISTS tracks_ai;
DROP TRIGGER IF EXISTS tracks_ad;
DROP TRIGGER IF EXISTS tracks_au;

CREATE TABLE tracks_v7 (
  id            TEXT PRIMARY KEY,
  path          TEXT NOT NULL,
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
  cover_hash    TEXT REFERENCES covers(hash),
  isrc          TEXT,
  scope         TEXT NOT NULL DEFAULT 'global',
  owner_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
  storage_id    TEXT REFERENCES user_storages(id) ON DELETE CASCADE,
  lyrics_text   TEXT,
  lyrics_synced INTEGER NOT NULL DEFAULT 0,
  added_at      INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

INSERT INTO tracks_v7 (
  rowid, id, path, title, artist, album, album_artist, track_no, disc_no, year,
  duration_ms, codec, sample_rate, bit_depth, channels, bitrate, size_bytes,
  content_hash, cover_hash, isrc, scope, owner_user_id, storage_id,
  lyrics_text, lyrics_synced, added_at, updated_at
)
SELECT
  rowid, id, path, title, artist, album, album_artist, track_no, disc_no, year,
  duration_ms, codec, sample_rate, bit_depth, channels, bitrate, size_bytes,
  content_hash, cover_hash, isrc, 'global', NULL, NULL,
  NULL, 0, added_at, updated_at
FROM tracks;

DROP TABLE tracks;
ALTER TABLE tracks_v7 RENAME TO tracks;

CREATE INDEX tracks_artist       ON tracks(artist COLLATE NOCASE);
CREATE INDEX tracks_added        ON tracks(added_at DESC);
CREATE INDEX tracks_cover        ON tracks(cover_hash);
CREATE INDEX tracks_scope_owner  ON tracks(scope, owner_user_id, added_at DESC);
CREATE INDEX tracks_storage      ON tracks(storage_id);
CREATE UNIQUE INDEX tracks_storage_path ON tracks(COALESCE(storage_id, ''), path);
CREATE UNIQUE INDEX tracks_owner_hash   ON tracks(scope, COALESCE(owner_user_id, 0), COALESCE(storage_id, ''), content_hash) WHERE content_hash IS NOT NULL;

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

INSERT INTO tracks_fts(tracks_fts) VALUES('rebuild');

CREATE TABLE playlists (
  id          TEXT PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  description TEXT,
  cover_hash  TEXT REFERENCES covers(hash),
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX playlists_user ON playlists(user_id, updated_at DESC);

CREATE TABLE playlist_tracks (
  playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
  track_id    TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  position    INTEGER NOT NULL,
  added_at    INTEGER NOT NULL,
  PRIMARY KEY (playlist_id, position)
);
CREATE INDEX playlist_tracks_track ON playlist_tracks(track_id);

CREATE TABLE favorites (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  track_id   TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, track_id)
);
CREATE INDEX favorites_user_time ON favorites(user_id, created_at DESC);

CREATE TABLE play_history (
  id                 INTEGER PRIMARY KEY,
  user_id            INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  track_id           TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  played_at          INTEGER NOT NULL,
  duration_played_ms INTEGER NOT NULL DEFAULT 0,
  source_client      TEXT NOT NULL DEFAULT 'web'
);
CREATE INDEX play_history_user_time ON play_history(user_id, played_at DESC);

CREATE TABLE subsonic_tokens (
  user_id      INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  username     TEXT NOT NULL UNIQUE COLLATE NOCASE,
  secret_enc   BLOB NOT NULL,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);

CREATE TABLE api_tokens (
  id           TEXT PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  scopes       TEXT NOT NULL DEFAULT 'player',
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at   INTEGER
);
CREATE INDEX api_tokens_user ON api_tokens(user_id);
`,
	},
	// → versi 8: tier premium (migrasi vvip), profil bio/email/avatar, visibilitas Vault.
	{ddl: `
UPDATE users SET tier = 'premium' WHERE tier = 'vvip';
ALTER TABLE users ADD COLUMN bio TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_mime TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_data BLOB;
ALTER TABLE users ADD COLUMN avatar_updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tracks ADD COLUMN visibility TEXT NOT NULL DEFAULT 'private';
CREATE INDEX tracks_visibility ON tracks(scope, visibility);
`,
	},
	// → versi 9: verifikasi email (pending_email, email_verified_at) & OTP reset/ganti sandi.
	{ddl: `
ALTER TABLE users ADD COLUMN email_verified_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN pending_email TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_verified_email_unique
  ON users(LOWER(email))
  WHERE email != '' AND email_verified_at > 0;

CREATE TABLE email_verifications (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  purpose      TEXT NOT NULL,
  target_email TEXT NOT NULL,
  code_hash    TEXT NOT NULL,
  attempts     INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 5,
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  consumed_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX email_verifications_lookup
  ON email_verifications(user_id, purpose, consumed_at, created_at DESC);
`,
	},
	// → versi 10: ID akun acak unik 9 digit + tabel user_id_remap untuk
	// dekripsi/re-seal aman kredensial Subsonic & BYO R2 yang terikat AAD ID lama.
	{fn: migrateV10RandomUserIDs},
	// → versi 11: expires_at pada api_tokens (backfill player lama), cabut token
	// admin warisan pra-step-up (semua pemisah yang diterima HasScope), dan tabel
	// antrean persisten pending_blob_deletes untuk pembersihan objek Vault.
	{ddl: `
ALTER TABLE api_tokens ADD COLUMN expires_at INTEGER;
UPDATE api_tokens
SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER)
WHERE revoked_at IS NULL
  AND (',' || LOWER(REPLACE(REPLACE(REPLACE(REPLACE(REPLACE(scopes, ' ', ','), ';', ','), char(9), ','), char(10), ','), char(13), ',')) || ',') LIKE '%,admin,%';
UPDATE api_tokens
SET expires_at = created_at + 2592000
WHERE expires_at IS NULL;

CREATE TABLE IF NOT EXISTS pending_blob_deletes (
  id         INTEGER PRIMARY KEY,
  path       TEXT NOT NULL UNIQUE,
  attempts   INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
`,
	},
	// → versi 12: tabel tiers dinamis (custom tiers > 3) dengan toggle unlimited
	// per opsi, bypass kuota streaming, BYO R2, dan preset warna badge.
	{fn: migrateV12CustomTiers},
	// → versi 13: monetisasi Mayar V2 — kolom harga/status jual pada tiers,
	// tier_source pada users, tabel billing_transactions, subscriptions, dan
	// webhook_deliveries (audit + klaim atomik idempoten).
	{ddl: `
ALTER TABLE tiers ADD COLUMN price_monthly_idr INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tiers ADD COLUMN price_yearly_idr  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tiers ADD COLUMN is_purchasable    INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tiers ADD COLUMN description       TEXT    NOT NULL DEFAULT '';

ALTER TABLE users ADD COLUMN tier_source TEXT NOT NULL DEFAULT 'manual';

CREATE TABLE IF NOT EXISTS billing_transactions (
  id                    TEXT PRIMARY KEY,
  user_id               INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind                  TEXT NOT NULL,
  tier_slug             TEXT NOT NULL DEFAULT '',
  billing_period        TEXT NOT NULL DEFAULT '',
  amount_idr            INTEGER NOT NULL,
  channel_code          TEXT NOT NULL,
  status                TEXT NOT NULL,
  mayar_invoice_id      TEXT NOT NULL DEFAULT '',
  mayar_transaction_id  TEXT NOT NULL DEFAULT '',
  payment_link          TEXT NOT NULL DEFAULT '',
  instrument_json       TEXT NOT NULL DEFAULT '',
  instrument_expires_at INTEGER NOT NULL DEFAULT 0,
  invoice_expires_at    INTEGER NOT NULL DEFAULT 0,
  period_start          INTEGER NOT NULL DEFAULT 0,
  period_end            INTEGER NOT NULL DEFAULT 0,
  last_polled_at        INTEGER NOT NULL DEFAULT 0,
  poll_count            INTEGER NOT NULL DEFAULT 0,
  last_error            TEXT NOT NULL DEFAULT '',
  created_at            INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS billing_tx_mayar_tx_unique
  ON billing_transactions(mayar_transaction_id)
  WHERE mayar_transaction_id != '';
CREATE UNIQUE INDEX IF NOT EXISTS billing_tx_active_unique
  ON billing_transactions(user_id, kind, tier_slug, billing_period, channel_code, amount_idr)
  WHERE status IN ('creating', 'pending');
CREATE INDEX IF NOT EXISTS billing_tx_user_created
  ON billing_transactions(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS billing_tx_status_updated
  ON billing_transactions(status, updated_at ASC);

CREATE TABLE IF NOT EXISTS subscriptions (
  user_id              INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  tier_slug            TEXT NOT NULL,
  status               TEXT NOT NULL,
  billing_period       TEXT NOT NULL,
  current_period_start INTEGER NOT NULL,
  current_period_end   INTEGER NOT NULL,
  grace_until          INTEGER NOT NULL,
  last_transaction_id  TEXT NOT NULL DEFAULT '',
  updated_at           INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS subscriptions_status_period
  ON subscriptions(status, current_period_end ASC);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  transaction_id    TEXT UNIQUE,
  event_type        TEXT NOT NULL DEFAULT '',
  verified          INTEGER NOT NULL DEFAULT 0,
  status            TEXT NOT NULL,
  attempt_count     INTEGER NOT NULL DEFAULT 0,
  last_error        TEXT NOT NULL DEFAULT '',
  locked_until      INTEGER NOT NULL DEFAULT 0,
  sanitized_payload TEXT NOT NULL DEFAULT '',
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  completed_at      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS webhook_deliveries_created
  ON webhook_deliveries(created_at DESC);
`,
	},
	// → versi 14: multi-provider billing (Mayar V2 + QRIS Mandiri dinamis dengan
	// kode unik & verifikasi manual admin).
	{ddl: `
ALTER TABLE billing_transactions ADD COLUMN provider TEXT NOT NULL DEFAULT 'mayar';
ALTER TABLE billing_transactions ADD COLUMN base_amount_idr INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_transactions ADD COLUMN unique_code INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_transactions ADD COLUMN payer_note TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_transactions ADD COLUMN reviewed_by INTEGER;
ALTER TABLE billing_transactions ADD COLUMN reviewed_at INTEGER NOT NULL DEFAULT 0;

UPDATE billing_transactions
SET base_amount_idr = amount_idr
WHERE base_amount_idr = 0;

DROP INDEX IF EXISTS billing_tx_active_unique;
CREATE UNIQUE INDEX billing_tx_active_unique
  ON billing_transactions(user_id, provider, kind, tier_slug, billing_period, channel_code, base_amount_idr)
  WHERE status IN ('creating', 'pending', 'awaiting_verification');

CREATE UNIQUE INDEX IF NOT EXISTS billing_tx_qris_payable_unique
  ON billing_transactions(amount_idr)
  WHERE provider = 'qris_manual' AND status IN ('creating', 'pending', 'awaiting_verification');
`,
	},
	// → versi 15: indeks pencarian album per scope & owner untuk rekonsiliasi kolaborasi.
	{ddl: `
CREATE INDEX IF NOT EXISTS tracks_album_lookup
  ON tracks(scope, owner_user_id, album COLLATE NOCASE);
`,
	},
	// → versi 16: indeks played_at global untuk agregasi statistik pemutaran admin.
	{ddl: `
CREATE INDEX IF NOT EXISTS play_history_played_at
  ON play_history(played_at DESC);
`,
	},
	// → versi 17: event stream addon server-side (terpisah dari play_history per akun).
	{ddl: `
CREATE TABLE IF NOT EXISTS addon_stream_events (
  id          INTEGER PRIMARY KEY,
  key_id      INTEGER REFERENCES keys(id) ON DELETE SET NULL,
  user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  ip_hash     TEXT NOT NULL,
  track_id    TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  played_at   INTEGER NOT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS addon_stream_events_played_at
  ON addon_stream_events(played_at DESC);
CREATE INDEX IF NOT EXISTS addon_stream_events_dedupe
  ON addon_stream_events(key_id, ip_hash, track_id, played_at DESC);
`,
	},
	// → versi 18: salinan terenkripsi AES-GCM api key untuk fitur salin aman.
	{ddl: `
ALTER TABLE keys ADD COLUMN secret_enc BLOB;
`,
	},
	// → versi 19: pencatatan kepemilikan permanen BYO R2 sekali bayar agar tidak
	// terhapus saat perubahan atau kedaluwarsa tier langganan.
	{ddl: `
ALTER TABLE users ADD COLUMN byo_purchased_at INTEGER NOT NULL DEFAULT 0;
`,
	},
	// → versi 20: pengumuman broadcast admin, status baca/tutup per user, dan langganan Web Push.
	{ddl: `
CREATE TABLE IF NOT EXISTS announcements (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  created_by       INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  title_en         TEXT NOT NULL DEFAULT '',
  title_id         TEXT NOT NULL DEFAULT '',
  body_en          TEXT NOT NULL DEFAULT '',
  body_id          TEXT NOT NULL DEFAULT '',
  severity         TEXT NOT NULL DEFAULT 'info',
  kind             TEXT NOT NULL DEFAULT 'general',
  target_audience  TEXT NOT NULL DEFAULT 'all',
  target_platforms TEXT NOT NULL DEFAULT '["web","android","desktop"]',
  action_label     TEXT NOT NULL DEFAULT '',
  action_url       TEXT NOT NULL DEFAULT '',
  new_server_url   TEXT NOT NULL DEFAULT '',
  pinned           INTEGER NOT NULL DEFAULT 0,
  dismissible      INTEGER NOT NULL DEFAULT 1,
  send_push        INTEGER NOT NULL DEFAULT 0,
  starts_at        INTEGER,
  expires_at       INTEGER,
  published_at     INTEGER
);
CREATE INDEX IF NOT EXISTS announcements_active_idx
  ON announcements(published_at DESC, starts_at, expires_at);

CREATE TABLE IF NOT EXISTS announcement_reads (
  announcement_id INTEGER NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
  user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  read_at         INTEGER NOT NULL DEFAULT 0,
  dismissed_at    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (announcement_id, user_id)
);

CREATE TABLE IF NOT EXISTS web_push_subscriptions (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  endpoint   TEXT NOT NULL UNIQUE,
  p256dh     TEXT NOT NULL,
  auth       TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  last_ok_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS web_push_user_idx ON web_push_subscriptions(user_id);
`,
	},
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
		step := migrations[v]
		if step.fn != nil {
			if err := step.fn(db); err != nil {
				return err
			}
			continue
		}
		if err := apply(db, v+1, step.ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateV10RandomUserIDs mengonversi users.id berurutan (< 100_000_000) menjadi
// ID acak unik 9 digit (100_000_000..999_999_999) beserta seluruh FK terkait
// pada satu koneksi SQLite dengan PRAGMA foreign_keys = OFF di luar transaksi.
func migrateV10RandomUserIDs(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: ambil koneksi migrasi 10: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("store: matikan foreign_keys migrasi 10: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "PRAGMA foreign_keys = ON")
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: mulai transaksi migrasi 10: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `SELECT id FROM users ORDER BY id ASC`)
	if err != nil {
		tx.Rollback()
		return fmt.Errorf("store: baca users.id migrasi 10: %w", err)
	}
	used := make(map[int64]bool)
	var oldIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			tx.Rollback()
			return fmt.Errorf("store: scan users.id migrasi 10: %w", err)
		}
		used[id] = true
		if id > 0 && id < minRandomUserID {
			oldIDs = append(oldIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		tx.Rollback()
		return fmt.Errorf("store: iterasi users.id migrasi 10: %w", err)
	}
	rows.Close()

	type idPair struct{ oldID, newID int64 }
	pairs := make([]idPair, 0, len(oldIDs))
	for _, oldID := range oldIDs {
		var nextID int64
		for attempt := 0; attempt < 64; attempt++ {
			cand, gerr := generateRandomUserID()
			if gerr != nil {
				tx.Rollback()
				return fmt.Errorf("store: buat user id acak migrasi 10: %w", gerr)
			}
			if !used[cand] {
				nextID = cand
				used[cand] = true
				break
			}
		}
		if nextID == 0 {
			tx.Rollback()
			return errors.New("store: gagal memilih user id acak unik pada migrasi 10")
		}
		pairs = append(pairs, idPair{oldID: oldID, newID: nextID})
	}

	if _, err := tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS user_id_remap (
  new_id INTEGER PRIMARY KEY,
  old_id INTEGER NOT NULL UNIQUE
)`); err != nil {
		tx.Rollback()
		return fmt.Errorf("store: buat tabel user_id_remap migrasi 10: %w", err)
	}

	fkUpdates := []string{
		`UPDATE users SET id = ? WHERE id = ?`,
		`UPDATE keys SET user_id = ? WHERE user_id = ?`,
		`UPDATE events SET user_id = ? WHERE user_id = ?`,
		`UPDATE user_storages SET user_id = ? WHERE user_id = ?`,
		`UPDATE tracks SET owner_user_id = ? WHERE owner_user_id = ?`,
		`UPDATE playlists SET user_id = ? WHERE user_id = ?`,
		`UPDATE favorites SET user_id = ? WHERE user_id = ?`,
		`UPDATE play_history SET user_id = ? WHERE user_id = ?`,
		`UPDATE subsonic_tokens SET user_id = ? WHERE user_id = ?`,
		`UPDATE api_tokens SET user_id = ? WHERE user_id = ?`,
		`UPDATE email_verifications SET user_id = ? WHERE user_id = ?`,
	}
	for _, pair := range pairs {
		for _, q := range fkUpdates {
			if _, err := tx.ExecContext(ctx, q, pair.newID, pair.oldID); err != nil {
				tx.Rollback()
				return fmt.Errorf("store: remap user id %d→%d (%s): %w", pair.oldID, pair.newID, q, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO user_id_remap (new_id, old_id) VALUES (?, ?)`,
			pair.newID, pair.oldID,
		); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: catat remap user id %d→%d: %w", pair.oldID, pair.newID, err)
		}
	}

	chkRows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		tx.Rollback()
		return fmt.Errorf("store: foreign_key_check migrasi 10: %w", err)
	}
	if chkRows.Next() {
		var tbl, parent string
		var rowid, fkid int64
		_ = chkRows.Scan(&tbl, &rowid, &parent, &fkid)
		chkRows.Close()
		tx.Rollback()
		return fmt.Errorf("store: integritas FK gagal pada migrasi 10 (table=%s rowid=%d parent=%s)", tbl, rowid, parent)
	}
	chkRows.Close()

	if _, err := tx.ExecContext(ctx, "PRAGMA user_version=10"); err != nil {
		tx.Rollback()
		return fmt.Errorf("store: set user_version=10: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit migrasi 10: %w", err)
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
