package console

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/billing"
	"github.com/efzynx/banksal/internal/store"
)

const maxWebhookBodyBytes int64 = 1 << 20 // 1 MiB

type apiBillingPlan struct {
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	BadgeColor        string `json:"badge_color"`
	Description       string `json:"description"`
	PriceMonthlyIDR   int64  `json:"price_monthly_idr"`
	PriceYearlyIDR    int64  `json:"price_yearly_idr"`
	CanStream         bool   `json:"can_stream"`
	CanDownload       bool   `json:"can_download"`
	ExemptStreamQuota bool   `json:"exempt_stream_quota"`
	BYOEnabled        bool   `json:"byo_enabled"`
	VaultQuotaGB      int    `json:"vault_quota_gb"`
	VaultUnlimited    bool   `json:"vault_unlimited"`
}

func (s *server) handleAPIBillingPlans(w http.ResponseWriter, r *http.Request) {
	tiers, err := store.ListPurchasableTiers(s.db)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load billing plans"})
		return
	}
	plans := make([]apiBillingPlan, 0, len(tiers))
	for _, t := range tiers {
		plans = append(plans, apiBillingPlan{
			Slug:              t.Slug,
			Name:              t.Name,
			BadgeColor:        t.BadgeColor,
			Description:       t.Description,
			PriceMonthlyIDR:   t.PriceMonthlyIDR,
			PriceYearlyIDR:    t.PriceYearlyIDR,
			CanStream:         t.CanStream,
			CanDownload:       t.CanDownload,
			ExemptStreamQuota: t.ExemptStreamQuota,
			BYOEnabled:        t.BYOEnabled,
			VaultQuotaGB:      t.VaultQuotaGB,
			VaultUnlimited:    t.VaultUnlimited,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled":  s.billing != nil && s.billing.Enabled(),
		"donation_min_idr": billing.MinDonationIDR,
		"donation_max_idr": billing.MaxDonationIDR,
		"plans":            plans,
	})
}

