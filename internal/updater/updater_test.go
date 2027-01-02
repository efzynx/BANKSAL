package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func makeRelease(tag string, pre, draft bool, asset string) GitHubRelease {
	base := "https://github.com/" + GitHubRepo + "/releases/download/" + tag
	return GitHubRelease{
		TagName:    tag,
		Name:       tag,
		Draft:      draft,
		Prerelease: pre,
		Assets: []GitHubAsset{
			{Name: asset, BrowserDownloadURL: base + "/" + asset, Size: 100},
			{Name: ChecksumsFilename, BrowserDownloadURL: base + "/" + ChecksumsFilename, Size: 100},
			{Name: SignatureFilename, BrowserDownloadURL: base + "/" + SignatureFilename, Size: 100},
		},
	}
}

func TestStrictChannelSeparation(t *testing.T) {
	list := []GitHubRelease{
		makeRelease("v1.2.0", false, false, "banksal-1.2.0-linux-amd64.tar.gz"),
		makeRelease("v1.0.1-beta.2", true, false, "banksal-1.0.1-beta.2-linux-amd64.tar.gz"),
		makeRelease("v1.0.1-beta.10", true, false, "banksal-1.0.1-beta.10-linux-amd64.tar.gz"),
		makeRelease("v2.0.0", false, true, "banksal-2.0.0-linux-amd64.tar.gz"),
	}
	stable := SelectLatestRelease(list, ChannelStable, "linux", "amd64", GitHubRepo)
	if stable == nil || stable.TagName != "v1.2.0" {
		t.Fatalf("expected v1.2.0 for stable, got %#v", stable)
	}
	beta := SelectLatestRelease(list, ChannelBeta, "linux", "amd64", GitHubRepo)
	if beta == nil || beta.TagName != "v1.0.1-beta.10" {
		t.Fatalf("expected v1.0.1-beta.10 for beta, got %#v", beta)
	}
}

func TestMinisignVerifyAndFailClosed(t *testing.T) {
	msg := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  banksal-1.0.1-linux-amd64.tar.gz\n")
	if _, err := VerifyMinisignSignature("", msg, ""); !errors.Is(err, ErrSigningKeyNotConfigured) {
		t.Fatalf("expected ErrSigningKeyNotConfigured, got %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	pkRaw := append(append([]byte("Ed"), keyID...), pub...)
	pkText := "untrusted comment: test\n" + base64.StdEncoding.EncodeToString(pkRaw) + "\n"

	for _, prehashed := range []bool{true, false} {
		var payload []byte
		alg := "Ed"
		if prehashed {
			alg = "ED"
			d := blake2b.Sum512(msg)
			payload = d[:]
		} else {
			payload = msg
		}
		sig := ed25519.Sign(priv, payload)
		trusted := "banksal v1.0.1 stable"
		global := ed25519.Sign(priv, append(append([]byte{}, sig...), trusted...))
		sigRaw := append(append([]byte(alg), keyID...), sig...)
		sigText := "untrusted comment: sig\n" +
			base64.StdEncoding.EncodeToString(sigRaw) + "\n" +
			"trusted comment: " + trusted + "\n" +
			base64.StdEncoding.EncodeToString(global) + "\n"

		got, err := VerifyMinisignSignature(pkText, msg, sigText)
		if err != nil || got != trusted {
			t.Fatalf("prehashed=%v verify failed: %v %q", prehashed, err, got)
		}
		if _, err := VerifyMinisignSignature(pkText, []byte("tampered"), sigText); err == nil {
			t.Fatalf("expected tampered message rejection")
		}
		if _, err := VerifyMinisignSignature(pkText, msg, strings.ReplaceAll(sigText, "stable", "beta")); err == nil {
			t.Fatalf("expected tampered trusted comment rejection")
		}
	}
}

func TestExtractBinaryAndEligibilityGuards(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "banksal.tar.gz")
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	binData := []byte("#!/bin/sh\necho ok\n")
	if err := tw.WriteHeader(&tar.Header{Name: "banksal-1.0.1-linux-amd64/banksal", Mode: 0o755, Size: int64(len(binData)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binData); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gw.Close()
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "banksal-out")
	if err := ExtractBinary(archive, out); err != nil {
		t.Fatalf("ExtractBinary failed: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(got, binData) {
		t.Fatalf("extracted content mismatch: %v", err)
	}

	if ok, reason := SelfUpdateEligibility("dev", out); ok || reason != "dev_build" {
		t.Fatalf("expected dev_build block, got %v %q", ok, reason)
	}
	t.Setenv(MinisignEnvDisable, "1")
	if ok, reason := SelfUpdateEligibility("1.0.0", out); ok || reason != "disabled_by_env" {
		t.Fatalf("expected disabled_by_env block, got %v %q", ok, reason)
	}
}

func TestValidateReleaseURLAndChecksums(t *testing.T) {
	okURL := "https://github.com/efzynx/BANKSAL/releases/download/v1.0.0/banksal-1.0.0-linux-amd64.tar.gz"
	if _, err := ValidateReleaseURL(okURL, GitHubRepo, "banksal-1.0.0-linux-amd64.tar.gz"); err != nil {
		t.Fatalf("expected valid URL: %v", err)
	}
	if _, err := ValidateReleaseURL("http://github.com/efzynx/BANKSAL/releases/download/v1.0.0/SHA256SUMS.txt", GitHubRepo, ChecksumsFilename); err == nil {
		t.Fatal("expected http scheme rejection")
	}
	hash := strings.Repeat("a", 64)
	if got, err := ParseSHA256Sums(hash+"  banksal-1.0.0-linux-amd64.tar.gz\n", "banksal-1.0.0-linux-amd64.tar.gz"); err != nil || got[0] != 0xaa {
		t.Fatalf("unexpected checksum parse result: %v %x", err, got[0])
	}
	if _, err := ValidateReleaseURLForTag(okURL, GitHubRepo, "v1.0.0", "banksal-1.0.0-linux-amd64.tar.gz"); err != nil {
		t.Fatalf("expected valid tag-scoped URL: %v", err)
	}
	if _, err := ValidateReleaseURLForTag(okURL, GitHubRepo, "v1.0.1", "banksal-1.0.0-linux-amd64.tar.gz"); err == nil {
		t.Fatal("expected mismatched tag path rejection")
	}
	dir := t.TempDir()
	live := filepath.Join(dir, "banksal")
	if err := os.WriteFile(live, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SwapExecutableAtomically(live, filepath.Join(dir, "missing-staged")); err == nil {
		t.Fatal("expected failure when staged executable is missing")
	}
	gotLive, err := os.ReadFile(live)
	if err != nil || string(gotLive) != "old-binary" {
		t.Fatalf("live binary should remain intact after failed swap: %v %q", err, gotLive)
	}
}
