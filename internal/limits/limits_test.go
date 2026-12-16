package limits

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/store"
)

// fakeClock adalah jam yang bisa dimajukan test (rollover tanpa menunggu
// tengah malam). Aman dipakai flusher karena diakses lewat mutex.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// testCfg memberi settings default §4: 120 track/IP, budget 1 GiB, 3 slot.
func testCfg() *config.Config {
	return &config.Config{
		DailyTracksPerIP:  120,
		DailyBudgetGB:     1,
		MediaConcurrency:  3,
		KeyTTLDays:        30,
		KeyMaxDailyTracks: 60,
		KeyCreatePerHour:  5,
	}
}

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "limits.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	t.Cleanup(func() {
		store.Invalidate()
		db.Close()
	})
	return db
}

// newLimitsFor merakit Limits di atas db dengan interval flush dan jam pilihan.
// Cleanup LIFO: Close() limites berjalan sebelum db.Close().
func newLimitsFor(t *testing.T, db *sql.DB, cfg *config.Config, every time.Duration, nowFn func() time.Time) *Limits {
	t.Helper()
	st, err := store.LoadSettings(db, cfg)
	if err != nil {
		t.Fatalf("store.LoadSettings: %v", err)
	}
	l := newLimitsAt(db, cfg, st, every, nowFn)
	t.Cleanup(l.Close)
	return l
}

// newTestLimits: DB bersih, flusher praktis tidak pernah tick (1 jam) sehingga
// test mengendalikan kapan data ditulis (Close atau flushDay eksplisit).
func newTestLimits(t *testing.T, cfg *config.Config) (*Limits, *sql.DB) {
	t.Helper()
	db := newTestDB(t)
	return newLimitsFor(t, db, cfg, time.Hour, nil), db
}

func intPtr(v int) *int { return &v }

func TestVerdictPerIPTrackCap(t *testing.T) {
	l, _ := newTestLimits(t, testCfg())
	k := &store.Key{ID: 1, Hint: "am94f8"}
	const ip = "ip-hash-a"

	for i := 0; i < 120; i++ {
		track := fmt.Sprintf("track-%03d", i)
		if reason, _ := l.Verdict(ip, k, track); reason != "" {
			t.Fatalf("track #%d ditolak: %q", i+1, reason)
		}
		l.Book(ip, k, track)
	}

	reason, retry := l.Verdict(ip, k, "track-120")
	if reason != ReasonDailyTracks {
		t.Fatalf("track ke-121: reason = %q, mau %q", reason, ReasonDailyTracks)
	}
	if retry <= 0 {
		t.Fatalf("track ke-121: retryAfter = %d, mau > 0", retry)
	}

	// Replay track yang sudah dibooking tetap lolos walau cap tercapai.
	if reason, _ := l.Verdict(ip, k, "track-000"); reason != "" {
		t.Fatalf("replay track lama ditolak: %q", reason)
	}

	// IP lain punya kuota sendiri.
	other := &store.Key{ID: 2}
	if reason, _ := l.Verdict("ip-hash-b", other, "track-120"); reason != "" {
		t.Fatalf("IP lain ditolak: %q", reason)
	}

	// Snapshot menghitung setiap IP yang punya counter hari ini: dua IP di atas.
	if got := l.Snapshot().CachedTracks; got != 120 {
		t.Fatalf("CachedTracks = %d, mau 120", got)
	}
	if got := l.Snapshot().PerIPCount; got != 2 {
		t.Fatalf("PerIPCount = %d, mau 2", got)
	}
}

