package billing

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

const (
	// MinDonationIDR dan MaxDonationIDR membatasi nominal donasi sukarela.
	MinDonationIDR int64 = 10_000
	MaxDonationIDR int64 = 10_000_000
	// MinBYOUnlockIDR dan MaxBYOUnlockIDR membatasi harga add-on BYO R2 sekali bayar.
	MinBYOUnlockIDR int64 = 10_000
	MaxBYOUnlockIDR int64 = 10_000_000

	channelCacheTTL = 5 * time.Minute
	invoiceTTL      = 24 * time.Hour
	webhookLeaseSec = 60
)

var (
	ErrInvalidCheckout = errors.New("billing: permintaan checkout tidak valid")
	ErrWebhookAuth     = errors.New("billing: webhook secret tidak valid")
	ErrInvalidProvider = errors.New("billing: respons provider pembayaran tidak valid")
)

type channelFlight struct {
	done     chan struct{}
	channels []PaymentChannel
	err      error
}

// Service mengoordinasikan checkout multi-provider (Mayar V2 + QRIS Mandiri),
// verifikasi transaksi, polling, reconciler, webhook fail-closed, dan sweep kedaluwarsa.
type Service struct {
	db                 *sql.DB
	client             *Client
	webhookSecret      string
	fallbackQRISStatic string
	now                func() time.Time

	chanMu       sync.Mutex
	chanAt       time.Time
	chanCached   []PaymentChannel
	chanInflight *channelFlight
}

// ServiceConfig mengatur dependensi Service.
type ServiceConfig struct {
	DB                 *sql.DB
	Client             *Client
	WebhookSecret      string
	FallbackQRISStatic string
	Now                func() time.Time
}

func NewService(cfg ServiceConfig) *Service {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		db:                 cfg.DB,
		client:             cfg.Client,
		webhookSecret:      strings.TrimSpace(cfg.WebhookSecret),
		fallbackQRISStatic: strings.TrimSpace(cfg.FallbackQRISStatic),
		now:                now,
	}
}

// RuntimeConfig membaca toggle provider dan setelan QRIS Mandiri terbaru dari DB.
// Saat query DB gagal, fail-closed dengan kedua provider dinonaktifkan agar error
// sementara tidak menghidupkan kembali provider yang sudah dimatikan admin.
func (s *Service) RuntimeConfig() store.BillingRuntimeConfig {
	if s == nil || s.db == nil {
		return store.BillingRuntimeConfig{
			MayarEnabled:      false,
			QRISManualEnabled: false,
			QRISUniqueCode:    true,
			QRISTTLMinutes:    store.DefaultQRISTTLMinutes,
		}
	}
	cfg, err := store.LoadBillingConfig(s.db)
	if err != nil {
		slog.Warn("billing: gagal memuat konfigurasi runtime, fail-closed", "error", err.Error())
		return store.BillingRuntimeConfig{
			MayarEnabled:      false,
			QRISManualEnabled: false,
			QRISUniqueCode:    true,
			QRISTTLMinutes:    store.DefaultQRISTTLMinutes,
		}
	}
	return cfg
}

// EffectiveQRISPayload mengembalikan payload QRIS statis efektif beserta sumbernya ("db"|"env"|"none").
func (s *Service) EffectiveQRISPayload(rt store.BillingRuntimeConfig) (payload string, source string) {
	if v := strings.TrimSpace(rt.QRISStaticPayload); v != "" {
		return v, "db"
	}
	if s != nil && strings.TrimSpace(s.fallbackQRISStatic) != "" {
		return strings.TrimSpace(s.fallbackQRISStatic), "env"
	}
	return "", "none"
}

// MayarConfigured melaporkan apakah kredensial MAYAR_API_KEY tersedia di env server.
func (s *Service) MayarConfigured() bool {
	return s != nil && s.client != nil && s.client.Configured()
}

// MayarActive melaporkan apakah Mayar V2 siap sekaligus diaktifkan admin.
func (s *Service) MayarActive() bool {
	return s.MayarConfigured() && s.RuntimeConfig().MayarEnabled
}

// QRISManualActive melaporkan apakah QRIS Mandiri diaktifkan admin dan memiliki QRIS statis valid.
func (s *Service) QRISManualActive() bool {
	if s == nil {
		return false
	}
	rt := s.RuntimeConfig()
	if !rt.QRISManualEnabled {
		return false
	}
	raw, _ := s.EffectiveQRISPayload(rt)
	if raw == "" {
		return false
	}
	_, _, err := ParseQRIS(raw)
	return err == nil
}

// ActiveProviders mengembalikan daftar provider yang sedang aktif untuk checkout baru.
func (s *Service) ActiveProviders() []string {
	var out []string
	if s.QRISManualActive() {
		out = append(out, store.BillingProviderQRISManual)
	}
	if s.MayarActive() {
		out = append(out, store.BillingProviderMayar)
	}
	return out
}

// Enabled melaporkan apakah minimal satu provider pembayaran sedang aktif.
func (s *Service) Enabled() bool {
	return s.QRISManualActive() || s.MayarActive()
}

