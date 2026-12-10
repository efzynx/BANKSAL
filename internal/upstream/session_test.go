package upstream

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAudioURLTanpaSesi(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	c := New(testConfig(f.srv.URL))

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()

	got := lastSParam(t, f)
	if got != "" {
		t.Fatalf("tanpa sesi, query s harus kosong; dapat %q", got)
	}
}

func TestAudioURLDenganSesiStatis(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSession = "tok-dari-env"
	c := New(cfg)

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()

	if got := lastSParam(t, f); got != "tok-dari-env" {
		t.Fatalf("query s = %q, ingin %q", got, "tok-dari-env")
	}

	// TrackSize juga harus membawa sesi: probe ukuran melewati gerbang yang sama.
	if _, err := c.TrackSize(context.Background(), "tr-1"); err != nil {
		t.Fatalf("TrackSize: %v", err)
	}
	if got := lastSParam(t, f); got != "tok-dari-env" {
		t.Fatalf("TrackSize: query s = %q", got)
	}
}

func TestAudioURLFileMenangAtasEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session")
	if err := os.WriteFile(path, []byte("tok-dari-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFakeCatalog(t, 1024)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSession = "tok-dari-env"
	cfg.UpstreamSessionFile = path
	c := New(cfg)

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()

	if got := lastSParam(t, f); got != "tok-dari-file" {
		t.Fatalf("query s = %q, ingin token dari file", got)
	}
}

func TestSessionFileJSONLocalStorage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session")
	// Bentuk persis isi localStorage `playback-session` klien resmi.
	raw := `{"session":"abc123","expires":1796813179}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFakeCatalog(t, 1024)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSessionFile = path
	c := New(cfg)

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()

	if got := lastSParam(t, f); got != "abc123" {
		t.Fatalf("query s = %q, ingin %q", got, "abc123")
	}
}

func TestSessionFileDibacaUlangTanpaRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session")
	if err := os.WriteFile(path, []byte("tok-lama"), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFakeCatalog(t, 1024)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSessionFile = path
	c := New(cfg)

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()
	if got := lastSParam(t, f); got != "tok-lama" {
		t.Fatalf("token awal = %q", got)
	}

	// TTL stat file 1 detik; lewati cache supaya pembacaan berikutnya memeriksa
	// disk.
	c.session.checked = time.Now().Add(-2 * sessionFileTTL)

	if err := os.WriteFile(path, []byte("tok-baru-lebih-panjang"), 0o600); err != nil {
		t.Fatal(err)
	}
	body, _, err = c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack kedua: %v", err)
	}
	body.Close()
	if got := lastSParam(t, f); got != "tok-baru-lebih-panjang" {
		t.Fatalf("token setelah file diganti = %q", got)
	}
}

func TestSessionFileRusakMempertahankanTokenLama(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session")
	if err := os.WriteFile(path, []byte("tok-lama"), 0o600); err != nil {
		t.Fatal(err)
	}

	f := newFakeCatalog(t, 1024)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSessionFile = path
	c := New(cfg)

	body, _, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack: %v", err)
	}
	body.Close()

	c.session.checked = time.Now().Add(-2 * sessionFileTTL)
	if err := os.WriteFile(path, []byte("   \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	body, _, err = c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if err != nil {
		t.Fatalf("OpenTrack kedua: %v", err)
	}
	body.Close()
	if got := lastSParam(t, f); got != "tok-lama" {
		t.Fatalf("file kosong mengosongkan token: dapat %q", got)
	}
}

func TestOpenTrackSesiDitolak(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode401)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSession = "tok-kedaluwarsa"
	c := New(cfg)

	_, status, err := c.OpenTrack(context.Background(), "tr-1", 0, 100)
	if !errors.Is(err, ErrSessionRejected) {
		t.Fatalf("err = %v, ingin ErrSessionRejected", err)
	}
	if status != 401 {
		t.Fatalf("status = %d, ingin 401", status)
	}
	if !fatal(err) {
		t.Fatal("ErrSessionRejected harus fatal: fallback base lain tidak akan menolong")
	}
	// Satu base pun tidak boleh dicoba dua kali untuk penolakan sesi.
	if hits := f.hits(func(x *fakeCatalog) *int { return &x.trackHits }); hits != 1 {
		t.Fatalf("trackHits = %d, ingin 1", hits)
	}
}

func TestTrackSizeSesiDitolak(t *testing.T) {
	f := newFakeCatalog(t, 1024)
	f.setMode(mode401)
	cfg := testConfig(f.srv.URL)
	cfg.UpstreamSession = "tok-kedaluwarsa"
	c := New(cfg)

	if _, err := c.TrackSize(context.Background(), "tr-1"); !errors.Is(err, ErrSessionRejected) {
		t.Fatalf("err = %v, ingin ErrSessionRejected", err)
	}
}

func TestSessionDisabledNilSafe(t *testing.T) {
	var p *sessionProvider
	if p.enabled() {
		t.Fatal("provider nil harus nonaktif")
	}
	if p.token() != "" {
		t.Fatal("provider nil harus mengembalikan token kosong")
	}
	if p.consumeRejected() || p.consumeReadErr() {
		t.Fatal("provider nil tidak punya status untuk dilaporkan")
	}
}

func TestParseSessionFile(t *testing.T) {
	cases := map[string]string{
		"":                              "",
		"   \n\t":                       "",
		"tok-mentah":                    "tok-mentah",
		"  tok-dengan-spasi  \n":        "tok-dengan-spasi",
		`{"session":"abc"}`:             "abc",
		`{"token":"def"}`:               "def",
		`{"session":"abc","expires":1}`: "abc",
		`{"session":"","token":"def"}`:  "def",
		`{"lain":"x"}`:                  `{"lain":"x"}`,
		`{bukan json`:                   `{bukan json`,
	}
	for in, want := range cases {
		if got := parseSessionFile([]byte(in)); got != want {
			t.Errorf("parseSessionFile(%q) = %q, ingin %q", in, got, want)
		}
	}
}

// lastSParam mengambil nilai query `s` dari request /track terakhir.
func lastSParam(t *testing.T, f *fakeCatalog) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sParams) == 0 {
		t.Fatal("tidak ada request /track yang tercatat")
	}
	return f.sParams[len(f.sParams)-1]
}
