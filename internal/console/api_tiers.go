package console

import (
	"errors"
	"net/http"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

type apiTierBody struct {
	Slug                 string `json:"slug"`
	Name                 string `json:"name"`
	BadgeColor           string `json:"badge_color"`
	SortOrder            int    `json:"sort_order"`
	IsDefault            bool   `json:"is_default"`
	CanStream            bool   `json:"can_stream"`
	CanDownload          bool   `json:"can_download"`
	ExemptStreamQuota    bool   `json:"exempt_stream_quota"`
	BYOEnabled           bool   `json:"byo_enabled"`
	VaultQuotaGB         int    `json:"vault_quota_gb"`
	VaultUnlimited       bool   `json:"vault_unlimited"`
	KeyDays              int    `json:"key_days"`
	DailyTracks          int    `json:"daily_tracks"`
	DailyTracksUnlimited bool   `json:"daily_tracks_unlimited"`
	DailyMB              int    `json:"daily_mb"`
	DailyMBUnlimited     bool   `json:"daily_mb_unlimited"`
	Slots                int    `json:"slots"`
	SlotsUnlimited       bool   `json:"slots_unlimited"`
	KeyUnlimited         bool   `json:"key_unlimited"`
	PriceMonthlyIDR      int64  `json:"price_monthly_idr"`
	PriceYearlyIDR       int64  `json:"price_yearly_idr"`
	IsPurchasable        bool   `json:"is_purchasable"`
	Description          string `json:"description"`
}

func (b apiTierBody) toInput(slug string) store.TierInput {
	return store.TierInput{
		Slug:                 slug,
		Name:                 b.Name,
		BadgeColor:           b.BadgeColor,
		SortOrder:            b.SortOrder,
		IsDefault:            b.IsDefault,
		CanStream:            b.CanStream,
		CanDownload:          b.CanDownload,
		ExemptStreamQuota:    b.ExemptStreamQuota,
		BYOEnabled:           b.BYOEnabled,
		VaultQuotaGB:         b.VaultQuotaGB,
		VaultUnlimited:       b.VaultUnlimited,
		KeyDays:              b.KeyDays,
		DailyTracks:          b.DailyTracks,
		DailyTracksUnlimited: b.DailyTracksUnlimited,
		DailyMB:              b.DailyMB,
		DailyMBUnlimited:     b.DailyMBUnlimited,
		Slots:                b.Slots,
		SlotsUnlimited:       b.SlotsUnlimited,
		KeyUnlimited:         b.KeyUnlimited,
		PriceMonthlyIDR:      b.PriceMonthlyIDR,
		PriceYearlyIDR:       b.PriceYearlyIDR,
		IsPurchasable:        b.IsPurchasable,
		Description:          b.Description,
	}
}

func writeTierErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrTierNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Error: "tier not found", Detail: trReq(r, "Tier not found.", "Tier tidak ditemukan.")})
	case errors.Is(err, store.ErrTierExists):
		writeJSON(w, http.StatusConflict, apiError{Error: "tier exists", Field: "slug", Detail: trReq(r, "This tier slug is already in use.", "Slug tier sudah dipakai.")})
	case errors.Is(err, store.ErrTierInUse):
		writeJSON(w, http.StatusConflict, apiError{Error: "tier in use", Detail: err.Error()})
	case errors.Is(err, store.ErrDefaultTier):
		writeJSON(w, http.StatusBadRequest, apiError{Error: "default tier", Detail: trReq(r, "The default tier cannot be deleted or disabled until another default tier is selected.", "Tier default tidak bisa dihapus atau dimatikan sebelum memilih tier default lain.")})
	case errors.Is(err, store.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid tier", Detail: err.Error()})
	default:
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to manage tier"})
	}
}

func (s *server) handleAPITiersList(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	tiers, err := store.ListTiers(s.db)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list tiers"})
		return
	}
	defaultSlug := ""
	for _, t := range tiers {
		if t.IsDefault {
			defaultSlug = t.Slug
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tiers":        tiers,
		"default_slug": defaultSlug,
		"colors":       store.ValidTierColors,
	})
}

func (s *server) handleAPITiersCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	var body apiTierBody
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	created, err := store.CreateTier(s.db, body.toInput(body.Slug))
	if err != nil {
		writeTierErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tier": created})
}

func (s *server) handleAPITiersUpdate(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	slug := store.NormalizeTierSlug(r.PathValue("slug"))
	var body apiTierBody
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	updated, err := store.UpdateTier(s.db, slug, body.toInput(slug))
	if err != nil {
		writeTierErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tier": updated})
}

func (s *server) handleAPITiersDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	slug := store.NormalizeTierSlug(r.PathValue("slug"))
	if err := store.DeleteTier(s.db, slug); err != nil {
		writeTierErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"slug":    slug,
	})
}
