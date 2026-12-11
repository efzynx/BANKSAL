package secretbox

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net/netip"
	"testing"
)

func TestParseAndGenerateKey(t *testing.T) {
	b64, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	k, err := ParseKey(b64)
	if err != nil {
		t.Fatalf("ParseKey(base64): %v", err)
	}
	if len(k) != KeySize {
		t.Fatalf("len = %d, mau %d", len(k), KeySize)
	}

	hexStr := hex.EncodeToString(k)
	k2, err := ParseKey(hexStr)
	if err != nil {
		t.Fatalf("ParseKey(hex): %v", err)
	}
	if !bytes.Equal(k, k2) {
		t.Fatal("hex dan base64 menghasilkan byte berbeda")
	}

	for _, bad := range []string{"", "pendek", "zzzz", "YWJj"} {
		if _, err := ParseKey(bad); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ParseKey(%q) = %v, mau ErrInvalidKey", bad, err)
		}
	}
}

func TestSealAndOpenWithAAD(t *testing.T) {
	rawKey, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	key, _ := ParseKey(rawKey)

	plain := []byte("r2-super-secret-access-key")
	aad := []byte("user:7:r2_secret")

	ct1, err := Seal(key, plain, aad)
	if err != nil {
		t.Fatalf("Seal 1: %v", err)
	}
	ct2, err := Seal(key, plain, aad)
	if err != nil {
		t.Fatalf("Seal 2: %v", err)
	}
	if bytes.Equal(ct1, ct2) {
		t.Fatal("dua enkripsi plaintext sama menghasilkan ciphertext identik (nonce harus acak)")
	}

	got, err := Open(key, ct1, aad)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, mau %q", got, plain)
	}

	// AAD milik user lain harus ditolak.
	if _, err := Open(key, ct1, []byte("user:8:r2_secret")); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("Open dengan AAD salah = %v, mau ErrDecryptFailed", err)
	}

	// Ciphertext yang dimodifikasi harus ditolak.
	tampered := append([]byte(nil), ct1...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := Open(key, tampered, aad); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("Open ciphertext rusak = %v, mau ErrDecryptFailed", err)
	}
}

func TestValidateStorageEndpoint(t *testing.T) {
	validR2 := []string{
		"https://abc123def456.r2.cloudflarestorage.com",
		"https://abc123def456.eu.r2.cloudflarestorage.com/",
		"https://abc123.r2.cloudflarestorage.com:443",
	}
	for _, u := range validR2 {
		if _, err := ValidateStorageEndpoint(u, false); err != nil {
			t.Errorf("ValidateStorageEndpoint(%q, false) gagal: %v", u, err)
		}
	}

	blocked := []string{
		"",
		"http://abc123.r2.cloudflarestorage.com",
		"https://localhost",
		"https://127.0.0.1",
		"https://169.254.169.254",
		"https://10.0.0.5",
		"https://[::1]",
		"https://internal.local",
		"https://service.internal",
		"https://user:pass@abc123.r2.cloudflarestorage.com",
		"https://abc123.r2.cloudflarestorage.com/bucket",
		"https://abc123.r2.cloudflarestorage.com?x=1",
		"https://abc123.r2.cloudflarestorage.com:8443",
		"https://evil.example.com",
		"https://.r2.cloudflarestorage.com",
	}
	for _, u := range blocked {
		if _, err := ValidateStorageEndpoint(u, false); !errors.Is(err, ErrUnsafeEndpoint) {
			t.Errorf("ValidateStorageEndpoint(%q, false) = %v, mau ErrUnsafeEndpoint", u, err)
		}
	}

	// Mode custom S3 mengizinkan domain publik HTTPS, tapi tetap memblokir IP privat/metadata.
	if _, err := ValidateStorageEndpoint("https://s3.us-east-1.amazonaws.com", true); err != nil {
		t.Errorf("custom S3 publik gagal: %v", err)
	}
	if _, err := ValidateStorageEndpoint("https://169.254.169.254", true); !errors.Is(err, ErrUnsafeEndpoint) {
		t.Errorf("metadata IP harus tetap diblokir pada custom S3: %v", err)
	}
}

func TestSafeDialControlAndBlockedIPs(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.5.4",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.5",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
		"::ffff:127.0.0.1",
	}
	for _, ip := range blockedIPs {
		addr := netip.MustParseAddr(ip)
		if !IsBlockedIP(addr) {
			t.Errorf("IsBlockedIP(%s) = false, mau true", ip)
		}
		if err := SafeDialControl("tcp4", ip+":443", nil); !errors.Is(err, ErrUnsafeEndpoint) {
			if ip[0] != ':' {
				t.Errorf("SafeDialControl(%s:443) = %v, mau ErrUnsafeEndpoint", ip, err)
			}
		}
	}

	if IsBlockedIP(netip.MustParseAddr("1.1.1.1")) {
		t.Error("1.1.1.1 tidak boleh diblokir")
	}
	if err := SafeDialControl("tcp4", "1.1.1.1:443", nil); err != nil {
		t.Errorf("SafeDialControl(1.1.1.1:443) gagal: %v", err)
	}
}
