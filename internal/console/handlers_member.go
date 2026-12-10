package console

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

// ---- panel member (/saya) ------------------------------------------------
//
// Portal publik dihapus di Fase 3 (BANKSAL-agent-prompt.md §6.2). Yang tersisa
// adalah panel per akun: setiap orang masuk lewat /masuk lalu hanya melihat dan
// mengelola key miliknya sendiri. Otorisasi ditegakkan di sini (server), bukan
// hanya disembunyikan di template.

// handleSaya merender ringkasan akun: key milik saya + pemakaian hari ini.
func (s *server) handleSaya(w http.ResponseWriter, r *http.Request) {
	u, ok := s.sessionUser(w, r)
	if !ok {
		return
	}
	v := newViews(s.db, s.cfg)
	p, err := v.saya(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "saya", withFlash(p, r))
}

// handleSayaKeys merender daftar key milik akun yang sedang masuk.
func (s *server) handleSayaKeys(w http.ResponseWriter, r *http.Request) {
	u, ok := s.sessionUser(w, r)
	if !ok {
		return
	}
	v := newViews(s.db, s.cfg)
	p, err := v.sayaKeys(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "saya_key", withFlash(p, r))
}

// handleSayaCreate menerbitkan key baru milik akun yang sedang masuk. user_id
// diisi dari sesi — bukan dari form — jadi member tidak bisa membuat key atas
// nama orang lain.
//
// Urutan disengaja (audit §3.5): validasi bentuk lebih dulu, jatah
// buat_key_per_jam baru dicatat saat input sah dan key benar-benar terbit.
func (s *server) handleSayaCreate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.sessionUser(w, r)
	if !ok {
		return
	}
	settings := s.settings()

	nama := formValue(r, "nama")
	if nama == "" {
		s.renderSayaError(w, r, u, "Nama addon wajib diisi.", http.StatusBadRequest)
		return
	}
	if utf8.RuneCountInString(nama) > store.MaxNoteLen {
		s.renderSayaError(w, r, u,
			fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen), http.StatusBadRequest)
		return
	}

	// Batas pembuatan key kini milik panel (setelan buat_key_per_jam), dihitung
	// per akun — bukan per IP lagi, karena tidak ada lagi jalur anonim.
	if ok, wait := s.keys.Allow("buat:user:"+itoa64(u.ID), settings.BuatKeyPerJam, auth.KeyCreateWindow); !ok {
		s.renderSayaError(w, r, u, fmt.Sprintf(
			"Batas %d key per jam tercapai. Coba lagi dalam %d menit.",
			settings.BuatKeyPerJam, retryMinutesFromDur(wait)), http.StatusTooManyRequests)
		return
	}

	userID := u.ID
	created, err := store.CreateKey(s.db, store.CreateOpts{
		Note:   nama,
		Days:   settings.DurasiMaksimalKey,
		UserID: &userID,
	})
	if err != nil {
		slogError(r, err)
		s.renderSayaError(w, r, u, "Server tidak menjawab. Key tidak diterbitkan — coba lagi.",
			http.StatusInternalServerError)
		return
	}

	v := newViews(s.db, s.cfg)
	p, err := v.sayaKeys(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Member.Issued = &IssuedVM{
		Plain:     created.Plain,
		Name:      nama,
		Days:      settings.DurasiMaksimalKey,
		ExpiresAt: created.ExpiresAt,
	}
	p.Flash = &Flash{Kind: "success", Text: "API key baru diterbitkan"}
	s.render(w, r, "saya_key", p)
}

// handleSayaRevoke mencabut satu key milik sendiri. Key milik akun lain
// dijawab 404 — bukan 403 — mengikuti pola "key tidak dikenal = 404" yang
// dipakai listener addon: keberadaan key orang lain tidak boleh bocor (§6.3).
func (s *server) handleSayaRevoke(w http.ResponseWriter, r *http.Request) {
	u, ok := s.sessionUser(w, r)
	if !ok {
		return
	}
	id := atoi64(formValue(r, "id"))
	if id <= 0 {
		s.renderNotFound(w, r)
		return
	}

	k, err := store.FindByID(s.db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.renderNotFound(w, r)
			return
		}
		s.fail(w, r, err)
		return
	}
	if k.UserID == nil || *k.UserID != u.ID {
		s.renderNotFound(w, r)
		return
	}
	if err := store.RevokeByIDAs(s.db, id, &u.ID); err != nil {
		slogWarn(r, err)
		s.redirectFlash(w, r, "/saya/key", flashCabutGagal, "")
		return
	}
	s.redirectFlash(w, r, "/saya/key", flashCabut, "")
}

// renderSayaError merender ulang halaman daftar key dengan satu alert.
func (s *server) renderSayaError(w http.ResponseWriter, r *http.Request, u *store.User, msg string, status int) {
	v := newViews(s.db, s.cfg)
	p, err := v.sayaKeys(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Flash = &Flash{Kind: "error", Text: msg}
	p.StatusCode = status
	s.render(w, r, "saya_key", p)
}

// sessionUser mengambil akun pemilik sesi dari DB. Sesi yang menunjuk akun
// yang sudah hilang diperlakukan seperti sesi habis: cookie dibuang dan
// pengguna diarahkan ke /masuk.
func (s *server) sessionUser(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	sess, ok := auth.FromContext(r.Context())
	if !ok {
		if sess, ok = s.sess.Get(r); !ok {
			s.sess.Deny(w, r, auth.ReasonNoSession)
			return nil, false
		}
	}
	u, err := store.UserByID(s.db, sess.Identity.UserID)
	if err != nil {
		slogWarn(r, err)
		s.sess.Destroy(w, r)
		s.redirectFlash(w, r, "/masuk", flashSesi, "")
		return nil, false
	}
	if !u.Active() {
		s.sess.Destroy(w, r)
		s.redirectFlash(w, r, "/masuk", flashSesi, "")
		return nil, false
	}
	return u, true
}

// freshenBudget menaikkan angka pemakaian ke snapshot limits bila snapshot
// lebih baru (tidak pernah menjumlahkan: keduanya total hari itu).
func (s *server) freshenBudget(day string, dst *int64) {
	if dst == nil {
		return
	}
	if used := s.budgetUsed(day); used > *dst {
		*dst = used
	}
}

// itoa64 memformat id akun untuk kunci rate limit.
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }
