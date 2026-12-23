// Package mailer mengirim email transaksional (verifikasi email & reset kata
// sandi) melalui SMTP relay standar seperti Brevo (smtp-relay.brevo.com:587
// dengan STARTTLS maupun port 465 implicit TLS) memakai stdlib Go tanpa SDK luar.
package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Message adalah satu email siap kirim (teks polos + HTML multipart/alternative).
type Message struct {
	To       string
	Subject  string
	TextBody string
	HTMLBody string
}

// Sender adalah antarmuka pengiriman email agar mudah di-mock saat pengujian.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// Config memegang parameter koneksi SMTP relay (contoh Brevo).
type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	FromName string
	Timeout  time.Duration
}

// SMTPSender mengirim email via SMTP relay dengan TLS minimal v1.2.
type SMTPSender struct {
	cfg Config
}

// NewSMTP memvalidasi parameter SMTP dan mengembalikan SMTPSender siap pakai.
func NewSMTP(cfg Config) (*SMTPSender, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.From = strings.TrimSpace(cfg.From)
	cfg.FromName = strings.TrimSpace(cfg.FromName)
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	if cfg.FromName == "" {
		cfg.FromName = "BANKSAL"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 12 * time.Second
	}
	if cfg.Host == "" || cfg.From == "" {
		return nil, errors.New("mailer: host dan from wajib diisi")
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return nil, errors.New("mailer: username dan password SMTP harus sama-sama diisi atau sama-sama kosong")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("mailer: port %d tidak valid", cfg.Port)
	}
	if hasHeaderCRLF(cfg.Host) || hasHeaderCRLF(cfg.From) || hasHeaderCRLF(cfg.FromName) {
		return nil, errors.New("mailer: karakter baris baru dilarang di konfigurasi SMTP")
	}
	addr, err := mail.ParseAddress(cfg.From)
	if err != nil || addr.Address != cfg.From {
		return nil, errors.New("mailer: alamat pengirim SMTP tidak valid")
	}
	return &SMTPSender{cfg: cfg}, nil
}

// Send mengirim satu email lewat STARTTLS (port 587/dll.) atau implicit TLS (port 465).
// Autentikasi tanpa enkripsi TLS selalu ditolak.
func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	to := strings.TrimSpace(msg.To)
	subject := strings.TrimSpace(msg.Subject)
	if to == "" || subject == "" {
		return errors.New("mailer: tujuan dan subjek wajib diisi")
	}
	if hasHeaderCRLF(to) || hasHeaderCRLF(subject) {
		return errors.New("mailer: karakter baris baru dilarang di header email")
	}
	toAddr, err := mail.ParseAddress(to)
	if err != nil || toAddr.Address != to {
		return errors.New("mailer: alamat tujuan tidak valid")
	}

	raw, err := BuildMIME(s.cfg.From, s.cfg.FromName, to, subject, msg.TextBody, msg.HTMLBody)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(s.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	dialer := &net.Dialer{Timeout: s.cfg.Timeout}
	tlsCfg := &tls.Config{
		ServerName: s.cfg.Host,
		MinVersion: tls.VersionTLS12,
	}

	var conn net.Conn
	if s.cfg.Port == 465 {
		tDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("mailer: koneksi SMTP gagal: %w", err)
	}
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mailer: inisialisasi klien SMTP gagal: %w", err)
	}
	defer func() {
		_ = client.Quit()
		_ = conn.Close()
	}()

	if s.cfg.Port != 465 {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return errors.New("mailer: server SMTP tidak mendukung STARTTLS (ditolak demi keamanan)")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("mailer: negosiasi STARTTLS gagal: %w", err)
		}
	}

	if s.cfg.Username != "" && s.cfg.Password != "" {
		auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("mailer: autentikasi SMTP gagal: %w", err)
		}
	}

	if err := client.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("mailer: MAIL FROM gagal: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("mailer: RCPT TO gagal: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("mailer: DATA gagal: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		_ = w.Close()
		return fmt.Errorf("mailer: tulis payload gagal: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mailer: finalisasi payload gagal: %w", err)
	}
	return nil
}

// BuildMIME merakit email multipart/alternative yang aman dari header injection.
func BuildMIME(from, fromName, to, subject, textBody, htmlBody string) ([]byte, error) {
	if hasHeaderCRLF(from) || hasHeaderCRLF(fromName) || hasHeaderCRLF(to) || hasHeaderCRLF(subject) {
		return nil, errors.New("mailer: karakter baris baru dilarang di header")
	}
	var bRand [12]byte
	if _, err := rand.Read(bRand[:]); err != nil {
		return nil, err
	}
	boundary := "banksal-" + hex.EncodeToString(bRand[:])
	encodedFromName := mime.QEncoding.Encode("UTF-8", fromName)
	encodedSubject := mime.QEncoding.Encode("UTF-8", subject)
	fromDomain := "banksal.local"
	if _, dom, ok := strings.Cut(from, "@"); ok && dom != "" {
		fromDomain = dom
	}
	msgID := fmt.Sprintf("<%s.%d@%s>", hex.EncodeToString(bRand[:8]), time.Now().UnixNano(), fromDomain)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s <%s>\r\n", encodedFromName, from)
	fmt.Fprintf(&buf, "To: <%s>\r\n", to)
	fmt.Fprintf(&buf, "Subject: %s\r\n", encodedSubject)
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: %s\r\n", msgID)
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=\"%s\"\r\n", boundary)
	fmt.Fprintf(&buf, "\r\n")

	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	fmt.Fprintf(&buf, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&buf, "Content-Transfer-Encoding: 8bit\r\n\r\n")
	buf.WriteString(strings.ReplaceAll(strings.ReplaceAll(textBody, "\r\n", "\n"), "\n", "\r\n"))
	fmt.Fprintf(&buf, "\r\n\r\n")

	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	fmt.Fprintf(&buf, "Content-Type: text/html; charset=UTF-8\r\n")
	fmt.Fprintf(&buf, "Content-Transfer-Encoding: 8bit\r\n\r\n")
	buf.WriteString(htmlBody)
	fmt.Fprintf(&buf, "\r\n\r\n--%s--\r\n", boundary)

	return buf.Bytes(), nil
}

