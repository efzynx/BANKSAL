package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openEmailTestDB(t *testing.T) (*sql.DB, *User, *User) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "email.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := Migrate(db); err != nil {
		db.Close()
		t.Fatalf("Migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	pw := strings.Repeat("s", MinPasswordLen)
	u1, err := CreateUser(db, CreateUserInput{Username: "alice", Password: pw, Role: RoleMember})
	if err != nil {
		t.Fatalf("CreateUser alice: %v", err)
	}
	u2, err := CreateUser(db, CreateUserInput{Username: "bob", Password: pw, Role: RoleMember})
	if err != nil {
		t.Fatalf("CreateUser bob: %v", err)
	}
	return db, u1, u2
}

func TestEmailVerificationLifecycleAndSecurity(t *testing.T) {
	db, alice, bob := openEmailTestDB(t)
	now := time.Unix(1_700_000_000, 0)

	// 1. Set pending email & buat kode pertama, lalu kode kedua menghanguskan kode pertama.
	if err := SetPendingEmail(db, alice.ID, "alice@banksal.test"); err != nil {
		t.Fatalf("SetPendingEmail: %v", err)
	}
	code1, _, err := CreateEmailVerification(db, alice.ID, PurposeVerifyEmail, "alice@banksal.test", now)
	if err != nil {
		t.Fatalf("CreateEmailVerification #1: %v", err)
	}
	code2, _, err := CreateEmailVerification(db, alice.ID, PurposeVerifyEmail, "alice@banksal.test", now.Add(time.Second))
	if err != nil {
		t.Fatalf("CreateEmailVerification #2: %v", err)
	}
	if len(code1) != 6 || len(code2) != 6 {
		t.Fatalf("panjang OTP harus 6 digit: %q %q", code1, code2)
	}
	if code1 != code2 {
		if _, err := ConfirmPendingEmail(db, alice.ID, code1, now.Add(2*time.Second)); !errors.Is(err, ErrEmailCodeInvalid) {
			t.Fatalf("kode lama seharusnya hangus, dapat err=%v", err)
		}
	}

	// 2. Kode kedua yang valid memverifikasi pending_email -> email.
	updated, err := ConfirmPendingEmail(db, alice.ID, code2, now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("ConfirmPendingEmail: %v", err)
	}
	if updated.Email != "alice@banksal.test" || updated.PendingEmail != "" || updated.EmailVerifiedAt == 0 {
		t.Fatalf("status email setelah konfirmasi tidak sesuai: %+v", updated)
	}

	// 3. Single-use: kode yang sama tidak dapat dipakai ulang.
	if err := ConsumeEmailVerification(db, alice.ID, PurposeVerifyEmail, "alice@banksal.test", code2, now.Add(4*time.Second)); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("OTP single-use gagal, err=%v", err)
	}

	// 4. Bob tidak boleh mengklaim email yang sudah diverifikasi Alice (case-insensitive).
	if err := SetPendingEmail(db, bob.ID, "ALICE@BANKSAL.TEST"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("email duplikat terverifikasi harus ErrEmailTaken, dapat %v", err)
	}

	// 5. UserByVerifiedEmail hanya menemukan email yang sudah diverifikasi.
	found, err := UserByVerifiedEmail(db, "ALICE@banksal.test")
	if err != nil || found.ID != alice.ID {
		t.Fatalf("UserByVerifiedEmail gagal: found=%v err=%v", found, err)
	}
	if err := UpdateUserProfile(db, bob.ID, "Bob", "", "bob-unverified@banksal.test"); err != nil {
		t.Fatalf("UpdateUserProfile bob: %v", err)
	}
	if _, err := UserByVerifiedEmail(db, "bob-unverified@banksal.test"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("email belum terverifikasi tidak boleh ditemukan, dapat %v", err)
	}

	// 6. Auto-burn setelah 5 percobaan salah.
	resetCode, _, err := CreateEmailVerification(db, alice.ID, PurposeResetPassword, "alice@banksal.test", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("CreateEmailVerification reset: %v", err)
	}
	wrongCode := "000000"
	if resetCode == wrongCode {
		wrongCode = "999999"
	}
	for i := 0; i < EmailCodeMaxAttempts; i++ {
		err := ConsumeEmailVerification(db, alice.ID, PurposeResetPassword, "alice@banksal.test", wrongCode, now.Add(2*time.Minute))
		if !errors.Is(err, ErrEmailCodeInvalid) {
			t.Fatalf("percobaan salah %d err=%v, mau ErrEmailCodeInvalid", i, err)
		}
	}
	if err := ConsumeEmailVerification(db, alice.ID, PurposeResetPassword, "alice@banksal.test", resetCode, now.Add(2*time.Minute)); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("kode seharusnya hangus setelah %d salah, dapat err=%v", EmailCodeMaxAttempts, err)
	}

	// 7. Kedaluwarsa setelah EmailCodeTTL.
	expCode, _, err := CreateEmailVerification(db, alice.ID, PurposeChangePassword, "alice@banksal.test", now)
	if err != nil {
		t.Fatalf("CreateEmailVerification exp: %v", err)
	}
	if err := ConsumeEmailVerification(db, alice.ID, PurposeChangePassword, "alice@banksal.test", expCode, now.Add(EmailCodeTTL+time.Second)); !errors.Is(err, ErrEmailCodeInvalid) {
		t.Fatalf("kode kedaluwarsa harus ditolak, dapat err=%v", err)
	}

	// 8. ClearPendingEmail & ClearUserEmail membersihkan state.
	if err := SetPendingEmail(db, bob.ID, "bob-new@banksal.test"); err != nil {
		t.Fatalf("SetPendingEmail bob: %v", err)
	}
	if err := ClearPendingEmail(db, bob.ID, now); err != nil {
		t.Fatalf("ClearPendingEmail bob: %v", err)
	}
	freshBob, _ := UserByID(db, bob.ID)
	if freshBob.PendingEmail != "" {
		t.Fatalf("pending_email bob seharusnya kosong: %q", freshBob.PendingEmail)
	}
	if err := ClearUserEmail(db, alice.ID, now); err != nil {
		t.Fatalf("ClearUserEmail alice: %v", err)
	}
	freshAlice, _ := UserByID(db, alice.ID)
	if freshAlice.Email != "" || freshAlice.EmailVerifiedAt != 0 || freshAlice.PendingEmail != "" {
		t.Fatalf("email alice seharusnya kosong setelah ClearUserEmail: %+v", freshAlice)
	}
}
