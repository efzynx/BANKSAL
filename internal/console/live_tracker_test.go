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

func TestLiveTrackerSeparatesConcurrentWebSessions(t *testing.T) {
	now := time.Unix(1735000200, 0)
	lt := newLiveTracker(func() time.Time { return now })
	u := &store.User{ID: 7, Username: "alice", DisplayName: "Alice"}
	t1 := &store.Track{ID: "t1", Title: "Laptop Track", Artist: "A", Scope: store.TrackScopeGlobal}
	t2 := &store.Track{ID: "t2", Title: "Phone Track", Artist: "B", Scope: store.TrackScopeGlobal}

	k1, id1, lbl1, hint1 := liveCredFromRequest(nil, "session-token-alpha", "web")
	k2, id2, lbl2, hint2 := liveCredFromRequest(nil, "session-token-beta", "web")
	if id1 == id2 {
		t.Fatalf("distinct web sessions must produce distinct device IDs: %q == %q", id1, id2)
	}
	if id1 == "session-token-alpha" || id2 == "session-token-beta" {
		t.Fatalf("raw session token must never be used as credential_id")
	}

	end1 := lt.beginStreamDevice(u, "web", k1, id1, lbl1, hint1, t1)
	defer end1()
	end2 := lt.beginStreamDevice(u, "web", k2, id2, lbl2, hint2, t2)
	defer end2()

	streams, listeners := lt.snapshot(7)
	if streams != 2 || len(listeners) != 1 {
		t.Fatalf("expected 2 streams and 1 unique user, got streams=%d users=%d", streams, len(listeners))
	}
	devs := lt.userDevices(7)
	if len(devs) != 2 {
		t.Fatalf("expected 2 separate web sessions for user 7, got %+v", devs)
	}
}
