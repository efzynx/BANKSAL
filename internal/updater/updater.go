package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/blake2b"
)

const (
	GitHubRepo         = "efzynx/BANKSAL"
	ReleasesAPIURL     = "https://api.github.com/repos/efzynx/BANKSAL/releases?per_page=100"
	ChecksumsFilename  = "SHA256SUMS.txt"
	SignatureFilename  = "SHA256SUMS.txt.minisig"
	CacheTTL           = 6 * time.Hour
	ManualMinInterval  = 15 * time.Second
	MaxChecksumBytes   = 1 << 20
	MaxSignatureBytes  = 16 << 10
	MaxArchiveBytes    = 256 << 20
	MaxBinaryBytes     = 128 << 20
	MinisignEnvDisable = "BANKSAL_DISABLE_SELF_UPDATE"
)

// ReleaseMinisignPublicKey holds the embedded minisign public key (key ID
// 238DCB981EE7D730) for verifying server release manifests. Empty key fails closed.
var ReleaseMinisignPublicKey = "RWQw1+cemMuNI1WtLXNfg8On8odE2tiu9cKEZvFGpcibuJ5CdGMLXRYp"

var (
	ErrSigningKeyNotConfigured = errors.New("updater: release minisign public key is not configured")
	ErrSelfUpdateDisabled      = errors.New("updater: self-update is disabled")
	ErrDevBuild                = errors.New("updater: self-update is unavailable for dev builds")
	ErrInvalidURL              = errors.New("updater: invalid release URL")
	ErrInvalidChecksums        = errors.New("updater: invalid SHA256SUMS.txt")
	ErrInvalidSignature        = errors.New("updater: minisign signature verification failed")
	ErrChecksumMismatch        = errors.New("updater: SHA-256 checksum mismatch")
)

var allowedDownloadHosts = map[string]bool{
	"github.com":                           true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

var allowedPrereleasePrefixes = []string{"alpha", "beta", "rc", "preview"}

type Channel string

const (
	ChannelStable Channel = "stable"
	ChannelBeta   Channel = "beta"
)

func ParseChannel(raw string) Channel {
	if strings.EqualFold(strings.TrimSpace(raw), "beta") {
		return ChannelBeta
	}
	return ChannelStable
}

type preIdent struct {
	isNum bool
	num   uint64
	str   string
}

type SemVer struct {
	Major      uint64
	Minor      uint64
	Patch      uint64
	Prerelease []preIdent
}

func parseNumSeg(s string) (uint64, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

func ParseSemVer(raw string) (SemVer, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return SemVer{}, false
	}
	maj, ok1 := parseNumSeg(parts[0])
	min, ok2 := parseNumSeg(parts[1])
	pat, ok3 := parseNumSeg(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return SemVer{}, false
	}
	out := SemVer{Major: maj, Minor: min, Patch: pat}
	if hasPre {
		if pre == "" {
			return SemVer{}, false
		}
		for _, tok := range strings.Split(pre, ".") {
			if tok == "" {
				return SemVer{}, false
			}
			allDigits := true
			for i := 0; i < len(tok); i++ {
				c := tok[i]
				valid := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-'
				if !valid {
					return SemVer{}, false
				}
				if c < '0' || c > '9' {
					allDigits = false
				}
			}
			if allDigits {
				n, ok := parseNumSeg(tok)
				if !ok {
					return SemVer{}, false
				}
				out.Prerelease = append(out.Prerelease, preIdent{isNum: true, num: n})
			} else {
				out.Prerelease = append(out.Prerelease, preIdent{str: tok})
			}
		}
	}
	return out, true
}

func (v SemVer) IsPrerelease() bool { return len(v.Prerelease) > 0 }

func (v SemVer) String() string {
	core := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Prerelease) == 0 {
		return core
	}
	pre := make([]string, 0, len(v.Prerelease))
	for _, p := range v.Prerelease {
		if p.isNum {
			pre = append(pre, strconv.FormatUint(p.num, 10))
		} else {
			pre = append(pre, p.str)
		}
	}
	return core + "-" + strings.Join(pre, ".")
}