// BuildOTPEmail menghasilkan subjek, isi teks polos, dan HTML bertema BANKSAL untuk kode OTP 6 digit.
// Format disusun agar mudah dipindai parser OTP otomatis (seperti kartu "Copy code" di Gmail):
// subjek langsung diawali kode tanpa tanda kurung, satu node teks kode utuh tanpa spasi,
// dan kalimat standar verifikasi yang jelas.
func BuildOTPEmail(purpose, recipientName, code string, ttlMinutes int) (subject, textBody, htmlBody string) {
	if ttlMinutes <= 0 {
		ttlMinutes = 10
	}
	name := strings.TrimSpace(recipientName)
	if name == "" {
		name = "there"
	}

	var heading, intro, warning, preheader string
	switch purpose {
	case "verify_email":
		subject = fmt.Sprintf("%s is your BANKSAL verification code", code)
		heading = "Verify your email address"
		intro = "Enter the verification code below to link and verify this email address on your BANKSAL account:"
		warning = "If you didn't request this email, you can safely ignore it."
		preheader = fmt.Sprintf("Your BANKSAL verification code is %s. Expires in %d minutes.", code, ttlMinutes)
	case "reset_password":
		subject = fmt.Sprintf("%s is your BANKSAL password reset code", code)
		heading = "Reset your password"
		intro = "We received a request to reset the password for your BANKSAL account. Use the verification code below:"
		warning = "If you didn't request a password reset, you can safely ignore this email. Your password will remain unchanged."
		preheader = fmt.Sprintf("Your BANKSAL password reset code is %s. Expires in %d minutes.", code, ttlMinutes)
	case "change_password":
		subject = fmt.Sprintf("%s is your BANKSAL confirmation code", code)
		heading = "Confirm your password change"
		intro = "Use the verification code below to confirm the password change on your BANKSAL account:"
		warning = "If you didn't try to change your password, please update it right away and contact your administrator."
		preheader = fmt.Sprintf("Your BANKSAL confirmation code is %s. Expires in %d minutes.", code, ttlMinutes)
	default:
		subject = fmt.Sprintf("%s is your BANKSAL verification code", code)
		heading = "Your BANKSAL verification code"
		intro = "Use the verification code below to continue:"
		warning = "If you didn't request this code, you can safely ignore this email."
		preheader = fmt.Sprintf("Your BANKSAL verification code is %s. Expires in %d minutes.", code, ttlMinutes)
	}

	textBody = fmt.Sprintf(
		"Hi %s,\n\n%s\n\nYour verification code is: %s\n\nThis one-time code expires in %d minutes. Do not share it with anyone.\n\n%s\n\n— BANKSAL",
		name, intro, code, ttlMinutes, warning,
	)

	safeName := html.EscapeString(name)
	safeHeading := html.EscapeString(heading)
	safeIntro := html.EscapeString(intro)
	safeCode := html.EscapeString(code)
	safeWarn := html.EscapeString(warning)
	safePreheader := html.EscapeString(preheader)

	htmlBody = fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:24px;background:#0e0e11;color:#f3efe9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;">
  <div style="display:none;max-height:0;overflow:hidden;opacity:0;mso-hide:all;">%s</div>
  <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="max-width:480px;margin:0 auto;background:#16161b;border:1px solid #2b2926;border-radius:18px;overflow:hidden;">
    <tr>
      <td style="padding:28px 28px 16px;">
        <div style="font-size:12px;font-weight:700;letter-spacing:0.14em;color:#e0ad63;text-transform:uppercase;">BANKSAL</div>
        <h1 style="margin:10px 0 8px;font-size:21px;font-weight:600;color:#f7f3ee;">%s</h1>
        <p style="margin:0;font-size:14px;line-height:1.6;color:#b8b2a8;">Hi %s, %s</p>
      </td>
    </tr>
    <tr>
      <td style="padding:8px 28px 20px;">
        <div style="background:#0c0c0f;border:1px solid #443723;border-radius:14px;padding:18px;text-align:center;">
          <div style="font-size:11px;font-weight:600;letter-spacing:0.12em;text-transform:uppercase;color:#999288;margin-bottom:8px;">Verification code</div>
          <code style="display:inline-block;font-family:'SFMono-Regular',Consolas,'Liberation Mono',monospace;font-size:32px;font-weight:700;letter-spacing:0.26em;color:#f2be72;user-select:all;-webkit-user-select:all;">%s</code>
        </div>
        <p style="margin:14px 0 0;font-size:12.5px;line-height:1.5;color:#999288;">This one-time verification code expires in <strong>%d minutes</strong>. Do not share this code with anyone.</p>
      </td>
    </tr>
    <tr>
      <td style="padding:14px 28px 24px;border-top:1px solid #242327;font-size:12px;line-height:1.5;color:#7e7870;">%s</td>
    </tr>
  </table>
</body>
</html>`, safePreheader, safeHeading, safeName, safeIntro, safeCode, ttlMinutes, safeWarn)

	return subject, textBody, htmlBody
}

func hasHeaderCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}
