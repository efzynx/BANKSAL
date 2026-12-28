package console

import (
	"crypto/sha256"
	"encoding/hex"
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
	liveMaxEntries  = 1024
	liveHistoryMax  = 60
)

type liveHistoryPoint struct {
	AtUnix        int64 `json:"at_unix"`
	ActiveUsers   int   `json:"active_users"`
	ActiveStreams int64 `json:"active_streams"`
}

type liveKey struct {
	userID int64
	source string
	device string
}

type liveEntry struct {
	stat      store.ActiveListenerStat
	dev       store.ActiveDeviceStat
	isPrivate bool
	ownerID   int64
	streams   int
}

type liveTracker struct {
	mu            sync.Mutex
	nowFn         func() time.Time
	activeStreams atomic.Int64
	entries       map[liveKey]*liveEntry
	history       []liveHistoryPoint
}

func newLiveTracker(nowFn func() time.Time) *liveTracker {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &liveTracker{
		nowFn:   nowFn,
		entries: make(map[liveKey]*liveEntry),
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

func liveCredFromRequest(r *http.Request, sessToken, source string) (credKind, credID, credLabel, credHint string) {
	if r != nil {
		if tok := apiTokenFromContext(r.Context()); tok != nil {
			return "token", tok.ID, tok.Name, ""
		}
	}
	devID := ""
	if trimmed := strings.TrimSpace(sessToken); trimmed != "" {
		sum := sha256.Sum256([]byte(trimmed))
		devID = "sess:" + hex.EncodeToString(sum[:6])
	}
	switch store.NormalizeClientSource(source) {
	case "web", "pwa":
		if devID == "" {
			devID = "web"
		}
		return "session", devID, "Web Console", ""
	default:
		if devID == "" {
			devID = source
		}
		return "session", devID, "", ""
	}
}

func (lt *liveTracker) pruneLocked(nowUnix int64) {
	cutoff := nowUnix - int64(liveListenerTTL/time.Second)
	for k, e := range lt.entries {
		if e.streams <= 0 && e.stat.LastActiveAt < cutoff {
			delete(lt.entries, k)
		}
	}
	for len(lt.entries) > liveMaxEntries {
		var oldestKey liveKey
		found := false
		oldestTs := nowUnix + 1
		for k, e := range lt.entries {
			if e.streams == 0 && e.stat.LastActiveAt < oldestTs {
				oldestTs = e.stat.LastActiveAt
				oldestKey = k
				found = true
			}
		}
		if !found {
			break
		}
		delete(lt.entries, oldestKey)
	}
}

func (lt *liveTracker) uniqueUsersLocked() int {
	seen := make(map[int64]struct{}, len(lt.entries))
	for k := range lt.entries {
		seen[k.userID] = struct{}{}
	}
	return len(seen)
}

func (lt *liveTracker) touchLocked(u *store.User, source, credKind, credID, credLabel, credHint string, t *store.Track) *liveEntry {
	nowUnix := lt.nowFn().Unix()
	lt.pruneLocked(nowUnix)
	normSrc := store.NormalizeClientSource(source)
	devKey := strings.TrimSpace(credID)
	if devKey == "" {
		devKey = normSrc
	}
	k := liveKey{userID: u.ID, source: normSrc, device: devKey}
	e, ok := lt.entries[k]
	if !ok {
		e = &liveEntry{}
		lt.entries[k] = e
	}
	disp := u.DisplayName
	if disp == "" {
		disp = u.Username
	}
	e.stat.UserID = u.ID
	e.stat.Username = u.Username
	e.stat.DisplayName = disp
	e.stat.SourceClient = normSrc
	e.stat.LastActiveAt = nowUnix

	e.dev.SourceClient = normSrc
	if credKind != "" {
		e.dev.CredentialKind = credKind
	}
	if credID != "" {
		e.dev.CredentialID = credID
	}
	if credLabel != "" {
		e.dev.DeviceLabel = credLabel
	} else if e.dev.DeviceLabel == "" {
		e.dev.DeviceLabel = normSrc
	}
	if credHint != "" {
		e.dev.CredentialHint = credHint
	}
	e.dev.LastActiveAt = nowUnix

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
		e.dev.TrackTitle = t.Title
		e.dev.TrackArtist = t.Artist
	}
	return e
}

func (lt *liveTracker) recordSampleLocked(nowUnix int64, users int, streams int64, keepPeak bool) {
	bucket := (nowUnix / 60) * 60
	if n := len(lt.history); n > 0 && lt.history[n-1].AtUnix == bucket {
		if keepPeak {
			if users > lt.history[n-1].ActiveUsers {
				lt.history[n-1].ActiveUsers = users
			}
			if streams > lt.history[n-1].ActiveStreams {
				lt.history[n-1].ActiveStreams = streams
			}
		} else {
			lt.history[n-1].ActiveUsers = users
			lt.history[n-1].ActiveStreams = streams
		}
		return
	}
	lt.history = append(lt.history, liveHistoryPoint{
		AtUnix:        bucket,
		ActiveUsers:   users,
		ActiveStreams: streams,
	})
	if len(lt.history) > liveHistoryMax {
		lt.history = lt.history[len(lt.history)-liveHistoryMax:]
	}
}

func (lt *liveTracker) record(u *store.User, source string, t *store.Track) {
	lt.recordDevice(u, source, "session", source, "", "", t)
}

func (lt *liveTracker) recordDevice(u *store.User, source, credKind, credID, credLabel, credHint string, t *store.Track) {
	if lt == nil || u == nil {
		return
	}
	lt.mu.Lock()
	lt.touchLocked(u, source, credKind, credID, credLabel, credHint, t)
	lt.recordSampleLocked(lt.nowFn().Unix(), lt.uniqueUsersLocked(), lt.activeStreams.Load(), true)
	lt.mu.Unlock()
}

func (lt *liveTracker) beginStream(u *store.User, source string, t *store.Track) func() {
	return lt.beginStreamDevice(u, source, "session", source, "", "", t)
}

func (lt *liveTracker) beginStreamDevice(u *store.User, source, credKind, credID, credLabel, credHint string, t *store.Track) func() {
	if lt == nil || u == nil {
		return func() {}
	}
	normSrc := store.NormalizeClientSource(source)
	devKey := strings.TrimSpace(credID)
	if devKey == "" {
		devKey = normSrc
	}
	k := liveKey{userID: u.ID, source: normSrc, device: devKey}

	lt.activeStreams.Add(1)
	lt.mu.Lock()
	e := lt.touchLocked(u, source, credKind, credID, credLabel, credHint, t)
	e.streams++
	e.stat.ActiveStream = true
	e.dev.ActiveStream = true
	lt.recordSampleLocked(lt.nowFn().Unix(), lt.uniqueUsersLocked(), lt.activeStreams.Load(), true)
	lt.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			lt.activeStreams.Add(-1)
			lt.mu.Lock()
			if cur, ok := lt.entries[k]; ok {
				if cur.streams > 0 {
					cur.streams--
				}
				cur.stat.ActiveStream = cur.streams > 0
				cur.dev.ActiveStream = cur.streams > 0
				nowU := lt.nowFn().Unix()
				cur.stat.LastActiveAt = nowU
				cur.dev.LastActiveAt = nowU
			}
			lt.recordSampleLocked(lt.nowFn().Unix(), lt.uniqueUsersLocked(), lt.activeStreams.Load(), true)
			lt.mu.Unlock()
		})
	}
}

