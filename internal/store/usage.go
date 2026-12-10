package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/config"
)

// DayUsage adalah satu titik pada grafik 7 hari: total distinct track yang
// dibooking pada satu hari WIB.
type DayUsage struct {
	Day    string
	Tracks int64
}

// IPUsage adalah satu baris usage_ip, dipakai panel "IP paling aktif".
type IPUsage struct {
	Day    string
	IPHash string
	Tracks int64
	Bytes  int64
}

// checkDay menolak day kosong. Semua hari berasal dari config.WIBDay sehingga
// tidak pernah ada query yang memakai date('now') SQLite (docs/ARCHITECTURE.md
// §2, §5).
func checkDay(day string) (string, error) {
	d := strings.TrimSpace(day)
	if d == "" {
		return "", fmt.Errorf("%w: day kosong", ErrInvalid)
	}
	return d, nil
}

// UsageToday mengembalikan byte dan distinct track satu key pada satu hari.
// Baris yang belum ada = 0,0 tanpa error.
func UsageToday(db *sql.DB, keyID int64, day string) (bytes, tracks int64, err error) {
	if db == nil {
		return 0, 0, errors.New("store: UsageToday: db nil")
	}
	d, err := checkDay(day)
	if err != nil {
		return 0, 0, err
	}
	row := db.QueryRow(`SELECT bytes, tracks FROM usage WHERE key_id = ? AND day = ?`, keyID, d)
	switch err := row.Scan(&bytes, &tracks); {
	case errors.Is(err, sql.ErrNoRows):
		return 0, 0, nil
	case err != nil:
		return 0, 0, fmt.Errorf("store: baca usage key #%d %s: %w", keyID, d, err)
	}
	return bytes, tracks, nil
}

// UsageIPToday mengembalikan byte dan distinct track satu ip_hash pada satu
// hari. Baris yang belum ada = 0,0 tanpa error.
func UsageIPToday(db *sql.DB, day, ipHash string) (bytes, tracks int64, err error) {
	if db == nil {
		return 0, 0, errors.New("store: UsageIPToday: db nil")
	}
	d, err := checkDay(day)
	if err != nil {
		return 0, 0, err
	}
	row := db.QueryRow(`SELECT bytes, tracks FROM usage_ip WHERE day = ? AND ip_hash = ?`, d, ipHash)
	switch err := row.Scan(&bytes, &tracks); {
	case errors.Is(err, sql.ErrNoRows):
		return 0, 0, nil
	case err != nil:
		return 0, 0, fmt.Errorf("store: baca usage_ip %s %s: %w", d, ipHash, err)
	}
	return bytes, tracks, nil
}

// UsageTodayForUser menjumlahkan pemakaian hari ini untuk seluruh key milik
// satu akun (dipakai ringkasan /saya). Key lama tanpa user_id tidak ikut
// dihitung: baris itu bukan milik siapa pun di panel member (§6.1).
func UsageTodayForUser(db *sql.DB, userID int64, day string) (bytes, tracks int64, err error) {
	if db == nil {
		return 0, 0, errors.New("store: UsageTodayForUser: db nil")
	}
	d, err := checkDay(day)
	if err != nil {
		return 0, 0, err
	}
	row := db.QueryRow(
		`SELECT COALESCE(SUM(u.bytes), 0), COALESCE(SUM(u.tracks), 0)
		   FROM usage u JOIN keys k ON k.id = u.key_id
		  WHERE k.user_id = ? AND u.day = ?`, userID, d,
	)
	if err := row.Scan(&bytes, &tracks); err != nil {
		return 0, 0, fmt.Errorf("store: baca usage user #%d %s: %w", userID, d, err)
	}
	return bytes, tracks, nil
}

// AddUsage menambah byte/track satu key pada satu hari (UPSERT). Dipakai
// flusher limits untuk menulis delta, jadi nilainya selalu penambahan.
func AddUsage(db *sql.DB, keyID int64, day string, bytes, tracks int64) error {
	if db == nil {
		return errors.New("store: AddUsage: db nil")
	}
	d, err := checkDay(day)
	if err != nil {
		return err
	}
	if bytes < 0 || tracks < 0 {
		return fmt.Errorf("%w: delta usage negatif (bytes=%d tracks=%d)", ErrInvalid, bytes, tracks)
	}
	if bytes == 0 && tracks == 0 {
		return nil
	}
	if _, err := db.Exec(
		`INSERT INTO usage (key_id, day, bytes, tracks) VALUES (?, ?, ?, ?)
		 ON CONFLICT(key_id, day) DO UPDATE SET
		   bytes  = bytes  + excluded.bytes,
		   tracks = tracks + excluded.tracks`,
		keyID, d, bytes, tracks,
	); err != nil {
		return fmt.Errorf("store: tambah usage key #%d %s: %w", keyID, d, err)
	}
	return nil
}

