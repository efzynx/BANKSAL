package billing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

func TestQRISManualMultiProviderLifecycle(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/payment-channels":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"config":[{"name":"BNI VA","status":true,"type":"va","code":"BNI"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/invoices/create":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"inv-m1","transactionId":"tx-m1","link":"https://sandbox.myr.id/invoices/inv-m1","expiredAt":1900000000000}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/transactions/tx-m1":
			_, _ = w.Write([]byte(`{"statusCode":200,"messages":"success","data":{"id":"tx-m1","amount":30000,"status":"paid"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock.Close()

	db, err := store.Open(t.TempDir() + "/multi.db")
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
	alice, err := store.CreateUser(db, store.CreateUserInput{Username: "alice", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	_ = store.UpdateUserProfile(db, alice.ID, "Alice", "", "alice@example.com")
	bob, err := store.CreateUser(db, store.CreateUserInput{Username: "bob", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	owner, err := store.CreateUser(db, store.CreateUserInput{Username: "boss", Password: "password1234", Role: store.RoleOwner})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}

	now := time.Unix(1_760_000_000, 0)
	svc := NewService(ServiceConfig{
		DB:     db,
		Client: NewClient(ClientConfig{APIKey: "k", BaseURL: mock.URL, Now: func() time.Time { return now }}),
		Now:    func() time.Time { return now },
	})

	staticQR := sampleStaticQRIS(t)
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled:      true,
		QRISManualEnabled: true,
		QRISStaticPayload: staticQR,
		QRISUniqueCode:    true,
		QRISTTLMinutes:    15,
	}); err != nil {
		t.Fatalf("save billing config: %v", err)
	}

	// Keduanya aktif bersamaan: kanal qris_manual + va/bni tampil.
	chans, err := svc.ListChannels(context.Background())
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if len(chans) != 2 || chans[0].Code != "qris_manual" || chans[1].Code != "va/bni" {
		t.Fatalf("unexpected channels: %+v", chans)
	}

	// Alice & Bob checkout QRIS Mandiri -> nominal unik tidak boleh bentrok.
	ordA, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("checkout alice qris: %v", err)
	}
	ordB, err := svc.CreateCheckout(context.Background(), bob, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("checkout bob qris: %v", err)
	}
	if ordA.AmountIDR == ordB.AmountIDR || ordA.UniqueCode == 0 || ordB.UniqueCode == 0 {
		t.Fatalf("kode unik bentrok atau kosong: A=%+v B=%+v", ordA, ordB)
	}
	if ordA.Instrument == nil || ordA.Instrument.MerchantName != "BANKSAL AUDIO" {
		t.Fatalf("metadata merchant hilang: %+v", ordA.Instrument)
	}
	if _, _, err := ParseQRIS(ordA.Instrument.QRString); err != nil {
		t.Fatalf("QR dinamis tidak valid: %v", err)
	}

	// Alice konfirmasi bayar -> awaiting_verification, tier masih free.
	if _, err := svc.ConfirmManualPayment(bob.ID, ordA.ID, "bajak"); err == nil {
		t.Fatal("bob tidak boleh konfirmasi order alice")
	}
	confA, err := svc.ConfirmManualPayment(alice.ID, ordA.ID, "a/n Alice BCA")
	if err != nil || confA.Status != store.BillingStatusAwaitingVerification {
		t.Fatalf("confirm alice gagal: %+v %v", confA, err)
	}
	uAlice, _ := store.UserByID(db, alice.ID)
	if uAlice.Tier != store.TierFree {
		t.Fatalf("tier alice tidak boleh naik sebelum approve, got %s", uAlice.Tier)
	}

	// Majukan waktu > 15 menit: order pending Bob harus expired, awaiting_verification Alice tetap aman.
	now = now.Add(20 * time.Minute)
	svc.RunReconciler(context.Background())
	afterA, _ := store.BillingTransactionByID(db, ordA.ID)
	afterB, _ := store.BillingTransactionByID(db, ordB.ID)
	if afterA.Status != store.BillingStatusAwaitingVerification {
		t.Fatalf("order awaiting_verification tidak boleh expired: %s", afterA.Status)
	}
	if afterB.Status != store.BillingStatusExpired {
		t.Fatalf("order pending lewat TTL harus expired: %s", afterB.Status)
	}

	// Owner menyetujui Alice (dua kali untuk menguji idempotensi).
	app1, err := svc.ApproveManualOrder(ordA.ID, owner.ID)
	if err != nil || app1.Status != store.BillingStatusPaid {
		t.Fatalf("approve alice gagal: %+v %v", app1, err)
	}
	app2, err := svc.ApproveManualOrder(ordA.ID, owner.ID)
	if err != nil || app2.Status != store.BillingStatusPaid || app2.PeriodEnd != app1.PeriodEnd {
		t.Fatalf("approve kedua harus idempoten: %+v %+v %v", app1, app2, err)
	}
	uAlice, _ = store.UserByID(db, alice.ID)
	if uAlice.Tier != store.Tier("pro") {
		t.Fatalf("tier alice seharusnya pro, got %s", uAlice.Tier)
	}

	// Alice buat order Mayar lalu admin mematikan Mayar -> order lama tetap harus bisa di-poll/settle!
	ordM, err := svc.CreateCheckout(context.Background(), uAlice, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: "va/bni", Mobile: "081234567890", Email: "alice@example.com",
	})
	if err != nil {
		t.Fatalf("checkout mayar: %v", err)
	}
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled:      false,
		QRISManualEnabled: true,
		QRISStaticPayload: staticQR,
		QRISUniqueCode:    true,
		QRISTTLMinutes:    15,
	}); err != nil {
		t.Fatalf("disable mayar: %v", err)
	}
	if _, err := svc.CreateCheckout(context.Background(), bob, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: "va/bni", Mobile: "081234567890",
	}); err == nil {
		t.Fatal("checkout Mayar baru harus ditolak saat Mayar dimatikan")
	}
	polledM, err := svc.PollOrder(context.Background(), alice.ID, ordM.ID)
	if err != nil || polledM.Status != store.BillingStatusPaid {
		t.Fatalf("order Mayar lama tetap harus terselesaikan saat Mayar dimatikan: %+v %v", polledM, err)
	}

	// Test reject order QRIS Mandiri.
	ordC, err := svc.CreateCheckout(context.Background(), bob, CheckoutRequest{
		Kind: store.BillingKindDonation, AmountIDR: 20_000,
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("checkout bob donation: %v", err)
	}
	rej, err := svc.RejectManualOrder(ordC.ID, owner.ID, "mutasi tidak ada")
	if err != nil || rej.Status != store.BillingStatusCancelled {
		t.Fatalf("reject gagal: %+v %v", rej, err)
	}
}
