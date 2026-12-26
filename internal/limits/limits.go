// Package limits menegakkan batas harian dan slot stream: kuota distinct track
// per IP, budget byte global, override per key, dan jumlah track bersamaan.
//
// Counter hidup di memori (hot path jalur byte) dan di-flush ke tabel usage /
// usage_ip tiap 5 detik dan saat Close. DB adalah catatan; memori adalah
// kebenaran sampai flush berikutnya. Satu-satunya pembacaan DB di luar flusher
// adalah seed saat state hari pertama kali disentuh — supaya restart tidak
// memberi kuota baru (docs/ARCHITECTURE.md §7).
package limits

import (
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/store"
)

// Reason adalah satu-satunya alasan penolakan yang dikenal (§6.4, §7).
const (
	// ReasonDailyTracks: kuota distinct track habis, per IP atau per key.
	ReasonDailyTracks = "daily-tracks"
	// ReasonDailyBudget: budget byte habis, per key atau global.
	ReasonDailyBudget = "daily-budget"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30

	// shardCount adalah jumlah lock per-shard. Harus pangkat dua: pemilihan
	// shard memakai bitmask supaya tidak ada modulo di hot path.
	shardCount = 64
	shardMask  = shardCount - 1

	// defaultFlushInterval: flusher menulis delta ke DB tiap 5 detik (§7).
	defaultFlushInterval = 5 * time.Second

	// settingsMaxAge mengikuti cache settings store (1 detik, §4): perubahan
	// admin dari konsol berlaku untuk request berikutnya tanpa restart.
	settingsMaxAge = time.Second
)

// ipState adalah counter satu ip_hash pada satu hari.
type ipState struct {
	tracks       map[string]struct{} // track yang sudah dibooking hari ini
	bytes        int64               // total byte hari ini (seed + tambahan)
	seededTracks int64               // track yang sudah tercatat di DB sebelum state ini

	// writtenBytes/writtenTracks adalah total absolut yang sudah ada di DB.
	// Delta flush = total sekarang - nilai ini, bukan penjumlahan ulang, jadi
	// flush berulang tidak pernah menggandakan angka.
	writtenBytes  int64
	writtenTracks int64
}

// keyState adalah counter satu key pada satu hari; bentuknya sama dengan
// ipState karena keduanya berakhir di tabel usage yang berbeda.
type keyState struct {
	tracks       map[string]struct{}
	bytes        int64
	seededTracks int64

	writtenBytes  int64
	writtenTracks int64
}

// ipShard mengunci sekaligus map dan entri di dalamnya: satu lock per shard
// cukup, sehingga tidak ada lock bersarang untuk operasi per-IP.
type ipShard struct {
	mu     sync.Mutex
	states map[string]*ipState
}

// keyShard melakukan hal yang sama untuk per-key.
type keyShard struct {
	mu     sync.Mutex
	states map[int64]*keyState
}

// slotShard menyimpan track yang sedang dipegang per ip_hash. Nilai int adalah
// refcount: beberapa range request untuk track yang sama tidak menambah
// distinct track, tapi masing-masing memegang satu referensi.
type slotShard struct {
	mu   sync.Mutex
	held map[string]map[string]int
}

// dayState adalah seluruh state satu hari WIB. Objek ini diganti utuh saat hari
// berganti; pembaca yang masih memegang pointer lama hanya kehilangan beberapa
// byte di sekitar tengah malam, bukan korupsi state.
type dayState struct {
	day   string
	until int64 // unix detik 00:00 WIB berikutnya
	ip    [shardCount]ipShard
	keys  [shardCount]keyShard

	// global adalah budget byte hari ini (byte, bukan GB). Atomic supaya jalur
	// byte tidak perlu memegang lock shard mana pun.
	global atomic.Int64
}

// Snapshot adalah ringkasan untuk healthz dan konsol.
type Snapshot struct {
	Day          string // hari WIB yang sedang dihitung
	GlobalBytes  int64  // byte terpakai hari ini (budget)
	BudgetBytes  int64  // cap budget dalam byte
	PerIPCount   int    // jumlah ip_hash yang punya counter hari ini
	CachedTracks int    // jumlah entri (ip, track) yang dibooking sejak boot
	TotalTracks  int64  // total track hari ini (seed DB + booking baru di memori)
}

