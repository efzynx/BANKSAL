package console

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/store"
)

// Kode flash yang dikenal. Sengaja berupa kode, bukan teks bebas di URL: URL
// hanya membawa satu kata kunci, teksnya diambil dari tabel ini, jadi tidak ada
// teks pengguna yang bisa dipantulkan ke halaman (XSS).
const (
	flashSimpan     = "simpan"
	flashInvalid    = "invalid"
	flashBelum      = "belum"
	flashBuat       = "buat"
	flashUbah       = "ubah"
	flashCabut      = "cabut"
	flashPulihkan   = "pulihkan"
	flashHapus      = "hapus"
	flashCabutSemua = "cabut-semua"
	flashGagal      = "gagal"
	flashCabutGagal = "cabut-gagal"
	flashSesi       = "sesi"
	flashDitolak    = "ditolak"

	// Flash panel akun (Fase 3).
	flashUserBuat     = "user-buat"
	flashUserAda      = "user-ada"
	flashUserNonaktif = "user-nonaktif"
	flashUserReset    = "user-reset"
	flashUserDiri     = "user-diri"
	flashInvalidSandi = "invalid-sandi"

	// Flash penjelajah storage (Fase 4).
	flashIndeks       = "indeks"
	flashIndeksGagal  = "indeks-gagal"
	flashIndeksKosong = "indeks-kosong"
)

// flashText memetakan kode ke copy. Sumber copy: halaman 03 States
// (design/build.py) — jangan dikarang ulang saat implementasi.
var flashText = map[string]*Flash{
	flashSimpan:     {Kind: "success", Text: "Pengaturan disimpan. Berlaku untuk request berikutnya."},
	flashInvalid:    {Kind: "error", Text: "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai."},
	flashBelum:      {Kind: "info", Text: "Ada perubahan yang belum disimpan."},
	flashBuat:       {Kind: "success", Text: "API key baru diterbitkan"},
	flashUbah:       {Kind: "success", Text: "Perubahan disimpan."},
	flashCabut:      {Kind: "success", Text: "API key dicabut."},
	flashPulihkan:   {Kind: "success", Text: "API key dipulihkan."},
	flashHapus:      {Kind: "success", Text: "API key dihapus permanen."},
	flashCabutSemua: {Kind: "success", Text: "Semua API key dicabut."},
	flashGagal:      {Kind: "error", Text: "Nilai tidak valid"},
	flashCabutGagal: {Kind: "error", Text: "Key tidak bisa dicabut"},
	flashSesi:       {Kind: "warning", Text: "Sesi berakhir. Masuk lagi untuk melanjutkan."},
	flashDitolak:    {Kind: "error", Text: "Halaman ini hanya untuk operator."},

	flashUserBuat:     {Kind: "success", Text: "Akun baru dibuat."},
	flashUserAda:      {Kind: "error", Text: "Username itu sudah dipakai. Pilih yang lain."},
	flashUserNonaktif: {Kind: "success", Text: "Akun dinonaktifkan dan sesinya diakhiri."},
	flashUserReset:    {Kind: "success", Text: "Kata sandi diperbarui. Akun itu diminta masuk lagi."},
	flashUserDiri:     {Kind: "error", Text: "Akun sendiri tidak bisa dinonaktifkan dari halaman ini."},
	flashInvalidSandi: {Kind: "error", Text: "Kata sandi terlalu pendek. Minimal 8 karakter."},

	flashIndeks:       {Kind: "success", Text: "Objek diindeks ke katalog."},
	flashIndeksGagal:  {Kind: "error", Text: "Objek tidak bisa diindeks. Lihat log server untuk sebabnya."},
	flashIndeksKosong: {Kind: "info", Text: "Tidak ada objek yang dipilih atau belum terindeks di halaman ini."},
}

