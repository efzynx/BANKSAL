package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

const (
	BillingProviderMayar      = "mayar"
	BillingProviderQRISManual = "qris_manual"

	BillingKindSubscription = "subscription"
	BillingKindBYOUnlock    = "byo_unlock"
	BillingKindDonation     = "donation"

	BillingPeriodMonthly = "monthly"
	BillingPeriodYearly  = "yearly"
	BillingPeriodOnce    = "once"

	BillingStatusCreating             = "creating"
	BillingStatusPending              = "pending"
	BillingStatusAwaitingVerification = "awaiting_verification"
	BillingStatusPaid                 = "paid"
	BillingStatusExpired              = "expired"
	BillingStatusFailed               = "failed"
	BillingStatusCancelled            = "cancelled"

	SubStatusActive  = "active"
	SubStatusGrace   = "grace"
	SubStatusExpired = "expired"

	WebhookStatusAuditOnly  = "audit_only"
	WebhookStatusProcessing = "processing"
	WebhookStatusCompleted  = "completed"
	WebhookStatusFailed     = "failed"

	// GracePeriodSeconds adalah masa tenggang 3 hari setelah periode berakhir.
	GracePeriodSeconds int64 = 3 * 86400
	// MonthlyPeriodSeconds adalah durasi langganan bulanan (30 hari).
	MonthlyPeriodSeconds int64 = 30 * 86400
	// YearlyPeriodSeconds adalah durasi langganan tahunan (365 hari).
	YearlyPeriodSeconds int64 = 365 * 86400
)

var (
	ErrBillingOrderNotFound = errors.New("store: order billing tidak ditemukan")
	ErrCheckoutInProgress   = errors.New("store: checkout sedang diproses")
	ErrWebhookAlreadyDone   = errors.New("store: webhook sudah selesai diproses")
	ErrWebhookLeaseActive   = errors.New("store: webhook sedang diproses worker lain")
)

const (
	// CreatingReservationTTLSeconds adalah batas waktu reservasi 'creating' sebelum dianggap stale.
	CreatingReservationTTLSeconds int64 = 120
	// MaxAuditOnlyWebhooks membatasi jumlah baris audit webhook tanpa txID agar DB tidak membengkak.
	MaxAuditOnlyWebhooks = 1000
	// MaxQRISUniqueCode adalah batas atas kode unik acak untuk QRIS Mandiri.
	MaxQRISUniqueCode = 499
	// MaxActiveQRISOrdersPerUser membatasi order aktif QRIS Mandiri per akun agar tidak menghabiskan slot kode unik.
	MaxActiveQRISOrdersPerUser = 3
	// QRISConfirmGraceMs memberi toleransi 15 menit setelah timer berakhir agar pembeli yang transfer dekat batas waktu tetap bisa konfirmasi.
	QRISConfirmGraceMs int64 = 15 * 60 * 1000
	// QRISAwaitingTimeoutSeconds melepaskan reservasi awaiting_verification yang tidak ditinjau selama 72 jam.
	QRISAwaitingTimeoutSeconds int64 = 72 * 3600
)

var (
	ErrNoUniqueCodeAvailable = errors.New("store: seluruh kode unik QRIS sedang terpakai, coba lagi sebentar")
	ErrTooManyActiveOrders   = errors.New("store: batas maksimum order QRIS aktif tercapai")
	ErrUserHasActiveOrder    = errors.New("store: masih ada transaksi aktif yang belum selesai")
	ErrCannotCancelOrder     = errors.New("store: transaksi tidak dapat dibatalkan")
	ErrAmountInUse           = errors.New("store: nominal sedang dipakai transaksi QRIS aktif lain")
	ErrOrderExpired          = errors.New("store: order QRIS sudah melewati batas waktu")
)

// BillingTransaction adalah satu baris pada tabel billing_transactions.
type BillingTransaction struct {
	ID                  string `json:"id"`
	UserID              int64  `json:"user_id"`
	Provider            string `json:"provider"`
	Kind                string `json:"kind"`
	TierSlug            string `json:"tier_slug,omitempty"`
	BillingPeriod       string `json:"billing_period,omitempty"`
	BaseAmountIDR       int64  `json:"base_amount_idr"`
	UniqueCode          int    `json:"unique_code,omitempty"`
	AmountIDR           int64  `json:"amount_idr"`
	ChannelCode         string `json:"channel_code"`
	Status              string `json:"status"`
	MayarInvoiceID      string `json:"mayar_invoice_id,omitempty"`
	MayarTransactionID  string `json:"mayar_transaction_id,omitempty"`
	PaymentLink         string `json:"payment_link,omitempty"`
	InstrumentJSON      string `json:"instrument_json,omitempty"`
	InstrumentExpiresAt int64  `json:"instrument_expires_at,omitempty"`
	InvoiceExpiresAt    int64  `json:"invoice_expires_at,omitempty"`
	PeriodStart         int64  `json:"period_start,omitempty"`
	PeriodEnd           int64  `json:"period_end,omitempty"`
	PayerNote           string `json:"payer_note,omitempty"`
	ReviewedBy          *int64 `json:"reviewed_by,omitempty"`
	ReviewedAt          int64  `json:"reviewed_at,omitempty"`
	LastPolledAt        int64  `json:"last_polled_at,omitempty"`
	PollCount           int    `json:"poll_count,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	CreatedAt           int64  `json:"created_at"`
	UpdatedAt           int64  `json:"updated_at"`
}

// AdminBillingTransaction melengkapi BillingTransaction dengan identitas akun untuk panel admin.
type AdminBillingTransaction struct {
	BillingTransaction
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

// Subscription adalah satu baris pada tabel subscriptions.
type Subscription struct {
	UserID             int64  `json:"user_id"`
	TierSlug           string `json:"tier_slug"`
	Status             string `json:"status"`
	BillingPeriod      string `json:"billing_period"`
	CurrentPeriodStart int64  `json:"current_period_start"`
	CurrentPeriodEnd   int64  `json:"current_period_end"`
	GraceUntil         int64  `json:"grace_until"`
	LastTransactionID  string `json:"last_transaction_id,omitempty"`
	UpdatedAt          int64  `json:"updated_at"`
}

// WebhookDelivery adalah satu baris pada tabel webhook_deliveries.
type WebhookDelivery struct {
	ID               int64  `json:"id"`
	TransactionID    string `json:"transaction_id,omitempty"`
	EventType        string `json:"event_type"`
	Verified         bool   `json:"verified"`
	Status           string `json:"status"`
	AttemptCount     int    `json:"attempt_count"`
	LastError        string `json:"last_error,omitempty"`
	LockedUntil      int64  `json:"locked_until"`
	SanitizedPayload string `json:"sanitized_payload,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	CompletedAt      int64  `json:"completed_at,omitempty"`
}

const billingTxColumns = `id, user_id, provider, kind, tier_slug, billing_period, base_amount_idr, unique_code, amount_idr, channel_code,
  status, mayar_invoice_id, mayar_transaction_id, payment_link, instrument_json,
  instrument_expires_at, invoice_expires_at, period_start, period_end,
  payer_note, reviewed_by, reviewed_at,
  last_polled_at, poll_count, last_error, created_at, updated_at`

const billingTxColumnsAliased = `t.id, t.user_id, t.provider, t.kind, t.tier_slug, t.billing_period, t.base_amount_idr, t.unique_code, t.amount_idr, t.channel_code,
  t.status, t.mayar_invoice_id, t.mayar_transaction_id, t.payment_link, t.instrument_json,
  t.instrument_expires_at, t.invoice_expires_at, t.period_start, t.period_end,
  t.payer_note, t.reviewed_by, t.reviewed_at,
  t.last_polled_at, t.poll_count, t.last_error, t.created_at, t.updated_at`

