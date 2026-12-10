package console

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

// ---- login / logout -----------------------------------------------------

// handleLogin merender form login (username + password). Dipakai "/" dan
// "/masuk": portal publik dihapus, jadi "/" sekarang halaman masuk.
//
// Sesi yang sudah aktif diarahkan ke beranda perannya, bukan diakhiri diam-diam:
// keluar adalah aksi eksplisit lewat POST /keluar.
func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if sess, ok := s.sess.Get(r); ok {
		http.Redirect(w, r, s.homePath(sess), http.StatusSeeOther)
		return
	}
	v := newViews(s.db, s.cfg)
	s.render(w, r, "masuk", withFlash(v.login(r), r))
}

// homePath adalah beranda sesuai peran: owner ke panel admin, member ke /saya.
func (s *server) homePath(sess auth.Session) string {
	if sess.IsOwner() {
		return "/admin"
	}
	return "/saya"
}

// handleLoginPost memverifikasi username + password terhadap tabel users.
// Hanya akun aktif yang boleh masuk; pesan gagal seragam supaya username mana
// yang ada tidak bisa ditebak dari layar (§6.3). Jeda 15 menit setelah 5
// kegagalan beruntun dari IP yang sama tetap berlaku (§7.5, §9).
func (s *server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)

	// Sedang dijeda: tolak walau kata sandinya benar.
	if wait := s.login.Locked(ip); wait > 0 {
		s.renderLoginError(w, r, "", fmt.Sprintf(
			"Batas %d percobaan tercapai. Coba lagi dalam %d menit.",
			s.login.MaxFails(), auth.MinutesUntil(wait)), http.StatusTooManyRequests)
		return
	}

	username := formValue(r, "username")
	password := r.PostForm.Get("password")

	// Satu kegagalan = satu pesan. Username tidak dikenal, akun nonaktif, dan
	// sandi salah tidak dibedakan.
	u, ok := s.loginAttempt(w, r, username, password)
	if !ok {
		remaining, locked := s.login.Failed(ip)
		if locked > 0 {
			s.renderLoginError(w, r, username, fmt.Sprintf(
				"Batas %d percobaan tercapai. Coba lagi dalam %d menit.",
				s.login.MaxFails(), auth.MinutesUntil(locked)), http.StatusTooManyRequests)
			return
		}
		s.renderLoginError(w, r, username, fmt.Sprintf(
			"Username atau kata sandi salah. Sisa %d percobaan sebelum jeda 15 menit.", remaining),
			http.StatusUnauthorized)
		return
	}

	s.login.Reset(ip)
	sess := s.sess.NewSessionFor(w, r, auth.Identity{
		UserID:   u.ID,
		Username: u.Username,
		Role:     string(u.Role),
	})
	// Best-effort: gagal mencatat waktu login tidak boleh menggagalkan login.
	_ = store.TouchUserLogin(s.db, u.ID)

	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, s.homePath(sess), http.StatusSeeOther)
}

// loginAttempt memverifikasi satu percobaan login dan mengembalikan akun yang
// lolos (nil, false bila gagal).
//
// Username yang tidak ada tetap melewati satu verifikasi argon2id terhadap hash
// tiruan: tanpa itu, akun yang ada menjawab lebih lambat dan keberadaan sebuah
// username bisa ditebak dari waktu respons.
func (s *server) loginAttempt(w http.ResponseWriter, r *http.Request, username, password string) (*store.User, bool) {
	u, err := store.UserByName(s.db, username)
	if err != nil || u == nil || !u.Active() {
		auth.VerifyPassword(s.dummyPHC, password)
		return nil, false
	}
	if !auth.VerifyPassword(u.PasswordHash, password) {
		return nil, false
	}
	return u, true
}

// renderLoginError menampilkan form login lagi dengan pesan gagal. username
// dikembalikan ke field supaya tidak perlu diketik ulang.
func (s *server) renderLoginError(w http.ResponseWriter, r *http.Request, username, msg string, status int) {
	v := newViews(s.db, s.cfg)
	p := v.login(r)
	if p.Login == nil {
		p.Login = &LoginVM{}
	}
	p.Login.Username = username
	p.Login.Error = msg
	p.StatusCode = status
	s.render(w, r, "masuk", p)
}

