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
	SortOrder         int    `json:"sort_order"`
	Description       string `json:"description"`
	PriceMonthlyIDR   int64  `json:"price_monthly_idr"`
	PriceYearlyIDR    int64  `json:"price_yearly_idr"`
	CanStream         bool   `json:"can_stream"`
	CanDownload       bool   `json:"can_download"`
	ExemptStreamQuota bool   `json:"exempt_stream_quota"`
	DailyTrackQuota   int    `json:"daily_track_quota,omitempty"`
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
	dailyCap := s.settings().KuotaPerIP
	buildPlan := func(t store.TierDef, isFree bool) apiBillingPlan {
		planCap := 0
		if t.CanStream && !t.ExemptStreamQuota && dailyCap > 0 {
			planCap = dailyCap
		}
		monthly := t.PriceMonthlyIDR
		yearly := t.PriceYearlyIDR
		if isFree {
			monthly = 0
			yearly = 0
		}
		return apiBillingPlan{
			Slug:              t.Slug,
			Name:              t.Name,
			BadgeColor:        t.BadgeColor,
			SortOrder:         t.SortOrder,
			Description:       t.Description,
			PriceMonthlyIDR:   monthly,
			PriceYearlyIDR:    yearly,
			CanStream:         t.CanStream,
			CanDownload:       t.CanDownload,
			ExemptStreamQuota: t.ExemptStreamQuota,
			DailyTrackQuota:   planCap,
			BYOEnabled:        t.BYOEnabled,
			VaultQuotaGB:      t.VaultQuotaGB,
			VaultUnlimited:    t.VaultUnlimited,
		}
	}
	plans := make([]apiBillingPlan, 0, len(tiers))
	for _, t := range tiers {
		plans = append(plans, buildPlan(t, false))
	}
	var freePlan *apiBillingPlan
	if def, derr := store.DefaultTier(s.db); derr == nil && def != nil && !def.IsPurchasable {
		alreadyListed := false
		for _, p := range plans {
			if strings.EqualFold(p.Slug, def.Slug) {
				alreadyListed = true
				break
			}
		}
		if !alreadyListed {
			fp := buildPlan(*def, true)
			freePlan = &fp
		}
	}
	activeProviders := []string{}
	if s.billing != nil {
		activeProviders = s.billing.ActiveProviders()
	}
	rtCfg, _ := store.LoadBillingConfig(s.db)
	byoAddonEnabled := rtCfg.BYOEnabled && rtCfg.BYOPriceIDR >= billing.MinBYOUnlockIDR && rtCfg.BYOPriceIDR <= billing.MaxBYOUnlockIDR
	byoAddonPrice := rtCfg.BYOPriceIDR
	if !byoAddonEnabled {
		byoAddonPrice = 0
	}
	payload := map[string]any{
		"billing_enabled":  s.billing != nil && s.billing.Enabled(),
		"active_providers": activeProviders,
		"donation_min_idr": billing.MinDonationIDR,
		"donation_max_idr": billing.MaxDonationIDR,
		"byo_addon": map[string]any{
			"enabled":        byoAddonEnabled,
			"price_idr":      byoAddonPrice,
			"billing_period": store.BillingPeriodOnce,
		},
		"plans": plans,
	}
	if freePlan != nil {
		payload["free_plan"] = freePlan
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *server) handleAPIBillingChannels(w http.ResponseWriter, r *http.Request) {
	if s.billing == nil || !s.billing.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{
			"billing_enabled":  false,
			"active_providers": []string{},
			"channels":         []billing.PaymentChannel{},
		})
		return
	}
	if ok, wait := s.billingChan.Allow(s.clientIP(r), 30, time.Minute); !ok {
		secs := max(int64(1), int64(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
		writeJSON(w, http.StatusTooManyRequests, apiError{
			Error:  "rate limited",
			Detail: trReq(r, "Too many requests for payment methods. Please try again shortly.", "Terlalu banyak permintaan daftar metode pembayaran. Coba lagi sebentar."),
		})
		return
	}
	channels, err := s.billing.ListChannels(r.Context())
	if err != nil {
		slogWarn(r, err)
		writeJSON(w, http.StatusBadGateway, apiError{
			Error:  "channels unavailable",
			Detail: trReq(r, "Unable to load payment methods right now. Please try again shortly.", "Daftar metode pembayaran sedang tidak dapat dimuat. Coba lagi sebentar."),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled":  true,
		"active_providers": s.billing.ActiveProviders(),
		"channels":         channels,
	})
}

func (s *server) handleAPIBillingCheckout(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if s.billing == nil || !s.billing.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error:  "billing disabled",
			Detail: trReq(r, "Payments are not enabled on this server yet.", "Pembayaran belum diaktifkan pada server ini."),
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
				Detail: trReq(r, "Payments are not enabled on this server yet.", "Pembayaran belum diaktifkan pada server ini."),
			})
		case errors.Is(err, store.ErrUserHasActiveOrder):
			payload := map[string]any{
				"error":  "active order exists",
				"detail": trReq(r, "You already have an active transaction. Complete or cancel it before creating a new order.", "Anda masih memiliki transaksi aktif. Selesaikan atau batalkan transaksi sebelumnya terlebih dahulu sebelum membuat pesanan baru."),
			}
			if order != nil {
				payload["active_order"] = order
			}
			writeJSON(w, http.StatusConflict, payload)
		case errors.Is(err, store.ErrCheckoutInProgress):
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "checkout in progress",
				Detail: trReq(r, "An identical transaction is already being processed. Please wait a moment.", "Transaksi yang sama sedang diproses. Mohon tunggu sebentar."),
			})
		case errors.Is(err, store.ErrNoUniqueCodeAvailable):
			writeJSON(w, http.StatusServiceUnavailable, apiError{
				Error:  "unique code exhausted",
				Detail: trReq(r, "All QRIS unique code slots are currently busy. Please try again in a few minutes.", "Slot kode unik QRIS sedang penuh. Mohon coba lagi beberapa menit lagi."),
			})
		case errors.Is(err, store.ErrTooManyActiveOrders):
			writeJSON(w, http.StatusTooManyRequests, apiError{
				Error:  "too many active orders",
				Detail: trReq(r, "You have too many active QRIS transactions. Complete them or wait for them to expire.", "Anda masih memiliki terlalu banyak transaksi QRIS aktif. Selesaikan atau tunggu transaksi sebelumnya berakhir."),
			})
		case errors.Is(err, store.ErrAmountInUse):
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "amount in use",
				Detail: trReq(r, "This exact amount is currently reserved by another active QRIS order. Try again shortly or ask an admin to enable unique codes.", "Nominal ini sedang digunakan transaksi QRIS aktif pengguna lain. Coba lagi sebentar atau hubungi admin untuk mengaktifkan kode unik."),
			})
		case errors.Is(err, billing.ErrInvalidQRIS):
			msg := strings.TrimPrefix(err.Error(), billing.ErrInvalidQRIS.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid qris",
				Detail: trReq(r, "Invalid QRIS configuration: "+msg, "Konfigurasi QRIS belum valid: "+msg),
			})
		case errors.Is(err, billing.ErrInvalidProvider):
			slogWarn(r, err)
			writeJSON(w, http.StatusBadGateway, apiError{
				Error:  "invalid provider response",
				Detail: trReq(r, "Incomplete response from the payment provider. Check your transaction history before retrying.", "Respons dari provider pembayaran tidak lengkap. Periksa riwayat transaksi sebelum mencoba ulang."),
			})
		case errors.Is(err, billing.ErrInvalidCheckout):
			msg := strings.TrimPrefix(err.Error(), billing.ErrInvalidCheckout.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid checkout", Detail: msg})
		case errors.Is(err, billing.ErrDuplicateRequest):
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, apiError{
				Error:  "duplicate checkout",
				Detail: trReq(r, "An identical request was just created. Please wait about 1 minute before retrying.", "Permintaan yang sama baru saja dibuat. Mohon tunggu sekitar 1 menit sebelum mencoba ulang."),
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
				Detail: trReq(r, "The payment system is busy. Please try again shortly.", "Sistem pembayaran sedang padat. Coba lagi beberapa saat."),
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
				Detail: trReq(r, "Failed to create payment transaction. Please try again.", "Gagal membuat transaksi pembayaran. Silakan coba lagi."),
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
	byoActive := u.BYOActive(nowUnix)
	byoPermanent := u.IsOwner() || u.BYOPurchasedAt > 0 || (!tierDef.BYOEnabled && u.BYOStorageEnabled && u.BYOExpiresAt == nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled":        s.billing != nil && s.billing.Enabled(),
		"is_owner":               u.IsOwner(),
		"tier":                   string(u.Tier),
		"tier_name":              tierDef.Name,
		"tier_color":             tierDef.BadgeColor,
		"tier_sort_order":        tierDef.SortOrder,
		"tier_price_monthly_idr": tierDef.PriceMonthlyIDR,
		"tier_source":            u.TierSource,
		"access_active":          accessActive,
		"in_grace":               inGrace,
		"byo_active":             byoActive,
		"byo_purchased":          u.BYOPurchasedAt > 0,
		"byo_purchased_at":       u.BYOPurchasedAt,
		"byo_permanent":          byoPermanent,
		"byo_source":             u.BYOSource(tierDef.BYOEnabled, nowUnix),
		"subscription":           sub,
	})
}