func (lt *liveTracker) recordAndHistory(activeUsers int, activeStreams int64) []liveHistoryPoint {
	if lt == nil {
		return nil
	}
	nowUnix := lt.nowFn().Unix()
	cutoff := ((nowUnix / 60) * 60) - int64(liveHistoryMax-1)*60
	lt.mu.Lock()
	lt.recordSampleLocked(nowUnix, activeUsers, activeStreams, true)
	out := make([]liveHistoryPoint, 0, len(lt.history))
	for _, pt := range lt.history {
		if pt.AtUnix >= cutoff {
			out = append(out, pt)
		}
	}
	lt.mu.Unlock()
	return out
}

func (lt *liveTracker) snapshot(viewerID int64) (int64, []store.ActiveListenerStat) {
	if lt == nil {
		return 0, nil
	}
	nowUnix := lt.nowFn().Unix()
	lt.mu.Lock()
	lt.pruneLocked(nowUnix)
	byUser := make(map[int64]store.ActiveListenerStat, len(lt.entries))
	for _, e := range lt.entries {
		row := e.stat
		if e.isPrivate && e.ownerID != viewerID {
			row.TrackTitle = ""
			row.TrackArtist = ""
		}
		if cur, ok := byUser[row.UserID]; ok {
			if row.ActiveStream && !cur.ActiveStream || (row.ActiveStream == cur.ActiveStream && row.LastActiveAt > cur.LastActiveAt) {
				row.ActiveStream = row.ActiveStream || cur.ActiveStream
				byUser[row.UserID] = row
			} else if row.ActiveStream {
				cur.ActiveStream = true
				byUser[row.UserID] = cur
			}
		} else {
			byUser[row.UserID] = row
		}
	}
	lt.mu.Unlock()
	out := make([]store.ActiveListenerStat, 0, len(byUser))
	for _, row := range byUser {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ActiveStream != out[j].ActiveStream {
			return out[i].ActiveStream
		}
		return out[i].LastActiveAt > out[j].LastActiveAt
	})
	return lt.activeStreams.Load(), out
}

func (lt *liveTracker) userDevices(userID int64) []store.ActiveDeviceStat {
	if lt == nil || userID <= 0 {
		return nil
	}
	nowUnix := lt.nowFn().Unix()
	lt.mu.Lock()
	lt.pruneLocked(nowUnix)
	out := make([]store.ActiveDeviceStat, 0, 4)
	for k, e := range lt.entries {
		if k.userID != userID {
			continue
		}
		out = append(out, e.dev)
	}
	lt.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].ActiveStream != out[j].ActiveStream {
			return out[i].ActiveStream
		}
		return out[i].LastActiveAt > out[j].LastActiveAt
	})
	return out
}
