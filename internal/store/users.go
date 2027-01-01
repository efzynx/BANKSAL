package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
)

const (
	// minRandomUserID & maxRandomUserID menghasilkan ID acak unik 9 digit positif
	// yang aman untuk JSON/JavaScript (< 2^53) dan SQLite/Go/Rust/Kotlin int64.
	minRandomUserID int64 = 100_000_000
	maxRandomUserID int64 = 999_999_999
)

func generateRandomUserID() (int64, error) {
	span := big.NewInt(maxRandomUserID - minRandomUserID + 1)
	n, err := rand.Int(rand.Reader, span)
	if err != nil {
		return 0, err
	}
	return minRandomUserID + n.Int64(), nil
}

// Akun operator. Satu akun = satu orang; key
// miliknya ditautkan lewat keys.user_id.
const (
	// MaxUsernameLen adalah panjang maksimum username dalam karakter.
	MaxUsernameLen = 32
	// MaxDisplayLen adalah panjang maksimum nama tampilan dalam karakter.
	MaxDisplayLen = 60
)

// Role adalah peran akun. Owner boleh mengelola user lain; member hanya
// mengelola key miliknya sendiri.
type Role string

const (
	// RoleOwner adalah pemilik instance (satu-satunya yang boleh masuk /admin).
	RoleOwner Role = "owner"
	// RoleMember adalah anggota keluarga: punya key sendiri, tanpa akses admin.
	RoleMember Role = "member"
)

// Valid melaporkan apakah r adalah peran yang dikenal.
func (r Role) Valid() bool { return r == RoleOwner || r == RoleMember }

// Error khusus user. Dipisah dari ErrNotFound (yang berarti key tidak ada)
// supaya handler bisa memetakan 404 vs 409 tanpa menebak dari teks.
var (
	// ErrUserNotFound: baris users tidak ada.
	ErrUserNotFound = errors.New("store: user tidak ditemukan")
	// ErrUserExists: username sudah dipakai (termasuk beda kapitalisasi).
	ErrUserExists = errors.New("store: username sudah dipakai")
)

// Tier adalah tingkat kuota penyimpanan Vault Pribadi milik akun.
type Tier string

const (
	TierFree Tier = "free"
	TierPro  Tier = "pro"
	// TierPremium menggantikan nama lama vvip (migrasi v8).
	TierPremium Tier = "premium"
	// TierVVIP adalah alias lama untuk kompatibilitas kode internal.
	TierVVIP Tier = TierPremium

	// DefaultFreeQuotaBytes adalah kuota bawaan akun gratis (1 GiB).
	DefaultFreeQuotaBytes int64 = 1 << 30
)

// Valid melaporkan apakah t adalah nama tier yang valid secara sintaks.
// Validasi keberadaan slug di tabel `tiers` dilakukan lewat TierBySlug / UpdateUserQuota.
func (t Tier) Valid() bool {
	return IsValidTierSlug(string(t))
}

// User adalah satu baris tabel users. PasswordHash adalah PHC argon2id dari
// internal/auth; kata sandi mentahnya tidak pernah disimpan.
type User struct {
	ID                int64
	Username          string
	DisplayName       string
	PasswordHash      string
	Role              Role
	Tier              Tier
	TierSource        string // "manual" | "subscription"
	Bio               string
	Email             string
	EmailVerifiedAt   int64
	PendingEmail      string
	AvatarUpdatedAt   int64
	StorageQuotaBytes int64
	StorageUsedBytes  int64
	BYOStorageEnabled bool
	BYOExpiresAt      *int64
	BYOPurchasedAt    int64
	CreatedAt         int64
	DisabledAt        *int64
	LastLoginAt       *int64
}

// BYOActive melaporkan apakah akun berhak memakai BYO R2 pada waktu nowUnix.
// Akun owner dan pembeli BYO R2 permanen selalu memiliki akses BYO R2 aktif.
func (u *User) BYOActive(nowUnix int64) bool {
	if u == nil {
		return false
	}
	if u.IsOwner() {
		return true
	}
	if u.BYOPurchasedAt > 0 {
		return true
	}
	if !u.BYOStorageEnabled {
		return false
	}
	if u.BYOExpiresAt != nil && *u.BYOExpiresAt <= nowUnix {
		return false
	}
	return true
}

// BYOSource melaporkan asal hak akses BYO R2 aktif:
// "owner" | "lifetime" | "tier" | "manual" | "none".
func (u *User) BYOSource(tierBYOEnabled bool, nowUnix int64) string {
	if u == nil {
		return "none"
	}
	if u.IsOwner() {
		return "owner"
	}
	if u.BYOPurchasedAt > 0 {
		return "lifetime"
	}
	if !u.BYOActive(nowUnix) {
		return "none"
	}
	if tierBYOEnabled {
		return "tier"
	}
	return "manual"
}

// UserKeySyncLimits adalah batas numerik template tier yang disinkronkan secara
// atomik ke seluruh API key aktif (belum dicabut & belum kedaluwarsa) milik member.
// Nilai nil berarti mengikuti batas global server (SQL NULL).
type UserKeySyncLimits struct {
	DailyTracks *int
	DailyMB     *int
	Slots       *int
	NowUnix     int64
}

