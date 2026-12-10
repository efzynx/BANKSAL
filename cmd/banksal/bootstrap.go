package main

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/efzynx/banksal/internal/store"
)

// bootstrapOwner menegakkan invarian "selalu ada akun owner" saat boot.
//
// Aturannya (docs/ARCHITECTURE.md §6):
//   - tabel users kosong → buat user `owner` (display "Owner", role owner)
//     dengan kata sandi dari BANKSAL_ADMIN_PASSWORD. Ini yang membuat instalasi
//     lama tetap bisa masuk setelah portal publik dimatikan.
//   - BANKSAL_ADMIN_PASSWORD kosong dan belum ada user → boot gagal dengan
//     pesan yang menyebut nama env-nya, bukan error argon2id yang membingungkan.
//   - sudah ada user → tidak menimpa apa pun, termasuk kalau sudah ada user
//     bernama `owner` dengan sandi lain. Password env hanya dipakai sekali,
//     saat transisi; setelah itu sandi dikelola lewat panel.
//
// Mengembalikan (created, err): created true berarti akun owner baru dibuat.
func bootstrapOwner(db *sql.DB, adminPassword string) (bool, error) {
	if db == nil {
		return false, errors.New("bootstrap owner: db nil")
	}
	n, err := store.CountUsers(db)
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if adminPassword == "" {
		return false, errors.New("bootstrap owner: BANKSAL_ADMIN_PASSWORD wajib diisi saat tabel users masih kosong")
	}

	_, err = store.CreateUser(db, store.CreateUserInput{
		Username:    "owner",
		DisplayName: "Owner",
		Password:    adminPassword,
		Role:        store.RoleOwner,
	})
	if err != nil {
		// Dua proses boot bersamaan bisa balapan di antara CountUsers dan
		// INSERT; yang kalah mendapat ErrUserExists dan itu bukan kegagalan —
		// owner-nya sudah ada, dibuat oleh proses yang menang.
		if errors.Is(err, store.ErrUserExists) {
			return false, nil
		}
		return false, fmt.Errorf("bootstrap owner: %w", err)
	}
	return true, nil
}
