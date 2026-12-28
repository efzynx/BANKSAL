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
