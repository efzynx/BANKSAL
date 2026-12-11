package library

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/storage/r2"
	"github.com/efzynx/banksal/internal/store"
)

// r2Fake menyajikan satu objek di memori, cukup untuk membuktikan IndexObject
// membaca tag + hash dari storage dan menulis katalog yang sama dengan importer
// disk.
type r2Fake struct {
	objects map[string][]byte
	opens   int
}

func (r *r2Fake) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, nil
}
func (r *r2Fake) Open(_ context.Context, key string, _ int64) (io.ReadSeekCloser, error) {
	b, ok := r.objects[key]
	if !ok {
		return nil, storage.ErrNotExist
	}
	r.opens++
	return &memReader{Reader: bytes.NewReader(b)}, nil
}
func (r *r2Fake) Head(_ context.Context, key string) (int64, error) {
	b, ok := r.objects[key]
	if !ok {
		return 0, storage.ErrNotExist
	}
	return int64(len(b)), nil
}
func (r *r2Fake) Put(context.Context, string, io.Reader, int64, string, string) error {
	return storage.ErrReadOnly
}

type memReader struct{ *bytes.Reader }

func (m *memReader) Close() error { return nil }

// TestIndexObjectDariStorage: objek R2 bisa masuk katalog tanpa berkas lokal.
// Judul/artis diambil dari tag; path = key objek (bukan temp file).
func TestIndexObjectDariStorage(t *testing.T) {
	db := newLibraryDB(t)
	raw := flacFixture(t, "audio-r2")
	st := &r2Fake{objects: map[string][]byte{"Tulus/Kelana/02. Kelana.flac": raw}}

	track, out, err := IndexObject(context.Background(), db, st, "/Tulus/Kelana/02. Kelana.flac")
	if err != nil {
		t.Fatalf("IndexObject: %v", err)
	}
	if out.String() != "baru" {
		t.Fatalf("outcome = %s, mau baru", out)
	}
	if track.Path != "Tulus/Kelana/02. Kelana.flac" {
		t.Fatalf("path = %q, mau key objek", track.Path)
	}
	if track.Title != "Kelana" || track.Artist != "Tulus" {
		t.Fatalf("tag = %q/%q", track.Title, track.Artist)
	}
	if track.SizeBytes != int64(len(raw)) {
		t.Fatalf("size = %d, mau %d", track.SizeBytes, len(raw))
	}
	if track.ContentHash == "" || len(track.ContentHash) != 64 {
		t.Fatalf("hash = %q, mau sha256 hex", track.ContentHash)
	}

	hits, err := store.SearchTracks(db, "tulus", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("SearchTracks = %d/%v, mau 1", len(hits), err)
	}

	// Objek yang sama tidak diduplikasi.
	if _, out, err := IndexObject(context.Background(), db, st, "Tulus/Kelana/02. Kelana.flac"); err != nil {
		t.Fatalf("IndexObject kedua: %v", err)
	} else if out.String() != "tetap" {
		t.Fatalf("outcome kedua = %s, mau tetap", out)
	}
}

// TestIndexObjectMenolakKeyAneh: prefix/key dari UI tidak boleh keluar dari
// R2_PREFIX, dan objek yang tidak ada tidak boleh membuat baris katalog.
func TestIndexObjectMenolakKeyAneh(t *testing.T) {
	db := newLibraryDB(t)
	st := &r2Fake{objects: map[string][]byte{}}

	for _, key := range []string{"", "   ", "../rahasia.flac", "a/../../b.flac"} {
		if _, _, err := IndexObject(context.Background(), db, st, key); err == nil {
			t.Errorf("key %q diterima, mau error", key)
		}
	}
	n, err := store.CountTracks(db)
	if err != nil {
		t.Fatalf("CountTracks: %v", err)
	}
	if n != 0 {
		t.Fatalf("katalog berisi %d baris untuk key yang ditolak", n)
	}
}

// TestIndexObjectUsesSingleStreamRequest membuktikan mengindeks FLAC 128 KiB
// lewat r2.Client hanya mengirim tepat 1 request HTTP (1 Class B), bukan HEAD +
// ratusan GET Range 32 KiB, sambil tetap melaporkan progres byte secara berkala.
func TestIndexObjectUsesSingleStreamRequest(t *testing.T) {
	db := newLibraryDB(t)
	raw := flacFixture(t, strings.Repeat("audio-r2-stream-", 8192)) // > 128 KiB
	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, mau hanya GET tunggal (tanpa HEAD)", r.Method)
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)

	client, err := r2.New(r2.Config{
		AccountID: "unused", AccessKey: "AK", SecretKey: "SK",
		Bucket: "bank-music", Endpoint: srv.URL,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("r2.New: %v", err)
	}

	var progressCalls int
	var lastDone, lastTotal int64
	track, out, err := IndexObjectProgress(context.Background(), db, client, "Tulus/Kelana.flac", func(done, total int64) {
		progressCalls++
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("IndexObjectProgress: %v", err)
	}
	if out != store.TrackInserted || track.Title != "Kelana" {
		t.Fatalf("hasil = %v %+v", out, track)
	}
	if got := httpHits.Load(); got != 1 {
		t.Fatalf("total HTTP request ke R2 = %d, mau tepat 1 (1 operasi Class B)", got)
	}
	if progressCalls < 2 || lastDone != int64(len(raw)) || lastTotal != int64(len(raw)) {
		t.Fatalf("progres tidak dilaporkan lengkap: calls=%d done=%d total=%d", progressCalls, lastDone, lastTotal)
	}
}
