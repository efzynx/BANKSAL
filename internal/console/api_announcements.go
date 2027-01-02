package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

type announcementHub struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func newAnnouncementHub() *announcementHub {
	return &announcementHub{subs: make(map[chan []byte]struct{})}
}

func (h *announcementHub) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 8)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		close(ch)
		h.mu.Unlock()
	}
}

func (h *announcementHub) broadcast(payload []byte) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- payload:
		default:
		}
	}
}

func (s *server) handleAPIAnnouncementsList(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	platform := strings.TrimSpace(r.URL.Query().Get("platform"))
	since, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
	isOwner := strings.EqualFold(string(u.Role), "owner")
	list, unread, err := store.ListActiveAnnouncementsForUser(s.db, u.ID, string(u.Tier), isOwner, platform, since)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to load announcements"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"announcements": list,
		"unread_count":  unread,
	})
}

func (s *server) handleAPIAnnouncementsStream(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch, unsub := s.annHub.subscribe()
	defer unsub()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case msg, open := <-ch:
			if !open {
				return
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

func (s *server) handleAPIAnnouncementRead(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid announcement id"})
		return
	}
	if err := store.MarkAnnouncementRead(s.db, id, u.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to update read state"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAPIAnnouncementDismiss(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid announcement id"})
		return
	}
	if err := store.DismissAnnouncement(s.db, id, u.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to dismiss announcement"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAPIPushVAPIDKey(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	keys, err := loadOrCreateVAPIDKeys(s.db)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to initialize VAPID key"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"public_key": keys.publicKey})
}

func (s *server) handleAPIPushSubscribe(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256DH string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid subscription payload"})
		return
	}
	if !isAllowedWebPushEndpoint(body.Endpoint) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unsupported push service endpoint"})
		return
	}
	err := store.UpsertWebPushSubscription(s.db, &store.WebPushSubscription{
		UserID:    u.ID,
		Endpoint:  body.Endpoint,
		P256DH:    body.Keys.P256DH,
		Auth:      body.Keys.Auth,
		UserAgent: r.UserAgent(),
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAPIPushUnsubscribe(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return
	}
	_ = store.DeleteWebPushSubscription(s.db, u.ID, body.Endpoint)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAPIAdminAnnouncementsList(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	list, err := store.ListAdminAnnouncements(s.db)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to list announcements"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"announcements": list})
}

func (s *server) handleAPIAdminAnnouncementsCreate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		store.Announcement
		PublishNow bool `json:"publish_now"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
		return
	}
	body.CreatedBy = &u.ID
	if body.PublishNow {
		now := s.now().Unix()
		body.PublishedAt = &now
	}
	created, err := store.CreateAnnouncement(s.db, &body.Announcement)
	if err != nil {
		status := http.StatusBadRequest
		if !errors.Is(err, store.ErrInvalid) {
			status = http.StatusInternalServerError
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	store.LogEventUser(s.db, "admin_announcement_create", &u.ID, nil, nil, fmt.Sprintf("id=%d kind=%s publish=%v", created.ID, created.Kind, body.PublishNow))
	pushSent := 0
	if body.PublishNow {
		s.notifyAnnouncementPublished(created)
		if created.SendPush {
			pushSent = s.dispatchWebPush(created, 0)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"announcement": created,
		"push_sent":    pushSent,
	})
}

func (s *server) handleAPIAdminAnnouncementsUpdate(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid announcement id"})
		return
	}
	var body store.Announcement
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
		return
	}
	body.ID = id
	updated, err := store.UpdateAnnouncement(s.db, &body)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "announcement not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	store.LogEventUser(s.db, "admin_announcement_update", &u.ID, nil, nil, fmt.Sprintf("id=%d", id))
	if updated.PublishedAt != nil {
		s.notifyAnnouncementPublished(updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{"announcement": updated})
}

func (s *server) handleAPIAdminAnnouncementsPublish(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid announcement id"})
		return
	}
	ann, err := store.PublishAnnouncement(s.db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "announcement not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	store.LogEventUser(s.db, "admin_announcement_publish", &u.ID, nil, nil, fmt.Sprintf("id=%d audience=%s", id, ann.Audience))
	s.notifyAnnouncementPublished(ann)
	pushSent := 0
	if ann.SendPush {
		pushSent = s.dispatchWebPush(ann, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"announcement": ann,
		"push_sent":    pushSent,
	})
}

func (s *server) handleAPIAdminAnnouncementsDelete(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid announcement id"})
		return
	}
	if err := store.DeleteAnnouncement(s.db, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "announcement not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}
	store.LogEventUser(s.db, "admin_announcement_delete", &u.ID, nil, nil, fmt.Sprintf("id=%d", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleAPIAdminAnnouncementsTestPush(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		TitleEN string `json:"title_en"`
		TitleID string `json:"title_id"`
		BodyEN  string `json:"body_en"`
		BodyID  string `json:"body_id"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body)
	sample := &store.Announcement{
		ID:       0,
		TitleEN:  firstNonEmpty(body.TitleEN, "BANKSAL Test Notification"),
		TitleID:  firstNonEmpty(body.TitleID, "Uji Notifikasi BANKSAL"),
		BodyEN:   firstNonEmpty(body.BodyEN, "Web Push is working for your owner account."),
		BodyID:   firstNonEmpty(body.BodyID, "Web Push aktif untuk akun Owner Anda."),
		Severity: "info",
		Kind:     "general",
		Audience: "owner",
	}
	sent := s.dispatchWebPush(sample, u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"push_sent": sent})
}

func (s *server) notifyAnnouncementPublished(ann *store.Announcement) {
	if ann == nil {
		return
	}
	if b, err := json.Marshal(map[string]any{
		"type":       "announcement",
		"id":         ann.ID,
		"updated_at": ann.UpdatedAt,
		"severity":   ann.Severity,
		"kind":       ann.Kind,
	}); err == nil {
		s.annHub.broadcast(b)
	}
}