// Limits adalah satu objek per proses, dipakai listener addon dan konsol.
type Limits struct {
	db  *sql.DB
	cfg *config.Config

	// Settings runtime. TryLock: jalur request memakai nilai terakhir dan tidak
	// pernah menunggu reload; flusher yang menyegarkan.
	settingsMu sync.Mutex
	settings   atomic.Pointer[store.Settings]
	settingsAt atomic.Int64 // unix nano

	// rollMu hanya diambil saat hari berganti (jarang). Jalur panas cukup
	// memeriksa atomic pointer.
	rollMu sync.Mutex
	day    atomic.Pointer[dayState]

	// Slot stream bersamaan, per-shard IP. Tidak per hari: stream yang berjalan
	// melewati tengah malam tetap memegang slotnya.
	slots [shardCount]slotShard

	// flushMu memastikan hanya satu flush yang menulis ke DB sekaligus, supaya
	// penulisan ulang delta yang gagal tidak berbalapan.
	flushMu    sync.Mutex
	flushEvery time.Duration

	nowMu sync.RWMutex
	nowFn func() time.Time

	done      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once
}

// New merakit Limits dari DB + config + settings yang sudah dimuat (§4). Satu
// objek dipakai bersama listener addon dan konsol.
func New(db *sql.DB, cfg *config.Config, st store.Settings) *Limits {
	return newLimitsAt(db, cfg, st, defaultFlushInterval, time.Now)
}