func (v SemVer) Compare(other SemVer) int {
	switch {
	case v.Major != other.Major:
		return cmpUint64(v.Major, other.Major)
	case v.Minor != other.Minor:
		return cmpUint64(v.Minor, other.Minor)
	case v.Patch != other.Patch:
		return cmpUint64(v.Patch, other.Patch)
	}
	if len(v.Prerelease) == 0 && len(other.Prerelease) == 0 {
		return 0
	}
	if len(v.Prerelease) == 0 {
		return 1
	}
	if len(other.Prerelease) == 0 {
		return -1
	}
	limit := len(v.Prerelease)
	if len(other.Prerelease) < limit {
		limit = len(other.Prerelease)
	}
	for i := 0; i < limit; i++ {
		a, b := v.Prerelease[i], other.Prerelease[i]
		if a.isNum && b.isNum {
			if c := cmpUint64(a.num, b.num); c != 0 {
				return c
			}
		} else if a.isNum != b.isNum {
			if a.isNum {
				return -1
			}
			return 1
		} else if a.str != b.str {
			if a.str < b.str {
				return -1
			}
			return 1
		}
	}
	if len(v.Prerelease) < len(other.Prerelease) {
		return -1
	}
	if len(v.Prerelease) > len(other.Prerelease) {
		return 1
	}
	return 0
}

func cmpUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func ParseStableTag(tag string) (SemVer, bool) {
	t := strings.TrimSpace(tag)
	if !strings.HasPrefix(t, "v") || strings.Contains(t, "+") {
		return SemVer{}, false
	}
	v, ok := ParseSemVer(t)
	if !ok || v.IsPrerelease() {
		return SemVer{}, false
	}
	return v, true
}

func ParseBetaTag(tag string) (SemVer, bool) {
	t := strings.TrimSpace(tag)
	if !strings.HasPrefix(t, "v") || strings.Contains(t, "+") {
		return SemVer{}, false
	}
	v, ok := ParseSemVer(t)
	if !ok || !v.IsPrerelease() || v.Prerelease[0].isNum {
		return SemVer{}, false
	}
	label := strings.ToLower(v.Prerelease[0].str)
	for _, p := range allowedPrereleasePrefixes {
		if label == p || strings.HasPrefix(label, p+"-") {
			return v, true
		}
	}
	return SemVer{}, false
}

type GitHubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type GitHubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	HTMLURL     string        `json:"html_url"`
	Assets      []GitHubAsset `json:"assets"`
}

type AssetInfo struct {
	Name        string `json:"name"`
	DownloadURL string `json:"download_url"`
	SizeBytes   int64  `json:"size_bytes"`
}

type ReleaseInfo struct {
	Channel         Channel    `json:"channel"`
	TagName         string     `json:"tag_name"`
	Version         string     `json:"version"`
	Name            string     `json:"name"`
	Body            string     `json:"body"`
	PublishedAt     string     `json:"published_at"`
	HTMLURL         string     `json:"html_url"`
	Asset           *AssetInfo `json:"asset,omitempty"`
	ChecksumsURL    string     `json:"checksums_url,omitempty"`
	ChecksumsSigURL string     `json:"checksums_sig_url,omitempty"`
}

type CheckResult struct {
	Status         string       `json:"status"`
	Channel        Channel      `json:"channel"`
	CurrentVersion string       `json:"current_version"`
	Release        *ReleaseInfo `json:"release,omitempty"`
	CheckedAt      int64        `json:"checked_at"`
	FromCache      bool         `json:"from_cache"`
	CanSelfUpdate  bool         `json:"can_self_update"`
	BlockedReason  string       `json:"blocked_reason,omitempty"`
	SignatureReady bool         `json:"signature_ready"`
	Message        string       `json:"message,omitempty"`
}

func ArchiveFilename(version, goos, goarch string) string {
	return fmt.Sprintf("banksal-%s-%s-%s.tar.gz", version, goos, goarch)
}

