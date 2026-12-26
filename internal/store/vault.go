package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrStorageNotFound menandai konfigurasi BYO storage tidak ada atau milik akun lain.
	ErrStorageNotFound = errors.New("store: konfigurasi storage tidak ditemukan")
	// ErrTokenNotFound menandai token Subsonic atau token API tidak ditemukan.
	ErrTokenNotFound = errors.New("store: token tidak ditemukan")
)

// UserStorage adalah konfigurasi BYO Cloudflare R2 / S3 terenkripsi milik satu user.
type UserStorage struct {
	ID             string
	UserID         int64
	Label          string
	Provider       string
	Endpoint       string
	Bucket         string
	Region         string
	Prefix         string
	AccessKeyEnc   []byte
	SecretKeyEnc   []byte
	Status         string
	LastVerifiedAt *int64
	CreatedAt      int64
	UpdatedAt      int64
}

// UpsertUserStorage menyimpan atau memperbarui satu konfigurasi BYO storage milik user.
func UpsertUserStorage(db *sql.DB, s UserStorage) (*UserStorage, error) {
	if db == nil {
		return nil, errors.New("store: UpsertUserStorage: db nil")
	}
	if s.UserID <= 0 || strings.TrimSpace(s.Endpoint) == "" || strings.TrimSpace(s.Bucket) == "" ||
		len(s.AccessKeyEnc) == 0 || len(s.SecretKeyEnc) == 0 {
		return nil, fmt.Errorf("%w: konfigurasi BYO storage tidak lengkap", ErrInvalid)
	}
	now := time.Now().Unix()
	if strings.TrimSpace(s.ID) == "" {
		id, err := newHexID(16)
		if err != nil {
			return nil, err
		}
		s.ID = id
	}
	if strings.TrimSpace(s.Label) == "" {
		s.Label = s.Bucket
	}
	if strings.TrimSpace(s.Provider) == "" {
		s.Provider = "r2"
	}
	if strings.TrimSpace(s.Region) == "" {
		s.Region = "auto"
	}
	if strings.TrimSpace(s.Status) == "" {
		s.Status = "active"
	}
	s.Prefix = strings.Trim(strings.TrimSpace(s.Prefix), "/")

	_, err := db.Exec(`
		INSERT INTO user_storages
			(id, user_id, label, provider, endpoint, bucket, region, prefix,
			 access_key_enc, secret_key_enc, status, last_verified_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label = excluded.label,
			provider = excluded.provider,
			endpoint = excluded.endpoint,
			bucket = excluded.bucket,
			region = excluded.region,
			prefix = excluded.prefix,
			access_key_enc = excluded.access_key_enc,
			secret_key_enc = excluded.secret_key_enc,
			status = excluded.status,
			updated_at = excluded.updated_at
		WHERE user_storages.user_id = excluded.user_id`,
		s.ID, s.UserID, s.Label, s.Provider, s.Endpoint, s.Bucket, s.Region, s.Prefix,
		s.AccessKeyEnc, s.SecretKeyEnc, s.Status, s.LastVerifiedAt, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("store: simpan BYO storage: %w", err)
	}
	return GetUserStorage(db, s.UserID, s.ID)
}

// ListUserStorages mengembalikan semua BYO storage milik satu user.
func ListUserStorages(db *sql.DB, userID int64) ([]UserStorage, error) {
	if db == nil {
		return nil, errors.New("store: ListUserStorages: db nil")
	}
	rows, err := db.Query(
		`SELECT `+userStorageCols+` FROM user_storages WHERE user_id = ? ORDER BY created_at ASC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar BYO storage: %w", err)
	}
	defer rows.Close()
	var out []UserStorage
	for rows.Next() {
		st, err := scanUserStorage(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan BYO storage: %w", err)
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

type BYOStorageUsage struct {
	UsedBytes  int64
	TrackCount int64
}

func GetUserBYOStorageUsage(db *sql.DB, userID int64) (map[string]BYOStorageUsage, error) {
	if db == nil {
		return nil, errors.New("store: GetUserBYOStorageUsage: db nil")
	}
	rows, err := db.Query(
		`SELECT storage_id, COALESCE(SUM(size_bytes), 0), COUNT(*)
		 FROM tracks
		 WHERE scope = 'personal' AND owner_user_id = ? AND storage_id IS NOT NULL
		 GROUP BY storage_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: hitung pemakaian BYO user #%d: %w", userID, err)
	}
	defer rows.Close()
	out := make(map[string]BYOStorageUsage)
	for rows.Next() {
		var id string
		var u BYOStorageUsage
		if err := rows.Scan(&id, &u.UsedBytes, &u.TrackCount); err != nil {
			return nil, fmt.Errorf("store: scan pemakaian BYO user #%d: %w", userID, err)
		}
		out[id] = u
	}
	return out, rows.Err()
}