// newLimitsAt adalah konstruktor internal dengan interval flush dan jam yang
// bisa diganti test (rollover tanpa menunggu tengah malam).
func newLimitsAt(db *sql.DB, cfg *config.Config, st store.Settings, every time.Duration, nowFn func() time.Time) *Limits {
	if every <= 0 {
		every = defaultFlushInterval
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	l := &Limits{
		db:         db,
		cfg:        cfg,
		flushEvery: every,
		nowFn:      nowFn,
		done:       make(chan struct{}),
		stopped:    make(chan struct{}),
	}
	s := st
	l.settings.Store(&s)
	l.settingsAt.Store(time.Now().UnixNano())
	l.rolloverAt(l.now())
	go l.flushLoop()
	return l
}

// Close menghentikan flusher, menunggu goroutine-nya berhenti, lalu melakukan
// flush terakhir. Aman dipanggil lebih dari sekali.
func (l *Limits) Close() {
	if l == nil {
		return
	}
	l.closeOnce.Do(func() {
		close(l.done)
		<-l.stopped
		if ds := l.day.Load(); ds != nil {
			if err := l.flushDay(ds); err != nil {
				slog.Warn("limits: flush terakhir gagal", "day", ds.day, "err", err)
			}
		}
	})
}

// Verdict menjawab apakah track ini boleh dimulai. reason hanya "" (boleh),
// ReasonDailyTracks, atau ReasonDailyBudget; retryAfter adalah detik ke 00:00
// WIB berikutnya dan 0 bila boleh.
//
// Urutan §7: unlimited → override key → per-IP → budget global. Override hanya
// memperketat: begitu satu lapisan menolak, tidak ada lapisan di bawahnya yang
// bisa melonggarkan.
func isUnlimitedKeyLimit(p *int) bool {
	return p != nil && *p == store.KeyLimitUnlimited
}

func (l *Limits) Verdict(ipHash string, k *store.Key, trackID string) (reason string, retryAfter int) {
	if l == nil || k == nil || k.Unlimited {
		return "", 0
	}
	ds := l.stateNow()
	st := l.settingsNow()
	retry := config.SecondsToWIBMidnight(l.now())

	tracksUnlimited := isUnlimitedKeyLimit(k.DailyTracks)
	mbUnlimited := isUnlimitedKeyLimit(k.DailyMB)

	// 1. Override per key (bila non-NULL dan > 0; -1 = tanpa batas untuk dimensi ini saja).
	l.withKey(ds, k.ID, func(ks *keyState) {
		if !mbUnlimited && k.DailyMB != nil && *k.DailyMB > 0 && ks.bytes >= int64(*k.DailyMB)*mib {
			reason = ReasonDailyBudget
			return
		}
		if !tracksUnlimited && k.DailyTracks != nil && *k.DailyTracks > 0 {
			if _, known := ks.tracks[trackID]; !known {
				if ks.seededTracks+int64(len(ks.tracks)) >= int64(*k.DailyTracks) {
					reason = ReasonDailyTracks
				}
			}
		}
	})
	if reason != "" {
		return reason, retry
	}

	// 2. Kuota per IP — fairness, berlaku juga untuk key yang punya override,
	// kecuali opsi track tanpa batas diaktifkan pada tier key.
	if !tracksUnlimited && st.KuotaPerIP > 0 {
		l.withIP(ds, ipHash, func(ip *ipState) {
			if _, known := ip.tracks[trackID]; known {
				return
			}
			if ip.seededTracks+int64(len(ip.tracks)) >= int64(st.KuotaPerIP) {
				reason = ReasonDailyTracks
			}
		})
		if reason != "" {
			return reason, retry
		}
	}

	// 3. Budget byte global — tagihan. Stream yang sedang berjalan dibiarkan
	// selesai; hanya track baru yang ditolak kecuali opsi MB tanpa batas aktif.
	if !mbUnlimited && st.BudgetHarian > 0 && ds.global.Load() >= int64(st.BudgetHarian)*gib {
		return ReasonDailyBudget, retry
	}
	return "", 0
}

// Book mencatat satu track distinct untuk key dan IP. Panggil hanya saat
// /stream akan menjawab 200 (§7.1): track yang 404 tidak pernah dibooking.
//
// Mengembalikan true bila track baru saja dibooking untuk IP tersebut hari ini
// (false bila replay, kuota habis, atau key unlimited).
//
// Admission diputuskan di sini, di bawah lock shard IP, sehingga dua request
// bersamaan tidak bisa melampaui kuota_per_ip. Replay/seek/reconnect untuk
// track yang sudah ada tidak menambah apa pun.
func (l *Limits) Book(ipHash string, k *store.Key, trackID string) bool {
	if l == nil || k == nil || k.Unlimited || trackID == "" {
		return false
	}
	ds := l.stateNow()
	st := l.settingsNow()
	tracksUnlimited := isUnlimitedKeyLimit(k.DailyTracks)

	admitted := false
	newlyBooked := false
	l.withIP(ds, ipHash, func(ip *ipState) {
		if _, known := ip.tracks[trackID]; known {
			admitted = true
			return
		}
		if !tracksUnlimited && st.KuotaPerIP > 0 && ip.seededTracks+int64(len(ip.tracks)) >= int64(st.KuotaPerIP) {
			return
		}
		ip.tracks[trackID] = struct{}{}
		admitted = true
		newlyBooked = true
	})
	if !admitted {
		return false
	}

	l.withKey(ds, k.ID, func(ks *keyState) {
		if _, known := ks.tracks[trackID]; known {
			return
		}
		if !tracksUnlimited && k.DailyTracks != nil && *k.DailyTracks > 0 &&
			ks.seededTracks+int64(len(ks.tracks)) >= int64(*k.DailyTracks) {
			return
		}
		ks.tracks[trackID] = struct{}{}
	})
	return newlyBooked
}

// AddBytes menambah byte yang benar-benar ditulis ke klien (§7.2). Key
// unlimited tidak menambah apa pun: tidak ke usage, tidak ke usage_ip, tidak ke
// budget global.
func (l *Limits) AddBytes(ipHash string, k *store.Key, n int64) {
	if l == nil || n <= 0 || k == nil || k.Unlimited {
		return
	}
	ds := l.stateNow()
	l.withKey(ds, k.ID, func(ks *keyState) { ks.bytes += n })
	l.withIP(ds, ipHash, func(ip *ipState) { ip.bytes += n })
	ds.global.Add(n)
}

// AcquireMedia mengambil satu slot track bersamaan untuk ip_hash. limit =
// min(stream_bersamaan, k.Slots bila >0). Track yang sudah dipegang hanya
// menambah refcount; release aman dipanggil berkali-kali.
//
// Slot sengaja tidak per hari: stream yang berjalan melewati 00:00 WIB tetap
// memegang slotnya, jadi entry point ini tidak perlu memutar hari.
func (l *Limits) AcquireMedia(ipHash string, k *store.Key, trackID string) (release func(), ok bool) {
	noop := func() {}
	if l == nil {
		return noop, true
	}
	// Unlimited penuh atau opsi slot tanpa batas melewati batas konkurensi stream.
	if k != nil && (k.Unlimited || isUnlimitedKeyLimit(k.Slots)) {
		return noop, true
	}
	st := l.settingsNow()
	limit := st.StreamBersamaan
	if k != nil && k.Slots != nil && *k.Slots > 0 && *k.Slots < limit {
		limit = *k.Slots
	}
	if limit <= 0 || trackID == "" {
		return noop, true
	}

	sh := &l.slots[shardIndex(ipHash)]
	sh.mu.Lock()
	if sh.held == nil {
		sh.held = make(map[string]map[string]int)
	}
	held := sh.held[ipHash]
	if held == nil {
		held = make(map[string]int)
		sh.held[ipHash] = held
	}
	if held[trackID] == 0 && len(held) >= limit {
		sh.mu.Unlock()
		return noop, false
	}
	held[trackID]++
	sh.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			sh.mu.Lock()
			if h := sh.held[ipHash]; h != nil {
				if n := h[trackID]; n > 1 {
					h[trackID] = n - 1
				} else {
					delete(h, trackID)
				}
				if len(h) == 0 {
					delete(sh.held, ipHash)
				}
			}
			sh.mu.Unlock()
		})
	}, true
}

