package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

func openBillingTestDB(t *testing.T) (*sql.DB, *store.User, *store.User) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "billing.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	member, err := store.CreateUser(db, store.CreateUserInput{
		Username: "buyer1",
		Password: "password1234",
		Role:     store.RoleMember,
	})
	if err != nil {
		t.Fatalf("CreateUser member: %v", err)
	}
	if err := store.UpdateUserProfile(db, member.ID, "Buyer One", "", "buyer1@example.com"); err != nil {
		t.Fatalf("UpdateUserProfile: %v", err)
	}
	member, _ = store.UserByID(db, member.ID)

	owner, err := store.CreateUser(db, store.CreateUserInput{
		Username: "owner1",
		Password: "password1234",
		Role:     store.RoleOwner,
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}

	// Aktifkan tier pro untuk dijual.
	_, err = store.UpdateTier(db, "pro", store.TierInput{
		Name:            "Pro",
		BadgeColor:      "blue",
		SortOrder:       20,
		CanStream:       true,
		CanDownload:     true,
		BYOEnabled:      true,
		VaultQuotaGB:    10,
		KeyDays:         30,
		DailyTracks:     40,
		DailyMB:         4096,
		Slots:           2,
		PriceMonthlyIDR: 25_000,
		PriceYearlyIDR:  250_000,
		IsPurchasable:   true,
		Description:     "Paket Pro bulanan/tahunan",
	})
	if err != nil {
		t.Fatalf("UpdateTier pro: %v", err)
	}
	return db, member, owner
}

func TestParsePaymentDetailFailClosed(t *testing.T) {
	// Bentuk tak dikenal -> nil (UI akan fallback ke data.link).
	if got := ParsePaymentDetail(json.RawMessage(`{"unexpected":123}`), "qris"); got != nil {
		t.Fatalf("expected nil for unknown shape, got %+v", got)
	}
	if got := ParsePaymentDetail(json.RawMessage(`not-json`), "va/bni"); got != nil {
		t.Fatalf("expected nil for malformed json, got %+v", got)
	}

	// QRIS valid.
	qris := ParsePaymentDetail(json.RawMessage(`{"qrString":"000201010212","expiredAt":1800000000}`), "qris")
	if qris == nil || qris.Kind != "qris" || qris.QRString != "000201010212" || qris.ExpiresAtMs != 1800000000000 {
		t.Fatalf("unexpected qris parse: %+v", qris)
	}

	// VA valid.
	va := ParsePaymentDetail(json.RawMessage(`{"vaNumber":"880812345678"}`), "va/mandiri")
	if va == nil || va.Kind != "va" || va.BankCode != "MANDIRI" || va.VANumber != "880812345678" {
		t.Fatalf("unexpected va parse: %+v", va)
	}

	// E-wallet menolak skema javascript: dan mengizinkan https:/gopay:.
	if bad := ParsePaymentDetail(json.RawMessage(`{"redirectUrl":"javascript:alert(1)"}`), "ewallet/gopay"); bad != nil {
		t.Fatalf("javascript scheme must be rejected, got %+v", bad)
	}
	okWallet := ParsePaymentDetail(json.RawMessage(`{"deeplink":"gopay://pay?id=123"}`), "ewallet/gopay")
	if okWallet == nil || okWallet.ActionURL != "gopay://pay?id=123" {
		t.Fatalf("expected valid gopay deeplink, got %+v", okWallet)
	}
}

