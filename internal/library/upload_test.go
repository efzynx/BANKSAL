package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// memStore adalah storage.Store in-memory: cukup untuk membuktikan importer
// mengirim byte, Content-Type, dan hash yang benar — tanpa jaringan.
type memStore struct {
	objects map[string][]byte
	types   map[string]string
	puts    int
}

func newMemStore() *memStore {
	return &memStore{objects: map[string][]byte{}, types: map[string]string{}}
}

func (m *memStore) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, nil
}

func (m *memStore) Open(context.Context, string, int64) (io.ReadSeekCloser, error) {
	return nil, storage.ErrNotExist
}

func (m *memStore) Head(_ context.Context, key string) (int64, error) {
	if b, ok := m.objects[key]; ok {
		return int64(len(b)), nil
	}
	return 0, storage.ErrNotExist
}

func (m *memStore) Put(_ context.Context, key string, r io.Reader, size int64, contentType, sha string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return fmt.Errorf("ukuran %d tidak cocok dengan %d", len(b), size)
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != sha {
		return errHash
	}
	m.objects[key] = b
	m.types[key] = contentType
	m.puts++
	return nil
}

type errHashT struct{}

func (errHashT) Error() string { return "hash tidak cocok" }

var errHash = errHashT{}

// TestImportUploadIsIdempotent: unggahan mengikuti kunci objek = path relatif,
// dan impor kedua tidak mengunggah ulang berkas yang ukurannya sama.
func TestImportUploadIsIdempotent(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)
	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio-1"))
	writeFile(t, root, "Hindia/Ruang/01. Evaluasi.m4a",
		makeMP4(t, "alac", 44100, 16, 2, 200000, map[string]string{
			"\xa9nam": "Evaluasi", "\xa9ART": "Hindia", "\xa9alb": "Ruang",
		}, "audio-2"))

	st := newMemStore()
	stats, err := Import(context.Background(), db, ImportOptions{Dir: root, Upload: true, Store: st})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Uploaded != 2 || stats.SkippedUpload != 0 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, mau 2 diunggah", stats)
	}
	if got := st.types["Tulus/Kelana/02. Kelana.flac"]; got != "audio/flac" {
		t.Errorf("Content-Type FLAC = %q", got)
	}
	if got := st.types["Hindia/Ruang/01. Evaluasi.m4a"]; got != "audio/mp4" {
		t.Errorf("Content-Type ALAC = %q", got)
	}
	// Byte yang diunggah harus persis isi berkas di disk.
	want := flacFixture(t, "audio-1")
	if got := st.objects["Tulus/Kelana/02. Kelana.flac"]; len(got) != len(want) {
		t.Fatalf("byte terunggah %d, mau %d", len(got), len(want))
	}

	// Impor kedua: tidak ada yang perlu dikirim lagi.
	before := st.puts
	stats, err = Import(context.Background(), db, ImportOptions{Dir: root, Upload: true, Store: st})
	if err != nil {
		t.Fatalf("Import kedua: %v", err)
	}
	if stats.SkippedUpload != 2 || stats.Uploaded != 0 {
		t.Fatalf("stats kedua = %+v, mau 0 diunggah / 2 dilewati", stats)
	}
	if st.puts != before {
		t.Fatalf("Put dipanggil %d kali pada impor kedua", st.puts-before)
	}
}

// TestImportUploadRequiresStore menjaga agar --upload tanpa storage gagal jelas,
// bukan panik di tengah jalan.
func TestImportUploadRequiresStore(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)
	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio-1"))

	stats, err := Import(context.Background(), db, ImportOptions{Dir: root, Upload: true})
	if err == nil || !strings.Contains(err.Error(), "storage.Store") {
		t.Fatalf("Import tanpa Store = %v, mau error yang menyebut storage.Store", err)
	}
	if stats.Uploaded != 0 {
		t.Fatalf("Uploaded = %d, mau 0", stats.Uploaded)
	}
}

// TestImportDiskStorageNeverUploads: dengan storage disk, HEAD selalu menemukan
// berkasnya sendiri, jadi tidak ada yang dikirim dan tidak ada yang gagal.
func TestImportDiskStorageNeverUploads(t *testing.T) {
	root := t.TempDir()
	db := newLibraryDB(t)
	writeFile(t, root, "Tulus/Kelana/02. Kelana.flac", flacFixture(t, "audio-1"))

	stats, err := Import(context.Background(), db, ImportOptions{
		Dir: root, Upload: true, Store: storage.NewLocal(root),
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if stats.Uploaded != 0 || stats.SkippedUpload != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, mau 0 diunggah / 1 dilewati / 0 gagal", stats)
	}
}

var _ = store.Track{}
