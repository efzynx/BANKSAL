package console

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/efzynx/bd-addon/internal/auth"
	"github.com/efzynx/bd-addon/internal/store"
)

// handlePortal merender portal publik. Data yang tampil: enam angka settings,
// pemakaian budget hari ini, dan hasil cek key bila ?k= atau ?cek= diberikan.
func (s *server) handlePortal(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "portal", s.portalPage(r))
}

// portalPage membangun view model portal dengan data nyata dari settings, DB,
// dan (bila ada) satu key yang sedang dicek.
func (s *server) portalPage(r *http.Request) *Page {
	v := newViews(s.db, s.cfg)
	p := v.portal(r)

	// Tiket menyebut parameter ?k=; markup Fase 4 memakai ?cek=. Keduanya
	// diterima supaya kontrak dokumen dan form yang ada tetap jalan.
	if p.Portal.Check == nil {
		key := strings.TrimSpace(r.URL.Query().Get("k"))
		if key == "" {
			key = strings.TrimSpace(r.PostForm.Get("k"))
		}
		if key != "" {
			p.Portal.CheckValue = key
			p.Portal.Check = v.check(r, key, v.settings())
		}
	}

	// Pemakaian budget: DB adalah catatan resmi, snapshot limits dipakai bila
	// lebih baru (flusher menulis tiap 5 detik).
	if p.Portal.Check != nil {
		s.freshenBudget(v.day(), &p.Portal.Check.BudgetUsed)
	}
	return withFlash(p, r)
}

// handlePortalPost adalah pintu satu-satunya untuk form portal yang ada di
// markup Fase 4: form buat dan form hapus sama-sama menunjuk action="/". Field
// yang dikirim menentukan aksi, jadi tidak ada route tambahan yang perlu
// ditambahkan ke template.
func (s *server) handlePortalPost(w http.ResponseWriter, r *http.Request) {
	switch {
	case formValue(r, "key") != "" && formValue(r, "nama") == "":
		s.handleRevoke(w, r)
	case formValue(r, "nama") != "":
		s.handleCreate(w, r)
	case formValue(r, "cek") != "" || formValue(r, "k") != "":
		s.handleCheck(w, r)
	default:
		http.Error(w, "Formulir tidak dikenal.", http.StatusBadRequest)
	}
}

// handleCreate menerbitkan key portal: validasi bentuk, rate limit per IP,
// simpan (sha256 + argon2id), lalu render halaman yang sama dengan kredensial
// inline. Kredensial harus tampil sekali, jadi jalur ini sengaja 200, bukan
// redirect.
//
// Urutannya disengaja (audit §3.5): percobaan yang gagal validasi tidak boleh
// memakan jatah buat_key_per_jam — salah ketik password tidak boleh mengunci
// pengguna sah selama satu jam. Jatah baru dicatat saat input sudah sah dan key
// benar-benar akan dibuat.
func (s *server) handleCreate(w http.ResponseWriter, r *http.Request) {
	settings := s.settings()

	nama := formValue(r, "nama")
	password := r.PostForm.Get("password")

	// 1. Validasi bentuk input.
	if nama == "" {
		s.renderFormError(w, r, "Nama addon wajib diisi.")
		return
	}
	if utf8.RuneCountInString(nama) > store.MaxNoteLen {
		s.renderFormError(w, r, fmt.Sprintf("Nama addon maksimal %d karakter.", store.MaxNoteLen))
		return
	}
	if utf8.RuneCountInString(password) < store.MinPasswordLen {
		s.renderFormError(w, r, fmt.Sprintf("Password Key minimal %d karakter.", store.MinPasswordLen))
		return
	}

	// 2. Rate limit: sliding window buat_key_per_jam per IP (§7.5).
	if ok, wait := s.keys.Allow("buat:"+s.clientIP(r), settings.BuatKeyPerJam, auth.KeyCreateWindow); !ok {
		p := s.portalPage(r)
		p.Flash = &Flash{
			Kind: "warning",
			Text: fmt.Sprintf("Batas %d key per jam tercapai. Coba lagi dalam %d menit.",
				settings.BuatKeyPerJam, retryMinutesFromDur(wait)),
		}
		p.StatusCode = http.StatusTooManyRequests
		s.render(w, r, "portal", p)
		return
	}

	// 3. Terbitkan. Durasi selalu durasi_maksimal_key; tidak ada input tanggal
	// dari klien (§2).
	created, err := store.CreateKey(s.db, store.CreateOpts{
		Note:     nama,
		Days:     settings.DurasiMaksimalKey,
		Password: password,
	})
	if err != nil {
		s.portalFailure(w, r, err)
		return
	}

	// Key portal TIDAK diikat ke alamat pembuatnya: key adalah tiket, bukan
	// identitas, dan spec §2 tidak mewajibkan binding (audit §3.6). Baris lama
	// yang sudah punya ip_hash tetap ditegakkan lewat store.MatchesIP.
	p := s.portalPage(r)
	p.Portal.Issued = &IssuedVM{
		Plain:     created.Plain,
		Name:      nama,
		Days:      settings.DurasiMaksimalKey,
		ExpiresAt: created.ExpiresAt,
	}
	p.Flash = &Flash{Kind: "success", Text: "API key baru diterbitkan"}
	s.render(w, r, "portal", p)
}

// handleCheck menjawab status satu key: valid / tidak valid / kedaluwarsa /
// budget habis. Tidak pernah membocorkan password atau hash.
func (s *server) handleCheck(w http.ResponseWriter, r *http.Request) {
	key := formValue(r, "key")
	if key == "" {
		key = formValue(r, "cek")
	}
	if key == "" {
		key = formValue(r, "k")
	}

	v := newViews(s.db, s.cfg)
	p := s.portalPage(r)
	if key != "" {
		p.Portal.CheckValue = key
		p.Portal.Check = v.check(r, key, v.settings())
		if p.Portal.Check != nil {
			s.freshenBudget(v.day(), &p.Portal.Check.BudgetUsed)
		}
	}
	if htmx(r) {
		s.renderPartial(w, r, "cek_result", p)
		return
	}
	s.render(w, r, "portal", p)
}

// handleRevoke mencabut key portal (soft) setelah Password Key diverifikasi.
// Gagal selalu memberi pesan yang sama — key tidak ada dan password salah tidak
// bisa dibedakan dari luar.
func (s *server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	key := formValue(r, "key")
	password := r.PostForm.Get("password")

	err := store.RevokeWithPassword(s.db, key, password)
	if err != nil {
		s.redirectFlash(w, r, "/", flashCabutGagal, "")
		return
	}
	s.redirectFlash(w, r, "/", flashCabut, "")
}

// renderFormError menampilkan portal lagi dengan alert kesalahan validasi.
// Status 400: form tidak diterima, tidak ada key yang terbit.
func (s *server) renderFormError(w http.ResponseWriter, r *http.Request, msg string) {
	p := s.portalPage(r)
	p.Flash = &Flash{Kind: "error", Text: msg}
	p.StatusCode = http.StatusBadRequest
	s.render(w, r, "portal", p)
}

// portalFailure menangani kegagalan server saat membuat key: copy States
// "Server tidak menjawab. Key tidak diterbitkan — coba lagi." + 500.
func (s *server) portalFailure(w http.ResponseWriter, r *http.Request, err error) {
	slogError(r, err)
	p := s.portalPage(r)
	p.Flash = &Flash{Kind: "error", Text: "Server tidak menjawab. Key tidak diterbitkan — coba lagi."}
	p.StatusCode = http.StatusInternalServerError
	s.render(w, r, "portal", p)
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
