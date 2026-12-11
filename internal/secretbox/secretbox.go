// Package secretbox menyediakan enkripsi terautentikasi AES-256-GCM untuk
// menyimpan kredensial BYO R2 dan token OpenSubsonic di SQLite, serta validasi
// endpoint & dialer anti-SSRF untuk koneksi storage milik pengguna.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	// KeySize adalah ukuran kunci AES-256 dalam byte.
	KeySize = 32
	// nonceSize adalah ukuran nonce standar GCM (96 bit).
	nonceSize = 12
)

var (
	// ErrInvalidKey menandai kunci enkripsi tidak valid atau bukan 32 byte.
	ErrInvalidKey = errors.New("secretbox: kunci enkripsi harus tepat 32 byte (hex 64 karakter atau base64)")
	// ErrDecryptFailed menandai ciphertext rusak, kunci salah, atau AAD tidak cocok.
	ErrDecryptFailed = errors.New("secretbox: dekripsi gagal")
	// ErrUnsafeEndpoint menandai endpoint BYO storage tidak memenuhi aturan keamanan/SSRF.
	ErrUnsafeEndpoint = errors.New("secretbox: endpoint storage tidak diizinkan")
)

// ParseKey mem-parse kunci 32 byte dari hex (64 karakter) atau base64
// (standard/URL/raw). Mengembalikan salinan slice baru.
func ParseKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, ErrInvalidKey
	}
	if len(s) == KeySize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	return nil, ErrInvalidKey
}

// GenerateKey membuat kunci 32 byte acak dan mengembalikannya dalam base64 standar.
func GenerateKey() (string, error) {
	raw := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", fmt.Errorf("secretbox: baca byte acak: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// Seal mengenkripsi plaintext memakai AES-256-GCM dengan nonce 12 byte acak
// yang ditempel di depan ciphertext. aad (Additional Authenticated Data, mis.
// "user:42:r2_secret") mengikat ciphertext ke pemilik & konteksnya sehingga
// tidak bisa dipindahkan ke baris/akun lain.
func Seal(key, plaintext, aad []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: gcm: %w", err)
	}
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("secretbox: nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, aad), nil
}

// Open mendekripsi ciphertext hasil Seal dan memverifikasi tag GCM + aad.
func Open(key, ciphertext, aad []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: gcm: %w", err)
	}
	if len(ciphertext) < nonceSize+gcm.Overhead() {
		return nil, ErrDecryptFailed
	}
	nonce := ciphertext[:nonceSize]
	body := ciphertext[nonceSize:]
	plain, err := gcm.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return plain, nil
}

// ValidateStorageEndpoint memastikan URL endpoint BYO storage aman terhadap SSRF:
//   - wajib https:// tanpa userinfo, query, maupun fragment
//   - menolak host internal (localhost, .local, .internal) dan IP privat/loopback
//   - secara default (allowCustomS3=false) hanya mengizinkan *.r2.cloudflarestorage.com
func ValidateStorageEndpoint(rawURL string, allowCustomS3 bool) (*url.URL, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return nil, fmt.Errorf("%w: endpoint kosong", ErrUnsafeEndpoint)
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("%w: URL tidak valid", ErrUnsafeEndpoint)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("%w: hanya skema https:// yang diizinkan", ErrUnsafeEndpoint)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: endpoint tidak boleh memuat kredensial, query, atau fragment", ErrUnsafeEndpoint)
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("%w: endpoint tidak boleh memuat path", ErrUnsafeEndpoint)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return nil, fmt.Errorf("%w: host kosong", ErrUnsafeEndpoint)
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("%w: hanya port 443 yang diizinkan", ErrUnsafeEndpoint)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, fmt.Errorf("%w: host internal ditolak", ErrUnsafeEndpoint)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !allowCustomS3 || IsBlockedIP(addr) {
			return nil, fmt.Errorf("%w: alamat IP tidak diizinkan", ErrUnsafeEndpoint)
		}
	}
	if !allowCustomS3 && !isCloudflareR2Host(host) {
		return nil, fmt.Errorf("%w: hanya endpoint *.r2.cloudflarestorage.com yang diizinkan", ErrUnsafeEndpoint)
	}
	u.Scheme = "https"
	u.Path = ""
	return u, nil
}

// isCloudflareR2Host memeriksa bentuk <account-id>.r2.cloudflarestorage.com
// (termasuk varian yurisdiksi seperti <account-id>.eu.r2.cloudflarestorage.com).
func isCloudflareR2Host(host string) bool {
	const suffix = ".r2.cloudflarestorage.com"
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	prefix := strings.TrimSuffix(host, suffix)
	if prefix == "" || strings.HasPrefix(prefix, ".") || strings.HasSuffix(prefix, ".") || strings.Contains(prefix, "..") {
		return false
	}
	for _, r := range prefix {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.'
		if !ok {
			return false
		}
	}
	return true
}

// cgnatPrefix adalah 100.64.0.0/10 (RFC 6598 Shared Address Space, sering dipakai
// jaringan internal cloud/Tailscale).
var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// IsBlockedIP melaporkan apakah IP berada di rentang non-publik (loopback, privat,
// link-local/cloud metadata 169.254.169.254, CGNAT, multicast, unspecified).
func IsBlockedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	if addr.Is4() && cgnatPrefix.Contains(addr) {
		return true
	}
	return false
}

// SafeDialControl memblokir koneksi TCP ke IP non-publik tepat sebelum connect(),
// menutup serangan DNS rebinding pada endpoint BYO storage.
func SafeDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: alamat dial tidak valid", ErrUnsafeEndpoint)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: IP hasil resolusi tidak valid", ErrUnsafeEndpoint)
	}
	if IsBlockedIP(addr) {
		return fmt.Errorf("%w: koneksi ke IP privat/lokal diblokir (%s)", ErrUnsafeEndpoint, addr.String())
	}
	return nil
}

// SafeHTTPClient merakit *http.Client khusus koneksi BYO storage yang menerapkan
// SafeDialControl dan menolak redirect otomatis ke host lain.
func SafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   SafeDialControl,
	}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
