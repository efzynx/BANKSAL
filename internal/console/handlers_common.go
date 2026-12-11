package console

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/httpx"
	"github.com/efzynx/banksal/internal/store"
)

// flashFieldText adalah pesan validasi per field untuk pengaturan runtime.
var flashFieldText = map[string]*Flash{
	store.SettingDurasiMaksimalKey: {Kind: "error", Text: "Durasi maksimal tidak boleh lebih dari 30 hari. Nilai lama dipakai."},
	store.SettingKuotaPerIP:        {Kind: "error", Text: "Kuota per IP harus lebih dari 0. Nilai lama dipakai."},
	store.SettingKuotaMaksPerKey:   {Kind: "error", Text: "Kuota maksimal per key harus lebih dari 0. Nilai lama dipakai."},
	store.SettingBudgetHarian:      {Kind: "error", Text: "Budget harian harus lebih dari 0. Nilai lama dipakai."},
	store.SettingStreamBersamaan:   {Kind: "error", Text: "Stream bersamaan harus lebih dari 0. Nilai lama dipakai."},
	store.SettingBuatKeyPerJam:     {Kind: "error", Text: "Pembuatan key per jam harus lebih dari 0. Nilai lama dipakai."},
}

// clientIP mengembalikan alamat peminta memakai satu kebijakan bersama dengan
// listener addon (internal/httpx): header proxy hanya dipercaya bila
// RemoteAddr ada di TRUSTED_PROXIES.
func (s *server) clientIP(r *http.Request) string {
	return httpx.ClientIP(r, s.trusted)
}

// handleNotFound menjawab seluruh path tak dikenal dengan 404 JSON (bukan 405
// dari ServeMux maupun HTML).
func (s *server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, apiError{Error: "not found"})
}

func pathOf(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.Path
}

func (s *server) clientIPHash(r *http.Request) string {
	ip := s.clientIP(r)
	if ip == "" || s.ipSalt == "" {
		return ""
	}
	return store.HashIP(s.ipSalt, ip)
}

func (s *server) budgetUsed(day string) int64 {
	used := store.GlobalBytes(s.db, day)
	if s.lim != nil {
		if snap := s.lim.Snapshot(); snap.Day == day && snap.GlobalBytes > used {
			used = snap.GlobalBytes
		}
	}
	return used
}

func retryMinutesFromDur(d time.Duration) int {
	return auth.MinutesUntil(d)
}

func wibDay(now time.Time) string { return config.WIBDay(now) }

func slogWarn(r *http.Request, err error) {
	slog.Warn("console: permintaan ditolak", "path", pathOf(r), "err", err)
}

func slogError(r *http.Request, err error) {
	slog.Error("console: gagal memproses", "path", pathOf(r), "err", err)
}
