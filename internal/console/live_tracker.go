package console

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/efzynx/banksal/internal/store"
)

const (
	liveListenerTTL = 5 * time.Minute
	liveMaxEntries  = 512
)

type liveEntry struct {
	stat      store.ActiveListenerStat
	isPrivate bool
	ownerID   int64
	streams   int
}

type liveTracker struct {
	mu            sync.Mutex
	nowFn         func() time.Time
	activeStreams atomic.Int64
	entries       map[int64]*liveEntry
}

func newLiveTracker(nowFn func() time.Time) *liveTracker {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &liveTracker{
		nowFn:   nowFn,
		entries: make(map[int64]*liveEntry),
	}
}

func inferClientSource(r *http.Request, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return store.NormalizeClientSource(s)
	}
	if r != nil {
		if h := strings.TrimSpace(r.Header.Get("X-Banksal-Client")); h != "" {
			return store.NormalizeClientSource(h)
		}
		ua := strings.ToLower(r.UserAgent())
		switch {
		case strings.Contains(ua, "banksal-android") || strings.Contains(ua, "android"):
			return "android"
		case strings.Contains(ua, "banksal-desktop"):
			return "desktop"
		case strings.Contains(ua, "banksal-player"):
			return "native"
		}
	}
	return "web"
}

func (lt *liveTracker) pruneLocked(nowUnix int64) {
	cutoff := nowUnix - int64(liveListenerTTL/time.Second)
	for uid, e := range lt.entries {
		if e.streams <= 0 && e.stat.LastActiveAt < cutoff {
			delete(lt.entries, uid)
		}
	}
	if len(lt.entries) > liveMaxEntries {
		var oldestID int64
		var oldestTs int64 = nowUnix + 1
		for uid, e := range lt.entries {
			if e.streams == 0 && e.stat.LastActiveAt < oldestTs {
				oldestTs = e.stat.LastActiveAt
				oldestID = uid
			}
		}
		if oldestID != 0 {
			delete(lt.entries, oldestID)
		}
	}
}

func (lt *liveTracker) touchLocked(u *store.User, source string, t *store.Track) *liveEntry {
	nowUnix := lt.nowFn().Unix()
	lt.pruneLocked(nowUnix)
	e, ok := lt.entries[u.ID]
	if !ok {
		e = &liveEntry{}
		lt.entries[u.ID] = e
	}
	disp := u.DisplayName
	if disp == "" {
		disp = u.Username
	}
	e.stat.UserID = u.ID
	e.stat.Username = u.Username
	e.stat.DisplayName = disp
	e.stat.SourceClient = store.NormalizeClientSource(source)
	e.stat.LastActiveAt = nowUnix
	if t != nil {
		e.isPrivate = t.Scope == store.TrackScopePersonal &&
			t.Visibility != store.TrackVisibilityPublicStream &&
			t.Visibility != store.TrackVisibilityPublicDownload
		if t.OwnerUserID != nil {
			e.ownerID = *t.OwnerUserID
		} else {
			e.ownerID = 0
		}
		e.stat.TrackTitle = t.Title
		e.stat.TrackArtist = t.Artist
	}
	return e
}

func (lt *liveTracker) record(u *store.User, source string, t *store.Track) {
	if lt == nil || u == nil {
		return
	}
	lt.mu.Lock()
	lt.touchLocked(u, source, t)
	lt.mu.Unlock()
}

func (lt *liveTracker) beginStream(u *store.User, source string, t *store.Track) func() {
	if lt == nil || u == nil {
		return func() {}
	}
	lt.activeStreams.Add(1)
	lt.mu.Lock()
	e := lt.touchLocked(u, source, t)
	e.streams++
	e.stat.ActiveStream = true
	lt.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			lt.activeStreams.Add(-1)
			lt.mu.Lock()
			if cur, ok := lt.entries[u.ID]; ok {
				if cur.streams > 0 {
					cur.streams--
				}
				cur.stat.ActiveStream = cur.streams > 0
				cur.stat.LastActiveAt = lt.nowFn().Unix()
			}
			lt.mu.Unlock()
		})
	}
}

func (lt *liveTracker) snapshot(viewerID int64) (int64, []store.ActiveListenerStat) {
	if lt == nil {
		return 0, nil
	}
	nowUnix := lt.nowFn().Unix()
	lt.mu.Lock()
	lt.pruneLocked(nowUnix)
	out := make([]store.ActiveListenerStat, 0, len(lt.entries))
	for _, e := range lt.entries {
		row := e.stat
		if e.isPrivate && e.ownerID != viewerID {
			row.TrackTitle = ""
			row.TrackArtist = ""
		}
		out = append(out, row)
	}
	lt.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].ActiveStream != out[j].ActiveStream {
			return out[i].ActiveStream
		}
		return out[i].LastActiveAt > out[j].LastActiveAt
	})
	return lt.activeStreams.Load(), out
}