// handleLogout menghapus sesi dan kembali ke halaman masuk. POST + CSRF supaya
// keluar tidak bisa dipicu dari tautan/gambar di halaman lain.
func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Semua POST lewat batas badan 64 KiB, termasuk yang tidak membaca form.
	if r.Body != nil && !s.sess.ParseForm(w, r) {
		return
	}
	s.sess.Destroy(w, r)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/masuk?flash=sesi", http.StatusSeeOther)
}

// ---- halaman admin ------------------------------------------------------

// handleRingkasan merender KPI, seri 7 hari, dan IP paling aktif dari DB.
func (s *server) handleRingkasan(w http.ResponseWriter, r *http.Request) {
	v := newViews(s.db, s.cfg)
	p, err := v.ringkasan(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.freshenBudget(v.day(), &p.Ringkasan.BudgetUsed)
	s.render(w, r, "admin_ringkasan", withFlash(p, r))
}

// handleKeys merender daftar key. ?id= (fallback non-HTMX dari dialog Edit)
// diarahkan ke halaman Edit, dan permintaan HTMX hanya menerima panelnya.
func (s *server) handleKeys(w http.ResponseWriter, r *http.Request) {
	if id := atoi64(r.URL.Query().Get("id")); id > 0 && r.URL.Query().Get("dialog") == "" {
		s.renderKeyEdit(w, r, id)
		return
	}

	v := newViews(s.db, s.cfg)
	p, err := v.keysPage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if htmx(r) {
		s.renderPartial(w, r, "keys_panel", withFlash(p, r))
		return
	}
	s.render(w, r, "admin_keys", withFlash(p, r))
}

// handleKeyEdit merender halaman fallback tanpa JavaScript.
func (s *server) handleKeyEdit(w http.ResponseWriter, r *http.Request) {
	s.renderKeyEdit(w, r, atoi64(r.PathValue("id")))
}

// renderKeyEdit merender halaman Edit untuk satu id.
func (s *server) renderKeyEdit(w http.ResponseWriter, r *http.Request, id int64) {
	v := newViews(s.db, s.cfg)
	p, err := v.keyEdit(r, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Key tidak ditemukan.", http.StatusNotFound)
			return
		}
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "admin_key_edit", withFlash(p, r))
}

// handleSettings merender form enam setelan. Feedback diambil dari kode flash
// hasil POST (bukan dari ?flash= teks bebas).
func (s *server) handleSettings(w http.ResponseWriter, r *http.Request) {
	v := newViews(s.db, s.cfg)
	p := v.settingsPage(r)
	if p.Settings != nil {
		p.Settings.Feedback = nil
		s.freshenBudget(v.day(), &p.Settings.BudgetUsed)
	}
	if f := flashFor(r); f != nil && p.Settings != nil {
		p.Settings.Feedback = f
	}
	s.render(w, r, "admin_pengaturan", p)
}

// handleDialog mengirim markup satu dialog untuk htmx (hx-get -> #dialog-slot).
func (s *server) handleDialog(w http.ResponseWriter, r *http.Request) {
	v := newViews(s.db, s.cfg)
	name := r.PathValue("name")
	lim := limitsOf(v.settings())
	id := atoi64(r.URL.Query().Get("id"))

	target, err := v.dialogTarget(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	switch name {
	case "tambah":
		s.renderPartial(w, r, "dialog_tambah", &Page{Keys: &KeysVM{Limits: lim, Dialog: "tambah"}})
	case "edit":
		if target == nil {
			http.Error(w, "Key tidak ditemukan.", http.StatusNotFound)
			return
		}
		s.renderPartial(w, r, "dialog_edit", &Page{Keys: &KeysVM{Limits: lim, Dialog: "edit", Target: target}})
	case "hapus":
		if target == nil {
			http.Error(w, "Key tidak ditemukan.", http.StatusNotFound)
			return
		}
		s.renderPartial(w, r, "dialog_hapus", &Page{Keys: &KeysVM{Dialog: "hapus", Target: target}})
	default:
		http.NotFound(w, r)
	}
}

// dialogTarget membaca satu key untuk dialog edit/hapus (nil = tidak ada id).
func (v *views) dialogTarget(id int64) (*KeyRow, error) {
	if id <= 0 {
		return nil, nil
	}
	k, err := store.FindByID(v.db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	row := keyRow(k, v.now.Unix())
	return &row, nil
}

// ---- POST admin: terbitkan ----------------------------------------------

// handleAdminCreate menerbitkan key buatan admin (password_hash NULL) dengan
// durasi mengikuti settings. Sukses menampilkan dialog "API Key Terbit" berisi
// key sekali-tampil: partial untuk HTMX, halaman penuh untuk form biasa.
func (s *server) handleAdminCreate(w http.ResponseWriter, r *http.Request) {
	settings := s.settings()
	opts, err := s.createOpts(r, settings)
	if err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}

	created, err := store.CreateKey(s.db, opts)
	if err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}

	v := newViews(s.db, s.cfg)
	p, err := v.keysPage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.Keys.Dialog = "terbit"
	p.Keys.Issued = &IssuedVM{
		Plain:     created.Plain,
		Name:      opts.Note,
		Days:      settings.DurasiMaksimalKey,
		ExpiresAt: created.ExpiresAt,
	}

	if htmx(r) {
		s.renderPartial(w, r, "dialog_key_terbit", p)
		return
	}
	// Kredensial sekali-tampil: 200 dengan dialog terbuka, bukan redirect
	// (redirect akan membuang key dari respons).
	s.render(w, r, "admin_keys", p)
}

