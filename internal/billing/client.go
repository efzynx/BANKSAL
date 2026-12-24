// Package billing mengintegrasikan API Mayar Headless V2 (/hl/v2) untuk
// langganan tier berperiode dan donasi one-time dengan checkout native.
package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SandboxBaseURL    = "https://api.mayar.io/hl/v2"
	ProductionBaseURL = "https://api.mayar.id/hl/v2"

	// RateLimitPerMinute mengikuti batas resmi Mayar V2: 50 req/menit per API key.
	RateLimitPerMinute = 50
)

var (
	ErrNotConfigured    = errors.New("billing: MAYAR_API_KEY belum dikonfigurasi")
	ErrRateLimited      = errors.New("billing: batas request Mayar tercapai, coba lagi sebentar")
	ErrDuplicateRequest = errors.New("billing: permintaan pembayaran duplikat, tunggu 1 menit")
)

// APIError membawa status HTTP/statusCode V2 dan pesan non-rahasia dari provider.
type APIError struct {
	StatusCode int
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("mayar api (%d): %s", e.StatusCode, e.Message)
}

func (e *APIError) Unwrap() error {
	if e.StatusCode == http.StatusTooManyRequests {
		if strings.Contains(strings.ToLower(e.Message), "duplicate") {
			return ErrDuplicateRequest
		}
		return ErrRateLimited
	}
	return nil
}

// Client adalah klien HTTP server-only untuk Mayar Headless API V2.
type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
	now     func() time.Time

	mu      sync.Mutex
	history []time.Time
	blocked time.Time
}

// ClientConfig mengatur environment dan dependensi klien Mayar V2.
type ClientConfig struct {
	APIKey     string
	Env        string // "sandbox" | "production"
	BaseURL    string // opsional untuk pengujian mock server
	HTTPClient *http.Client
	Now        func() time.Time
}

// NewClient membuat klien Mayar V2 baru.
func NewClient(cfg ClientConfig) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		if strings.EqualFold(strings.TrimSpace(cfg.Env), "production") {
			base = ProductionBaseURL
		} else {
			base = SandboxBaseURL
		}
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Client{
		apiKey:  strings.TrimSpace(cfg.APIKey),
		baseURL: base,
		http:    hc,
		now:     now,
	}
}

func (c *Client) Configured() bool {
	return c != nil && c.apiKey != ""
}

// claimRateLimit membatasi panggilan keluar ke <= 50 req/menit per API key.
func (c *Client) claimRateLimit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if now.Before(c.blocked) {
		return &APIError{
			StatusCode: http.StatusTooManyRequests,
			Message:    "provider rate limit cooldown active",
			RetryAfter: c.blocked.Sub(now),
		}
	}
	cutoff := now.Add(-time.Minute)
	kept := c.history[:0]
	for _, ts := range c.history {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	c.history = kept
	if len(c.history) >= RateLimitPerMinute {
		wait := c.history[0].Add(time.Minute).Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return &APIError{
			StatusCode: http.StatusTooManyRequests,
			Message:    "local rate limit budget exhausted",
			RetryAfter: wait,
		}
	}
	c.history = append(c.history, now)
	return nil
}

type envelope struct {
	StatusCode int             `json:"statusCode"`
	Messages   string          `json:"messages"`
	Message    string          `json:"message"`
	Data       json.RawMessage `json:"data"`
}

func (e envelope) msg(fallback string) string {
	if s := strings.TrimSpace(e.Messages); s != "" {
		return s
	}
	if s := strings.TrimSpace(e.Message); s != "" {
		return s
	}
	return fallback
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	if err := c.claimRateLimit(); err != nil {
		return err
	}

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("billing: gagal menghubungi Mayar: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("billing: gagal membaca respons Mayar: %w", err)
	}

	var env envelope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return fmt.Errorf("billing: respons Mayar bukan JSON valid: %w", err)
			}
		}
	}
	statusCode := env.StatusCode
	if statusCode == 0 {
		statusCode = resp.StatusCode
	}
	if resp.StatusCode >= 400 || statusCode >= 400 {
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		if resp.StatusCode == http.StatusTooManyRequests && retryAfter > 0 && !strings.Contains(strings.ToLower(env.msg("")), "duplicate") {
			c.mu.Lock()
			c.blocked = c.now().Add(retryAfter)
			c.mu.Unlock()
		}
		return &APIError{
			StatusCode: statusCode,
			Message:    env.msg(fmt.Sprintf("HTTP %d", resp.StatusCode)),
			RetryAfter: retryAfter,
		}
	}
	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("billing: gagal decode data Mayar: %w", err)
		}
	}
	return nil
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if secs, err := strconv.Atoi(s); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(s); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

