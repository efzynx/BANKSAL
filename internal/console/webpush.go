package console

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/efzynx/banksal/internal/secretbox"
	"github.com/efzynx/banksal/internal/store"
	"golang.org/x/crypto/hkdf"
)

const (
	settingVAPIDPriv     = "webpush_vapid_private_key"
	maxWebPushPayloadLen = 3993
	vapidAAD             = "banksal:vapid_private_key"
)

var (
	vapidInitMu       sync.Mutex
	webPushHTTPClient = &http.Client{Timeout: 10 * time.Second}
)

type vapidKeys struct {
	publicKey  string
	privateKey *ecdsa.PrivateKey
}

func decodeVAPIDPrivate(rawStored string, encKey []byte) (*vapidKeys, error) {
	b64 := strings.TrimSpace(rawStored)
	if strings.HasPrefix(b64, "enc:") {
		if len(encKey) == 0 {
			return nil, errors.New("webpush: encrypted VAPID key present but BANKSAL_ENCRYPTION_KEY is unavailable")
		}
		ct, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(b64, "enc:"))
		if err != nil {
			return nil, err
		}
		plain, err := secretbox.Open(encKey, ct, []byte(vapidAAD))
		if err != nil {
			return nil, err
		}
		b64 = string(plain)
	}
	raw, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	pk, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, err
	}
	ecPriv, ok := pk.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("webpush: VAPID private key must be ECDSA P-256")
	}
	pubUncompressed := elliptic.Marshal(elliptic.P256(), ecPriv.PublicKey.X, ecPriv.PublicKey.Y)
	return &vapidKeys{
		publicKey:  base64.RawURLEncoding.EncodeToString(pubUncompressed),
		privateKey: ecPriv,
	}, nil
}

func loadOrCreateVAPIDKeys(db *sql.DB, encKey []byte) (*vapidKeys, error) {
	pubEnv := strings.TrimSpace(os.Getenv("BANKSAL_VAPID_PUBLIC_KEY"))
	privEnv := strings.TrimSpace(os.Getenv("BANKSAL_VAPID_PRIVATE_KEY"))
	if pubEnv != "" && privEnv != "" {
		keys, err := decodeVAPIDPrivate(privEnv, nil)
		if err != nil {
			return nil, fmt.Errorf("webpush: invalid BANKSAL_VAPID_PRIVATE_KEY: %w", err)
		}
		keys.publicKey = pubEnv
		return keys, nil
	}

	vapidInitMu.Lock()
	defer vapidInitMu.Unlock()

	privSaved, err := store.GetRawSetting(db, settingVAPIDPriv)
	if err != nil {
		return nil, err
	}
	if privSaved != "" {
		return decodeVAPIDPrivate(privSaved, encKey)
	}

	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(ecPriv)
	if err != nil {
		return nil, err
	}
	privB64 := base64.RawURLEncoding.EncodeToString(privDER)
	toStore := privB64
	if len(encKey) > 0 {
		ct, err := secretbox.Seal(encKey, []byte(privB64), []byte(vapidAAD))
		if err != nil {
			return nil, err
		}
		toStore = "enc:" + base64.RawURLEncoding.EncodeToString(ct)
	}
	if err := store.InsertRawSettingIfAbsent(db, settingVAPIDPriv, toStore); err != nil {
		return nil, err
	}
	winner, err := store.GetRawSetting(db, settingVAPIDPriv)
	if err != nil {
		return nil, err
	}
	return decodeVAPIDPrivate(winner, encKey)
}

func makeVAPIDAuthHeader(keys *vapidKeys, endpoint, subject string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("webpush: invalid endpoint")
	}
	aud := u.Scheme + "://" + u.Host
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{
		"aud": aud,
		"exp": time.Now().Add(12 * time.Hour).Unix(),
		"sub": subject,
	})
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, keys.privateKey, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	jwt := unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
	return fmt.Sprintf("vapid t=%s, k=%s", jwt, keys.publicKey), nil
}

