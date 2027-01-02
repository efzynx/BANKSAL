package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type Announcement struct {
	ID           int64    `json:"id"`
	CreatedBy    *int64   `json:"created_by,omitempty"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`
	TitleEN      string   `json:"title_en"`
	TitleID      string   `json:"title_id"`
	BodyEN       string   `json:"body_en"`
	BodyID       string   `json:"body_id"`
	Severity     string   `json:"severity"`
	Kind         string   `json:"kind"`
	Audience     string   `json:"target_audience"`
	Platforms    []string `json:"target_platforms"`
	ActionLabel  string   `json:"action_label"`
	ActionURL    string   `json:"action_url"`
	NewServerURL string   `json:"new_server_url"`
	Pinned       bool     `json:"pinned"`
	Dismissible  bool     `json:"dismissible"`
	SendPush     bool     `json:"send_push"`
	StartsAt     *int64   `json:"starts_at,omitempty"`
	ExpiresAt    *int64   `json:"expires_at,omitempty"`
	PublishedAt  *int64   `json:"published_at,omitempty"`
	IsRead       bool     `json:"is_read"`
	IsDismissed  bool     `json:"is_dismissed"`
	ReadCount    int64    `json:"read_count,omitempty"`
}

type WebPushSubscription struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Endpoint  string `json:"endpoint"`
	P256DH    string `json:"p256dh"`
	Auth      string `json:"auth"`
	UserAgent string `json:"user_agent"`
	CreatedAt int64  `json:"created_at"`
	LastOKAt  int64  `json:"last_ok_at"`
}

func NormalizeSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "warning":
		return "warning"
	case "critical":
		return "critical"
	default:
		return "info"
	}
}

func NormalizeAnnouncementKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "maintenance":
		return "maintenance"
	case "migration":
		return "migration"
	case "release":
		return "release"
	default:
		return "general"
	}
}

func ParseAudience(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "all", nil
	}
	switch s {
	case "all", "tier:free", "tier:pro", "tier:premium", "owner":
		return s, nil
	default:
		return "", fmt.Errorf("%w: unsupported target_audience %q", ErrInvalid, raw)
	}
}

func NormalizeAudience(raw string) string {
	aud, err := ParseAudience(raw)
	if err != nil {
		return "all"
	}
	return aud
}

func ValidateSafeHTTPSURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("%w: URL must use https:// without embedded credentials", ErrInvalid)
	}
	return u.String(), nil
}

func ValidateMigrationServerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: migration server URL must be https:// without credentials, query, or fragment", ErrInvalid)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func normalizePlatformsJSON(list []string) (string, error) {
	if len(list) == 0 {
		return `["web","android","desktop"]`, nil
	}
	allowed := map[string]bool{"web": true, "android": true, "desktop": true}
	out := make([]string, 0, 3)
	seen := map[string]bool{}
	for _, raw := range list {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "all" {
			return `["web","android","desktop"]`, nil
		}
		if !allowed[p] {
			return "", fmt.Errorf("%w: unsupported target platform %q", ErrInvalid, raw)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func decodePlatformsJSON(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return []string{"web", "android", "desktop"}
	}
	return out
}

func matchesAudience(audience, userTier string, isOwner bool) bool {
	switch strings.ToLower(strings.TrimSpace(audience)) {
	case "", "all":
		return true
	case "owner":
		return isOwner
	case "tier:free":
		return strings.EqualFold(userTier, "free")
	case "tier:pro":
		return strings.EqualFold(userTier, "pro")
	case "tier:premium":
		return strings.EqualFold(userTier, "premium")
	default:
		return false
	}
}

func matchesPlatform(platforms []string, requested string) bool {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req == "" || req == "all" {
		return true
	}
	for _, p := range platforms {
		if strings.EqualFold(p, req) {
			return true
		}
	}
	return false
}

func CreateAnnouncement(db *sql.DB, a *Announcement) (*Announcement, error) {
	if db == nil || a == nil {
		return nil, ErrInvalid
	}
	a.TitleEN = strings.TrimSpace(a.TitleEN)
	a.TitleID = strings.TrimSpace(a.TitleID)
	a.BodyEN = strings.TrimSpace(a.BodyEN)
	a.BodyID = strings.TrimSpace(a.BodyID)
	if a.TitleEN == "" && a.TitleID == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if a.BodyEN == "" && a.BodyID == "" {
		return nil, fmt.Errorf("%w: body is required", ErrInvalid)
	}
	var err error
	if a.ActionURL, err = ValidateSafeHTTPSURL(a.ActionURL); err != nil {
		return nil, err
	}
	a.Kind = NormalizeAnnouncementKind(a.Kind)
	if a.Kind == "migration" {
		if a.NewServerURL, err = ValidateMigrationServerURL(a.NewServerURL); err != nil {
			return nil, err
		}
	} else {
		a.NewServerURL = ""
	}
	a.Severity = NormalizeSeverity(a.Severity)
	a.Audience, err = ParseAudience(a.Audience)
	if err != nil {
		return nil, err
	}
	platJSON, err := normalizePlatformsJSON(a.Platforms)
	if err != nil {
		return nil, err
	}
	a.Platforms = decodePlatformsJSON(platJSON)
	now := time.Now().Unix()
	a.CreatedAt = now
	a.UpdatedAt = now
	if a.StartsAt == nil {
		a.StartsAt = &now
	}

	res, err := db.Exec(`
		INSERT INTO announcements (
			created_by, created_at, updated_at,
			title_en, title_id, body_en, body_id,
			severity, kind, target_audience, target_platforms,
			action_label, action_url, new_server_url,
			pinned, dismissible, send_push,
			starts_at, expires_at, published_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, a.CreatedBy, a.CreatedAt, a.UpdatedAt,
		a.TitleEN, a.TitleID, a.BodyEN, a.BodyID,
		a.Severity, a.Kind, a.Audience, platJSON,
		strings.TrimSpace(a.ActionLabel), a.ActionURL, a.NewServerURL,
		boolToInt(a.Pinned), boolToInt(a.Dismissible), boolToInt(a.SendPush),
		a.StartsAt, a.ExpiresAt, a.PublishedAt)
	if err != nil {
		return nil, fmt.Errorf("store: create announcement: %w", err)
	}
	a.ID, _ = res.LastInsertId()
	return a, nil
}

func UpdateAnnouncement(db *sql.DB, a *Announcement) (*Announcement, error) {
	if db == nil || a == nil || a.ID <= 0 {
		return nil, ErrInvalid
	}
	a.TitleEN = strings.TrimSpace(a.TitleEN)
	a.TitleID = strings.TrimSpace(a.TitleID)
	a.BodyEN = strings.TrimSpace(a.BodyEN)
	a.BodyID = strings.TrimSpace(a.BodyID)
	if a.TitleEN == "" && a.TitleID == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if a.BodyEN == "" && a.BodyID == "" {
		return nil, fmt.Errorf("%w: body is required", ErrInvalid)
	}
	var err error
	if a.ActionURL, err = ValidateSafeHTTPSURL(a.ActionURL); err != nil {
		return nil, err
	}
	a.Kind = NormalizeAnnouncementKind(a.Kind)
	if a.Kind == "migration" {
		if a.NewServerURL, err = ValidateMigrationServerURL(a.NewServerURL); err != nil {
			return nil, err
		}
	} else {
		a.NewServerURL = ""
	}
	a.Severity = NormalizeSeverity(a.Severity)
	a.Audience, err = ParseAudience(a.Audience)
	if err != nil {
		return nil, err
	}
	platJSON, err := normalizePlatformsJSON(a.Platforms)
	if err != nil {
		return nil, err
	}
	a.Platforms = decodePlatformsJSON(platJSON)
	a.UpdatedAt = time.Now().Unix()

	res, err := db.Exec(`
		UPDATE announcements SET
			updated_at = ?, title_en = ?, title_id = ?, body_en = ?, body_id = ?,
			severity = ?, kind = ?, target_audience = ?, target_platforms = ?,
			action_label = ?, action_url = ?, new_server_url = ?,
			pinned = ?, dismissible = ?, send_push = ?, starts_at = ?, expires_at = ?
		WHERE id = ?
	`, a.UpdatedAt, a.TitleEN, a.TitleID, a.BodyEN, a.BodyID,
		a.Severity, a.Kind, a.Audience, platJSON,
		strings.TrimSpace(a.ActionLabel), a.ActionURL, a.NewServerURL,
		boolToInt(a.Pinned), boolToInt(a.Dismissible), boolToInt(a.SendPush),
		a.StartsAt, a.ExpiresAt, a.ID)
	if err != nil {
		return nil, fmt.Errorf("store: update announcement: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return GetAnnouncementByID(db, a.ID)
}

func PublishAnnouncement(db *sql.DB, id int64) (*Announcement, error) {
	now := time.Now().Unix()
	res, err := db.Exec(`UPDATE announcements SET published_at = ?, updated_at = ? WHERE id = ?`, now, now, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return GetAnnouncementByID(db, id)
}

func DeleteAnnouncement(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM announcements WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func GetAnnouncementByID(db *sql.DB, id int64) (*Announcement, error) {
	row := db.QueryRow(`
		SELECT a.id, a.created_by, a.created_at, a.updated_at,
		       a.title_en, a.title_id, a.body_en, a.body_id,
		       a.severity, a.kind, a.target_audience, a.target_platforms,
		       a.action_label, a.action_url, a.new_server_url,
		       a.pinned, a.dismissible, a.send_push,
		       a.starts_at, a.expires_at, a.published_at,
		       (SELECT COUNT(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.read_at > 0)
		FROM announcements a
		WHERE a.id = ?
	`, id)
	a, err := scanAdminAnnouncement(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func ListAdminAnnouncements(db *sql.DB) ([]Announcement, error) {
	rows, err := db.Query(`
		SELECT a.id, a.created_by, a.created_at, a.updated_at,
		       a.title_en, a.title_id, a.body_en, a.body_id,
		       a.severity, a.kind, a.target_audience, a.target_platforms,
		       a.action_label, a.action_url, a.new_server_url,
		       a.pinned, a.dismissible, a.send_push,
		       a.starts_at, a.expires_at, a.published_at,
		       (SELECT COUNT(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.read_at > 0)
		FROM announcements a
		ORDER BY a.pinned DESC, COALESCE(a.published_at, a.created_at) DESC, a.id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Announcement, 0)
	for rows.Next() {
		a, err := scanAdminAnnouncement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func ListActiveAnnouncementsForUser(db *sql.DB, userID int64, userTier string, isOwner bool, platform string, since int64) ([]Announcement, int, error) {
	now := time.Now().Unix()
	rows, err := db.Query(`
		SELECT a.id, a.created_by, a.created_at, a.updated_at,
		       a.title_en, a.title_id, a.body_en, a.body_id,
		       a.severity, a.kind, a.target_audience, a.target_platforms,
		       a.action_label, a.action_url, a.new_server_url,
		       a.pinned, a.dismissible, a.send_push,
		       a.starts_at, a.expires_at, a.published_at,
		       COALESCE(r.read_at, 0), COALESCE(r.dismissed_at, 0)
		FROM announcements a
		LEFT JOIN announcement_reads r
		  ON r.announcement_id = a.id AND r.user_id = ?
		WHERE a.published_at IS NOT NULL
		  AND (a.starts_at IS NULL OR a.starts_at <= ?)
		  AND (a.expires_at IS NULL OR a.expires_at > ?)
		  AND (? <= 0 OR a.updated_at >= ?)
		ORDER BY a.pinned DESC, a.published_at DESC, a.id DESC
	`, userID, now, now, since, since)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]Announcement, 0)
	unread := 0
	for rows.Next() {
		var (
			a           Announcement
			createdBy   sql.NullInt64
			platRaw     string
			pinnedInt   int
			dismissInt  int
			pushInt     int
			startsAt    sql.NullInt64
			expiresAt   sql.NullInt64
			publishedAt sql.NullInt64
			readAt      int64
			dismissedAt int64
		)
		if err := rows.Scan(
			&a.ID, &createdBy, &a.CreatedAt, &a.UpdatedAt,
			&a.TitleEN, &a.TitleID, &a.BodyEN, &a.BodyID,
			&a.Severity, &a.Kind, &a.Audience, &platRaw,
			&a.ActionLabel, &a.ActionURL, &a.NewServerURL,
			&pinnedInt, &dismissInt, &pushInt,
			&startsAt, &expiresAt, &publishedAt,
			&readAt, &dismissedAt,
		); err != nil {
			return nil, 0, err
		}
		if createdBy.Valid {
			v := createdBy.Int64
			a.CreatedBy = &v
		}
		if startsAt.Valid {
			v := startsAt.Int64
			a.StartsAt = &v
		}
		if expiresAt.Valid {
			v := expiresAt.Int64
			a.ExpiresAt = &v
		}
		if publishedAt.Valid {
			v := publishedAt.Int64
			a.PublishedAt = &v
		}
		a.Platforms = decodePlatformsJSON(platRaw)
		a.Pinned = pinnedInt != 0
		a.Dismissible = dismissInt != 0
		a.SendPush = pushInt != 0
		a.IsRead = readAt > 0
		a.IsDismissed = dismissedAt > 0

		if !matchesAudience(a.Audience, userTier, isOwner) || !matchesPlatform(a.Platforms, platform) {
			continue
		}
		if !a.IsRead {
			unread++
		}
		out = append(out, a)
	}
	return out, unread, rows.Err()
}

func MatchesAnnouncementAudience(audience, userTier string, isOwner bool) bool {
	return matchesAudience(audience, userTier, isOwner)
}

func MatchesAnnouncementPlatform(platforms []string, requested string) bool {
	return matchesPlatform(platforms, requested)
}

func GetActiveAnnouncementForUser(db *sql.DB, announcementID, userID int64, userTier string, isOwner bool) (*Announcement, error) {
	now := time.Now().Unix()
	row := db.QueryRow(`
		SELECT a.id, a.created_by, a.created_at, a.updated_at,
		       a.title_en, a.title_id, a.body_en, a.body_id,
		       a.severity, a.kind, a.target_audience, a.target_platforms,
		       a.action_label, a.action_url, a.new_server_url,
		       a.pinned, a.dismissible, a.send_push,
		       a.starts_at, a.expires_at, a.published_at, 0
		FROM announcements a
		WHERE a.id = ?
		  AND a.published_at IS NOT NULL
		  AND (a.starts_at IS NULL OR a.starts_at <= ?)
		  AND (a.expires_at IS NULL OR a.expires_at > ?)
	`, announcementID, now, now)
	ann, err := scanAdminAnnouncement(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !matchesAudience(ann.Audience, userTier, isOwner) {
		return nil, ErrNotFound
	}
	return ann, nil
}

func MarkAnnouncementRead(db *sql.DB, announcementID, userID int64) error {
	now := time.Now().Unix()
	_, err := db.Exec(`
		INSERT INTO announcement_reads(announcement_id, user_id, read_at, dismissed_at)
		VALUES (?, ?, ?, 0)
		ON CONFLICT(announcement_id, user_id) DO UPDATE SET read_at = MAX(read_at, excluded.read_at)
	`, announcementID, userID, now)
	return err
}

func DismissAnnouncement(db *sql.DB, announcementID, userID int64) error {
	now := time.Now().Unix()
	_, err := db.Exec(`
		INSERT INTO announcement_reads(announcement_id, user_id, read_at, dismissed_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(announcement_id, user_id) DO UPDATE SET
			read_at = MAX(read_at, excluded.read_at),
			dismissed_at = MAX(dismissed_at, excluded.dismissed_at)
	`, announcementID, userID, now, now)
	return err
}

func UpsertWebPushSubscription(db *sql.DB, sub *WebPushSubscription) error {
	if db == nil || sub == nil || sub.UserID <= 0 {
		return ErrInvalid
	}
	if _, err := ValidateSafeHTTPSURL(sub.Endpoint); err != nil || strings.TrimSpace(sub.P256DH) == "" || strings.TrimSpace(sub.Auth) == "" {
		return fmt.Errorf("%w: invalid web push subscription", ErrInvalid)
	}
	now := time.Now().Unix()
	_, err := db.Exec(`
		INSERT INTO web_push_subscriptions(user_id, endpoint, p256dh, auth, user_agent, created_at, last_ok_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET
			user_id = excluded.user_id,
			p256dh = excluded.p256dh,
			auth = excluded.auth,
			user_agent = excluded.user_agent,
			last_ok_at = excluded.last_ok_at
	`, sub.UserID, strings.TrimSpace(sub.Endpoint), strings.TrimSpace(sub.P256DH), strings.TrimSpace(sub.Auth), strings.TrimSpace(sub.UserAgent), now, now)
	return err
}

func DeleteWebPushSubscription(db *sql.DB, userID int64, endpoint string) error {
	_, err := db.Exec(`DELETE FROM web_push_subscriptions WHERE user_id = ? AND endpoint = ?`, userID, strings.TrimSpace(endpoint))
	return err
}

func DeleteWebPushSubscriptionByEndpoint(db *sql.DB, endpoint string) error {
	_, err := db.Exec(`DELETE FROM web_push_subscriptions WHERE endpoint = ?`, strings.TrimSpace(endpoint))
	return err
}

func ListWebPushSubscriptionsForAudience(db *sql.DB, audience string, onlyUserID int64) ([]WebPushSubscription, error) {
	rows, err := db.Query(`
		SELECT s.id, s.user_id, s.endpoint, s.p256dh, s.auth, s.user_agent, s.created_at, s.last_ok_at,
		       COALESCE(u.tier, 'free'), COALESCE(u.role, 'member')
		FROM web_push_subscriptions s
		JOIN users u ON u.id = s.user_id
		WHERE (? <= 0 OR s.user_id = ?)
	`, onlyUserID, onlyUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WebPushSubscription, 0)
	for rows.Next() {
		var (
			sub  WebPushSubscription
			tier string
			role string
		)
		if err := rows.Scan(&sub.ID, &sub.UserID, &sub.Endpoint, &sub.P256DH, &sub.Auth, &sub.UserAgent, &sub.CreatedAt, &sub.LastOKAt, &tier, &role); err != nil {
			return nil, err
		}
		isOwner := strings.EqualFold(role, "owner")
		if onlyUserID <= 0 && !matchesAudience(audience, tier, isOwner) {
			continue
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAdminAnnouncement(r rowScanner) (*Announcement, error) {
	var (
		a           Announcement
		createdBy   sql.NullInt64
		platRaw     string
		pinnedInt   int
		dismissInt  int
		pushInt     int
		startsAt    sql.NullInt64
		expiresAt   sql.NullInt64
		publishedAt sql.NullInt64
	)
	if err := r.Scan(
		&a.ID, &createdBy, &a.CreatedAt, &a.UpdatedAt,
		&a.TitleEN, &a.TitleID, &a.BodyEN, &a.BodyID,
		&a.Severity, &a.Kind, &a.Audience, &platRaw,
		&a.ActionLabel, &a.ActionURL, &a.NewServerURL,
		&pinnedInt, &dismissInt, &pushInt,
		&startsAt, &expiresAt, &publishedAt,
		&a.ReadCount,
	); err != nil {
		return nil, err
	}
	if createdBy.Valid {
		v := createdBy.Int64
		a.CreatedBy = &v
	}
	if startsAt.Valid {
		v := startsAt.Int64
		a.StartsAt = &v
	}
	if expiresAt.Valid {
		v := expiresAt.Int64
		a.ExpiresAt = &v
	}
	if publishedAt.Valid {
		v := publishedAt.Int64
		a.PublishedAt = &v
	}
	a.Platforms = decodePlatformsJSON(platRaw)
	a.Pinned = pinnedInt != 0
	a.Dismissible = dismissInt != 0
	a.SendPush = pushInt != 0
	return &a, nil
}

func GetRawSetting(db *sql.DB, key string) (string, error) {
	if db == nil {
		return "", nil
	}
	var val string
	err := db.QueryRow(`SELECT v FROM settings WHERE k = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func SetRawSetting(db *sql.DB, key, value string) error {
	if db == nil {
		return ErrInvalid
	}
	_, err := db.Exec(`
		INSERT INTO settings(k, v) VALUES (?, ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v
	`, key, value)
	return err
}

func InsertRawSettingIfAbsent(db *sql.DB, key, value string) error {
	if db == nil {
		return ErrInvalid
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO settings(k, v) VALUES (?, ?)`, key, value)
	return err
}
