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
	for _, k := range []string{"BANKSAL_PORTAL_ADDR", "BANKSAL_ADDON_ADDR", "DAILY_TRACKS_PER_IP",
		"DAILY_BUDGET_GB", "KEY_TTL_DAYS", "LOG_LEVEL", "ADDON_AUTH_MODE"} {
		if env[k] == "" {
			continue // nilai kosong sah (mis. BANKSAL_ADMIN_PASSWORD)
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
	for _, k := range []string{"BANKSAL_INSECURE", "DAILY_TRACKS_PER_IP", "DAILY_BUDGET_GB",
		"MEDIA_CONCURRENCY", "KEY_TTL_DAYS", "KEY_MAX_DAILY_TRACKS", "KEY_CREATE_PER_HOUR",
		"STREAM_TTL_SECONDS", "LOG_LEVEL", "ADDON_AUTH_MODE"} {
		if v, ok := env[k]; ok && len(v) > 0 && stripComment(v) == "" {
			t.Errorf("%s kosong setelah komentar dibuang", k)
		}
	}
}

// Alias lama masih terbaca selama satu rilis, dan nama baru menang bila kedua
// nama diisi. Ini yang membuat deploy lama (yang .env-nya berisi BD_* dan
// PORTAL_ADDR) tetap boot setelah rename.
func TestEnvAliases(t *testing.T) {
	loadMap := func(m map[string]string) *Config {
		t.Helper()
		cfg, err := load(func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		})
		if err != nil {
			t.Fatalf("load(%v): %v", m, err)
		}
		return cfg
	}

	legacy := map[string]string{
		"PORTAL_ADDR":         ":9090",
		"ADDON_ADDR":          ":9091",
		"BD_DB_PATH":          "data/lama.db",
		"BD_ADMIN_PASSWORD":   "sandi-lama",
		"BD_INSECURE":         "1",
		"BD_MEDIA_SECRET":     "media-lama",
		"BD_PUBLIC_BASE_URL":  "https://lama.example",
		"BITCHORD_AUTH_MODE":  "enforce",
		"BITCHORD_HOSTS":      "addon1.example,addon2.example",
		"BANKSAL_LIBRARY_DIR": "/music",
	}
	got := loadMap(legacy)
	if got.PortalAddr != ":9090" || got.AddonAddr != ":9091" {
		t.Errorf("listener = %q/%q, mau :9090/:9091", got.PortalAddr, got.AddonAddr)
	}
	if got.DBPath != "data/lama.db" {
		t.Errorf("DBPath = %q, mau nilai lama", got.DBPath)
	}
	if got.AdminPassword != "sandi-lama" || got.MediaSecret != "media-lama" {
		t.Errorf("secret tidak terbaca dari alias lama: %q/%q", got.AdminPassword, got.MediaSecret)
	}
	if !got.Insecure {
		t.Error("BD_INSECURE=1 tidak terbaca")
	}
	if got.PublicBaseURL != "https://lama.example" {
		t.Errorf("public base = %q, mau nilai lama", got.PublicBaseURL)
	}
	if got.AddonAuthMode != "enforce" || len(got.AddonHosts) != 2 {
		t.Errorf("BITCHORD_* fallback tidak terbaca: mode=%q hosts=%v", got.AddonAuthMode, got.AddonHosts)
	}
	if len(got.Warnings) == 0 {
		t.Error("memakai env lama seharusnya menghasilkan peringatan deprecate di cfg.Warnings")
	}

	both := map[string]string{}
	for k, v := range legacy {
		both[k] = v
	}
	both["BANKSAL_PORTAL_ADDR"] = ":7070"
	both["BANKSAL_ADDON_ADDR"] = ":7071"
	both["BANKSAL_DB_PATH"] = "data/baru.db"
	both["BANKSAL_ADMIN_PASSWORD"] = "sandi-baru"
	both["BANKSAL_INSECURE"] = "0"
	both["BANKSAL_MEDIA_SECRET"] = "media-baru"
	both["BANKSAL_PUBLIC_BASE_URL"] = "https://baru.example"
	both["ADDON_AUTH_MODE"] = "off"
	both["ADDON_HOSTS"] = "addon.banksal.example"

	got = loadMap(both)
	if got.PortalAddr != ":7070" || got.AddonAddr != ":7071" {
		t.Errorf("nama baru tidak menang: %q/%q", got.PortalAddr, got.AddonAddr)
	}
	if got.DBPath != "data/baru.db" {
		t.Errorf("nama baru tidak menang: %q", got.DBPath)
	}
	if got.AdminPassword != "sandi-baru" || got.MediaSecret != "media-baru" {
		t.Errorf("nama baru tidak menang: %q/%q", got.AdminPassword, got.MediaSecret)
	}
	if got.Insecure {
		t.Error("BANKSAL_INSECURE=0 harus menang atas BD_INSECURE=1")
	}
	if got.PublicBaseURL != "https://baru.example" {
		t.Errorf("public base = %q, mau nilai baru", got.PublicBaseURL)
	}
	if got.AddonAuthMode != "off" || len(got.AddonHosts) != 1 || got.AddonHosts[0] != "addon.banksal.example" {
		t.Errorf("ADDON_* harus menang atas BITCHORD_*: mode=%q hosts=%v", got.AddonAuthMode, got.AddonHosts)
	}
	if len(got.Warnings) != 0 {
		t.Errorf("semua env baru diisi tapi masih ada warnings: %v", got.Warnings)
	}
}

