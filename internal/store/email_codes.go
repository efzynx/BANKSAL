package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	// PurposeVerifyEmail dipakai saat menautkan atau mengganti email akun.
	PurposeVerifyEmail = "verify_email"
	// PurposeResetPassword dipakai saat lupa kata sandi (reset via email terverifikasi).
	PurposeResetPassword = "reset_password"
	// PurposeChangePassword dipakai untuk konfirmasi ganti kata sandi akun aktif.
	PurposeChangePassword = "change_password"

	// EmailCodeTTL adalah masa berlaku satu kode OTP (10 menit).
	EmailCodeTTL = 10 * time.Minute
	// EmailCodeMaxAttempts adalah batas salah input sebelum kode otomatis hangus.
	EmailCodeMaxAttempts = 5
)

var (
	// ErrEmailCodeInvalid menandai kode salah, kedaluwarsa, sudah dipakai, atau hangus.
	ErrEmailCodeInvalid = errors.New("store: kode verifikasi tidak valid atau kedaluwarsa")
	// ErrEmailTaken menandai alamat email sudah terverifikasi di akun lain.
	ErrEmailTaken = errors.New("store: email sudah diverifikasi oleh akun lain")
)

func generateOTPCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("store: acak kode OTP: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func hashOTPCode(saltHex, purpose string, userID int64, targetEmail, code string) string {
	normEmail := strings.ToLower(strings.TrimSpace(targetEmail))
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s|%s", purpose, userID, normEmail, saltHex, code)))
	return saltHex + "$" + hex.EncodeToString(sum[:])
}

func verifyOTPCodeHash(stored, purpose string, userID int64, targetEmail, code string) bool {
	saltHex, _, ok := strings.Cut(stored, "$")
	if !ok || saltHex == "" {
		return false
	}
	want := hashOTPCode(saltHex, purpose, userID, targetEmail, code)
	return subtle.ConstantTimeCompare([]byte(stored), []byte(want)) == 1
}

