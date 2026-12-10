package config

import "strings"

// R2Configured melaporkan apakah byte audio bisa diambil dari Cloudflare R2.
// Semua nilai inti harus ada: kredensial setengah jadi hanya menghasilkan 403
// dari R2 pada setiap track, yang tampak seperti bug addon.
func (c *Config) R2Configured() bool {
	return strings.TrimSpace(c.R2AccessKeyID) != "" &&
		strings.TrimSpace(c.R2SecretAccessKey) != "" &&
		strings.TrimSpace(c.R2Bucket) != "" &&
		(strings.TrimSpace(c.R2AccountID) != "" || strings.TrimSpace(c.R2Endpoint) != "")
}

// R2AnySet melaporkan apakah operator menyentuh salah satu variabel R2 —
// dipakai untuk membedakan "sengaja kosong" dari "lupa mengisi".
func (c *Config) R2AnySet() bool {
	for _, v := range []string{c.R2AccountID, c.R2AccessKeyID, c.R2SecretAccessKey, c.R2Bucket, c.R2Endpoint} {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
