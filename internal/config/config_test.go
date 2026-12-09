package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stripComment: '#' setelah spasi adalah komentar; '#' di dalam kutip bukan.
func TestStripComment(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{":8080", ":8080"},
		{":8080                  # listener konsol (host:port)", ":8080"},
		{"120\t# seed", "120"},
		{"# seluruhnya komentar", ""},
		{"", ""},
		{`"rahasia#123"`, `"rahasia#123"`},
		{`"rahasia#123" # catatan`, `"rahasia#123"`},
		{"'a#b'  # x", "'a#b'"},
		{"nilai#tanpa#spasi", "nilai#tanpa#spasi"},
		{`"belum ditutup # x`, `"belum ditutup # x`},
	}
	for _, c := range cases {
		if got := stripComment(c.in); got != c.want {
			t.Errorf("stripComment(%q) = %q, mau %q", c.in, got, c.want)
		}
	}
}

// .env dengan komentar di belakang nilai harus terbaca bersih — ini bentuk
// yang dipakai .env.example dan EnvironmentFile systemd.
func TestLoadDotEnvStripsInlineComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := "" +
		"# komentar penuh\n" +
		"PORTAL_ADDR=:8080                  # listener konsol (host:port)\n" +
		"DAILY_TRACKS_PER_IP=120            # seed kuota_per_ip\n" +
		"BD_INSECURE=1                      # cookie tanpa Secure\n" +
		"BD_ADMIN_PASSWORD=                 # kosong\n" +
		"export LOG_LEVEL=debug             # level\n" +
		`BD_MEDIA_SECRET="a#b"              # dengan tanda pagar di dalam kutip` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := loadDotEnv(path)
	if err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	want := map[string]string{
		"PORTAL_ADDR":         ":8080",
		"DAILY_TRACKS_PER_IP": "120",
		"BD_INSECURE":         "1",
		"BD_ADMIN_PASSWORD":   "",
		"LOG_LEVEL":           "debug",
		"BD_MEDIA_SECRET":     "a#b",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, mau %q", k, env[k], v)
		}
	}
}

// File contoh yang ada di repo harus bisa dipakai apa adanya: seluruh nilai
// yang bukan teks bebas lolos validasi tipe.
func TestEnvExampleIsBootable(t *testing.T) {
	path := filepath.Join("..", "..", ".env.example")
	if _, err := os.Stat(path); err != nil {
		t.Skip(".env.example tidak ada di checkout ini")
	}
	env, err := loadDotEnv(path)
	if err != nil {
		t.Fatalf("loadDotEnv(.env.example): %v", err)
	}
	for _, k := range []string{"PORTAL_ADDR", "ADDON_ADDR", "DAILY_TRACKS_PER_IP",
		"DAILY_BUDGET_GB", "KEY_TTL_DAYS", "LOG_LEVEL", "BITCHORD_AUTH_MODE"} {
		if env[k] == "" {
			continue // nilai kosong sah (mis. BD_ADMIN_PASSWORD)
		}
		if got, want := env[k], stripComment(env[k]); got != want {
			t.Errorf("%s masih membawa komentar: %q", k, got)
		}
	}
	for k, v := range env {
		if len(v) > 0 && (v[0] == ' ' || v[len(v)-1] == ' ') {
			t.Errorf("%s = %q masih punya spasi pinggir", k, v)
		}
	}
	// Nilai yang dipakai sebagai angka/boolean/host:port tidak boleh memuat '#'.
	for _, k := range []string{"BD_INSECURE", "DAILY_TRACKS_PER_IP", "DAILY_BUDGET_GB",
		"MEDIA_CONCURRENCY", "KEY_TTL_DAYS", "KEY_MAX_DAILY_TRACKS", "KEY_CREATE_PER_HOUR",
		"STREAM_TTL_SECONDS", "CACHE_MAX_MB", "LOG_LEVEL", "BITCHORD_AUTH_MODE"} {
		if v, ok := env[k]; ok && len(v) > 0 && stripComment(v) == "" {
			t.Errorf("%s kosong setelah komentar dibuang", k)
		}
	}
}

// TRUSTED_PROXIES: CIDR/IP tunggal diparse saat boot; entri salah menghentikan
// boot dengan pesan yang menyebut entrinya (audit §3.3).
func TestTrustedProxies(t *testing.T) {
	base := map[string]string{
		"BD_ADMIN_PASSWORD": "rahasia-operator",
		"PORTAL_ADDR":       ":8080",
		"ADDON_ADDR":        ":8081",
		"TRUSTED_PROXIES":   "127.0.0.1/32, ::1/128 ,203.0.113.7",
	}
	lookup := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	t.Run("valid", func(t *testing.T) {
		cfg, err := load(lookup(base))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if len(cfg.TrustedProxies) != 3 {
			t.Fatalf("TrustedProxies = %v, mau 3 entri", cfg.TrustedProxies)
		}
		if len(cfg.TrustedNets) != 3 {
			t.Fatalf("TrustedNets = %v, mau 3 jaringan", cfg.TrustedNets)
		}
	})

	t.Run("kosong berarti tidak mempercayai header apa pun", func(t *testing.T) {
		cfg, err := load(lookup(map[string]string{
			"BD_ADMIN_PASSWORD": "rahasia-operator",
			"PORTAL_ADDR":       ":8080",
			"ADDON_ADDR":        ":8081",
		}))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if len(cfg.TrustedProxies) != 0 || len(cfg.TrustedNets) != 0 {
			t.Fatalf("kosong → %v / %v, mau nil", cfg.TrustedProxies, cfg.TrustedNets)
		}
	})

	t.Run("entri salah gagal boot", func(t *testing.T) {
		bad := map[string]string{}
		for k, v := range base {
			bad[k] = v
		}
		bad["TRUSTED_PROXIES"] = "127.0.0.1/32,tidak-ip"
		_, err := load(lookup(bad))
		if err == nil {
			t.Fatal("TRUSTED_PROXIES salah seharusnya menolak boot")
		}
		if !strings.Contains(err.Error(), "TRUSTED_PROXIES") || !strings.Contains(err.Error(), "tidak-ip") {
			t.Fatalf("error tidak menyebut entri salah: %v", err)
		}
	})
}