func ValidateReleaseFilename(name string) bool {
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func ValidateReleaseURL(raw, repo, expectedFilename string) (string, error) {
	if !ValidateReleaseFilename(expectedFilename) {
		return "", ErrInvalidURL
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", ErrInvalidURL
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.User != nil {
		return "", ErrInvalidURL
	}
	prefix := fmt.Sprintf("/%s/releases/download/", repo)
	if !strings.HasPrefix(u.Path, prefix) || strings.Contains(u.Path, "..") || strings.Contains(strings.ToLower(u.Path), "%2f") || strings.Contains(u.Path, "\\") {
		return "", ErrInvalidURL
	}
	if !strings.HasSuffix(u.Path, "/"+expectedFilename) {
		return "", ErrInvalidURL
	}
	return u.String(), nil
}

func SelectLatestRelease(releases []GitHubRelease, channel Channel, goos, goarch, repo string) *ReleaseInfo {
	var bestVer SemVer
	var bestRel *GitHubRelease
	for i := range releases {
		rel := &releases[i]
		if rel.Draft {
			continue
		}
		var (
			v  SemVer
			ok bool
		)
		if channel == ChannelStable {
			if rel.Prerelease {
				continue
			}
			v, ok = ParseStableTag(rel.TagName)
		} else {
			if !rel.Prerelease {
				continue
			}
			v, ok = ParseBetaTag(rel.TagName)
		}
		if !ok {
			continue
		}
		if bestRel == nil || v.Compare(bestVer) > 0 {
			bestVer = v
			bestRel = rel
		}
	}
	if bestRel == nil {
		return nil
	}
	verStr := bestVer.String()
	wantAsset := ArchiveFilename(verStr, goos, goarch)
	info := &ReleaseInfo{
		Channel:     channel,
		TagName:     bestRel.TagName,
		Version:     verStr,
		Name:        bestRel.Name,
		Body:        bestRel.Body,
		PublishedAt: bestRel.PublishedAt,
		HTMLURL:     bestRel.HTMLURL,
	}
	if strings.TrimSpace(info.Name) == "" {
		info.Name = bestRel.TagName
	}
	for _, a := range bestRel.Assets {
		if a.Name == wantAsset {
			if u, err := ValidateReleaseURL(a.BrowserDownloadURL, repo, a.Name); err == nil {
				info.Asset = &AssetInfo{Name: a.Name, DownloadURL: u, SizeBytes: a.Size}
			}
		} else if a.Name == ChecksumsFilename {
			if u, err := ValidateReleaseURL(a.BrowserDownloadURL, repo, ChecksumsFilename); err == nil {
				info.ChecksumsURL = u
			}
		} else if a.Name == SignatureFilename {
			if u, err := ValidateReleaseURL(a.BrowserDownloadURL, repo, SignatureFilename); err == nil {
				info.ChecksumsSigURL = u
			}
		}
	}
	return info
}

func SelfUpdateEligibility(currentVersion, exePath string) (bool, string) {
	if env := strings.TrimSpace(os.Getenv(MinisignEnvDisable)); env == "1" || strings.EqualFold(env, "true") {
		return false, "disabled_by_env"
	}
	if strings.TrimSpace(currentVersion) == "" || strings.EqualFold(strings.TrimSpace(currentVersion), "dev") {
		return false, "dev_build"
	}
	if strings.TrimSpace(ReleaseMinisignPublicKey) == "" {
		return false, "signing_key_missing"
	}
	dir := filepath.Dir(exePath)
	probe, err := os.CreateTemp(dir, ".banksal-write-check-*")
	if err != nil {
		return false, "dir_not_writable"
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return true, ""
}

func ParseSHA256Sums(content, expectedFilename string) ([32]byte, error) {
	var zero [32]byte
	if !ValidateReleaseFilename(expectedFilename) {
		return zero, ErrInvalidChecksums
	}
	var found *[32]byte
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		idx := strings.IndexAny(line, " \t")
		if idx <= 0 {
			continue
		}
		hashHex := strings.TrimSpace(line[:idx])
		name := strings.TrimPrefix(strings.TrimSpace(line[idx+1:]), "*")
		if name != expectedFilename {
			continue
		}
		if len(hashHex) != 64 {
			return zero, ErrInvalidChecksums
		}
		decoded, err := hex.DecodeString(hashHex)
		if err != nil || len(decoded) != 32 {
			return zero, ErrInvalidChecksums
		}
		var d [32]byte
		copy(d[:], decoded)
		if found != nil && subtle.ConstantTimeCompare(found[:], d[:]) != 1 {
			return zero, ErrInvalidChecksums
		}
		found = &d
	}
	if found == nil {
		return zero, fmt.Errorf("%w: missing %s", ErrInvalidChecksums, expectedFilename)
	}
	return *found, nil
}

// VerifyMinisignSignature validates both `ED` (BLAKE2b-512 prehashed) and `Ed`
// (legacy pure Ed25519) minisign signatures including the trusted comment global signature.
func VerifyMinisignSignature(publicKeyText string, message []byte, sigText string) (string, error) {
	pkTrimmed := strings.TrimSpace(publicKeyText)
	if pkTrimmed == "" {
		return "", ErrSigningKeyNotConfigured
	}
	var pkB64 string
	for _, raw := range strings.Split(pkTrimmed, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "untrusted comment:") {
			continue
		}
		pkB64 = line
		break
	}
	if pkB64 == "" {
		return "", ErrInvalidSignature
	}
	pkBytes, err := base64.StdEncoding.DecodeString(pkB64)
	if err != nil || len(pkBytes) != 42 || string(pkBytes[:2]) != "Ed" {
		return "", ErrInvalidSignature
	}
	pkKeyID := pkBytes[2:10]
	pub := ed25519.PublicKey(pkBytes[10:42])

	lines := strings.Split(strings.ReplaceAll(sigText, "\r\n", "\n"), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "untrusted comment: ") {
		return "", ErrInvalidSignature
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(sigBytes) != 74 {
		return "", ErrInvalidSignature
	}
	alg := string(sigBytes[:2])
	if subtle.ConstantTimeCompare(sigBytes[2:10], pkKeyID) != 1 {
		return "", ErrInvalidSignature
	}
	sigRaw := sigBytes[10:74]

	if !strings.HasPrefix(lines[2], "trusted comment: ") {
		return "", ErrInvalidSignature
	}
	trusted := strings.TrimPrefix(lines[2], "trusted comment: ")
	globalSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || len(globalSig) != ed25519.SignatureSize {
		return "", ErrInvalidSignature
	}

	switch alg {
	case "ED":
		digest := blake2b.Sum512(message)
		if !ed25519.Verify(pub, digest[:], sigRaw) {
			return "", ErrInvalidSignature
		}
	case "Ed":
		if !ed25519.Verify(pub, message, sigRaw) {
			return "", ErrInvalidSignature
		}
	default:
		return "", ErrInvalidSignature
	}

	globalMsg := make([]byte, 0, len(sigRaw)+len(trusted))
	globalMsg = append(globalMsg, sigRaw...)
	globalMsg = append(globalMsg, trusted...)
	if !ed25519.Verify(pub, globalMsg, globalSig) {
		return "", ErrInvalidSignature
	}
	return trusted, nil
}

func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || !allowedDownloadHosts[strings.ToLower(req.URL.Hostname())] {
				return errors.New("redirect host blocked")
			}
			return nil
		},
	}
}

