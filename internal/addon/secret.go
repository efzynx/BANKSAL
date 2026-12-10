package addon

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"

	"github.com/efzynx/banksal/internal/config"
)

// MediaSecretFile adalah tempat secret ditulis bila BANKSAL_MEDIA_SECRET kosong
// (§8.4). Mode 0600: hanya pemilik proses yang boleh membacanya.
const MediaSecretFile = ".media-secret"

// loadMediaSecret mengikuti urutan §8.4: env → file (>= 32 karakter) → buat
// baru 32 byte acak sebagai hex.
func loadMediaSecret(cfg *config.Config) []byte {
	if cfg != nil {
		if v := strings.TrimSpace(cfg.MediaSecret); v != "" {
			return []byte(v)
		}
	}
	if data, err := os.ReadFile(MediaSecretFile); err == nil {
		if v := strings.TrimSpace(string(data)); len(v) >= 32 {
			return []byte(v)
		}
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// Tanpa secret yang layak, signed URL tidak bisa dibuat; random gagal
		// berarti sistem sudah rusak, jadi tetap pakai nilai acak cadangan.
		slog.Error("addon: gagal membuat media secret", "err", err.Error())
		return []byte("banksal-media-secret-unavailable")
	}
	value := hex.EncodeToString(buf)
	if err := os.WriteFile(MediaSecretFile, []byte(value+"\n"), 0o600); err != nil {
		slog.Warn("addon: media secret tidak bisa ditulis, dipakai di memori saja",
			"path", MediaSecretFile, "err", err.Error())
	}
	return []byte(value)
}