// AddUsageIP menambah byte/track satu ip_hash pada satu hari (UPSERT). Total
// byte baris-baris inilah budget server (§7.2): key unlimited tidak pernah
// menulis ke sini.
func AddUsageIP(db *sql.DB, day, ipHash string, bytes, tracks int64) error {
	if db == nil {
		return errors.New("store: AddUsageIP: db nil")
	}
	d, err := checkDay(day)
	if err != nil {
		return err
	}
	if ipHash == "" {
		return fmt.Errorf("%w: ip_hash kosong", ErrInvalid)
	}
	if bytes < 0 || tracks < 0 {
		return fmt.Errorf("%w: delta usage_ip negatif (bytes=%d tracks=%d)", ErrInvalid, bytes, tracks)
	}
	if bytes == 0 && tracks == 0 {
		return nil
	}
	if _, err := db.Exec(
		`INSERT INTO usage_ip (day, ip_hash, tracks, bytes) VALUES (?, ?, ?, ?)
		 ON CONFLICT(day, ip_hash) DO UPDATE SET
		   tracks = tracks + excluded.tracks,
		   bytes  = bytes  + excluded.bytes`,
		d, ipHash, tracks, bytes,
	); err != nil {
		return fmt.Errorf("store: tambah usage_ip %s %s: %w", d, ipHash, err)
	}
	return nil
}

// UsageSeries mengembalikan total track per hari untuk `days` hari terakhir
// (termasuk hari ini), urut naik. Hari tanpa baris diisi 0 supaya sumbu grafik
// tetap utuh. Sumbernya usage_ip.tracks: key unlimited memang tidak ikut.
//
// Error database tidak menggagalkan grafik: hasilnya deret nol. Konsol hanya
// butuh angka, dan deret kosong lebih jujur daripada halaman error.
func UsageSeries(db *sql.DB, days int, now time.Time) []DayUsage {
	if days <= 0 {
		return nil
	}
	if days > 366 {
		days = 366
	}
	out := make([]DayUsage, 0, days)
	lt := now.In(config.WIB)
	start := lt.AddDate(0, 0, -(days - 1))
	for i := 0; i < days; i++ {
		out = append(out, DayUsage{Day: config.WIBDay(start.AddDate(0, 0, i))})
	}
	if db == nil {
		return out
	}

	from, to := out[0].Day, out[len(out)-1].Day
	rows, err := db.Query(
		`SELECT day, SUM(tracks) FROM usage_ip WHERE day >= ? AND day <= ? GROUP BY day`,
		from, to,
	)
	if err != nil {
		return out
	}
	defer rows.Close()

	byDay := make(map[string]int64, days)
	for rows.Next() {
		var (
			day    string
			tracks sql.NullInt64
		)
		if err := rows.Scan(&day, &tracks); err != nil {
			return out
		}
		byDay[day] = tracks.Int64
	}
	if rows.Err() != nil {
		return out
	}
	for i := range out {
		if v, ok := byDay[out[i].Day]; ok {
			out[i].Tracks = v
		}
	}
	return out
}

// TopIPs mengembalikan `limit` ip_hash paling aktif pada satu hari, urut
// distinct track terbesar (byte sebagai pemecah seri).
func TopIPs(db *sql.DB, day string, limit int) []IPUsage {
	switch {
	case limit <= 0:
		limit = 10
	case limit > 100:
		limit = 100
	}
	if db == nil {
		return nil
	}
	d, err := checkDay(day)
	if err != nil {
		return nil
	}
	rows, err := db.Query(
		`SELECT day, ip_hash, tracks, bytes FROM usage_ip
		 WHERE day = ? ORDER BY tracks DESC, bytes DESC, ip_hash ASC LIMIT ?`,
		d, limit,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := make([]IPUsage, 0, limit)
	for rows.Next() {
		var u IPUsage
		if err := rows.Scan(&u.Day, &u.IPHash, &u.Tracks, &u.Bytes); err != nil {
			return out
		}
		out = append(out, u)
	}
	if rows.Err() != nil {
		return out
	}
	return out
}

// GlobalBytes mengembalikan total byte yang disajikan pada satu hari. Ini
// angka yang dibandingkan dengan budget_harian (§7.2).
func GlobalBytes(db *sql.DB, day string) int64 {
	if db == nil {
		return 0
	}
	d, err := checkDay(day)
	if err != nil {
		return 0
	}
	var total int64
	if err := db.QueryRow(`SELECT COALESCE(SUM(bytes), 0) FROM usage_ip WHERE day = ?`, d).Scan(&total); err != nil {
		return 0
	}
	return total
}