func EvaluateCheckResult(latest *ReleaseInfo, channel Channel, currentVersion, exePath string, now int64) CheckResult {
	canUpdate, blocked := SelfUpdateEligibility(currentVersion, exePath)
	res := CheckResult{
		Channel:        channel,
		CurrentVersion: currentVersion,
		Release:        latest,
		CheckedAt:      now,
		CanSelfUpdate:  canUpdate,
		BlockedReason:  blocked,
		SignatureReady: strings.TrimSpace(ReleaseMinisignPublicKey) != "",
	}
	if latest == nil {
		res.Status = "up_to_date"
		return res
	}
	curVer, curOK := ParseSemVer(currentVersion)
	relVer, relOK := ParseSemVer(latest.Version)
	if !curOK || !relOK {
		res.Status = "up_to_date"
		return res
	}
	switch cmp := relVer.Compare(curVer); {
	case cmp > 0:
		if latest.Asset != nil && latest.ChecksumsURL != "" && latest.ChecksumsSigURL != "" {
			res.Status = "update_available"
		} else {
			res.Status = "asset_unavailable"
		}
	case cmp < 0:
		res.Status = "installed_newer_than_channel"
		res.CanSelfUpdate = false
	default:
		res.Status = "up_to_date"
	}
	return res
}

func parseNextLinkURL(linkHeader string) string {
	for _, part := range strings.Split(linkHeader, ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		isNext := false
		for _, attr := range segs[1:] {
			if strings.EqualFold(strings.TrimSpace(attr), `rel="next"`) {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}
		raw := strings.TrimSpace(segs[0])
		if strings.HasPrefix(raw, "<") && strings.HasSuffix(raw, ">") {
			raw = raw[1 : len(raw)-1]
		}
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "api.github.com") {
			return u.String()
		}
	}
	return ""
}

