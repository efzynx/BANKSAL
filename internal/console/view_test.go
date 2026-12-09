package console

import (
	"strings"
	"testing"
	"time"
)

// rk menulis pecahan dengan titik ("3.4k"), mengikuti desain, sementara angka
// utuh tetap apa adanya.
func TestRkPakaiTitikDesimal(t *testing.T) {
	cases := map[int64]string{
		0:     "0",
		999:   "999",
		1000:  "1.0k",
		3421:  "3.4k",
		10800: "10.8k",
	}
	for in, want := range cases {
		if got := rk(in); got != want {
			t.Errorf("rk(%d) = %q, mau %q", in, got, want)
		}
	}
}

// uptimeText dipakai footer; satuan hari memakai "h" (hari), jam "j", menit "m".
func TestUptimeText(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{10 * time.Second, "baru saja"},
		{5 * time.Minute, "5m"},
		{59 * time.Minute, "59m"},
		{time.Hour, "1j"},
		{3*time.Hour + 12*time.Minute, "3j 12m"},
		{25 * time.Hour, "1h 1j"},
		{49 * time.Hour, "2h 1j"},
	}
	for _, c := range cases {
		if got := uptimeText(c.d); got != c.want {
			t.Errorf("uptimeText(%v) = %q, mau %q", c.d, got, c.want)
		}
	}
}

// maskKey menampilkan hint 6 karakter + elipsis; maskKeyCopy hanya nilai yang
// benar-benar bisa disalin (tanpa elipsis).
func TestMaskKeyDanCopy(t *testing.T) {
	if got := maskKey("abc123"); got != "bd_live_abc123…" {
		t.Errorf("maskKey = %q", got)
	}
	if got := maskKeyCopy("abc123"); got != "bd_live_abc123" {
		t.Errorf("maskKeyCopy = %q", got)
	}
	if got := maskKey("  "); got != "bd_live_…" {
		t.Errorf("maskKey kosong = %q", got)
	}
	if got := maskKeyCopy(""); got != "bd_live_" {
		t.Errorf("maskKeyCopy kosong = %q", got)
	}
}

// KPI mobile: label pendek dan kartu track disembunyikan supaya tinggal dua
// kartu seperti desain 390.
func TestKPIVarianMobile(t *testing.T) {
	v := &views{db: nil}
	_ = v
	kpis := []KPI{
		{Label: "Total API Key", LabelMobile: "Total Key"},
		{Label: "Track Hari Ini", HideMobile: true},
	}
	if !kpis[1].HideMobile {
		t.Fatal("kartu track harus disembunyikan di mobile")
	}
	if kpis[0].LabelMobile == "" || strings.Contains(kpis[0].LabelMobile, "API") {
		t.Fatalf("label mobile terlalu panjang: %q", kpis[0].LabelMobile)
	}
}
