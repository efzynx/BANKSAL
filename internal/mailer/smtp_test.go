package mailer

import (
	"strings"
	"testing"
)

func TestNewSMTPValidationAndHeaderInjection(t *testing.T) {
	dummyHost := "mail.example.test"
	makeCfg := func(user, pass string) Config {
		return Config{
			Host:     dummyHost,
			Port:     587,
			Username: user,
			Password: pass,
			From:     "noreply@banksal.test",
		}
	}
	if _, err := NewSMTP(makeCfg("", "")); err != nil {
		t.Fatalf("NewSMTP valid: %v", err)
	}
	if _, err := NewSMTP(makeCfg("u", "")); err == nil {
		t.Fatal("mau error untuk username SMTP tanpa password")
	}
	if _, err := NewSMTP(makeCfg("", "p")); err == nil {
		t.Fatal("mau error untuk password SMTP tanpa username")
	}
	if _, err := NewSMTP(Config{Host: "smtp-relay.brevo.com", Port: 587, From: "invalid"}); err == nil {
		t.Fatal("mau error untuk alamat from invalid")
	}
	if _, err := NewSMTP(Config{Host: "smtp-relay.brevo.com\r\nX-Injected: 1", Port: 587, From: "noreply@banksal.test"}); err == nil {
		t.Fatal("mau error untuk CRLF pada host")
	}
	if _, err := BuildMIME("a@b.com", "BANKSAL", "c@d.com\r\nBcc: evil@x.com", "Hi", "t", "<p>h</p>"); err == nil {
		t.Fatal("mau error untuk CRLF pada tujuan")
	}
	if _, err := BuildMIME("a@b.com", "BANKSAL", "c@d.com", "Hi\nX: y", "t", "<p>h</p>"); err == nil {
		t.Fatal("mau error untuk CRLF pada subjek")
	}
}

func TestBuildOTPEmailEscapesHTML(t *testing.T) {
	subj, txt, html := BuildOTPEmail("verify_email", `<script>alert("x")</script>`, "123456", 10)
	if !strings.Contains(subj, "123456") || !strings.Contains(txt, "123456") {
		t.Fatalf("kode tidak ada di subjek/teks: subj=%q", subj)
	}
	if strings.Contains(html, "<script>") || !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("HTML tidak di-escape dengan aman: %s", html)
	}
	raw, err := BuildMIME("noreply@banksal.test", "BANKSAL", "user@banksal.test", subj, txt, html)
	if err != nil {
		t.Fatalf("BuildMIME: %v", err)
	}
	if !strings.Contains(string(raw), "multipart/alternative") {
		t.Fatalf("MIME harus multipart/alternative")
	}
}
