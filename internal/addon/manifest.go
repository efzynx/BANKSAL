package addon

import (
	"encoding/json"
	"net/http"
)

// Nilai manifest dipatok §8.1; identitas addon harus stabil antar rilis (§15.4).
const (
	manifestID      = "st.efzyn.monochrome"
	manifestName    = "BD Addon (Monochrome)"
	manifestVersion = "2.0.0"
	manifestDesc    = "BitChord bridge to the Monochrome catalogue. Codec and bit depth are read from the real stream."
	// manifestMaxAge mengikuti §6.4: manifest boleh di-cache 10 menit.
	manifestMaxAge = "public, max-age=600"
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
func buildManifest(authMode string) manifestDoc {
	return manifestDoc{
		ID:                 manifestID,
		Name:               manifestName,
		Version:            manifestVersion,
		Description:        manifestDesc,
		Resources:          []string{"search", "stream"},
		AllowDownloads:     0,
		CheckValidLossless: 0,
		BitchordAuth:       authMode == "enforce",
		Settings: []manifestSetting{{
			Key:     "quality",
			Type:    "select",
			Label:   "Audio quality",
			Default: "max",
			Options: []manifestChoice{{
				Label: "Best available (as stored upstream)",
				Value: "max",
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
	_ = json.NewEncoder(w).Encode(buildManifest(s.cfg.BitchordAuthMode))
}
