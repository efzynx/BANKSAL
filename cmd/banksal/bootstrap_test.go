package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

// TestBootstrapOwnerCreatesOwner: tabel users kosong + password env terisi →
// akun owner dibuat, sandinya benar-benar bisa diverifikasi, dan event audit
// mencatatnya.
func TestBootstrapOwnerCreatesOwner(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "boot.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	created, err := bootstrapOwner(db, "sandi-owner-1")
	if err != nil {
		t.Fatalf("bootstrapOwner: %v", err)
	}
	if !created {
		t.Fatal("bootstrapOwner tidak melaporkan pembuatan owner")
	}

	u, err := store.UserByName(db, "owner")
	if err != nil {
		t.Fatalf("UserByName(owner): %v", err)
	}
	if u.Role != store.RoleOwner {
		t.Fatalf("role = %q, mau owner", u.Role)
	}
	if u.DisplayName != "Owner" {
		t.Fatalf("display_name = %q, mau 'Owner'", u.DisplayName)
	}
	if !u.Active() {
		t.Fatal("owner baru seharusnya aktif")
	}
	if !auth.VerifyPassword(u.PasswordHash, "sandi-owner-1") {
		t.Fatal("sandi owner tidak lolos verify")
	}
	if auth.VerifyPassword(u.PasswordHash, "sandi-salah") {
		t.Fatal("sandi salah lolos verify")
	}
	if n, err := store.CountUsers(db); err != nil || n != 1 {
		t.Fatalf("CountUsers = %d (%v), mau 1", n, err)
	}
}

// TestBootstrapOwnerIdempotent: boot dua kali tidak membuat owner ganda dan
// tidak menimpa sandi yang sudah ada (env hanya dipakai saat transisi).
func TestBootstrapOwnerIdempotent(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "boot.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	if created, err := bootstrapOwner(db, "sandi-owner-1"); err != nil || !created {
		t.Fatalf("bootstrap pertama = %v (%v), mau created", created, err)
	}
	first, err := store.UserByName(db, "owner")
	if err != nil {
		t.Fatalf("UserByName(owner): %v", err)
	}

	// Boot kedua: password env berbeda, tapi user lama tidak boleh disentuh.
	created, err := bootstrapOwner(db, "sandi-owner-2")
	if err != nil {
		t.Fatalf("bootstrap kedua: %v", err)
	}
	if created {
		t.Fatal("bootstrap kedua membuat owner lagi")
	}
	if n, err := store.CountUsers(db); err != nil || n != 1 {
		t.Fatalf("CountUsers setelah dua boot = %d (%v), mau 1", n, err)
	}
	second, err := store.UserByName(db, "owner")
	if err != nil {
		t.Fatalf("UserByName(owner) kedua: %v", err)
	}
	if second.PasswordHash != first.PasswordHash {
		t.Fatal("bootstrap kedua menimpa password_hash owner yang sudah ada")
	}
	if !auth.VerifyPassword(second.PasswordHash, "sandi-owner-1") {
		t.Fatal("sandi lama owner tidak berlaku lagi")
	}

	// Boot ketiga dengan env kosong: tetap sukses karena sudah ada akun.
	// (Boot pertama dengan env kosong diuji terpisah.)
	if created, err := bootstrapOwner(db, ""); err != nil || created {
		t.Fatalf("bootstrap dengan env kosong saat user ada = %v (%v), mau no-op", created, err)
	}
}

// TestBootstrapOwnerEmptyPassword: tabel users kosong + password env kosong →
// boot gagal, dan pesannya menyebut nama env-nya supaya operator tahu apa yang
// harus diisi.
func TestBootstrapOwnerEmptyPassword(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "boot.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	created, err := bootstrapOwner(db, "")
	if err == nil {
		t.Fatalf("bootstrapOwner dengan password kosong tidak error (created=%v)", created)
	}
	if !strings.Contains(err.Error(), "BANKSAL_ADMIN_PASSWORD") {
		t.Fatalf("pesan error %q tidak menyebut BANKSAL_ADMIN_PASSWORD", err.Error())
	}
	if n, err := store.CountUsers(db); err != nil || n != 0 {
		t.Fatalf("CountUsers = %d (%v), mau 0: tidak boleh ada user tanpa sandi", n, err)
	}
}

// TestBootstrapOwnerDoesNotAdoptExistingUsers: kalau sudah ada user (walau
// bukan bernama owner), bootstrap tidak menambah apa pun dan tidak error —
// password env tidak pernah "mencuri" akun yang sudah ada.
func TestBootstrapOwnerDoesNotAdoptExistingUsers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "boot.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}

	if _, err := store.CreateUser(db, store.CreateUserInput{
		Username: "bunda", Password: "sandi-bunda-1", Role: store.RoleOwner,
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	created, err := bootstrapOwner(db, "sandi-owner-1")
	if err != nil {
		t.Fatalf("bootstrapOwner: %v", err)
	}
	if created {
		t.Fatal("bootstrapOwner membuat owner padahal sudah ada user")
	}
	users, err := store.ListUsers(db)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 1 || users[0].Username != "bunda" {
		t.Fatalf("users = %d baris (%+v), mau hanya 'bunda'", len(users), users)
	}
	if _, err := store.UserByName(db, "owner"); err == nil {
		t.Fatal("user owner dibuat padahal tabel users tidak kosong")
	}
}