// UserActorKey membentuk kunci pelacakan kuota per akun untuk Web Player,
// Native Player, dan OpenSubsonic (terpisah dari ip_hash 64-hex milik jalur API
// key agar tidak bentrok dan adil bagi pengguna di balik Wi-Fi/NAT bersama).
func UserActorKey(userID int64) string {
	return "u:" + strconv.FormatInt(userID, 10)
}

const (
	// DownloadDenyOwnerStreamOnly menandakan pemilik lagu membatasi akses hanya stream.
	DownloadDenyOwnerStreamOnly = "owner_stream_only"
	// DownloadDenyTierUpgrade menandakan tier akun belum mengizinkan unduh offline.
	DownloadDenyTierUpgrade = "tier_upgrade_required"
)

// IsOwnVaultTrack melaporkan apakah track personal dimiliki akun u.
func IsOwnVaultTrack(u *store.User, t *store.Track) bool {
	if u == nil || t == nil || t.Scope != store.TrackScopePersonal || t.OwnerUserID == nil {
		return false
	}
	return *t.OwnerUserID == u.ID
}

// StreamAllowed menerapkan kebijakan tier untuk streaming katalog global (dipakai
// bersama oleh konsol REST dan OpenSubsonic).
func StreamAllowed(st store.Settings, u *store.User, t *store.Track, isAdmin bool) bool {
	if u == nil || t == nil {
		return false
	}
	if IsOwnVaultTrack(u, t) || isAdmin {
		return true
	}
	return st.StreamAllowed(u.Tier)
}

// StreamAllowedTier adalah varian dinamis dari StreamAllowed berbasis tabel tiers.
func StreamAllowedTier(tier store.TierDef, u *store.User, t *store.Track, isAdmin bool) bool {
	if u == nil || t == nil {
		return false
	}
	if IsOwnVaultTrack(u, t) || isAdmin {
		return true
	}
	return tier.CanStream
}

// DownloadDenyReason mengembalikan "" bila diizinkan, "owner_stream_only" bila
// dibatasi pemilik lagu, atau "tier_upgrade_required" bila dibatasi tier akun.
func DownloadDenyReason(st store.Settings, u *store.User, t *store.Track, isAdmin bool) string {
	if u == nil || t == nil {
		return DownloadDenyOwnerStreamOnly
	}
	if IsOwnVaultTrack(u, t) {
		return ""
	}
	if t.Scope == store.TrackScopePersonal && t.Visibility == store.TrackVisibilityPublicStream {
		return DownloadDenyOwnerStreamOnly
	}
	if t.Scope == store.TrackScopePersonal && t.Visibility != store.TrackVisibilityPublicDownload {
		return DownloadDenyOwnerStreamOnly
	}
	if isAdmin {
		return ""
	}
	if !st.DownloadAllowed(u.Tier) {
		return DownloadDenyTierUpgrade
	}
	return ""
}

