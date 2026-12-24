// Package httpx berisi helper HTTP kecil yang dipakai bersama oleh kedua
// listener (konsol dan addon), supaya "siapa IP klien" hanya punya satu
// definisi (docs/AUDIT-REVIEW.md §3.3, §3.6, §5.1).
package httpx

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// ParseTrustedProxies mengubah daftar entri TRUSTED_PROXIES menjadi jaringan
// IP. Entri boleh CIDR ("127.0.0.1/32", "::1/128", "10.0.0.0/8") atau satu
// alamat telanjang ("203.0.113.7" → /32, "2001:db8::1" → /128). Entri kosong
// diabaikan supaya "a,,b" tetap terbaca.
//
// Error selalu menyebut entri yang bermasalah: pesan ini muncul apa adanya saat
// boot, jadi operator tahu nilai mana yang harus dibetulkan.
func ParseTrustedProxies(entries []string) ([]*net.IPNet, error) {
	var nets []*net.IPNet
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			_, n, err := net.ParseCIDR(entry)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: %q bukan CIDR yang valid (%v)", entry, err)
			}
			nets = append(nets, n)
			continue
		}
		ip := parseIP(entry)
		if ip == nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q bukan alamat IP atau CIDR yang valid", entry)
		}
		if v4 := ip.To4(); v4 != nil {
			nets = append(nets, &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)})
			continue
		}
		nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
	}
	return nets, nil
}

// ClientIP mengembalikan alamat IP klien untuk satu request.
//
// Aturannya satu arah dan tidak bisa ditebak dari header saja:
//   - RemoteAddr di luar daftar proxy tepercaya → RemoteAddr dipakai apa adanya,
//     CF-Connecting-IP dan X-Forwarded-For diabaikan sepenuhnya.
//   - RemoteAddr di dalam daftar → CF-Connecting-IP, lalu entri pertama
//     X-Forwarded-For, lalu RemoteAddr.
//
// Daftar kosong berarti tidak ada header yang dipercaya. Itu default yang aman:
// tanpa proxy di depan, header apa pun berasal dari klien dan tidak boleh
// menentukan identitasnya.
func ClientIP(r *http.Request, trusted []*net.IPNet) string {
	if r == nil {
		return ""
	}
	remote := parseIP(r.RemoteAddr)
	if remote == nil {
		// RemoteAddr bukan IP (mis. socket unix): jangan mengarang nilai,
		// kembalikan apa adanya supaya tetap terlihat di log.
		return strings.TrimSpace(r.RemoteAddr)
	}
	remoteStr := remote.String()
	if !isTrusted(remote, trusted) {
		return remoteStr
	}
	if ip := parseIP(r.Header.Get("CF-Connecting-IP")); ip != nil {
		return ip.String()
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		first, _, _ := strings.Cut(v, ",")
		if ip := parseIP(first); ip != nil {
			return ip.String()
		}
	}
	return remoteStr
}

// IsTrustedProxy melaporkan apakah remote peer request berada di salah satu
// jaringan proxy tepercaya. Daftar kosong selalu mengembalikan false.
func IsTrustedProxy(r *http.Request, trusted []*net.IPNet) bool {
	if r == nil || len(trusted) == 0 {
		return false
	}
	remote := parseIP(r.RemoteAddr)
	if remote == nil {
		return false
	}
	return isTrusted(remote, trusted)
}

// isTrusted melaporkan apakah ip berada di salah satu jaringan tepercaya.
func isTrusted(ip net.IP, trusted []*net.IPNet) bool {
	for _, n := range trusted {
		if n != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// parseIP membaca "1.2.3.4", "1.2.3.4:5678", "[2001:db8::1]:443", "2001:db8::1",
// dan bentuk ber-zone ("fe80::1%eth0"). Nilai yang tidak bisa dibaca → nil,
// sehingga pemanggil bisa jatuh ke sumber berikutnya, bukan memakai sampah.
func parseIP(raw string) net.IP {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(v); err == nil {
		v = host
	}
	v = strings.Trim(v, "[]")
	if i := strings.IndexByte(v, '%'); i >= 0 {
		v = v[:i]
	}
	return net.ParseIP(strings.TrimSpace(v))
}
