package console

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
	"github.com/efzynx/banksal/internal/updater"
)

const (
	settingUpdateChannel    = "update_channel"
	settingUpdateAutoCheck  = "update_auto_check"
	settingUpdateSkippedTag = "update_skipped_tag"
	settingUpdateCacheStb   = "update_cache_stable"
	settingUpdateCacheBeta  = "update_cache_beta"
	settingUpdateEtagStb    = "update_etag_stable"
	settingUpdateEtagBeta   = "update_etag_beta"
	settingUpdateLastTryStb = "update_last_try_stable"
	settingUpdateLastTryBta = "update_last_try_beta"
)

type updateJobState struct {
	mu      sync.Mutex
	running bool
	stage   string
	target  string
	sha256  string
	backup  string
	err     string
	updated int64
}

func (j *updateJobState) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return map[string]any{
		"running":    j.running,
		"stage":      j.stage,
		"target_tag": j.target,
		"sha256":     j.sha256,
		"backup":     j.backup,
		"error":      j.err,
		"updated_at": j.updated,
	}
}

func (j *updateJobState) set(running bool, stage, errMsg string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.running = running
	j.stage = stage
	j.err = errMsg
	j.updated = time.Now().Unix()
}

func channelKeys(ch updater.Channel) (cacheKey, etagKey, lastTryKey string) {
	if ch == updater.ChannelBeta {
		return settingUpdateCacheBeta, settingUpdateEtagBeta, settingUpdateLastTryBta
	}
	return settingUpdateCacheStb, settingUpdateEtagStb, settingUpdateLastTryStb
}

func (s *server) readUpdateConfig() (updater.Channel, bool, string) {
	chRaw, _ := store.GetRawSetting(s.db, settingUpdateChannel)
	autoRaw, _ := store.GetRawSetting(s.db, settingUpdateAutoCheck)
	skip, _ := store.GetRawSetting(s.db, settingUpdateSkippedTag)
	auto := autoRaw != "0" && !strings.EqualFold(autoRaw, "false")
	return updater.ParseChannel(chRaw), auto, skip
}

func (s *server) handleAPIAdminUpdateStatus(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	ch, auto, skip := s.readUpdateConfig()
	cacheKey, _, _ := channelKeys(ch)
	exe, _ := os.Executable()
	canUpdate, blocked := updater.SelfUpdateEligibility(Version, exe)

	var cached *updater.CheckResult
	if raw, err := store.GetRawSetting(s.db, cacheKey); err == nil && raw != "" {
		var tmp updater.CheckResult
		if json.Unmarshal([]byte(raw), &tmp) == nil {
			tmp.FromCache = true
			tmp.CurrentVersion = Version
			tmp.CanSelfUpdate = canUpdate
			tmp.BlockedReason = blocked
			tmp.SignatureReady = strings.TrimSpace(updater.ReleaseMinisignPublicKey) != ""
			cached = &tmp
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"current_version": Version,
		"channel":         ch,
		"auto_check":      auto,
		"skipped_tag":     skip,
		"can_self_update": canUpdate,
		"blocked_reason":  blocked,
		"signature_ready": strings.TrimSpace(updater.ReleaseMinisignPublicKey) != "",
		"result":          cached,
		"job":             s.updateJob.snapshot(),
	})
}

