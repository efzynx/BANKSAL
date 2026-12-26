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
}