// GetUserStorage mengambil satu BYO storage milik userID (isolasi per akun).
func GetUserStorage(db *sql.DB, userID int64, id string) (*UserStorage, error) {
	if db == nil {
		return nil, errors.New("store: GetUserStorage: db nil")
	}
	row := db.QueryRow(
		`SELECT `+userStorageCols+` FROM user_storages WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	st, err := scanUserStorage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrStorageNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: baca BYO storage %s: %w", id, err)
	}
	return st, nil
}

// MarkUserStorageVerified mencatat waktu verifikasi koneksi terakhir.
func MarkUserStorageVerified(db *sql.DB, userID int64, id, status string) error {
	if db == nil {
		return errors.New("store: MarkUserStorageVerified: db nil")
	}
	now := time.Now().Unix()
	res, err := db.Exec(
		`UPDATE user_storages SET status = ?, last_verified_at = ?, updated_at = ?
		 WHERE id = ? AND user_id = ?`,
		status, now, now, id, userID,
	)
	if err != nil {
		return fmt.Errorf("store: verifikasi BYO storage %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStorageNotFound
	}
	return nil
}

// DeleteUserStorage menghapus BYO storage milik user (cascade menghapus track terindeksnya).
func DeleteUserStorage(db *sql.DB, userID int64, id string) error {
	if db == nil {
		return errors.New("store: DeleteUserStorage: db nil")
	}
	res, err := db.Exec(`DELETE FROM user_storages WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("store: hapus BYO storage %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStorageNotFound
	}
	bumpTracksVersion()
	return nil
}

const userStorageCols = `id, user_id, label, provider, endpoint, bucket, region, prefix,
	access_key_enc, secret_key_enc, status, last_verified_at, created_at, updated_at`

func scanUserStorage(s scanner) (*UserStorage, error) {
	var (
		st           UserStorage
		lastVerified sql.NullInt64
	)
	if err := s.Scan(
		&st.ID, &st.UserID, &st.Label, &st.Provider, &st.Endpoint, &st.Bucket,
		&st.Region, &st.Prefix, &st.AccessKeyEnc, &st.SecretKeyEnc, &st.Status,
		&lastVerified, &st.CreatedAt, &st.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if lastVerified.Valid {
		v := lastVerified.Int64
		st.LastVerifiedAt = &v
	}
	return &st, nil
}

// ---- Token OpenSubsonic (App Password terenkripsi per user) ---------------

// SubsonicToken adalah kredensial khusus OpenSubsonic untuk satu akun.
type SubsonicToken struct {
	UserID     int64
	Username   string
	SecretEnc  []byte
	CreatedAt  int64
	LastUsedAt *int64
}

// UpsertSubsonicToken menyimpan atau mengganti App Password OpenSubsonic terenkripsi.
func UpsertSubsonicToken(db *sql.DB, userID int64, username string, secretEnc []byte) error {
	if db == nil {
		return errors.New("store: UpsertSubsonicToken: db nil")
	}
	username = strings.TrimSpace(username)
	if userID <= 0 || username == "" || len(secretEnc) == 0 {
		return fmt.Errorf("%w: token subsonic tidak lengkap", ErrInvalid)
	}
	now := time.Now().Unix()
	_, err := db.Exec(`
		INSERT INTO subsonic_tokens (user_id, username, secret_enc, created_at, last_used_at)
		VALUES (?, ?, ?, ?, NULL)
		ON CONFLICT(user_id) DO UPDATE SET
			username = excluded.username,
			secret_enc = excluded.secret_enc,
			created_at = excluded.created_at,
			last_used_at = NULL`,
		userID, username, secretEnc, now,
	)
	if err != nil {
		return fmt.Errorf("store: simpan subsonic token: %w", err)
	}
	return nil
}

// GetSubsonicTokenByUsername mengambil token Subsonic lewat username (case-insensitive).
func GetSubsonicTokenByUsername(db *sql.DB, username string) (*SubsonicToken, error) {
	if db == nil {
		return nil, errors.New("store: GetSubsonicTokenByUsername: db nil")
	}
	row := db.QueryRow(
		`SELECT user_id, username, secret_enc, created_at, last_used_at FROM subsonic_tokens WHERE username = ?`,
		strings.TrimSpace(username),
	)
	return scanSubsonicToken(row)
}

// GetSubsonicTokenByUser mengambil token Subsonic milik userID.
func GetSubsonicTokenByUser(db *sql.DB, userID int64) (*SubsonicToken, error) {
	if db == nil {
		return nil, errors.New("store: GetSubsonicTokenByUser: db nil")
	}
	row := db.QueryRow(
		`SELECT user_id, username, secret_enc, created_at, last_used_at FROM subsonic_tokens WHERE user_id = ?`,
		userID,
	)
	return scanSubsonicToken(row)
}

// DeleteSubsonicToken mencabut akses OpenSubsonic milik userID.
func DeleteSubsonicToken(db *sql.DB, userID int64) error {
	if db == nil {
		return errors.New("store: DeleteSubsonicToken: db nil")
	}
	_, err := db.Exec(`DELETE FROM subsonic_tokens WHERE user_id = ?`, userID)
	return err
}

// TouchSubsonicToken mencatat waktu pemakaian terakhir.
func TouchSubsonicToken(db *sql.DB, userID int64) {
	if db == nil {
		return
	}
	_, _ = db.Exec(`UPDATE subsonic_tokens SET last_used_at = ? WHERE user_id = ?`, time.Now().Unix(), userID)
}

func scanSubsonicToken(s scanner) (*SubsonicToken, error) {
	var (
		t        SubsonicToken
		lastUsed sql.NullInt64
	)
	if err := s.Scan(&t.UserID, &t.Username, &t.SecretEnc, &t.CreatedAt, &lastUsed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTokenNotFound
		}
		return nil, fmt.Errorf("store: scan subsonic token: %w", err)
	}
	if lastUsed.Valid {
		v := lastUsed.Int64
		t.LastUsedAt = &v
	}
	return &t, nil
}

// ---- Token API Native (Bearer token untuk klien Rust banksal-player) ------

// APITokenPrefix adalah awalan token Bearer native player.
const APITokenPrefix = "bks_pat_"

const (
	// APITokenPlayerTTL adalah masa berlaku bawaan token scope player (30 hari).
	APITokenPlayerTTL = 30 * 24 * time.Hour
	// APITokenAccountTTL adalah masa berlaku bawaan token scope account (1 jam).
	APITokenAccountTTL = 1 * time.Hour
	// APITokenAdminTTL adalah masa berlaku bawaan token scope admin (2 jam).
	APITokenAdminTTL = 2 * time.Hour
)

// APIToken adalah satu baris tabel api_tokens (token mentah hanya tampil saat dibuat).
type APIToken struct {
	ID         string
	UserID     int64
	Name       string
	Scopes     string
	CreatedAt  int64
	ExpiresAt  *int64
	LastUsedAt *int64
	RevokedAt  *int64
}

// HasScope melaporkan apakah token memuat scope tertentu (dipisahkan koma atau spasi).
func (t *APIToken) HasScope(scope string) bool {
	if t == nil {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(scope))
	if want == "" {
		return false
	}
	for _, part := range strings.FieldsFunc(t.Scopes, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	}) {
		if strings.EqualFold(strings.TrimSpace(part), want) {
			return true
		}
	}
	return false
}

