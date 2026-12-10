package console

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

// ---- admin: akun (owner) -------------------------------------------------
//
// Tiga rute ini hanya untuk owner; penegakannya ada di middleware ownerOnly/
// ownerPOST (BANKSAL-agent-prompt.md §6.3). Handler tidak perlu memeriksa peran
// lagi, tetapi tetap memeriksa hal yang tidak bisa dilihat middleware:
// akun mana yang sedang disentuh.

// handleUsers merender daftar akun beserta form buat/ubah.
func (s *server) handleUsers(w http.ResponseWriter, r *http.Request) {
	sess, _ := auth.FromContext(r.Context())
	v := newViews(s.db, s.cfg)
	p, err := v.usersPage(r, sess.Identity.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "admin_pengguna", withFlash(p, r))
}

// handleUserCreate membuat akun baru. Username unik (COLLATE NOCASE) dan
// kata sandi minimum ditegakkan store; kegagalan tidak mengubah apa pun.
func (s *server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	username := formValue(r, "username")
	display := formValue(r, "display")
	role := store.Role(formValue(r, "role"))
	password := r.PostForm.Get("password")

	if role == "" {
		role = store.RoleMember
	}
	if !role.Valid() {
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
		return
	}

	u, err := store.CreateUser(s.db, store.CreateUserInput{
		Username:    username,
		DisplayName: display,
		Password:    password,
		Role:        role,
	})
	if err != nil {
		if errors.Is(err, store.ErrUserExists) {
			// Pesan khusus: satu-satunya kegagalan yang bisa diperbaiki
			// pengguna tanpa menebak.
			s.redirectFlash(w, r, "/admin/pengguna", flashUserAda, "")
			return
		}
		slogWarn(r, err)
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
		return
	}
	_ = u
	s.redirectFlash(w, r, "/admin/pengguna", flashUserBuat, "")
}

// handleUserUpdate menonaktifkan akun atau mereset kata sandinya.
func (s *server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	sess, _ := auth.FromContext(r.Context())

	id := atoi64(formValue(r, "id"))
	if id <= 0 {
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
		return
	}

	switch formValue(r, "aksi") {
	case "nonaktifkan":
		// Menonaktifkan diri sendiri akan mengunci owner terakhir dari
		// panelnya sendiri; itu tidak pernah disengaja lewat satu klik.
		if id == sess.Identity.UserID {
			s.redirectFlash(w, r, "/admin/pengguna", flashUserDiri, "")
			return
		}
		if err := store.DisableUser(s.db, id); err != nil {
			s.userUpdateError(w, r, err)
			return
		}
		// Sesi yang sudah ada tidak boleh bertahan melewati penonaktifan.
		s.sess.DestroyUser(id)
		s.redirectFlash(w, r, "/admin/pengguna", flashUserNonaktif, "")

	case "reset":
		password := r.PostForm.Get("password")
		if err := store.SetUserPassword(s.db, id, password); err != nil {
			s.userUpdateError(w, r, err)
			return
		}
		// Sandi lama tidak berlaku lagi: sesi lama ikut dibuang. Sesi owner
		// sendiri tidak mungkin ada di sini karena id != diri sendiri untuk
		// kasus yang masuk akal; kalau owner mereset dirinya, ia diminta
		// masuk ulang — itu perilaku yang benar.
		s.sess.DestroyUser(id)
		s.redirectFlash(w, r, "/admin/pengguna", flashUserReset, "")

	default:
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
	}
}

// userUpdateError memetakan kegagalan store ke flash yang jujur.
func (s *server) userUpdateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrUserNotFound):
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
	case errors.Is(err, store.ErrInvalid):
		slogWarn(r, err)
		s.redirectFlash(w, r, "/admin/pengguna", flashInvalidSandi, "")
	default:
		slogError(r, fmt.Errorf("console: ubah user: %w", err))
		s.redirectFlash(w, r, "/admin/pengguna", flashGagal, "")
	}
}
