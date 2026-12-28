package console

import (
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

func TestLiveTrackerPreservesSameMinutePeakOnStatsRefresh(t *testing.T) {
	now := time.Unix(1735000020, 0)
	lt := newLiveTracker(func() time.Time { return now })
	u := &store.User{ID: 7, Username: "alice", DisplayName: "Alice"}
	tr := &store.Track{ID: "t1", Title: "Song", Artist: "Artist", Scope: store.TrackScopeGlobal}

	end := lt.beginStream(u, "desktop", tr)
	now = now.Add(5 * time.Second)
	end()

	history := lt.recordAndHistory(0, 0)
	if len(history) != 1 {
		t.Fatalf("expected 1 history bucket, got %d (%+v)", len(history), history)
	}
	if history[0].ActiveStreams != 1 || history[0].ActiveUsers != 1 {
		t.Fatalf("expected stats refresh to preserve same-minute peak (users=1 streams=1), got %+v", history[0])
	}
}

func TestLiveTrackerKeepsConcurrentDevicesAndCountsUniqueUsers(t *testing.T) {
	now := time.Unix(1735000100, 0)
	lt := newLiveTracker(func() time.Time { return now })
	u := &store.User{ID: 7, Username: "alice", DisplayName: "Alice"}
	t1 := &store.Track{ID: "t1", Title: "Desktop Song", Artist: "A", Scope: store.TrackScopeGlobal}
	t2 := &store.Track{ID: "t2", Title: "Addon Song", Artist: "B", Scope: store.TrackScopeGlobal}

	endDesktop := lt.beginStreamDevice(u, "desktop", "token", "tok-1", "BANKSAL Desktop", "", t1)
	defer endDesktop()
	endAddon := lt.beginStreamDevice(u, "addon", "addon_key", "9", "Living Room", "abc123", t2)
	defer endAddon()

	streams, listeners := lt.snapshot(7)
	if streams != 2 || len(listeners) != 1 {
		t.Fatalf("expected 2 streams and 1 unique user in admin snapshot, got streams=%d users=%d", streams, len(listeners))
	}
	devs := lt.userDevices(7)
	if len(devs) != 2 {
		t.Fatalf("expected 2 concurrent devices for user 7, got %+v", devs)
	}
	if len(lt.userDevices(99)) != 0 {
		t.Fatalf("user 99 must not see user 7 devices")
	}
}
