package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
)

// Prefix dan panjang key: `bks_live_` + 26 karakter base32 huruf kecil dari
// 16 byte acak = 35 karakter. Key lama berprefix `bd_live_` tetap diverifikasi
// lewat sha256 tanpa perubahan skema.
const (
	KeyPrefix       = "bks_live_"
	LegacyKeyPrefix = "bd_live_"
	keyAlphabet     = "abcdefghijklmnopqrstuvwxyz234567"
	keyBytes        = 16
	keyLen          = 26 // ceil(16*8/5)
	hintLen         = 6
	// MaxNoteLen adalah panjang maksimum nama addon yang disimpan.
	MaxNoteLen = 40
	// MinPasswordLen adalah panjang minimum Password Key (§2).
	MinPasswordLen = 8
	// DaySeconds dipakai untuk expires_at = created_at + days * 86400.
	DaySeconds = 86400
	// KeyLimitUnlimited adalah sentinel kolom daily_tracks/daily_mb/slots
	// pada tabel keys agar hanya dimensi tersebut yang tidak dibatasi tanpa
	// mengaktifkan flag unlimited penuh pada key. Nilai NULL tetap berarti
	// mengikuti batas global server.
	KeyLimitUnlimited = -1
	// MaxKeyDays is the upper bound and default validity (in days) for finite
	// addon keys, replacing the removed global admin setting so stale DB values
	// such as 7 days cannot lock deployments out of longer finite keys.
	MaxKeyDays = 30
)

// Error yang bisa dibedakan pemanggil (handler/admin).
var (
	// ErrOverMaxDays: masa berlaku melebihi MaxKeyDays.
	ErrOverMaxDays = errors.New("store: masa berlaku melebihi durasi maksimal")
	// ErrOverMaxTracks: override daily_tracks melebihi kuota_maks_per_key.
	ErrOverMaxTracks = errors.New("store: override daily_tracks melebihi kuota maksimal per key")
	// ErrAuth: kredensial portal salah. Satu-satunya error yang dikembalikan
	// RevokeWithPassword supaya tidak membocorkan bagian mana yang gagal.
	ErrAuth = errors.New("store: autentikasi gagal")
	// ErrNotFound: baris tidak ada.
	ErrNotFound = errors.New("store: key tidak ditemukan")
	// ErrInvalid: nilai input tidak sah (bukan kasus batas khusus).
	ErrInvalid = errors.New("store: nilai tidak valid")
)

// base32Lower adalah base32 RFC 4648 huruf kecil tanpa padding.
var base32Lower = base32.NewEncoding(keyAlphabet).WithPadding(base32.NoPadding)

// Status adalah status turunan sebuah key. Urutannya mengikat: dicabut menang
// atas kedaluwarsa.
type Status string

const (
	Aktif       Status = "aktif"
	Dicabut     Status = "dicabut"
	Kedaluwarsa Status = "kedaluwarsa"
)

// Valid melaporkan apakah s adalah status yang dikenal.
func (s Status) Valid() bool {
	return s == Aktif || s == Dicabut || s == Kedaluwarsa
}

// Key adalah satu baris tabel keys. Hash = sha256 hex dari key mentah; key
// mentahnya sendiri tidak pernah disimpan.
type Key struct {
	ID           int64
	Hash         string
	Hint         string
	Note         string
	PasswordHash *string
	CreatedAt    int64
	ExpiresAt    int64
	RevokedAt    *int64
	Unlimited    bool
	DailyMB      *int
	DailyTracks  *int
	Slots        *int
	IPHash       *string
	// UserID adalah pemilik key (NULL untuk key lama tanpa akun).
	UserID *int64
	// SecretEnc adalah salinan terenkripsi AES-GCM key mentah (opsional, NULL untuk key lama).
	SecretEnc []byte
}

// StatusOf mengembalikan status turunan pada waktu now (unix detik).
func StatusOf(k *Key, now int64) Status {
	switch {
	case k == nil:
		return Kedaluwarsa
	case k.RevokedAt != nil:
		return Dicabut
	case k.ExpiresAt > 0 && k.ExpiresAt <= now:
		return Kedaluwarsa
	default:
		return Aktif
	}
}

// Live melaporkan apakah key masih sah pada waktu now: Aktif (tidak dicabut,
// belum kedaluwarsa). Pemeriksaan ip_hash dilakukan pemanggil lewat MatchesIP.
func Live(k *Key, now int64) bool {
	return StatusOf(k, now) == Aktif
}

