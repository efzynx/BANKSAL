package library

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/storage"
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
