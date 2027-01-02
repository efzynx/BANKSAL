package console_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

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
		FreePlan *struct {
			Slug            string `json:"slug"`
			Name            string `json:"name"`
			VaultQuotaGB    int    `json:"vault_quota_gb"`
			DailyTrackQuota int    `json:"daily_track_quota"`
			CanStream       bool   `json:"can_stream"`
			CanDownload     bool   `json:"can_download"`
			BYOEnabled      bool   `json:"byo_enabled"`
		} `json:"free_plan"`
		Plans []struct {
			Slug            string `json:"slug"`
			DailyTrackQuota int    `json:"daily_track_quota"`
		} `json:"plans"`
	}
	if err := json.Unmarshal([]byte(body), &plansDoc); err != nil {
		t.Fatalf("decode plans: %v", err)
	}
	if plansDoc.FreePlan == nil {
		t.Fatalf("free_plan nil, want default non-purchasable tier: %s", body)
	}
	if plansDoc.FreePlan.Slug != "free" || plansDoc.FreePlan.VaultQuotaGB != store.DefaultSettings.TierFreeVaultQuotaGB || plansDoc.FreePlan.DailyTrackQuota != h.cfg.DailyTracksPerIP || !plansDoc.FreePlan.CanStream || plansDoc.FreePlan.CanDownload || plansDoc.FreePlan.BYOEnabled {
		t.Fatalf("unexpected default free_plan = %+v", plansDoc.FreePlan)
	}
	for _, pl := range plansDoc.Plans {
		if pl.Slug == "free" {
			t.Fatalf("non-purchasable free tier should not duplicate in plans: %+v", plansDoc.Plans)
		}
		if pl.Slug == "pro" && pl.DailyTrackQuota != h.cfg.DailyTracksPerIP {
			t.Fatalf("pro daily_track_quota = %d, want %d", pl.DailyTrackQuota, h.cfg.DailyTracksPerIP)
		}
		if pl.Slug == "premium" && pl.DailyTrackQuota != 0 {
			t.Fatalf("premium daily_track_quota = %d, want 0 (exempt)", pl.DailyTrackQuota)
		}
	}

	// Ubah kuota tier Free lewat admin dan pastikan /api/v1/billing/plans langsung merefleksikannya.
	if _, err := store.UpdateTier(h.db, "free", store.TierInput{
		Name: "Free", BadgeColor: "neutral", SortOrder: 10, IsDefault: true,
		CanStream: true, CanDownload: false, VaultQuotaGB: 2, KeyDays: 7,
		Description: "Default starter tier.",
	}); err != nil {
		t.Fatalf("update free tier: %v", err)
	}
	_, bodyUpdated := owner.do(http.MethodGet, "/api/v1/billing/plans", nil, nil)
	var updatedDoc struct {
		FreePlan *struct {
			VaultQuotaGB int    `json:"vault_quota_gb"`
			Description  string `json:"description"`
		} `json:"free_plan"`
	}
	if err := json.Unmarshal([]byte(bodyUpdated), &updatedDoc); err != nil {
		t.Fatalf("decode updated plans: %v", err)
	}
	if updatedDoc.FreePlan == nil || updatedDoc.FreePlan.VaultQuotaGB != 2 || updatedDoc.FreePlan.Description != "Default starter tier." {
		t.Fatalf("updated free_plan = %+v, want 2 GB + description", updatedDoc.FreePlan)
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

	// Validasi konfigurasi add-on BYO R2 sekali bayar di admin billing config + plans API.
	badBYOResp, badBYOBody := owner2.do(http.MethodPut, "/api/v1/admin/billing/config",
		map[string]any{"byo_enabled": true, "byo_price_idr": 0}, owner2.csrfHeader())
	if badBYOResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("BYO enabled harga 0 = %d %s, mau 400", badBYOResp.StatusCode, badBYOBody)
	}
	okBYOResp, okBYOBody := owner2.do(http.MethodPut, "/api/v1/admin/billing/config",
		map[string]any{"byo_enabled": true, "byo_price_idr": 149_000}, owner2.csrfHeader())
	if okBYOResp.StatusCode != http.StatusOK || !strings.Contains(okBYOBody, `"byo_enabled":true`) || !strings.Contains(okBYOBody, `"byo_price_idr":149000`) {
		t.Fatalf("valid BYO config = %d %s", okBYOResp.StatusCode, okBYOBody)
	}
	plansBYOResp, plansBYOBody := owner2.do(http.MethodGet, "/api/v1/billing/plans", nil, nil)
	if plansBYOResp.StatusCode != http.StatusOK || !strings.Contains(plansBYOBody, `"price_idr":149000`) || !strings.Contains(plansBYOBody, `"billing_period":"once"`) {
		t.Fatalf("plans byo_addon = %d %s", plansBYOResp.StatusCode, plansBYOBody)
	}
}

