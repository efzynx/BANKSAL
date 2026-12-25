package console_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/efzynx/banksal/internal/billing"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/store"
)

func TestAPIBillingEndpointsAndIsolation(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/payment-channels":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"config":[{"name":"QRIS","status":true,"type":"qris","code":"QRIS"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/invoices/create":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"inv-a","transactionId":"tx-a","link":"https://sandbox.myr.id/invoices/inv-a","expiredAt":1900000000000}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/transactions/tx-a":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"tx-a","amount":30000,"status":"paid"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock.Close()

	h := newHarness(t)
	// Cek endpoint dengan billing disabled dulu.
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)
	_, _ = store.UpdateTier(h.db, "pro", store.TierInput{
		Name: "Pro", BadgeColor: "blue", SortOrder: 20, CanStream: true, CanDownload: true,
		ExemptStreamQuota: false, VaultQuotaGB: 10, KeyDays: 30, PriceMonthlyIDR: 10_000, PriceYearlyIDR: 100_000, IsPurchasable: true,
	})
	_, _ = store.UpdateTier(h.db, "premium", store.TierInput{
		Name: "Premium", BadgeColor: "amber", SortOrder: 30, CanStream: true, CanDownload: true,
		ExemptStreamQuota: true, VaultQuotaGB: 30, KeyDays: 30, PriceMonthlyIDR: 25_000, PriceYearlyIDR: 250_000, IsPurchasable: true,
	})
	resp, body := owner.do(http.MethodGet, "/api/v1/billing/plans", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"billing_enabled":false`) {
		t.Fatalf("plans disabled = %d %s", resp.StatusCode, body)
	}
	var plansDoc struct {
		Plans []struct {
			Slug            string `json:"slug"`
			DailyTrackQuota int    `json:"daily_track_quota"`
		} `json:"plans"`
	}
	if err := json.Unmarshal([]byte(body), &plansDoc); err != nil {
		t.Fatalf("decode plans: %v", err)
	}
	for _, pl := range plansDoc.Plans {
		if pl.Slug == "pro" && pl.DailyTrackQuota != h.cfg.DailyTracksPerIP {
			t.Fatalf("pro daily_track_quota = %d, want %d", pl.DailyTrackQuota, h.cfg.DailyTracksPerIP)
		}
		if pl.Slug == "premium" && pl.DailyTrackQuota != 0 {
			t.Fatalf("premium daily_track_quota = %d, want 0 (exempt)", pl.DailyTrackQuota)
		}
	}

	// Buat harness terpisah dengan mock Mayar aktif.
	db, err := store.Open(t.TempDir() + "/bill.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_, err = store.UpdateTier(db, "pro", store.TierInput{
		Name: "Pro", BadgeColor: "blue", SortOrder: 20, CanStream: true, CanDownload: true,
		VaultQuotaGB: 10, KeyDays: 30, PriceMonthlyIDR: 30_000, PriceYearlyIDR: 300_000, IsPurchasable: true,
	})
	if err != nil {
		t.Fatalf("update tier: %v", err)
	}
	uA, err := store.CreateUser(db, store.CreateUserInput{Username: "alice", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	_ = store.UpdateUserProfile(db, uA.ID, "Alice", "", "alice@example.com")
	uB, err := store.CreateUser(db, store.CreateUserInput{Username: "bob", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	tokA, plainA, _ := store.CreateAPIToken(db, uA.ID, "Desktop A", "player")
	_, plainB, _ := store.CreateAPIToken(db, uB.ID, "Desktop B", "player")
	_ = tokA

	billSvc := billing.NewService(billing.ServiceConfig{
		DB:     db,
		Client: billing.NewClient(billing.ClientConfig{APIKey: "k", BaseURL: mock.URL}),
	})
	handler := console.NewWithOptions(db, nil, console.Options{Billing: billSvc})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	// Alice checkout via Bearer token (dipakai desktop & mobile).
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/billing/checkout",
		strings.NewReader(`{"kind":"subscription","tier_slug":"pro","billing_period":"monthly","channel_code":"qris","mobile":"081234567890"}`))
	req.Header.Set("Authorization", "Bearer "+plainA)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("checkout req: %v", err)
	}
	var chk struct {
		Order billing.OrderView `json:"order"`
	}
	_ = json.NewDecoder(res.Body).Decode(&chk)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated || chk.Order.PaymentLink == "" {
		t.Fatalf("checkout = %d %+v", res.StatusCode, chk)
	}

	// Bob tidak boleh membaca order Alice.
	reqB, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/billing/orders/"+chk.Order.ID, nil)
	reqB.Header.Set("Authorization", "Bearer "+plainB)
	resB, err := http.DefaultClient.Do(reqB)
	if err != nil {
		t.Fatalf("order B req: %v", err)
	}
	_ = resB.Body.Close()
	if resB.StatusCode != http.StatusNotFound {
		t.Fatalf("bob GET alice order = %d, mau 404", resB.StatusCode)
	}

	// Alice poll order -> settle menjadi paid -> tier Alice naik ke pro.
	reqPoll, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/billing/orders/"+chk.Order.ID, nil)
	reqPoll.Header.Set("Authorization", "Bearer "+plainA)
	resPoll, err := http.DefaultClient.Do(reqPoll)
	if err != nil {
		t.Fatalf("poll req: %v", err)
	}
	var polled struct {
		Order billing.OrderView `json:"order"`
	}
	_ = json.NewDecoder(resPoll.Body).Decode(&polled)
	_ = resPoll.Body.Close()
	if resPoll.StatusCode != http.StatusOK || polled.Order.Status != store.BillingStatusPaid {
		t.Fatalf("poll = %d %+v", resPoll.StatusCode, polled)
	}

	// Member tidak boleh akses admin billing transactions.
	reqAdm, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/admin/billing/transactions", nil)
	reqAdm.Header.Set("Authorization", "Bearer "+plainA)
	resAdm, err := http.DefaultClient.Do(reqAdm)
	if err != nil {
		t.Fatalf("admin req: %v", err)
	}
	_ = resAdm.Body.Close()
	if resAdm.StatusCode != http.StatusForbidden {
		t.Fatalf("member GET admin billing = %d, mau 403", resAdm.StatusCode)
	}

	// Uji alur konfigurasi QRIS Mandiri + penolakan payload tidak valid + review owner.
	owner2 := newAPIClient(t, h)
	owner2.login(testOwnerUsername, testAdminPassword)
	badCfgResp, badCfgBody := owner2.do(http.MethodPut, "/api/v1/admin/billing/config",
		map[string]any{"qris_manual_enabled": true, "qris_static_payload": "invalid-qr"}, owner2.csrfHeader())
	if badCfgResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad QRIS config = %d %s, mau 400", badCfgResp.StatusCode, badCfgBody)
	}
	merchant := "0014ID.CO.QRIS.WWW01189360091800000000010303UMI"
	var validQRBody strings.Builder
	validQRBody.WriteString("0002010102112647")
	validQRBody.WriteString(merchant)
	validQRBody.WriteString("5204541153033605802ID5913BANKSAL AUDIO6007JAKARTA6304")
	validQR := validQRBody.String() + billing.CRC16CCITT(validQRBody.String())
	okCfgResp, okCfgBody := owner2.do(http.MethodPut, "/api/v1/admin/billing/config",
		map[string]any{"qris_manual_enabled": true, "qris_static_payload": validQR, "qris_unique_code": true, "qris_ttl_minutes": 15}, owner2.csrfHeader())
	if okCfgResp.StatusCode != http.StatusOK || !strings.Contains(okCfgBody, `"BANKSAL AUDIO"`) {
		t.Fatalf("valid QRIS config = %d %s", okCfgResp.StatusCode, okCfgBody)
	}
	// Member tidak boleh akses PUT admin billing config.
	reqCfgM, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/admin/billing/config", strings.NewReader(`{"qris_manual_enabled":false}`))
	reqCfgM.Header.Set("Authorization", "Bearer "+plainA)
	reqCfgM.Header.Set("Content-Type", "application/json")
	resCfgM, err := http.DefaultClient.Do(reqCfgM)
	if err != nil {
		t.Fatalf("member config req: %v", err)
	}
	_ = resCfgM.Body.Close()
	if resCfgM.StatusCode != http.StatusForbidden {
		t.Fatalf("member PUT billing config = %d, mau 403", resCfgM.StatusCode)
	}
}