// createOpts membaca form Tambah dan menerjemahkannya ke store.CreateOpts.
// daily_gb di form berlabel GB dan boleh desimal; disimpan sebagai MB di DB.
// Satu satuan, satu tempat konversi: jangan biarkan template mengirim MB ke
// field GB (itu bug audit §3.1 yang melipatgandakan override 1024×).
func (s *server) createOpts(r *http.Request, settings store.Settings) (store.CreateOpts, error) {
	nama := formValue(r, "nama")
	if nama == "" {
		return store.CreateOpts{}, fmt.Errorf("%w: nama wajib diisi", store.ErrInvalid)
	}
	if len([]rune(nama)) > store.MaxNoteLen {
		return store.CreateOpts{}, fmt.Errorf("%w: nama > %d karakter", store.ErrInvalid, store.MaxNoteLen)
	}

	opts := store.CreateOpts{
		Note:      nama,
		Days:      settings.DurasiMaksimalKey,
		Unlimited: formValue(r, "unlimited") == "1",
	}
	if r.PostForm.Has("daily_tracks") {
		n, ok := formInt(r, "daily_tracks")
		if !ok || n < 0 {
			return store.CreateOpts{}, fmt.Errorf("%w: daily_tracks", store.ErrInvalid)
		}
		if n > 0 {
			opts.DailyTracks = &n
		}
	}
	if r.PostForm.Has("daily_gb") {
		mb, err := gbField(r, "daily_gb")
		if err != nil {
			return store.CreateOpts{}, fmt.Errorf("%w: daily_gb", store.ErrInvalid)
		}
		if mb > 0 {
			// Override di atas budget global tidak berarti apa pun (§7.3: yang
			// lebih longgar dari global di-clamp), jadi ditolak terang-terangan
			// daripada tersimpan sebagai angka yang menyesatkan di layar.
			if mb > settings.BudgetHarian*1024 {
				return store.CreateOpts{}, fmt.Errorf("%w: daily_gb %d MB > budget %d GB",
					store.ErrInvalid, mb, settings.BudgetHarian)
			}
			opts.DailyMB = &mb
		}
	}
	if r.PostForm.Has("slots") {
		slots, ok := formInt(r, "slots")
		if !ok || slots < 0 {
			return store.CreateOpts{}, fmt.Errorf("%w: slots", store.ErrInvalid)
		}
		if slots > 0 {
			opts.Slots = &slots
		}
	}
	return opts, nil
}

// handleAdminUpdate menerapkan perubahan satu key: nama, status, masa berlaku,
// slots, kuota track, batas data, dan unlimited. Nilai di atas batas ditolak
// tanpa mengubah apa pun (store memvalidasi semua field sebelum satu UPDATE).
func (s *server) handleAdminUpdate(w http.ResponseWriter, r *http.Request) {
	id := atoi64(r.PathValue("id"))
	if id == 0 {
		id = atoi64(formValue(r, "id"))
	}
	if id <= 0 {
		s.adminError(w, r, "/admin/key", fmt.Errorf("%w: id kosong", store.ErrInvalid))
		return
	}

	patch, err := s.updatePatch(r, id, s.settings())
	if err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	if err := store.UpdateKey(s.db, id, patch); err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	s.redirectFlash(w, r, "/admin/key", flashUbah, "")
}

