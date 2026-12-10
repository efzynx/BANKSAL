package addon

import (
	"net/http"

	"github.com/efzynx/banksal/internal/store"
)

// healthDoc adalah bentuk /<key>/healthz (§6.3).
type healthDoc struct {
	OK        bool     `json:"ok"`
	Auth      string   `json:"auth"`
	Hosts     []string `json:"hosts"`
	Catalogue string   `json:"catalogue"`
	Cached    int      `json:"cached"`
	Key       string   `json:"key"`
	Unlimited bool     `json:"unlimited"`
	// UpstreamSession melaporkan apakah token `s` untuk endpoint audio sudah
	// dititipkan operator. false = semua audio akan 502 session expired.
	UpstreamSession bool           `json:"upstream_session"`
	Daily           healthDaily    `json:"daily"`
	KeyDaily        healthKeyDaily `json:"keyDaily"`
}

// healthDaily adalah bagian harian global.
type healthDaily struct {
	Day         string `json:"day"`
	UsedBytes   int64  `json:"used_bytes"`
	BudgetBytes int64  `json:"budget_bytes"`
	TracksPerIP int    `json:"tracks_per_ip"`
	Addresses   int    `json:"addresses"`
}

// healthKeyDaily adalah bagian harian per key; cap_bytes null berarti ikut
// global (§7.3).
type healthKeyDaily struct {
	UsedBytes int64  `json:"used_bytes"`
	CapBytes  *int64 `json:"cap_bytes"`
	Tracks    int64  `json:"tracks"`
	TracksCap int    `json:"tracks_cap"`
	Slots     int    `json:"slots"`
}

// handleHealthz melayani diagnostik JSON addon.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	key, _, _, ok := s.authorize(r)
	if !ok {
		s.notFound(w)
		return
	}

	snap := s.limits.Snapshot()
	settings := s.settings()

	hosts := []string{}
	if s.cfg != nil && len(s.cfg.BitchordHosts) > 0 {
		hosts = append(hosts, s.cfg.BitchordHosts...)
	}
	catalogue := ""
	if s.cfg != nil {
		catalogue = s.cfg.CatalogBase
	}
	if s.lib != nil {
		// Mode local: katalognya SQLite di instance ini. Nilai "local" supaya
		// operator tidak mengira upstream masih yang menjawab.
		catalogue = "local"
	}

	var (
		usedBytes int64
		tracks    int64
	)
	if s.db != nil {
		usedBytes, tracks, _ = store.UsageToday(s.db, key.ID, snap.Day)
	}

	var capBytes *int64
	if key.DailyMB != nil && *key.DailyMB > 0 {
		v := int64(*key.DailyMB) << 20
		capBytes = &v
	}
	tracksCap := settings.KuotaMaksPerKey
	if key.DailyTracks != nil && *key.DailyTracks > 0 {
		tracksCap = *key.DailyTracks
	}
	slots := settings.StreamBersamaan
	if key.Slots != nil && *key.Slots > 0 && *key.Slots < slots {
		slots = *key.Slots
	}

	writeJSON(w, http.StatusOK, healthDoc{
		OK:        true,
		Auth:      s.cfg.BitchordAuthMode,
		Hosts:     hosts,
		Catalogue: catalogue,
		Cached:    s.cachedTracks(),
		Key:       key.Hint,
		Unlimited: key.Unlimited,

		UpstreamSession: s.up != nil && s.up.SessionConfigured(),
		Daily: healthDaily{
			Day:         snap.Day,
			UsedBytes:   snap.GlobalBytes,
			BudgetBytes: snap.BudgetBytes,
			TracksPerIP: settings.KuotaPerIP,
			Addresses:   snap.PerIPCount,
		},
		KeyDaily: healthKeyDaily{
			UsedBytes: usedBytes,
			CapBytes:  capBytes,
			Tracks:    tracks,
			TracksCap: tracksCap,
			Slots:     slots,
		},
	})
}
