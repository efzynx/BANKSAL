// Session provider untuk parameter `s` pada endpoint audio upstream.
//
// Katalog `tracks.monochrome.st` sekarang menolak `/track/<id>` tanpa sesi
// playback yang sah (401 SESSION_REQUIRED). Sesi itu didapat klien resmi lewat
// POST https://search-api.monochrome.st/session dengan token Turnstile, lalu
// ditempelkan sebagai query `?s=<session>` pada URL audio. Server tidak bisa
// menyelesaikan Turnstile sendiri, jadi nilainya dititipkan operator: sekali
// dari env, atau berulang dari file yang dibaca ulang tanpa restart.
package upstream

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"
)

// sessionFileTTL membatasi seberapa sering file sesi di-stat. Satu detik cukup:
// operator menulis file beberapa kali sejam, bukan beberapa kali per request.
const sessionFileTTL = time.Second

// sessionProvider menyimpan token `s`, dari env (statis) atau file (dinamis).
// Aman dipakai bersamaan.
type sessionProvider struct {
	static string
	file   string

	mu      sync.Mutex
	value   string // token yang sedang dipakai
	checked time.Time
	mtime   time.Time
	size    int64
	// readErr menandai kegagalan baca terakhir supaya peringatan tidak
	// diulang setiap request; direset saat file berhasil dibaca.
	readErr bool
	// rejected menandai upstream menjawab 401/403 untuk token yang dikirim.
	rejected bool
}

// newSessionProvider merakit provider dari config. Kosong keduanya berarti
// provider nonaktif (URL audio dikirim tanpa `?s=`, seperti perilaku lama).
func newSessionProvider(static, file string) *sessionProvider {
	p := &sessionProvider{
		static: strings.TrimSpace(static),
		file:   strings.TrimSpace(file),
	}
	p.value = p.static
	return p
}

// enabled melaporkan apakah ada sumber token yang dikonfigurasi.
func (p *sessionProvider) enabled() bool {
	return p != nil && (p.file != "" || p.static != "")
}

// token mengembalikan token yang sah untuk request berikutnya. File, bila
// dikonfigurasi, menang atas env: operator yang me-refresh token tidak perlu
// menyentuh .env maupun me-restart proses.
func (p *sessionProvider) token() string {
	if !p.enabled() {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file == "" {
		return p.value
	}
	if time.Since(p.checked) < sessionFileTTL {
		return p.value
	}
	p.checked = time.Now()

	info, err := os.Stat(p.file)
	if err != nil {
		p.noteErr()
		// File hilang/terlindungi: nilai lama tetap dipakai sampai kedaluwarsa
		// di sisi upstream, daripada memaksa semua request gagal seketika.
		return p.value
	}
	if info.ModTime().Equal(p.mtime) && info.Size() == p.size {
		return p.value
	}
	raw, err := os.ReadFile(p.file)
	if err != nil {
		p.noteErr()
		return p.value
	}
	got := parseSessionFile(raw)
	if got == "" {
		// File kosong/rusak: pertahankan token lama, jangan mengosongkannya.
		p.noteErr()
		return p.value
	}
	p.mtime = info.ModTime()
	p.size = info.Size()
	p.value = got
	p.readErr = false
	return p.value
}

// noteErr menandai kegagalan baca; pemanggil yang mencatat log memakai
// consumeReadErr agar tidak mengulang pesan yang sama.
func (p *sessionProvider) noteErr() { p.readErr = true }

// noteRejected menandai upstream menolak sesi. Dipakai supaya pemanggil bisa
// membedakan "belum dikonfigurasi" dari "dikonfigurasi tetapi kedaluwarsa".
func (p *sessionProvider) noteRejected() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.rejected = true
	p.mu.Unlock()
}

// consumeRejected melaporkan (sekali per transisi) bahwa upstream menolak sesi.
func (p *sessionProvider) consumeRejected() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.rejected {
		return false
	}
	p.rejected = false
	return true
}

// consumeReadErr melaporkan (sekali) bahwa baca terakhir gagal.
func (p *sessionProvider) consumeReadErr() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.readErr {
		return false
	}
	p.readErr = false
	return true
}

// parseSessionFile menerima dua bentuk: token mentah (satu baris) atau JSON
// `{"session":"…","expires":…}` — bentuk kedua persis isi localStorage
// `playback-session` di klien resmi, jadi operator bisa menyalinnya apa adanya.
func parseSessionFile(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, "{") {
		var doc struct {
			Session string `json:"session"`
			Token   string `json:"token"`
		}
		if err := json.Unmarshal([]byte(text), &doc); err == nil {
			if v := strings.TrimSpace(doc.Session); v != "" {
				return v
			}
			if v := strings.TrimSpace(doc.Token); v != "" {
				return v
			}
		}
	}
	return text
}