func TestAPIBillingBYOOneTimeCheckoutAndSubscriptionStatus(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/payment-channels":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"config":[{"name":"QRIS","status":true,"type":"qris","code":"QRIS"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/invoices/create":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"inv-byo","transactionId":"tx-byo","link":"https://sandbox.myr.id/invoices/inv-byo","expiredAt":1900000000000}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/transactions/tx-byo":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"tx-byo","amount":149000,"status":"paid"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock.Close()

	db, err := store.Open(t.TempDir() + "/byo_bill.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled: true,
		BYOEnabled:   true,
		BYOPriceIDR:  149_000,
	}); err != nil {
		t.Fatalf("save billing config: %v", err)
	}

	uA, err := store.CreateUser(db, store.CreateUserInput{Username: "byobuyer", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	_ = store.UpdateUserProfile(db, uA.ID, "BYO Buyer", "", "byo@example.com")
	_, plainA, _ := store.CreateAPIToken(db, uA.ID, "Desktop", "player")

	billSvc := billing.NewService(billing.ServiceConfig{
		DB:     db,
		Client: billing.NewClient(billing.ClientConfig{APIKey: "k", BaseURL: mock.URL}),
	})
	ts := httptest.NewServer(console.NewWithOptions(db, nil, console.Options{Billing: billSvc}))
	defer ts.Close()

	// Checkout BYO one-time harus memakai harga server (149000), bukan nominal dari klien (1000).
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/billing/checkout",
		strings.NewReader(`{"kind":"byo_unlock","amount_idr":1000,"channel_code":"qris","mobile":"081234567890"}`))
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
	if res.StatusCode != http.StatusCreated || chk.Order.AmountIDR != 149_000 || chk.Order.Kind != store.BillingKindBYOUnlock {
		t.Fatalf("checkout BYO = %d %+v", res.StatusCode, chk)
	}

	// Poll order -> settle -> byo_purchased & byo_permanent aktif di /billing/subscription.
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
		t.Fatalf("poll BYO = %d %+v", resPoll.StatusCode, polled)
	}

	reqSub, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/billing/subscription", nil)
	reqSub.Header.Set("Authorization", "Bearer "+plainA)
	resSub, err := http.DefaultClient.Do(reqSub)
	if err != nil {
		t.Fatalf("sub req: %v", err)
	}
	var subDoc struct {
		BYOActive      bool   `json:"byo_active"`
		BYOPurchased   bool   `json:"byo_purchased"`
		BYOPurchasedAt int64  `json:"byo_purchased_at"`
		BYOPermanent   bool   `json:"byo_permanent"`
		BYOSource      string `json:"byo_source"`
	}
	_ = json.NewDecoder(resSub.Body).Decode(&subDoc)
	_ = resSub.Body.Close()
	if resSub.StatusCode != http.StatusOK || !subDoc.BYOActive || !subDoc.BYOPurchased || subDoc.BYOPurchasedAt <= 0 || !subDoc.BYOPermanent || subDoc.BYOSource != "lifetime" {
		t.Fatalf("subscription BYO status = %d %+v", resSub.StatusCode, subDoc)
	}
}

