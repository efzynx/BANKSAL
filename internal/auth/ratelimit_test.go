package auth_test

import (
	"testing"
	"time"

	"github.com/efzynx/bd-addon/internal/auth"
)

func TestWindowLimiter(t *testing.T) {
	clock := newClock()
	l := auth.NewWindowLimiter()
	l.SetClock(clock.Now)

	const limit = 5
	for i := 0; i < limit; i++ {
		if ok, wait := l.Allow("buat:1.2.3.4", limit, time.Hour); !ok {
			t.Fatalf("percobaan ke-%d ditolak (wait=%s), mau diterima", i+1, wait)
		}
	}

	ok, wait := l.Allow("buat:1.2.3.4", limit, time.Hour)
	if ok {
		t.Fatal("percobaan ke-6 harus ditolak")
	}
	if wait <= 0 || wait > time.Hour {
		t.Fatalf("wait = %s, mau 0 < wait <= 1 jam", wait)
	}

	// IP lain punya jatah sendiri.
	if ok, _ := l.Allow("buat:5.6.7.8", limit, time.Hour); !ok {
		t.Fatal("IP lain tidak boleh ikut kena limit")
	}

	// Setelah jendela bergulir, slot paling tua keluar dan percobaan diterima.
	clock.Advance(time.Hour + time.Second)
	if ok, _ := l.Allow("buat:1.2.3.4", limit, time.Hour); !ok {
		t.Fatal("setelah satu jam percobaan harus diterima lagi")
	}

	l.Reset("buat:1.2.3.4")
	for i := 0; i < limit; i++ {
		if ok, _ := l.Allow("buat:1.2.3.4", limit, time.Hour); !ok {
			t.Fatalf("setelah Reset percobaan ke-%d ditolak", i+1)
		}
	}
}

func TestWindowLimiterUnlimitedWhenLimitZeroKey(t *testing.T) {
	l := auth.NewWindowLimiter()
	if ok, _ := l.Allow("", 1, time.Hour); !ok {
		t.Fatal("key kosong (alamat tidak diketahui) tidak boleh memblokir")
	}
	if ok, _ := l.Allow("x", 0, time.Hour); ok {
		t.Fatal("limit 0 berarti tertutup, mau ditolak")
	}
}

func TestLoginLimiterLockout(t *testing.T) {
	clock := newClock()
	l := auth.NewLoginLimiter(auth.LoginMaxFails, auth.LoginLockout)
	l.SetClock(clock.Now)

	const ip = "1.2.3.4"

	// Empat kegagalan pertama: sisa percobaan turun 4,3,2,1.
	for want := auth.LoginMaxFails - 1; want >= 1; want-- {
		remaining, locked := l.Failed(ip)
		if locked != 0 {
			t.Fatalf("jeda dimulai terlalu cepat (sisa=%d locked=%s)", remaining, locked)
		}
		if remaining != want {
			t.Fatalf("sisa percobaan = %d, mau %d", remaining, want)
		}
	}

	// Kegagalan kelima memulai jeda 15 menit.
	remaining, locked := l.Failed(ip)
	if remaining != 0 || locked != auth.LoginLockout {
		t.Fatalf("kegagalan ke-5: sisa=%d locked=%s, mau 0/%s", remaining, locked, auth.LoginLockout)
	}
	if wait := l.Locked(ip); wait != auth.LoginLockout {
		t.Fatalf("Locked = %s, mau %s", wait, auth.LoginLockout)
	}

	// Selama jeda, kegagalan berikutnya tidak menambah apa pun.
	if _, locked := l.Failed(ip); locked <= 0 {
		t.Fatal("kegagalan saat jeda harus melaporkan jeda yang sedang berjalan")
	}
	if l.Locked(ip) <= 0 {
		t.Fatal("jeda hilang setelah satu kegagalan tambahan")
	}

	// IP lain tidak terpengaruh.
	if wait := l.Locked("9.9.9.9"); wait != 0 {
		t.Fatalf("IP lain ikut dijeda: %s", wait)
	}
	if remaining, locked := l.Failed("9.9.9.9"); locked != 0 || remaining != auth.LoginMaxFails-1 {
		t.Fatalf("IP lain: sisa=%d locked=%s", remaining, locked)
	}

	// Setelah 15 menit, jeda lewat dan percobaan boleh lagi.
	clock.Advance(auth.LoginLockout + time.Second)
	if wait := l.Locked(ip); wait != 0 {
		t.Fatalf("jeda masih aktif setelah 15 menit: %s", wait)
	}
	if remaining, locked := l.Failed(ip); locked != 0 || remaining != auth.LoginMaxFails-1 {
		t.Fatalf("setelah jeda: sisa=%d locked=%s", remaining, locked)
	}

	// Login sukses mereset riwayat.
	l.Reset(ip)
	if wait := l.Locked(ip); wait != 0 {
		t.Fatalf("Locked setelah Reset = %s", wait)
	}
	if remaining, _ := l.Failed(ip); remaining != auth.LoginMaxFails-1 {
		t.Fatalf("sisa percobaan setelah Reset = %d, mau %d", remaining, auth.LoginMaxFails-1)
	}
}

func TestMinutesUntil(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want int
	}{
		{0, 0},
		{time.Second, 1},
		{59 * time.Second, 1},
		{time.Minute, 1},
		{time.Minute + time.Second, 2},
		{15 * time.Minute, 15},
		{42*time.Minute + 30*time.Second, 43},
	}
	for _, tc := range cases {
		if got := auth.MinutesUntil(tc.d); got != tc.want {
			t.Errorf("MinutesUntil(%s) = %d, mau %d", tc.d, got, tc.want)
		}
	}
}
