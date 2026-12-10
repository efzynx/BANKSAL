package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestNewServerTimeouts mengunci konfigurasi timeout yang disepakati audit §4.8:
// ReadTimeout membatasi header+body, MaxHeaderBytes membatasi header raksasa,
// dan WriteTimeout tetap 0 supaya /media bisa streaming panjang.
func TestNewServerTimeouts(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.NotFoundHandler(), context.Background())

	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, mau 10s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 15*time.Second {
		t.Errorf("ReadTimeout = %v, mau 15s", srv.ReadTimeout)
	}
	if srv.MaxHeaderBytes != 1<<20 {
		t.Errorf("MaxHeaderBytes = %d, mau %d", srv.MaxHeaderBytes, 1<<20)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, mau 0 (streaming /media)", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %v, mau 120s", srv.IdleTimeout)
	}
	if srv.Handler == nil {
		t.Error("Handler nil")
	}
	if srv.BaseContext == nil {
		t.Error("BaseContext nil")
	}
}

// TestEventRetention memastikan retensi audit 90 hari.
func TestEventRetention(t *testing.T) {
	if want := 90 * 24 * time.Hour; eventRetention != want {
		t.Fatalf("eventRetention = %v, mau %v", eventRetention, want)
	}
}