// encryptWebPushPayload implements RFC 8291 (aes128gcm content encoding).
func encryptWebPushPayload(sub store.WebPushSubscription, plaintext []byte) ([]byte, error) {
	uaPubBytes, err := base64.RawURLEncoding.DecodeString(sub.P256DH)
	if err != nil {
		return nil, err
	}
	authSecret, err := base64.RawURLEncoding.DecodeString(sub.Auth)
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("webpush: invalid auth secret")
	}
	curve := ecdh.P256()
	uaPub, err := curve.NewPublicKey(uaPubBytes)
	if err != nil {
		return nil, err
	}
	asPriv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	asPubBytes := asPriv.PublicKey().Bytes()
	shared, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}

	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}

	keyInfo := make([]byte, 0, len("WebPush: info\x00")+len(uaPubBytes)+len(asPubBytes))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPubBytes...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikmReader := hkdf.New(sha256.New, shared, authSecret, keyInfo)
	ikm := make([]byte, 32)
	if _, err := io.ReadFull(ikmReader, ikm); err != nil {
		return nil, err
	}

	cek := make([]byte, 16)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek); err != nil {
		return nil, err
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce); err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, 0, len(plaintext)+1)
	padded = append(padded, plaintext...)
	padded = append(padded, 0x02) // final record delimiter per RFC 8188
	ciphertext := gcm.Seal(nil, nonce, padded, nil)

	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(4096))
	out.WriteByte(byte(len(asPubBytes)))
	out.Write(asPubBytes)
	out.Write(ciphertext)
	return out.Bytes(), nil
}

func isAllowedWebPushEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	allowedSuffixes := []string{
		"fcm.googleapis.com",
		"push.services.mozilla.com",
		"notify.windows.com",
		"push.apple.com",
	}
	for _, s := range allowedSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-1]) + "…"
}

func buildBoundedWebPushPayload(ann *store.Announcement) []byte {
	title := firstNonEmpty(ann.TitleEN, ann.TitleID)
	body := firstNonEmpty(ann.BodyEN, ann.BodyID)
	for maxBody := 1800; maxBody >= 0; maxBody -= 200 {
		t := truncateRunes(title, 180)
		b := truncateRunes(body, maxBody)
		raw, err := json.Marshal(map[string]any{
			"id":       ann.ID,
			"title":    t,
			"body":     b,
			"severity": ann.Severity,
			"kind":     ann.Kind,
			"url":      "/app/player",
		})
		if err == nil && len(raw) <= maxWebPushPayloadLen {
			return raw
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"id":       ann.ID,
		"title":    "BANKSAL",
		"body":     "New announcement",
		"severity": ann.Severity,
		"kind":     ann.Kind,
		"url":      "/app/player",
	})
	return raw
}

func (s *server) announcementActiveForWebPush(ann *store.Announcement) bool {
	if !store.MatchesAnnouncementPlatform(ann.Platforms, "web") {
		return false
	}
	now := s.now().Unix()
	if ann.StartsAt != nil && *ann.StartsAt > now {
		return false
	}
	if ann.ExpiresAt != nil && *ann.ExpiresAt <= now {
		return false
	}
	return true
}

func (s *server) dispatchWebPush(ann *store.Announcement, onlyUserID int64) int {
	if s.db == nil || ann == nil {
		return 0
	}
	if onlyUserID <= 0 && !s.announcementActiveForWebPush(ann) {
		return 0
	}
	encKey, _ := s.encryptionKey()
	keys, err := loadOrCreateVAPIDKeys(s.db, encKey)
	if err != nil {
		slog.Warn("webpush: failed to load VAPID keys", "err", err.Error())
		return 0
	}
	subs, err := store.ListWebPushSubscriptionsForAudience(s.db, ann.Audience, onlyUserID)
	if err != nil || len(subs) == 0 {
		return 0
	}
	payload := buildBoundedWebPushPayload(ann)
	subject := "mailto:noreply@banksal.my.id"
	sem := make(chan struct{}, 8)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		sent int
	)

	for _, sub := range subs {
		if !isAllowedWebPushEndpoint(sub.Endpoint) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(sub store.WebPushSubscription) {
			defer wg.Done()
			defer func() { <-sem }()
			enc, err := encryptWebPushPayload(sub, payload)
			if err != nil {
				slog.Warn("webpush: encrypt failed", "sub_id", sub.ID, "err", err.Error())
				return
			}
			authHeader, err := makeVAPIDAuthHeader(keys, sub.Endpoint, subject)
			if err != nil {
				slog.Warn("webpush: auth header failed", "sub_id", sub.ID, "err", err.Error())
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(enc))
			if err != nil {
				return
			}
			req.Header.Set("Content-Encoding", "aes128gcm")
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("TTL", "86400")
			req.Header.Set("Authorization", authHeader)
			resp, err := webPushHTTPClient.Do(req)
			if err != nil {
				slog.Warn("webpush: send failed", "sub_id", sub.ID, "err", err.Error())
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				mu.Lock()
				sent++
				mu.Unlock()
			} else if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
				_ = store.DeleteWebPushSubscriptionByEndpoint(s.db, sub.Endpoint)
			} else {
				slog.Warn("webpush: push service rejected", "sub_id", sub.ID, "status", resp.StatusCode)
			}
		}(sub)
	}
	wg.Wait()
	return sent
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}