// updatePatch membaca form Edit. Angka 0 berarti "hapus override" (ikut global)
// dan hari kosong berarti masa berlaku tidak diubah.
func (s *server) updatePatch(r *http.Request, id int64, settings store.Settings) (store.KeyPatch, error) {
	var patch store.KeyPatch

	if r.PostForm.Has("nama") {
		note := formValue(r, "nama")
		if len([]rune(note)) > store.MaxNoteLen {
			return patch, fmt.Errorf("%w: nama > %d karakter", store.ErrInvalid, store.MaxNoteLen)
		}
		patch.Note = &note
	}
	if raw := formValue(r, "status"); raw != "" {
		st := store.Status(raw)
		if !st.Valid() || st == store.Kedaluwarsa {
			return patch, fmt.Errorf("%w: status %q", store.ErrInvalid, raw)
		}
		patch.Status = &st
	}
	if raw := formValue(r, "hari"); raw != "" {
		n, err := atoiStrict(raw)
		if err != nil {
			return patch, fmt.Errorf("%w: hari %q", store.ErrInvalid, raw)
		}
		patch.Days = &n
	}
	if r.PostForm.Has("unlimited") {
		on := formValue(r, "unlimited") == "1"
		patch.Unlimited = &on
	}
	if r.PostForm.Has("daily_tracks") {
		n, ok := formInt(r, "daily_tracks")
		if !ok || n < 0 {
			return patch, fmt.Errorf("%w: daily_tracks", store.ErrInvalid)
		}
		patch.DailyTracks = &n
	}
	if r.PostForm.Has("daily_gb") {
		mb, err := gbField(r, "daily_gb")
		if err != nil {
			return patch, fmt.Errorf("%w: daily_gb", store.ErrInvalid)
		}
		// Alasan sama dengan Create: angka di atas budget global tidak
		// memperketat apa pun.
		if mb > settings.BudgetHarian*1024 {
			return patch, fmt.Errorf("%w: daily_gb %d MB > budget %d GB",
				store.ErrInvalid, mb, settings.BudgetHarian)
		}
		patch.DailyMB = &mb
	}
	if r.PostForm.Has("slots") {
		n, ok := formInt(r, "slots")
		if !ok || n < 0 {
			return patch, fmt.Errorf("%w: slots", store.ErrInvalid)
		}
		patch.Slots = &n
	}
	return patch, nil
}

// ---- POST admin: status & hapus ----------------------------------------

// handleRevokeID mencabut satu key (soft).
func (s *server) handleRevokeID(w http.ResponseWriter, r *http.Request) {
	if err := store.RevokeByID(s.db, s.formID(r)); err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	s.adminDone(w, r, flashCabut)
}

// handleRestoreID membatalkan pencabutan.
func (s *server) handleRestoreID(w http.ResponseWriter, r *http.Request) {
	if err := store.RestoreByID(s.db, s.formID(r)); err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	s.adminDone(w, r, flashPulihkan)
}

// handleDeleteID menghapus key permanen beserta usage-nya.
func (s *server) handleDeleteID(w http.ResponseWriter, r *http.Request) {
	id := s.formID(r)
	if err := store.DeleteByID(s.db, id); err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	s.adminDone(w, r, flashHapus)
}

// handleRevokeAll mencabut semua key yang belum dicabut.
func (s *server) handleRevokeAll(w http.ResponseWriter, r *http.Request) {
	if _, err := store.RevokeAll(s.db); err != nil {
		s.adminError(w, r, "/admin/key", err)
		return
	}
	s.adminDone(w, r, flashCabutSemua)
}

// formID mengambil id key dari path (/admin/key/{id}) atau dari form.
func (s *server) formID(r *http.Request) int64 {
	if id := atoi64(r.PathValue("id")); id > 0 {
		return id
	}
	return atoi64(formValue(r, "id"))
}

// adminDone menjawab aksi admin yang berhasil: HTMX menerima panel terbaru plus
// toast, form biasa menerima redirect 303 dengan kode flash.
func (s *server) adminDone(w http.ResponseWriter, r *http.Request, code string) {
	if !htmx(r) {
		s.redirectFlash(w, r, "/admin/key", code, "")
		return
	}
	s.renderKeysPanel(w, r, flashText[code])
}

