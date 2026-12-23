package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/auth"
)

// TestCreateUserStoresArgonHash: kata sandi tidak pernah disimpan mentah, dan
// hash yang tersimpan benar-benar lolos verify argon2id dari internal/auth.
func TestCreateUserStoresArgonHash(t *testing.T) {
	db := newTestDB(t)

	u, err := CreateUser(db, CreateUserInput{
		Username:    " bunda ",
		DisplayName: "Bunda",
		Password:    "sandi-rahasia",
		Role:        RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("CreateUser tidak mengembalikan id")
	}
	if u.Username != "bunda" {
		t.Fatalf("username = %q, mau 'bunda' (spasi dipangkas)", u.Username)
	}
	if u.Role != RoleMember {
		t.Fatalf("role = %q, mau member", u.Role)
	}
	if !u.Active() {
		t.Fatal("user baru seharusnya aktif")
	}
	if u.LastLoginAt != nil || u.DisabledAt != nil {
		t.Fatalf("user baru punya disabled_at/last_login_at: %+v", u)
	}
	if !strings.HasPrefix(u.PasswordHash, "$argon2id$") {
		t.Fatalf("password_hash = %q, mau PHC argon2id", u.PasswordHash)
	}
	if strings.Contains(u.PasswordHash, "sandi-rahasia") {
		t.Fatal("kata sandi mentah bocor ke password_hash")
	}
	if !auth.VerifyPassword(u.PasswordHash, "sandi-rahasia") {
		t.Fatal("hash tersimpan tidak lolos VerifyPassword untuk sandi yang benar")
	}
	if auth.VerifyPassword(u.PasswordHash, "sandi-salah") {
		t.Fatal("kata sandi salah lolos VerifyPassword")
	}

	// Yang tersimpan di DB sama dengan yang dikembalikan (tidak ada hash kedua).
	var stored string
	if err := db.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, u.ID).Scan(&stored); err != nil {
		t.Fatalf("baca password_hash: %v", err)
	}
	if stored != u.PasswordHash {
		t.Fatal("password_hash di DB berbeda dari hasil CreateUser")
	}
}

// TestCreateUserDefaults: display_name kosong memakai username, role kosong
// memakai member.
func TestCreateUserDefaults(t *testing.T) {
	db := newTestDB(t)

	u, err := CreateUser(db, CreateUserInput{Username: "adek", Password: "sandi-rahasia"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.DisplayName != "adek" {
		t.Fatalf("display_name = %q, mau 'adek'", u.DisplayName)
	}
	if u.Role != RoleMember {
		t.Fatalf("role = %q, mau member", u.Role)
	}
}

// TestCreateUserRejects: input tidak sah tidak pernah sampai ke INSERT.
func TestCreateUserRejects(t *testing.T) {
	db := newTestDB(t)

	cases := []struct {
		name string
		in   CreateUserInput
	}{
		{"username kosong", CreateUserInput{Username: "  ", Password: "sandi-rahasia"}},
		{"username berspasi", CreateUserInput{Username: "bu nda", Password: "sandi-rahasia"}},
		{"username kepanjangan", CreateUserInput{Username: strings.Repeat("a", MaxUsernameLen+1), Password: "sandi-rahasia"}},
		{"sandi pendek", CreateUserInput{Username: "bunda", Password: "pendek"}},
		{"role asing", CreateUserInput{Username: "bunda", Password: "sandi-rahasia", Role: "admin"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := CreateUser(db, c.in); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, mau ErrInvalid", err)
			}
		})
	}

	if n, err := CountUsers(db); err != nil || n != 0 {
		t.Fatalf("CountUsers = %d (%v), mau 0: input tidak sah sempat tersimpan", n, err)
	}
}

// TestCreateUserUniqueUsername: username unik tanpa peduli kapitalisasi.
func TestCreateUserUniqueUsername(t *testing.T) {
	db := newTestDB(t)

	if _, err := CreateUser(db, CreateUserInput{Username: "Bunda", Password: "sandi-rahasia"}); err != nil {
		t.Fatalf("CreateUser pertama: %v", err)
	}
	_, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-lain-lagi"})
	if !errors.Is(err, ErrUserExists) {
		t.Fatalf("CreateUser duplikat err = %v, mau ErrUserExists", err)
	}
	if n, err := CountUsers(db); err != nil || n != 1 {
		t.Fatalf("CountUsers = %d (%v), mau 1", n, err)
	}
}

// TestUserByNameCaseInsensitive: login tidak peka huruf besar/kecil, dan user
// yang tidak ada mengembalikan ErrUserNotFound (bukan error SQL).
func TestUserByNameCaseInsensitive(t *testing.T) {
	db := newTestDB(t)

	created, err := CreateUser(db, CreateUserInput{Username: "Owner", Password: "sandi-rahasia", Role: RoleOwner})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	for _, name := range []string{"owner", "OWNER", "Owner", "  owner  "} {
		got, err := UserByName(db, name)
		if err != nil {
			t.Fatalf("UserByName(%q): %v", name, err)
		}
		if got.ID != created.ID {
			t.Fatalf("UserByName(%q).ID = %d, mau %d", name, got.ID, created.ID)
		}
	}
	if _, err := UserByName(db, "tidak-ada"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UserByName tidak ada err = %v, mau ErrUserNotFound", err)
	}
	if _, err := UserByName(db, "   "); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UserByName kosong err = %v, mau ErrUserNotFound", err)
	}

	byID, err := UserByID(db, created.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if byID.Username != "Owner" {
		t.Fatalf("UserByID.Username = %q, mau 'Owner'", byID.Username)
	}
	if !byID.IsOwner() {
		t.Fatal("IsOwner = false untuk role owner")
	}
	if _, err := UserByID(db, 999); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UserByID tidak ada err = %v, mau ErrUserNotFound", err)
	}
}