func TestReplayDoesNotCount(t *testing.T) {
	l, db := newTestLimits(t, testCfg())
	k := &store.Key{ID: 3, Hint: "replay"}
	const ip = "ip-hash-replay"

	for i := 0; i < 50; i++ {
		if reason, _ := l.Verdict(ip, k, "same-track"); reason != "" {
			t.Fatalf("replay #%d ditolak: %q", i+1, reason)
		}
		l.Book(ip, k, "same-track")
	}
	// Play berulang tidak menambah kuota: masih bisa memutar 119 track lain.
	for i := 0; i < 119; i++ {
		if reason, _ := l.Verdict(ip, k, fmt.Sprintf("t-%03d", i)); reason != "" {
			t.Fatalf("track #%d setelah 50x replay ditolak: %q", i, reason)
		}
		l.Book(ip, k, fmt.Sprintf("t-%03d", i))
	}
	if reason, _ := l.Verdict(ip, k, "track-baru"); reason != ReasonDailyTracks {
		t.Fatalf("kuota 120 tidak berlaku setelah replay: reason = %q", reason)
	}
	if got := l.Snapshot().CachedTracks; got != 120 {
		t.Fatalf("CachedTracks = %d, mau 120 (replay tidak dihitung)", got)
	}

	day := l.Snapshot().Day
	l.Close()
	if _, tracks, err := store.UsageIPToday(db, day, ip); err != nil || tracks != 120 {
		t.Fatalf("usage_ip tracks = (%d, %v), mau (120, nil)", tracks, err)
	}
}

func TestKeyOverrideDailyTracks(t *testing.T) {
	l, _ := newTestLimits(t, testCfg())
	ip := "ip-hash-override"
	ten := 10
	limited := &store.Key{ID: 4, DailyTracks: &ten}

	for i := 0; i < 10; i++ {
		track := fmt.Sprintf("k-%d", i)
		if reason, _ := l.Verdict(ip, limited, track); reason != "" {
			t.Fatalf("track #%d ditolak: %q", i+1, reason)
		}
		l.Book(ip, limited, track)
	}

	// Track ke-11 ditolak walau kuota global masih 120.
	reason, retry := l.Verdict(ip, limited, "k-10")
	if reason != ReasonDailyTracks {
		t.Fatalf("track ke-11: reason = %q, mau %q", reason, ReasonDailyTracks)
	}
	if retry <= 0 {
		t.Fatalf("track ke-11: retryAfter = %d, mau > 0", retry)
	}

	// Override hanya memperketat key itu: key lain dari IP yang sama lolos,
	// dan cap per-IP tetap 120 untuk keduanya.
	plain := &store.Key{ID: 5}
	if reason, _ := l.Verdict(ip, plain, "k-10"); reason != "" {
		t.Fatalf("key tanpa override ditolak: %q", reason)
	}
	if reason, _ := l.Verdict(ip, limited, "k-0"); reason != "" {
		t.Fatalf("replay track lama key terbatas ditolak: %q", reason)
	}
}

func TestKeyOverrideDailyMB(t *testing.T) {
	l, _ := newTestLimits(t, testCfg())
	k := &store.Key{ID: 6, DailyMB: intPtr(1)} // 1 MiB
	const ip = "ip-hash-mb"

	l.AddBytes(ip, k, mib-1)
	if reason, _ := l.Verdict(ip, k, "t1"); reason != "" {
		t.Fatalf("di bawah cap MB ditolak: %q", reason)
	}
	l.AddBytes(ip, k, 1) // tepat di cap
	reason, retry := l.Verdict(ip, k, "t2")
	if reason != ReasonDailyBudget {
		t.Fatalf("di cap MB: reason = %q, mau %q", reason, ReasonDailyBudget)
	}
	if retry <= 0 {
		t.Fatalf("di cap MB: retryAfter = %d, mau > 0", retry)
	}
	// Budget key tidak menyentuh key lain.
	if reason, _ := l.Verdict(ip, &store.Key{ID: 7}, "t3"); reason != "" {
		t.Fatalf("key lain ditolak oleh budget key pertama: %q", reason)
	}
}