func TestCheckoutSettleWebhookAndGraceSweep(t *testing.T) {
	db, member, _ := openBillingTestDB(t)

	var (
		mu        sync.Mutex
		txStatus        = "unpaid"
		txAmount  int64 = 25_000
		createCnt       = 0
		sawRedir        = false
		curTxID         = "tx-mayar-1"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"statusCode":401,"messages":"Unauthorized"}`))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/payment-channels":
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"messages": "success",
				"data": {
					"config": [
						{"name": "QRIS", "status": true, "type": "qris", "code": "QRIS"},
						{"name": "Bank Mandiri", "status": true, "type": "va", "code": "MANDIRI"},
						{"name": "OVO Disabled", "status": false, "type": "ewallet", "code": "OVO"}
					]
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/invoices/create":
			createCnt++
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"messages": "success",
				"data": {
					"id": "inv-1",
					"transactionId": "` + curTxID + `",
					"link": "https://sandbox.myr.id/invoices/inv-1",
					"expiredAt": 1900000000000,
					"paymentDetail": {"qrString": "000201QRIS"}
				}
			}`))
		case r.Method == http.MethodPost && r.URL.Path == "/payments/create":
			var raw map[string]any
			_ = json.NewDecoder(r.Body).Decode(&raw)
			if _, exists := raw["redirectUrl"]; exists {
				sawRedir = true
			}
			createCnt++
			curTxID = "tx-donasi-1"
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"messages": "success",
				"data": {
					"id": "req-1",
					"transactionId": "tx-donasi-1",
					"link": "https://sandbox.myr.id/pl/req-1"
				}
			}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/transactions/"):
			id := strings.TrimPrefix(r.URL.Path, "/transactions/")
			amt := txAmount
			if id == "tx-donasi-1" {
				amt = 50_000
			}
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"messages": "success",
				"data": {
					"id": "` + id + `",
					"amount": ` + jsonNumber(amt) + `,
					"status": "` + txStatus + `"
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	now := time.Unix(1_750_000_000, 0)
	svc := NewService(ServiceConfig{
		DB: db,
		Client: NewClient(ClientConfig{
			APIKey:  "test-secret-key",
			BaseURL: srv.URL,
			Now:     func() time.Time { return now },
		}),
		WebhookSecret: "wh-secret-123",
		Now:           func() time.Time { return now },
	})

	// 1. Checkout subscription + reuse saat kanal & produk sama.
	ord1, err := svc.CreateCheckout(context.Background(), member, CheckoutRequest{
		Kind:          "subscription",
		TierSlug:      "pro",
		BillingPeriod: "monthly",
		ChannelCode:   "qris",
		Mobile:        "081234567890",
	})
	if err != nil {
		t.Fatalf("CreateCheckout sub: %v", err)
	}
	if ord1.AmountIDR != 25_000 || ord1.Instrument == nil || ord1.Instrument.QRString != "000201QRIS" {
		t.Fatalf("unexpected ord1: %+v", ord1)
	}
	ordReuse, err := svc.CreateCheckout(context.Background(), member, CheckoutRequest{
		Kind:          "subscription",
		TierSlug:      "pro",
		BillingPeriod: "monthly",
		ChannelCode:   "qris",
		Mobile:        "081234567890",
	})
	if err != nil || !ordReuse.Reused || ordReuse.ID != ord1.ID || createCnt != 1 {
		t.Fatalf("expected order reuse, got reuse=%v id=%s createCnt=%d err=%v", ordReuse.Reused, ordReuse.ID, createCnt, err)
	}

	// 2. Webhook secret salah ditolak.
	if _, err := svc.HandleWebhook(context.Background(), []byte(`{"event":"payment.received"}`), "wrong"); !errors.Is(err, ErrWebhookAuth) {
		t.Fatalf("expected ErrWebhookAuth, got %v", err)
	}

	// 3. Webhook dengan txID tidak dikenal hanya dicatat audit_only (fail-closed).
	outcome, err := svc.HandleWebhook(context.Background(), []byte(`{"event":"payment.received","data":{"transactionId":"unknown-tx","transactionStatus":"paid"}}`), "wh-secret-123")
	if err != nil || outcome != "audit_only" {
		t.Fatalf("unknown webhook = %q %v, mau audit_only", outcome, err)
	}
	uCheck, _ := store.UserByID(db, member.ID)
	if uCheck.Tier != store.TierFree {
		t.Fatalf("user tier tidak boleh berubah oleh webhook tak dikenal: %s", uCheck.Tier)
	}

	// 4. Status provider masih unpaid -> tidak boleh grant akses meski payload webhook bilang paid.
	outcome, err = svc.HandleWebhook(context.Background(), []byte(`{"event":"payment.received","data":{"transactionId":"tx-mayar-1","transactionStatus":"paid"}}`), "wh-secret-123")
	if err != nil || outcome != "checked" {
		t.Fatalf("unpaid provider webhook = %q %v", outcome, err)
	}
	uCheck, _ = store.UserByID(db, member.ID)
	if uCheck.Tier != store.TierFree {
		t.Fatalf("user tier berubah saat provider belum paid!")
	}

	// 5. Nominal tidak cocok -> fail-closed.
	mu.Lock()
	txStatus = "paid"
	txAmount = 10_000
	mu.Unlock()
	if _, err := svc.SettleTransaction(context.Background(), "tx-mayar-1", "poll"); err == nil {
		t.Fatal("nominal tidak cocok harus gagal")
	}

	// 6. Nominal cocok & paid -> grant tier Pro + idempoten saat dipanggil dua kali.
	mu.Lock()
	txAmount = 25_000
	mu.Unlock()
	settled1, err := svc.SettleTransaction(context.Background(), "tx-mayar-1", "webhook")
	if err != nil || settled1.Status != store.BillingStatusPaid {
		t.Fatalf("settle 1 gagal: %v %+v", err, settled1)
	}
	settled2, err := svc.SettleTransaction(context.Background(), "tx-mayar-1", "poll")
	if err != nil || settled2.PeriodEnd != settled1.PeriodEnd {
		t.Fatalf("settle 2 tidak idempoten: %+v vs %+v (err=%v)", settled1, settled2, err)
	}
	uAfter, _ := store.UserByID(db, member.ID)
	if uAfter.Tier != store.TierPro || uAfter.TierSource != "subscription" || uAfter.StorageQuotaBytes != int64(10)<<30 || !uAfter.BYOStorageEnabled {
		t.Fatalf("user setelah fulfillment tak sesuai: %+v", uAfter)
	}

	// 7. Donasi tidak mengirim redirectUrl dan tidak mengubah tier/kuota.
	don, err := svc.CreateCheckout(context.Background(), uAfter, CheckoutRequest{
		Kind:        "donation",
		AmountIDR:   50_000,
		ChannelCode: "va/mandiri",
		Mobile:      "081234567890",
	})
	if err != nil {
		t.Fatalf("CreateCheckout donation: %v", err)
	}
	if sawRedir {
		t.Fatal("POST /payments/create tidak boleh mengirim redirectUrl")
	}
	if _, err := svc.SettleTransaction(context.Background(), don.MayarTransactionID, "webhook"); err != nil {
		t.Fatalf("settle donation: %v", err)
	}
	uDon, _ := store.UserByID(db, member.ID)
	if uDon.Tier != store.TierPro {
		t.Fatalf("donasi tidak boleh mengubah tier: %s", uDon.Tier)
	}

	// 8. Expiry sweep: setelah current_period_end masuk grace, setelah +3 hari turun ke free.
	now = time.Unix(settled1.PeriodEnd+60, 0)
	graced, downgraded, err := svc.RunExpirySweep()
	if err != nil || graced != 1 || downgraded != 0 {
		t.Fatalf("grace sweep = %d/%d err=%v, mau 1/0", graced, downgraded, err)
	}
	now = time.Unix(settled1.PeriodEnd+store.GracePeriodSeconds+60, 0)
	graced, downgraded, err = svc.RunExpirySweep()
	if err != nil || downgraded != 1 {
		t.Fatalf("downgrade sweep = %d/%d err=%v, mau 0/1", graced, downgraded, err)
	}
	uExp, _ := store.UserByID(db, member.ID)
	if uExp.Tier != store.TierFree {
		t.Fatalf("user harus turun ke free setelah grace habis, got %s", uExp.Tier)
	}

	// 9. Akun tier manual tidak ikut diturunkan oleh expiry sweep.
	pro := store.TierPro
	manualSrc := "manual"
	if err := store.UpdateUserQuota(db, member.ID, store.UserQuotaPatch{Tier: &pro, TierSource: &manualSrc}); err != nil {
		t.Fatalf("set manual tier: %v", err)
	}
	_, _ = db.Exec(`UPDATE subscriptions SET status = 'grace', grace_until = ? WHERE user_id = ?`, now.Unix()-10, member.ID)
	_, downgraded, err = svc.RunExpirySweep()
	if err != nil || downgraded != 0 {
		t.Fatalf("manual tier tidak boleh didowngrade: downgraded=%d err=%v", downgraded, err)
	}
	uManual, _ := store.UserByID(db, member.ID)
	if uManual.Tier != store.TierPro {
		t.Fatalf("manual tier berubah: %s", uManual.Tier)
	}
}

