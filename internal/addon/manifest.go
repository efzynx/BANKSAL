package addon

import (
	"encoding/json"
	"net/http"
)

// Nilai manifest dipatok §8.1; identitas addon harus stabil antar rilis (§15.4).
// Versi datang dari Deps.Version (main mengisinya dari console.Version), jadi
// hanya ada satu sumber versi aplikasi (audit §4.3).
const (
	manifestID   = "st.«redacted:secret-source».banksal"
	manifestName = "BANKSAL — Bank Musik"
	manifestDesc = "Bank musik pribadi: FLAC/ALAC byte asli dari storage sendiri."
	// manifestMaxAge mengikuti §6.4: manifest boleh di-cache 10 menit, tapi
	// path-nya memuat API key — cache bersama (proxy sekolah/CDN/warnet) tidak
	// boleh menyimpannya (audit §3.8).
	manifestMaxAge = "private, max-age=600"
)

// manifestDoc adalah bentuk JSON §8.1.
type manifestDoc struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Version            string            `json:"version"`
	Description        string            `json:"description"`
	Resources          []string          `json:"resources"`
	AllowDownloads     int               `json:"allowDownloads"`
	CheckValidLossless int               `json:"checkValidLossless"`
	Settings           []manifestSetting `json:"settings"`
	BitchordAuth       bool              `json:"bitchordAuth,omitempty"`
}

// manifestSetting adalah satu baris daftar setelan client.
type manifestSetting struct {
	Key     string           `json:"key"`
	Type    string           `json:"type"`
	Label   string           `json:"label"`
	Default string           `json:"default"`
	Options []manifestChoice `json:"options"`
}

// manifestChoice adalah satu pilihan setelan.
type manifestChoice struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// buildManifest menyusun manifest untuk mode auth tertentu. bitchordAuth hanya
// true pada enforce (§8.1); resources selalu ["search","stream"].
func buildManifest(authMode, version string) manifestDoc {
	if version == "" {
		version = "dev"
	}
	return manifestDoc{
		ID:                 manifestID,
		Name:               manifestName,
		Version:            version,
		Description:        manifestDesc,
		Resources:          []string{"search", "stream"},
		AllowDownloads:     0,
		CheckValidLossless: 0,
		BitchordAuth:       authMode == "enforce",
		// Hanya satu pilihan: byte asli dari storage. Menawarkan beberapa
		// tingkat kualitas berarti menampilkan label yang tidak sesuai isi file,
		// kesalahan yang justru ingin dihindari produk ini.
		Settings: []manifestSetting{{
			Key:     "quality",
			Type:    "select",
			Label:   "Audio quality",
			Default: "original",
			Options: []manifestChoice{{
				Label: "Original (no transcode)",
				Value: "original",
			}},
		}},
	}
}

// handleManifest melayani GET /<key>/manifest.json.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	if _, _, _, ok := s.authorize(r); !ok {
		s.notFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", manifestMaxAge)
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(buildManifest(s.cfg.BitchordAuthMode, s.version))
}
