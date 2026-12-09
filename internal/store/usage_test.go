package store

import (
	"testing"
	"time"

	"github.com/efzynx/bd-addon/internal/config"
)

func TestAddUsageAccumulates(t *testing.T) {
	db := newTestDB(t)
	const day = "2026-12-09"

	if err := AddUsage(db, 7, day, 1000, 2); err != nil {
		t.Fatalf("AddUsage pertama: %v", err)
	}
	if err := AddUsage(db, 7, day, 500, 1); err != nil {
		t.Fatalf("AddUsage kedua: %v", err)
	}

	bytes, tracks, err := UsageToday(db, 7, day)
	if err != nil {
		t.Fatalf("UsageToday: %v", err)
	}
	if bytes != 1500 || tracks != 3 {
		t.Fatalf("UsageToday = (%d, %d), mau (1500, 3)", bytes, tracks)
	}

	// Hari lain dan key lain punya baris sendiri.
	if b, tr, err := UsageToday(db, 7, "2026-12-10"); err != nil || b != 0 || tr != 0 {
		t.Fatalf("UsageToday besok = (%d, %d, %v), mau (0, 0, nil)", b, tr, err)
	}
	if b, tr, err := UsageToday(db, 8, day); err != nil || b != 0 || tr != 0 {
		t.Fatalf("UsageToday key lain = (%d, %d, %v), mau (0, 0, nil)", b, tr, err)
	}

	// Delta nol tidak menulis baris apa pun.
	if err := AddUsage(db, 9, day, 0, 0); err != nil {
		t.Fatalf("AddUsage nol: %v", err)
	}
	if _, _, err := UsageToday(db, 9, day); err != nil {
		t.Fatalf("UsageToday key 9: %v", err)
	}
}

func TestAddUsageIPAndGlobalBytes(t *testing.T) {
	db := newTestDB(t)
	const day = "2026-12-09"

	for _, row := range []struct {
		ip     string
		bytes  int64
		tracks int64
	}{
		{"hash-a", 1000, 1},
		{"hash-a", 250, 2},
		{"hash-b", 5000, 3},
	} {
		if err := AddUsageIP(db, day, row.ip, row.bytes, row.tracks); err != nil {
			t.Fatalf("AddUsageIP %s: %v", row.ip, err)
		}
	}

	bytes, tracks, err := UsageIPToday(db, day, "hash-a")
	if err != nil {
		t.Fatalf("UsageIPToday: %v", err)
	}
	if bytes != 1250 || tracks != 3 {
		t.Fatalf("UsageIPToday hash-a = (%d, %d), mau (1250, 3)", bytes, tracks)
	}
	if got := GlobalBytes(db, day); got != 6250 {
		t.Fatalf("GlobalBytes = %d, mau 6250", got)
	}
	if got := GlobalBytes(db, "2026-12-10"); got != 0 {
		t.Fatalf("GlobalBytes hari lain = %d, mau 0", got)
	}

	// Input tidak sah ditolak, bukan ditulis setengah jalan.
	if err := AddUsageIP(db, "", "hash-a", 1, 1); err == nil {
		t.Fatal("AddUsageIP dengan day kosong tidak error")
	}
	if err := AddUsageIP(db, day, "", 1, 1); err == nil {
		t.Fatal("AddUsageIP dengan ip_hash kosong tidak error")
	}
	if err := AddUsageIP(db, day, "hash-a", -1, 0); err == nil {
		t.Fatal("AddUsageIP dengan delta negatif tidak error")
	}
	if err := AddUsage(db, 7, "", 1, 1); err == nil {
		t.Fatal("AddUsage dengan day kosong tidak error")
	}
}

func TestUsageSeriesFillsGaps(t *testing.T) {
	db := newTestDB(t)
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, config.WIB)

	// Dua baris di hari yang sama → dijumlahkan; satu baris dua hari lalu.
	if err := AddUsageIP(db, "2026-12-09", "hash-a", 0, 3); err != nil {
		t.Fatalf("AddUsageIP: %v", err)
	}
	if err := AddUsageIP(db, "2026-12-09", "hash-b", 0, 2); err != nil {
		t.Fatalf("AddUsageIP: %v", err)
	}
	if err := AddUsageIP(db, "2026-12-07", "hash-a", 0, 7); err != nil {
		t.Fatalf("AddUsageIP: %v", err)
	}

	series := UsageSeries(db, 7, now)
	if len(series) != 7 {
		t.Fatalf("UsageSeries mengembalikan %d hari, mau 7", len(series))
	}
	if series[0].Day != "2026-12-03" || series[6].Day != "2026-12-09" {
		t.Fatalf("rentang hari = %s..%s, mau 2026-12-03..2026-12-09", series[0].Day, series[6].Day)
	}
	want := []int64{0, 0, 0, 0, 7, 0, 5}
	for i, w := range want {
		if series[i].Tracks != w {
			t.Fatalf("series[%d] (%s) = %d, mau %d", i, series[i].Day, series[i].Tracks, w)
		}
	}

	// Hari tanpa baris benar-benar nol, bukan hilang dari deret.
	if series[3].Tracks != 0 {
		t.Fatalf("hari kosong = %d, mau 0", series[3].Tracks)
	}
}

func TestTopIPsOrder(t *testing.T) {
	db := newTestDB(t)
	const day = "2026-12-09"

	for _, row := range []struct {
		ip     string
		tracks int64
		bytes  int64
	}{
		{"hash-a", 5, 100},
		{"hash-b", 5, 900}, // seri track, byte lebih besar → di atas hash-a
		{"hash-c", 9, 50},
	} {
		if err := AddUsageIP(db, day, row.ip, row.bytes, row.tracks); err != nil {
			t.Fatalf("AddUsageIP: %v", err)
		}
	}

	top := TopIPs(db, day, 2)
	if len(top) != 2 {
		t.Fatalf("TopIPs mengembalikan %d baris, mau 2", len(top))
	}
	if top[0].IPHash != "hash-c" || top[1].IPHash != "hash-b" {
		t.Fatalf("urutan TopIPs = %s, %s; mau hash-c, hash-b", top[0].IPHash, top[1].IPHash)
	}
	if top[0].Tracks != 9 || top[0].Bytes != 50 || top[0].Day != day {
		t.Fatalf("baris teratas = %+v", top[0])
	}

	if got := TopIPs(db, "2026-12-08", 5); len(got) != 0 {
		t.Fatalf("TopIPs hari kosong = %d baris, mau 0", len(got))
	}
	if got := TopIPs(db, day, 0); len(got) != 3 {
		t.Fatalf("TopIPs limit 0 = %d baris, mau semua (3)", len(got))
	}
}

func TestUsageQueriesUseGivenDay(t *testing.T) {
	db := newTestDB(t)
	if err := AddUsageIP(db, "2024-01-01", "hash-old", 42, 1); err != nil {
		t.Fatalf("AddUsageIP: %v", err)
	}
	// Query dengan day yang diminta tidak boleh "menemukan" baris hari lain
	// (tidak ada date('now') di query).
	if got := GlobalBytes(db, "2026-12-09"); got != 0 {
		t.Fatalf("GlobalBytes hari lain = %d, mau 0", got)
	}
	if got := GlobalBytes(db, "2024-01-01"); got != 42 {
		t.Fatalf("GlobalBytes hari yang diminta = %d, mau 42", got)
	}
	if _, tracks, err := UsageIPToday(db, "2026-12-09", "hash-old"); err != nil || tracks != 0 {
		t.Fatalf("UsageIPToday hari lain = (%d, %v), mau (0, nil)", tracks, err)
	}
}
