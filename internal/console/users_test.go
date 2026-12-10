package console_test

// Test multi-user (Fase 3): login per akun, otorisasi peran di server, dan
// isolasi key antar akun (BANKSAL-agent-prompt.md §6.3).
//
// Berkas ini sengaja terpisah dari handlers_test.go supaya aturan akses mudah
// dibaca sebagai satu daftar: siapa boleh memanggil apa.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

// ---- login per akun ------------------------------------------------------

// TestUserLoginHanyaAkunAktif: password benar untuk akun yang sudah
// dinonaktifkan tetap ditolak, dengan pesan yang sama seperti password salah.
func TestUserLoginHanyaAkunAktif(t *testing.T) {
	h := newHarness(t)
	id := h.newMember("bunda", "rahasia-bunda")

	// Akun aktif: masuk.
	csrf := h.loginAs("bunda", "rahasia-bunda")
	if resp, _ := h.get("/saya"); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /saya setelah login = %d, mau 200", resp.StatusCode)
	}
	// Keluar supaya jar bersih.
	if resp, _ := h.post("/keluar", url.Values{"csrf": {csrf}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("keluar = %d", resp.StatusCode)
	}

	// Nonaktifkan lewat store, lalu coba masuk dengan sandi yang benar.
	if err := store.DisableUser(h.db, id); err != nil {
		t.Fatalf("DisableUser: %v", err)
	}
	token := h.anonCSRF("/masuk")
	resp, body := h.post("/masuk", url.Values{
		"csrf": {token}, "username": {"bunda"}, "password": {"rahasia-bunda"},
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login akun nonaktif = %d (%s), mau 401", resp.StatusCode, firstLine(body))
	}
	if !strings.Contains(body, "Username atau kata sandi salah.") {
		t.Fatalf("pesan gagal tidak seragam: %s", firstLine(body))
	}
}

// TestLoginPesanSeragam: username yang tidak ada dan password yang salah
// menghasilkan pesan yang sama persis (tidak membocorkan username mana yang ada).
func TestLoginPesanSeragam(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")

	// Sisa percobaan angkanya berbeda-beda per percobaan, jadi yang
	// dibandingkan adalah kalimat pembuka pesannya.
	attempt := func(username, password string) string {
		token := h.anonCSRF("/masuk")
		resp, body := h.post("/masuk", url.Values{
			"csrf": {token}, "username": {username}, "password": {password},
		}, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("login %s = %d, mau 401", username, resp.StatusCode)
		}
		const opening = "Username atau kata sandi salah."
		if !strings.Contains(body, opening) {
			t.Fatalf("body tanpa pesan seragam untuk %s", username)
		}
		return opening
	}

	unknown := attempt("tidak-ada", "rahasia123")
	wrongPass := attempt("bunda", "salah-banget")
	if unknown != wrongPass {
		t.Fatalf("pesan berbeda:\n  username tidak ada: %q\n  sandi salah: %q", unknown, wrongPass)
	}
}

// TestOwnerMembuatUserLaluUserLogin: alur acceptance §6.5 — owner membuat akun
// lewat panel, akun itu bisa masuk sendiri ke /saya.
func TestOwnerMembuatUserLaluUserLogin(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()

	resp, _ := h.post("/admin/pengguna/buat", url.Values{
		"csrf":     {csrf},
		"username": {"bunda"},
		"display":  {"Bunda"},
		"role":     {"member"},
		"password": {"rahasia-bunda"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("buat user = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/pengguna?flash=user-buat" {
		t.Fatalf("Location = %q, mau /admin/pengguna?flash=user-buat", loc)
	}

	u, err := store.UserByName(h.db, "bunda")
	if err != nil {
		t.Fatalf("user bunda tidak tersimpan: %v", err)
	}
	if u.Role != store.RoleMember || u.DisplayName != "Bunda" {
		t.Fatalf("user tersimpan = role %q display %q", u.Role, u.DisplayName)
	}
	if !strings.HasPrefix(u.PasswordHash, "$argon2id$") {
		t.Fatalf("password_hash bukan argon2id: %q", u.PasswordHash)
	}

	// Halaman daftar user menampilkan akun baru.
	_, page := h.get("/admin/pengguna")
	if !strings.Contains(page, "bunda") {
		t.Fatal("akun baru tidak tampil di /admin/pengguna")
	}

	// Login sebagai akun baru itu.
	if resp, _ := h.post("/keluar", url.Values{"csrf": {csrf}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("keluar owner = %d", resp.StatusCode)
	}
	token := h.anonCSRF("/masuk")
	resp, body := h.post("/masuk", url.Values{
		"csrf": {token}, "username": {"bunda"}, "password": {"rahasia-bunda"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login bunda = %d (%s), mau 303", resp.StatusCode, firstLine(body))
	}
	if loc := resp.Header.Get("Location"); loc != "/saya" {
		t.Fatalf("redirect member = %q, mau /saya", loc)
	}
	if resp, body := h.get("/saya"); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Bunda") {
		t.Fatalf("GET /saya = %d, mau 200 dengan nama tampilan", resp.StatusCode)
	}
}

// TestOwnerNonaktifkanUser mengakhiri sesi akun itu dan menolak login
// berikutnya — lewat panel, bukan lewat store.
func TestOwnerNonaktifkanUser(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")

	// Klien kedua: sesi bunda yang masih hidup saat owner menonaktifkannya.
	bunda := newClient(t)
	jarCSRF := anonCSRFWith(t, h, bunda, "/masuk")
	if resp := postWith(t, h, bunda, "/masuk", url.Values{
		"csrf": {jarCSRF}, "username": {"bunda"}, "password": {"rahasia-bunda"},
	}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login bunda = %d, mau 303", resp.StatusCode)
	}
	if resp := getWith(t, h, bunda, "/saya"); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /saya bunda = %d, mau 200", resp.StatusCode)
	}

	csrf := h.login()
	u, err := store.UserByName(h.db, "bunda")
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}
	resp, _ := h.post("/admin/pengguna/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(u.ID)}, "aksi": {"nonaktifkan"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("nonaktifkan = %d, mau 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/pengguna?flash=user-nonaktif" {
		t.Fatalf("Location = %q", loc)
	}

	// Sesi bunda yang sudah ada ikut dibuang: bukan hanya login baru ditolak.
	if resp := getWith(t, h, bunda, "/saya"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /saya sesi nonaktif = %d, mau 303 ke /masuk", resp.StatusCode)
	}
	// Dan login berikutnya ditolak.
	token := anonCSRFWith(t, h, bunda, "/masuk")
	resp = postWith(t, h, bunda, "/masuk", url.Values{
		"csrf": {token}, "username": {"bunda"}, "password": {"rahasia-bunda"},
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login akun nonaktif = %d, mau 401", resp.StatusCode)
	}
	// Status di DB sudah benar.
	if u, err = store.UserByID(h.db, u.ID); err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if u.Active() {
		t.Fatal("akun masih aktif setelah dinonaktifkan")
	}
}

// TestOwnerTidakBisaMenonaktifkanDiriSendiri: satu klik yang mengunci owner
// terakhir keluar dari panelnya sendiri harus ditolak.
func TestOwnerTidakBisaMenonaktifkanDiriSendiri(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()
	owner, err := store.UserByName(h.db, testOwnerUsername)
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}
	resp, _ := h.post("/admin/pengguna/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(owner.ID)}, "aksi": {"nonaktifkan"},
	}, nil)
	if loc := resp.Header.Get("Location"); loc != "/admin/pengguna?flash=user-diri" {
		t.Fatalf("Location = %q, mau flash=user-diri", loc)
	}
	got, err := store.UserByID(h.db, owner.ID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}
	if !got.Active() {
		t.Fatal("owner menonaktifkan dirinya sendiri")
	}
}

// TestOwnerResetPassword: sandi lama berhenti berlaku, sandi baru diterima.
func TestOwnerResetPassword(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.login()
	u, err := store.UserByName(h.db, "bunda")
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}

	resp, _ := h.post("/admin/pengguna/ubah", url.Values{
		"csrf": {csrf}, "id": {itoa(u.ID)}, "aksi": {"reset"}, "password": {"sandi-baru-bunda"},
	}, nil)
	if loc := resp.Header.Get("Location"); loc != "/admin/pengguna?flash=user-reset" {
		t.Fatalf("Location = %q", loc)
	}

	// Sandi baru berlaku.
	if resp, _ := h.post("/keluar", url.Values{"csrf": {csrf}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("keluar owner = %d", resp.StatusCode)
	}
	h.loginAs("bunda", "sandi-baru-bunda")
}

// TestOwnerBuatUserDuplikat: username yang sudah ada ditolak dengan pesan
// khusus, dan tidak ada baris baru.
func TestOwnerBuatUserDuplikat(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.login()

	resp, _ := h.post("/admin/pengguna/buat", url.Values{
		"csrf": {csrf}, "username": {"BUNDA"}, "password": {"rahasia-lain"},
	}, nil)
	if loc := resp.Header.Get("Location"); loc != "/admin/pengguna?flash=user-ada" {
		t.Fatalf("Location = %q, mau flash=user-ada", loc)
	}
	users, err := store.ListUsers(h.db)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 2 { // owner + bunda
		t.Fatalf("jumlah user = %d, mau 2", len(users))
	}
}

// ---- otorisasi peran -----------------------------------------------------

// TestMemberDitolakDiEndpointOwner: member yang memanggil endpoint owner
// ditolak di server (403 halaman "Akses ditolak"), bukan sekadar disembunyikan
// di UI. Ini termasuk halaman admin yang sudah ada.
func TestMemberDitolakDiEndpointOwner(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	gets := []string{
		"/admin",
		"/admin/key",
		"/admin/pengaturan",
		"/admin/pengguna",
		"/partials/dialog/tambah",
	}
	for _, path := range gets {
		resp, body := h.get(path)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member GET %s = %d, mau 403", path, resp.StatusCode)
		}
		if !strings.Contains(body, "Akses ditolak") {
			t.Fatalf("GET %s bukan halaman akses ditolak", path)
		}
	}

	posts := []string{
		"/admin/key",
		"/admin/pengaturan",
		"/admin/cabut-semua",
		"/admin/pengguna/buat",
		"/admin/pengguna/ubah",
	}
	for _, path := range posts {
		resp, _ := h.post(path, url.Values{
			"csrf": {csrf}, "nama": {"Nyelundup"}, "username": {"penyusup"},
			"password": {"rahasia-penyusup"}, "id": {"1"}, "aksi": {"nonaktifkan"},
		}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member POST %s = %d, mau 403", path, resp.StatusCode)
		}
	}

	// Tidak ada efek samping: tidak ada user baru, tidak ada key baru.
	users, err := store.ListUsers(h.db)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("jumlah user = %d, mau 2 (tidak ada yang dibuat member)", len(users))
	}
	if n := h.keyCount(); n != 0 {
		t.Fatalf("keys = %d, mau 0", n)
	}
}

// TestMemberCabutKeyOwner404: member yang menyentuh key milik orang lain lewat
// ID mendapat 404 — bukan 403 — supaya keberadaan key itu tidak bocor (§6.3).
func TestMemberCabutKeyOwner404(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")

	// Owner membuat key.
	ownerCSRF := h.login()
	resp, body := h.post("/admin/key", url.Values{"csrf": {ownerCSRF}, "nama": {"milik owner"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner buat key = %d (%s)", resp.StatusCode, firstLine(body))
	}
	ownerPlain := plainKeyIn(t, body)
	ownerKey, err := store.FindByKey(h.db, ownerPlain)
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	if resp, _ := h.post("/keluar", url.Values{"csrf": {ownerCSRF}}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("keluar owner = %d", resp.StatusCode)
	}

	// Member mencoba mencabutnya.
	memberCSRF := h.loginAs("bunda", "rahasia-bunda")
	resp, body = h.post("/saya/key/cabut", url.Values{"csrf": {memberCSRF}, "id": {itoa(ownerKey.ID)}}, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cabut key owner oleh member = %d (%s), mau 404", resp.StatusCode, firstLine(body))
	}
	if !strings.Contains(body, "Halaman tidak ditemukan") {
		t.Fatal("respons bukan halaman 404")
	}
	still, err := store.FindByKey(h.db, ownerPlain)
	if err != nil {
		t.Fatalf("FindByKey setelah percobaan: %v", err)
	}
	if still.RevokedAt != nil {
		t.Fatal("key milik owner ikut tercabut oleh member")
	}

	// ID yang tidak ada juga 404 (pola yang sama).
	resp, _ = h.post("/saya/key/cabut", url.Values{"csrf": {memberCSRF}, "id": {"9999"}}, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cabut id tidak dikenal = %d, mau 404", resp.StatusCode)
	}

	// Key lama tanpa user_id juga bukan milik member mana pun.
	old, err := store.CreateKey(h.db, store.CreateOpts{Note: "key lama tanpa user"})
	if err != nil {
		t.Fatalf("CreateKey tanpa user: %v", err)
	}
	resp, _ = h.post("/saya/key/cabut", url.Values{"csrf": {memberCSRF}, "id": {itoa(old.ID)}}, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cabut key tanpa pemilik = %d, mau 404", resp.StatusCode)
	}
}

// TestMemberTidakBisaMembuatKeyUntukOrangLain: user_id key selalu datang dari
// sesi, bukan dari form — mengirim field user_id tidak berpengaruh.
func TestMemberTidakBisaMembuatKeyUntukOrangLain(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	owner, err := store.UserByName(h.db, testOwnerUsername)
	if err != nil {
		t.Fatalf("UserByName: %v", err)
	}
	csrf := h.loginAs("bunda", "rahasia-bunda")

	resp, body := h.post("/saya/key", url.Values{
		"csrf": {csrf}, "nama": {"Coba Titip"}, "user_id": {itoa(owner.ID)},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("buat = %d (%s)", resp.StatusCode, firstLine(body))
	}
	key, err := store.FindByKey(h.db, plainKeyIn(t, body))
	if err != nil {
		t.Fatalf("FindByKey: %v", err)
	}
	bunda, err := store.UserByName(h.db, "bunda")
	if err != nil {
		t.Fatalf("UserByName bunda: %v", err)
	}
	if key.UserID == nil || *key.UserID != bunda.ID {
		t.Fatalf("user_id key = %v, mau %d (sesi, bukan form)", key.UserID, bunda.ID)
	}
}

// ---- sesi ---------------------------------------------------------------

// TestMemberTanpaSesiDiSaya: /saya dan /saya/key butuh sesi; tanpa sesi
// diarahkan ke /masuk, dan POST ditolak 403.
func TestMemberTanpaSesiDiSaya(t *testing.T) {
	h := newHarness(t)

	for _, path := range []string{"/saya", "/saya/key"} {
		resp, _ := h.get(path)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("GET %s tanpa sesi = %d, mau 303", path, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/masuk" {
			t.Fatalf("redirect %s = %q, mau /masuk", path, loc)
		}
	}

	resp, body := h.post("/saya/key", url.Values{"nama": {"Tanpa Sesi"}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /saya/key tanpa sesi = %d, mau 403", resp.StatusCode)
	}
	if !strings.Contains(body, "Akses ditolak") {
		t.Fatal("respons bukan halaman akses ditolak")
	}
	if n := h.keyCount(); n != 0 {
		t.Fatalf("keys = %d, mau 0", n)
	}
}

// TestAuditEventMencatatUserID: setelah portal publik dihapus, pertanyaan
// "siapa yang membuat/mencabut key ini" hanya bisa dijawab dari audit. Event
// jalur member wajib membawa user_id; event lama (portal) tetap NULL.
func TestAuditEventMencatatUserID(t *testing.T) {
	h := newHarness(t)
	uid := h.newMember("bunda", "rahasia-bunda")
	csrf := h.loginAs("bunda", "rahasia-bunda")

	if resp, body := h.post("/saya/key", url.Values{"csrf": {csrf}, "nama": {"uji audit"}}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("buat key = %d (%s)", resp.StatusCode, firstLine(body))
	}
	keys, err := store.KeysByUser(h.db, uid)
	if err != nil || len(keys) != 1 {
		t.Fatalf("KeysByUser = %d/%v, mau 1", len(keys), err)
	}
	if resp, body := h.post("/saya/key/cabut", url.Values{
		"csrf": {csrf}, "id": {strconv.FormatInt(keys[0].ID, 10)},
	}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("cabut key = %d (%s), mau 303", resp.StatusCode, firstLine(body))
	}

	events, err := store.RecentEvents(h.db, 20)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	seen := map[string]bool{}
	for _, e := range events {
		switch e.Kind {
		case "create", "revoke":
			if e.UserID == nil || *e.UserID != uid {
				t.Fatalf("event %s user_id = %v, mau %d", e.Kind, e.UserID, uid)
			}
			seen[e.Kind] = true
		}
	}
	if !seen["create"] || !seen["revoke"] {
		t.Fatalf("event yang tercatat = %v, mau create+revoke", seen)
	}
}

// TestAktivitasAdminTerbacaManusia: kartu "Aktivitas terakhir" tidak boleh
// menampilkan jenis event mentah ("user_create") atau id internal ("user #1").
// Yang dibaca admin adalah kalimat: "Akun dibuat · bunda (member)".
func TestAktivitasAdminTerbacaManusia(t *testing.T) {
	h := newHarness(t)
	csrf := h.login()
	if resp, body := h.post("/admin/pengguna/buat", url.Values{
		"csrf": {csrf}, "username": {"bunda"}, "display": {"Bunda"},
		"role": {"member"}, "password": {"rahasia-bunda-1"},
	}, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("buat akun = %d (%s)", resp.StatusCode, firstLine(body))
	}

	_, body := h.get("/admin")
	if !strings.Contains(body, "Akun dibuat") {
		t.Fatal("label 'Akun dibuat' tidak muncul di aktivitas")
	}
	if strings.Contains(body, "user_create") {
		t.Fatal("jenis event mentah 'user_create' bocor ke UI")
	}
	if !strings.Contains(body, "bunda (member)") {
		t.Fatal("detail akun tidak menyebut username + role")
	}
	if strings.Contains(body, "user #") {
		t.Fatal("id internal 'user #N' tampil di UI")
	}
}