// flashFieldText adalah varian pesan per field untuk POST pengaturan yang
// nilainya di luar rentang (§4). Durasi memakai copy States apa adanya; field
// lain memakai padanan dengan pola yang sama: apa yang salah, lalu "Nilai lama
// dipakai."
var flashFieldText = map[string]*Flash{
	store.SettingDurasiMaksimalKey: {Kind: "error", Text: "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai."},
	store.SettingKuotaPerIP:        {Kind: "error", Text: "Kuota per IP harus lebih dari 0. Nilai lama dipakai."},
	store.SettingKuotaMaksPerKey:   {Kind: "error", Text: "Kuota maksimal per key harus lebih dari 0. Nilai lama dipakai."},
	store.SettingBudgetHarian:      {Kind: "error", Text: "Budget harian harus lebih dari 0. Nilai lama dipakai."},
	store.SettingStreamBersamaan:   {Kind: "error", Text: "Stream bersamaan harus lebih dari 0. Nilai lama dipakai."},
	store.SettingBuatKeyPerJam:     {Kind: "error", Text: "Pembuatan key per jam harus lebih dari 0. Nilai lama dipakai."},
}

// flashFor membaca ?flash=<kode>&p=<field> menjadi pesan sekali-tampil.
func flashFor(r *http.Request) *Flash {
	if r == nil {
		return nil
	}
	q := r.URL.Query()
	code := strings.TrimSpace(q.Get("flash"))
	if code == "" {
		return nil
	}
	if code == flashInvalid {
		if f, ok := flashFieldText[strings.TrimSpace(q.Get("p"))]; ok {
			return f
		}
	}
	if f, ok := flashText[code]; ok {
		return f
	}
	return nil
}

// withFlash memasang flash pada Page (dipanggil handler setelah view model
// dibangun, supaya view.go milik Fase 4 tidak perlu diubah).
func withFlash(p *Page, r *http.Request) *Page {
	if p == nil {
		return p
	}
	if f := flashFor(r); f != nil {
		p.Flash = f
	}
	return p
}

// redirectFlash mengirim 303 ke path dengan kode flash. Post/Redirect/Get:
// refresh tidak mengulang POST.
func (s *server) redirectFlash(w http.ResponseWriter, r *http.Request, path, code, field string) {
	q := url.Values{}
	if code != "" {
		q.Set("flash", code)
	}
	if field != "" {
		q.Set("p", field)
	}
	if enc := q.Encode(); enc != "" {
		if strings.Contains(path, "?") {
			path += "&" + enc
		} else {
			path += "?" + enc
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, path, http.StatusSeeOther)
}

// denied merender halaman 403 memakai komponen "Akses ditolak" (§10 States).
func (s *server) denied(w http.ResponseWriter, r *http.Request, reason string) {
	if reason == auth.ReasonNoSession {
		// Sesi habis: pesan "sesi berakhir" lebih tepat daripada "bukan admin".
		s.renderDenied(w, r, flashText[flashSesi], http.StatusForbidden)
		return
	}
	s.renderDenied(w, r, flashText[flashDitolak], http.StatusForbidden)
}

// renderDenied merender satu halaman 403 minimal: header keamanan sudah
// dipasang middleware, CSS embed dipakai ulang, dan isinya hanya komponen
// alert milik desain (tidak ada data, tidak perlu sesi).
func (s *server) renderDenied(w http.ResponseWriter, r *http.Request, f *Flash, status int) {
	slog.Info("console: akses ditolak", "path", pathOf(r), "status", status)

	var body bytes.Buffer
	if err := s.partials.ExecuteTemplate(&body, "alert", f); err != nil {
		slog.Error("console: render penolakan", "err", err)
		body.Reset()
		body.WriteString(`<div class="alert alert--error"><span class="alert__text">Akses ditolak</span></div>`)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, deniedPage(body.String()))
}

// clientIP mengembalikan alamat peminta memakai satu kebijakan bersama dengan
// listener addon (internal/httpx): header proxy hanya dipercaya bila
// RemoteAddr ada di TRUSTED_PROXIES (audit §3.3, §3.6, §5.1).
func (s *server) clientIP(r *http.Request) string {
	return httpx.ClientIP(r, s.trusted)
}

// handleNotFound menjawab path yang tidak punya route. Path di bawah /api/
// tetap JSON (klien mesin); sisanya halaman 404 penuh, bukan 405 dari ServeMux
// (audit §3.7).
func (s *server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(pathOf(r), "/api/") {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
		return
	}
	s.renderNotFound(w, r)
}

// renderNotFound menulis halaman 404 minimal dengan aset yang sama seperti
// halaman lain, supaya path salah tidak tampil sebagai error mentah.
func (s *server) renderNotFound(w http.ResponseWriter, r *http.Request) {
	slog.Info("console: path tidak dikenal", "path", pathOf(r), "method", r.Method)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, notFoundPage())
}