func (s *server) handleAPIAdminUpdateSettingsPut(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		Channel    *string `json:"channel"`
		AutoCheck  *bool   `json:"auto_check"`
		SkippedTag *string `json:"skipped_tag"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
		return
	}
	if body.Channel != nil {
		next := updater.ParseChannel(*body.Channel)
		prevRaw, _ := store.GetRawSetting(s.db, settingUpdateChannel)
		_ = store.SetRawSetting(s.db, settingUpdateChannel, string(next))
		if string(updater.ParseChannel(prevRaw)) != string(next) {
			_ = store.SetRawSetting(s.db, settingUpdateSkippedTag, "")
		}
	}
	if body.AutoCheck != nil {
		val := "0"
		if *body.AutoCheck {
			val = "1"
		}
		_ = store.SetRawSetting(s.db, settingUpdateAutoCheck, val)
	}
	if body.SkippedTag != nil {
		_ = store.SetRawSetting(s.db, settingUpdateSkippedTag, strings.TrimSpace(*body.SkippedTag))
	}
	ch, auto, skip := s.readUpdateConfig()
	store.LogEventUser(s.db, "admin_update_settings", &u.ID, nil, nil, fmt.Sprintf("channel=%s auto=%v", ch, auto))
	writeJSON(w, http.StatusOK, map[string]any{
		"channel":     ch,
		"auto_check":  auto,
		"skipped_tag": skip,
	})
}

func (s *server) handleAPIAdminUpdateCheck(w http.ResponseWriter, r *http.Request, _ auth.Session, _ *store.User) {
	var body struct {
		Force bool `json:"force"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body)

	ch, _, _ := s.readUpdateConfig()
	cacheKey, etagKey, lastTryKey := channelKeys(ch)
	exe, _ := os.Executable()
	now := s.now().Unix()

	var cached *updater.CheckResult
	if raw, err := store.GetRawSetting(s.db, cacheKey); err == nil && raw != "" {
		var tmp updater.CheckResult
		if json.Unmarshal([]byte(raw), &tmp) == nil {
			cached = &tmp
		}
	}

	if cached != nil && !body.Force && now-cached.CheckedAt < int64(updater.CacheTTL.Seconds()) {
		cached.FromCache = true
		writeJSON(w, http.StatusOK, cached)
		return
	}
	if body.Force {
		lastRaw, _ := store.GetRawSetting(s.db, lastTryKey)
		last, _ := strconv.ParseInt(lastRaw, 10, 64)
		if now-last < int64(updater.ManualMinInterval.Seconds()) && cached != nil {
			cached.FromCache = true
			writeJSON(w, http.StatusOK, cached)
			return
		}
	}
	_ = store.SetRawSetting(s.db, lastTryKey, strconv.FormatInt(now, 10))
	etag, _ := store.GetRawSetting(s.db, etagKey)

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, nextEtag, _ := updater.FetchLatest(ctx, updater.NewHTTPClient(), ch, Version, etag, exe)
	if res.Status == "not_modified" && cached != nil {
		cached.CheckedAt = now
		cached.FromCache = true
		if b, err := json.Marshal(cached); err == nil {
			_ = store.SetRawSetting(s.db, cacheKey, string(b))
		}
		writeJSON(w, http.StatusOK, cached)
		return
	}
	if nextEtag != "" {
		_ = store.SetRawSetting(s.db, etagKey, nextEtag)
	}
	if res.Status != "error" && res.Status != "rate_limited" {
		if b, err := json.Marshal(res); err == nil {
			_ = store.SetRawSetting(s.db, cacheKey, string(b))
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleAPIAdminUpdateInstall(w http.ResponseWriter, r *http.Request, _ auth.Session, u *store.User) {
	var body struct {
		TagName     string `json:"tag_name"`
		AckBetaRisk bool   `json:"ack_beta_risk"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON body"})
		return
	}
	exe, err := os.Executable()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "cannot locate server executable"})
		return
	}
	if ok, reason := updater.SelfUpdateEligibility(Version, exe); !ok {
		writeJSON(w, http.StatusConflict, apiError{Error: "self-update unavailable: " + reason})
		return
	}
	ch, _, _ := s.readUpdateConfig()
	if ch == updater.ChannelBeta && !body.AckBetaRisk {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "beta risk acknowledgement required"})
		return
	}
	cacheKey, _, _ := channelKeys(ch)
	raw, _ := store.GetRawSetting(s.db, cacheKey)
	var cached updater.CheckResult
	if raw == "" || json.Unmarshal([]byte(raw), &cached) != nil || cached.Release == nil {
		writeJSON(w, http.StatusConflict, apiError{Error: "run update check before installing"})
		return
	}
	if strings.TrimSpace(body.TagName) != cached.Release.TagName {
		writeJSON(w, http.StatusConflict, apiError{Error: "target tag does not match latest checked release"})
		return
	}
	if cached.Status != "update_available" {
		writeJSON(w, http.StatusConflict, apiError{Error: "release is not eligible for install"})
		return
	}

	s.updateJob.mu.Lock()
	if s.updateJob.running {
		s.updateJob.mu.Unlock()
		writeJSON(w, http.StatusConflict, apiError{Error: "update already running"})
		return
	}
	s.updateJob.running = true
	s.updateJob.stage = "downloading"
	s.updateJob.target = cached.Release.TagName
	s.updateJob.err = ""
	s.updateJob.updated = time.Now().Unix()
	s.updateJob.mu.Unlock()

	rel := cached.Release
	uid := u.ID
	go s.runServerUpdate(exe, rel, ch, uid)

	writeJSON(w, http.StatusAccepted, s.updateJob.snapshot())
}

func (s *server) handleAPIAdminUpdateJob(w http.ResponseWriter, _ *http.Request, _ auth.Session, _ *store.User) {
	writeJSON(w, http.StatusOK, s.updateJob.snapshot())
}

func (s *server) runServerUpdate(exe string, rel *updater.ReleaseInfo, ch updater.Channel, ownerID int64) {
	workDir := filepath.Join(filepath.Dir(exe), ".banksal-update-tmp")
	defer os.RemoveAll(workDir)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	archivePath, sumHex, err := updater.DownloadAndVerify(
		ctx,
		updater.NewHTTPClient(),
		rel,
		workDir,
		updater.ReleaseMinisignPublicKey,
		updater.GitHubRepo,
		Version,
	)
	if err != nil {
		s.updateJob.set(false, "failed", err.Error())
		store.LogEventUser(s.db, "admin_update_failed", &ownerID, nil, nil, err.Error())
		return
	}

	s.updateJob.mu.Lock()
	s.updateJob.sha256 = sumHex
	s.updateJob.stage = "extracting"
	s.updateJob.updated = time.Now().Unix()
	s.updateJob.mu.Unlock()

	stagedBin := filepath.Join(filepath.Dir(exe), ".banksal.new")
	if err := updater.ExtractBinary(archivePath, stagedBin); err != nil {
		s.updateJob.set(false, "failed", err.Error())
		store.LogEventUser(s.db, "admin_update_failed", &ownerID, nil, nil, err.Error())
		return
	}

	s.updateJob.set(true, "backing_up_db", "")
	backupPath := filepath.Join(filepath.Dir(s.cfg.DBPath), fmt.Sprintf("pre-update-%s-%d.db", rel.Version, time.Now().Unix()))
	if err := store.BackupTo(s.db, backupPath); err != nil {
		_ = os.Remove(stagedBin)
		s.updateJob.set(false, "failed", "database backup failed: "+err.Error())
		return
	}

	s.updateJob.mu.Lock()
	s.updateJob.backup = backupPath
	s.updateJob.stage = "swapping"
	s.updateJob.updated = time.Now().Unix()
	s.updateJob.mu.Unlock()

	if err := updater.SwapExecutableAtomically(exe, stagedBin); err != nil {
		_ = os.Remove(stagedBin)
		s.updateJob.set(false, "failed", err.Error())
		return
	}

	store.LogEventUser(s.db, "admin_update_applied", &ownerID, nil, nil, fmt.Sprintf("from=%s to=%s channel=%s sha256=%s", Version, rel.TagName, ch, sumHex))
	s.updateJob.set(false, "restarting", "")
	slog.Info("server update applied, exiting for supervisor restart", "from", Version, "to", rel.TagName, "backup", backupPath)
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
}