// IsBYOPublicDownload reports whether t is a user-owned BYO R2 track shared for public download.
func IsBYOPublicDownload(t *store.Track) bool {
	return t != nil &&
		t.Scope == store.TrackScopePersonal &&
		t.StorageID != nil &&
		strings.TrimSpace(*t.StorageID) != "" &&
		t.Visibility == store.TrackVisibilityPublicDownload
}

// DownloadDenyReasonTier adalah varian dinamis dari DownloadDenyReason berbasis tabel tiers.
func DownloadDenyReasonTier(tier store.TierDef, u *store.User, t *store.Track, isAdmin bool) string {
	if u == nil || t == nil {
		return DownloadDenyOwnerStreamOnly
	}
	if IsOwnVaultTrack(u, t) {
		return ""
	}
	if t.Scope == store.TrackScopePersonal && t.Visibility == store.TrackVisibilityPublicStream {
		return DownloadDenyOwnerStreamOnly
	}
	if t.Scope == store.TrackScopePersonal && t.Visibility != store.TrackVisibilityPublicDownload {
		return DownloadDenyOwnerStreamOnly
	}
	// Owner already allowed public downloads from their own BYO R2 bucket, so avoid proxying via VPS.
	if IsBYOPublicDownload(t) {
		return ""
	}
	if isAdmin {
		return ""
	}
	if !tier.CanDownload {
		return DownloadDenyTierUpgrade
	}
	return ""
}

// TrackExempt melaporkan apakah kombinasi akun + track dibebaskan dari kuota
// harian dan batas slot stream bersamaan (menggunakan hak owner dari u.IsOwner()).
func TrackExempt(u *store.User, t *store.Track) bool {
	return TrackExemptFor(u, t, u != nil && u.IsOwner())
}

// TrackExemptFor adalah varian scope-aware dari TrackExempt: hak owner hanya
// berlaku bila isAdmin bernilai true (mis. sesi cookie atau token scope admin).
func TrackExemptFor(u *store.User, t *store.Track, isAdmin bool) bool {
	if u != nil && (isAdmin || u.Tier == store.TierVVIP) {
		return true
	}
	if t != nil && (t.Scope == store.TrackScopePersonal || (t.StorageID != nil && *t.StorageID != "")) {
		return true
	}
	return false
}

// TrackExemptTier adalah varian dinamis dari TrackExemptFor berbasis tabel tiers.
func TrackExemptTier(tier store.TierDef, u *store.User, t *store.Track, isAdmin bool) bool {
	if u != nil && (isAdmin || tier.ExemptStreamQuota) {
		return true
	}
	if t != nil && (t.Scope == store.TrackScopePersonal || (t.StorageID != nil && *t.StorageID != "")) {
		return true
	}
	return false
}

// ReloadSettings menyegarkan cache settings dari DB secara langsung (mis. saat
// admin memperbarui batas kuota dari konsol atau pada unit test).
func (l *Limits) ReloadSettings() {
	if l == nil {
		return
	}
	l.refreshSettings()
}

// VerdictUser memeriksa kuota harian (distinct tracks per akun + budget byte
// global) untuk pemutaran akun terautentikasi (Web, Native, OpenSubsonic).
func (l *Limits) VerdictUser(actorKey string, exempt bool, trackID string) (reason string, retryAfter int) {
	if l == nil || exempt || actorKey == "" {
		return "", 0
	}
	ds := l.stateNow()
	st := l.settingsNow()
	retry := config.SecondsToWIBMidnight(l.now())

	if st.KuotaPerIP > 0 {
		l.withIP(ds, actorKey, func(ip *ipState) {
			if _, known := ip.tracks[trackID]; known {
				return
			}
			if ip.seededTracks+int64(len(ip.tracks)) >= int64(st.KuotaPerIP) {
				reason = ReasonDailyTracks
			}
		})
		if reason != "" {
			return reason, retry
		}
	}

	if st.BudgetHarian > 0 && ds.global.Load() >= int64(st.BudgetHarian)*gib {
		return ReasonDailyBudget, retry
	}
	return "", 0
}