// ListChannels menggabungkan kanal aktif dari seluruh provider yang sedang dihidupkan.
// Daftar kanal Mayar di-cache 5 menit dengan single-flight.
func (s *Service) ListChannels(ctx context.Context) ([]PaymentChannel, error) {
	if !s.Enabled() {
		return nil, ErrNotConfigured
	}
	var out []PaymentChannel
	if s.QRISManualActive() {
		out = append(out, PaymentChannel{
			Code:     store.BillingProviderQRISManual,
			Provider: store.BillingProviderQRISManual,
			Name:     "QRIS Mandiri (Verifikasi Manual)",
			Type:     "qris",
		})
	}
	if s.MayarActive() {
		mayarChans, err := s.listMayarChannels(ctx)
		if err != nil {
			// Bila QRIS Mandiri tetap aktif, jangan gagalkan seluruh halaman checkout hanya karena Mayar gangguan.
			if len(out) == 0 {
				return nil, err
			}
		} else {
			out = append(out, mayarChans...)
		}
	}
	return out, nil
}

func (s *Service) listMayarChannels(ctx context.Context) ([]PaymentChannel, error) {
	if !s.MayarConfigured() {
		return nil, ErrNotConfigured
	}
	s.chanMu.Lock()
	if !s.chanAt.IsZero() && s.now().Sub(s.chanAt) < channelCacheTTL && s.chanCached != nil {
		out := append([]PaymentChannel(nil), s.chanCached...)
		s.chanMu.Unlock()
		return out, nil
	}
	if flight := s.chanInflight; flight != nil {
		stale := append([]PaymentChannel(nil), s.chanCached...)
		hasStale := s.chanCached != nil
		s.chanMu.Unlock()
		select {
		case <-flight.done:
			if flight.err != nil {
				if hasStale {
					return stale, nil
				}
				return nil, flight.err
			}
			return append([]PaymentChannel(nil), flight.channels...), nil
		case <-ctx.Done():
			if hasStale {
				return stale, nil
			}
			return nil, ctx.Err()
		}
	}
	flight := &channelFlight{done: make(chan struct{})}
	s.chanInflight = flight
	stale := append([]PaymentChannel(nil), s.chanCached...)
	hasStale := s.chanCached != nil
	s.chanMu.Unlock()

	resp, err := s.client.GetPaymentChannels(ctx)
	var out []PaymentChannel
	if err == nil {
		out = make([]PaymentChannel, 0, len(resp.Config))
		seen := make(map[string]bool)
		for _, c := range resp.Config {
			code := ""
			if c.Code != nil {
				code = *c.Code
			}
			mapped, ok := MapProviderChannel(c.Type, code, c.Name, c.Img, c.Status)
			if !ok || seen[mapped.Code] {
				continue
			}
			seen[mapped.Code] = true
			out = append(out, mapped)
		}
	}

	s.chanMu.Lock()
	flight.channels = out
	flight.err = err
	if err == nil {
		s.chanCached = out
		s.chanAt = s.now()
	}
	s.chanInflight = nil
	close(flight.done)
	s.chanMu.Unlock()

	if err != nil {
		if hasStale {
			return stale, nil
		}
		return nil, err
	}
	return append([]PaymentChannel(nil), out...), nil
}

// CheckoutRequest adalah input dari API checkout klien. Harga untuk langganan
// dan add-on BYO R2 selalu dibaca dari konfigurasi server.
type CheckoutRequest struct {
	Kind          string // subscription | byo_unlock | donation
	TierSlug      string
	BillingPeriod string // monthly | yearly | once
	AmountIDR     int64  // hanya dipakai untuk donation
	ChannelCode   string
	Mobile        string
	Email         string // opsional jika user sudah punya email
	Cashtag       string // wajib untuk ewallet/jenius
}

// OrderView adalah representasi order yang aman dikirim ke klien.
type OrderView struct {
	ID                  string             `json:"id"`
	Provider            string             `json:"provider"`
	Kind                string             `json:"kind"`
	TierSlug            string             `json:"tier_slug,omitempty"`
	BillingPeriod       string             `json:"billing_period,omitempty"`
	BaseAmountIDR       int64              `json:"base_amount_idr"`
	UniqueCode          int                `json:"unique_code,omitempty"`
	AmountIDR           int64              `json:"amount_idr"`
	ChannelCode         string             `json:"channel_code"`
	Status              string             `json:"status"`
	MayarTransactionID  string             `json:"mayar_transaction_id,omitempty"`
	PaymentLink         string             `json:"payment_link,omitempty"`
	Instrument          *PaymentInstrument `json:"instrument,omitempty"`
	InstrumentExpiresAt int64              `json:"instrument_expires_at,omitempty"`
	InvoiceExpiresAt    int64              `json:"invoice_expires_at,omitempty"`
	PeriodStart         int64              `json:"period_start,omitempty"`
	PeriodEnd           int64              `json:"period_end,omitempty"`
	PayerNote           string             `json:"payer_note,omitempty"`
	ReviewedAt          int64              `json:"reviewed_at,omitempty"`
	LastError           string             `json:"last_error,omitempty"`
	Reused              bool               `json:"reused,omitempty"`
	CreatedAt           int64              `json:"created_at"`
	UpdatedAt           int64              `json:"updated_at"`
}