// MatchesIP melaporkan apakah key boleh dipakai dari ipHash peminta: key tanpa
// ip_hash bebas, selain itu harus sama persis.
func MatchesIP(k *Key, reqIPHash string) bool {
	if k == nil {
		return false
	}
	if k.IPHash == nil {
		return true
	}
	return *k.IPHash == reqIPHash
}

// Credential adalah hasil pembuatan key. Plain hanya ada di sini — begitu
// fungsi selesai, key mentah tidak bisa diambil lagi dari database.
type Credential struct {
	ID        int64
	Plain     string
	Hint      string
	CreatedAt int64
	ExpiresAt int64
	Unlimited bool
}

// keysVersion bertambah setiap baris tabel keys berubah (buat, ubah, cabut,
// pulihkan, hapus, cabut semua). Pembaca yang meng-cache hasil FindByKey
// membandingkan nomor ini dengan snapshot terakhirnya; beda berarti cache
// basi.
var keysVersion atomic.Uint64

// KeysVersion adalah nomor generasi tabel keys saat ini. Naik monoton; tidak
// pernah kembali ke nilai lama selama proses hidup.
func KeysVersion() uint64 { return keysVersion.Load() }

// bumpKeysVersion dipanggil setelah setiap perubahan tabel keys yang berhasil.
func bumpKeysVersion() { keysVersion.Add(1) }

// InvalidateKeys memberi tahu pembaca cache bahwa tabel keys berubah lewat
// jalur di luar API paket ini (mis. UPDATE manual saat operasi/migrasi, atau
// test yang menulis ip_hash langsung). Semua fungsi tulis store sudah
// menaikkan versi sendiri; ini hanya untuk penulis out-of-band.
func InvalidateKeys() { bumpKeysVersion() }

// CreateOpts adalah input CreateKey. Days=0 berarti pakai durasi_maksimal_key;
// Password kosong berarti key admin (password_hash NULL).
type CreateOpts struct {
	Note        string
	Days        int
	Password    string
	Unlimited   bool
	DailyMB     *int
	DailyTracks *int
	Slots       *int
	// UserID menautkan key baru ke akun pemiliknya (nil = key tanpa pemilik).
	UserID *int64
	// NeverExpire sets expires_at = 0 so the addon key remains valid until revoked.
	NeverExpire bool
}

// ListOpts adalah filter daftar key untuk tabel admin.
type ListOpts struct {
	Query  string // cocok hint/note, case-insensitive
	Status Status // "" = semua
	Sort   string // terbaru|terlama|nama
	Limit  int
	Offset int
}

// KeyPatch adalah perubahan parsial. Field nil = tidak diubah. Untuk override
// numerik, nilai 0 berarti "hapus override" (NULL = ikut global).
type KeyPatch struct {
	Note        *string
	Status      *Status
	Days        *int
	NeverExpire *bool
	Unlimited   *bool
	DailyMB     *int
	DailyTracks *int
	Slots       *int
}

// NewKey membuat key mentah baru beserta hint 6 karakter setelah prefix.
func NewKey() (plain, hint string, err error) {
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("store: baca byte acak: %w", err)
	}
	plain = KeyPrefix + base32Lower.EncodeToString(raw)
	if len(plain) != len(KeyPrefix)+keyLen {
		// 16 byte → 26 karakter base32 tanpa padding; jaga invarian format.
		return "", "", fmt.Errorf("store: panjang key %d, mau %d", len(plain), len(KeyPrefix)+keyLen)
	}
	return plain, plain[len(KeyPrefix) : len(KeyPrefix)+hintLen], nil
}