// BookUser mencatat satu track distinct untuk akun terautentikasi hari ini.
// Mengembalikan true hanya saat track pertama kali dibooking hari ini (false
// saat replay/seek, kuota habis, atau bebas batas).
func (l *Limits) BookUser(actorKey string, exempt bool, trackID string) bool {
	if l == nil || exempt || actorKey == "" || trackID == "" {
		return false
	}
	ds := l.stateNow()
	st := l.settingsNow()

	newlyBooked := false
	l.withIP(ds, actorKey, func(ip *ipState) {
		if _, known := ip.tracks[trackID]; known {
			return
		}
		if st.KuotaPerIP > 0 && ip.seededTracks+int64(len(ip.tracks)) >= int64(st.KuotaPerIP) {
			return
		}
		ip.tracks[trackID] = struct{}{}
		newlyBooked = true
	})
	return newlyBooked
}

// AddUserBytes menambah byte egress harian untuk akun terautentikasi dan budget
// global agar tercatat di dashboard admin & perlindungan tagihan harian.
func (l *Limits) AddUserBytes(actorKey string, exempt bool, n int64) {
	if l == nil || exempt || actorKey == "" || n <= 0 {
		return
	}
	ds := l.stateNow()
	l.withIP(ds, actorKey, func(ip *ipState) { ip.bytes += n })
	ds.global.Add(n)
}

// AcquireUserMedia mengambil satu slot stream bersamaan untuk akun
// terautentikasi (mengikuti settings.stream_bersamaan). Akun/track bebas batas
// selalu diizinkan tanpa memakan slot.
func (l *Limits) AcquireUserMedia(actorKey string, exempt bool, trackID string) (release func(), ok bool) {
	if l == nil || exempt || actorKey == "" {
		return func() {}, true
	}
	return l.AcquireMedia(actorKey, nil, trackID)
}

// Snapshot merangkum hari yang sedang berjalan untuk healthz/konsol.
func (l *Limits) Snapshot() Snapshot {
	if l == nil {
		return Snapshot{}
	}
	ds := l.stateNow()
	st := l.settingsNow()
	snap := Snapshot{
		Day:         ds.day,
		GlobalBytes: ds.global.Load(),
		BudgetBytes: int64(st.BudgetHarian) * gib,
	}
	for i := range ds.ip {
		sh := &ds.ip[i]
		sh.mu.Lock()
		snap.PerIPCount += len(sh.states)
		for _, ip := range sh.states {
			snap.CachedTracks += len(ip.tracks)
			snap.TotalTracks += ip.seededTracks + int64(len(ip.tracks))
		}
		sh.mu.Unlock()
	}
	return snap
}

// setNow mengganti jam (khusus test): rollover bisa diuji tanpa menunggu
// tengah malam. Aman terhadap flusher karena dilindungi RWMutex.
func (l *Limits) setNow(f func() time.Time) {
	if f == nil {
		f = time.Now
	}
	l.nowMu.Lock()
	l.nowFn = f
	l.nowMu.Unlock()
}

func (l *Limits) now() time.Time {
	l.nowMu.RLock()
	f := l.nowFn
	l.nowMu.RUnlock()
	if f == nil {
		return time.Now()
	}
	return f()
}

// stateNow mengembalikan state hari ini, mengganti hari bila sudah lewat 00:00
// WIB. Dicek di setiap entry point dan di flusher (§7).
func (l *Limits) stateNow() *dayState {
	now := l.now()
	if ds := l.day.Load(); ds != nil && now.Unix() < ds.until {
		return ds
	}
	return l.rolloverAt(now)
}

// rolloverAt mengganti hari: flush hari lama lebih dulu, lalu state baru
// di-seed dari DB untuk hari baru. Idempoten; pemanggil kedua memakai state
// yang sudah dipasang pemanggil pertama.
func (l *Limits) rolloverAt(now time.Time) *dayState {
	l.rollMu.Lock()
	defer l.rollMu.Unlock()
	if ds := l.day.Load(); ds != nil && now.Unix() < ds.until {
		return ds
	}
	if old := l.day.Load(); old != nil {
		if err := l.flushDay(old); err != nil {
			slog.Warn("limits: flush hari lama gagal", "day", old.day, "err", err)
		}
	}
	l.refreshSettings()
	fresh := l.newDayState(now)
	l.day.Store(fresh)
	return fresh
}

