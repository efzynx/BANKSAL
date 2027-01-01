package billing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

	// Majukan waktu > 15 menit namun masih dalam grace window 15 menit:
	// - approve pending biasa harus ditolak (ErrOrderExpired),
	// - Bob masih bisa konfirmasi dalam grace window, atau expired setelah >30 menit.
	now = now.Add(20 * time.Minute)
	if _, err := svc.ApproveManualOrder(ordB.ID, owner.ID, false); !errors.Is(err, store.ErrOrderExpired) {
		t.Fatalf("approve pending lewat deadline harus ditolak tanpa allowExpired, got %v", err)
	}
	svc.RunReconciler(context.Background())
	afterA, _ := store.BillingTransactionByID(db, ordA.ID)
	afterB, _ := store.BillingTransactionByID(db, ordB.ID)
	if afterA.Status != store.BillingStatusAwaitingVerification {
		t.Fatalf("order awaiting_verification tidak boleh expired: %s", afterA.Status)
	}
	if afterB.Status != store.BillingStatusPending {
		t.Fatalf("order pending dalam grace window konfirmasi harus tetap pending: %s", afterB.Status)
	}
	now = now.Add(15 * time.Minute) // total 35 menit (> 15 TTL + 15 grace)
	svc.RunReconciler(context.Background())
	afterB, _ = store.BillingTransactionByID(db, ordB.ID)
	if afterB.Status != store.BillingStatusExpired {
		t.Fatalf("order pending lewat TTL+grace harus expired: %s", afterB.Status)
	}
	if _, err := svc.ConfirmManualPayment(bob.ID, ordB.ID, "telat"); !errors.Is(err, store.ErrOrderExpired) {
		t.Fatalf("konfirmasi lewat grace window harus ErrOrderExpired, got %v", err)
	}

	// Owner menyetujui Alice (dua kali untuk menguji idempotensi).
	app1, err := svc.ApproveManualOrder(ordA.ID, owner.ID, false)
	if err != nil || app1.Status != store.BillingStatusPaid {
		t.Fatalf("approve alice gagal: %+v %v", app1, err)
	}
	app2, err := svc.ApproveManualOrder(ordA.ID, owner.ID, false)
	if err != nil || app2.Status != store.BillingStatusPaid || app2.PeriodEnd != app1.PeriodEnd {
		t.Fatalf("approve kedua harus idempoten: %+v %+v %v", app1, app2, err)
	}
	// Owner tetap bisa menyetujui terlambat order expired bila memang dibayar.
	appB, err := svc.ApproveManualOrder(ordB.ID, owner.ID, true)
	if err != nil || appB.Status != store.BillingStatusPaid {
		t.Fatalf("approve terlambat bob gagal: %+v %v", appB, err)
	}
	uAlice, _ = store.UserByID(db, alice.ID)
	if uAlice.Tier != store.Tier("pro") {
		t.Fatalf("tier alice seharusnya pro, got %s", uAlice.Tier)
	}

	// Test last_error Mayar tidak bocor ke klien.
	masked := ToOrderView(&store.BillingTransaction{
		ID: "ord_x", Provider: store.BillingProviderMayar, Status: store.BillingStatusFailed,
		LastError: "dial tcp https://api.mayar.io secret diagnostics",
	}, false)
	if masked.LastError != "" {
		t.Fatalf("last_error Mayar tidak boleh bocor ke OrderView: %q", masked.LastError)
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

	// Kontensi nominal saat kode unik dimatikan mengembalikan ErrAmountInUse (bukan ErrCheckoutInProgress).
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled:      false,
		QRISManualEnabled: true,
		QRISStaticPayload: staticQR,
		QRISUniqueCode:    false,
		QRISTTLMinutes:    15,
	}); err != nil {
		t.Fatalf("save no-unique config: %v", err)
	}
	ordD, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindDonation, AmountIDR: 25_000, ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("alice donation no-unique: %v", err)
	}
	if _, err := svc.CreateCheckout(context.Background(), bob, CheckoutRequest{
		Kind: store.BillingKindDonation, AmountIDR: 25_000, ChannelCode: store.BillingProviderQRISManual,
	}); !errors.Is(err, store.ErrAmountInUse) {
		t.Fatalf("bob same amount no-unique seharusnya ErrAmountInUse, got %v", err)
	}

	// Satu user hanya boleh memiliki 1 transaksi aktif: Alice tidak bisa buat order baru sebelum batalkan ordD.
	if activeOrd, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindDonation, AmountIDR: 35_000, ChannelCode: store.BillingProviderQRISManual,
	}); !errors.Is(err, store.ErrUserHasActiveOrder) || activeOrd == nil || activeOrd.ID != ordD.ID {
		t.Fatalf("alice seharusnya kena ErrUserHasActiveOrder (%s), got %+v %v", ordD.ID, activeOrd, err)
	}
	if _, err := svc.CancelOrder(bob.ID, ordD.ID); !errors.Is(err, store.ErrBillingOrderNotFound) {
		t.Fatalf("bob tidak boleh membatalkan order alice, got %v", err)
	}
	if cancelled, err := svc.CancelOrder(alice.ID, ordD.ID); err != nil || cancelled.Status != store.BillingStatusCancelled {
		t.Fatalf("cancel pending alice gagal: %+v %v", cancelled, err)
	}

	// Timeout 72 jam melepaskan reservasi awaiting_verification; user juga tak boleh membatalkan order awaiting_verification.
	ordWait, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindDonation, AmountIDR: 35_000, ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("alice donation wait: %v", err)
	}
	if _, err := svc.ConfirmManualPayment(alice.ID, ordWait.ID, "cek"); err != nil {
		t.Fatalf("confirm ordWait: %v", err)
	}
	if _, err := svc.CancelOrder(alice.ID, ordWait.ID); !errors.Is(err, store.ErrCannotCancelOrder) {
		t.Fatalf("order awaiting_verification tidak boleh dibatalkan user, got %v", err)
	}
	now = now.Add(73 * time.Hour)
	svc.RunReconciler(context.Background())
	afterWait, _ := store.BillingTransactionByID(db, ordWait.ID)
	if afterWait.Status != store.BillingStatusExpired {
		t.Fatalf("awaiting_verification > 72 jam seharusnya expired, got %s", afterWait.Status)
	}

	// Upgrade-only rule: Alice (aktif pada tier premium sort 30) tidak bisa downgrade ke pro (sort 20).
	_, err = store.UpdateTier(db, "premium", store.TierInput{
		Name: "Premium", BadgeColor: "gold", SortOrder: 30, CanStream: true, CanDownload: true,
		VaultQuotaGB: 20, KeyDays: 30, PriceMonthlyIDR: 60_000, PriceYearlyIDR: 600_000, IsPurchasable: true,
	})
	if err != nil {
		t.Fatalf("update premium tier: %v", err)
	}
	ordUp, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "premium", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("alice upgrade to premium gagal: %v", err)
	}
	if _, err := svc.ApproveManualOrder(ordUp.ID, owner.ID, false); err != nil {
		t.Fatalf("approve premium gagal: %v", err)
	}
	if _, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: store.BillingProviderQRISManual,
	}); !errors.Is(err, ErrInvalidCheckout) {
		t.Fatalf("downgrade dari premium ke pro seharusnya ditolak ErrInvalidCheckout, got %v", err)
	}

	// Bug #1: UpdateBillingTransactionProvider tidak boleh menghidupkan kembali reservasi 'failed'.
	staleOrd := &store.BillingTransaction{
		ID: "ord_stale_revive", UserID: bob.ID, Provider: store.BillingProviderMayar,
		Kind: store.BillingKindDonation, BillingPeriod: store.BillingPeriodOnce,
		BaseAmountIDR: 15_000, AmountIDR: 15_000, ChannelCode: "va/bni",
		Status: store.BillingStatusFailed, CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	}
	if err := store.CreateBillingTransaction(db, staleOrd); err != nil {
		t.Fatalf("create staleOrd: %v", err)
	}
	if err := store.UpdateBillingTransactionProvider(db, staleOrd.ID, store.BillingStatusPending, "inv-s", "tx-s", "https://example.com", "", 0, 0, now.Unix()); !errors.Is(err, store.ErrBillingOrderNotFound) {
		t.Fatalf("UpdateBillingTransactionProvider pada row failed harus ditolak, got %v", err)
	}

	// Bug #3: CancelOrder menolak order Mayar; order qris_manual cancelled tetap bisa disetujui terlambat via allowExpired=true.
	mayarPending := &store.BillingTransaction{
		ID: "ord_mayar_nocancel", UserID: bob.ID, Provider: store.BillingProviderMayar,
		Kind: store.BillingKindDonation, BillingPeriod: store.BillingPeriodOnce,
		BaseAmountIDR: 30_000, AmountIDR: 30_000, ChannelCode: "va/bni",
		Status: store.BillingStatusPending, MayarTransactionID: "tx-m1",
		CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	}
	// Reset tx-m1 unik dulu pada ordM atau gunakan id terpisah untuk cek reject cancel.
	mayarPending.MayarTransactionID = "tx-m-nocancel"
	if err := store.CreateBillingTransaction(db, mayarPending); err != nil {
		t.Fatalf("create mayarPending: %v", err)
	}
	if _, err := svc.CancelOrder(bob.ID, mayarPending.ID); !errors.Is(err, store.ErrCannotCancelOrder) {
		t.Fatalf("order Mayar tidak boleh dibatalkan manual, got %v", err)
	}
	if appLate, err := svc.ApproveManualOrder(ordC.ID, owner.ID, true); err != nil || appLate.Status != store.BillingStatusPaid {
		t.Fatalf("approve terlambat order QRIS cancelled gagal: %+v %v", appLate, err)
	}

	// RuntimeConfig fail-closed bila DB ditutup.
	_ = db.Close()
	rtClosed := svc.RuntimeConfig()
	if rtClosed.MayarEnabled || rtClosed.QRISManualEnabled {
		t.Fatalf("RuntimeConfig error DB seharusnya fail-closed, got %+v", rtClosed)
	}
}