// HashKey mengembalikan sha256 hex dari key mentah — bentuk yang disimpan.
func HashKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// CreateKey menerbitkan key baru. Durasi wajib 1..MaxKeyDays dan
// expires_at dihitung dari created_at, bukan dari waktu ubah.
func CreateKey(db *sql.DB, opts CreateOpts) (*Credential, error) {
	if db == nil {
		return nil, errors.New("store: CreateKey: db nil")
	}
	settings, err := loadSettings(db)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	var expires int64
	if !opts.NeverExpire {
		days := opts.Days
		switch {
		case days == 0:
			days = MaxKeyDays
		case days < 1:
			return nil, fmt.Errorf("%w: days harus >= 1 (didapat %d)", ErrInvalid, days)
		case days > MaxKeyDays:
			return nil, fmt.Errorf("%w: %d > %d", ErrOverMaxDays, days, MaxKeyDays)
		}
		expires = now + int64(days)*DaySeconds
	}

	if opts.DailyMB != nil && *opts.DailyMB != KeyLimitUnlimited && *opts.DailyMB < 1 {
		return nil, fmt.Errorf("%w: daily_mb harus >= 1", ErrInvalid)
	}
	if opts.Slots != nil && *opts.Slots != KeyLimitUnlimited && *opts.Slots < 1 {
		return nil, fmt.Errorf("%w: slots harus >= 1", ErrInvalid)
	}
	if opts.DailyTracks != nil && *opts.DailyTracks != KeyLimitUnlimited {
		if *opts.DailyTracks < 1 {
			return nil, fmt.Errorf("%w: daily_tracks harus >= 1", ErrInvalid)
		}
		if *opts.DailyTracks > settings.KuotaMaksPerKey {
			return nil, fmt.Errorf("%w: %d > %d", ErrOverMaxTracks, *opts.DailyTracks, settings.KuotaMaksPerKey)
		}
	}

	var passwordHash *string
	if opts.Password != "" {
		if utf8.RuneCountInString(opts.Password) < MinPasswordLen {
			return nil, fmt.Errorf("%w: kata sandi minimal %d karakter", ErrInvalid, MinPasswordLen)
		}
		h, err := auth.HashPassword(opts.Password)
		if err != nil {
			return nil, err
		}
		passwordHash = &h
	}

	plain, hint, err := NewKey()
	if err != nil {
		return nil, err
	}
	note := truncateNote(opts.Note)

	res, err := db.Exec(
		`INSERT INTO keys (hash, hint, password_hash, note, created_at, expires_at, unlimited, daily_mb, daily_tracks, slots, user_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		HashKey(plain), hint, passwordHash, note, now, expires, boolInt(opts.Unlimited),
		nullableInt(opts.DailyMB), nullableInt(opts.DailyTracks), nullableInt(opts.Slots),
		opts.UserID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: simpan key: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("store: id key baru: %w", err)
	}

	detail := note
	if detail == "" {
		detail = hint
	}
	LogEventUser(db, "create", opts.UserID, &id, nil, detail)
	bumpKeysVersion()

	return &Credential{
		ID:        id,
		Plain:     plain,
		Hint:      hint,
		CreatedAt: now,
		ExpiresAt: expires,
		Unlimited: opts.Unlimited,
	}, nil
}

// FindByKey mencari key lewat sha256-nya. Key mentah tidak pernah dipakai
// sebagai kunci pencarian di SQL.
func FindByKey(db *sql.DB, plain string) (*Key, error) {
	if db == nil {
		return nil, errors.New("store: FindByKey: db nil")
	}
	if strings.TrimSpace(plain) == "" {
		return nil, ErrNotFound
	}
	row := db.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE hash = ?`, HashKey(plain))
	k, err := scanKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari key: %w", err)
	}
	return k, nil
}

// FindByID mencari key lewat id (dipakai admin).
func FindByID(db *sql.DB, id int64) (*Key, error) {
	if db == nil {
		return nil, errors.New("store: FindByID: db nil")
	}
	row := db.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE id = ?`, id)
	k, err := scanKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari key #%d: %w", id, err)
	}
	return k, nil
}

// ActiveKeyWhere matches keys that have not been revoked and have not expired (expires_at = 0 means never expire).
const ActiveKeyWhere = "revoked_at IS NULL AND (expires_at = 0 OR expires_at > ?)"

// ListKeys mengembalikan satu halaman key plus total baris yang cocok filter
// (untuk pager).
func ListKeys(db *sql.DB, opts ListOpts) ([]*Key, int, error) {
	if db == nil {
		return nil, 0, errors.New("store: ListKeys: db nil")
	}

	now := time.Now().Unix()
	var where []string
	var args []any
	switch opts.Status {
	case "":
	case Aktif:
		where = append(where, ActiveKeyWhere)
		args = append(args, now)
	case Dicabut:
		where = append(where, "revoked_at IS NOT NULL")
	case Kedaluwarsa:
		where = append(where, "revoked_at IS NULL AND expires_at > 0 AND expires_at <= ?")
		args = append(args, now)
	default:
		return nil, 0, fmt.Errorf("%w: status %q", ErrInvalid, opts.Status)
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		pattern := "%" + q + "%"
		where = append(where, "(hint LIKE ? OR COALESCE(note, '') LIKE ?)")
		args = append(args, pattern, pattern)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM keys`+cond, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: hitung key: %w", err)
	}

	order := " ORDER BY created_at DESC, id DESC"
	switch opts.Sort {
	case "", "terbaru":
	case "terlama":
		order = " ORDER BY created_at ASC, id ASC"
	case "nama":
		order = " ORDER BY COALESCE(note, '') COLLATE NOCASE ASC, created_at DESC, id DESC"
	default:
		return nil, 0, fmt.Errorf("%w: sort %q", ErrInvalid, opts.Sort)
	}

	limit := opts.Limit
	switch {
	case limit <= 0:
		limit = 200
	case limit > 1000:
		limit = 1000
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := db.Query(
		`SELECT `+keyColumns+` FROM keys`+cond+order+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("store: daftar key: %w", err)
	}
	defer rows.Close()

	out := make([]*Key, 0, limit)
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: scan key: %w", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: iterasi key: %w", err)
	}
	return out, total, nil
}