func ToOrderView(tx *store.BillingTransaction, reused bool) OrderView {
	var inst *PaymentInstrument
	if tx.InstrumentJSON != "" {
		var parsed PaymentInstrument
		if err := json.Unmarshal([]byte(tx.InstrumentJSON), &parsed); err == nil {
			inst = &parsed
		}
	}
	baseAmt := tx.BaseAmountIDR
	if baseAmt == 0 {
		baseAmt = tx.AmountIDR
	}
	provider := tx.Provider
	if provider == "" {
		provider = store.BillingProviderMayar
	}
	// Jangan bocorkan diagnostik internal provider Mayar ke klien; hanya tampilkan
	// alasan penolakan/kedaluwarsa yang memang ditujukan bagi pembeli QRIS Mandiri.
	publicErr := ""
	if provider == store.BillingProviderQRISManual &&
		(tx.Status == store.BillingStatusCancelled || tx.Status == store.BillingStatusExpired) {
		publicErr = tx.LastError
	}
	return OrderView{
		ID:                  tx.ID,
		Provider:            provider,
		Kind:                tx.Kind,
		TierSlug:            tx.TierSlug,
		BillingPeriod:       tx.BillingPeriod,
		BaseAmountIDR:       baseAmt,
		UniqueCode:          tx.UniqueCode,
		AmountIDR:           tx.AmountIDR,
		ChannelCode:         tx.ChannelCode,
		Status:              tx.Status,
		MayarTransactionID:  tx.MayarTransactionID,
		PaymentLink:         SafeActionURL(tx.PaymentLink),
		Instrument:          inst,
		InstrumentExpiresAt: tx.InstrumentExpiresAt,
		InvoiceExpiresAt:    tx.InvoiceExpiresAt,
		PeriodStart:         tx.PeriodStart,
		PeriodEnd:           tx.PeriodEnd,
		PayerNote:           tx.PayerNote,
		ReviewedAt:          tx.ReviewedAt,
		LastError:           publicErr,
		Reused:              reused,
		CreatedAt:           tx.CreatedAt,
		UpdatedAt:           tx.UpdatedAt,
	}
}

func normalizeMobile(raw string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if r == '+' && b.Len() == 0 {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' {
			continue
		} else {
			return "", fmt.Errorf("%w: nomor telepon hanya boleh angka", ErrInvalidCheckout)
		}
	}
	digits := strings.TrimPrefix(b.String(), "+")
	if len(digits) < 9 || len(digits) > 15 {
		return "", fmt.Errorf("%w: nomor telepon harus 9-15 digit", ErrInvalidCheckout)
	}
	return b.String(), nil
}

func newOrderID() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "ord_" + hex.EncodeToString(buf[:]), nil
}

