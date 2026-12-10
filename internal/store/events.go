package store

import (
	"database/sql"
	"fmt"
	"time"
)

// Event adalah satu baris audit (docs/ARCHITECTURE.md §5). Detail boleh kosong
// (NULL di DB); KeyID/IPHash NULL bila tidak relevan.
type Event struct {
	ID     int64
	At     int64
	Kind   string
	KeyID  *int64
	UserID *int64
	IPHash *string
	Detail *string
}

// LogEvent mencatat event audit tanpa akun pelaku (jalur sistem: importer,
// upstream). Best-effort: kegagalan menulis tidak pernah menggagalkan request
// pemanggil, jadi error-nya sengaja ditelan.
func LogEvent(db *sql.DB, kind string, keyID *int64, ipHash *string, detail string) {
	LogEventUser(db, kind, nil, keyID, ipHash, detail)
}

// LogEventUser mencatat event audit beserta akun yang menyebabkannya, bila
// diketahui. userID nil berarti jalur sistem atau aksi anonim.
func LogEventUser(db *sql.DB, kind string, userID, keyID *int64, ipHash *string, detail string) {
	if db == nil || kind == "" {
		return
	}
	var d any
	if detail != "" {
		d = detail
	}
	// _, _ = ... : audit tidak boleh menjatuhkan jalur permintaan.
	if _, err := db.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), kind, keyID, userID, ipHash, d,
	); err != nil {
		return
	}
}

// RecentEvents mengembalikan event terbaru untuk halaman admin.
func RecentEvents(db *sql.DB, limit int) ([]Event, error) {
	if db == nil {
		return nil, fmt.Errorf("store: RecentEvents: db nil")
	}
	if limit <= 0 {
		limit = 40
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := db.Query(
		`SELECT id, at, kind, key_id, user_id, ip_hash, detail FROM events ORDER BY at DESC, id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: baca events: %w", err)
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		var (
			e      Event
			keyID  sql.NullInt64
			userID sql.NullInt64
			ipHash sql.NullString
			detail sql.NullString
		)
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &keyID, &userID, &ipHash, &detail); err != nil {
			return nil, fmt.Errorf("store: scan events: %w", err)
		}
		if keyID.Valid {
			v := keyID.Int64
			e.KeyID = &v
		}
		if userID.Valid {
			v := userID.Int64
			e.UserID = &v
		}
		if ipHash.Valid {
			v := ipHash.String
			e.IPHash = &v
		}
		if detail.Valid {
			v := detail.String
			e.Detail = &v
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterasi events: %w", err)
	}
	return out, nil
}

// PruneEvents menghapus event yang lebih tua dari before (unix detik) dan
// mengembalikan jumlah baris yang hilang. Dipanggil sekali saat boot: tabel
// events tanpa pembaca dulu tumbuh selamanya (audit §4.5).
func PruneEvents(db *sql.DB, before int64) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("store: PruneEvents: db nil")
	}
	res, err := db.Exec(`DELETE FROM events WHERE at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("store: pangkas events: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: pangkas events: %w", err)
	}
	return n, nil
}