func (s *server) handleAPIBillingChannels(w http.ResponseWriter, r *http.Request) {
	if s.billing == nil || !s.billing.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{
			"billing_enabled": false,
			"channels":        []billing.PaymentChannel{},
		})
		return
	}
	if ok, wait := s.billingChan.Allow(s.clientIP(r), 30, time.Minute); !ok {
		secs := max(int64(1), int64(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
		writeJSON(w, http.StatusTooManyRequests, apiError{
			Error:  "rate limited",
			Detail: "Terlalu banyak permintaan daftar metode pembayaran. Coba lagi sebentar.",
		})
		return
	}
	channels, err := s.billing.ListChannels(r.Context())
	if err != nil {
		slogWarn(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{
			Error:  "channels unavailable",
			Detail: "Daftar metode pembayaran sedang tidak dapat dimuat. Coba lagi sebentar.",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled": true,
		"channels":        channels,
	})
}

func (s *server) handleAPIBillingCheckout(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if s.billing == nil || !s.billing.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "billing disabled",
			Detail: "Pembayaran belum diaktifkan pada server ini.",
		})
		return
	}
	var body struct {
		Kind          string `json:"kind"`
		TierSlug      string `json:"tier_slug"`
		BillingPeriod string `json:"billing_period"`
		AmountIDR     int64  `json:"amount_idr"`
		ChannelCode   string `json:"channel_code"`
		Mobile        string `json:"mobile"`
		Email         string `json:"email"`
		Cashtag       string `json:"cashtag"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	order, err := s.billing.CreateCheckout(r.Context(), u, billing.CheckoutRequest{
		Kind:          body.Kind,
		TierSlug:      body.TierSlug,
		BillingPeriod: body.BillingPeriod,
		AmountIDR:     body.AmountIDR,
		ChannelCode:   body.ChannelCode,
		Mobile:        body.Mobile,
		Email:         body.Email,
		Cashtag:       body.Cashtag,
	})
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrNotConfigured):
			writeJSON(w, http.StatusServiceUnavailable, apiError{
				Error:  "billing disabled",
				Detail: "Pembayaran belum diaktifkan pada server ini.",
			})
		case errors.Is(err, store.ErrCheckoutInProgress):
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "checkout in progress",
				Detail: "Transaksi yang sama sedang diproses. Mohon tunggu sebentar.",
			})
		case errors.Is(err, billing.ErrInvalidProvider):
			slogWarn(r, err)
			writeJSON(w, http.StatusBadGateway, apiError{
				Error:  "invalid provider response",
				Detail: "Respons dari Mayar tidak lengkap. Periksa riwayat transaksi sebelum mencoba ulang.",
			})
		case errors.Is(err, billing.ErrInvalidCheckout):
			msg := strings.TrimPrefix(err.Error(), billing.ErrInvalidCheckout.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid checkout", Detail: msg})
		case errors.Is(err, billing.ErrDuplicateRequest):
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, apiError{
				Error:  "duplicate checkout",
				Detail: "Permintaan yang sama baru saja dibuat. Mohon tunggu sekitar 1 menit sebelum mencoba ulang.",
			})
		case errors.Is(err, billing.ErrRateLimited):
			var apiErr *billing.APIError
			if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
				secs := int64(apiErr.RetryAfter.Seconds())
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
			}
			writeJSON(w, http.StatusTooManyRequests, apiError{
				Error:  "rate limited",
				Detail: "Sistem pembayaran sedang padat. Coba lagi beberapa saat.",
			})
		default:
			var apiErr *billing.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 {
				writeJSON(w, http.StatusBadRequest, apiError{
					Error:  "provider rejected",
					Detail: apiErr.Message,
				})
				return
			}
			slogError(r, err)
			writeJSON(w, http.StatusBadGateway, apiError{
				Error:  "checkout failed",
				Detail: "Gagal membuat transaksi pembayaran. Silakan coba lagi.",
			})
		}
		return
	}
	status := http.StatusCreated
	if order.Reused {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"order": order})
}

func (s *server) handleAPIBillingOrdersList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	items, err := store.ListBillingTransactionsByUser(s.db, u.ID, 30)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list orders"})
		return
	}
	out := make([]billing.OrderView, 0, len(items))
	for _, tx := range items {
		out = append(out, billing.ToOrderView(tx, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out})
}

func (s *server) handleAPIBillingOrderGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	orderID := strings.TrimSpace(r.PathValue("id"))
	if orderID == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
		return
	}
	var (
		order *billing.OrderView
		err   error
	)
	if s.billing != nil {
		order, err = s.billing.PollOrder(r.Context(), u.ID, orderID)
	} else {
		tx, terr := store.BillingTransactionByID(s.db, orderID)
		if terr != nil {
			err = terr
		} else if tx.UserID != u.ID {
			err = store.ErrBillingOrderNotFound
		} else {
			v := billing.ToOrderView(tx, false)
			order = &v
		}
	}
	if err != nil {
		if errors.Is(err, store.ErrBillingOrderNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load order"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
}

func (s *server) handleAPIBillingSubscriptionGet(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	sub, err := store.SubscriptionByUser(s.db, u.ID)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load subscription"})
		return
	}
	nowUnix := s.now().Unix()
	tierDef := store.ResolveTier(s.db, s.settings(), u.Tier)
	inGrace := sub != nil && (sub.Status == store.SubStatusGrace || (sub.Status == store.SubStatusActive && nowUnix >= sub.CurrentPeriodEnd && nowUnix < sub.GraceUntil))
	subActive := sub != nil && ((sub.Status == store.SubStatusActive && nowUnix < sub.CurrentPeriodEnd) || inGrace)
	accessActive := u.IsOwner() || u.TierSource == "manual" || subActive
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled": s.billing != nil && s.billing.Enabled(),
		"is_owner":        u.IsOwner(),
		"tier":            string(u.Tier),
		"tier_name":       tierDef.Name,
		"tier_color":      tierDef.BadgeColor,
		"tier_source":     u.TierSource,
		"access_active":   accessActive,
		"in_grace":        inGrace,
		"subscription":    sub,
	})
}

func (s *server) handleAPIMayarWebhook(w http.ResponseWriter, r *http.Request) {
	if s.billing == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "billing unavailable"})
		return
	}
	if ok, wait := s.webhookLim.Allow(s.clientIP(r), 30, time.Minute); !ok {
		secs := max(int64(1), int64(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
		writeJSON(w, http.StatusTooManyRequests, apiError{Error: "rate limited"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "failed to read body"})
		return
	}
	if int64(len(raw)) > maxWebhookBodyBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "payload too large"})
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-Webhook-Secret"))
	if provided == "" {
		provided = strings.TrimSpace(r.Header.Get("X-Callback-Token"))
	}
	if provided == "" {
		if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); len(authHdr) > 7 && strings.EqualFold(authHdr[:7], "Bearer ") {
			provided = strings.TrimSpace(authHdr[7:])
		}
	}
	outcome, herr := s.billing.HandleWebhook(r.Context(), raw, provided)
	if herr != nil {
		if errors.Is(herr, billing.ErrWebhookAuth) {
			writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
			return
		}
		if strings.Contains(herr.Error(), "bukan JSON valid") {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
			return
		}
		slogWarn(r, herr)
		// Kembalikan 202 agar audit tersimpan dan reconciler mencoba ulang tanpa loop banjir.
		writeJSON(w, http.StatusAccepted, map[string]any{"received": true, "outcome": outcome})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "outcome": outcome})
}

func (s *server) handleAPIAdminBillingList(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	txs, err := store.ListAllBillingTransactions(s.db, 50)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list transactions"})
		return
	}
	deliveries, err := store.ListWebhookDeliveries(s.db, 50)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list webhook deliveries"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled":    s.billing != nil && s.billing.Enabled(),
		"transactions":       txs,
		"webhook_deliveries": deliveries,
	})
}
