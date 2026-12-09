package auth

import (
	"sync"
	"time"
)

// Batas produk (docs/ARCHITECTURE.md §7.5).
const (
	// LoginMaxFails adalah jumlah kegagalan beruntun sebelum jeda.
	LoginMaxFails = 5
	// LoginLockout adalah lama jeda setelah LoginMaxFails kegagalan.
	LoginLockout = 15 * time.Minute
	// KeyCreateWindow adalah jendela rate limit pembuatan key portal.
	KeyCreateWindow = time.Hour
)

// rateSweepEvery membatasi frekuensi pembersihan entri kedaluwarsa. Sapuan
// dijalankan malas saat limiter dipakai (tidak ada goroutine latar): hasilnya
// sama, tanpa risiko goroutine bocor di test.
const rateSweepEvery = time.Minute

// WindowLimiter adalah sliding window sederhana: setiap percobaan dicatat
// sebagai timestamp, dan hanya percobaan dalam jendela terakhir yang dihitung.
// Aman dipakai bersamaan (-race).
type WindowLimiter struct {
	mu        sync.Mutex
	hits      map[string][]time.Time
	now       func() time.Time
	lastSweep time.Time
}

// NewWindowLimiter merakit limiter kosong dengan jam sistem.
func NewWindowLimiter() *WindowLimiter {
	l := &WindowLimiter{hits: make(map[string][]time.Time), now: time.Now}
	l.lastSweep = l.now()
	return l
}

// SetClock mengganti sumber waktu (test). Panggil sebelum dipakai.
func (l *WindowLimiter) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.now = fn
	l.lastSweep = fn()
	l.mu.Unlock()
}

// Allow mencatat satu percobaan untuk key bila masih di bawah limit. Bila
// ditolak, retry adalah lama tunggu sampai slot paling tua keluar dari jendela.
func (l *WindowLimiter) Allow(key string, limit int, window time.Duration) (bool, time.Duration) {
	if l == nil || key == "" {
		return true, 0
	}
	if limit <= 0 {
		return false, window
	}
	if window <= 0 {
		window = time.Hour
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now, window)

	cutoff := now.Add(-window)
	hits := l.hits[key]
	keep := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= limit {
		l.hits[key] = keep
		// Slot paling tua menentukan kapan satu percobaan berikutnya boleh.
		wait := keep[0].Add(window).Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return false, wait
	}
	l.hits[key] = append(keep, now)
	return true, 0
}

// Reset membuang riwayat satu key (dipakai test dan saat pengaturan berubah).
func (l *WindowLimiter) Reset(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}

// sweepLocked membuang key yang tidak punya percobaan dalam jendela.
// Pemanggil wajib memegang lock.
func (l *WindowLimiter) sweepLocked(now time.Time, window time.Duration) {
	if now.Sub(l.lastSweep) < rateSweepEvery && now.After(l.lastSweep) {
		return
	}
	cutoff := now.Add(-window)
	for k, hits := range l.hits {
		if len(hits) == 0 {
			delete(l.hits, k)
			continue
		}
		if !hits[len(hits)-1].After(cutoff) {
			delete(l.hits, k)
		}
	}
	l.lastSweep = now
}

// LoginLimiter mencatat kegagalan beruntun per IP: LoginMaxFails kegagalan →
// jeda LoginLockout. Login sukses mereset counter.
type LoginLimiter struct {
	mu        sync.Mutex
	entries   map[string]*loginEntry
	maxFails  int
	lockout   time.Duration
	now       func() time.Time
	lastSweep time.Time
}

type loginEntry struct {
	fails       int
	lockedUntil time.Time
}

// NewLoginLimiter merakit limiter dengan batas dan lama jeda yang diberikan.
func NewLoginLimiter(maxFails int, lockout time.Duration) *LoginLimiter {
	if maxFails <= 0 {
		maxFails = LoginMaxFails
	}
	if lockout <= 0 {
		lockout = LoginLockout
	}
	l := &LoginLimiter{
		entries:  make(map[string]*loginEntry),
		maxFails: maxFails,
		lockout:  lockout,
		now:      time.Now,
	}
	l.lastSweep = l.now()
	return l
}

// SetClock mengganti sumber waktu (test). Panggil sebelum dipakai.
func (l *LoginLimiter) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.now = fn
	l.lastSweep = fn()
	l.mu.Unlock()
}

// Locked melaporkan sisa jeda untuk ip, dan 0 bila tidak sedang dijeda.
func (l *LoginLimiter) Locked(ip string) time.Duration {
	if l == nil || ip == "" {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)

	e, ok := l.entries[ip]
	if !ok || e.lockedUntil.IsZero() {
		return 0
	}
	if !now.Before(e.lockedUntil) {
		// Jeda lewat: mulai lagi dari nol supaya "beruntun" tetap bermakna.
		delete(l.entries, ip)
		return 0
	}
	return e.lockedUntil.Sub(now)
}

// Failed mencatat satu kegagalan. remaining adalah sisa percobaan sebelum jeda;
// lockedFor > 0 berarti jeda baru saja dimulai (atau sedang berjalan).
func (l *LoginLimiter) Failed(ip string) (remaining int, lockedFor time.Duration) {
	if l == nil || ip == "" {
		return l.MaxFails(), 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)

	e, ok := l.entries[ip]
	if !ok {
		e = &loginEntry{}
		l.entries[ip] = e
	}
	if !e.lockedUntil.IsZero() {
		if now.Before(e.lockedUntil) {
			return 0, e.lockedUntil.Sub(now)
		}
		e.fails = 0
		e.lockedUntil = time.Time{}
	}
	e.fails++
	if e.fails >= l.maxFails {
		e.lockedUntil = now.Add(l.lockout)
		e.fails = 0
		return 0, l.lockout
	}
	return l.maxFails - e.fails, 0
}

// Reset menghapus catatan kegagalan satu IP (login sukses).
func (l *LoginLimiter) Reset(ip string) {
	if l == nil || ip == "" {
		return
	}
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}

// MaxFails mengembalikan batas kegagalan yang berlaku.
func (l *LoginLimiter) MaxFails() int {
	if l == nil {
		return LoginMaxFails
	}
	return l.maxFails
}

// Lockout mengembalikan lama jeda yang berlaku.
func (l *LoginLimiter) Lockout() time.Duration {
	if l == nil {
		return LoginLockout
	}
	return l.lockout
}

// sweepLocked membuang entri yang tidak dijeda dan sudah lama tak dipakai.
// Pemanggil wajib memegang lock.
func (l *LoginLimiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < rateSweepEvery && now.After(l.lastSweep) {
		return
	}
	for ip, e := range l.entries {
		if !e.lockedUntil.IsZero() && now.Before(e.lockedUntil) {
			continue
		}
		// Entri tanpa jeda dibiarkan: sisa percobaan adalah state yang sah
		// sampai operator berhasil masuk. Yang dibuang hanya yang sudah jeda
		// selesai supaya tidak menahan memori tanpa arti.
		if e.fails == 0 {
			delete(l.entries, ip)
		}
	}
	l.lastSweep = now
}

// MinutesUntil membulatkan sisa jeda ke menit (minimal 1) untuk copy
// "Coba lagi dalam N menit."
func MinutesUntil(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	m := int((d + time.Minute - 1) / time.Minute)
	if m < 1 {
		m = 1
	}
	return m
}