// CreateCheckout memvalidasi order, menggunakan ulang order pending identik
// (produk + periode + kanal + nominal dasar), atau membuat transaksi baru melalui
// QRIS Mandiri (dinamis, verifikasi manual) maupun Mayar V2.
func (s *Service) CreateCheckout(ctx context.Context, u *store.User, req CheckoutRequest) (*OrderView, error) {
	if !s.Enabled() {
		return nil, ErrNotConfigured
	}
	if u == nil {
		return nil, fmt.Errorf("%w: user wajib login", ErrInvalidCheckout)
	}

	channel := strings.ToLower(strings.TrimSpace(req.ChannelCode))
	isQRISManual := channel == store.BillingProviderQRISManual
	if !isQRISManual && !IsSupportedMethod(channel) {
		return nil, fmt.Errorf("%w: metode pembayaran tidak didukung", ErrInvalidCheckout)
	}

	var (
		mobile  string
		email   string
		cashtag string
	)
	if isQRISManual {
		if !s.QRISManualActive() {
			return nil, fmt.Errorf("%w: kanal QRIS Mandiri sedang tidak aktif", ErrInvalidCheckout)
		}
		if strings.TrimSpace(req.Mobile) != "" {
			norm, err := normalizeMobile(req.Mobile)
			if err != nil {
				return nil, err
			}
			mobile = norm
		}
		email = strings.TrimSpace(req.Email)
		if email == "" {
			email = strings.TrimSpace(u.Email)
		}
		if email != "" {
			if err := store.ValidateEmail(email); err != nil {
				return nil, fmt.Errorf("%w: alamat email tidak valid", ErrInvalidCheckout)
			}
		}
	} else {
		if !s.MayarActive() {
			return nil, fmt.Errorf("%w: provider Mayar V2 sedang tidak aktif", ErrInvalidCheckout)
		}
		var err error
		mobile, err = normalizeMobile(req.Mobile)
		if err != nil {
			return nil, err
		}
		email = strings.TrimSpace(req.Email)
		if email == "" {
			email = strings.TrimSpace(u.Email)
		}
		if err := store.ValidateEmail(email); err != nil || email == "" {
			return nil, fmt.Errorf("%w: alamat email valid wajib diisi", ErrInvalidCheckout)
		}
		cashtag = strings.TrimSpace(req.Cashtag)
		if channel == "ewallet/jenius" && cashtag == "" {
			return nil, fmt.Errorf("%w: cashtag wajib diisi untuk Jenius Pay", ErrInvalidCheckout)
		}

		// Validasi kanal terhadap konfigurasi aktif akun Mayar.
		activeChannels, err := s.listMayarChannels(ctx)
		if err != nil {
			return nil, err
		}
		channelEnabled := false
		for _, ch := range activeChannels {
			if ch.Code == channel {
				channelEnabled = true
				break
			}
		}
		if !channelEnabled {
			return nil, fmt.Errorf("%w: kanal pembayaran %s sedang tidak aktif", ErrInvalidCheckout, channel)
		}
	}

	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	var (
		tierSlug    string
		period      string
		amountIDR   int64
		description string
	)
	switch kind {
	case store.BillingKindSubscription:
		if !u.IsOwner() && u.TierSource == "manual" {
			defTier, derr := store.DefaultTier(s.db)
			defSlug := string(store.TierFree)
			if derr == nil && defTier != nil {
				defSlug = defTier.Slug
			}
			if store.NormalizeTierSlug(string(u.Tier)) != store.NormalizeTierSlug(defSlug) {
				return nil, fmt.Errorf("%w: akun Anda memakai tier manual dari admin; hubungi admin sebelum mengganti paket", ErrInvalidCheckout)
			}
		}
		tierSlug = store.NormalizeTierSlug(req.TierSlug)
		tier, terr := store.TierBySlug(s.db, tierSlug)
		if terr != nil || !tier.IsPurchasable {
			return nil, fmt.Errorf("%w: paket tier tidak tersedia untuk pembelian", ErrInvalidCheckout)
		}
		// Selama langganan berbayar masih aktif (active/grace), user hanya boleh
		// memperpanjang tier yang sama atau upgrade ke tier yang lebih tinggi (tidak bisa downgrade).
		if !u.IsOwner() {
			if sub, serr := store.SubscriptionByUser(s.db, u.ID); serr == nil && sub != nil {
				nowSec := s.now().Unix()
				subLive := (sub.Status == store.SubStatusActive && sub.GraceUntil > nowSec) ||
					(sub.Status == store.SubStatusGrace && sub.GraceUntil > nowSec)
				curSlug := store.NormalizeTierSlug(sub.TierSlug)
				if subLive && curSlug != "" && curSlug != tierSlug {
					if curTier, cerr := store.TierBySlug(s.db, curSlug); cerr == nil && curTier != nil {
						isDowngrade := tier.SortOrder < curTier.SortOrder ||
							(tier.SortOrder == curTier.SortOrder && tier.PriceMonthlyIDR < curTier.PriceMonthlyIDR)
						if isDowngrade {
							return nil, fmt.Errorf("%w: langganan %s masih aktif; Anda hanya dapat memperpanjang atau upgrade ke paket yang lebih tinggi", ErrInvalidCheckout, curTier.Name)
						}
					}
				}
			}
		}
		period = strings.ToLower(strings.TrimSpace(req.BillingPeriod))
		switch period {
		case store.BillingPeriodMonthly:
			amountIDR = tier.PriceMonthlyIDR
			description = fmt.Sprintf("Langganan BANKSAL %s (Bulanan)", tier.Name)
		case store.BillingPeriodYearly:
			amountIDR = tier.PriceYearlyIDR
			description = fmt.Sprintf("Langganan BANKSAL %s (Tahunan)", tier.Name)
		default:
			return nil, fmt.Errorf("%w: periode harus monthly atau yearly", ErrInvalidCheckout)
		}
		if amountIDR <= 0 {
			return nil, fmt.Errorf("%w: harga paket untuk periode tersebut belum tersedia", ErrInvalidCheckout)
		}

	case store.BillingKindBYOUnlock:
		rt := s.RuntimeConfig()
		if !rt.BYOEnabled || rt.BYOPriceIDR < MinBYOUnlockIDR || rt.BYOPriceIDR > MaxBYOUnlockIDR {
			return nil, fmt.Errorf("%w: add-on BYO R2 sekali bayar belum diaktifkan oleh admin", ErrInvalidCheckout)
		}
		freshUser, uerr := store.UserByID(s.db, u.ID)
		if uerr != nil {
			return nil, fmt.Errorf("%w: akun tidak ditemukan", ErrInvalidCheckout)
		}
		if freshUser.IsOwner() {
			return nil, fmt.Errorf("%w: akun owner sudah memiliki akses BYO R2 permanen", ErrInvalidCheckout)
		}
		if freshUser.BYOPurchasedAt > 0 {
			return nil, fmt.Errorf("%w: akses BYO R2 seumur hidup sudah aktif pada akun Anda", ErrInvalidCheckout)
		}
		tierBYO := false
		if td, terr := store.TierBySlug(s.db, string(freshUser.Tier)); terr == nil && td != nil {
			tierBYO = td.BYOEnabled
		}
		if !tierBYO && freshUser.BYOStorageEnabled && freshUser.BYOExpiresAt == nil {
			return nil, fmt.Errorf("%w: akses BYO R2 sudah diaktifkan permanen oleh admin pada akun Anda", ErrInvalidCheckout)
		}
		period = store.BillingPeriodOnce
		amountIDR = rt.BYOPriceIDR
		description = "BYO R2 Storage (Sekali Bayar / Seumur Hidup)"

	case store.BillingKindDonation:
		period = store.BillingPeriodOnce
		if req.AmountIDR < MinDonationIDR || req.AmountIDR > MaxDonationIDR {
			return nil, fmt.Errorf("%w: nominal donasi harus Rp%d - Rp%d", ErrInvalidCheckout, MinDonationIDR, MaxDonationIDR)
		}
		amountIDR = req.AmountIDR
		description = "Donasi Sukarela BANKSAL"

	default:
		return nil, fmt.Errorf("%w: jenis transaksi harus subscription, byo_unlock, atau donation", ErrInvalidCheckout)
	}

	now := s.now()
	orderID, err := newOrderID()
	if err != nil {
		return nil, err
	}
	if isQRISManual {
		rt := s.RuntimeConfig()
		staticPayload, _ := s.EffectiveQRISPayload(rt)
		info, _, qerr := ParseQRIS(staticPayload)
		if qerr != nil {
			return nil, qerr
		}
		ttlMin := rt.QRISTTLMinutes
		if ttlMin < store.MinQRISTTLMinutes || ttlMin > store.MaxQRISTTLMinutes {
			ttlMin = store.DefaultQRISTTLMinutes
		}
		expMs := now.Add(time.Duration(ttlMin) * time.Minute).UnixMilli()
		order := &store.BillingTransaction{
			ID:                  orderID,
			UserID:              u.ID,
			Provider:            store.BillingProviderQRISManual,
			Kind:                kind,
			TierSlug:            tierSlug,
			BillingPeriod:       period,
			BaseAmountIDR:       amountIDR,
			AmountIDR:           amountIDR,
			ChannelCode:         store.BillingProviderQRISManual,
			Status:              store.BillingStatusPending,
			InstrumentExpiresAt: expMs,
			InvoiceExpiresAt:    expMs,
			CreatedAt:           now.Unix(),
			UpdatedAt:           now.Unix(),
		}
		var qrisMeta *QRISMeta
		if rt.QRISInjectMeta {
			qrisMeta = &QRISMeta{
				ReferenceLabel: strings.TrimPrefix(orderID, "ord_"),
				Purpose:        FormatQRISPurpose(u.ID, kind, tierSlug),
			}
		}
		reused, rerr := store.ReserveQRISManualOrder(
			s.db,
			order,
			rt.QRISUniqueCode,
			func(payable int64) (string, error) {
				dynQR, derr := BuildDynamicQRISWithMeta(staticPayload, payable, qrisMeta)
				if derr != nil {
					return "", derr
				}
				inst := PaymentInstrument{
					Kind:         "qris",
					ChannelCode:  store.BillingProviderQRISManual,
					QRString:     dynQR,
					MerchantName: info.MerchantName,
					MerchantCity: info.MerchantCity,
					ExpiresAtMs:  expMs,
				}
				b, merr := json.Marshal(inst)
				if merr != nil {
					return "", merr
				}
				return string(b), nil
			},
			now.Unix(),
			now.UnixMilli(),
		)
		if rerr != nil {
			if errors.Is(rerr, store.ErrUserHasActiveOrder) && reused != nil {
				v := ToOrderView(reused, true)
				return &v, rerr
			}
			return nil, rerr
		}
		if reused != nil {
			v := ToOrderView(reused, true)
			return &v, nil
		}
		v := ToOrderView(order, false)
		return &v, nil
	}

	order := &store.BillingTransaction{
		ID:            orderID,
		UserID:        u.ID,
		Provider:      store.BillingProviderMayar,
		Kind:          kind,
		TierSlug:      tierSlug,
		BillingPeriod: period,
		BaseAmountIDR: amountIDR,
		AmountIDR:     amountIDR,
		ChannelCode:   channel,
		Status:        store.BillingStatusCreating,
		CreatedAt:     now.Unix(),
		UpdatedAt:     now.Unix(),
	}
	// Reservasi atomik sebelum memanggil API Mayar untuk mencegah tagihan duplikat.
	reused, err := store.ReserveBillingOrder(s.db, order, now.Unix(), now.UnixMilli())
	if err != nil {
		if errors.Is(err, store.ErrUserHasActiveOrder) && reused != nil {
			v := ToOrderView(reused, true)
			return &v, err
		}
		return nil, err
	}
	if reused != nil {
		v := ToOrderView(reused, true)
		return &v, nil
	}

	expiredISO := now.Add(invoiceTTL).UTC().Format("2006-01-02T15:04:05.000Z")
	extra := map[string]any{
		"orderId":       orderID,
		"userId":        u.ID,
		"kind":          kind,
		"tierSlug":      tierSlug,
		"billingPeriod": period,
	}
	buyerName := strings.TrimSpace(u.DisplayName)
	if buyerName == "" {
		buyerName = u.Username
	}

	var (
		invID       string
		mayarTxID   string
		link        string
		invExpMs    int64
		rawDetail   json.RawMessage
		createError error
	)
	if kind == store.BillingKindSubscription || kind == store.BillingKindBYOUnlock {
		res, cerr := s.client.CreateInvoice(ctx, CreateInvoiceRequest{
			Name:          buyerName,
			Email:         email,
			Mobile:        mobile,
			Description:   description,
			ExpiredAt:     expiredISO,
			Items:         []InvoiceItem{{Quantity: 1, Rate: amountIDR, Description: description}},
			PaymentMethod: channel,
			Cashtag:       cashtag,
			ExtraData:     extra,
		})
		if cerr != nil {
			createError = cerr
		} else {
			invID = res.ID
			mayarTxID = res.TransactionID
			link = res.Link
			invExpMs = res.ExpiredAt
			rawDetail = res.PaymentDetail
		}
	} else {
		res, cerr := s.client.CreatePaymentRequest(ctx, CreatePaymentRequestBody{
			Name:          description,
			Amount:        amountIDR,
			Email:         email,
			Mobile:        mobile,
			Description:   description,
			Notes:         "Terima kasih atas dukungan untuk BANKSAL",
			ExpiredAt:     expiredISO,
			PaymentMethod: channel,
			Cashtag:       cashtag,
			ExtraData:     extra,
		})
		if cerr != nil {
			createError = cerr
		} else {
			invID = res.ID
			mayarTxID = res.TransactionID
			link = res.Link
			invExpMs = res.ExpiredAt
			rawDetail = res.PaymentDetail
		}
	}

	if createError != nil {
		_ = store.MarkBillingTransactionStatus(s.db, orderID, store.BillingStatusFailed, createError.Error(), now.Unix())
		return nil, createError
	}

	mayarTxID = strings.TrimSpace(mayarTxID)
	invID = strings.TrimSpace(invID)
	if mayarTxID == "" {
		diag := fmt.Sprintf("missing transactionId (invoice=%s link=%s)", invID, link)
		_ = store.UpdateBillingTransactionProvider(
			s.db, orderID, store.BillingStatusFailed,
			invID, "", link, "", 0, invExpMs, now.Unix(),
		)
		_ = store.MarkBillingTransactionStatus(s.db, orderID, store.BillingStatusFailed, diag, now.Unix())
		return nil, fmt.Errorf("%w: ID transaksi tidak dikembalikan oleh Mayar", ErrInvalidProvider)
	}

	if invExpMs == 0 {
		invExpMs = now.Add(invoiceTTL).UnixMilli()
	}
	inst := ParsePaymentDetail(rawDetail, channel)
	var instJSON string
	var instExpMs int64
	if inst != nil {
		instExpMs = inst.ExpiresAtMs
		if b, merr := json.Marshal(inst); merr == nil {
			instJSON = string(b)
		}
	}

	var persistErr error
	for attempt, wait := range []time.Duration{0, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond} {
		if attempt > 0 {
			time.Sleep(wait)
		}
		if err := store.UpdateBillingTransactionProvider(
			s.db, orderID, store.BillingStatusPending,
			invID, mayarTxID, link, instJSON, instExpMs, invExpMs, now.Unix(),
		); err == nil {
			persistErr = nil
			break
		} else {
			persistErr = err
		}
	}
	if persistErr != nil {
		if errors.Is(persistErr, store.ErrBillingOrderNotFound) {
			slog.Warn("billing: reservasi order telah dilepas sebelum respons provider tersimpan", "order_id", orderID, "mayar_tx", mayarTxID)
		}
		return nil, fmt.Errorf("billing: order %s dibuat di provider (tx=%s) namun gagal disimpan lokal: %w", orderID, mayarTxID, persistErr)
	}

	order.Status = store.BillingStatusPending
	order.MayarInvoiceID = invID
	order.MayarTransactionID = mayarTxID
	order.PaymentLink = link
	order.InstrumentJSON = instJSON
	order.InstrumentExpiresAt = instExpMs
	order.InvoiceExpiresAt = invExpMs
	order.UpdatedAt = now.Unix()
	v := ToOrderView(order, false)
	return &v, nil
}