// newDayState membuat state kosong untuk hari now dan men-seed budget global
// dari usage_ip supaya restart di tengah hari tidak mengulang tagihan.
func (l *Limits) newDayState(now time.Time) *dayState {
	day := config.WIBDay(now)
	ds := &dayState{day: day, until: nextWIBMidnight(now).Unix()}
	for i := range ds.ip {
		ds.ip[i].states = make(map[string]*ipState)
	}
	for i := range ds.keys {
		ds.keys[i].states = make(map[int64]*keyState)
	}
	if l.db != nil {
		ds.global.Store(store.GlobalBytes(l.db, day))
	}
	return ds
}

// withIP menjalankan fn dengan state IP terkunci. State baru di-seed dari
// usage_ip (hari ini) — satu query per IP per hari, bukan per request.
func (l *Limits) withIP(ds *dayState, ipHash string, fn func(*ipState)) {
	sh := &ds.ip[shardIndex(ipHash)]
	sh.mu.Lock()
	ip := sh.states[ipHash]
	sh.mu.Unlock()

	// Seed di luar lock: query DB tidak boleh menahan shard bagi request lain
	// (audit §5.4). Double-check setelah ambil lock, karena goroutine lain bisa
	// sudah membuat state yang sama lebih dulu.
	if ip == nil {
		ip = l.seedIP(ds.day, ipHash)
		sh.mu.Lock()
		if existing := sh.states[ipHash]; existing != nil {
			ip = existing
		} else {
			sh.states[ipHash] = ip
		}
		sh.mu.Unlock()
	}

	sh.mu.Lock()
	fn(ip)
	sh.mu.Unlock()
}

// seedIP membaca counter awal satu IP dari usage_ip. Tidak memegang lock shard.
func (l *Limits) seedIP(day, ipHash string) *ipState {
	var bytes, tracks int64
	if l.db != nil {
		b, t, err := store.UsageIPToday(l.db, day, ipHash)
		if err != nil {
			slog.Warn("limits: seed usage_ip gagal", "day", day, "err", err)
		} else {
			bytes, tracks = b, t
		}
	}
	return &ipState{
		tracks:        make(map[string]struct{}),
		bytes:         bytes,
		seededTracks:  tracks,
		writtenBytes:  bytes,
		writtenTracks: tracks,
	}
}

// withKey sama dengan withIP untuk tabel usage.
func (l *Limits) withKey(ds *dayState, keyID int64, fn func(*keyState)) {
	sh := &ds.keys[shardIndex64(keyID)]
	sh.mu.Lock()
	ks := sh.states[keyID]
	sh.mu.Unlock()

	if ks == nil {
		ks = l.seedKey(ds.day, keyID)
		sh.mu.Lock()
		if existing := sh.states[keyID]; existing != nil {
			ks = existing
		} else {
			sh.states[keyID] = ks
		}
		sh.mu.Unlock()
	}

	sh.mu.Lock()
	fn(ks)
	sh.mu.Unlock()
}

// seedKey membaca counter awal satu key dari usage tanpa memegang lock shard.
func (l *Limits) seedKey(day string, keyID int64) *keyState {
	var bytes, tracks int64
	if l.db != nil {
		b, t, err := store.UsageToday(l.db, keyID, day)
		if err != nil {
			slog.Warn("limits: seed usage gagal", "day", day, "key", keyID, "err", err)
		} else {
			bytes, tracks = b, t
		}
	}
	return &keyState{
		tracks:        make(map[string]struct{}),
		bytes:         bytes,
		seededTracks:  tracks,
		writtenBytes:  bytes,
		writtenTracks: tracks,
	}
}

// flushLoop menulis delta ke DB tiap flushEvery dan ikut memeriksa pergantian
// hari, supaya flush hari lama tidak menunggu request berikutnya.
func (l *Limits) flushLoop() {
	defer close(l.stopped)
	ticker := time.NewTicker(l.flushEvery)
	defer ticker.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-ticker.C:
			ds := l.stateNow()
			if err := l.flushDay(ds); err != nil {
				slog.Warn("limits: flush gagal", "day", ds.day, "err", err)
			}
			l.refreshSettings()
		}
	}
}