func TestPerIPCapAppliesToOverrideKey(t *testing.T) {
	cfg := testCfg()
	cfg.DailyTracksPerIP = 3
	l, _ := newTestLimits(t, cfg)
	sixty := 60
	k := &store.Key{ID: 8, DailyTracks: &sixty} // override lebih longgar dari global
	const ip = "ip-hash-tighten"

	for i := 0; i < 3; i++ {
		track := fmt.Sprintf("p-%d", i)
		if reason, _ := l.Verdict(ip, k, track); reason != "" {
			t.Fatalf("track #%d ditolak: %q", i+1, reason)
		}
		l.Book(ip, k, track)
	}
	if reason, _ := l.Verdict(ip, k, "p-3"); reason != ReasonDailyTracks {
		t.Fatalf("per-IP tidak berlaku untuk key ber-override: reason = %q", reason)
	}
}

func TestBudgetCapAndUnlimited(t *testing.T) {
	l, db := newTestLimits(t, testCfg()) // BudgetHarian = 1 GiB
	k := &store.Key{ID: 9}
	unlimited := &store.Key{ID: 10, Unlimited: true}
	const (
		ip      = "ip-hash-budget"
		ipUnlim = "ip-hash-unlimited"
	)

	l.AddBytes(ip, k, gib-1)
	if reason, _ := l.Verdict(ip, k, "t1"); reason != "" {
		t.Fatalf("budget belum habis tapi ditolak: %q", reason)
	}
	l.AddBytes(ip, k, 1)
	reason, retry := l.Verdict(ip, k, "t2")
	if reason != ReasonDailyBudget {
		t.Fatalf("budget habis: reason = %q, mau %q", reason, ReasonDailyBudget)
	}
	if retry <= 0 {
		t.Fatalf("budget habis: retryAfter = %d, mau > 0", retry)
	}

	// Track yang sudah berjalan tetap boleh di-replay? Tidak: cap budget
	// menolak track baru; yang sudah berjalan dibiarkan selesai oleh handler.
	before := l.Snapshot().GlobalBytes
	l.AddBytes(ipUnlim, unlimited, 5*mib)
	l.Book(ipUnlim, unlimited, "u1")
	snap := l.Snapshot()
	if snap.GlobalBytes != before {
		t.Fatalf("AddBytes unlimited menaikkan GlobalBytes: %d → %d", before, snap.GlobalBytes)
	}
	if snap.CachedTracks != 0 {
		t.Fatalf("Book unlimited menambah CachedTracks: %d", snap.CachedTracks)
	}
	if reason, _ := l.Verdict(ipUnlim, unlimited, "u2"); reason != "" {
		t.Fatalf("key unlimited ditolak: %q", reason)
	}

	day := snap.Day
	l.Close()
	if b, tr, err := store.UsageIPToday(db, day, ipUnlim); err != nil || b != 0 || tr != 0 {
		t.Fatalf("usage_ip unlimited = (%d, %d, %v), mau (0, 0, nil)", b, tr, err)
	}
	if b, tr, err := store.UsageToday(db, unlimited.ID, day); err != nil || b != 0 || tr != 0 {
		t.Fatalf("usage unlimited = (%d, %d, %v), mau (0, 0, nil)", b, tr, err)
	}
	// Key biasa tetap tercatat.
	if b, tr, err := store.UsageToday(db, k.ID, day); err != nil || b != gib || tr != 0 {
		t.Fatalf("usage key biasa = (%d, %d, %v), mau (%d, 0, nil)", b, tr, err, gib)
	}
}

