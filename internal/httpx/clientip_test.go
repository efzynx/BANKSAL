package httpx

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mustNets(t *testing.T, entries ...string) []*net.IPNet {
	t.Helper()
	nets, err := ParseTrustedProxies(entries)
	if err != nil {
		t.Fatalf("ParseTrustedProxies(%v): %v", entries, err)
	}
	return nets
}

func TestParseTrustedProxies(t *testing.T) {
	t.Run("cidr dan IP tunggal", func(t *testing.T) {
		nets := mustNets(t, " 127.0.0.1/32 ", "::1/128", "203.0.113.7", "2001:db8::/32", "")
		if len(nets) != 4 {
			t.Fatalf("jumlah jaringan = %d, mau 4", len(nets))
		}
		if !nets[0].Contains(net.ParseIP("127.0.0.1")) || nets[0].Contains(net.ParseIP("127.0.0.2")) {
			t.Fatalf("127.0.0.1/32 salah: %v", nets[0])
		}
		if !nets[2].Contains(net.ParseIP("203.0.113.7")) || nets[2].Contains(net.ParseIP("203.0.113.8")) {
			t.Fatalf("IP tunggal harus jadi /32: %v", nets[2])
		}
		if !nets[3].Contains(net.ParseIP("2001:db8::99")) {
			t.Fatalf("IPv6 CIDR tidak cocok: %v", nets[3])
		}
	})

	t.Run("entri salah ditolak dengan nama entri", func(t *testing.T) {
		for _, bad := range []string{"bukan-ip", "10.0.0.0/33", "127.0.0.1/abc", "1.2.3"} {
			nets, err := ParseTrustedProxies([]string{"127.0.0.1/32", bad})
			if err == nil {
				t.Fatalf("%q seharusnya ditolak (dapat %v)", bad, nets)
			}
			if !strings.Contains(err.Error(), bad) {
				t.Fatalf("error %q tidak menyebut entri %q", err, bad)
			}
		}
	})

	t.Run("kosong berarti tidak ada proxy tepercaya", func(t *testing.T) {
		nets, err := ParseTrustedProxies(nil)
		if err != nil || len(nets) != 0 {
			t.Fatalf("nil → %v, %v; mau kosong tanpa error", nets, err)
		}
		nets, err = ParseTrustedProxies([]string{"", "  "})
		if err != nil || len(nets) != 0 {
			t.Fatalf("entri kosong → %v, %v; mau kosong tanpa error", nets, err)
		}
	})
}

func TestClientIP(t *testing.T) {
	loopback := mustNets(t, "127.0.0.1/32", "::1/128")

	cases := []struct {
		name    string
		trusted []*net.IPNet
		remote  string
		header  map[string]string
		want    string
	}{
		{
			name:    "tanpa proxy tepercaya, XFF diabaikan",
			trusted: nil,
			remote:  "192.0.2.5:5555",
			header:  map[string]string{"X-Forwarded-For": "198.51.100.7"},
			want:    "192.0.2.5",
		},
		{
			name:    "tanpa proxy tepercaya, CF diabaikan",
			trusted: nil,
			remote:  "192.0.2.5:5555",
			header:  map[string]string{"CF-Connecting-IP": "203.0.113.9"},
			want:    "192.0.2.5",
		},
		{
			name:    "remote di luar daftar, header diabaikan",
			trusted: loopback,
			remote:  "192.0.2.5:5555",
			header:  map[string]string{"CF-Connecting-IP": "203.0.113.9", "X-Forwarded-For": "198.51.100.7"},
			want:    "192.0.2.5",
		},
		{
			name:    "remote tepercaya, CF menang",
			trusted: loopback,
			remote:  "127.0.0.1:12345",
			header:  map[string]string{"CF-Connecting-IP": "203.0.113.9", "X-Forwarded-For": "198.51.100.7"},
			want:    "203.0.113.9",
		},
		{
			name:    "remote tepercaya, XFF entri pertama",
			trusted: loopback,
			remote:  "127.0.0.1:12345",
			header:  map[string]string{"X-Forwarded-For": "198.51.100.7, 10.0.0.2"},
			want:    "198.51.100.7",
		},
		{
			name:    "remote tepercaya IPv6 loopback",
			trusted: loopback,
			remote:  "[::1]:8080",
			header:  map[string]string{"X-Forwarded-For": "2001:db8::1"},
			want:    "2001:db8::1",
		},
		{
			name:    "header sampah jatuh ke RemoteAddr",
			trusted: loopback,
			remote:  "127.0.0.1:12345",
			header:  map[string]string{"X-Forwarded-For": "unknown", "CF-Connecting-IP": "bukan-ip"},
			want:    "127.0.0.1",
		},
		{
			name:    "tanpa port dan tanpa header",
			trusted: loopback,
			remote:  "192.0.2.5",
			want:    "192.0.2.5",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			if got := ClientIP(req, tc.trusted); got != tc.want {
				t.Fatalf("ClientIP = %q, mau %q", got, tc.want)
			}
		})
	}

	t.Run("request nil", func(t *testing.T) {
		if got := ClientIP(nil, nil); got != "" {
			t.Fatalf("ClientIP(nil) = %q", got)
		}
	})
}