// flushDay menulis delta semua counter hari ds ke usage dan usage_ip.
//
// Delta = total absolut sekarang - total yang sudah tertulis. Karena itu flush
// bisa dipanggil sesering apa pun (ticker, pergantian hari, Close) tanpa
// menggandakan angka. Delta diambil di bawah lock shard, penulisan DB dilakukan
// setelah lock dilepas supaya jalur request tidak menunggu SQLite.
func (l *Limits) flushDay(ds *dayState) error {
	if l == nil || ds == nil {
		return nil
	}
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	if l.db == nil {
		return nil
	}

	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// usage: satu baris per key.
	for i := range ds.keys {
		sh := &ds.keys[i]
		type pending struct {
			id                    int64
			bytes, tracks         int64
			prevBytes, prevTracks int64
		}
		var work []pending
		sh.mu.Lock()
		for id, ks := range sh.states {
			total := ks.seededTracks + int64(len(ks.tracks))
			db, dt := ks.bytes-ks.writtenBytes, total-ks.writtenTracks
			if db == 0 && dt == 0 {
				continue
			}
			work = append(work, pending{id, db, dt, ks.writtenBytes, ks.writtenTracks})
			ks.writtenBytes, ks.writtenTracks = ks.bytes, total
		}
		sh.mu.Unlock()
		for _, w := range work {
			if err := store.AddUsage(l.db, w.id, ds.day, w.bytes, w.tracks); err != nil {
				keep(err)
				sh.mu.Lock()
				if ks := sh.states[w.id]; ks != nil {
					ks.writtenBytes, ks.writtenTracks = w.prevBytes, w.prevTracks
				}
				sh.mu.Unlock()
			}
		}
	}

	// usage_ip: satu baris per ip_hash. Tabel inilah sumber total budget.
	for i := range ds.ip {
		sh := &ds.ip[i]
		type pending struct {
			ipHash                string
			bytes, tracks         int64
			prevBytes, prevTracks int64
		}
		var work []pending
		sh.mu.Lock()
		for ipHash, ip := range sh.states {
			total := ip.seededTracks + int64(len(ip.tracks))
			db, dt := ip.bytes-ip.writtenBytes, total-ip.writtenTracks
			if db == 0 && dt == 0 {
				continue
			}
			work = append(work, pending{ipHash, db, dt, ip.writtenBytes, ip.writtenTracks})
			ip.writtenBytes, ip.writtenTracks = ip.bytes, total
		}
		sh.mu.Unlock()
		for _, w := range work {
			if err := store.AddUsageIP(l.db, ds.day, w.ipHash, w.bytes, w.tracks); err != nil {
				keep(err)
				sh.mu.Lock()
				if ip := sh.states[w.ipHash]; ip != nil {
					ip.writtenBytes, ip.writtenTracks = w.prevBytes, w.prevTracks
				}
				sh.mu.Unlock()
			}
		}
	}
	return firstErr
}

// settingsNow mengembalikan settings terbaru. Nilai di-cache ≤1 detik
// (settingsMaxAge) mengikuti cache store; reload memakai TryLock sehingga jalur
// request tidak pernah memblokir.
func (l *Limits) settingsNow() store.Settings {
	if s := l.settings.Load(); s != nil &&
		time.Since(time.Unix(0, l.settingsAt.Load())) < settingsMaxAge {
		return *s
	}
	return l.refreshSettings()
}

func (l *Limits) refreshSettings() store.Settings {
	if l.settingsMu.TryLock() {
		if l.db != nil && l.cfg != nil {
			if fresh, err := store.LoadSettings(l.db, l.cfg); err == nil {
				l.settings.Store(&fresh)
			} else {
				slog.Warn("limits: muat ulang settings gagal", "err", err)
			}
		}
		l.settingsAt.Store(time.Now().UnixNano())
		l.settingsMu.Unlock()
	}
	if s := l.settings.Load(); s != nil {
		return *s
	}
	return store.DefaultSettings
}

// shardIndex memilih shard dari ip_hash dengan FNV-1a tanpa alokasi.
func shardIndex(s string) int {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return int(h & shardMask)
}

// shardIndex64 memilih shard untuk key id.
func shardIndex64(id int64) int {
	h := uint32(uint64(id) ^ (uint64(id) >> 32))
	h *= 2654435761
	return int(h & shardMask)
}

// nextWIBMidnight mengembalikan 00:00 WIB berikutnya.
func nextWIBMidnight(t time.Time) time.Time {
	lt := t.In(config.WIB)
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, config.WIB).AddDate(0, 0, 1)
}