func TestWebhookDeliveryLeaseAndRetry(t *testing.T) {
	db, _, _ := openBillingTestDB(t)
	now := int64(1_750_000_000)

	if err := store.ClaimWebhookDelivery(db, "tx-lease", "payment.received", "{}", now, 60); err != nil {
		t.Fatalf("claim 1: %v", err)
	}
	if err := store.ClaimWebhookDelivery(db, "tx-lease", "payment.received", "{}", now+10, 60); !errors.Is(err, store.ErrWebhookLeaseActive) {
		t.Fatalf("expected ErrWebhookLeaseActive, got %v", err)
	}
	// Setelah lease expired, worker baru boleh mengklaim ulang.
	if err := store.ClaimWebhookDelivery(db, "tx-lease", "payment.received", "{}", now+61, 60); err != nil {
		t.Fatalf("reclaim after lease expiry: %v", err)
	}
	// Jika gagal, retry diizinkan sebelum completed.
	if err := store.FailWebhookDelivery(db, "tx-lease", "db timeout", now+65); err != nil {
		t.Fatalf("FailWebhookDelivery: %v", err)
	}
	if err := store.ClaimWebhookDelivery(db, "tx-lease", "payment.received", "{}", now+66, 60); err != nil {
		t.Fatalf("reclaim after failure: %v", err)
	}
	if err := store.CompleteWebhookDelivery(db, "tx-lease", now+70); err != nil {
		t.Fatalf("CompleteWebhookDelivery: %v", err)
	}
	if err := store.ClaimWebhookDelivery(db, "tx-lease", "payment.received", "{}", now+80, 60); !errors.Is(err, store.ErrWebhookAlreadyDone) {
		t.Fatalf("expected ErrWebhookAlreadyDone, got %v", err)
	}
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