func TestBYOOneTimeUnlockSurvivesExpiryAndTierUpdates(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/byo.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	clk := func() time.Time { return now }

	owner, err := store.CreateUser(db, store.CreateUserInput{Username: "ownerbyo", Password: "password1234", Role: store.RoleOwner})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	alice, err := store.CreateUser(db, store.CreateUserInput{Username: "alicebyo", Password: "password1234", Role: store.RoleMember})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	_, err = store.UpdateTier(db, "free", store.TierInput{
		Name: "Free", BadgeColor: "neutral", SortOrder: 10, IsDefault: true,
		CanStream: true, CanDownload: false, BYOEnabled: false, VaultQuotaGB: 1, KeyDays: 7,
	})
	if err != nil {
		t.Fatalf("update free tier: %v", err)
	}
	_, err = store.UpdateTier(db, "pro", store.TierInput{
		Name: "Pro", BadgeColor: "blue", SortOrder: 20, CanStream: true, CanDownload: true,
		BYOEnabled: false, VaultQuotaGB: 10, KeyDays: 30, PriceMonthlyIDR: 30_000, PriceYearlyIDR: 300_000, IsPurchasable: true,
	})
	if err != nil {
		t.Fatalf("update pro tier: %v", err)
	}

	staticQR := sampleStaticQRIS(t)
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled:      false,
		QRISManualEnabled: true,
		QRISStaticPayload: staticQR,
		QRISUniqueCode:    false,
		QRISTTLMinutes:    15,
		BYOEnabled:        false,
		BYOPriceIDR:       149_000,
	}); err != nil {
		t.Fatalf("save config disabled: %v", err)
	}

	svc := NewService(ServiceConfig{DB: db, Now: clk})

	// 1. Ditolak saat add-on BYO one-time belum diaktifkan.
	if _, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind: store.BillingKindBYOUnlock, ChannelCode: store.BillingProviderQRISManual,
	}); !errors.Is(err, ErrInvalidCheckout) {
		t.Fatalf("checkout BYO saat nonaktif seharusnya ditolak ErrInvalidCheckout, got %v", err)
	}

	// 2. Aktifkan add-on BYO one-time dan pastikan FormatQRISPurpose memakai tag BYO.
	if err := store.SaveBillingConfig(db, store.BillingRuntimeConfig{
		MayarEnabled:      false,
		QRISManualEnabled: true,
		QRISStaticPayload: staticQR,
		QRISUniqueCode:    false,
		QRISTTLMinutes:    15,
		BYOEnabled:        true,
		BYOPriceIDR:       149_000,
	}); err != nil {
		t.Fatalf("save config enabled: %v", err)
	}
	if got := FormatQRISPurpose(alice.ID, store.BillingKindBYOUnlock, ""); !strings.HasSuffix(got, " BYO") {
		t.Fatalf("FormatQRISPurpose byo_unlock = %q, mau akhiran ' BYO'", got)
	}

	// 3. Checkout BYO memakai harga server (mengabaikan amount_idr klien) lalu disetujui admin.
	ord, err := svc.CreateCheckout(context.Background(), alice, CheckoutRequest{
		Kind:        store.BillingKindBYOUnlock,
		AmountIDR:   500, // harus diabaikan
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("CreateCheckout BYO: %v", err)
	}
	if ord.BaseAmountIDR != 149_000 || ord.AmountIDR != 149_000 || ord.BillingPeriod != store.BillingPeriodOnce || ord.TierSlug != "" {
		t.Fatalf("order BYO tidak sesuai: %+v", ord)
	}
	if _, err := svc.ConfirmManualPayment(alice.ID, ord.ID, "a/n Alice"); err != nil {
		t.Fatalf("ConfirmManualPayment BYO: %v", err)
	}
	approved, err := svc.ApproveManualOrder(ord.ID, owner.ID, false)
	if err != nil || approved.Status != store.BillingStatusPaid {
		t.Fatalf("ApproveManualOrder BYO = %+v %v", approved, err)
	}

	uAfter, err := store.UserByID(db, alice.ID)
	if err != nil {
		t.Fatalf("UserByID alice: %v", err)
	}
	if uAfter.Tier != store.TierFree || uAfter.StorageQuotaBytes != store.DefaultFreeQuotaBytes {
		t.Fatalf("pembelian BYO tidak boleh mengubah tier/kuota Vault: tier=%s quota=%d", uAfter.Tier, uAfter.StorageQuotaBytes)
	}
	if !uAfter.BYOActive(now.Unix()) || !uAfter.BYOStorageEnabled || uAfter.BYOPurchasedAt <= 0 || uAfter.BYOSource(false, now.Unix()) != "lifetime" {
		t.Fatalf("status BYO setelah unlock tidak sesuai: %+v", uAfter)
	}

	// 4. Pembelian kedua ditolak karena sudah permanen.
	if _, err := svc.CreateCheckout(context.Background(), uAfter, CheckoutRequest{
		Kind: store.BillingKindBYOUnlock, ChannelCode: store.BillingProviderQRISManual,
	}); !errors.Is(err, ErrInvalidCheckout) {
		t.Fatalf("pembelian BYO kedua harus ditolak ErrInvalidCheckout, got %v", err)
	}

	// 5. Alice berlangganan Pro (yang byo_enabled=false), lalu kedaluwarsa turun ke Free:
	// akses BYO lifetime miliknya harus TETAP aktif!
	subOrd, err := svc.CreateCheckout(context.Background(), uAfter, CheckoutRequest{
		Kind: store.BillingKindSubscription, TierSlug: "pro", BillingPeriod: store.BillingPeriodMonthly,
		ChannelCode: store.BillingProviderQRISManual,
	})
	if err != nil {
		t.Fatalf("CreateCheckout Pro: %v", err)
	}
	if _, err := svc.ApproveManualOrder(subOrd.ID, owner.ID, false); err != nil {
		t.Fatalf("ApproveManualOrder Pro: %v", err)
	}
	uPro, _ := store.UserByID(db, alice.ID)
	if uPro.Tier != store.TierPro || !uPro.BYOActive(now.Unix()) || uPro.BYOPurchasedAt <= 0 {
		t.Fatalf("BYO lifetime hilang saat naik ke Pro: %+v", uPro)
	}

	// Majukan waktu melewati masa aktif + masa tenggang 3 hari.
	now = now.Add(35 * 24 * time.Hour)
	_, downgraded, err := svc.RunExpirySweep()
	if err != nil || downgraded != 1 {
		t.Fatalf("RunExpirySweep = downgraded=%d err=%v, mau 1", downgraded, err)
	}
	uDowngraded, _ := store.UserByID(db, alice.ID)
	if uDowngraded.Tier != store.TierFree {
		t.Fatalf("tier setelah expired = %s, mau free", uDowngraded.Tier)
	}
	if !uDowngraded.BYOActive(now.Unix()) || !uDowngraded.BYOStorageEnabled || uDowngraded.BYOPurchasedAt <= 0 {
		t.Fatalf("BYO lifetime tidak boleh hilang saat downgrade subscription: %+v", uDowngraded)
	}

	// 6. Admin mengubah tier Free (byo_enabled true -> false) tidak boleh mencabut BYO lifetime.
	_, _ = store.UpdateTier(db, "free", store.TierInput{
		Name: "Free", BadgeColor: "neutral", SortOrder: 10, IsDefault: true,
		CanStream: true, BYOEnabled: true, VaultQuotaGB: 1, KeyDays: 7,
	})
	_, _ = store.UpdateTier(db, "free", store.TierInput{
		Name: "Free", BadgeColor: "neutral", SortOrder: 10, IsDefault: true,
		CanStream: true, BYOEnabled: false, VaultQuotaGB: 1, KeyDays: 7,
	})
	uTierEdit, _ := store.UserByID(db, alice.ID)
	if !uTierEdit.BYOActive(now.Unix()) || uTierEdit.BYOPurchasedAt <= 0 {
		t.Fatalf("BYO lifetime tidak boleh hilang saat admin edit tier: %+v", uTierEdit)
	}

	// 7. Admin mencabut BYO secara eksplisit (mis. pasca refund) mereset byo_purchased_at.
	byoOff := false
	if err := store.UpdateUserQuota(db, alice.ID, store.UserQuotaPatch{BYOStorageEnabled: &byoOff}); err != nil {
		t.Fatalf("UpdateUserQuota revoke BYO: %v", err)
	}
	uRevoked, _ := store.UserByID(db, alice.ID)
	if uRevoked.BYOActive(now.Unix()) || uRevoked.BYOPurchasedAt != 0 {
		t.Fatalf("pencabutan manual admin harus menonaktifkan BYO dan mereset byo_purchased_at: %+v", uRevoked)
	}
}