// CreateEmailVerification membuat kode OTP 6 digit baru, menghanguskan kode lama
// untuk (userID, purpose), dan hanya menyimpan hash SHA-256 bersalt di SQLite.
func CreateEmailVerification(db *sql.DB, userID int64, purpose, targetEmail string, now time.Time) (string, int64, error) {
	if db == nil {
		return "", 0, errors.New("store: CreateEmailVerification: db nil")
	}
	targetEmail = strings.TrimSpace(targetEmail)
	if targetEmail == "" {
		return "", 0, fmt.Errorf("%w: email wajib diisi", ErrInvalid)
	}
	if err := ValidateEmail(targetEmail); err != nil {
		return "", 0, err
	}
	code, err := generateOTPCode()
	if err != nil {
		return "", 0, err
	}
	saltRaw := make([]byte, 16)
	if _, err := rand.Read(saltRaw); err != nil {
		return "", 0, fmt.Errorf("store: acak salt OTP: %w", err)
	}
	codeHash := hashOTPCode(hex.EncodeToString(saltRaw), purpose, userID, targetEmail, code)
	nowUnix := now.Unix()
	expiresAt := now.Add(EmailCodeTTL).Unix()

	tx, err := db.Begin()
	if err != nil {
		return "", 0, fmt.Errorf("store: mulai transaksi OTP: %w", err)
	}
	defer tx.Rollback()

	// Hanguskan kode lama yang belum dipakai untuk pasangan (user, purpose).
	if _, err := tx.Exec(
		`UPDATE email_verifications SET consumed_at = ? WHERE user_id = ? AND purpose = ? AND consumed_at = 0`,
		nowUnix, userID, purpose,
	); err != nil {
		return "", 0, fmt.Errorf("store: hanguskan OTP lama: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO email_verifications (user_id, purpose, target_email, code_hash, attempts, max_attempts, created_at, expires_at, consumed_at)
		 VALUES (?, ?, ?, ?, 0, ?, ?, ?, 0)`,
		userID, purpose, targetEmail, codeHash, EmailCodeMaxAttempts, nowUnix, expiresAt,
	); err != nil {
		return "", 0, fmt.Errorf("store: simpan OTP baru: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", 0, fmt.Errorf("store: commit OTP: %w", err)
	}
	return code, expiresAt, nil
}

// consumeEmailVerificationTx memvalidasi & membakar satu kode OTP di dalam transaksi.
func consumeEmailVerificationTx(tx *sql.Tx, userID int64, purpose, targetEmail, code string, nowUnix int64) error {
	code = strings.TrimSpace(code)
	targetEmail = strings.TrimSpace(targetEmail)
	if len(code) != 6 {
		return ErrEmailCodeInvalid
	}
	var (
		id          int64
		storedHash  string
		attempts    int
		maxAttempts int
		expiresAt   int64
	)
	err := tx.QueryRow(`
		SELECT id, code_hash, attempts, max_attempts, expires_at
		FROM email_verifications
		WHERE user_id = ? AND purpose = ? AND LOWER(target_email) = LOWER(?) AND consumed_at = 0
		ORDER BY created_at DESC, id DESC
		LIMIT 1`,
		userID, purpose, targetEmail,
	).Scan(&id, &storedHash, &attempts, &maxAttempts, &expiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrEmailCodeInvalid
		}
		return fmt.Errorf("store: baca OTP: %w", err)
	}
	if expiresAt <= nowUnix || attempts >= maxAttempts {
		_, _ = tx.Exec(`UPDATE email_verifications SET consumed_at = ? WHERE id = ?`, nowUnix, id)
		return ErrEmailCodeInvalid
	}
	if !verifyOTPCodeHash(storedHash, purpose, userID, targetEmail, code) {
		nextAttempts := attempts + 1
		if nextAttempts >= maxAttempts {
			_, _ = tx.Exec(`UPDATE email_verifications SET attempts = ?, consumed_at = ? WHERE id = ?`, nextAttempts, nowUnix, id)
		} else {
			_, _ = tx.Exec(`UPDATE email_verifications SET attempts = ? WHERE id = ?`, nextAttempts, id)
		}
		return ErrEmailCodeInvalid
	}
	res, err := tx.Exec(`UPDATE email_verifications SET consumed_at = ? WHERE id = ? AND consumed_at = 0`, nowUnix, id)
	if err != nil {
		return fmt.Errorf("store: konsumsi OTP: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrEmailCodeInvalid
	}
	return nil
}

// ConsumeEmailVerification memverifikasi dan mengonsumsi satu kode OTP secara atomik.
func ConsumeEmailVerification(db *sql.DB, userID int64, purpose, targetEmail, code string, now time.Time) error {
	if db == nil {
		return errors.New("store: ConsumeEmailVerification: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("store: mulai tx konsumsi OTP: %w", err)
	}
	defer tx.Rollback()
	if err := consumeEmailVerificationTx(tx, userID, purpose, targetEmail, code, now.Unix()); err != nil {
		// Commit agar kenaikan counter attempts (dan auto-burn) tetap tersimpan!
		if errors.Is(err, ErrEmailCodeInvalid) {
			_ = tx.Commit()
		}
		return err
	}
	return tx.Commit()
}

// VerifiedEmailTaken melaporkan apakah alamat email sudah terverifikasi oleh akun selain excludeUserID.
func VerifiedEmailTaken(db *sql.DB, email string, excludeUserID int64) (bool, error) {
	if db == nil {
		return false, errors.New("store: VerifiedEmailTaken: db nil")
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return false, nil
	}
	var exists int
	err := db.QueryRow(
		`SELECT 1 FROM users WHERE LOWER(email) = LOWER(?) AND email_verified_at > 0 AND id != ? LIMIT 1`,
		email, excludeUserID,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// SetPendingEmail menyimpan calon alamat email yang menunggu verifikasi OTP.
func SetPendingEmail(db *sql.DB, userID int64, email string) error {
	if db == nil {
		return errors.New("store: SetPendingEmail: db nil")
	}
	email = strings.TrimSpace(email)
	if err := ValidateEmail(email); err != nil {
		return err
	}
	if email != "" {
		taken, err := VerifiedEmailTaken(db, email, userID)
		if err != nil {
			return err
		}
		if taken {
			return ErrEmailTaken
		}
	}
	res, err := db.Exec(`UPDATE users SET pending_email = ? WHERE id = ?`, email, userID)
	if err != nil {
		return fmt.Errorf("store: set pending_email user #%d: %w", userID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// ClearPendingEmail membatalkan calon email dan menghanguskan OTP verifikasi email aktif.
func ClearPendingEmail(db *sql.DB, userID int64, now time.Time) error {
	if db == nil {
		return errors.New("store: ClearPendingEmail: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET pending_email = '' WHERE id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE email_verifications SET consumed_at = ? WHERE user_id = ? AND purpose = ? AND consumed_at = 0`,
		now.Unix(), userID, PurposeVerifyEmail,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearUserEmail menghapus email, pending_email, dan status verifikasi dari akun.
func ClearUserEmail(db *sql.DB, userID int64, now time.Time) error {
	if db == nil {
		return errors.New("store: ClearUserEmail: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET email = '', pending_email = '', email_verified_at = 0 WHERE id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE email_verifications SET consumed_at = ? WHERE user_id = ? AND consumed_at = 0`,
		now.Unix(), userID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmPendingEmail memverifikasi OTP untuk pending_email dan memindahkannya ke email terverifikasi.
func ConfirmPendingEmail(db *sql.DB, userID int64, code string, now time.Time) (*User, error) {
	if db == nil {
		return nil, errors.New("store: ConfirmPendingEmail: db nil")
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var pending string
	if err := tx.QueryRow(`SELECT pending_email FROM users WHERE id = ?`, userID).Scan(&pending); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	pending = strings.TrimSpace(pending)
	if pending == "" {
		return nil, ErrEmailCodeInvalid
	}
	if err := consumeEmailVerificationTx(tx, userID, PurposeVerifyEmail, pending, code, now.Unix()); err != nil {
		if errors.Is(err, ErrEmailCodeInvalid) {
			_ = tx.Commit()
		}
		return nil, err
	}
	var taken int
	err = tx.QueryRow(
		`SELECT 1 FROM users WHERE LOWER(email) = LOWER(?) AND email_verified_at > 0 AND id != ? LIMIT 1`,
		pending, userID,
	).Scan(&taken)
	if err == nil {
		return nil, ErrEmailTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := tx.Exec(
		`UPDATE users SET email = ?, pending_email = '', email_verified_at = ? WHERE id = ?`,
		pending, now.Unix(), userID,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrEmailTaken
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	LogEventUser(db, "user_profile", &userID, nil, nil, usernameOf(db, userID))
	return UserByID(db, userID)
}

// UserByVerifiedEmail mencari akun aktif berdasarkan alamat email yang sudah terverifikasi.
func UserByVerifiedEmail(db *sql.DB, email string) (*User, error) {
	if db == nil {
		return nil, errors.New("store: UserByVerifiedEmail: db nil")
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, ErrUserNotFound
	}
	u, err := scanUser(db.QueryRow(
		`SELECT `+userColumns+` FROM users WHERE LOWER(email) = LOWER(?) AND email_verified_at > 0 LIMIT 1`,
		email,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}