// shouldPoll menentukan interval polling hemat kuota 50 req/menit dengan backoff progresif:
// < 2 mnt: 15 dtk, < 15 mnt: 60 dtk, < 2 jam: 5 mnt, lebih lama: 15 mnt.
func shouldPoll(order *store.BillingTransaction, nowUnix int64) bool {
	if order.Status != store.BillingStatusPending || order.MayarTransactionID == "" {
		return false
	}
	age := nowUnix - order.CreatedAt
	interval := int64(900)
	switch {
	case age < 120:
		interval = 15
	case age < 900:
		interval = 60
	case age < 7200:
		interval = 300
	}
	return order.LastPolledAt == 0 || (nowUnix-order.LastPolledAt) >= interval
}

// PollOrder mengembalikan detail order milik userID dan memanggil SettleTransaction
// untuk order Mayar jika interval polling sudah tercapai.
func (s *Service) PollOrder(ctx context.Context, userID int64, orderID string) (*OrderView, error) {
	order, err := store.BillingTransactionByID(s.db, orderID)
	if err != nil {
		return nil, err
	}
	if order.UserID != userID {
		return nil, store.ErrBillingOrderNotFound
	}
	nowUnix := s.now().Unix()
	if order.Provider == store.BillingProviderMayar && order.MayarTransactionID != "" && order.Status != store.BillingStatusPaid && s.MayarConfigured() && (shouldPoll(order, nowUnix) || order.Status == store.BillingStatusExpired) {
		_ = store.TouchBillingTransactionPoll(s.db, order.ID, nowUnix)
		if settled, serr := s.SettleTransaction(ctx, order.MayarTransactionID, "poll"); serr == nil && settled != nil {
			order = settled
		}
	}
	v := ToOrderView(order, false)
	return &v, nil
}