func (s *server) handleAPIBillingOrderCancel(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if s.billing == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "billing unavailable"})
		return
	}
	orderID := strings.TrimSpace(r.PathValue("id"))
	if orderID == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
		return
	}
	order, err := s.billing.CancelOrder(u.ID, orderID)
	if err != nil {
		if errors.Is(err, store.ErrBillingOrderNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
			return
		}
		if errors.Is(err, store.ErrCannotCancelOrder) {
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "cannot cancel",
				Detail: trReq(r, "Only unpaid, unconfirmed Direct QRIS transactions can be cancelled.", "Hanya transaksi QRIS Mandiri yang belum dibayar atau dikonfirmasi yang dapat dibatalkan."),
			})
			return
		}
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to cancel order"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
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

func (s *server) handleAPIBillingOrderConfirm(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	if s.billing == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "billing unavailable"})
		return
	}
	orderID := strings.TrimSpace(r.PathValue("id"))
	if orderID == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
		return
	}
	var body struct {
		PayerNote string `json:"payer_note"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeAPIJSON(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
			return
		}
	}
	order, err := s.billing.ConfirmManualPayment(u.ID, orderID, body.PayerNote)
	if err != nil {
		if errors.Is(err, store.ErrBillingOrderNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
			return
		}
		if errors.Is(err, store.ErrOrderExpired) {
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "order expired",
				Detail: trReq(r, "The QRIS confirmation window has expired. If you already transferred funds, contact an admin for manual approval.", "Waktu konfirmasi QRIS sudah berakhir. Jika Anda sudah terlanjur membayar, hubungi admin untuk persetujuan manual."),
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "cannot confirm",
			Detail: trReq(r, "This order cannot be confirmed (it may already be processed or is not a Direct QRIS order).", "Order tidak dapat dikonfirmasi (mungkin sudah diproses atau bukan QRIS Mandiri)."),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": order})
}

func (s *server) adminBillingConfigPayload() map[string]any {
	rt := store.DefaultBillingRuntimeConfig()
	var (
		effectiveQRIS string
		qrisSource    = "none"
		mayarConf     bool
		activeProvs   = []string{}
	)
	if s.billing != nil {
		rt = s.billing.RuntimeConfig()
		effectiveQRIS, qrisSource = s.billing.EffectiveQRISPayload(rt)
		mayarConf = s.billing.MayarConfigured()
		activeProvs = s.billing.ActiveProviders()
	} else if loaded, err := store.LoadBillingConfig(s.db); err == nil {
		rt = loaded
	}
	var qrisInfo *billing.QRISInfo
	qrisErr := ""
	if effectiveQRIS != "" {
		info, _, err := billing.ParseQRIS(effectiveQRIS)
		if err != nil {
			qrisErr = strings.TrimPrefix(err.Error(), billing.ErrInvalidQRIS.Error()+": ")
		} else {
			qrisInfo = info
		}
	}
	webhookURL := "/api/v1/webhooks/mayar"
	if s.cfg != nil && strings.TrimSpace(s.cfg.AppURL) != "" {
		webhookURL = strings.TrimRight(strings.TrimSpace(s.cfg.AppURL), "/") + "/api/v1/webhooks/mayar"
	}
	mayarEnv := "sandbox"
	if s.cfg != nil && s.cfg.MayarEnv != "" {
		mayarEnv = s.cfg.MayarEnv
	}
	return map[string]any{
		"billing_enabled":      s.billing != nil && s.billing.Enabled(),
		"active_providers":     activeProvs,
		"mayar_configured":     mayarConf,
		"mayar_env":            mayarEnv,
		"mayar_enabled":        rt.MayarEnabled,
		"webhook_url_mayar":    webhookURL,
		"qris_manual_enabled":  rt.QRISManualEnabled,
		"qris_static_payload":  rt.QRISStaticPayload,
		"qris_source":          qrisSource,
		"qris_info":            qrisInfo,
		"qris_error":           qrisErr,
		"qris_unique_code":     rt.QRISUniqueCode,
		"qris_ttl_minutes":     rt.QRISTTLMinutes,
		"qris_inject_meta":     rt.QRISInjectMeta,
		"byo_enabled":          rt.BYOEnabled,
		"byo_price_idr":        rt.BYOPriceIDR,
		"byo_min_price_idr":    billing.MinBYOUnlockIDR,
		"byo_max_price_idr":    billing.MaxBYOUnlockIDR,
		"pending_review_count": store.CountPendingManualBillingOrders(s.db),
	}
}

func (s *server) handleAPIAdminBillingConfigGet(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	writeJSON(w, http.StatusOK, s.adminBillingConfigPayload())
}

func (s *server) handleAPIAdminBillingConfigPut(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	var body struct {
		MayarEnabled      *bool   `json:"mayar_enabled"`
		QRISManualEnabled *bool   `json:"qris_manual_enabled"`
		QRISStaticPayload *string `json:"qris_static_payload"`
		QRISUniqueCode    *bool   `json:"qris_unique_code"`
		QRISTTLMinutes    *int    `json:"qris_ttl_minutes"`
		QRISInjectMeta    *bool   `json:"qris_inject_meta"`
		BYOEnabled        *bool   `json:"byo_enabled"`
		BYOPriceIDR       *int64  `json:"byo_price_idr"`
	}
	if err := decodeAPIJSON(w, r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	cur, err := store.LoadBillingConfig(s.db)
	if err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load billing config"})
		return
	}
	if body.MayarEnabled != nil {
		cur.MayarEnabled = *body.MayarEnabled
	}
	if body.QRISManualEnabled != nil {
		cur.QRISManualEnabled = *body.QRISManualEnabled
	}
	if body.QRISStaticPayload != nil {
		cur.QRISStaticPayload = strings.TrimSpace(*body.QRISStaticPayload)
	}
	if body.QRISUniqueCode != nil {
		cur.QRISUniqueCode = *body.QRISUniqueCode
	}
	if body.QRISInjectMeta != nil {
		cur.QRISInjectMeta = *body.QRISInjectMeta
	}
	if body.BYOEnabled != nil {
		cur.BYOEnabled = *body.BYOEnabled
	}
	if body.BYOPriceIDR != nil {
		if *body.BYOPriceIDR < 0 || *body.BYOPriceIDR > billing.MaxBYOUnlockIDR {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid byo price",
				Field:  "byo_price_idr",
				Detail: trReq(r, "BYO R2 one-time price must be between Rp0 and Rp10.000.000.", "Harga BYO R2 sekali bayar harus antara Rp0 sampai Rp10.000.000."),
			})
			return
		}
		cur.BYOPriceIDR = *body.BYOPriceIDR
	}
	if cur.BYOEnabled && (cur.BYOPriceIDR < billing.MinBYOUnlockIDR || cur.BYOPriceIDR > billing.MaxBYOUnlockIDR) {
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "invalid byo price",
			Field:  "byo_price_idr",
			Detail: trReq(r, "Set a BYO R2 one-time price between Rp10.000 and Rp10.000.000 before enabling it.", "Atur harga BYO R2 sekali bayar antara Rp10.000 sampai Rp10.000.000 sebelum mengaktifkannya."),
		})
		return
	}
	if body.QRISTTLMinutes != nil {
		if *body.QRISTTLMinutes < store.MinQRISTTLMinutes || *body.QRISTTLMinutes > store.MaxQRISTTLMinutes {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid ttl",
				Field:  "qris_ttl_minutes",
				Detail: trReq(r, "QRIS timer duration must be between 5 and 120 minutes.", "Durasi timer QRIS harus antara 5 sampai 120 menit."),
			})
			return
		}
		cur.QRISTTLMinutes = *body.QRISTTLMinutes
	}

	effectiveQRIS := cur.QRISStaticPayload
	if effectiveQRIS == "" && s.billing != nil {
		effectiveQRIS, _ = s.billing.EffectiveQRISPayload(cur)
	}
	if cur.QRISStaticPayload != "" {
		if _, _, qerr := billing.ParseQRIS(cur.QRISStaticPayload); qerr != nil {
			msg := strings.TrimPrefix(qerr.Error(), billing.ErrInvalidQRIS.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid qris",
				Field:  "qris_static_payload",
				Detail: trReq(r, "Invalid QRIS payload: "+msg, "Payload QRIS tidak valid: "+msg),
			})
			return
		}
		if _, berr := billing.BuildDynamicQRIS(cur.QRISStaticPayload, billing.MaxDonationIDR); berr != nil {
			msg := strings.TrimPrefix(berr.Error(), billing.ErrInvalidQRIS.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid qris",
				Field:  "qris_static_payload",
				Detail: trReq(r, "Unable to convert QRIS payload to dynamic QRIS: "+msg, "Payload QRIS tidak dapat diubah menjadi dinamis: "+msg),
			})
			return
		}
	}
	if cur.QRISManualEnabled {
		if effectiveQRIS == "" {
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "missing qris",
				Field:  "qris_static_payload",
				Detail: trReq(r, "Upload a QRIS image or paste a static QRIS string before enabling Direct QRIS.", "Upload foto QRIS atau tempel string QRIS statis sebelum mengaktifkan QRIS Mandiri."),
			})
			return
		}
		if _, _, qerr := billing.ParseQRIS(effectiveQRIS); qerr != nil {
			msg := strings.TrimPrefix(qerr.Error(), billing.ErrInvalidQRIS.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid qris",
				Field:  "qris_static_payload",
				Detail: trReq(r, "Invalid QRIS payload: "+msg, "Payload QRIS tidak valid: "+msg),
			})
			return
		}
		if _, berr := billing.BuildDynamicQRIS(effectiveQRIS, billing.MaxDonationIDR); berr != nil {
			msg := strings.TrimPrefix(berr.Error(), billing.ErrInvalidQRIS.Error()+": ")
			writeJSON(w, http.StatusBadRequest, apiError{
				Error:  "invalid qris",
				Field:  "qris_static_payload",
				Detail: trReq(r, "Unable to convert QRIS payload to dynamic QRIS: "+msg, "Payload QRIS tidak dapat diubah menjadi dinamis: "+msg),
			})
			return
		}
	}

	if err := store.SaveBillingConfig(s.db, cur); err != nil {
		slogError(r, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to save billing config"})
		return
	}
	writeJSON(w, http.StatusOK, s.adminBillingConfigPayload())
}

func (s *server) handleAPIAdminBillingApprove(w http.ResponseWriter, r *http.Request, _ auth.Session, owner *store.User) {
	if s.billing == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "billing unavailable"})
		return
	}
	orderID := strings.TrimSpace(r.PathValue("id"))
	if orderID == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
		return
	}
	var body struct {
		AllowExpired bool `json:"allow_expired"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeAPIJSON(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
			return
		}
	}
	order, err := s.billing.ApproveManualOrder(orderID, owner.ID, body.AllowExpired)
	if err != nil {
		if errors.Is(err, store.ErrBillingOrderNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
			return
		}
		if errors.Is(err, store.ErrOrderExpired) {
			writeJSON(w, http.StatusConflict, apiError{
				Error:  "order expired",
				Detail: trReq(r, "This order has expired. Use late approval if the funds have actually arrived.", "Order sudah melewati batas waktu. Gunakan konfirmasi persetujuan terlambat jika dana benar-benar masuk."),
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "cannot approve",
			Detail: err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"order":                order,
		"pending_review_count": store.CountPendingManualBillingOrders(s.db),
	})
}

func (s *server) handleAPIAdminBillingReject(w http.ResponseWriter, r *http.Request, _ auth.Session, owner *store.User) {
	if s.billing == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "billing unavailable"})
		return
	}
	orderID := strings.TrimSpace(r.PathValue("id"))
	if orderID == "" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeAPIJSON(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
			return
		}
	}
	order, err := s.billing.RejectManualOrder(orderID, owner.ID, body.Reason)
	if err != nil {
		if errors.Is(err, store.ErrBillingOrderNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "order not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{
			Error:  "cannot reject",
			Detail: err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"order":                order,
		"pending_review_count": store.CountPendingManualBillingOrders(s.db),
	})
}

func (s *server) handleAPIAdminBillingList(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	txs, err := store.ListAllAdminBillingTransactions(s.db, 100)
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
	activeProviders := []string{}
	if s.billing != nil {
		activeProviders = s.billing.ActiveProviders()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billing_enabled":      s.billing != nil && s.billing.Enabled(),
		"active_providers":     activeProviders,
		"pending_review_count": store.CountPendingManualBillingOrders(s.db),
		"transactions":         txs,
		"webhook_deliveries":   deliveries,
	})
}