// RevokeByID mencabut key (soft: set revoked_at). Idempoten untuk key yang
// sudah dicabut; ErrNotFound bila id tidak ada.
func RevokeByID(db *sql.DB, id int64) error {
	return RevokeByIDAs(db, id, nil)
}

// RevokeByIDAs mencabut key atas nama akun tertentu. userID nil berarti aksi
// jalur admin/sistem. Pemanggil yang punya sesi (panel member) wajib mengisi
// userID supaya audit bisa menjawab "siapa".
func RevokeByIDAs(db *sql.DB, id int64, userID *int64) error {
	if db == nil {
		return errors.New("store: RevokeByID: db nil")
	}
	now := time.Now().Unix()
	res, err := db.Exec(`UPDATE keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now, id)
	if err != nil {
		return fmt.Errorf("store: cabut key #%d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: cabut key #%d: %w", id, err)
	}
	if n == 0 {
		if _, err := FindByID(db, id); err != nil {
			return err
		}
		return nil // sudah dicabut
	}
	// Detail hanya menyebut pelaku bila pelakunya tidak muncul sebagai
	// events.user_id (jalur admin tanpa sesi). "mandiri" dulu bocor ke UI
	// sebagai jargon; sekarang username pelaku yang tampil.
	detail := "oleh admin"
	if userID != nil {
		detail = ""
	}
	LogEventUser(db, "revoke", userID, &id, nil, detail)
	bumpKeysVersion()
	return nil
}

// RestoreByID membatalkan pencabutan (revoked_at = NULL). ErrNotFound bila id
// tidak ada.
func RestoreByID(db *sql.DB, id int64) error {
	if db == nil {
		return errors.New("store: RestoreByID: db nil")
	}
	res, err := db.Exec(`UPDATE keys SET revoked_at = NULL WHERE id = ? AND revoked_at IS NOT NULL`, id)
	if err != nil {
		return fmt.Errorf("store: pulihkan key #%d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: pulihkan key #%d: %w", id, err)
	}
	if n == 0 {
		if _, err := FindByID(db, id); err != nil {
			return err
		}
		return nil // memang belum dicabut
	}
	LogEvent(db, "restore", &id, nil, "admin")
	bumpKeysVersion()
	return nil
}

// DeleteByID menghapus permanen: baris usage dan baris key hilang dalam satu
// transaksi. ErrNotFound bila id tidak ada.
func DeleteByID(db *sql.DB, id int64) error {
	return DeleteByIDAs(db, id, nil)
}

// DeleteByIDAs removes a key and its daily usage rows while recording the acting user in the audit log.
func DeleteByIDAs(db *sql.DB, id int64, actorUserID *int64) error {
	if db == nil {
		return errors.New("store: DeleteByID: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: hapus key #%d: %w", id, err)
	}
	defer tx.Rollback()

	var note string
	err = tx.QueryRow(`SELECT COALESCE(note, '') FROM keys WHERE id = ?`, id).Scan(&note)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: hapus key #%d: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM usage WHERE key_id = ?`, id); err != nil {
		return fmt.Errorf("store: hapus usage key #%d: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM keys WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: hapus key #%d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit hapus key #%d: %w", id, err)
	}
	detail := fmt.Sprintf("key #%d dihapus permanen", id)
	if strings.TrimSpace(note) != "" {
		detail = fmt.Sprintf("key #%d (%s) dihapus permanen", id, strings.TrimSpace(note))
	}
	LogEventUser(db, "delete", actorUserID, nil, nil, detail)
	bumpKeysVersion()
	return nil
}