// ConfirmManualPayment menandai order QRIS Mandiri sebagai menunggu verifikasi admin.
func (s *Service) ConfirmManualPayment(userID int64, orderID, payerNote string) (*OrderView, error) {
	now := s.now()
	updated, err := store.MarkManualOrderAwaitingVerification(s.db, orderID, userID, payerNote, now.Unix(), now.UnixMilli())
	if err != nil {
		return nil, err
	}
	v := ToOrderView(updated, false)
	return &v, nil
}

// CancelOrder membatalkan order milik userID yang masih berstatus pending.
func (s *Service) CancelOrder(userID int64, orderID string) (*OrderView, error) {
	updated, err := store.CancelPendingBillingOrder(s.db, orderID, userID, s.now().Unix())
	if err != nil {
		return nil, err
	}
	v := ToOrderView(updated, false)
	return &v, nil
}

// ApproveManualOrder menyetujui order QRIS Mandiri (owner-only) dan menjalankan fulfillment.
// Set allowExpired=true hanya bila owner secara eksplisit mengonfirmasi persetujuan order yang telah melewati batas waktu.
func (s *Service) ApproveManualOrder(orderID string, reviewerID int64, allowExpired bool) (*OrderView, error) {
	order, err := store.BillingTransactionByID(s.db, orderID)
	if err != nil {
		return nil, err
	}
	if order.Provider != store.BillingProviderQRISManual {
		return nil, errors.New("billing: hanya order QRIS Mandiri yang dapat disetujui manual")
	}
	now := s.now()
	updated, err := store.ApplyBillingFulfillmentByOrderID(s.db, order.ID, order.AmountIDR, reviewerID, allowExpired, now.Unix(), now.UnixMilli())
	if err != nil {
		return nil, err
	}
	v := ToOrderView(updated, false)
	return &v, nil
}