// ProviderPaymentChannelsResponse adalah data dari GET /hl/v2/payment-channels.
type ProviderPaymentChannelsResponse struct {
	IsAdminFeeBorneByCustomer   *bool `json:"isAdminFeeBorneByCustomer"`
	IsChannelFeeBorneByCustomer *bool `json:"isChannelFeeBorneByCustomer"`
	Config                      []struct {
		Name   string  `json:"name"`
		Status bool    `json:"status"`
		Img    string  `json:"img"`
		Type   string  `json:"type"`
		Code   *string `json:"code"`
	} `json:"config"`
}

func (c *Client) GetPaymentChannels(ctx context.Context) (*ProviderPaymentChannelsResponse, error) {
	var out ProviderPaymentChannelsResponse
	if err := c.do(ctx, http.MethodGet, "/payment-channels", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InvoiceItem adalah satu item pada POST /hl/v2/invoices/create.
type InvoiceItem struct {
	Quantity    int    `json:"quantity"`
	Rate        int64  `json:"rate"`
	Description string `json:"description"`
}

// CreateInvoiceRequest adalah body resmi POST /hl/v2/invoices/create.
type CreateInvoiceRequest struct {
	Name          string         `json:"name"`
	Email         string         `json:"email"`
	Mobile        string         `json:"mobile"`
	Description   string         `json:"description,omitempty"`
	ExpiredAt     string         `json:"expiredAt,omitempty"`
	Items         []InvoiceItem  `json:"items"`
	PaymentMethod string         `json:"paymentMethod,omitempty"`
	Cashtag       string         `json:"cashtag,omitempty"`
	ExtraData     map[string]any `json:"extraData,omitempty"`
}

// CreateInvoiceResponse adalah data dari POST /hl/v2/invoices/create.
// PaymentDetail diperlakukan sebagai raw opsional karena tidak didefinisikan di dokumen V2.
type CreateInvoiceResponse struct {
	ID            string          `json:"id"`
	TransactionID string          `json:"transactionId"`
	Link          string          `json:"link"`
	ExpiredAt     int64           `json:"expiredAt"`
	PaymentDetail json.RawMessage `json:"paymentDetail"`
}

func (c *Client) CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (*CreateInvoiceResponse, error) {
	var out CreateInvoiceResponse
	if err := c.do(ctx, http.MethodPost, "/invoices/create", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreatePaymentRequestBody adalah body resmi POST /hl/v2/payments/create.
// Sengaja tidak menyertakan redirectUrl agar tidak ditolak 400 bila tidak didukung.
type CreatePaymentRequestBody struct {
	Name          string         `json:"name"`
	Amount        int64          `json:"amount"`
	Email         string         `json:"email,omitempty"`
	Mobile        string         `json:"mobile,omitempty"`
	Description   string         `json:"description,omitempty"`
	Notes         string         `json:"notes,omitempty"`
	ExpiredAt     string         `json:"expiredAt,omitempty"`
	PaymentMethod string         `json:"paymentMethod,omitempty"`
	Cashtag       string         `json:"cashtag,omitempty"`
	ExtraData     map[string]any `json:"extraData,omitempty"`
}

// CreatePaymentRequestResponse adalah data dari POST /hl/v2/payments/create.
type CreatePaymentRequestResponse struct {
	ID            string          `json:"id"`
	TransactionID string          `json:"transactionId"`
	Link          string          `json:"link"`
	ExpiredAt     int64           `json:"expiredAt"`
	PaymentDetail json.RawMessage `json:"paymentDetail"`
}

func (c *Client) CreatePaymentRequest(ctx context.Context, req CreatePaymentRequestBody) (*CreatePaymentRequestResponse, error) {
	var out CreatePaymentRequestResponse
	if err := c.do(ctx, http.MethodPost, "/payments/create", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TransactionDetail adalah data resmi GET /hl/v2/transactions/{id}.
type TransactionDetail struct {
	ID             string `json:"id"`
	Amount         int64  `json:"amount"`
	Status         string `json:"status"`
	PaymentMethod  string `json:"paymentMethod"`
	InvoiceCode    string `json:"invoiceCode"`
	ExpirationDate int64  `json:"expirationDate"`
}

func (c *Client) GetTransaction(ctx context.Context, transactionID string) (*TransactionDetail, error) {
	var out TransactionDetail
	if err := c.do(ctx, http.MethodGet, "/transactions/"+transactionID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// InvoiceDetail adalah data resmi GET /hl/v2/invoices/{id}.
type InvoiceDetail struct {
	ID            string `json:"id"`
	Amount        int64  `json:"amount"`
	Status        string `json:"status"`
	TransactionID string `json:"transactionId"`
	PaymentURL    string `json:"paymentUrl"`
	ExpiredAt     int64  `json:"expiredAt"`
}

func (c *Client) GetInvoice(ctx context.Context, invoiceID string) (*InvoiceDetail, error) {
	var out InvoiceDetail
	if err := c.do(ctx, http.MethodGet, "/invoices/"+invoiceID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