// TestListUsersOrdered: owner (dibuat lebih dulu) tampil lebih dulu.
func TestListUsersOrdered(t *testing.T) {
	db := newTestDB(t)

	if users, err := ListUsers(db); err != nil || len(users) != 0 {
		t.Fatalf("ListUsers kosong = %v (%v)", users, err)
	}
	for i, item := range []struct {
		name string
		role Role
	}{
		{"owner", RoleOwner},
		{"bunda", RoleMember},
		{"adek", RoleMember},
	} {
		var in CreateUserInput
		in.Username = item.name
		in.Role = item.role
		in.Password = strings.Repeat("p", 12) + "-" + item.name
		u, err := CreateUser(db, in)
		if err != nil {
			t.Fatalf("CreateUser %s: %v", item.name, err)
		}
		if _, err := db.Exec(`UPDATE users SET created_at = ? WHERE id = ?`, 1000+int64(i), u.ID); err != nil {
			t.Fatalf("set created_at %s: %v", item.name, err)
		}
	}
	users, err := ListUsers(db)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 3 {
		t.Fatalf("ListUsers = %d baris, mau 3", len(users))
	}
	want := []string{"owner", "bunda", "adek"}
	for i, u := range users {
		if u.Username != want[i] {
			t.Fatalf("users[%d] = %q, mau %q", i, u.Username, want[i])
		}
	}
}

// TestSetUserPassword: sandi lama berhenti berlaku, sandi baru berlaku, dan
// hash-nya tidak dipakai ulang (salt baru).
func TestSetUserPassword(t *testing.T) {
	db := newTestDB(t)

	u, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-lama-1"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := SetUserPassword(db, u.ID, "sandi-baru-2"); err != nil {
		t.Fatalf("SetUserPassword: %v", err)
	}

	got, err := UserByID(db, u.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if got.PasswordHash == u.PasswordHash {
		t.Fatal("password_hash tidak berubah setelah reset")
	}
	if !auth.VerifyPassword(got.PasswordHash, "sandi-baru-2") {
		t.Fatal("sandi baru tidak lolos verify")
	}
	if auth.VerifyPassword(got.PasswordHash, "sandi-lama-1") {
		t.Fatal("sandi lama masih lolos verify setelah reset")
	}

	if err := SetUserPassword(db, u.ID, "pendek"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SetUserPassword pendek err = %v, mau ErrInvalid", err)
	}
	if err := SetUserPassword(db, 999, "sandi-baru-2"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("SetUserPassword id asing err = %v, mau ErrUserNotFound", err)
	}
}