// notFoundPage membungkus copy 404 menjadi halaman utuh (header keamanan sudah
// dipasang middleware).
func notFoundPage() string {
	return `<!doctype html><html lang="id"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<meta name="color-scheme" content="dark"><title>Halaman tidak ditemukan · BANKSAL</title>` +
		`<link rel="stylesheet" href="/static/app.css"></head><body><div class="shell">` +
		`<main class="main wrap" id="main"><div class="page-head"><div class="page-head__text">` +
		`<h1 class="t-display-lg">Halaman tidak ditemukan</h1>` +
		`<p class="t-body-lg muted">Alamat ini bukan bagian dari konsol.</p></div>` +
		`<a class="btn btn--secondary" href="/saya">Kembali ke panel</a></div></main></div></body></html>`
}

// deniedPage membungkus satu alert menjadi halaman utuh dengan aset yang sama
// seperti halaman lain, supaya penolakan tidak terlihat seperti error mentah.
func deniedPage(alert string) string {
	return `<!doctype html><html lang="id"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<meta name="color-scheme" content="dark"><title>Akses ditolak · BANKSAL</title>` +
		`<link rel="stylesheet" href="/static/app.css"></head><body><div class="shell">` +
		`<main class="main wrap" id="main"><div class="page-head"><div class="page-head__text">` +
		`<h1 class="t-display-lg">Akses ditolak</h1>` +
		`<p class="t-body-lg muted">Halaman ini hanya untuk operator.</p></div>` +
		`<a class="btn btn--secondary" href="/saya">Kembali ke panel</a></div>` +
		alert + `</main></div></body></html>`
}

// pathOf mengembalikan path request yang aman dicatat.
func pathOf(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.Path
}

// htmx melaporkan apakah request datang dari HTMX.
func htmx(r *http.Request) bool {
	return r != nil && r.Header.Get("HX-Request") == "true"
}

// clientIPHash mengembalikan ip_hash peminta memakai salt instalasi (§5).
// String kosong berarti salt tidak terbaca atau alamat tidak diketahui.
func (s *server) clientIPHash(r *http.Request) string {
	ip := s.clientIP(r)
	if ip == "" || s.ipSalt == "" {
		return ""
	}
	return store.HashIP(s.ipSalt, ip)
}

// budgetUsed membaca pemakaian budget global hari ini. Sumber utamanya DB
// (catatan resmi); snapshot limits dipakai bila lebih baru, karena flusher
// menulis tiap 5 detik dan memori adalah hot path (§7). Tidak pernah menjumlah
// keduanya: snapshot memuat total hari itu, bukan delta.
func (s *server) budgetUsed(day string) int64 {
	used := store.GlobalBytes(s.db, day)
	if s.lim != nil {
		if snap := s.lim.Snapshot(); snap.Day == day && snap.GlobalBytes > used {
			used = snap.GlobalBytes
		}
	}
	return used
}

// formValue mengambil nilai form yang sudah di-trim.
func formValue(r *http.Request, name string) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.PostForm.Get(name))
}

// formInt mem-parse nilai form sebagai int; kosong = 0.
func formInt(r *http.Request, name string) (int, bool) {
	raw := formValue(r, name)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return n, true
}

// retryMinutesFromDur mengubah sisa waktu menjadi menit (minimal 1) untuk copy
// "Coba lagi dalam N menit."
func retryMinutesFromDur(d time.Duration) int {
	return auth.MinutesUntil(d)
}

// wibDay adalah hari WIB untuk waktu now.
func wibDay(now time.Time) string { return config.WIBDay(now) }

// slogWarn mencatat kesalahan yang sudah diterjemahkan menjadi pesan pengguna.
func slogWarn(r *http.Request, err error) {
	slog.Warn("console: permintaan ditolak", "path", pathOf(r), "err", err)
}

// slogError mencatat kegagalan server yang berujung 500.
func slogError(r *http.Request, err error) {
	slog.Error("console: gagal memproses", "path", pathOf(r), "err", err)
}