// RejectManualOrder menolak/membatalkan order QRIS Mandiri (owner-only).
func (s *Service) RejectManualOrder(orderID string, reviewerID int64, reason string) (*OrderView, error) {
	updated, err := store.RejectManualBillingOrder(s.db, orderID, reviewerID, reason, s.now().Unix())
	if err != nil {
		return nil, err
	}
	v := ToOrderView(updated, false)
	return &v, nil
}

// SettleTransaction adalah satu-satunya fungsi settlement untuk webhook, polling,
// dan background reconciler Mayar. Akses hanya diberikan jika GET /transactions/{id}
// mengembalikan status resmi "paid" dan nominal cocok dengan order lokal.
func (s *Service) SettleTransaction(ctx context.Context, mayarTxID, source string) (*store.BillingTransaction, error) {
	mayarTxID = strings.TrimSpace(mayarTxID)
	if mayarTxID == "" {
		return nil, errors.New("billing: mayarTxID kosong")
	}
	if !s.MayarConfigured() {
		return nil, ErrNotConfigured
	}
	order, err := store.BillingTransactionByMayarTxID(s.db, mayarTxID)
	if err != nil {
		return nil, err
	}
	if order.Provider != store.BillingProviderMayar {
		return order, nil
	}
	if order.Status == store.BillingStatusPaid {
		return order, nil
	}

	detail, err := s.client.GetTransaction(ctx, mayarTxID)
	if err != nil {
		return order, err
	}
	status := strings.ToLower(strings.TrimSpace(detail.Status))
	nowUnix := s.now().Unix()
	if status == "expired" || status == "closed" {
		_ = store.MarkBillingTransactionStatus(s.db, order.ID, store.BillingStatusExpired, "provider status: "+status, nowUnix)
		order.Status = store.BillingStatusExpired
		return order, nil
	}
	if status != "paid" {
		return order, nil
	}
	if detail.Amount != order.AmountIDR {
		errMsg := fmt.Sprintf("nominal tidak cocok: lokal=%d mayar=%d", order.AmountIDR, detail.Amount)
		_ = store.MarkBillingTransactionStatus(s.db, order.ID, store.BillingStatusFailed, errMsg, nowUnix)
		return order, errors.New(errMsg)
	}

	if err := store.ClaimWebhookDelivery(s.db, mayarTxID, "settlement."+source, "", nowUnix, webhookLeaseSec); err != nil {
		if errors.Is(err, store.ErrWebhookAlreadyDone) || errors.Is(err, store.ErrWebhookLeaseActive) {
			return store.BillingTransactionByID(s.db, order.ID)
		}
		return order, err
	}

	updated, err := store.ApplyBillingFulfillment(s.db, mayarTxID, detail.Amount, nowUnix)
	if err != nil {
		_ = store.FailWebhookDelivery(s.db, mayarTxID, err.Error(), nowUnix)
		return order, err
	}
	_ = store.CompleteWebhookDelivery(s.db, mayarTxID, nowUnix)
	return updated, nil
}