// TestDisableUser: user nonaktif tidak lagi Active, idempoten, dan id asing
// dilaporkan ErrUserNotFound.
func TestDisableUser(t *testing.T) {
	db := newTestDB(t)

	u, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-rahasia"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := DisableUser(db, u.ID); err != nil {
		t.Fatalf("DisableUser: %v", err)
	}
	got, err := UserByID(db, u.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if got.Active() {
		t.Fatal("user masih Active setelah DisableUser")
	}
	if got.DisabledAt == nil || *got.DisabledAt > time.Now().Unix() {
		t.Fatalf("disabled_at = %v, mau waktu sekarang", got.DisabledAt)
	}

	// Idempoten: disabled_at tidak bergeser dan tidak error.
	if err := DisableUser(db, u.ID); err != nil {
		t.Fatalf("DisableUser kedua: %v", err)
	}
	again, err := UserByID(db, u.ID)
	if err != nil {
		t.Fatalf("UserByID kedua: %v", err)
	}
	if again.DisabledAt == nil || *again.DisabledAt != *got.DisabledAt {
		t.Fatalf("disabled_at bergeser: %v → %v", got.DisabledAt, again.DisabledAt)
	}

	if err := DisableUser(db, 999); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("DisableUser id asing err = %v, mau ErrUserNotFound", err)
	}
}

// TestTouchUserLogin: last_login_at terisi, dan user yang sudah login tetap
// bisa login lagi (nilai terbarui).
func TestTouchUserLogin(t *testing.T) {
	db := newTestDB(t)

	u, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-rahasia"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := TouchUserLogin(db, u.ID); err != nil {
		t.Fatalf("TouchUserLogin: %v", err)
	}
	got, err := UserByID(db, u.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if got.LastLoginAt == nil {
		t.Fatal("last_login_at tidak terisi")
	}

	first := *got.LastLoginAt
	time.Sleep(1100 * time.Millisecond) // resolusi kolom: detik
	if err := TouchUserLogin(db, u.ID); err != nil {
		t.Fatalf("TouchUserLogin kedua: %v", err)
	}
	again, err := UserByID(db, u.ID)
	if err != nil {
		t.Fatalf("UserByID kedua: %v", err)
	}
	if again.LastLoginAt == nil || *again.LastLoginAt <= first {
		t.Fatalf("last_login_at tidak maju: %d → %v", first, again.LastLoginAt)
	}
}

// TestCountUsers: bertambah per akun dan mengabaikan akun nonaktif (yang
// dihitung adalah baris, bukan akun aktif — bootstrap memakai angka ini).
func TestCountUsers(t *testing.T) {
	db := newTestDB(t)

	if n, err := CountUsers(db); err != nil || n != 0 {
		t.Fatalf("CountUsers awal = %d (%v), mau 0", n, err)
	}
	u, err := CreateUser(db, CreateUserInput{Username: "owner", Password: "sandi-rahasia", Role: RoleOwner})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := DisableUser(db, u.ID); err != nil {
		t.Fatalf("DisableUser: %v", err)
	}
	if n, err := CountUsers(db); err != nil || n != 1 {
		t.Fatalf("CountUsers setelah 1 akun (nonaktif) = %d (%v), mau 1", n, err)
	}
}

// TestKeysByUser: hanya key milik user itu yang kembali; key tanpa user_id
// (baris lama) tidak pernah muncul.
func TestKeysByUser(t *testing.T) {
	db := newTestDB(t)

	bunda, err := CreateUser(db, CreateUserInput{Username: "bunda", Password: "sandi-rahasia"})
	if err != nil {
		t.Fatalf("CreateUser bunda: %v", err)
	}
	owner, err := CreateUser(db, CreateUserInput{Username: "owner", Password: "sandi-rahasia", Role: RoleOwner})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}

	mine, err := CreateKey(db, CreateOpts{Note: "key bunda", UserID: &bunda.ID})
	if err != nil {
		t.Fatalf("CreateKey bunda: %v", err)
	}
	theirs, err := CreateKey(db, CreateOpts{Note: "key owner", UserID: &owner.ID})
	if err != nil {
		t.Fatalf("CreateKey owner: %v", err)
	}
	orphan, err := CreateKey(db, CreateOpts{Note: "key lama tanpa user"})
	if err != nil {
		t.Fatalf("CreateKey tanpa user: %v", err)
	}

	got, err := KeysByUser(db, bunda.ID)
	if err != nil {
		t.Fatalf("KeysByUser: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("KeysByUser(bunda) = %d key, mau 1", len(got))
	}
	if got[0].ID != mine.ID {
		t.Fatalf("KeysByUser(bunda)[0].ID = %d, mau %d", got[0].ID, mine.ID)
	}
	if got[0].UserID == nil || *got[0].UserID != bunda.ID {
		t.Fatalf("UserID key bunda = %v, mau %d", got[0].UserID, bunda.ID)
	}

	// Key milik user lain dan key tanpa pemilik tidak ikut.
	for _, k := range got {
		if k.ID == theirs.ID || k.ID == orphan.ID {
			t.Fatalf("Key milik user lain ikut terbawa: %+v", k)
		}
	}

	// Key tanpa user_id tetap terbaca dari jalur biasa (deploy lama tidak mati).
	old, err := FindByKey(db, orphan.Plain)
	if err != nil {
		t.Fatalf("FindByKey key tanpa user: %v", err)
	}
	if old.UserID != nil {
		t.Fatalf("UserID key tanpa user = %v, mau nil", *old.UserID)
	}

	if got, err := KeysByUser(db, 999); err != nil || len(got) != 0 {
		t.Fatalf("KeysByUser id asing = %d (%v), mau 0", len(got), err)
	}
}

