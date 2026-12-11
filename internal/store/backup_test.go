package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupToCreatesConsistentRestorableCopy(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateUser(db, CreateUserInput{Username: "owner", Password: "owner-password-123", Role: RoleOwner}); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(dir, "backups", "snap.db")
	if err := BackupTo(db, dest); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	st, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("izin backup = %o, mau 600", st.Mode().Perm())
	}

	// Menimpa backup yang sudah ada harus ditolak.
	if err := BackupTo(db, dest); err == nil {
		t.Fatal("backup ke berkas yang sudah ada seharusnya ditolak")
	}

	// Salinan harus bisa dibuka & berisi data yang sama.
	copyDB, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if _, err := UserByName(copyDB, "owner"); err != nil {
		t.Fatalf("user tidak ada di salinan backup: %v", err)
	}
}
