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
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/store"
	"golang.org/x/crypto/hkdf"
)

const (
	settingVAPIDPub  = "webpush_vapid_public_key"
	settingVAPIDPriv = "webpush_vapid_private_key"
)

type vapidKeys struct {
	publicKey  string
	privateKey *ecdsa.PrivateKey
}

func loadOrCreateVAPIDKeys(db *sql.DB) (*vapidKeys, error) {
	pubEnv := strings.TrimSpace(os.Getenv("BANKSAL_VAPID_PUBLIC_KEY"))
	privEnv := strings.TrimSpace(os.Getenv("BANKSAL_VAPID_PRIVATE_KEY"))
	if pubEnv != "" && privEnv != "" {
		raw, err := base64.RawURLEncoding.DecodeString(privEnv)
		if err != nil {
			return nil, fmt.Errorf("webpush: invalid BANKSAL_VAPID_PRIVATE_KEY: %w", err)
		}
		priv, err := x509.ParsePKCS8PrivateKey(raw)
		if err != nil {
			return nil, fmt.Errorf("webpush: parse BANKSAL_VAPID_PRIVATE_KEY: %w", err)
		}
		ecPriv, ok := priv.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("webpush: VAPID private key must be ECDSA P-256")
		}
		return &vapidKeys{publicKey: pubEnv, privateKey: ecPriv}, nil
	}

	pubSaved, _ := store.GetRawSetting(db, settingVAPIDPub)
	privSaved, _ := store.GetRawSetting(db, settingVAPIDPriv)
	if pubSaved != "" && privSaved != "" {
		raw, err := base64.RawURLEncoding.DecodeString(privSaved)
		if err == nil {
			if pk, err := x509.ParsePKCS8PrivateKey(raw); err == nil {
				if ecPriv, ok := pk.(*ecdsa.PrivateKey); ok {
					return &vapidKeys{publicKey: pubSaved, privateKey: ecPriv}, nil
				}
			}
		}
	}

	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	pubUncompressed := elliptic.Marshal(elliptic.P256(), ecPriv.PublicKey.X, ecPriv.PublicKey.Y)
	pubB64 := base64.RawURLEncoding.EncodeToString(pubUncompressed)
	privDER, err := x509.MarshalPKCS8PrivateKey(ecPriv)
	if err != nil {
		return nil, err
	}
	privB64 := base64.RawURLEncoding.EncodeToString(privDER)
	if err := store.SetRawSetting(db, settingVAPIDPub, pubB64); err != nil {
		return nil, err
	}
	if err := store.SetRawSetting(db, settingVAPIDPriv, privB64); err != nil {
		return nil, err
	}
	return &vapidKeys{publicKey: pubB64, privateKey: ecPriv}, nil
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

func (s *server) dispatchWebPush(ann *store.Announcement, onlyUserID int64) int {
	if s.db == nil || ann == nil {
		return 0
	}
	keys, err := loadOrCreateVAPIDKeys(s.db)
	if err != nil {
		return 0
	}
	subs, err := store.ListWebPushSubscriptionsForAudience(s.db, ann.Audience, onlyUserID)
	if err != nil || len(subs) == 0 {
		return 0
	}
	payload, _ := json.Marshal(map[string]any{
		"id":       ann.ID,
		"title":    firstNonEmpty(ann.TitleEN, ann.TitleID),
		"body":     firstNonEmpty(ann.BodyEN, ann.BodyID),
		"severity": ann.Severity,
		"kind":     ann.Kind,
		"url":      "/app/home",
	})
	client := &http.Client{Timeout: 10 * time.Second}
	sent := 0
	subject := "mailto:noreply@banksal.my.id"

	for _, sub := range subs {
		if !isAllowedWebPushEndpoint(sub.Endpoint) {
			continue
		}
		enc, err := encryptWebPushPayload(sub, payload)
		if err != nil {
			continue
		}
		authHeader, err := makeVAPIDAuthHeader(keys, sub.Endpoint, subject)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(enc))
		if err == nil {
			req.Header.Set("Content-Encoding", "aes128gcm")
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("TTL", "86400")
			req.Header.Set("Authorization", authHeader)
			resp, err := client.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					sent++
				} else if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
					_ = store.DeleteWebPushSubscriptionByEndpoint(s.db, sub.Endpoint)
				}
			}
		}
		cancel()
	}
	return sent
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}