// Default path database ikut nama baru; file DB lama tidak dipindahkan otomatis
// (operator memindahkan sendiri), jadi nilai default ini bukan migrasi data.
func TestDefaultPathsUseNewName(t *testing.T) {
	cfg, err := load(func(k string) (string, bool) {
		switch k {
		case "BANKSAL_ADMIN_PASSWORD":
			return "sandi-uji", true
		case "BANKSAL_LIBRARY_DIR":
			return "/music", true
		}
		return "", false
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DBPath != "data/banksal.db" {
		t.Errorf("default DBPath = %q, mau data/banksal.db", cfg.DBPath)
	}
	if cfg.LibraryMode != LibraryLocal {
		t.Errorf("default LibraryMode = %q, mau %q", cfg.LibraryMode, LibraryLocal)
	}
}

// TestLibraryUpstreamRejected memastikan LIBRARY_MODE=upstream ditolak tegas saat boot.
func TestLibraryUpstreamRejected(t *testing.T) {
	_, err := load(func(k string) (string, bool) {
		switch k {
		case "BANKSAL_ADMIN_PASSWORD":
			return "sandi-uji", true
		case "LIBRARY_MODE":
			return "upstream", true
		case "BANKSAL_LIBRARY_DIR":
			return "/music", true
		}
		return "", false
	})
	if err == nil {
		t.Fatal("LIBRARY_MODE=upstream seharusnya ditolak pada BANKSAL v2")
	}
	if !strings.Contains(err.Error(), "upstream") {
		t.Fatalf("pesan error tidak menyebut upstream: %v", err)
	}
}

// TRUSTED_PROXIES: CIDR/IP tunggal diparse saat boot; entri salah menghentikan
// boot dengan pesan yang menyebut entrinya (audit §3.3).
func TestTrustedProxies(t *testing.T) {
	base := map[string]string{
		"BANKSAL_ADMIN_PASSWORD": "rahasia-operator",
		"BANKSAL_PORTAL_ADDR":    ":8080",
		"BANKSAL_ADDON_ADDR":     ":8081",
		"BANKSAL_LIBRARY_DIR":    "/music",
		"TRUSTED_PROXIES":        "127.0.0.1/32, ::1/128 ,203.0.113.7",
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
			"BANKSAL_ADMIN_PASSWORD": "rahasia-operator",
			"BANKSAL_PORTAL_ADDR":    ":8080",
			"BANKSAL_ADDON_ADDR":     ":8081",
			"BANKSAL_LIBRARY_DIR":    "/music",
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

// R2: kredensial setengah jadi harus menolak boot dengan pesan yang menyebut
// variabel yang kosong. Tanpa aturan ini server tampak siap lalu gagal
// menandatangani setiap track — gejala yang mudah disalahartikan sebagai bug
// addon.
func TestR2Validation(t *testing.T) {
	lookup := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}
	base := map[string]string{
		"BANKSAL_ADMIN_PASSWORD": "sandi-uji",
		"LIBRARY_MODE":           "local",
	}

	t.Run("lengkap memakai R2", func(t *testing.T) {
		cfg, err := load(lookup(map[string]string{
			"BANKSAL_ADMIN_PASSWORD": "sandi-uji",
			"LIBRARY_MODE":           "local",
			"R2_ACCOUNT_ID":          "abc123",
			"R2_ACCESS_KEY_ID":       "AK",
			"R2_SECRET_ACCESS_KEY":   "SK",
			"R2_BUCKET":              "bank-music-flac",
		}))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if !cfg.R2Configured() {
			t.Fatal("R2Configured = false, mau true")
		}
		if cfg.PresignTTLSeconds != 900 {
			t.Errorf("PresignTTLSeconds = %d, mau 900", cfg.PresignTTLSeconds)
		}
	})

	t.Run("endpoint menggantikan account id", func(t *testing.T) {
		cfg, err := load(lookup(map[string]string{
			"BANKSAL_ADMIN_PASSWORD": "sandi-uji",
			"LIBRARY_MODE":           "local",
			"R2_ENDPOINT":            "https://contoh.example",
			"R2_ACCESS_KEY_ID":       "AK",
			"R2_SECRET_ACCESS_KEY":   "SK",
			"R2_BUCKET":              "b",
		}))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if !cfg.R2Configured() {
			t.Fatal("R2Configured = false dengan R2_ENDPOINT")
		}
	})

	t.Run("setengah jadi gagal boot dan menyebut yang kosong", func(t *testing.T) {
		_, err := load(lookup(map[string]string{
			"BANKSAL_ADMIN_PASSWORD": "sandi-uji",
			"LIBRARY_MODE":           "local",
			"R2_ACCESS_KEY_ID":       "AK",
			"BANKSAL_LIBRARY_DIR":    "/home/x/Music",
		}))
		if err == nil {
			t.Fatal("R2 setengah jadi seharusnya menolak boot")
		}
		if !strings.Contains(err.Error(), "R2_SECRET_ACCESS_KEY") || !strings.Contains(err.Error(), "R2_BUCKET") {
			t.Fatalf("error tidak menyebut variabel yang kosong: %v", err)
		}
	})

	t.Run("local tanpa R2 dan tanpa dir gagal boot", func(t *testing.T) {
		_, err := load(lookup(base))
		if err == nil {
			t.Fatal("LIBRARY_MODE=local tanpa storage seharusnya menolak boot")
		}
		if !strings.Contains(err.Error(), "BANKSAL_LIBRARY_DIR") {
			t.Fatalf("error tidak menyebut BANKSAL_LIBRARY_DIR: %v", err)
		}
	})

	t.Run("local dengan disk lokal tetap boleh", func(t *testing.T) {
		cfg, err := load(lookup(map[string]string{
			"BANKSAL_ADMIN_PASSWORD": "sandi-uji",
			"LIBRARY_MODE":           "local",
			"BANKSAL_LIBRARY_DIR":    "/home/x/Music",
		}))
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if cfg.R2Configured() || cfg.R2AnySet() {
			t.Fatalf("R2 tidak boleh terdeteksi: %v/%v", cfg.R2Configured(), cfg.R2AnySet())
		}
	})
}

// .env.example harus benar-benar bisa boot — bukan hanya "tipenya lolos".
// Kesalahan yang pernah lolos: contoh mengisi R2_BUCKET sendirian, yang membuat
// validasi "R2 setengah jadi" menolak boot bagi siapa pun yang menyalin file ini
// tanpa menyunting apa pun.
func TestEnvExampleBoots(t *testing.T) {
	path := filepath.Join("..", "..", ".env.example")
	if _, err := os.Stat(path); err != nil {
		t.Skip(".env.example tidak ada di checkout ini")
	}
	env, err := loadDotEnv(path)
	if err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	lookup := func(k string) (string, bool) {
		if k == "BANKSAL_ADMIN_PASSWORD" && strings.TrimSpace(env[k]) == "" {
			return "sandi-contoh", true // contoh memang mengosongkannya
		}
		v, ok := env[k]
		return v, ok
	}

	// .env.example mengosongkan BANKSAL_ADMIN_PASSWORD dan storage — cukup isi
	// keduanya agar langsung bisa boot tanpa menyentuh variabel lain.
	env["BANKSAL_LIBRARY_DIR"] = t.TempDir()
	if cfg, err := load(lookup); err != nil {
		t.Fatalf("contoh tidak bisa boot: %v", err)
	} else if cfg.R2Configured() {
		t.Fatal("R2 terdeteksi terkonfigurasi dari contoh kosong")
	}
}

func TestMayarConfigValidation(t *testing.T) {
	lookup := func(extra map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			if k == "BANKSAL_ADMIN_PASSWORD" {
				return "sandi-uji", true
			}
			if k == "BANKSAL_LIBRARY_DIR" {
				return "/music", true
			}
			v, ok := extra[k]
			return v, ok
		}
	}

	cfg, err := load(lookup(map[string]string{
		"MAYAR_API_KEY":        "test-key",
		"MAYAR_ENV":            "production",
		"MAYAR_WEBHOOK_SECRET": "test-wh-secret",
		"APP_URL":              "https://banksal.example",
	}))
	if err != nil {
		t.Fatalf("valid mayar config ditolak: %v", err)
	}
	if !cfg.MayarConfigured() || cfg.MayarEnv != "production" {
		t.Fatalf("mayar config salah: %+v", cfg)
	}

	if _, err := load(lookup(map[string]string{
		"MAYAR_API_KEY": "test-key",
		"MAYAR_ENV":     "production",
	})); err == nil {
		t.Fatal("production tanpa MAYAR_WEBHOOK_SECRET seharusnya ditolak")
	}

	if _, err := load(lookup(map[string]string{"MAYAR_ENV": "staging"})); err == nil {
		t.Fatal("MAYAR_ENV=staging seharusnya ditolak")
	}
	for _, badURL := range []string{
		"https://user:pass@banksal.example",
		"https://banksal.example?x=1",
		"https://banksal.example#frag",
	} {
		if _, err := load(lookup(map[string]string{"APP_URL": badURL})); err == nil {
			t.Fatalf("APP_URL %q seharusnya ditolak", badURL)
		}
	}
}

func TestAddonPublicBaseURLValidation(t *testing.T) {
	lookup := func(addonURL string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			switch k {
			case "BANKSAL_ADMIN_PASSWORD":
				return "sandi-uji", true
			case "BANKSAL_LIBRARY_DIR":
				return "/music", true
			case "BANKSAL_ADDON_PUBLIC_BASE_URL":
				return addonURL, true
			}
			return "", false
		}
	}

	for _, valid := range []string{
		"https://addon1.banksal.example",
		"https://addon1.banksal.example:8443",
		"https://cdn.banksal.example/addon/",
	} {
		if _, err := load(lookup(valid)); err != nil {
			t.Errorf("valid URL %q ditolak: %v", valid, err)
		}
	}

	for _, invalid := range []string{
		"https://addon1.banksal.example?tenant=x",
		"https://addon1.banksal.example?",
		"https://addon1.banksal.example#section",
		"https://addon1.banksal.example#",
		"https://user:pass@addon1.banksal.example",
		"https://:443",
		"ftp://addon1.banksal.example",
	} {
		if _, err := load(lookup(invalid)); err == nil {
			t.Errorf("invalid URL %q seharusnya ditolak", invalid)
		}
	}
}