// RevokeAll mencabut semua key yang belum dicabut, dan mengembalikan jumlahnya.
func RevokeAll(db *sql.DB) (int64, error) {
	if db == nil {
		return 0, errors.New("store: RevokeAll: db nil")
	}
	now := time.Now().Unix()
	res, err := db.Exec(`UPDATE keys SET revoked_at = ? WHERE revoked_at IS NULL`, now)
	if err != nil {
		return 0, fmt.Errorf("store: cabut semua key: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: cabut semua key: %w", err)
	}
	LogEvent(db, "revoke_all", nil, nil, fmt.Sprintf("%d key dicabut", n))
	bumpKeysVersion()
	return n, nil
}

// UpdateKey menerapkan patch parsial. days divalidasi seperti Create dan
// expires_at tetap dihitung dari created_at. Status memakai revoked_at.
func UpdateKey(db *sql.DB, id int64, patch KeyPatch) error {
	if db == nil {
		return errors.New("store: UpdateKey: db nil")
	}
	k, err := FindByID(db, id)
	if err != nil {
		return err
	}
	settings, err := loadSettings(db)
	if err != nil {
		return err
	}

	var (
		sets       []string
		args       []any
		cols       []string
		statusKind string
	)

	if patch.Note != nil {
		sets = append(sets, "note = ?")
		args = append(args, truncateNote(*patch.Note))
		cols = append(cols, "note")
	}
	if patch.Status != nil {
		if !patch.Status.Valid() {
			return fmt.Errorf("%w: status %q", ErrInvalid, *patch.Status)
		}
		switch *patch.Status {
		case Dicabut:
			if k.RevokedAt == nil {
				sets = append(sets, "revoked_at = ?")
				args = append(args, time.Now().Unix())
				cols = append(cols, "revoked_at")
				statusKind = "revoke"
			}
		case Aktif:
			if k.RevokedAt != nil {
				sets = append(sets, "revoked_at = NULL")
				cols = append(cols, "revoked_at")
				statusKind = "restore"
			}
		case Kedaluwarsa:
			return fmt.Errorf("%w: status kedaluwarsa adalah turunan, bukan setelan", ErrInvalid)
		}
	}
	if patch.NeverExpire != nil && *patch.NeverExpire {
		sets = append(sets, "expires_at = 0")
		cols = append(cols, "expires_at")
	} else if patch.Days != nil && (k.ExpiresAt != 0 || (patch.NeverExpire != nil && !*patch.NeverExpire)) {
		days := *patch.Days
		switch {
		case days < 1:
			return fmt.Errorf("%w: days harus >= 1 (didapat %d)", ErrInvalid, days)
		case days > MaxKeyDays:
			return fmt.Errorf("%w: %d > %d", ErrOverMaxDays, days, MaxKeyDays)
		}
		sets = append(sets, "expires_at = ?")
		args = append(args, k.CreatedAt+int64(days)*DaySeconds)
		cols = append(cols, "expires_at")
	}
	if patch.Unlimited != nil {
		sets = append(sets, "unlimited = ?")
		args = append(args, boolInt(*patch.Unlimited))
		cols = append(cols, "unlimited")
	}
	if patch.DailyMB != nil {
		if *patch.DailyMB < 0 {
			return fmt.Errorf("%w: daily_mb tidak boleh negatif", ErrInvalid)
		}
		sets = append(sets, "daily_mb = ?")
		args = append(args, nullableInt(patch.DailyMB))
		cols = append(cols, "daily_mb")
	}
	if patch.DailyTracks != nil {
		v := *patch.DailyTracks
		if v < 0 {
			return fmt.Errorf("%w: daily_tracks tidak boleh negatif", ErrInvalid)
		}
		if v > settings.KuotaMaksPerKey {
			return fmt.Errorf("%w: %d > %d", ErrOverMaxTracks, v, settings.KuotaMaksPerKey)
		}
		sets = append(sets, "daily_tracks = ?")
		args = append(args, nullableInt(patch.DailyTracks))
		cols = append(cols, "daily_tracks")
	}
	if patch.Slots != nil {
		if *patch.Slots < 0 {
			return fmt.Errorf("%w: slots tidak boleh negatif", ErrInvalid)
		}
		sets = append(sets, "slots = ?")
		args = append(args, nullableInt(patch.Slots))
		cols = append(cols, "slots")
	}

	if len(sets) == 0 {
		return nil // tidak ada perubahan
	}

	args = append(args, id)
	if _, err := db.Exec(`UPDATE keys SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return fmt.Errorf("store: ubah key #%d: %w", id, err)
	}

	kind := "update"
	detail := strings.Join(cols, ",")
	if statusKind != "" {
		kind = statusKind
		detail = "admin"
	}
	LogEvent(db, kind, &id, nil, detail)
	bumpKeysVersion()
	return nil
}

// RevokeWithPassword mencabut key lewat portal. Semua kegagalan kredensial
// mengembalikan ErrAuth yang sama supaya pemanggil tidak membocorkan apakah
// key ada, punya password, atau passwordnya salah. Key yang sudah dicabut →
// sukses idempoten selama password benar.
func RevokeWithPassword(db *sql.DB, plain, password string) error {
	if db == nil {
		return errors.New("store: RevokeWithPassword: db nil")
	}
	k, err := FindByKey(db, plain)
	if err != nil {
		return ErrAuth
	}
	if k.PasswordHash == nil || password == "" {
		return ErrAuth
	}
	if !auth.VerifyPassword(*k.PasswordHash, password) {
		return ErrAuth
	}
	if k.RevokedAt != nil {
		return nil
	}
	if _, err := db.Exec(`UPDATE keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		time.Now().Unix(), k.ID); err != nil {
		return fmt.Errorf("store: cabut key portal: %w", err)
	}
	LogEvent(db, "revoke_portal", &k.ID, nil, "portal")
	bumpKeysVersion()
	return nil
}