// TestRandomUserIDAndUsernameChange memverifikasi ID acak unik 9 digit,
// cek ketersediaan username (termasuk beda kapitalisasi milik sendiri), dan
// sinkronisasi subsonic_tokens saat username diperbarui.
func TestRandomUserIDAndUsernameChange(t *testing.T) {
	db := newTestDB(t)

	mkUser := func(name string) *User {
		t.Helper()
		var in CreateUserInput
		in.Username = name
		in.Password = strings.Repeat("k", 12) + "-" + name
		u, err := CreateUser(db, in)
		if err != nil {
			t.Fatalf("CreateUser %s: %v", name, err)
		}
		return u
	}
	u1 := mkUser("alpha")
	u2 := mkUser("beta")
	for _, id := range []int64{u1.ID, u2.ID} {
		if id < minRandomUserID || id > maxRandomUserID {
			t.Fatalf("user id %d tidak dalam rentang acak [%d, %d]", id, minRandomUserID, maxRandomUserID)
		}
	}
	if u1.ID == u2.ID {
		t.Fatalf("user id bentrok: %d", u1.ID)
	}
	if err := UpsertSubsonicToken(db, u1.ID, u1.Username, []byte("enc")); err != nil {
		t.Fatalf("UpsertSubsonicToken: %v", err)
	}

	if _, avail, valid, _, err := UsernameAvailable(db, "beta", u1.ID); err != nil || !valid || avail {
		t.Fatalf("cek beta = avail:%v valid:%v err:%v", avail, valid, err)
	}
	if _, avail, valid, _, err := UsernameAvailable(db, "ALPHA", u1.ID); err != nil || !valid || !avail {
		t.Fatalf("cek ALPHA milik sendiri = avail:%v valid:%v err:%v", avail, valid, err)
	}
	if _, avail, valid, _, err := UsernameAvailable(db, "bad name", u1.ID); err != nil || valid || avail {
		t.Fatalf("cek spasi = avail:%v valid:%v err:%v", avail, valid, err)
	}
	if _, avail, valid, _, err := UsernameAvailable(db, "gamma", u1.ID); err != nil || !valid || !avail {
		t.Fatalf("cek gamma = avail:%v valid:%v err:%v", avail, valid, err)
	}

	if _, err := UpdateUsername(db, u1.ID, "BETA"); !errors.Is(err, ErrUserExists) {
		t.Fatalf("UpdateUsername duplikat = %v, mau ErrUserExists", err)
	}
	if got, err := UpdateUsername(db, u1.ID, "gamma"); err != nil || got != "gamma" {
		t.Fatalf("UpdateUsername gamma = %q err=%v", got, err)
	}
	reloaded, err := UserByID(db, u1.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if reloaded.Username != "gamma" {
		t.Fatalf("username = %q, mau gamma", reloaded.Username)
	}
	subTok, err := GetSubsonicTokenByUser(db, u1.ID)
	if err != nil {
		t.Fatalf("GetSubsonicTokenByUser: %v", err)
	}
	if subTok.Username != "gamma" {
		t.Fatalf("subsonic username = %q, mau gamma", subTok.Username)
	}
}