// UserQuotaPatch adalah perubahan parsial kuota, tier, dan hak BYO oleh admin.
type UserQuotaPatch struct {
	Tier              *Tier
	TierSource        *string // bila nil & Tier != nil, diset ke "manual"
	StorageQuotaBytes *int64
	BYOStorageEnabled *bool
	BYOExpiresAt      **int64 // nil = tidak diubah, pointer ke nil = hapus kedaluwarsa
	BYOPurchasedAt    *int64  // opsional override langsung; saat BYOStorageEnabled=false otomatis direset ke 0
	SyncActiveKeys    *UserKeySyncLimits
}

// Active melaporkan apakah akun boleh login (belum dinonaktifkan).
func (u *User) Active() bool { return u != nil && u.DisabledAt == nil }

// IsOwner melaporkan apakah akun berperan owner.
func (u *User) IsOwner() bool { return u != nil && u.Role == RoleOwner }

// CreateUserInput adalah input CreateUser. Role kosong berarti member;
// DisplayName kosong berarti memakai username; Tier kosong berarti TierFree;
// StorageQuotaBytes nil memakai DefaultFreeQuotaBytes; BYOStorageEnabled nil memakai false.
type CreateUserInput struct {
	Username          string
	DisplayName       string
	Password          string
	Role              Role
	Tier              Tier
	StorageQuotaBytes *int64
	BYOStorageEnabled *bool
}

// CreateUser menyimpan akun baru dengan kata sandi yang di-hash argon2id.
// Username disimpan apa adanya (trim), perbandingan & keunikan tidak peka
// huruf besar/kecil lewat COLLATE NOCASE di skema.
func CreateUser(db *sql.DB, in CreateUserInput) (*User, error) {
	if db == nil {
		return nil, errors.New("store: CreateUser: db nil")
	}
	username, err := normalizeUsername(in.Username)
	if err != nil {
		return nil, err
	}
	display := strings.TrimSpace(in.DisplayName)
	if display == "" {
		display = username
	}
	if utf8.RuneCountInString(display) > MaxDisplayLen {
		return nil, fmt.Errorf("%w: nama tampilan maksimal %d karakter", ErrInvalid, MaxDisplayLen)
	}

	role := in.Role
	switch role {
	case "":
		role = RoleMember
	case RoleOwner, RoleMember:
	default:
		return nil, fmt.Errorf("%w: role %q", ErrInvalid, role)
	}

	hash, err := hashNewPassword(in.Password)
	if err != nil {
		return nil, err
	}

	quotaBytes := DefaultFreeQuotaBytes
	if in.StorageQuotaBytes != nil {
		if *in.StorageQuotaBytes < 0 {
			return nil, fmt.Errorf("%w: storage_quota_bytes tidak boleh negatif", ErrInvalid)
		}
		quotaBytes = *in.StorageQuotaBytes
	}

	byoEnabled := false
	if in.BYOStorageEnabled != nil {
		byoEnabled = *in.BYOStorageEnabled
	}
	tier := Tier(NormalizeTierSlug(string(in.Tier)))
	if tier == "" {
		tier = TierFree
	}
	if !tier.Valid() {
		return nil, fmt.Errorf("%w: tier %q", ErrInvalid, in.Tier)
	}

	now := time.Now().Unix()
	var id int64
	var lastErr error
	for attempt := 0; attempt < 16; attempt++ {
		cand, gerr := generateRandomUserID()
		if gerr != nil {
			return nil, fmt.Errorf("store: buat id user acak: %w", gerr)
		}
		_, err = db.Exec(
			`INSERT INTO users (id, username, display_name, password_hash, role, tier, created_at, storage_quota_bytes, byo_storage_enabled)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			cand, username, display, hash, string(role), string(tier), now, quotaBytes, boolInt(byoEnabled),
		)
		if err == nil {
			id = cand
			lastErr = nil
			break
		}
		if isUniqueViolation(err) {
			if strings.Contains(err.Error(), "users.id") {
				lastErr = err
				continue
			}
			return nil, fmt.Errorf("%w: %q", ErrUserExists, username)
		}
		return nil, fmt.Errorf("store: simpan user: %w", err)
	}
	if lastErr != nil {
		return nil, fmt.Errorf("store: simpan user setelah retry id acak: %w", lastErr)
	}

	LogEventUser(db, "user_create", &id, nil, nil, fmt.Sprintf("%s (%s)", username, role))
	return &User{
		ID:                id,
		Username:          username,
		DisplayName:       display,
		PasswordHash:      hash,
		Role:              role,
		Tier:              tier,
		StorageQuotaBytes: quotaBytes,
		StorageUsedBytes:  0,
		BYOStorageEnabled: byoEnabled,
		CreatedAt:         now,
	}, nil
}

// UserByName mencari akun lewat username, tidak peka huruf besar/kecil
// (kolomnya COLLATE NOCASE).
func UserByName(db *sql.DB, username string) (*User, error) {
	if db == nil {
		return nil, errors.New("store: UserByName: db nil")
	}
	name := strings.TrimSpace(username)
	if name == "" {
		return nil, ErrUserNotFound
	}
	row := db.QueryRow(`SELECT `+userColumns+` FROM users WHERE username = ?`, name)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari user %q: %w", name, err)
	}
	return u, nil
}

// UserByID mencari akun lewat id.
func UserByID(db *sql.DB, id int64) (*User, error) {
	if db == nil {
		return nil, errors.New("store: UserByID: db nil")
	}
	row := db.QueryRow(`SELECT `+userColumns+` FROM users WHERE id = ?`, id)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari user #%d: %w", id, err)
	}
	return u, nil
}

// ListUsers mengembalikan semua akun, urut waktu dibuat (owner lebih dulu).
func ListUsers(db *sql.DB) ([]*User, error) {
	if db == nil {
		return nil, errors.New("store: ListUsers: db nil")
	}
	rows, err := db.Query(`SELECT ` + userColumns + ` FROM users ORDER BY created_at ASC, CASE WHEN role = 'owner' THEN 0 ELSE 1 END ASC, username ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: daftar user: %w", err)
	}
	defer rows.Close()

	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan user: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterasi user: %w", err)
	}
	return out, nil
}