// SetKeySecret stores the encrypted raw key copy for copy-on-demand retrieval.
func SetKeySecret(db *sql.DB, id int64, enc []byte) error {
	if db == nil {
		return errors.New("store: SetKeySecret: db nil")
	}
	res, err := db.Exec(`UPDATE keys SET secret_enc = ? WHERE id = ?`, enc, id)
	if err != nil {
		return fmt.Errorf("store: simpan secret key #%d: %w", id, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	bumpKeysVersion()
	return nil
}

// keyColumns adalah daftar kolom yang selalu discan ke Key, berurutan.
const keyColumns = `id, hash, hint, password_hash, note, created_at, expires_at, revoked_at, unlimited, daily_mb, daily_tracks, slots, ip_hash, user_id, secret_enc`

// scanner adalah *sql.Row atau *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// scanKey memetakan satu baris keys ke Key.
func scanKey(s scanner) (*Key, error) {
	var (
		k           Key
		password    sql.NullString
		note        sql.NullString
		revoked     sql.NullInt64
		unlimited   int64
		dailyMB     sql.NullInt64
		dailyTracks sql.NullInt64
		slots       sql.NullInt64
		ipHash      sql.NullString
		userID      sql.NullInt64
		secretEnc   []byte
	)
	if err := s.Scan(
		&k.ID, &k.Hash, &k.Hint, &password, &note,
		&k.CreatedAt, &k.ExpiresAt, &revoked, &unlimited,
		&dailyMB, &dailyTracks, &slots, &ipHash, &userID, &secretEnc,
	); err != nil {
		return nil, err
	}
	if password.Valid {
		v := password.String
		k.PasswordHash = &v
	}
	if note.Valid {
		k.Note = note.String
	}
	if revoked.Valid {
		v := revoked.Int64
		k.RevokedAt = &v
	}
	k.Unlimited = unlimited != 0
	if dailyMB.Valid {
		v := int(dailyMB.Int64)
		k.DailyMB = &v
	}
	if dailyTracks.Valid {
		v := int(dailyTracks.Int64)
		k.DailyTracks = &v
	}
	if slots.Valid {
		v := int(slots.Int64)
		k.Slots = &v
	}
	if ipHash.Valid {
		v := ipHash.String
		k.IPHash = &v
	}
	if userID.Valid {
		v := userID.Int64
		k.UserID = &v
	}
	if len(secretEnc) > 0 {
		k.SecretEnc = secretEnc
	}
	return &k, nil
}

// truncateNote memotong nama addon ke MaxNoteLen karakter (bukan byte).
func truncateNote(note string) string {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) <= MaxNoteLen {
		return note
	}
	runes := []rune(note)
	return string(runes[:MaxNoteLen])
}

// boolInt mengubah bool menjadi 0/1 untuk kolom INTEGER SQLite.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullableInt mengubah *int menjadi nilai SQL: 0 = NULL (ikut global, §7.3).
func nullableInt(p *int) any {
	if p == nil || *p == 0 {
		return nil
	}
	return *p
}