// NormalizeAPITokenScopes memvalidasi dan menormalkan daftar scope token API native.
// Scope yang diizinkan hanya "player", "account", dan "admin"; nilai kosong menjadi "player".
func NormalizeAPITokenScopes(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "player", nil
	}
	seen := make(map[string]bool, 3)
	out := make([]string, 0, 3)
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	}) {
		s := strings.ToLower(strings.TrimSpace(part))
		if s == "" {
			continue
		}
		if s != "player" && s != "account" && s != "admin" {
			return "", fmt.Errorf("%w: scope token tidak dikenal: %s", ErrInvalid, s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return "player", nil
	}
	return strings.Join(out, ","), nil
}

type sqlExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertAPITokenTx(execer sqlExecer, userID int64, name, scopes string) (*APIToken, string, error) {
	name = strings.TrimSpace(name)
	if userID <= 0 || name == "" {
		return nil, "", fmt.Errorf("%w: nama token wajib diisi", ErrInvalid)
	}
	normScopes, err := NormalizeAPITokenScopes(scopes)
	if err != nil {
		return nil, "", err
	}
	scopes = normScopes
	id, err := newHexID(16)
	if err != nil {
		return nil, "", err
	}
	rawSecret, err := newHexID(24)
	if err != nil {
		return nil, "", err
	}
	plain := APITokenPrefix + rawSecret
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])
	now := time.Now().Unix()
	ttl := APITokenPlayerTTL
	tokScope := &APIToken{Scopes: scopes}
	if tokScope.HasScope("admin") {
		ttl = APITokenAdminTTL
	} else if tokScope.HasScope("account") {
		ttl = APITokenAccountTTL
	}
	expiresAt := now + int64(ttl/time.Second)

	_, err = execer.Exec(
		`INSERT INTO api_tokens (id, user_id, name, token_hash, scopes, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, userID, name, hash, scopes, now, expiresAt,
	)
	if err != nil {
		return nil, "", fmt.Errorf("store: simpan api token: %w", err)
	}
	return &APIToken{
		ID:        id,
		UserID:    userID,
		Name:      name,
		Scopes:    scopes,
		CreatedAt: now,
		ExpiresAt: &expiresAt,
	}, plain, nil
}

// CreateAPIToken menerbitkan Bearer token baru untuk userID dan mengembalikan
// (record, plainToken).
func CreateAPIToken(db *sql.DB, userID int64, name, scopes string) (*APIToken, string, error) {
	if db == nil {
		return nil, "", errors.New("store: CreateAPIToken: db nil")
	}
	return insertAPITokenTx(db, userID, name, scopes)
}

// FindAPIToken memverifikasi Bearer token aktif dan belum kedaluwarsa lewat SHA-256.
func FindAPIToken(db *sql.DB, plain string) (*APIToken, error) {
	if db == nil {
		return nil, errors.New("store: FindAPIToken: db nil")
	}
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return nil, ErrTokenNotFound
	}
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])
	now := time.Now().Unix()
	var (
		t        APIToken
		expires  sql.NullInt64
		lastUsed sql.NullInt64
		revoked  sql.NullInt64
	)
	err := db.QueryRow(
		`SELECT id, user_id, name, scopes, created_at, expires_at, last_used_at, revoked_at
		 FROM api_tokens
		 WHERE token_hash = ? AND revoked_at IS NULL AND expires_at IS NOT NULL AND expires_at > ?`,
		hash, now,
	).Scan(&t.ID, &t.UserID, &t.Name, &t.Scopes, &t.CreatedAt, &expires, &lastUsed, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: cari api token: %w", err)
	}
	if expires.Valid {
		v := expires.Int64
		t.ExpiresAt = &v
	}
	if lastUsed.Valid {
		v := lastUsed.Int64
		t.LastUsedAt = &v
	}
	if revoked.Valid {
		v := revoked.Int64
		t.RevokedAt = &v
	}
	return &t, nil
}

// ListAPITokens mengembalikan daftar token API aktif & dicabut milik userID.
func ListAPITokens(db *sql.DB, userID int64) ([]APIToken, error) {
	if db == nil {
		return nil, errors.New("store: ListAPITokens: db nil")
	}
	rows, err := db.Query(
		`SELECT id, user_id, name, scopes, created_at, expires_at, last_used_at, revoked_at
		 FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: daftar api token: %w", err)
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var (
			t        APIToken
			expires  sql.NullInt64
			lastUsed sql.NullInt64
			revoked  sql.NullInt64
		)
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Scopes, &t.CreatedAt, &expires, &lastUsed, &revoked); err != nil {
			return nil, fmt.Errorf("store: scan api token: %w", err)
		}
		if expires.Valid {
			v := expires.Int64
			t.ExpiresAt = &v
		}
		if lastUsed.Valid {
			v := lastUsed.Int64
			t.LastUsedAt = &v
		}
		if revoked.Valid {
			v := revoked.Int64
			t.RevokedAt = &v
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TouchAPIToken mencatat waktu terakhir token dipakai.
func TouchAPIToken(db *sql.DB, id string) {
	if db == nil || id == "" {
		return
	}
	_, _ = db.Exec(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, time.Now().Unix(), id)
}

// RevokeAPIToken mencabut satu token API milik userID.
func RevokeAPIToken(db *sql.DB, userID int64, id string) error {
	if db == nil {
		return errors.New("store: RevokeAPIToken: db nil")
	}
	res, err := db.Exec(
		`UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL`,
		time.Now().Unix(), id, userID,
	)
	if err != nil {
		return fmt.Errorf("store: cabut api token %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// RevokeAllAPITokens mencabut seluruh token API native aktif milik userID
// (misalnya setelah reset atau pergantian kata sandi).
func RevokeAllAPITokens(db *sql.DB, userID int64) (int64, error) {
	if db == nil {
		return 0, errors.New("store: RevokeAllAPITokens: db nil")
	}
	res, err := db.Exec(
		`UPDATE api_tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
		time.Now().Unix(), userID,
	)
	if err != nil {
		return 0, fmt.Errorf("store: cabut semua api token user #%d: %w", userID, err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// PruneRevokedAPITokens menghapus permanen token API native yang sudah dicabut
// atau kedaluwarsa sebelum timestamp `before` (unix detik). Token aktif yang
// belum kedaluwarsa tidak pernah tersentuh.
func PruneRevokedAPITokens(db *sql.DB, before int64) (int64, error) {
	if db == nil {
		return 0, errors.New("store: PruneRevokedAPITokens: db nil")
	}
	res, err := db.Exec(
		`DELETE FROM api_tokens
		 WHERE (revoked_at IS NOT NULL AND revoked_at < ?)
		    OR (expires_at IS NOT NULL AND expires_at < ?)`,
		before, before,
	)
	if err != nil {
		return 0, fmt.Errorf("store: pangkas api_tokens dicabut: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// PendingBlobDelete adalah satu entri antrean penghapusan ulang objek Vault utama.
type PendingBlobDelete struct {
	ID       int64
	Path     string
	Attempts int
}

// EnqueuePendingBlobDelete menyimpan path objek Vault yang gagal dihapus agar
// dapat dicoba ulang oleh worker berkala.
func EnqueuePendingBlobDelete(db *sql.DB, path, lastErr string) error {
	if db == nil || strings.TrimSpace(path) == "" {
		return nil
	}
	now := time.Now().Unix()
	if len(lastErr) > 500 {
		lastErr = lastErr[:500]
	}
	_, err := db.Exec(
		`INSERT INTO pending_blob_deletes (path, attempts, last_error, created_at)
		 VALUES (?, 1, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET attempts = attempts + 1, last_error = excluded.last_error`,
		path, lastErr, now,
	)
	return err
}

// ListPendingBlobDeletes mengembalikan maksimal `limit` entri antrean dengan
// percobaan gagal paling sedikit terlebih dahulu agar path bermasalah tidak
// menahan penghapusan objek baru.
func ListPendingBlobDeletes(db *sql.DB, limit int) ([]PendingBlobDelete, error) {
	if db == nil {
		return nil, errors.New("store: ListPendingBlobDeletes: db nil")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.Query(
		`SELECT id, path, attempts FROM pending_blob_deletes ORDER BY attempts ASC, id ASC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingBlobDelete
	for rows.Next() {
		var p PendingBlobDelete
		if err := rows.Scan(&p.ID, &p.Path, &p.Attempts); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePendingBlobDelete menghapus entri antrean yang sudah berhasil dibersihkan.
func DeletePendingBlobDelete(db *sql.DB, id int64) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`DELETE FROM pending_blob_deletes WHERE id = ?`, id)
	return err
}

// DeletePendingBlobDeleteByPath menghapus entri antrean berdasarkan path objek.
func DeletePendingBlobDeleteByPath(db *sql.DB, path string) error {
	if db == nil || strings.TrimSpace(path) == "" {
		return nil
	}
	_, err := db.Exec(`DELETE FROM pending_blob_deletes WHERE path = ?`, path)
	return err
}

// TouchPendingBlobDeleteError memperbarui hitungan percobaan gagal pada antrean.
func TouchPendingBlobDeleteError(db *sql.DB, id int64, lastErr string) error {
	if db == nil {
		return nil
	}
	if len(lastErr) > 500 {
		lastErr = lastErr[:500]
	}
	_, err := db.Exec(
		`UPDATE pending_blob_deletes SET attempts = attempts + 1, last_error = ? WHERE id = ?`,
		lastErr, id,
	)
	return err
}

// TouchPendingBlobDeleteErrorByPath memperbarui percobaan gagal berdasarkan path.
func TouchPendingBlobDeleteErrorByPath(db *sql.DB, path, lastErr string) error {
	if db == nil || strings.TrimSpace(path) == "" {
		return nil
	}
	if len(lastErr) > 500 {
		lastErr = lastErr[:500]
	}
	_, err := db.Exec(
		`UPDATE pending_blob_deletes SET attempts = attempts + 1, last_error = ? WHERE path = ?`,
		lastErr, path,
	)
	return err
}

// TrackPathInUse melaporkan apakah path objek masih dirujuk oleh track aktif
// di database sehingga worker pembersih tidak menghapus file yang dipakai ulang.
func TrackPathInUse(db *sql.DB, path string) (bool, error) {
	if db == nil {
		return false, errors.New("store: TrackPathInUse: db nil")
	}
	if strings.TrimSpace(path) == "" {
		return false, nil
	}
	var exists int
	err := db.QueryRow(`SELECT 1 FROM tracks WHERE path = ? LIMIT 1`, path).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return exists == 1, nil
}

// UserIDRemap menyimpan pemetaan ID lama sebelum migrasi v10 ke ID acak baru
// agar blob AES-GCM yang terikat AAD ID lama bisa didekripsi dan di-reseal.
type UserIDRemap struct {
	NewID int64
	OldID int64
}

// LegacyUserID mengembalikan ID lama (pra-v10) bila userID berasal dari migrasi v10.
func LegacyUserID(db *sql.DB, newID int64) (int64, bool, error) {
	if db == nil {
		return 0, false, errors.New("store: LegacyUserID: db nil")
	}
	var oldID int64
	err := db.QueryRow(`SELECT old_id FROM user_id_remap WHERE new_id = ?`, newID).Scan(&oldID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("store: baca legacy user id #%d: %w", newID, err)
	}
	return oldID, true, nil
}

// ListUserIDRemaps mengembalikan semua entri remap ID lama→baru yang belum dibersihkan.
func ListUserIDRemaps(db *sql.DB) ([]UserIDRemap, error) {
	if db == nil {
		return nil, errors.New("store: ListUserIDRemaps: db nil")
	}
	rows, err := db.Query(`SELECT new_id, old_id FROM user_id_remap`)
	if err != nil {
		return nil, fmt.Errorf("store: daftar user_id_remap: %w", err)
	}
	defer rows.Close()
	var out []UserIDRemap
	for rows.Next() {
		var r UserIDRemap
		if err := rows.Scan(&r.NewID, &r.OldID); err != nil {
			return nil, fmt.Errorf("store: scan user_id_remap: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteUserIDRemap menghapus catatan remap setelah seluruh secret user berhasil di-reseal.
func DeleteUserIDRemap(db *sql.DB, newID int64) error {
	if db == nil {
		return errors.New("store: DeleteUserIDRemap: db nil")
	}
	_, err := db.Exec(`DELETE FROM user_id_remap WHERE new_id = ?`, newID)
	return err
}

// UpdateSubsonicTokenSecret memperbarui ciphertext App Password OpenSubsonic
// milik userID (dipakai saat re-seal AAD dari ID lama pra-v10 ke ID baru).
func UpdateSubsonicTokenSecret(db *sql.DB, userID int64, secretEnc []byte) error {
	if db == nil {
		return errors.New("store: UpdateSubsonicTokenSecret: db nil")
	}
	if len(secretEnc) == 0 {
		return fmt.Errorf("%w: secret_enc kosong", ErrInvalid)
	}
	_, err := db.Exec(`UPDATE subsonic_tokens SET secret_enc = ? WHERE user_id = ?`, secretEnc, userID)
	return err
}

// UpdateUserStorageSecrets memperbarui ciphertext access_key & secret_key BYO R2
// (dipakai saat re-seal AAD dari ID lama pra-v10 ke ID baru).
func UpdateUserStorageSecrets(db *sql.DB, userID int64, storageID string, accessKeyEnc, secretKeyEnc []byte) error {
	if db == nil {
		return errors.New("store: UpdateUserStorageSecrets: db nil")
	}
	if len(accessKeyEnc) == 0 || len(secretKeyEnc) == 0 {
		return fmt.Errorf("%w: kredensial BYO kosong", ErrInvalid)
	}
	_, err := db.Exec(
		`UPDATE user_storages SET access_key_enc = ?, secret_key_enc = ? WHERE user_id = ? AND id = ?`,
		accessKeyEnc, secretKeyEnc, userID, storageID,
	)
	return err
}

func newHexID(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("store: baca byte acak: %w", err)
	}
	return hex.EncodeToString(b), nil
}