// HandleWebhook menerapkan gerbang fail-closed: payload disimpan ter-sanitasi
// sebagai audit, status payload TIDAK PERNAH dipercaya, dan SettleTransaction
// hanya dipanggil bila transactionId cocok dengan order lokal kita.
func (s *Service) HandleWebhook(ctx context.Context, rawBody []byte, providedSecret string) (string, error) {
	if s.webhookSecret != "" {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(providedSecret)), []byte(s.webhookSecret)) != 1 {
			return "", ErrWebhookAuth
		}
	}
	var payload map[string]any
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return "", errors.New("billing: payload webhook bukan JSON valid")
	}
	eventType, _ := payload["event"].(string)
	if eventType == "" {
		eventType, _ = payload["type"].(string)
	}
	txID := extractWebhookTxID(payload)
	sanitized := sanitizeWebhookPayload(eventType, txID, payload)
	nowUnix := s.now().Unix()

	if txID == "" {
		_ = store.RecordWebhookAudit(s.db, eventType, sanitized, nowUnix)
		return "audit_only", nil
	}
	ord, err := store.BillingTransactionByMayarTxID(s.db, txID)
	if err != nil {
		// Recovery order 'creating' bila penulisan metadata provider gagal sesaat setelah create.
		if extraOrderID := extractWebhookOrderID(payload); extraOrderID != "" {
			if attached, aerr := store.AttachMayarTxToOrder(s.db, extraOrderID, txID, nowUnix); aerr == nil && attached != nil {
				ord = attached
				err = nil
			}
		}
	}
	if err != nil || ord == nil {
		// ID transaksi tidak dikenal di DB kita: catat untuk audit tanpa provisioning.
		_ = store.RecordWebhookAudit(s.db, eventType, sanitized, nowUnix)
		return "audit_only", nil
	}
	if ord.Status != store.BillingStatusPending && ord.Status != store.BillingStatusExpired {
		return "ignored", nil
	}
	if !s.MayarConfigured() {
		_ = store.RecordWebhookAudit(s.db, eventType, sanitized, nowUnix)
		return "audit_only", nil
	}
	if ord.Status == store.BillingStatusPending && !shouldPoll(ord, nowUnix) {
		return "throttled", nil
	}
	_ = store.TouchBillingTransactionPoll(s.db, ord.ID, nowUnix)
	updated, err := s.SettleTransaction(ctx, txID, "webhook")
	if err != nil {
		return "deferred", err
	}
	if updated != nil && updated.Status == store.BillingStatusPaid {
		return "settled", nil
	}
	return "checked", nil
}

func extractWebhookOrderID(payload map[string]any) string {
	data, ok := payload["data"].(map[string]any)
	if !ok {
		return ""
	}
	if extra, ok := data["extraData"].(map[string]any); ok {
		if s, ok := extra["orderId"].(string); ok {
			if t := strings.TrimSpace(s); strings.HasPrefix(t, "ord_") {
				return t
			}
		}
	}
	return ""
}

func extractWebhookTxID(payload map[string]any) string {
	data, ok := payload["data"].(map[string]any)
	if !ok {
		return ""
	}
	for _, key := range []string{"transactionId", "paymentLinkTransactionId"} {
		if s, ok := data[key].(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				return t
			}
		}
	}
	return ""
}

func sanitizeWebhookPayload(eventType, txID string, payload map[string]any) string {
	out := map[string]any{
		"event": eventType,
	}
	if txID != "" {
		out["transactionId"] = txID
	}
	if data, ok := payload["data"].(map[string]any); ok {
		for _, k := range []string{"amount", "status", "transactionStatus", "paymentMethod", "productType"} {
			if v, exists := data[k]; exists && v != nil {
				out[k] = v
			}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// RunReconciler memeriksa maksimal 4 order pending Mayar per tick (hemat kuota 50 req/menit)
// setelah terlebih dahulu menandai order melewati batas waktu sebagai expired (baik Mayar maupun QRIS Mandiri).
func (s *Service) RunReconciler(ctx context.Context) int {
	now := s.now()
	nowUnix := now.Unix()
	nowMs := now.UnixMilli()
	_, _ = store.ExpireAbandonedPendingOrders(s.db, nowUnix, nowMs)
	if !s.MayarConfigured() {
		return 0
	}
	orders, err := store.ListPendingBillingTransactions(s.db, nowMs, 4)
	if err != nil {
		return 0
	}
	checked := 0
	for _, ord := range orders {
		if ctx.Err() != nil {
			break
		}
		if !shouldPoll(ord, nowUnix) {
			continue
		}
		_ = store.TouchBillingTransactionPoll(s.db, ord.ID, nowUnix)
		_, _ = s.SettleTransaction(ctx, ord.MayarTransactionID, "reconciler")
		checked++
	}
	return checked
}

// RunExpirySweep menjalankan transisi masa tenggang 3 hari dan downgrade otomatis.
func (s *Service) RunExpirySweep() (graced, downgraded int, err error) {
	return store.RunBillingExpirySweep(s.db, s.now().Unix())
}
