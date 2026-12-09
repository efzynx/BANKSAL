package console

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/efzynx/bd-addon/internal/store"
)

// statusInvalid adalah bentuk JSON untuk key yang tidak dikenal. Status HTTP-nya
// tetap 200: addon memanggil endpoint ini untuk menggambar status, bukan untuk
// menangani error transport (§6.3).
type statusInvalid struct {
	Valid  bool   `json:"valid"`
	Status string `json:"status"`
}

// statusOK adalah bentuk JSON §6.3. Password/hash tidak pernah ikut.
type statusOK struct {
	Valid       bool   `json:"valid"`
	Status      string `json:"status"`
	Note        string `json:"note"`
	ExpiresAt   int64  `json:"expires_at"`
	DaysLeft    int    `json:"days_left"`
	TracksToday int64  `json:"tracks_today"`
	TracksCap   int64  `json:"tracks_cap"`
	BudgetUsed  int64  `json:"budget_used"`
	BudgetCap   int64  `json:"budget_cap"`
	Day         string `json:"day"`
	ResetAt     string `json:"reset_at"`
}

// handleAPIStatus menjawab status satu key tanpa kata sandi (§6.3, §15.8).
// Angka per IP dibaca dari usage_ip hari ini, budget dari usage global DB
// (catatan resmi yang sudah di-flush, §7).
func (s *server) handleAPIStatus(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	day := wibDay(now)
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		key = strings.TrimSpace(r.URL.Query().Get("k"))
	}
	if key == "" {
		writeJSON(w, http.StatusOK, statusInvalid{Valid: false, Status: "tidak-valid"})
		return
	}

	k, err := store.FindByKey(s.db, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slogWarn(r, err)
		}
		writeJSON(w, http.StatusOK, statusInvalid{Valid: false, Status: "tidak-valid"})
		return
	}

	settings := s.settings()
	status := store.StatusOf(k, now.Unix())

	var tracks int64
	if hash := s.clientIPHash(r); hash != "" {
		if _, n, err := store.UsageIPToday(s.db, day, hash); err == nil {
			tracks = n
		}
	}

	writeJSON(w, http.StatusOK, statusOK{
		Valid:       status == store.Aktif,
		Status:      string(status),
		Note:        k.Note,
		ExpiresAt:   k.ExpiresAt,
		DaysLeft:    daysBetween(now, k.ExpiresAt),
		TracksToday: tracks,
		TracksCap:   int64(settings.KuotaPerIP),
		BudgetUsed:  store.GlobalBytes(s.db, day),
		BudgetCap:   int64(settings.BudgetHarian) * (1 << 30),
		Day:         day,
		ResetAt:     "00:00 WIB",
	})
}

// daysBetween mengembalikan sisa hari (dibulatkan ke atas) dari now ke unix.
func daysBetween(now time.Time, unix int64) int {
	if unix <= 0 {
		return 0
	}
	d := time.Unix(unix, 0).Sub(now)
	if d <= 0 {
		return 0
	}
	return int(math.Ceil(d.Hours() / 24))
}
