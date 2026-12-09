package auth

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestHashPasswordPHCShape(t *testing.T) {
	phc, err := HashPassword("rahasia123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	const wantPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"
	if !strings.HasPrefix(phc, wantPrefix) {
		t.Fatalf("PHC = %q, mau prefix %q", phc, wantPrefix)
	}
	parts := strings.Split(phc, "$")
	if len(parts) != 6 {
		t.Fatalf("PHC punya %d bagian, mau 6: %q", len(parts), phc)
	}
	for _, p := range parts[4:] {
		if strings.Contains(p, "=") {
			t.Errorf("bagian PHC %q memakai padding '='; harus base64 raw std", p)
		}
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("salt bukan base64 raw std: %v", err)
	}
	if len(salt) != 16 {
		t.Errorf("panjang salt = %d, mau 16", len(salt))
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("key bukan base64 raw std: %v", err)
	}
	if len(key) != 32 {
		t.Errorf("panjang key = %d, mau 32", len(key))
	}
}

func TestHashPasswordUniqueSalt(t *testing.T) {
	a, err := HashPassword("sama-persis")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	b, err := HashPassword("sama-persis")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if a == b {
		t.Fatal("dua hash untuk password sama identik; salt tidak acak")
	}
	for _, phc := range []string{a, b} {
		if !VerifyPassword(phc, "sama-persis") {
			t.Fatalf("VerifyPassword gagal untuk %q", phc)
		}
	}
}

func TestVerifyPassword(t *testing.T) {
	phc, err := HashPassword("kata-sandi-uji")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if !VerifyPassword(phc, "kata-sandi-uji") {
		t.Fatal("password benar ditolak")
	}
	for _, wrong := range []string{"", "kata-sandi-uj", "KATA-SANDI-UJI", "kata-sandi-ujix"} {
		if VerifyPassword(phc, wrong) {
			t.Errorf("password salah %q diterima", wrong)
		}
	}

	// PHC rusak / asing → false, tanpa panic.
	broken := []string{
		"",
		"$",
		"bukan-phc",
		"$argon2id$v=19$m=65536,t=3,p=2$pendek",
		"$argon2id$v=19$m=65536,t=3,p=2$$",
		"$argon2id$v=19$m=65536,t=3,p=2$!!!$!!!",
		"$argon2i$v=19$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
		"$argon2id$v=19$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U$extra",
		"$argon2id$v=16$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
		"$argon2id$v=19$m=999999999,t=3,p=2$c2FsdHNhbHRzYWx0c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
		"$argon2id$v=19$m=65536$c2FsdHNhbHRzYWx0c2E$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
	}
	for _, b := range broken {
		if VerifyPassword(b, "apa-saja") {
			t.Errorf("PHC rusak %q diterima", b)
		}
	}

	// PHC valid tapi untuk password lain.
	other, err := HashPassword("lain-sekali")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if VerifyPassword(other, "kata-sandi-uji") {
		t.Error("PHC dengan password lain diterima")
	}
}