func TestAPIAdminQuotaPatchPreservesRevokedAndTemporaryBYO(t *testing.T) {
	h := newHarness(t)
	owner := newAPIClient(t, h)
	owner.login(testOwnerUsername, testAdminPassword)

	_, err := store.UpdateTier(h.db, "pro", store.TierInput{
		Name: "Pro", BadgeColor: "blue", SortOrder: 20, CanStream: true, CanDownload: true,
		BYOEnabled: true, VaultQuotaGB: 10, KeyDays: 30, PriceMonthlyIDR: 30_000, PriceYearlyIDR: 300_000, IsPurchasable: true,
	})
	if err != nil {
		t.Fatalf("update pro tier: %v", err)
	}
	_, err = store.UpdateTier(h.db, "premium", store.TierInput{
		Name: "Premium", BadgeColor: "gold", SortOrder: 30, CanStream: true, CanDownload: true,
		BYOEnabled: true, VaultQuotaGB: 30, KeyDays: 30, PriceMonthlyIDR: 60_000, PriceYearlyIDR: 600_000, IsPurchasable: true,
	})
	if err != nil {
		t.Fatalf("update premium tier: %v", err)
	}
	u1, err := store.CreateUser(h.db, store.CreateUserInput{Username: "revokeduser", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create u1: %v", err)
	}
	// 1. Naikkan ke pro (BYO aktif), lalu cabut BYO secara eksplisit.
	resp, body := owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(u1.ID, 10)+"/quota",
		map[string]any{"tier": "pro"}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upgrade pro = %d %s", resp.StatusCode, body)
	}
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(u1.ID, 10)+"/quota",
		map[string]any{"tier": "pro", "byo_storage_enabled": false}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke byo = %d %s", resp.StatusCode, body)
	}
	// Simpan ulang tier yang sama (tanpa byo_storage_enabled) maupun pindah ke premium (juga BYO-enabled)
	// tidak boleh menghidupkan kembali BYO yang sudah dicabut.
	for _, tier := range []string{"pro", "premium"} {
		resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(u1.ID, 10)+"/quota",
			map[string]any{"tier": tier}, owner.csrfHeader())
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tier save %s = %d %s", tier, resp.StatusCode, body)
		}
		var doc struct {
			User struct {
				BYOActive         bool `json:"byo_active"`
				BYOStorageEnabled bool `json:"byo_storage_enabled"`
			} `json:"user"`
		}
		_ = json.Unmarshal([]byte(body), &doc)
		if doc.User.BYOActive || doc.User.BYOStorageEnabled {
			t.Fatalf("BYO yang dicabut aktif kembali setelah simpan tier %s: %+v", tier, doc.User)
		}
	}

	// 2. User dengan grant BYO manual berbatas waktu (byo_expires_at di masa depan):
	// simpan tier-only maupun eksplisit byo_storage_enabled=true tanpa clear_byo_expiry harus mempertahankan expiry.
	u2, err := store.CreateUser(h.db, store.CreateUserInput{Username: "trialbyo", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create u2: %v", err)
	}
	futureExp := time.Now().Unix() + 7*86400
	resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(u2.ID, 10)+"/quota",
		map[string]any{"byo_storage_enabled": true, "byo_expires_at": futureExp}, owner.csrfHeader())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set trial byo = %d %s", resp.StatusCode, body)
	}
	for _, payload := range []map[string]any{
		{"tier": "free"},
		{"tier": "pro"},
		{"tier": "pro", "byo_storage_enabled": true},
	} {
		resp, body = owner.do(http.MethodPatch, "/api/v1/users/"+strconv.FormatInt(u2.ID, 10)+"/quota", payload, owner.csrfHeader())
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("patch %+v = %d %s", payload, resp.StatusCode, body)
		}
		var doc struct {
			User struct {
				BYOActive    bool   `json:"byo_active"`
				BYOExpiresAt *int64 `json:"byo_expires_at"`
			} `json:"user"`
		}
		_ = json.Unmarshal([]byte(body), &doc)
		if !doc.User.BYOActive || doc.User.BYOExpiresAt == nil || *doc.User.BYOExpiresAt != futureExp {
			t.Fatalf("grant BYO berbatas waktu berubah menjadi permanen/hilang pada %+v: %+v", payload, doc.User)
		}
	}
}