func FetchLatest(ctx context.Context, client *http.Client, channel Channel, currentVersion, etag, exePath string) (CheckResult, string, error) {
	now := time.Now().Unix()
	canUpdate, blocked := SelfUpdateEligibility(currentVersion, exePath)
	baseRes := CheckResult{
		Channel:        channel,
		CurrentVersion: currentVersion,
		CheckedAt:      now,
		CanSelfUpdate:  canUpdate,
		BlockedReason:  blocked,
		SignatureReady: strings.TrimSpace(ReleaseMinisignPublicKey) != "",
	}

	var all []GitHubRelease
	nextURL := ReleasesAPIURL
	nextEtag := etag
	for page := 0; page < 5 && nextURL != ""; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, nextURL, nil)
		if err != nil {
			baseRes.Status = "error"
			baseRes.Message = err.Error()
			return baseRes, etag, err
		}
		req.Header.Set("User-Agent", "banksal-server/"+currentVersion)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if page == 0 && strings.TrimSpace(etag) != "" {
			req.Header.Set("If-None-Match", strings.TrimSpace(etag))
		}
		resp, err := client.Do(req)
		if err != nil {
			baseRes.Status = "error"
			baseRes.Message = err.Error()
			return baseRes, etag, err
		}
		if page == 0 && resp.StatusCode == http.StatusNotModified {
			_ = resp.Body.Close()
			baseRes.Status = "not_modified"
			baseRes.FromCache = true
			return baseRes, etag, nil
		}
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
			_ = resp.Body.Close()
			baseRes.Status = "rate_limited"
			baseRes.Message = "GitHub API rate limit reached"
			return baseRes, etag, nil
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_ = resp.Body.Close()
			baseRes.Status = "error"
			baseRes.Message = fmt.Sprintf("HTTP %d", resp.StatusCode)
			return baseRes, etag, fmt.Errorf("updater: HTTP %d", resp.StatusCode)
		}
		if page == 0 {
			if t := strings.TrimSpace(resp.Header.Get("ETag")); t != "" {
				nextEtag = t
			}
		}
		var list []GitHubRelease
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list)
		linkHdr := resp.Header.Get("Link")
		_ = resp.Body.Close()
		if err != nil {
			baseRes.Status = "error"
			baseRes.Message = err.Error()
			return baseRes, etag, err
		}
		all = append(all, list...)
		nextURL = parseNextLinkURL(linkHdr)
	}
	latest := SelectLatestRelease(all, channel, runtime.GOOS, runtime.GOARCH, GitHubRepo)
	return EvaluateCheckResult(latest, channel, currentVersion, exePath, now), nextEtag, nil
}

func fetchBounded(ctx context.Context, client *http.Client, rawURL string, maxBytes int64, ua string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("updater: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("updater: download exceeded %d bytes", maxBytes)
	}
	return data, nil
}

func ValidateReleaseURLForTag(rawURL, repo, tag, expectedFilename string) (string, error) {
	cleaned, err := ValidateReleaseURL(rawURL, repo, expectedFilename)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(cleaned)
	expectedPrefix := "/" + strings.ToLower(repo) + "/releases/download/" + strings.ToLower(tag) + "/"
	if !strings.HasPrefix(strings.ToLower(u.Path), expectedPrefix) {
		return "", ErrInvalidURL
	}
	return cleaned, nil
}