// revokeUserCredentialsTx mencabut seluruh token API native, App Password Subsonic,
// dan addon key milik userID dalam satu transaksi.
func revokeUserCredentialsTx(tx *sql.Tx, id int64, now int64) error {
	if _, err := tx.Exec(
		`UPDATE api_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE user_id = ? AND revoked_at IS NULL`,
		now, id,
	); err != nil {
		return fmt.Errorf("store: cabut api_tokens user #%d: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM subsonic_tokens WHERE user_id = ?`, id); err != nil {
		return fmt.Errorf("store: hapus subsonic_tokens user #%d: %w", id, err)
	}
	if _, err := tx.Exec(
		`UPDATE keys SET revoked_at = COALESCE(revoked_at, ?) WHERE user_id = ? AND revoked_at IS NULL`,
		now, id,
	); err != nil {
		return fmt.Errorf("store: cabut keys user #%d: %w", id, err)
	}
	return nil
}

// RevokeAllUserCredentials mencabut seluruh token API, App Password Subsonic,
// dan addon key milik userID secara atomik serta menaikkan generasi cache key.
func RevokeAllUserCredentials(db *sql.DB, id int64) error {
	if db == nil {
		return errors.New("store: RevokeAllUserCredentials: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := revokeUserCredentialsTx(tx, id, time.Now().Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	bumpKeysVersion()
	return nil
}

func setUserPasswordTx(db *sql.DB, id int64, password string, rotateName, rotateScopes string, rotate bool) (string, error) {
	if db == nil {
		return "", errors.New("store: SetUserPassword: db nil")
	}
	hash, err := hashNewPassword(password)
	if err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", fmt.Errorf("store: ubah sandi user #%d: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return "", fmt.Errorf("store: ubah sandi user #%d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("store: ubah sandi user #%d: %w", id, err)
	}
	if n == 0 {
		return "", ErrUserNotFound
	}
	if err := revokeUserCredentialsTx(tx, id, time.Now().Unix()); err != nil {
		return "", err
	}
	var plain string
	if rotate {
		_, plain, err = insertAPITokenTx(tx, id, rotateName, rotateScopes)
		if err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("store: commit ubah sandi user #%d: %w", id, err)
	}
	bumpKeysVersion()
	LogEventUser(db, "user_password", &id, nil, nil, usernameOf(db, id))
	return plain, nil
}

// SetUserPassword mengganti kata sandi akun dan mencabut seluruh kredensial
// turunan (API token, App Password Subsonic, addon key).
func SetUserPassword(db *sql.DB, id int64, password string) error {
	_, err := setUserPasswordTx(db, id, password, "", "", false)
	return err
}

// SetUserPasswordAndRotateToken updates the password, revokes all old credentials,
// and inserts a replacement Bearer token atomically in one transaction.
func SetUserPasswordAndRotateToken(db *sql.DB, id int64, password, tokenName, tokenScopes string) (string, error) {
	return setUserPasswordTx(db, id, password, tokenName, tokenScopes, true)
}

// DisableUser menonaktifkan akun dan mencabut seluruh kredensial turunannya
// (API token, App Password Subsonic, addon key). Idempoten.
func DisableUser(db *sql.DB, id int64) error {
	if db == nil {
		return errors.New("store: DisableUser: db nil")
	}
	now := time.Now().Unix()
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: nonaktifkan user #%d: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(
		`UPDATE users SET disabled_at = ? WHERE id = ? AND disabled_at IS NULL`,
		now, id,
	)
	if err != nil {
		return fmt.Errorf("store: nonaktifkan user #%d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: nonaktifkan user #%d: %w", id, err)
	}
	if n == 0 {
		var exists int64
		if qerr := tx.QueryRow(`SELECT id FROM users WHERE id = ?`, id).Scan(&exists); errors.Is(qerr, sql.ErrNoRows) {
			return ErrUserNotFound
		} else if qerr != nil {
			return qerr
		}
		if err := revokeUserCredentialsTx(tx, id, now); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		bumpKeysVersion()
		return nil
	}
	if err := revokeUserCredentialsTx(tx, id, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit nonaktifkan user #%d: %w", id, err)
	}
	bumpKeysVersion()
	LogEventUser(db, "user_disable", &id, nil, nil, usernameOf(db, id))
	return nil
}

// ErrLastOwner dikembalikan bila penghapusan permanen akan menyisakan nol owner aktif.
var ErrLastOwner = errors.New("store: tidak bisa menghapus owner aktif terakhir")

// DeletedUserCleanup memuat path objek Vault utama dan ID BYO R2 yang perlu
// dibersihkan oleh server setelah transaksi hapus akun di-commit.
type DeletedUserCleanup struct {
	Username          string
	Role              Role
	PrimaryVaultPaths []string
	StorageIDs        []string
}

// DeleteUserPermanent menghapus akun secara permanen dalam satu transaksi atomik:
//   - Menolak penghapusan bila akun adalah owner aktif terakhir.
//   - Mencabut dan melepas tautan keys (user_id = NULL) agar riwayat statistik tetap utuh.
//   - Melepas tautan events (user_id = NULL) agar audit log tetap utuh.
//   - Menghapus user beserta cascade user_storages, personal tracks (+ FTS via trigger),
//     playlists, favorites, play_history, subsonic_tokens, api_tokens, email_verifications.
func DeleteUserPermanent(db *sql.DB, id int64, actorUserID *int64) (DeletedUserCleanup, error) {
	var out DeletedUserCleanup
	if db == nil {
		return out, errors.New("store: DeleteUserPermanent: db nil")
	}

	tx, err := db.Begin()
	if err != nil {
		return out, fmt.Errorf("store: mulai transaksi hapus user #%d: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		roleStr    string
		disabledAt sql.NullInt64
	)
	err = tx.QueryRow(
		`SELECT username, role, disabled_at FROM users WHERE id = ?`, id,
	).Scan(&out.Username, &roleStr, &disabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrUserNotFound
	}
	if err != nil {
		return out, fmt.Errorf("store: baca user #%d: %w", id, err)
	}
	out.Role = Role(roleStr)

	if out.Role == RoleOwner && !disabledAt.Valid {
		var remainingOwners int
		if err := tx.QueryRow(
			`SELECT COUNT(*) FROM users WHERE role = 'owner' AND disabled_at IS NULL AND id != ?`, id,
		).Scan(&remainingOwners); err != nil {
			return out, fmt.Errorf("store: hitung owner aktif: %w", err)
		}
		if remainingOwners == 0 {
			return out, ErrLastOwner
		}
	}

	// Kumpulkan berkas Vault pribadi di storage utama (bukan BYO R2 milik user).
	tRows, err := tx.Query(
		`SELECT path FROM tracks WHERE scope = 'personal' AND owner_user_id = ? AND storage_id IS NULL`, id,
	)
	if err != nil {
		return out, fmt.Errorf("store: baca track vault user #%d: %w", id, err)
	}
	for tRows.Next() {
		var p string
		if err := tRows.Scan(&p); err == nil && p != "" {
			out.PrimaryVaultPaths = append(out.PrimaryVaultPaths, p)
		}
	}
	tRows.Close()

	// Kumpulkan ID BYO R2 untuk invalidasi cache klien.
	sRows, err := tx.Query(`SELECT id FROM user_storages WHERE user_id = ?`, id)
	if err != nil {
		return out, fmt.Errorf("store: baca storage user #%d: %w", id, err)
	}
	for sRows.Next() {
		var sid string
		if err := sRows.Scan(&sid); err == nil && sid != "" {
			out.StorageIDs = append(out.StorageIDs, sid)
		}
	}
	sRows.Close()

	// Hapus usage & keys milik user agar kredensial lama tidak bisa dipulihkan
	// kembali melalui RestoreByID.
	if _, err := tx.Exec(
		`DELETE FROM usage WHERE key_id IN (SELECT id FROM keys WHERE user_id = ?)`, id,
	); err != nil {
		return out, fmt.Errorf("store: hapus usage key user #%d: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM keys WHERE user_id = ?`, id); err != nil {
		return out, fmt.Errorf("store: hapus key user #%d: %w", id, err)
	}
	if _, err := tx.Exec(`UPDATE events SET user_id = NULL WHERE user_id = ?`, id); err != nil {
		return out, fmt.Errorf("store: lepas event user #%d: %w", id, err)
	}
	// Abaikan error bila DB lama belum memiliki tabel remap (v10+).
	_, _ = tx.Exec(`DELETE FROM user_id_remap WHERE new_id = ?`, id)

	res, err := tx.Exec(`DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return out, fmt.Errorf("store: hapus user #%d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return out, ErrUserNotFound
	}
	// Antrekan seluruh objek Vault utama secara atomik dalam transaksi yang sama
	// agar crash setelah commit tidak meninggalkan berkas yatim tak tercatat.
	nowUnix := time.Now().Unix()
	for _, objPath := range out.PrimaryVaultPaths {
		if _, err := tx.Exec(
			`INSERT INTO pending_blob_deletes (path, attempts, last_error, created_at)
			 VALUES (?, 0, '', ?)
			 ON CONFLICT(path) DO UPDATE SET attempts = 0, last_error = ''`,
			objPath, nowUnix,
		); err != nil {
			return out, fmt.Errorf("store: antrekan hapus blob user #%d: %w", id, err)
		}
	}

	// Simpan username aktor di detail agar audit tetap utuh meski akun aktor kelak dihapus.
	auditDetail := out.Username
	if actorUserID != nil {
		var actorName string
		if qerr := tx.QueryRow(`SELECT username FROM users WHERE id = ?`, *actorUserID).Scan(&actorName); qerr == nil && strings.TrimSpace(actorName) != "" {
			auditDetail = fmt.Sprintf("%s (oleh %s)", out.Username, actorName)
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, 'user_delete', NULL, ?, NULL, ?)`,
		nowUnix, actorUserID, auditDetail,
	); err != nil {
		return out, fmt.Errorf("store: catat audit hapus user #%d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("store: commit hapus user #%d: %w", id, err)
	}

	bumpKeysVersion()
	bumpTracksVersion()
	_, _ = PruneOrphanCovers(db)
	return out, nil
}

// TouchUserLogin mencatat waktu login terakhir. Best-effort: kegagalan di sini
// tidak boleh menggagalkan login yang sudah lolos verifikasi, jadi pemanggil
// memutuskan untuk mengabaikan error-nya.
func TouchUserLogin(db *sql.DB, id int64) error {
	if db == nil {
		return errors.New("store: TouchUserLogin: db nil")
	}
	if _, err := db.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`, time.Now().Unix(), id); err != nil {
		return fmt.Errorf("store: catat login user #%d: %w", id, err)
	}
	return nil
}

// CountUsers menghitung jumlah akun. Dipakai bootstrap: nol berarti belum ada
// siapa pun, jadi owner harus dibuat dari BANKSAL_ADMIN_PASSWORD.
func CountUsers(db *sql.DB) (int, error) {
	if db == nil {
		return 0, errors.New("store: CountUsers: db nil")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: hitung user: %w", err)
	}
	return n, nil
}

// KeysByUser mengembalikan key milik satu akun, terbaru dulu. Key lama tanpa
// user_id tidak pernah muncul di sini.
func KeysByUser(db *sql.DB, userID int64) ([]*Key, error) {
	if db == nil {
		return nil, errors.New("store: KeysByUser: db nil")
	}
	rows, err := db.Query(
		`SELECT `+keyColumns+` FROM keys WHERE user_id = ? ORDER BY created_at DESC, id DESC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar key user #%d: %w", userID, err)
	}
	defer rows.Close()

	var out []*Key
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan key user #%d: %w", userID, err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterasi key user #%d: %w", userID, err)
	}
	return out, nil
}

// UpdateUserQuota memperbarui tier, batas kuota penyimpanan Vault Pribadi,
// status unlock BYO R2, serta (opsional) menyinkronkan seluruh API key aktif
// milik member dalam satu transaksi atomik.
func UpdateUserQuota(db *sql.DB, id int64, patch UserQuotaPatch) error {
	if db == nil {
		return errors.New("store: UpdateUserQuota: db nil")
	}
	var (
		sets []string
		args []any
	)
	if patch.Tier != nil {
		norm := Tier(NormalizeTierSlug(string(*patch.Tier)))
		if !norm.Valid() {
			return fmt.Errorf("%w: tier %q tidak dikenal", ErrInvalid, *patch.Tier)
		}
		sets = append(sets, "tier = ?")
		args = append(args, string(norm))
		src := "manual"
		if patch.TierSource != nil && (*patch.TierSource == "manual" || *patch.TierSource == "subscription") {
			src = *patch.TierSource
		}
		sets = append(sets, "tier_source = ?")
		args = append(args, src)
	}
	if patch.StorageQuotaBytes != nil {
		if *patch.StorageQuotaBytes < 0 {
			return fmt.Errorf("%w: storage_quota_bytes tidak boleh negatif", ErrInvalid)
		}
		sets = append(sets, "storage_quota_bytes = ?")
		args = append(args, *patch.StorageQuotaBytes)
	}
	if patch.BYOStorageEnabled != nil {
		sets = append(sets, "byo_storage_enabled = ?")
		args = append(args, boolInt(*patch.BYOStorageEnabled))
		if !*patch.BYOStorageEnabled && patch.BYOPurchasedAt == nil {
			sets = append(sets, "byo_purchased_at = 0")
		}
	}
	if patch.BYOPurchasedAt != nil {
		v := *patch.BYOPurchasedAt
		if v < 0 {
			v = 0
		}
		sets = append(sets, "byo_purchased_at = ?")
		args = append(args, v)
	}
	if patch.BYOExpiresAt != nil {
		if *patch.BYOExpiresAt == nil {
			sets = append(sets, "byo_expires_at = NULL")
		} else {
			sets = append(sets, "byo_expires_at = ?")
			args = append(args, **patch.BYOExpiresAt)
		}
	}
	if len(sets) == 0 && patch.SyncActiveKeys == nil {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: mulai transaksi ubah kuota user #%d: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		username string
		roleStr  string
	)
	if err := tx.QueryRow(`SELECT username, role FROM users WHERE id = ?`, id).Scan(&username, &roleStr); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserNotFound
		}
		return fmt.Errorf("store: baca user #%d: %w", id, err)
	}
	if patch.Tier != nil {
		norm := NormalizeTierSlug(string(*patch.Tier))
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM tiers WHERE slug = ?`, norm).Scan(&exists); err == nil && exists == 0 {
			return fmt.Errorf("%w: tier %q tidak ditemukan", ErrTierNotFound, norm)
		}
	}

	if len(sets) > 0 {
		uArgs := append(append([]any{}, args...), id)
		res, err := tx.Exec(`UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, uArgs...)
		if err != nil {
			return fmt.Errorf("store: ubah kuota user #%d: %w", id, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrUserNotFound
		}
	}

	var syncedKeys int64
	if patch.SyncActiveKeys != nil && Role(roleStr) != RoleOwner {
		sync := patch.SyncActiveKeys
		now := sync.NowUnix
		if now <= 0 {
			now = time.Now().Unix()
		}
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
			 WHERE user_id = ?
			   AND revoked_at IS NULL
			   AND (expires_at = 0 OR expires_at > ?)`,
			tracks, mb, slots, id, now,
		)
		if err != nil {
			return fmt.Errorf("store: sinkron key aktif user #%d: %w", id, err)
		}
		syncedKeys, _ = res.RowsAffected()
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit ubah kuota user #%d: %w", id, err)
	}
	if syncedKeys > 0 {
		bumpKeysVersion()
	}
	detail := username
	if syncedKeys > 0 {
		detail = fmt.Sprintf("%s (%d key disinkronkan)", username, syncedKeys)
	}
	LogEventUser(db, "user_quota", &id, nil, nil, detail)
	return nil
}

// RecalcUserStorageUsed menghitung ulang total byte Vault Pribadi milik user
// pada storage utama server (storage_id IS NULL; BYO R2 tidak mengurangi kuota
// bucket utama) dan menyimpannya ke users.storage_used_bytes.
func RecalcUserStorageUsed(db *sql.DB, userID int64) (int64, error) {
	if db == nil {
		return 0, errors.New("store: RecalcUserStorageUsed: db nil")
	}
	var used int64
	if err := db.QueryRow(
		`SELECT COALESCE(SUM(size_bytes), 0) FROM tracks
		 WHERE scope = 'personal' AND owner_user_id = ? AND storage_id IS NULL`,
		userID,
	).Scan(&used); err != nil {
		return 0, fmt.Errorf("store: hitung pemakaian vault user #%d: %w", userID, err)
	}
	if _, err := db.Exec(`UPDATE users SET storage_used_bytes = ? WHERE id = ?`, used, userID); err != nil {
		return 0, fmt.Errorf("store: simpan pemakaian vault user #%d: %w", userID, err)
	}
	return used, nil
}

// userColumns adalah daftar kolom yang selalu discan ke User, berurutan.
const userColumns = `id, username, display_name, password_hash, role, tier, tier_source,
	bio, email, email_verified_at, pending_email, avatar_updated_at,
	storage_quota_bytes, storage_used_bytes, byo_storage_enabled, byo_expires_at, byo_purchased_at,
	created_at, disabled_at, last_login_at`

// scanUser memetakan satu baris users ke User.
func scanUser(s scanner) (*User, error) {
	var (
		u          User
		role       string
		tier       string
		tierSource string
		byoEnabled int64
		byoExpires sql.NullInt64
		disabled   sql.NullInt64
		lastSeen   sql.NullInt64
	)
	if err := s.Scan(
		&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &role, &tier, &tierSource,
		&u.Bio, &u.Email, &u.EmailVerifiedAt, &u.PendingEmail, &u.AvatarUpdatedAt,
		&u.StorageQuotaBytes, &u.StorageUsedBytes, &byoEnabled, &byoExpires, &u.BYOPurchasedAt,
		&u.CreatedAt, &disabled, &lastSeen,
	); err != nil {
		return nil, err
	}
	u.Role = Role(role)
	u.Tier = Tier(tier)
	if u.Tier == "" {
		u.Tier = TierFree
	}
	if tierSource == "subscription" {
		u.TierSource = "subscription"
	} else {
		u.TierSource = "manual"
	}
	u.BYOStorageEnabled = byoEnabled != 0
	if byoExpires.Valid {
		v := byoExpires.Int64
		u.BYOExpiresAt = &v
	}
	if disabled.Valid {
		v := disabled.Int64
		u.DisabledAt = &v
	}
	if lastSeen.Valid {
		v := lastSeen.Int64
		u.LastLoginAt = &v
	}
	return &u, nil
}

// normalizeUsername memangkas spasi dan menolak username kosong, kepanjangan,
// atau yang berisi spasi/kontrol (sulit diketik ulang di form login).
func normalizeUsername(username string) (string, error) {
	name := strings.TrimSpace(username)
	if name == "" {
		return "", fmt.Errorf("%w: username wajib diisi", ErrInvalid)
	}
	if utf8.RuneCountInString(name) > MaxUsernameLen {
		return "", fmt.Errorf("%w: username maksimal %d karakter", ErrInvalid, MaxUsernameLen)
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%w: username tidak boleh mengandung spasi atau karakter kontrol", ErrInvalid)
		}
	}
	return name, nil
}

// hashNewPassword memvalidasi panjang minimal lalu menghasilkan PHC argon2id
// lewat internal/auth — hashing tidak pernah ditulis ulang di paket ini.
func hashNewPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < MinPasswordLen {
		return "", fmt.Errorf("%w: kata sandi minimal %d karakter", ErrInvalid, MinPasswordLen)
	}
	return auth.HashPassword(password)
}

// isUniqueViolation mendeteksi pelanggaran UNIQUE dari modernc.org/sqlite.
// Teks errornya stabil ("constraint failed: UNIQUE constraint failed: ..."),
// dan menghindari import driver di sini agar paket tetap tidak bergantung pada
// detail SQLite.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// usernameOf mengembalikan username untuk detail event audit. Best-effort:
// nama yang tidak terbaca tidak boleh menggagalkan operasi yang sudah berhasil.
func usernameOf(db *sql.DB, id int64) string {
	var name string
	if err := db.QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&name); err != nil {
		return fmt.Sprintf("user #%d", id)
	}
	return name
}

// MaxBioLen dan MaxEmailLen membatasi panjang profil.
const (
	MaxBioLen   = 300
	MaxEmailLen = 160
)

// ValidateEmail memeriksa format email secara ketat (boleh kosong bila opsional).
func ValidateEmail(email string) error {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil
	}
	if utf8.RuneCountInString(email) > MaxEmailLen || strings.ContainsAny(email, " \t\r\n") {
		return fmt.Errorf("%w: format email tidak valid", ErrInvalid)
	}
	for _, r := range email {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: format email tidak valid", ErrInvalid)
		}
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return fmt.Errorf("%w: format email tidak valid", ErrInvalid)
	}
	_, domain, ok := strings.Cut(email, "@")
	if !ok || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.HasPrefix(domain, "-") || strings.HasSuffix(domain, "-") {
		return fmt.Errorf("%w: format email tidak valid", ErrInvalid)
	}
	return nil
}

// UsernameAvailable memeriksa validitas dan ketersediaan username (tidak peka
// huruf besar/kecil). Bila excludeUserID cocok dengan pemilik username tersebut,
// username dianggap tersedia (mis. mengubah kapitalisasi akun sendiri).
func UsernameAvailable(db *sql.DB, username string, excludeUserID int64) (normalized string, available bool, valid bool, reason string, err error) {
	if db == nil {
		return "", false, false, "", errors.New("store: UsernameAvailable: db nil")
	}
	clean, nerr := normalizeUsername(username)
	if nerr != nil {
		msg := strings.TrimPrefix(nerr.Error(), ErrInvalid.Error()+": ")
		return strings.TrimSpace(username), false, false, msg, nil
	}
	var ownerID int64
	qerr := db.QueryRow(`SELECT id FROM users WHERE username = ?`, clean).Scan(&ownerID)
	if errors.Is(qerr, sql.ErrNoRows) {
		return clean, true, true, "", nil
	}
	if qerr != nil {
		return clean, false, true, "", fmt.Errorf("store: cek username %q: %w", clean, qerr)
	}
	if excludeUserID > 0 && ownerID == excludeUserID {
		return clean, true, true, "", nil
	}
	return clean, false, true, "Username sudah dipakai.", nil
}

// UpdateUsername mengganti username akun (user_id tetap permanen sebagai
// kredensial) dan menyinkronkan subsonic_tokens.username dalam satu transaksi.
func UpdateUsername(db *sql.DB, id int64, newUsername string) (string, error) {
	if db == nil {
		return "", errors.New("store: UpdateUsername: db nil")
	}
	clean, err := normalizeUsername(newUsername)
	if err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", fmt.Errorf("store: mulai transaksi ganti username: %w", err)
	}
	var oldName string
	if err := tx.QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&oldName); err != nil {
		tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrUserNotFound
		}
		return "", fmt.Errorf("store: baca user #%d: %w", id, err)
	}
	var clash int64
	err = tx.QueryRow(`SELECT id FROM users WHERE username = ? AND id != ?`, clean, id).Scan(&clash)
	if err == nil {
		tx.Rollback()
		return "", fmt.Errorf("%w: %q", ErrUserExists, clean)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		tx.Rollback()
		return "", fmt.Errorf("store: cek duplikat username %q: %w", clean, err)
	}
	if _, err := tx.Exec(`UPDATE users SET username = ? WHERE id = ?`, clean, id); err != nil {
		tx.Rollback()
		if isUniqueViolation(err) {
			return "", fmt.Errorf("%w: %q", ErrUserExists, clean)
		}
		return "", fmt.Errorf("store: ubah username user #%d: %w", id, err)
	}
	if _, err := tx.Exec(`UPDATE subsonic_tokens SET username = ? WHERE user_id = ?`, clean, id); err != nil {
		tx.Rollback()
		if isUniqueViolation(err) {
			return "", fmt.Errorf("%w: %q", ErrUserExists, clean)
		}
		return "", fmt.Errorf("store: sinkron subsonic username user #%d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("store: commit ganti username: %w", err)
	}
	if oldName != clean {
		LogEventUser(db, "user_username", &id, nil, nil, oldName+" -> "+clean)
	}
	return clean, nil
}

// UpdateUserProfile memperbarui display_name, bio, dan email akun.
func UpdateUserProfile(db *sql.DB, id int64, displayName, bio, email string) error {
	if db == nil {
		return errors.New("store: UpdateUserProfile: db nil")
	}
	display := strings.TrimSpace(displayName)
	if display == "" {
		return fmt.Errorf("%w: nama tampilan wajib diisi", ErrInvalid)
	}
	if utf8.RuneCountInString(display) > MaxDisplayLen {
		return fmt.Errorf("%w: nama tampilan maksimal %d karakter", ErrInvalid, MaxDisplayLen)
	}
	bio = strings.TrimSpace(bio)
	if utf8.RuneCountInString(bio) > MaxBioLen {
		return fmt.Errorf("%w: bio maksimal %d karakter", ErrInvalid, MaxBioLen)
	}
	email = strings.TrimSpace(email)
	if err := ValidateEmail(email); err != nil {
		return err
	}
	res, err := db.Exec(`
		UPDATE users
		SET display_name = ?,
		    bio = ?,
		    email = ?,
		    email_verified_at = CASE WHEN LOWER(email) = LOWER(?) THEN email_verified_at ELSE 0 END,
		    pending_email = CASE WHEN LOWER(email) = LOWER(?) THEN pending_email ELSE '' END
		WHERE id = ?`,
		display, bio, email, email, email, id,
	)
	if err != nil {
		return fmt.Errorf("store: ubah profil user #%d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	LogEventUser(db, "user_profile", &id, nil, nil, usernameOf(db, id))
	return nil
}

// UpdateUserPassword mengganti hash kata sandi akun dengan validasi panjang.
func UpdateUserPassword(db *sql.DB, id int64, newPassword string) error {
	if db == nil {
		return errors.New("store: UpdateUserPassword: db nil")
	}
	hash, err := hashNewPassword(newPassword)
	if err != nil {
		return err
	}
	res, err := db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return fmt.Errorf("store: ubah password user #%d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	LogEventUser(db, "user_password", &id, nil, nil, usernameOf(db, id))
	return nil
}

// GetUserAvatar mengembalikan mime dan bytes avatar user.
func GetUserAvatar(db *sql.DB, id int64) (string, []byte, int64, error) {
	if db == nil {
		return "", nil, 0, errors.New("store: GetUserAvatar: db nil")
	}
	var mime string
	var data []byte
	var updated int64
	if err := db.QueryRow(`SELECT avatar_mime, avatar_data, avatar_updated_at FROM users WHERE id = ?`, id).Scan(&mime, &data, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, 0, ErrUserNotFound
		}
		return "", nil, 0, fmt.Errorf("store: baca avatar user #%d: %w", id, err)
	}
	if len(data) == 0 || strings.TrimSpace(mime) == "" {
		return "", nil, updated, nil
	}
	return mime, data, updated, nil
}

// SetUserAvatar menyimpan avatar user beserta mime dan waktu perubahan.
func SetUserAvatar(db *sql.DB, id int64, mime string, data []byte) error {
	if db == nil {
		return errors.New("store: SetUserAvatar: db nil")
	}
	res, err := db.Exec(`UPDATE users SET avatar_mime = ?, avatar_data = ?, avatar_updated_at = ? WHERE id = ?`, mime, data, time.Now().Unix(), id)
	if err != nil {
		return fmt.Errorf("store: simpan avatar user #%d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// DeleteUserAvatar menghapus avatar user.
func DeleteUserAvatar(db *sql.DB, id int64) error {
	if db == nil {
		return errors.New("store: DeleteUserAvatar: db nil")
	}
	res, err := db.Exec(`UPDATE users SET avatar_mime = '', avatar_data = NULL, avatar_updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	if err != nil {
		return fmt.Errorf("store: hapus avatar user #%d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return nil
}