func TestAcquireMediaSlots(t *testing.T) {
	l, _ := newTestLimits(t, testCfg()) // stream_bersamaan = 3
	k := &store.Key{ID: 11}
	const ip = "ip-hash-slots"

	var releases []func()
	for i := 0; i < 3; i++ {
		rel, ok := l.AcquireMedia(ip, k, fmt.Sprintf("s-%d", i))
		if !ok {
			t.Fatalf("track #%d ditolak padahal slot masih 3", i+1)
		}
		releases = append(releases, rel)
	}

	if _, ok := l.AcquireMedia(ip, k, "s-3"); ok {
		t.Fatal("track ke-4 diterima; cap 3 tidak berlaku")
	}

	// Range kedua untuk track yang sudah dipegang boleh, dan release-nya
	// idempoten (dipanggil dua kali tidak membebaskan slot orang lain).
	rel2, ok := l.AcquireMedia(ip, k, "s-0")
	if !ok {
		t.Fatal("range kedua track yang sama ditolak")
	}
	rel2()
	rel2()
	if _, ok := l.AcquireMedia(ip, k, "s-3"); ok {
		t.Fatal("slot terlepas padahal track s-0 masih dipegang")
	}

	// Release penuh mengembalikan slot.
	releases[0]()
	rel, ok := l.AcquireMedia(ip, k, "s-3")
	if !ok {
		t.Fatal("slot tidak kembali setelah release")
	}
	rel()

	// Override slots memperketat.
	one := 1
	tight := &store.Key{ID: 12, Slots: &one}
	if _, ok := l.AcquireMedia("ip-hash-tight", tight, "a"); !ok {
		t.Fatal("slot pertama key override ditolak")
	}
	if _, ok := l.AcquireMedia("ip-hash-tight", tight, "b"); ok {
		t.Fatal("override slots=1 tidak berlaku")
	}

	// Unlimited tidak dibatasi slot sama sekali.
	un := &store.Key{ID: 13, Unlimited: true}
	for i := 0; i < 10; i++ {
		if _, ok := l.AcquireMedia("ip-hash-unlim", un, fmt.Sprintf("u-%d", i)); !ok {
			t.Fatalf("key unlimited ditolak slot ke-%d", i+1)
		}
	}
}

func TestRolloverAtWIBMidnight(t *testing.T) {
	cfg := testCfg()
	cfg.DailyTracksPerIP = 2
	db := newTestDB(t)
	clk := &fakeClock{t: time.Date(2026, 12, 9, 23, 59, 0, 0, config.WIB)}
	l := newLimitsFor(t, db, cfg, time.Hour, clk.Now)

	k := &store.Key{ID: 14}
	const ip = "ip-hash-roll"

	for i := 0; i < 2; i++ {
		track := fmt.Sprintf("r-%d", i)
		if reason, _ := l.Verdict(ip, k, track); reason != "" {
			t.Fatalf("track #%d ditolak: %q", i+1, reason)
		}
		l.Book(ip, k, track)
	}
	reason, retry := l.Verdict(ip, k, "r-2")
	if reason != ReasonDailyTracks {
		t.Fatalf("23:59 di cap: reason = %q, mau %q", reason, ReasonDailyTracks)
	}
	if retry <= 0 || retry > 120 {
		t.Fatalf("retryAfter = %d, mau 1..120 (menuju 00:00 WIB)", retry)
	}

	// 00:01 hari berikutnya: hari baru, kuota baru, dan delta hari lama sudah
	// ditulis ke DB oleh rollover.
	clk.Advance(2 * time.Minute)
	if reason, _ := l.Verdict(ip, k, "r-2"); reason != "" {
		t.Fatalf("hari baru masih ditolak: %q", reason)
	}
	if got := l.Snapshot().Day; got != "2026-12-10" {
		t.Fatalf("Snapshot().Day = %q, mau 2026-12-10", got)
	}
	if _, tracks, err := store.UsageIPToday(db, "2026-12-09", ip); err != nil || tracks != 2 {
		t.Fatalf("usage_ip hari lama = (%d, %v), mau (2, nil)", tracks, err)
	}
	if _, tracks, err := store.UsageToday(db, k.ID, "2026-12-09"); err != nil || tracks != 2 {
		t.Fatalf("usage hari lama = (%d, %v), mau (2, nil)", tracks, err)
	}
	if _, tracks, err := store.UsageIPToday(db, "2026-12-10", ip); err != nil || tracks != 0 {
		t.Fatalf("usage_ip hari baru = (%d, %v), mau (0, nil)", tracks, err)
	}
}

