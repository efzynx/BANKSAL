package limits

import (
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

func TestPerOptionUnlimitedKeyLimits(t *testing.T) {
	db := newTestDB(t)
	cfg := testCfg()
	cfg.DailyTracksPerIP = 1
	cfg.DailyBudgetGB = 1 // 1 GiB
	cfg.MediaConcurrency = 1
	st, err := store.LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	l := newLimitsAt(db, cfg, st, time.Hour, func() time.Time {
		return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	})
	t.Cleanup(l.Close)

	// 1. DailyTracks = -1 melewati batas track per key & per IP, tetapi budget global tetap berlaku.
	unl := store.KeyLimitUnlimited
	tracksKey := &store.Key{ID: 1, DailyTracks: &unl}
	if !l.Book("ip1", tracksKey, "t1") {
		t.Fatal("t1 harus diizinkan")
	}
	if reason, _ := l.Verdict("ip1", tracksKey, "t2"); reason != "" {
		t.Fatalf("track ke-2 harus diizinkan saat DailyTracks unlimited, dapat %q", reason)
	}
	if !l.Book("ip1", tracksKey, "t2") {
		t.Fatal("t2 harus berhasil dibooking")
	}
	// Tambah byte melebihi budget global (1 GiB): tetap harus ditolak karena DailyMB bukan unlimited.
	l.AddBytes("ip1", tracksKey, gib)
	if reason, _ := l.Verdict("ip1", tracksKey, "t3"); reason != ReasonDailyBudget {
		t.Fatalf("budget global harus tetap berlaku saat hanya DailyTracks unlimited, dapat %q", reason)
	}

	// 2. DailyMB = -1 melewati budget global, tetapi kuota per-IP tetap berlaku.
	mbKey := &store.Key{ID: 2, DailyMB: &unl}
	if reason, _ := l.Verdict("ip1", mbKey, "t3"); reason != ReasonDailyTracks {
		t.Fatalf("kuota per-IP harus tetap berlaku saat hanya DailyMB unlimited, dapat %q", reason)
	}
	if reason, _ := l.Verdict("ip2", mbKey, "t3"); reason != "" {
		t.Fatalf("budget global harus dilewati saat DailyMB unlimited, dapat %q", reason)
	}

	// 3. Slots = -1 melewati batas konkurensi stream saja.
	slotKey := &store.Key{ID: 3, Slots: &unl}
	rel1, ok1 := l.AcquireMedia("ip3", slotKey, "s1")
	rel2, ok2 := l.AcquireMedia("ip3", slotKey, "s2")
	defer rel1()
	defer rel2()
	if !ok1 || !ok2 {
		t.Fatalf("Slots unlimited harus mengizinkan stream bersamaan > StreamBersamaan: ok1=%v ok2=%v", ok1, ok2)
	}

	// Key tanpa Slots unlimited tetap dibatasi StreamBersamaan = 1.
	normalKey := &store.Key{ID: 4}
	rel3, ok3 := l.AcquireMedia("ip4", normalKey, "n1")
	_, ok4 := l.AcquireMedia("ip4", normalKey, "n2")
	defer rel3()
	if !ok3 || ok4 {
		t.Fatalf("key biasa harus dibatasi StreamBersamaan=1: ok3=%v ok4=%v", ok3, ok4)
	}
}