func scanBillingTx(row scanner) (*BillingTransaction, error) {
	var (
		tx         BillingTransaction
		reviewedBy sql.NullInt64
	)
	if err := row.Scan(
		&tx.ID, &tx.UserID, &tx.Provider, &tx.Kind, &tx.TierSlug, &tx.BillingPeriod, &tx.BaseAmountIDR, &tx.UniqueCode, &tx.AmountIDR, &tx.ChannelCode,
		&tx.Status, &tx.MayarInvoiceID, &tx.MayarTransactionID, &tx.PaymentLink, &tx.InstrumentJSON,
		&tx.InstrumentExpiresAt, &tx.InvoiceExpiresAt, &tx.PeriodStart, &tx.PeriodEnd,
		&tx.PayerNote, &reviewedBy, &tx.ReviewedAt,
		&tx.LastPolledAt, &tx.PollCount, &tx.LastError, &tx.CreatedAt, &tx.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if reviewedBy.Valid {
		v := reviewedBy.Int64
		tx.ReviewedBy = &v
	}
	if tx.BaseAmountIDR == 0 {
		tx.BaseAmountIDR = tx.AmountIDR
	}
	if tx.Provider == "" {
		tx.Provider = BillingProviderMayar
	}
	return &tx, nil
}

// ListPurchasableTiers mengembalikan tier yang ditandai is_purchasable=1 dan memiliki harga > 0.
func ListPurchasableTiers(db *sql.DB) ([]TierDef, error) {
	tiers, err := ListTiers(db)
	if err != nil {
		return nil, err
	}
	out := make([]TierDef, 0, len(tiers))
	for _, t := range tiers {
		if t.IsPurchasable && (t.PriceMonthlyIDR > 0 || t.PriceYearlyIDR > 0) {
			out = append(out, t)
		}
	}
	return out, nil
}

// CreateBillingTransaction menyimpan order baru sebelum memanggil API Mayar.
func CreateBillingTransaction(db *sql.DB, tx *BillingTransaction) error {
	if db == nil {
		return errors.New("store: CreateBillingTransaction: db nil")
	}
	now := tx.CreatedAt
	if now <= 0 {
		now = time.Now().Unix()
	}
	tx.CreatedAt = now
	tx.UpdatedAt = now
	if tx.Provider == "" {
		tx.Provider = BillingProviderMayar
	}
	if tx.BaseAmountIDR == 0 {
		tx.BaseAmountIDR = tx.AmountIDR
	}
	_, err := db.Exec(`
		INSERT INTO billing_transactions (
			id, user_id, provider, kind, tier_slug, billing_period, base_amount_idr, unique_code, amount_idr, channel_code,
			status, mayar_invoice_id, mayar_transaction_id, payment_link, instrument_json,
			instrument_expires_at, invoice_expires_at, period_start, period_end,
			payer_note, reviewed_by, reviewed_at,
			last_polled_at, poll_count, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tx.ID, tx.UserID, tx.Provider, tx.Kind, tx.TierSlug, tx.BillingPeriod, tx.BaseAmountIDR, tx.UniqueCode, tx.AmountIDR, tx.ChannelCode,
		tx.Status, tx.MayarInvoiceID, tx.MayarTransactionID, tx.PaymentLink, tx.InstrumentJSON,
		tx.InstrumentExpiresAt, tx.InvoiceExpiresAt, tx.PeriodStart, tx.PeriodEnd,
		tx.PayerNote, nullableInt64Ptr(tx.ReviewedBy), tx.ReviewedAt,
		tx.LastPolledAt, tx.PollCount, tx.LastError, tx.CreatedAt, tx.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("store: simpan billing_transaction %q: %w", tx.ID, err)
	}
	return nil
}

// UpdateBillingTransactionProvider memperbarui metadata Mayar setelah create berhasil.
// Hanya memperbarui baris yang masih berstatus 'creating' agar respons lambat tidak
// menghidupkan kembali reservasi yang sudah dilepas.
func UpdateBillingTransactionProvider(
	db *sql.DB,
	id string,
	status, invoiceID, mayarTxID, link, instrumentJSON string,
	instrumentExpMs, invoiceExpMs int64,
	nowUnix int64,
) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	res, err := db.Exec(`
		UPDATE billing_transactions
		SET status = ?,
		    mayar_invoice_id = ?,
		    mayar_transaction_id = ?,
		    payment_link = ?,
		    instrument_json = ?,
		    instrument_expires_at = ?,
		    invoice_expires_at = ?,
		    last_error = '',
		    updated_at = ?
		WHERE id = ? AND status = 'creating'`,
		status, invoiceID, mayarTxID, link, instrumentJSON,
		instrumentExpMs, invoiceExpMs, nowUnix, id,
	)
	if err != nil {
		return fmt.Errorf("store: perbarui provider billing_transaction %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBillingOrderNotFound
	}
	return nil
}

// MarkBillingTransactionStatus memperbarui status dan pesan error terakhir.
func MarkBillingTransactionStatus(db *sql.DB, id, status, lastErr string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	_, err := db.Exec(`
		UPDATE billing_transactions
		SET status = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND status != 'paid'`,
		status, truncateStr(lastErr, 500), nowUnix, id,
	)
	return err
}

// TouchBillingTransactionPoll mencatat waktu polling provider terakhir.
func TouchBillingTransactionPoll(db *sql.DB, id string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	_, err := db.Exec(`
		UPDATE billing_transactions
		SET last_polled_at = ?, poll_count = poll_count + 1, updated_at = ?
		WHERE id = ?`,
		nowUnix, nowUnix, id,
	)
	return err
}

// FindReusablePendingOrder mencari order pending yang belum kedaluwarsa untuk
// kombinasi produk + periode + kanal + nominal yang identik.
func FindReusablePendingOrder(db *sql.DB, userID int64, kind, tierSlug, period, channelCode string, amountIDR, nowMs int64) (*BillingTransaction, error) {
	row := db.QueryRow(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE user_id = ?
		  AND kind = ?
		  AND tier_slug = ?
		  AND billing_period = ?
		  AND channel_code = ?
		  AND amount_idr = ?
		  AND status = 'pending'
		  AND mayar_transaction_id != ''
		  AND (
		    (instrument_expires_at > 0 AND instrument_expires_at > ?)
		    OR (instrument_expires_at = 0 AND (invoice_expires_at = 0 OR invoice_expires_at > ?))
		  )
		ORDER BY created_at DESC
		LIMIT 1`,
		userID, kind, tierSlug, period, channelCode, amountIDR, nowMs, nowMs,
	)
	tx, err := scanBillingTx(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// BillingTransactionByID mengambil order berdasarkan ID internal.
func BillingTransactionByID(db *sql.DB, id string) (*BillingTransaction, error) {
	row := db.QueryRow(`SELECT `+billingTxColumns+` FROM billing_transactions WHERE id = ?`, id)
	tx, err := scanBillingTx(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// BillingTransactionByMayarTxID mencari order berdasarkan transactionId Mayar.
func BillingTransactionByMayarTxID(db *sql.DB, mayarTxID string) (*BillingTransaction, error) {
	mayarTxID = strings.TrimSpace(mayarTxID)
	if mayarTxID == "" {
		return nil, ErrBillingOrderNotFound
	}
	row := db.QueryRow(`SELECT `+billingTxColumns+` FROM billing_transactions WHERE mayar_transaction_id = ?`, mayarTxID)
	tx, err := scanBillingTx(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// ListBillingTransactionsByUser mengembalikan riwayat transaksi milik satu akun.
func ListBillingTransactionsByUser(db *sql.DB, userID int64, limit int) ([]*BillingTransaction, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := db.Query(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE user_id = ?
		ORDER BY created_at DESC
		LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BillingTransaction
	for rows.Next() {
		tx, err := scanBillingTx(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tx)
	}
	return out, rows.Err()
}

// ListAllBillingTransactions mengembalikan daftar transaksi terbaru untuk admin.
func ListAllBillingTransactions(db *sql.DB, limit int) ([]*BillingTransaction, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.Query(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		ORDER BY created_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BillingTransaction
	for rows.Next() {
		tx, err := scanBillingTx(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tx)
	}
	return out, rows.Err()
}

// ListAllAdminBillingTransactions mengembalikan daftar transaksi terbaru lengkap dengan akun untuk admin.
func ListAllAdminBillingTransactions(db *sql.DB, limit int) ([]AdminBillingTransaction, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.Query(`
		SELECT `+billingTxColumnsAliased+`, COALESCE(u.username, ''), COALESCE(u.display_name, '')
		FROM billing_transactions t
		LEFT JOIN users u ON u.id = t.user_id
		ORDER BY CASE WHEN t.status = 'awaiting_verification' THEN 0 ELSE 1 END ASC, t.created_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdminBillingTransaction
	for rows.Next() {
		var (
			tx         BillingTransaction
			reviewedBy sql.NullInt64
			username   string
			display    string
		)
		if err := rows.Scan(
			&tx.ID, &tx.UserID, &tx.Provider, &tx.Kind, &tx.TierSlug, &tx.BillingPeriod, &tx.BaseAmountIDR, &tx.UniqueCode, &tx.AmountIDR, &tx.ChannelCode,
			&tx.Status, &tx.MayarInvoiceID, &tx.MayarTransactionID, &tx.PaymentLink, &tx.InstrumentJSON,
			&tx.InstrumentExpiresAt, &tx.InvoiceExpiresAt, &tx.PeriodStart, &tx.PeriodEnd,
			&tx.PayerNote, &reviewedBy, &tx.ReviewedAt,
			&tx.LastPolledAt, &tx.PollCount, &tx.LastError, &tx.CreatedAt, &tx.UpdatedAt,
			&username, &display,
		); err != nil {
			return nil, err
		}
		if reviewedBy.Valid {
			v := reviewedBy.Int64
			tx.ReviewedBy = &v
		}
		if tx.BaseAmountIDR == 0 {
			tx.BaseAmountIDR = tx.AmountIDR
		}
		if tx.Provider == "" {
			tx.Provider = BillingProviderMayar
		}
		out = append(out, AdminBillingTransaction{
			BillingTransaction: tx,
			Username:           username,
			DisplayName:        display,
		})
	}
	return out, rows.Err()
}

// CountPendingManualBillingOrders menghitung order QRIS Mandiri yang menunggu verifikasi admin.
func CountPendingManualBillingOrders(db *sql.DB) int {
	if db == nil {
		return 0
	}
	var n int
	_ = db.QueryRow(`
		SELECT COUNT(*) FROM billing_transactions
		WHERE provider = 'qris_manual' AND status = 'awaiting_verification'`).Scan(&n)
	return n
}

// ReserveBillingOrder secara atomik mengembalikan order pending yang masih berlaku,
// menolak bila reservasi 'creating' segar masih berjalan, atau membuat reservasi
// baru setelah menandai reservasi lama yang kedaluwarsa/stale.
func ReserveBillingOrder(db *sql.DB, order *BillingTransaction, nowUnix, nowMs int64) (existing *BillingTransaction, err error) {
	if db == nil {
		return nil, errors.New("store: ReserveBillingOrder: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if nowMs <= 0 {
		nowMs = nowUnix * 1000
	}
	if order.Provider == "" {
		order.Provider = BillingProviderMayar
	}
	if order.BaseAmountIDR == 0 {
		order.BaseAmountIDR = order.AmountIDR
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Bersihkan reservasi lama yang sudah kedaluwarsa atau stale sebelum cek/insert.
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'reservasi kedaluwarsa', updated_at = ?
		WHERE user_id = ? AND provider = ? AND kind = ? AND tier_slug = ? AND billing_period = ? AND channel_code = ? AND base_amount_idr = ?
		  AND status = 'pending'
		  AND (
		    (instrument_expires_at > 0 AND instrument_expires_at <= ?)
		    OR (instrument_expires_at = 0 AND invoice_expires_at > 0 AND invoice_expires_at <= ?)
		  )`,
		nowUnix, order.UserID, order.Provider, order.Kind, order.TierSlug, order.BillingPeriod, order.ChannelCode, order.BaseAmountIDR,
		nowMs, nowMs,
	)
	// Bersihkan reservasi QRIS Mandiri kedaluwarsa & creating stale milik user ini.
	// Order Mayar pending tidak dilepas paksa sebelum reconciler memeriksa status providernya.
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'reservasi kedaluwarsa', updated_at = ?
		WHERE user_id = ?
		  AND provider = 'qris_manual'
		  AND status = 'pending'
		  AND invoice_expires_at > 0
		  AND invoice_expires_at + ? <= ?`,
		nowUnix, order.UserID, QRISConfirmGraceMs, nowMs,
	)
	awaitCutoff := nowUnix - QRISAwaitingTimeoutSeconds
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'batas waktu verifikasi admin (72 jam) terlewati', updated_at = ?
		WHERE user_id = ?
		  AND provider = 'qris_manual'
		  AND status = 'awaiting_verification'
		  AND updated_at <= ?`,
		nowUnix, order.UserID, awaitCutoff,
	)
	staleCutoff := nowUnix - CreatingReservationTTLSeconds
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'failed', last_error = 'reservasi creating kedaluwarsa', updated_at = ?
		WHERE user_id = ?
		  AND status = 'creating' AND updated_at <= ?`,
		nowUnix, order.UserID, staleCutoff,
	)

	cur, serr := scanBillingTx(tx.QueryRow(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE user_id = ?
		  AND status IN ('creating', 'pending', 'awaiting_verification')
		ORDER BY created_at DESC
		LIMIT 1`,
		order.UserID,
	))
	if serr == nil {
		sameOrder := cur.Provider == order.Provider &&
			cur.Kind == order.Kind &&
			cur.TierSlug == order.TierSlug &&
			cur.BillingPeriod == order.BillingPeriod &&
			cur.ChannelCode == order.ChannelCode &&
			cur.BaseAmountIDR == order.BaseAmountIDR
		if sameOrder {
			if cur.Status == BillingStatusPending && cur.MayarTransactionID != "" {
				if cerr := tx.Commit(); cerr != nil {
					return nil, cerr
				}
				return cur, nil
			}
			return nil, ErrCheckoutInProgress
		}
		if cerr := tx.Commit(); cerr != nil {
			return nil, cerr
		}
		return cur, ErrUserHasActiveOrder
	}
	if !errors.Is(serr, sql.ErrNoRows) {
		return nil, serr
	}

	order.CreatedAt = nowUnix
	order.UpdatedAt = nowUnix
	if _, err := tx.Exec(`
		INSERT INTO billing_transactions (
			id, user_id, provider, kind, tier_slug, billing_period, base_amount_idr, unique_code, amount_idr, channel_code,
			status, mayar_invoice_id, mayar_transaction_id, payment_link, instrument_json,
			instrument_expires_at, invoice_expires_at, period_start, period_end,
			payer_note, reviewed_by, reviewed_at,
			last_polled_at, poll_count, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		order.ID, order.UserID, order.Provider, order.Kind, order.TierSlug, order.BillingPeriod, order.BaseAmountIDR, order.UniqueCode, order.AmountIDR, order.ChannelCode,
		order.Status, order.MayarInvoiceID, order.MayarTransactionID, order.PaymentLink, order.InstrumentJSON,
		order.InstrumentExpiresAt, order.InvoiceExpiresAt, order.PeriodStart, order.PeriodEnd,
		order.PayerNote, nullableInt64Ptr(order.ReviewedBy), order.ReviewedAt,
		order.LastPolledAt, order.PollCount, order.LastError, order.CreatedAt, order.UpdatedAt,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrCheckoutInProgress
		}
		return nil, fmt.Errorf("store: reservasi billing_transaction %q: %w", order.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return nil, nil
}

// ReserveQRISManualOrder secara atomik mengembalikan order QRIS Mandiri aktif yang sama
// atau membuat order baru lengkap dengan kode unik bebas bentrok dan payload QRIS dinamis.
func ReserveQRISManualOrder(
	db *sql.DB,
	order *BillingTransaction,
	uniqueCodeEnabled bool,
	buildInstrument func(payableAmount int64) (string, error),
	nowUnix, nowMs int64,
) (existing *BillingTransaction, err error) {
	if db == nil {
		return nil, errors.New("store: ReserveQRISManualOrder: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if nowMs <= 0 {
		nowMs = nowUnix * 1000
	}
	order.Provider = BillingProviderQRISManual
	if order.BaseAmountIDR == 0 {
		order.BaseAmountIDR = order.AmountIDR
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Bersihkan order QRIS 'pending' yang melewati grace window konfirmasi dan
	// 'awaiting_verification' yang tidak ditinjau lebih dari 72 jam.
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'waktu bayar QRIS habis', updated_at = ?
		WHERE provider = 'qris_manual'
		  AND status = 'pending'
		  AND invoice_expires_at > 0
		  AND invoice_expires_at + ? <= ?`,
		nowUnix, QRISConfirmGraceMs, nowMs,
	)
	awaitCutoff := nowUnix - QRISAwaitingTimeoutSeconds
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'batas waktu verifikasi admin (72 jam) terlewati', updated_at = ?
		WHERE provider = 'qris_manual'
		  AND status = 'awaiting_verification'
		  AND updated_at <= ?`,
		nowUnix, awaitCutoff,
	)

	// Hanya bersihkan creating stale milik user ini; jangan melepas order pending Mayar
	// tanpa verifikasi status provider terlebih dahulu.
	staleCutoff := nowUnix - CreatingReservationTTLSeconds
	_, _ = tx.Exec(`
		UPDATE billing_transactions
		SET status = 'failed', last_error = 'reservasi creating kedaluwarsa', updated_at = ?
		WHERE user_id = ? AND status = 'creating' AND updated_at <= ?`,
		nowUnix, order.UserID, staleCutoff,
	)

	// Satu user hanya boleh memiliki 1 transaksi aktif (anti double order).
	cur, serr := scanBillingTx(tx.QueryRow(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE user_id = ?
		  AND status IN ('creating', 'pending', 'awaiting_verification')
		ORDER BY created_at DESC
		LIMIT 1`,
		order.UserID,
	))
	if serr == nil {
		sameOrder := cur.Provider == BillingProviderQRISManual &&
			cur.Kind == order.Kind &&
			cur.TierSlug == order.TierSlug &&
			cur.BillingPeriod == order.BillingPeriod &&
			cur.ChannelCode == order.ChannelCode &&
			cur.BaseAmountIDR == order.BaseAmountIDR
		if cerr := tx.Commit(); cerr != nil {
			return nil, cerr
		}
		if sameOrder && cur.Status != BillingStatusCreating {
			return cur, nil
		}
		return cur, ErrUserHasActiveOrder
	}
	if !errors.Is(serr, sql.ErrNoRows) {
		return nil, serr
	}

	used := make(map[int64]bool)
	rows, err := tx.Query(`
		SELECT amount_idr FROM billing_transactions
		WHERE provider = 'qris_manual'
		  AND status IN ('creating', 'pending', 'awaiting_verification')`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var amt int64
		if serr := rows.Scan(&amt); serr == nil {
			used[amt] = true
		}
	}
	rows.Close()

	uniqueCode := 0
	if uniqueCodeEnabled {
		startN, rerr := rand.Int(rand.Reader, big.NewInt(MaxQRISUniqueCode))
		if rerr != nil {
			return nil, rerr
		}
		start := int(startN.Int64()) + 1
		found := false
		for i := 0; i < MaxQRISUniqueCode; i++ {
			cand := ((start - 1 + i) % MaxQRISUniqueCode) + 1
			if !used[order.BaseAmountIDR+int64(cand)] {
				uniqueCode = cand
				found = true
				break
			}
		}
		if !found {
			return nil, ErrNoUniqueCodeAvailable
		}
	} else if used[order.BaseAmountIDR] {
		return nil, ErrAmountInUse
	}

	payable := order.BaseAmountIDR + int64(uniqueCode)
	instJSON, err := buildInstrument(payable)
	if err != nil {
		return nil, err
	}

	order.UniqueCode = uniqueCode
	order.AmountIDR = payable
	order.Status = BillingStatusPending
	order.InstrumentJSON = instJSON
	order.CreatedAt = nowUnix
	order.UpdatedAt = nowUnix

	if _, err := tx.Exec(`
		INSERT INTO billing_transactions (
			id, user_id, provider, kind, tier_slug, billing_period, base_amount_idr, unique_code, amount_idr, channel_code,
			status, mayar_invoice_id, mayar_transaction_id, payment_link, instrument_json,
			instrument_expires_at, invoice_expires_at, period_start, period_end,
			payer_note, reviewed_by, reviewed_at,
			last_polled_at, poll_count, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		order.ID, order.UserID, order.Provider, order.Kind, order.TierSlug, order.BillingPeriod, order.BaseAmountIDR, order.UniqueCode, order.AmountIDR, order.ChannelCode,
		order.Status, "", "", "", order.InstrumentJSON,
		order.InstrumentExpiresAt, order.InvoiceExpiresAt, 0, 0,
		"", nil, 0,
		0, 0, "", order.CreatedAt, order.UpdatedAt,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrCheckoutInProgress
		}
		return nil, fmt.Errorf("store: reservasi qris_manual %q: %w", order.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return nil, nil
}

// MarkManualOrderAwaitingVerification menandai order QRIS Mandiri sebagai menunggu verifikasi admin.
// Tidak pernah mengubah status menjadi paid.
func MarkManualOrderAwaitingVerification(db *sql.DB, orderID string, userID int64, payerNote string, nowUnix, nowMs int64) (*BillingTransaction, error) {
	if db == nil {
		return nil, errors.New("store: MarkManualOrderAwaitingVerification: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if nowMs <= 0 {
		nowMs = nowUnix * 1000
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	order, err := scanBillingTx(tx.QueryRow(`SELECT `+billingTxColumns+` FROM billing_transactions WHERE id = ?`, orderID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if order.UserID != userID || order.Provider != BillingProviderQRISManual {
		return nil, ErrBillingOrderNotFound
	}
	if order.Status == BillingStatusAwaitingVerification {
		_ = tx.Commit()
		return order, nil
	}
	if order.Status != BillingStatusPending && order.Status != BillingStatusExpired {
		return nil, fmt.Errorf("store: status order tidak dapat dikonfirmasi (%s)", order.Status)
	}
	if order.InvoiceExpiresAt > 0 && order.InvoiceExpiresAt+QRISConfirmGraceMs <= nowMs {
		if order.Status == BillingStatusPending {
			_, _ = tx.Exec(`UPDATE billing_transactions SET status = 'expired', last_error = 'waktu bayar QRIS habis', updated_at = ? WHERE id = ?`, nowUnix, orderID)
			_ = tx.Commit()
		}
		return nil, ErrOrderExpired
	}
	note := truncateStr(strings.TrimSpace(payerNote), 200)
	if _, err := tx.Exec(`
		UPDATE billing_transactions
		SET status = ?, payer_note = ?, last_error = '', updated_at = ?
		WHERE id = ? AND status IN ('pending', 'expired')`,
		BillingStatusAwaitingVerification, note, nowUnix, orderID,
	); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, 'billing_awaiting_verification', NULL, ?, NULL, ?)`,
		nowUnix, userID, truncateStr(fmt.Sprintf("qris_manual %s Rp%d", order.ID, order.AmountIDR), 200),
	)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	order.Status = BillingStatusAwaitingVerification
	order.PayerNote = note
	order.UpdatedAt = nowUnix
	return order, nil
}

// CancelPendingBillingOrder membatalkan order QRIS Mandiri milik userID yang masih berstatus pending.
// Order Mayar otomatis, paid, atau awaiting_verification tidak dapat dibatalkan manual oleh pengguna.
func CancelPendingBillingOrder(db *sql.DB, orderID string, userID int64, nowUnix int64) (*BillingTransaction, error) {
	if db == nil {
		return nil, errors.New("store: CancelPendingBillingOrder: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	order, err := scanBillingTx(tx.QueryRow(`SELECT `+billingTxColumns+` FROM billing_transactions WHERE id = ?`, orderID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if order.UserID != userID {
		return nil, ErrBillingOrderNotFound
	}
	if order.Provider != BillingProviderQRISManual || order.Status != BillingStatusPending {
		return nil, ErrCannotCancelOrder
	}
	const reason = "dibatalkan oleh pengguna"
	if _, err := tx.Exec(`
		UPDATE billing_transactions
		SET status = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'pending'`,
		BillingStatusCancelled, reason, nowUnix, orderID,
	); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, 'billing_cancelled', NULL, ?, NULL, ?)`,
		nowUnix, userID, truncateStr(fmt.Sprintf("%s %s", order.Provider, order.ID), 200),
	)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	order.Status = BillingStatusCancelled
	order.LastError = reason
	order.UpdatedAt = nowUnix
	return order, nil
}

// RejectManualBillingOrder menolak order QRIS Mandiri yang sedang menunggu verifikasi/pembayaran.
func RejectManualBillingOrder(db *sql.DB, orderID string, reviewerID int64, reason string, nowUnix int64) (*BillingTransaction, error) {
	if db == nil {
		return nil, errors.New("store: RejectManualBillingOrder: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	order, err := scanBillingTx(tx.QueryRow(`SELECT `+billingTxColumns+` FROM billing_transactions WHERE id = ?`, orderID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if order.Provider != BillingProviderQRISManual {
		return nil, errors.New("store: hanya order QRIS Mandiri yang dapat ditolak manual")
	}
	if order.Status != BillingStatusPending && order.Status != BillingStatusAwaitingVerification {
		return nil, fmt.Errorf("store: status order tidak dapat ditolak (%s)", order.Status)
	}
	msg := truncateStr(strings.TrimSpace(reason), 300)
	if msg == "" {
		msg = "ditolak oleh admin"
	}
	if _, err := tx.Exec(`
		UPDATE billing_transactions
		SET status = ?, last_error = ?, reviewed_by = ?, reviewed_at = ?, updated_at = ?
		WHERE id = ?`,
		BillingStatusCancelled, msg, reviewerID, nowUnix, nowUnix, orderID,
	); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, 'billing_rejected', NULL, ?, NULL, ?)`,
		nowUnix, order.UserID, truncateStr(fmt.Sprintf("qris_manual %s: %s", order.ID, msg), 200),
	)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	order.Status = BillingStatusCancelled
	order.LastError = msg
	order.ReviewedBy = &reviewerID
	order.ReviewedAt = nowUnix
	order.UpdatedAt = nowUnix
	return order, nil
}

// AttachMayarTxToOrder memulihkan order 'creating' yang kehilangan write metadata
// menggunakan orderId dari extraData webhook.
func AttachMayarTxToOrder(db *sql.DB, orderID, mayarTxID string, nowUnix int64) (*BillingTransaction, error) {
	if db == nil || strings.TrimSpace(orderID) == "" || strings.TrimSpace(mayarTxID) == "" {
		return nil, ErrBillingOrderNotFound
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	res, err := db.Exec(`
		UPDATE billing_transactions
		SET mayar_transaction_id = ?,
		    status = CASE WHEN status = 'creating' THEN 'pending' ELSE status END,
		    updated_at = ?
		WHERE id = ? AND status IN ('creating', 'pending', 'failed')
		  AND (mayar_transaction_id = '' OR mayar_transaction_id = ?)`,
		mayarTxID, nowUnix, orderID, mayarTxID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrBillingOrderNotFound
	}
	return BillingTransactionByID(db, orderID)
}

// ExpireAbandonedPendingOrders menandai order pending melewati batas waktu (dengan
// grace konfirmasi untuk QRIS Mandiri) serta order awaiting_verification yang tidak
// ditinjau lebih dari 72 jam agar reservasi kode unik tidak tertahan selamanya.
func ExpireAbandonedPendingOrders(db *sql.DB, nowUnix, nowMs int64) (int64, error) {
	if db == nil {
		return 0, errors.New("store: ExpireAbandonedPendingOrders: db nil")
	}
	res1, err := db.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'invoice melewati batas waktu', updated_at = ?
		WHERE status = 'pending'
		  AND invoice_expires_at > 0
		  AND (
		    (provider = 'qris_manual' AND invoice_expires_at + ? <= ?)
		    OR (provider = 'mayar' AND (
		      (invoice_expires_at <= ? AND last_polled_at * 1000 >= invoice_expires_at)
		      OR (invoice_expires_at + 900000 <= ?)
		    ))
		  )`,
		nowUnix, QRISConfirmGraceMs, nowMs, nowMs, nowMs,
	)
	if err != nil {
		return 0, err
	}
	n1, _ := res1.RowsAffected()

	awaitCutoff := nowUnix - QRISAwaitingTimeoutSeconds
	res2, err := db.Exec(`
		UPDATE billing_transactions
		SET status = 'expired', last_error = 'batas waktu verifikasi admin (72 jam) terlewati', updated_at = ?
		WHERE provider = 'qris_manual'
		  AND status = 'awaiting_verification'
		  AND updated_at <= ?`,
		nowUnix, awaitCutoff,
	)
	if err != nil {
		return n1, err
	}
	n2, _ := res2.RowsAffected()
	return n1 + n2, nil
}

// ListPendingBillingTransactions mengembalikan transaksi pending Mayar yang belum expired untuk reconciler.
func ListPendingBillingTransactions(db *sql.DB, nowMs int64, limit int) ([]*BillingTransaction, error) {
	if limit <= 0 || limit > 100 {
		limit = 4
	}
	rows, err := db.Query(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE provider = 'mayar'
		  AND status = 'pending'
		  AND mayar_transaction_id != ''
		  AND (invoice_expires_at = 0 OR invoice_expires_at + 900000 > ?)
		ORDER BY last_polled_at ASC, created_at ASC
		LIMIT ?`, nowMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BillingTransaction
	for rows.Next() {
		tx, err := scanBillingTx(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tx)
	}
	return out, rows.Err()
}

// SubscriptionByUser mengembalikan baris langganan milik user bila ada.
func SubscriptionByUser(db *sql.DB, userID int64) (*Subscription, error) {
	var sub Subscription
	err := db.QueryRow(`
		SELECT user_id, tier_slug, status, billing_period,
		       current_period_start, current_period_end, grace_until,
		       last_transaction_id, updated_at
		FROM subscriptions WHERE user_id = ?`, userID).Scan(
		&sub.UserID, &sub.TierSlug, &sub.Status, &sub.BillingPeriod,
		&sub.CurrentPeriodStart, &sub.CurrentPeriodEnd, &sub.GraceUntil,
		&sub.LastTransactionID, &sub.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

// RecordWebhookAudit mencatat webhook yang belum terverifikasi atau hanya untuk audit
// serta memangkas baris audit_only lama agar ukuran tabel tetap terbatas.
func RecordWebhookAudit(db *sql.DB, eventType, sanitizedPayload string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO webhook_deliveries (
			transaction_id, event_type, verified, status, attempt_count,
			last_error, locked_until, sanitized_payload, created_at, updated_at, completed_at
		) VALUES (NULL, ?, 0, ?, 1, '', 0, ?, ?, ?, 0)`,
		truncateStr(eventType, 120),
		WebhookStatusAuditOnly,
		truncateStr(sanitizedPayload, 4096),
		nowUnix,
		nowUnix,
	)
	if err != nil {
		return err
	}
	_, _ = db.Exec(`
		DELETE FROM webhook_deliveries
		WHERE status = ?
		  AND id NOT IN (
		    SELECT id FROM webhook_deliveries
		    WHERE status = ?
		    ORDER BY id DESC
		    LIMIT ?
		  )`, WebhookStatusAuditOnly, WebhookStatusAuditOnly, MaxAuditOnlyWebhooks)
	return nil
}

// ClaimWebhookDelivery melakukan klaim atomik untuk satu transaction_id dengan lease.
// Mengembalikan ErrWebhookAlreadyDone bila sudah completed, atau ErrWebhookLeaseActive
// bila worker lain masih memegang lease aktif.
func ClaimWebhookDelivery(db *sql.DB, txID, eventType, sanitizedPayload string, nowUnix, leaseSeconds int64) error {
	if txID == "" {
		return errors.New("store: ClaimWebhookDelivery: txID kosong")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if leaseSeconds <= 0 {
		leaseSeconds = 60
	}
	lockedUntil := nowUnix + leaseSeconds

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		status      string
		curLock     int64
		hasExisting bool
	)
	err = tx.QueryRow(`SELECT status, locked_until FROM webhook_deliveries WHERE transaction_id = ?`, txID).
		Scan(&status, &curLock)
	if err == nil {
		hasExisting = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if hasExisting {
		if status == WebhookStatusCompleted {
			return ErrWebhookAlreadyDone
		}
		if status == WebhookStatusProcessing && curLock > nowUnix {
			return ErrWebhookLeaseActive
		}
		_, err = tx.Exec(`
			UPDATE webhook_deliveries
			SET status = ?,
			    verified = 1,
			    event_type = CASE WHEN ? != '' THEN ? ELSE event_type END,
			    sanitized_payload = CASE WHEN ? != '' THEN ? ELSE sanitized_payload END,
			    attempt_count = attempt_count + 1,
			    locked_until = ?,
			    updated_at = ?
			WHERE transaction_id = ?`,
			WebhookStatusProcessing,
			truncateStr(eventType, 120), truncateStr(eventType, 120),
			truncateStr(sanitizedPayload, 4096), truncateStr(sanitizedPayload, 4096),
			lockedUntil, nowUnix, txID,
		)
	} else {
		_, err = tx.Exec(`
			INSERT INTO webhook_deliveries (
				transaction_id, event_type, verified, status, attempt_count,
				last_error, locked_until, sanitized_payload, created_at, updated_at, completed_at
			) VALUES (?, ?, 1, ?, 1, '', ?, ?, ?, ?, 0)`,
			txID, truncateStr(eventType, 120), WebhookStatusProcessing,
			lockedUntil, truncateStr(sanitizedPayload, 4096), nowUnix, nowUnix,
		)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// CompleteWebhookDelivery menandai delivery berhasil diproses.
func CompleteWebhookDelivery(db *sql.DB, txID string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	_, err := db.Exec(`
		UPDATE webhook_deliveries
		SET status = ?, last_error = '', locked_until = 0, updated_at = ?, completed_at = ?
		WHERE transaction_id = ?`,
		WebhookStatusCompleted, nowUnix, nowUnix, txID,
	)
	return err
}

// FailWebhookDelivery menandai delivery gagal agar percobaan berikutnya bisa mengulang.
func FailWebhookDelivery(db *sql.DB, txID, errMsg string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	_, err := db.Exec(`
		UPDATE webhook_deliveries
		SET status = ?, last_error = ?, locked_until = 0, updated_at = ?
		WHERE transaction_id = ?`,
		WebhookStatusFailed, truncateStr(errMsg, 500), nowUnix, txID,
	)
	return err
}

// ListWebhookDeliveries mengembalikan catatan webhook terbaru untuk admin.
func ListWebhookDeliveries(db *sql.DB, limit int) ([]WebhookDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.Query(`
		SELECT id, COALESCE(transaction_id, ''), event_type, verified, status,
		       attempt_count, last_error, locked_until, sanitized_payload,
		       created_at, updated_at, completed_at
		FROM webhook_deliveries
		ORDER BY created_at DESC, id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebhookDelivery
	for rows.Next() {
		var w WebhookDelivery
		var ver int
		if err := rows.Scan(
			&w.ID, &w.TransactionID, &w.EventType, &ver, &w.Status,
			&w.AttemptCount, &w.LastError, &w.LockedUntil, &w.SanitizedPayload,
			&w.CreatedAt, &w.UpdatedAt, &w.CompletedAt,
		); err != nil {
			return nil, err
		}
		w.Verified = ver != 0
		out = append(out, w)
	}
	return out, rows.Err()
}

// ApplyBillingFulfillment mengeksekusi fulfillment secara atomik & idempoten
// setelah status transaksi Mayar sudah terverifikasi "paid" dari GET /transactions/{id}.
func ApplyBillingFulfillment(db *sql.DB, mayarTxID string, verifiedAmount int64, nowUnix int64) (*BillingTransaction, error) {
	return applyBillingFulfillmentBy(db, `mayar_transaction_id = ?`, mayarTxID, verifiedAmount, nil, false, nowUnix, nowUnix*1000)
}

// ApplyBillingFulfillmentByOrderID mengeksekusi fulfillment manual (owner-only) untuk
// order QRIS Mandiri secara atomik & idempoten. Order pending yang sudah melewati
// invoice_expires_at atau berstatus expired hanya boleh disetujui bila allowExpired=true.
func ApplyBillingFulfillmentByOrderID(db *sql.DB, orderID string, verifiedAmount int64, reviewerID int64, allowExpired bool, nowUnix, nowMs int64) (*BillingTransaction, error) {
	return applyBillingFulfillmentBy(db, `id = ? AND provider = 'qris_manual'`, orderID, verifiedAmount, &reviewerID, allowExpired, nowUnix, nowMs)
}

func applyBillingFulfillmentBy(db *sql.DB, whereSQL, arg string, verifiedAmount int64, reviewerID *int64, allowExpired bool, nowUnix, nowMs int64) (*BillingTransaction, error) {
	if db == nil {
		return nil, errors.New("store: ApplyBillingFulfillment: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if nowMs <= 0 {
		nowMs = nowUnix * 1000
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	order, err := scanBillingTx(tx.QueryRow(`
		SELECT `+billingTxColumns+`
		FROM billing_transactions
		WHERE `+whereSQL, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBillingOrderNotFound
	}
	if err != nil {
		return nil, err
	}

	if order.AmountIDR != verifiedAmount {
		return nil, fmt.Errorf("store: nominal transaksi tidak cocok (order=%d provider=%d)", order.AmountIDR, verifiedAmount)
	}

	// Idempoten: jika sudah paid, langsung kembalikan tanpa memperpanjang dua kali.
	if order.Status == BillingStatusPaid {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return order, nil
	}
	if reviewerID != nil {
		switch order.Status {
		case BillingStatusAwaitingVerification:
			// Selalu dapat ditinjau owner meskipun timer sudah lewat.
		case BillingStatusPending:
			if !allowExpired && order.InvoiceExpiresAt > 0 && order.InvoiceExpiresAt <= nowMs {
				return nil, ErrOrderExpired
			}
		case BillingStatusExpired, BillingStatusCancelled:
			if !allowExpired {
				return nil, ErrOrderExpired
			}
		default:
			return nil, fmt.Errorf("store: status order tidak dapat disetujui (%s)", order.Status)
		}
	}

	var periodStart, periodEnd int64
	var syncedKeys int64

	if order.Kind == BillingKindSubscription {
		var (
			vaultGB, vaultUnl, byoEnabled          int
			dailyTracks, tracksUnl, dailyMB, mbUnl int
			slots, slotsUnl, keyUnl                int
			roleStr, curTier, curTierSource        string
		)
		if err := tx.QueryRow(`SELECT role, tier, tier_source FROM users WHERE id = ?`, order.UserID).Scan(&roleStr, &curTier, &curTierSource); err != nil {
			return nil, fmt.Errorf("store: baca user fulfillment #%d: %w", order.UserID, err)
		}
		var defaultSlug string
		if derr := tx.QueryRow(`SELECT slug FROM tiers WHERE is_default = 1 ORDER BY sort_order ASC, slug ASC LIMIT 1`).Scan(&defaultSlug); derr != nil {
			defaultSlug = string(TierFree)
		}
		if err := tx.QueryRow(`
			SELECT vault_quota_gb, vault_unlimited, byo_enabled,
			       daily_tracks, daily_tracks_unlimited,
			       daily_mb, daily_mb_unlimited,
			       slots, slots_unlimited, key_unlimited
			FROM tiers WHERE slug = ?`, order.TierSlug).Scan(
			&vaultGB, &vaultUnl, &byoEnabled,
			&dailyTracks, &tracksUnl, &dailyMB, &mbUnl,
			&slots, &slotsUnl, &keyUnl,
		); err != nil {
			return nil, fmt.Errorf("store: baca tier fulfillment %q: %w", order.TierSlug, err)
		}

		// Perpanjangan sebelum habis menambahkan dari current_period_end HANYA untuk tier yang sama.
		// Ganti tier memulai periode baru dari nowUnix agar tidak ada hari gratis di tier lebih mahal
		// maupun kehilangan sisa hari saat downgrade.
		var curEnd int64
		var curStatus, curSubSlug string
		subErr := tx.QueryRow(`
			SELECT tier_slug, status, current_period_end FROM subscriptions WHERE user_id = ?`, order.UserID).
			Scan(&curSubSlug, &curStatus, &curEnd)
		startBase := nowUnix
		if subErr == nil &&
			NormalizeTierSlug(curSubSlug) == NormalizeTierSlug(order.TierSlug) &&
			(curStatus == SubStatusActive || curStatus == SubStatusGrace) &&
			curEnd > nowUnix {
			startBase = curEnd
		} else if subErr != nil && !errors.Is(subErr, sql.ErrNoRows) {
			return nil, subErr
		}

		dur := MonthlyPeriodSeconds
		if order.BillingPeriod == BillingPeriodYearly {
			dur = YearlyPeriodSeconds
		}
		periodStart = startBase
		periodEnd = startBase + dur
		graceUntil := periodEnd + GracePeriodSeconds

		if _, err := tx.Exec(`
			INSERT INTO subscriptions (
				user_id, tier_slug, status, billing_period,
				current_period_start, current_period_end, grace_until,
				last_transaction_id, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET
				tier_slug = excluded.tier_slug,
				status = excluded.status,
				billing_period = excluded.billing_period,
				current_period_start = excluded.current_period_start,
				current_period_end = excluded.current_period_end,
				grace_until = excluded.grace_until,
				last_transaction_id = excluded.last_transaction_id,
				updated_at = excluded.updated_at`,
			order.UserID, order.TierSlug, SubStatusActive, order.BillingPeriod,
			periodStart, periodEnd, graceUntil,
			order.ID, nowUnix,
		); err != nil {
			return nil, fmt.Errorf("store: upsert subscription user #%d: %w", order.UserID, err)
		}

		// Jangan timpa tier manual non-default yang diberikan admin agar tidak terhapus saat expiry.
		hasManualNonDefault := curTierSource == "manual" && NormalizeTierSlug(curTier) != NormalizeTierSlug(defaultSlug)
		if Role(roleStr) != RoleOwner && !hasManualNonDefault {
			tierDef := TierDef{
				VaultQuotaGB:         vaultGB,
				VaultUnlimited:       vaultUnl != 0,
				BYOEnabled:           byoEnabled != 0,
				DailyTracks:          dailyTracks,
				DailyTracksUnlimited: tracksUnl != 0,
				DailyMB:              dailyMB,
				DailyMBUnlimited:     mbUnl != 0,
				Slots:                slots,
				SlotsUnlimited:       slotsUnl != 0,
				KeyUnlimited:         keyUnl != 0,
			}
			syncedKeys, err = applyUserTierTemplateTx(tx, order.UserID, order.TierSlug, "subscription", tierDef, nowUnix)
			if err != nil {
				return nil, err
			}
		}
	} else if order.Kind == BillingKindBYOUnlock {
		if _, err := tx.Exec(`
			UPDATE users
			SET byo_storage_enabled = 1,
			    byo_expires_at = NULL,
			    byo_purchased_at = CASE WHEN byo_purchased_at > 0 THEN byo_purchased_at ELSE ? END
			WHERE id = ?`,
			nowUnix, order.UserID,
		); err != nil {
			return nil, fmt.Errorf("store: aktivasi BYO R2 user #%d: %w", order.UserID, err)
		}
	}

	var reviewedAt int64
	if reviewerID != nil {
		reviewedAt = nowUnix
	}
	if _, err := tx.Exec(`
		UPDATE billing_transactions
		SET status = 'paid',
		    period_start = ?,
		    period_end = ?,
		    reviewed_by = COALESCE(?, reviewed_by),
		    reviewed_at = CASE WHEN ? > 0 THEN ? ELSE reviewed_at END,
		    last_error = '',
		    updated_at = ?
		WHERE id = ?`,
		periodStart, periodEnd, nullableInt64Ptr(reviewerID), reviewedAt, reviewedAt, nowUnix, order.ID,
	); err != nil {
		return nil, err
	}

	kind := "billing_paid"
	detail := fmt.Sprintf("%s %s Rp%d", order.Kind, order.TierSlug, order.AmountIDR)
	switch order.Kind {
	case BillingKindDonation:
		kind = "donation_paid"
		detail = fmt.Sprintf("donation Rp%d", order.AmountIDR)
	case BillingKindBYOUnlock:
		kind = "byo_unlock_paid"
		detail = fmt.Sprintf("byo_unlock Rp%d", order.AmountIDR)
	}
	if _, err := tx.Exec(
		`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, ?, NULL, ?, NULL, ?)`,
		nowUnix, kind, order.UserID, strings.TrimSpace(detail),
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if syncedKeys > 0 {
		bumpKeysVersion()
	}
	order.Status = BillingStatusPaid
	order.PeriodStart = periodStart
	order.PeriodEnd = periodEnd
	order.UpdatedAt = nowUnix
	return order, nil
}

func applyUserTierTemplateTx(tx *sql.Tx, userID int64, tierSlug, tierSource string, tierDef TierDef, nowUnix int64) (int64, error) {
	quotaBytes := int64(tierDef.VaultQuotaGB) * (1 << 30)
	if _, err := tx.Exec(`
		UPDATE users
		SET tier = ?,
		    tier_source = ?,
		    storage_quota_bytes = ?,
		    byo_storage_enabled = CASE WHEN byo_purchased_at > 0 THEN 1 ELSE ? END,
		    byo_expires_at = NULL
		WHERE id = ? AND role != 'owner'`,
		tierSlug, tierSource, quotaBytes, boolInt(tierDef.BYOEnabled), userID,
	); err != nil {
		return 0, fmt.Errorf("store: update user tier fulfillment #%d: %w", userID, err)
	}

	st := DefaultSettings
	srows, serr := tx.Query(`SELECT k, v FROM settings WHERE k IN (?, ?)`, SettingKuotaMaksPerKey, SettingBudgetHarian)
	if serr == nil {
		for srows.Next() {
			var k, v string
			if scErr := srows.Scan(&k, &v); scErr == nil {
				if n, aerr := strconv.Atoi(strings.TrimSpace(v)); aerr == nil {
					switch k {
					case SettingKuotaMaksPerKey:
						st.KuotaMaksPerKey = clampSetting(k, n)
					case SettingBudgetHarian:
						st.BudgetHarian = clampSetting(k, n)
					}
				}
			}
		}
		srows.Close()
	}
	sync := tierDef.TierKeySync(st, nowUnix)
	var tracks, mb, slots any
	if sync.DailyTracks != nil && (*sync.DailyTracks == KeyLimitUnlimited || *sync.DailyTracks > 0) {
		tracks = *sync.DailyTracks
	}
	if sync.DailyMB != nil && (*sync.DailyMB == KeyLimitUnlimited || *sync.DailyMB > 0) {
		mb = *sync.DailyMB
	}
	if sync.Slots != nil && (*sync.Slots == KeyLimitUnlimited || *sync.Slots > 0) {
		slots = *sync.Slots
	}
	res, err := tx.Exec(`
		UPDATE keys
		SET unlimited = 0,
		    daily_tracks = ?,
		    daily_mb = ?,
		    slots = ?
		WHERE user_id = ?
		  AND revoked_at IS NULL
		  AND (expires_at = 0 OR expires_at > ?)`,
		tracks, mb, slots, userID, nowUnix,
	)
	if err != nil {
		return 0, fmt.Errorf("store: sinkron key fulfillment #%d: %w", userID, err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// RunBillingExpirySweep mentransisikan subscription active -> grace -> expired.
// Hanya akun non-owner dengan tier_source = 'subscription' yang diturunkan ke
// tier is_default; data Vault pribadi tidak pernah dihapus.
func RunBillingExpirySweep(db *sql.DB, nowUnix int64) (graced int, downgraded int, err error) {
	if db == nil {
		return 0, 0, errors.New("store: RunBillingExpirySweep: db nil")
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`
		UPDATE subscriptions
		SET status = ?, updated_at = ?
		WHERE status = ? AND current_period_end <= ? AND grace_until > ?`,
		SubStatusGrace, nowUnix, SubStatusActive, nowUnix, nowUnix,
	)
	if err != nil {
		return 0, 0, err
	}
	g, _ := res.RowsAffected()
	graced = int(g)

	rows, err := tx.Query(`
		SELECT s.user_id, u.role, u.tier_source
		FROM subscriptions s
		JOIN users u ON u.id = s.user_id
		WHERE s.status IN ('active', 'grace') AND s.grace_until <= ?`, nowUnix)
	if err != nil {
		return 0, 0, err
	}
	type expireCandidate struct {
		userID     int64
		role       string
		tierSource string
	}
	var cands []expireCandidate
	for rows.Next() {
		var c expireCandidate
		if serr := rows.Scan(&c.userID, &c.role, &c.tierSource); serr != nil {
			rows.Close()
			return 0, 0, serr
		}
		cands = append(cands, c)
	}
	if rerr := rows.Err(); rerr != nil {
		rows.Close()
		return 0, 0, rerr
	}
	rows.Close()

	if len(cands) > 0 {
		var (
			defSlug                                string
			vaultGB, vaultUnl, byoEnabled          int
			dailyTracks, tracksUnl, dailyMB, mbUnl int
			slots, slotsUnl, keyUnl                int
		)
		if err := tx.QueryRow(`
			SELECT slug, vault_quota_gb, vault_unlimited, byo_enabled,
			       daily_tracks, daily_tracks_unlimited,
			       daily_mb, daily_mb_unlimited,
			       slots, slots_unlimited, key_unlimited
			FROM tiers
			WHERE is_default = 1
			ORDER BY sort_order ASC, slug ASC
			LIMIT 1`).Scan(
			&defSlug, &vaultGB, &vaultUnl, &byoEnabled,
			&dailyTracks, &tracksUnl, &dailyMB, &mbUnl,
			&slots, &slotsUnl, &keyUnl,
		); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				defSlug = string(TierFree)
				vaultGB = 1
			} else {
				return 0, 0, err
			}
		}
		defTier := TierDef{
			Slug:                 defSlug,
			VaultQuotaGB:         vaultGB,
			VaultUnlimited:       vaultUnl != 0,
			BYOEnabled:           byoEnabled != 0,
			DailyTracks:          dailyTracks,
			DailyTracksUnlimited: tracksUnl != 0,
			DailyMB:              dailyMB,
			DailyMBUnlimited:     mbUnl != 0,
			Slots:                slots,
			SlotsUnlimited:       slotsUnl != 0,
			KeyUnlimited:         keyUnl != 0,
		}
		var totalSyncedKeys int64
		for _, c := range cands {
			if _, err := tx.Exec(`UPDATE subscriptions SET status = ?, updated_at = ? WHERE user_id = ?`,
				SubStatusExpired, nowUnix, c.userID); err != nil {
				return 0, 0, err
			}
			if Role(c.role) != RoleOwner && c.tierSource == "subscription" {
				sk, err := applyUserTierTemplateTx(tx, c.userID, defSlug, "subscription", defTier, nowUnix)
				if err != nil {
					return 0, 0, err
				}
				totalSyncedKeys += sk
				_, _ = tx.Exec(
					`INSERT INTO events (at, kind, key_id, user_id, ip_hash, detail) VALUES (?, 'billing_expired', NULL, ?, NULL, ?)`,
					nowUnix, c.userID, "turun ke tier "+defSlug,
				)
				downgraded++
			}
		}
		if err := tx.Commit(); err != nil {
			return 0, 0, err
		}
		if totalSyncedKeys > 0 {
			bumpKeysVersion()
		}
		return graced, downgraded, nil
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return graced, downgraded, nil
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func nullableInt64Ptr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
