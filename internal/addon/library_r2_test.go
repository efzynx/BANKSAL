package addon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/storage"
)

// remoteStore meniru storage jarak jauh: bisa memberi presigned URL dan tidak
// pernah membuka byte lewat server.
type remoteStore struct {
	url string
	// openErr memaksa jalur proxy gagal, membuktikan handler tidak diam-diam
	// jatuh ke sana saat presign tersedia.
	openErr error
	opens   int
}

func (r *remoteStore) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return r.url, true, nil
}

func (r *remoteStore) Open(context.Context, string, int64) (io.ReadSeekCloser, error) {
	r.opens++
	if r.openErr != nil {
		return nil, r.openErr
	}
	return nil, errors.New("remoteStore: byte tidak boleh dibaca server")
}

func (r *remoteStore) Head(context.Context, string) (int64, error) { return 0, storage.ErrNotExist }

func (r *remoteStore) Put(context.Context, string, io.Reader, int64, string, string) error {
	return storage.ErrReadOnly
}

// TestStreamLocalUsesPresignedURL: mode R2 mengirim URL bertanda tangan storage
// apa adanya, bukan URL /media yang membuat server memproksi byte.
func TestStreamLocalUsesPresignedURL(t *testing.T) {
	env, track := newLocalEnv(t)
	const want = "https://bucket.example/Tulus/Kelana/02.%20Kelana.flac?X-Amz-Signature=abc"
	rs := &remoteStore{url: want}
	env.srv.lib = library.New(env.db, rs)

	rec := env.do(t, http.MethodGet, env.streamURL(track.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("bukan JSON: %v", err)
	}
	if got, _ := doc["url"].(string); got != want {
		t.Fatalf("url = %q, mau presigned URL %q", got, want)
	}
	// Metadata tetap dari baris tracks, bukan dari label tetap.
	if doc["codec"] != "flac" || doc["sampleRate"] != float64(96000) || doc["bitDepth"] != float64(24) {
		t.Fatalf("metadata = %v/%v/%v", doc["codec"], doc["sampleRate"], doc["bitDepth"])
	}
	if rs.opens != 0 {
		t.Fatalf("storage.Open dipanggil %d kali; byte seharusnya tidak melewati server", rs.opens)
	}
}

// TestMediaLocalRedirectsToPresigned: /media pada mode R2 menjawab 302 dan
// tidak menyentuh storage.Open.
func TestMediaLocalRedirectsToPresigned(t *testing.T) {
	env, track := newLocalEnv(t)
	const want = "https://bucket.example/Tulus/Kelana/02.%20Kelana.flac?X-Amz-Signature=abc"
	rs := &remoteStore{url: want}
	env.srv.lib = library.New(env.db, rs)

	rec := env.do(t, http.MethodGet, env.mediaURL(track.ID))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, mau 302: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q, mau %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, mau no-store (URL bertanda tangan tidak boleh di-cache)", got)
	}
	if rs.opens != 0 {
		t.Fatalf("storage.Open dipanggil %d kali pada redirect", rs.opens)
	}
	if !strings.Contains(want, "X-Amz-Signature") {
		t.Fatal("fixture tidak memuat tanda tangan")
	}
}

// TestMediaUnknownTrackIs404BeforePresign: id asing tidak boleh menghasilkan
// redirect — 404 dulu, baru presign.
func TestMediaUnknownTrackIs404BeforePresign(t *testing.T) {
	env, _ := newLocalEnv(t)
	rs := &remoteStore{url: "https://bucket.example/x"}
	env.srv.lib = library.New(env.db, rs)

	rec := env.do(t, http.MethodGet, env.mediaURL("tidak-ada"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, mau 404", rec.Code)
	}
}

// TestStreamLocalPresignedRecordsR2BytesAndTracks memastikan mode R2 mencatat
// ukuran berkas ke budget byte saat track baru dibooking, dan tidak menggandakan
// pada replay track yang sama di hari yang sama.
func TestStreamLocalPresignedRecordsR2BytesAndTracks(t *testing.T) {
	env, track := newLocalEnv(t)
	if track.SizeBytes <= 0 {
		t.Fatalf("fixture SizeBytes = %d, mau > 0", track.SizeBytes)
	}
	rs := &remoteStore{url: "https://bucket.example/track.flac?X-Amz-Signature=ok"}
	env.srv.lib = library.New(env.db, rs)

	rec1 := env.do(t, http.MethodGet, env.streamURL(track.ID))
	if rec1.Code != http.StatusOK {
		t.Fatalf("stream #1 = %d: %s", rec1.Code, rec1.Body.String())
	}
	snap1 := env.srv.limits.Snapshot()
	if snap1.TotalTracks != 1 {
		t.Fatalf("TotalTracks = %d, mau 1", snap1.TotalTracks)
	}
	if snap1.GlobalBytes != track.SizeBytes {
		t.Fatalf("GlobalBytes = %d, mau %d (SizeBytes track)", snap1.GlobalBytes, track.SizeBytes)
	}

	// Replay track yang sama hari ini tidak boleh menggandakan track maupun byte.
	rec2 := env.do(t, http.MethodGet, env.streamURL(track.ID))
	if rec2.Code != http.StatusOK {
		t.Fatalf("stream #2 = %d", rec2.Code)
	}
	snap2 := env.srv.limits.Snapshot()
	if snap2.TotalTracks != 1 || snap2.GlobalBytes != track.SizeBytes {
		t.Fatalf("replay menggandakan: tracks=%d bytes=%d, mau (1, %d)", snap2.TotalTracks, snap2.GlobalBytes, track.SizeBytes)
	}
}