// adminError menjawab kegagalan aksi admin. Copy selalu "Nilai tidak valid"
// (03 States) tanpa membocorkan detail internal; rinciannya masuk log.
func (s *server) adminError(w http.ResponseWriter, r *http.Request, path string, err error) {
	slogWarn(r, err)
	if htmx(r) && !errors.Is(err, store.ErrNotFound) {
		s.renderKeysPanel(w, r, flashText[flashGagal])
		return
	}
	s.redirectFlash(w, r, path, flashGagal, "")
}

// renderKeysPanel menulis panel daftar key terbaru beserta satu toast, dipakai
// jawaban HTMX setelah aksi admin.
func (s *server) renderKeysPanel(w http.ResponseWriter, r *http.Request, f *Flash) {
	v := newViews(s.db, s.cfg)
	p, err := v.keysPage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	var buf bytes.Buffer
	if err := s.partials.ExecuteTemplate(&buf, "keys_panel", p); err != nil {
		s.fail(w, r, fmt.Errorf("console: render panel key: %w", err))
		return
	}
	if f != nil {
		buf.WriteString(`<div class="toast-stack">`)
		if err := s.partials.ExecuteTemplate(&buf, "toast", f); err != nil {
			slogWarn(r, err)
		}
		buf.WriteString(`</div>`)
	}
	w.Header().Set("HX-Trigger", "bd:refresh")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// ---- POST admin: pengaturan --------------------------------------------

// settingsField adalah satu field form pengaturan beserta label manusianya.
type settingsField struct {
	Key   string
	Label string
}

// settingsFields adalah enam setelan yang boleh diubah admin (§4).
var settingsFields = []settingsField{
	{store.SettingDurasiMaksimalKey, "Durasi maksimal"},
	{store.SettingKuotaPerIP, "Kuota per IP"},
	{store.SettingKuotaMaksPerKey, "Kuota maksimal per key"},
	{store.SettingBudgetHarian, "Budget harian"},
	{store.SettingStreamBersamaan, "Stream bersamaan"},
	{store.SettingBuatKeyPerJam, "Pembuatan key per jam"},
}

// handleSettingsPost menyimpan enam setelan. Validasi dilakukan sebelum satu
// baris pun ditulis; gagal = nilai lama tetap dipakai dan pesan per field
// dikirim lewat kode flash.
func (s *server) handleSettingsPost(w http.ResponseWriter, r *http.Request) {
	values := make(map[string]string, len(settingsFields))
	for _, f := range settingsFields {
		raw := formValue(r, f.Key)
		if raw == "" {
			s.redirectFlash(w, r, "/admin/pengaturan", flashInvalid, f.Key)
			return
		}
		n, err := atoiStrict(raw)
		if err != nil || n < 1 {
			s.redirectFlash(w, r, "/admin/pengaturan", flashInvalid, f.Key)
			return
		}
		if f.Key == store.SettingDurasiMaksimalKey && n > 30 {
			s.redirectFlash(w, r, "/admin/pengaturan", flashInvalid, f.Key)
			return
		}
		values[f.Key] = raw
	}

	if err := store.SetSettings(s.db, values); err != nil {
		slogWarn(r, err)
		// SetSettings memvalidasi semua nilai dulu; tidak ada yang berubah.
		s.redirectFlash(w, r, "/admin/pengaturan", flashInvalid, store.SettingDurasiMaksimalKey)
		return
	}
	// Berlaku untuk request berikutnya (§4): cache settings dibuang di sini.
	store.Invalidate()
	s.redirectFlash(w, r, "/admin/pengaturan", flashSimpan, "")
}

// ---- util kecil ---------------------------------------------------------

// atoiStrict mem-parse bilangan bulat tanpa fallback diam-diam.
func atoiStrict(raw string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(raw))
}

// gbField membaca field berlabel GB (boleh "1", "1.5", atau "1,5") dan
// mengembalikan MB bulat. Kosong = 0 (hapus override).
func gbField(r *http.Request, name string) (int, error) {
	raw := strings.ReplaceAll(formValue(r, name), ",", ".")
	if raw == "" {
		return 0, nil
	}
	gb, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(gb) || math.IsInf(gb, 0) || gb < 0 {
		return 0, fmt.Errorf("nilai GB %q tidak valid", raw)
	}
	return int(math.Round(gb * 1024)), nil
}