func TestConcurrentBookRespectsCap(t *testing.T) {
	cfg := testCfg() // kuota_per_ip = 120
	l, db := newTestLimits(t, cfg)
	k := &store.Key{ID: 15}
	const ip = "ip-hash-race"

	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			track := fmt.Sprintf("c-%03d", i)
			// Verdict + Book seperti handler /stream: dua panggilan, banyak
			// goroutine, satu cap.
			if reason, _ := l.Verdict(ip, k, track); reason != "" {
				return
			}
			l.Book(ip, k, track)
		}(i)
	}
	wg.Wait()

	if got := l.Snapshot().CachedTracks; got != 120 {
		t.Fatalf("CachedTracks = %d, mau tepat 120 (tidak ada double-book)", got)
	}
	day := l.Snapshot().Day
	l.Close()
	if _, tracks, err := store.UsageIPToday(db, day, ip); err != nil || tracks != 120 {
		t.Fatalf("usage_ip tracks = (%d, %v), mau (120, nil)", tracks, err)
	}
	if _, tracks, err := store.UsageToday(db, k.ID, day); err != nil || tracks != 120 {
		t.Fatalf("usage tracks = (%d, %v), mau (120, nil)", tracks, err)
	}
}

func TestFlusherWritesDeltasPeriodically(t *testing.T) {
	cfg := testCfg()
	db := newTestDB(t)
	l := newLimitsFor(t, db, cfg, 10*time.Millisecond, nil)

	k := &store.Key{ID: 16}
	const ip = "ip-hash-flush"
	l.Book(ip, k, "fl-1")
	l.AddBytes(ip, k, 4096)

	day := config.WIBDay(time.Now())
	deadline := time.Now().Add(3 * time.Second)
	for {
		bytes, tracks, err := store.UsageIPToday(db, day, ip)
		if err == nil && tracks == 1 && bytes == 4096 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("flusher tidak menulis delta: bytes=%d tracks=%d err=%v", bytes, tracks, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFlushIsDeltaBased(t *testing.T) {
	l, db := newTestLimits(t, testCfg())
	k := &store.Key{ID: 17}
	const ip = "ip-hash-delta"
	l.Book(ip, k, "d-1")
	l.AddBytes(ip, k, 1000)

	// Flush berulang (ticker + Close + rollover) tidak boleh menggandakan.
	for i := 0; i < 3; i++ {
		if err := l.flushDay(l.stateNow()); err != nil {
			t.Fatalf("flushDay #%d: %v", i+1, err)
		}
	}
	day := l.Snapshot().Day
	if bytes, tracks, err := store.UsageIPToday(db, day, ip); err != nil || bytes != 1000 || tracks != 1 {
		t.Fatalf("usage_ip = (%d, %d, %v), mau (1000, 1, nil)", bytes, tracks, err)
	}
	if bytes, tracks, err := store.UsageToday(db, k.ID, day); err != nil || bytes != 1000 || tracks != 1 {
		t.Fatalf("usage = (%d, %d, %v), mau (1000, 1, nil)", bytes, tracks, err)
	}

	// Tambahan setelah flush hanya menulis selisihnya.
	l.AddBytes(ip, k, 500)
	if err := l.flushDay(l.stateNow()); err != nil {
		t.Fatalf("flushDay setelah tambahan: %v", err)
	}
	if bytes, _, err := store.UsageIPToday(db, day, ip); err != nil || bytes != 1500 {
		t.Fatalf("usage_ip setelah tambahan = (%d, %v), mau (1500, nil)", bytes, err)
	}
}

func TestRestartSeedsFromDB(t *testing.T) {
	cfg := testCfg()
	cfg.DailyTracksPerIP = 5
	db := newTestDB(t)

	l1 := newLimitsFor(t, db, cfg, time.Hour, nil)
	k := &store.Key{ID: 18}
	const ip = "ip-hash-restart"
	for i := 0; i < 5; i++ {
		track := fmt.Sprintf("x-%d", i)
		if reason, _ := l1.Verdict(ip, k, track); reason != "" {
			t.Fatalf("track #%d ditolak: %q", i+1, reason)
		}
		l1.Book(ip, k, track)
	}
	l1.Close()

	// Proses baru (restart): counter hari ini di-seed dari DB, jadi kuota tidak
	// kembali penuh (§7.6).
	l2 := newLimitsFor(t, db, cfg, time.Hour, nil)
	if reason, retry := l2.Verdict(ip, k, "x-baru"); reason != ReasonDailyTracks {
		t.Fatalf("setelah restart: reason = %q (retry %d), mau %q", reason, retry, ReasonDailyTracks)
	}
	snap := l2.Snapshot()
	if snap.CachedTracks != 0 {
		t.Fatalf("CachedTracks setelah restart = %d, mau 0 (hanya jumlah yang di-seed)", snap.CachedTracks)
	}
}

func TestFlusherRollsOverDay(t *testing.T) {
	cfg := testCfg()
	db := newTestDB(t)
	clk := &fakeClock{t: time.Date(2026, 12, 9, 23, 59, 30, 0, config.WIB)}
	l := newLimitsFor(t, db, cfg, 10*time.Millisecond, clk.Now)

	k := &store.Key{ID: 19}
	const ip = "ip-hash-flush-roll"
	l.Book(ip, k, "fr-1")
	l.AddBytes(ip, k, 2048)

	// Jam maju melewati tengah malam; flusher (bukan request) harus memutar
	// hari dan menulis delta hari lama.
	clk.Advance(2 * time.Minute)
	deadline := time.Now().Add(3 * time.Second)
	for l.day.Load().day != "2026-12-10" {
		if time.Now().After(deadline) {
			t.Fatalf("flusher tidak memutar hari: day = %q", l.day.Load().day)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if bytes, tracks, err := store.UsageIPToday(db, "2026-12-09", ip); err != nil || bytes != 2048 || tracks != 1 {
		t.Fatalf("usage_ip hari lama = (%d, %d, %v), mau (2048, 1, nil)", bytes, tracks, err)
	}
}

func TestConcurrentMixedPaths(t *testing.T) {
	cfg := testCfg()
	cfg.DailyTracksPerIP = 50
	db := newTestDB(t)
	l := newLimitsFor(t, db, cfg, 5*time.Millisecond, nil)

	const (
		workers = 40
		ip      = "ip-hash-mixed"
	)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			k := &store.Key{ID: int64(100 + w%5)}
			for i := 0; i < 20; i++ {
				track := fmt.Sprintf("m-%d-%d", w, i)
				l.Verdict(ip, k, track)
				l.Book(ip, k, track)
				l.AddBytes(ip, k, 512)
				if rel, ok := l.AcquireMedia(ip, k, track); ok {
					rel()
					rel() // idempoten
				}
				_ = l.Snapshot()
			}
		}(w)
	}
	wg.Wait()

	if got := l.Snapshot().CachedTracks; got != 50 {
		t.Fatalf("CachedTracks = %d, mau 50 (cap per IP)", got)
	}
	day := l.Snapshot().Day
	l.Close()
	if _, tracks, err := store.UsageIPToday(db, day, ip); err != nil || tracks != 50 {
		t.Fatalf("usage_ip tracks = (%d, %v), mau (50, nil)", tracks, err)
	}
	// Byte dihitung untuk setiap chunk yang benar-benar ditulis, termasuk yang
	// track-nya kalah balapan admission.
	if bytes, _, err := store.UsageIPToday(db, day, ip); err != nil || bytes != workers*20*512 {
		t.Fatalf("usage_ip bytes = (%d, %v), mau %d", bytes, err, workers*20*512)
	}
}

func TestSnapshotFields(t *testing.T) {
	l, _ := newTestLimits(t, testCfg())
	snap := l.Snapshot()
	if snap.Day != config.WIBDay(time.Now()) {
		t.Fatalf("Snapshot().Day = %q, mau %q", snap.Day, config.WIBDay(time.Now()))
	}
	if snap.BudgetBytes != gib {
		t.Fatalf("BudgetBytes = %d, mau %d", snap.BudgetBytes, gib)
	}
	if snap.GlobalBytes != 0 || snap.PerIPCount != 0 || snap.CachedTracks != 0 {
		t.Fatalf("snapshot awal tidak kosong: %+v", snap)
	}
}

func TestUserLimitsAndExemptions(t *testing.T) {
	cfg := testCfg()
	cfg.DailyTracksPerIP = 2
	cfg.MediaConcurrency = 1
	l, _ := newTestLimits(t, cfg)

	freeUser := &store.User{ID: 10, Role: store.RoleMember, Tier: store.TierFree}
	vvipUser := &store.User{ID: 11, Role: store.RoleMember, Tier: store.TierVVIP}
	ownerUser := &store.User{ID: 1, Role: store.RoleOwner, Tier: store.TierFree}

	globalTrack := &store.Track{ID: "g-1", Scope: store.TrackScopeGlobal}
	vaultTrack := &store.Track{ID: "v-1", Scope: store.TrackScopePersonal}
	byoID := "byo-1"
	byoTrack := &store.Track{ID: "b-1", Scope: store.TrackScopeGlobal, StorageID: &byoID}

	if TrackExempt(freeUser, globalTrack) {
		t.Fatal("user free pada track global harus dikenai limit")
	}
	if !TrackExempt(freeUser, vaultTrack) || !TrackExempt(freeUser, byoTrack) {
		t.Fatal("track vault pribadi & BYO R2 harus bebas limit")
	}
	if !TrackExempt(vvipUser, globalTrack) || !TrackExempt(ownerUser, globalTrack) {
		t.Fatal("akun VVIP & Owner harus bebas limit")
	}

	actor := UserActorKey(freeUser.ID)
	// Booking 2 track distinct sukses; replay track yang sama tidak menambah kuota.
	if !l.BookUser(actor, false, "g-1") {
		t.Fatal("BookUser g-1 harus true")
	}
	if l.BookUser(actor, false, "g-1") {
		t.Fatal("replay BookUser g-1 harus false (tidak double count)")
	}
	if !l.BookUser(actor, false, "g-2") {
		t.Fatal("BookUser g-2 harus true")
	}
	// Track ke-3 harus ditolak oleh VerdictUser (daily-tracks), sedangkan replay g-1 tetap boleh.
	if reason, _ := l.VerdictUser(actor, false, "g-1"); reason != "" {
		t.Fatalf("replay g-1 ditolak: %q", reason)
	}
	if reason, retry := l.VerdictUser(actor, false, "g-3"); reason != ReasonDailyTracks || retry <= 0 {
		t.Fatalf("VerdictUser g-3 = (%q, %d), mau (%q, >0)", reason, retry, ReasonDailyTracks)
	}
	// Exempt (Vault / VVIP / Owner) selalu boleh meskipun kuota habis.
	if reason, _ := l.VerdictUser(actor, true, "g-3"); reason != "" {
		t.Fatalf("VerdictUser exempt ditolak: %q", reason)
	}

	// Slot stream bersamaan (StreamBersamaan = 1): track beda ditolak, track sama diizinkan (refcount).
	rel1, ok := l.AcquireUserMedia(actor, false, "g-1")
	if !ok {
		t.Fatal("slot pertama harus berhasil")
	}
	if _, ok := l.AcquireUserMedia(actor, false, "g-2"); ok {
		t.Fatal("slot kedua untuk track berbeda harus ditolak saat StreamBersamaan=1")
	}
	relSame, ok := l.AcquireUserMedia(actor, false, "g-1")
	if !ok {
		t.Fatal("range request paralel untuk track sama harus tetap diizinkan")
	}
	relSame()
	rel1()
	rel2, ok := l.AcquireUserMedia(actor, false, "g-2")
	if !ok {
		t.Fatal("slot harus terbuka kembali setelah release")
	}
	rel2()

	// AddUserBytes ikut masuk ke GlobalBytes untuk budget harian.
	l.AddUserBytes(actor, false, 4096)
	if got := l.Snapshot().GlobalBytes; got != 4096 {
		t.Fatalf("GlobalBytes = %d, mau 4096", got)
	}
}
