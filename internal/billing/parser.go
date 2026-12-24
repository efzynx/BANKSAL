package billing

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// SupportedPaymentMethods adalah daftar paymentMethod lowercase yang
// terdokumentasi di Mayar V2 invoice/create.md dan reqpayment/create.md.
var SupportedPaymentMethods = []string{
	"qris",
	"va/bni",
	"va/bri",
	"va/mandiri",
	"va/cimb",
	"va/permata",
	"va/bjb",
	"va/bsi",
	"ewallet/dana",
	"ewallet/gopay",
	"ewallet/linkaja",
	"ewallet/shopeepay",
	"ewallet/jenius",
	"outlet/alfamart",
}

// IsSupportedMethod memvalidasi kode paymentMethod terhadap daftar resmi Mayar V2.
func IsSupportedMethod(code string) bool {
	return slices.Contains(SupportedPaymentMethods, strings.ToLower(strings.TrimSpace(code)))
}

// PaymentChannel adalah representasi aman kanal pembayaran untuk klien.
type PaymentChannel struct {
	Code     string `json:"code"`
	Provider string `json:"provider,omitempty"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	ImageURL string `json:"image_url,omitempty"`
}

// MapProviderChannel memetakan satu baris data.config[] dari GET /payment-channels
// menjadi kode paymentMethod lowercase Mayar V2. Mengembalikan ok=false bila kanal
// tidak aktif atau tidak ada di daftar method API create.
func MapProviderChannel(typ, code, name, img string, active bool) (PaymentChannel, bool) {
	if !active {
		return PaymentChannel{}, false
	}
	t := strings.ToLower(strings.TrimSpace(typ))
	c := strings.ToLower(strings.TrimSpace(code))
	var apiCode string
	switch t {
	case "qris":
		apiCode = "qris"
	case "va":
		if c != "" {
			apiCode = "va/" + c
		}
	case "ewallet":
		switch c {
		case "jeniuspay", "jenius":
			apiCode = "ewallet/jenius"
		default:
			if c != "" {
				apiCode = "ewallet/" + c
			}
		}
	case "retail":
		if c != "" {
			apiCode = "outlet/" + c
		}
	}
	if !IsSupportedMethod(apiCode) {
		return PaymentChannel{}, false
	}
	return PaymentChannel{
		Code:     apiCode,
		Provider: "mayar",
		Name:     strings.TrimSpace(name),
		Type:     t,
		ImageURL: safeHTTPSURL(img),
	}, true
}

// PaymentInstrument adalah hasil normalisasi fail-closed dari paymentDetail
// provider pembayaran atau generator QRIS Mandiri. Semua field opsional; UI
// selalu menyediakan fallback link bila tersedia.
type PaymentInstrument struct {
	Kind         string `json:"kind"` // qris | va | ewallet | retail
	ChannelCode  string `json:"channel_code"`
	QRString     string `json:"qr_string,omitempty"`
	QRImageURL   string `json:"qr_image_url,omitempty"`
	MerchantName string `json:"merchant_name,omitempty"`
	MerchantCity string `json:"merchant_city,omitempty"`
	BankCode     string `json:"bank_code,omitempty"`
	VANumber     string `json:"va_number,omitempty"`
	PaymentCode  string `json:"payment_code,omitempty"`
	ActionURL    string `json:"action_url,omitempty"`
	ExpiresAtMs  int64  `json:"expires_at_ms,omitempty"`
}

var allowedWalletSchemes = map[string]bool{
	"https":     true,
	"gopay":     true,
	"dana":      true,
	"linkaja":   true,
	"shopeepay": true,
	"ovo":       true,
	"jeniuspay": true,
}

func safeHTTPSURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return ""
	}
	return s
}

// SafeActionURL mengizinkan hanya skema https: atau skema e-wallet resmi.
func SafeActionURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return ""
	}
	if !allowedWalletSchemes[strings.ToLower(u.Scheme)] {
		return ""
	}
	if strings.EqualFold(u.Scheme, "https") && u.Host == "" {
		return ""
	}
	return s
}

// ParsePaymentDetail mem-parsing field tambahan paymentDetail dari respons
// create Mayar V2 secara fail-closed. Karena tidak ada skema resmi V2 untuk
// paymentDetail, bentuk tidak dikenal selalu mengembalikan nil tanpa error/panic.
func ParsePaymentDetail(raw json.RawMessage, channelCode string) *PaymentInstrument {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return nil
	}
	normChannel := strings.ToLower(strings.TrimSpace(channelCode))
	inst := &PaymentInstrument{
		ChannelCode: normChannel,
		ExpiresAtMs: readEpochMs(m, "expiredAt", "expiresAt", "expirationTime", "expiry"),
	}

	switch {
	case normChannel == "qris":
		qrStr := firstString(m, "qrString", "qr_string", "qrContent", "qr_content", "payload")
		qrImg := safeHTTPSURL(firstString(m, "qrUrl", "qr_url", "qrImageUrl", "qr_image_url", "imageUrl", "image_url"))
		if qrStr == "" && qrImg == "" {
			return nil
		}
		inst.Kind = "qris"
		inst.QRString = qrStr
		inst.QRImageURL = qrImg
		return inst

	case strings.HasPrefix(normChannel, "va/"):
		va := firstString(m, "vaNumber", "va_number", "accountNumber", "account_number", "virtualAccountNumber", "number", "paymentCode", "payment_code")
		if va == "" {
			return nil
		}
		inst.Kind = "va"
		inst.VANumber = va
		inst.BankCode = strings.ToUpper(strings.TrimPrefix(normChannel, "va/"))
		return inst

	case strings.HasPrefix(normChannel, "ewallet/"):
		act := SafeActionURL(firstString(m, "redirectUrl", "redirect_url", "deeplink", "deepLink", "checkoutUrl", "checkout_url", "paymentUrl", "payment_url", "url", "actions"))
		qrStr := firstString(m, "qrString", "qr_string")
		if act == "" && qrStr == "" {
			return nil
		}
		inst.Kind = "ewallet"
		inst.ActionURL = act
		inst.QRString = qrStr
		return inst

	case strings.HasPrefix(normChannel, "outlet/"):
		code := firstString(m, "paymentCode", "payment_code", "code", "referenceCode", "reference_code")
		if code == "" {
			return nil
		}
		inst.Kind = "retail"
		inst.PaymentCode = code
		return inst

	default:
		return nil
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			if t := strings.TrimSpace(s); t != "" {
				return t
			}
		}
	}
	return ""
}

func readEpochMs(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			if n > 0 {
				val := int64(n)
				if val < 10_000_000_000 {
					return val * 1000
				}
				return val
			}
		case string:
			s := strings.TrimSpace(n)
			if s == "" {
				continue
			}
			// Hanya tangani string angka epoch agar parser tidak menebak zona waktu.
			var parsed int64
			allDigits := true
			for _, r := range s {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
				parsed = parsed*10 + int64(r-'0')
			}
			if allDigits && parsed > 0 {
				if parsed < 10_000_000_000 {
					return parsed * 1000
				}
				return parsed
			}
		}
	}
	return 0
}
