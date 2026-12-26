package console

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/store"
)

type failingChunkReader struct{ err error }

func (r failingChunkReader) Read([]byte) (int, error) { return 0, r.err }

func TestAPIVaultUploadChunkErrorsAndRetry(t *testing.T) {
	s := &server{
		vaultUploads: newUploadManager(time.Now),
	}
	user := &store.User{ID: 7}
	up, err := s.vaultUploads.create(s.vaultSessionKey(user.ID), user.ID, "track.flac", "vault/7", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(up.tmpPath)

	callChunk := func(body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/me/vault/uploads/"+up.id+"?offset=0", body)
		req.SetPathValue("id", up.id)
		rec := httptest.NewRecorder()
		s.handleAPIVaultUploadChunk(rec, req, auth.Session{}, user)
		return rec
	}

	if rec := callChunk(failingChunkReader{err: io.ErrUnexpectedEOF}); rec.Code != http.StatusRequestTimeout {
		t.Fatalf("interrupted chunk = %d %s, want 408", rec.Code, rec.Body.String())
	}
	if rec := callChunk(strings.NewReader("12345678901")); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized chunk = %d %s, want 413", rec.Code, rec.Body.String())
	}
	if rec := callChunk(strings.NewReader("1234567890")); rec.Code != http.StatusOK {
		t.Fatalf("retry chunk = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Offset mismatch returns the committed received offset so retries can reconcile lost responses.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/me/vault/uploads/"+up.id+"?offset=0", strings.NewReader("1234567890"))
	req.SetPathValue("id", up.id)
	rec := httptest.NewRecorder()
	s.handleAPIVaultUploadChunk(rec, req, auth.Session{}, user)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"received":10`) {
		t.Fatalf("offset mismatch = %d %s, want 409 with received:10", rec.Code, rec.Body.String())
	}

	// Canceling a busy session marks it canceled so release cleans up the session and temp file.
	busyUp, err := s.vaultUploads.create(s.vaultSessionKey(user.ID), user.ID, "busy.flac", "vault/7", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	acquired, err := s.vaultUploads.acquire(busyUp.id, s.vaultSessionKey(user.ID))
	if err != nil {
		t.Fatal(err)
	}
	cancelReq := httptest.NewRequest(http.MethodDelete, "/api/v1/me/vault/uploads/"+busyUp.id, nil)
	cancelReq.SetPathValue("id", busyUp.id)
	cancelRec := httptest.NewRecorder()
	s.handleAPIVaultUploadCancel(cancelRec, cancelReq, auth.Session{}, user)
	if !s.vaultUploads.isCanceled(busyUp.id) {
		t.Fatal("busy upload was not marked canceled")
	}
	s.vaultUploads.release(acquired.id, 0)
	if _, err := os.Stat(acquired.tmpPath); !os.IsNotExist(err) {
		t.Fatalf("temp file leaked after busy cancel release: %v", err)
	}
}
