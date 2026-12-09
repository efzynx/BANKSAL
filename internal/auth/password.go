// Package auth menyediakan hash kata sandi argon2id. Dipakai untuk Password Key
// (portal) dan, di fase berikutnya, kata sandi operator.
//
// Parameter mengikuti docs/ARCHITECTURE.md §2: argon2id, m=64 MiB, t=3, p=2,
// salt 16 byte acak, key 32 byte, disimpan sebagai PHC string dengan base64 raw
// standard encoding tanpa padding.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameter argon2id (m dalam KiB).
const (
	argonMemory  uint32 = 64 * 1024 // 64 MiB
	argonTime    uint32 = 3
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32

	saltLen = 16
)

// Batas parse PHC. PHC asing yang meminta memori/waktu jauh di atas parameter
// kita ditolak supaya file database yang rusak tidak bisa memicu alokasi besar.
const (
	maxMemory  uint32 = 1024 * 1024 // 1 GiB
	minMemory  uint32 = 8
	maxTime    uint32 = 16
	maxThreads uint8  = 16
	maxSaltLen        = 64
	maxKeyLen         = 128
)

// HashPassword menghasilkan PHC string argon2id untuk pw:
//
//	$argon2id$v=19$m=65536,t=3,p=2$<b64salt>$<b64key>
func HashPassword(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: baca salt acak: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword mengembalikan true bila pw cocok dengan PHC string phc.
// PHC yang rusak, kosong, atau memakai parameter asing → false (tanpa panic).
func VerifyPassword(phc, pw string) bool {
	salt, want, memory, timeCost, threads, ok := parsePHC(phc)
	if !ok {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// parsePHC memecah PHC string argon2id menjadi komponennya. ok=false untuk
// bentuk apa pun yang tidak kita kenal.
func parsePHC(phc string) (salt, key []byte, memory, timeCost uint32, threads uint8, ok bool) {
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, key]
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return nil, nil, 0, 0, 0, false
	}
	if parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return nil, nil, 0, 0, 0, false
	}

	seen := 0
	for _, field := range strings.Split(parts[3], ",") {
		name, value, found := strings.Cut(field, "=")
		if !found {
			return nil, nil, 0, 0, 0, false
		}
		switch name {
		case "m":
			n, err := strconv.ParseUint(value, 10, 32)
			if err != nil || n < uint64(minMemory) || n > uint64(maxMemory) {
				return nil, nil, 0, 0, 0, false
			}
			memory = uint32(n)
			seen |= 1
		case "t":
			n, err := strconv.ParseUint(value, 10, 32)
			if err != nil || n < 1 || n > uint64(maxTime) {
				return nil, nil, 0, 0, 0, false
			}
			timeCost = uint32(n)
			seen |= 2
		case "p":
			n, err := strconv.ParseUint(value, 10, 8)
			if err != nil || n < 1 || n > uint64(maxThreads) {
				return nil, nil, 0, 0, 0, false
			}
			threads = uint8(n)
			seen |= 4
		default:
			return nil, nil, 0, 0, 0, false
		}
	}
	if seen != 7 {
		return nil, nil, 0, 0, 0, false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > maxSaltLen {
		return nil, nil, 0, 0, 0, false
	}
	key, err = base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > maxKeyLen {
		return nil, nil, 0, 0, 0, false
	}
	return salt, key, memory, timeCost, threads, true
}