// DownloadAndVerify fetches SHA256SUMS.txt, verifies its minisign signature,
// downloads the release archive, checks SHA-256, and returns the verified archive path.
func DownloadAndVerify(ctx context.Context, client *http.Client, rel *ReleaseInfo, destDir, pubKey, repo, currentVersion string) (string, string, error) {
	if strings.TrimSpace(pubKey) == "" {
		return "", "", ErrSigningKeyNotConfigured
	}
	if rel == nil || rel.Asset == nil || rel.ChecksumsURL == "" || rel.ChecksumsSigURL == "" || rel.TagName == "" {
		return "", "", ErrInvalidURL
	}
	assetURL, err := ValidateReleaseURLForTag(rel.Asset.DownloadURL, repo, rel.TagName, rel.Asset.Name)
	if err != nil {
		return "", "", err
	}
	sumsURL, err := ValidateReleaseURLForTag(rel.ChecksumsURL, repo, rel.TagName, ChecksumsFilename)
	if err != nil {
		return "", "", err
	}
	sigURL, err := ValidateReleaseURLForTag(rel.ChecksumsSigURL, repo, rel.TagName, SignatureFilename)
	if err != nil {
		return "", "", err
	}

	ua := "banksal-server/" + currentVersion
	sumsBytes, err := fetchBounded(ctx, client, sumsURL, MaxChecksumBytes, ua)
	if err != nil {
		return "", "", err
	}
	sigBytes, err := fetchBounded(ctx, client, sigURL, MaxSignatureBytes, ua)
	if err != nil {
		return "", "", err
	}
	trustedComment, err := VerifyMinisignSignature(pubKey, sumsBytes, string(sigBytes))
	if err != nil {
		return "", "", err
	}
	expectedIdentity := fmt.Sprintf("banksal %s %s", rel.TagName, rel.Channel)
	if strings.TrimSpace(trustedComment) != expectedIdentity {
		return "", "", fmt.Errorf("%w: unexpected signed release identity %q", ErrInvalidSignature, trustedComment)
	}
	expected, err := ParseSHA256Sums(string(sumsBytes), rel.Asset.Name)
	if err != nil {
		return "", "", err
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", "", err
	}
	partPath := filepath.Join(destDir, rel.Asset.Name+".part")
	finalPath := filepath.Join(destDir, rel.Asset.Name)
	_ = os.Remove(partPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("updater: HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, MaxArchiveBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || written > MaxArchiveBytes {
		_ = os.Remove(partPath)
		if copyErr != nil {
			return "", "", copyErr
		}
		if closeErr != nil {
			return "", "", closeErr
		}
		return "", "", fmt.Errorf("updater: archive exceeded %d bytes", MaxArchiveBytes)
	}

	actual := h.Sum(nil)
	if subtle.ConstantTimeCompare(actual, expected[:]) != 1 {
		_ = os.Remove(partPath)
		return "", "", ErrChecksumMismatch
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", "", err
	}
	return finalPath, hex.EncodeToString(actual), nil
}

// ExtractBinary extracts only the exact `banksal` executable from a verified tar.gz archive.
func ExtractBinary(archivePath, destBinaryPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := path.Clean("/" + hdr.Name)
		if strings.Contains(hdr.Name, "..") || path.Base(clean) != "banksal" {
			continue
		}
		if hdr.Size <= 0 || hdr.Size > MaxBinaryBytes {
			return fmt.Errorf("updater: unexpected binary size %d", hdr.Size)
		}
		out, err := os.OpenFile(destBinaryPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(tr, MaxBinaryBytes+1))
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil || written > MaxBinaryBytes {
			_ = os.Remove(destBinaryPath)
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			return errors.New("updater: extracted binary exceeded limit")
		}
		return os.Chmod(destBinaryPath, 0o755)
	}
	return errors.New("updater: archive does not contain banksal binary")
}

// SwapExecutableAtomically preserves `<exe>.prev` without removing the live path
// and atomically replaces `exePath` with the fsynced `stagedPath` on the same filesystem.
func SwapExecutableAtomically(exePath, stagedPath string) error {
	prevPath := exePath + ".prev"
	prevTmp := prevPath + ".tmp"
	src, err := os.Open(exePath)
	if err != nil {
		return err
	}
	info, err := src.Stat()
	if err != nil {
		_ = src.Close()
		return err
	}
	dst, err := os.OpenFile(prevTmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		_ = src.Close()
		return err
	}
	_, copyErr := io.Copy(dst, src)
	syncErr := dst.Sync()
	closeDst := dst.Close()
	_ = src.Close()
	if copyErr != nil || syncErr != nil || closeDst != nil {
		_ = os.Remove(prevTmp)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeDst
	}
	if err := os.Rename(prevTmp, prevPath); err != nil {
		_ = os.Remove(prevTmp)
		return err
	}
	if sf, err := os.OpenFile(stagedPath, os.O_RDONLY, 0); err == nil {
		_ = sf.Sync()
		_ = sf.Close()
	}
	if err := os.Rename(stagedPath, exePath); err != nil {
		return err
	}
	if df, err := os.Open(filepath.Dir(exePath)); err == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}
