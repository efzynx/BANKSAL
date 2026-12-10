package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newLocal(t *testing.T) (*Local, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Tulus", "Kelana"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "Tulus", "Kelana", "02. Kelana.flac"), []byte("fLaCdata"), 0o644); err != nil {
		t.Fatalf("tulis: %v", err)
	}
	return NewLocal(root), root
}

func TestLocalOpenAndHead(t *testing.T) {
	l, _ := newLocal(t)
	ctx := context.Background()

	size, err := l.Head(ctx, "Tulus/Kelana/02. Kelana.flac")
	if err != nil || size != 8 {
		t.Fatalf("Head = %d, %v", size, err)
	}
	f, err := l.Open(ctx, "Tulus/Kelana/02. Kelana.flac", size)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()
	buf := make([]byte, 4)
	if _, err := f.Read(buf); err != nil || string(buf) != "fLaC" {
		t.Fatalf("isi = %q (%v)", buf, err)
	}
	if _, err := l.Head(ctx, "Tidak/Ada.flac"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("objek hilang = %v, mau ErrNotExist", err)
	}
}

// Kunci objek berasal dari DB, dan DB bisa saja berisi path hasil impor yang
// salah. Path traversal harus ditolak di storage, bukan diandalkan pada input.
func TestLocalRejectsTraversal(t *testing.T) {
	l, _ := newLocal(t)
	bad := []string{
		"../rahasia",
		"Tulus/../../etc/passwd",
		"/etc/passwd",
		`Tulus\Kelana\02.flac`,
		"",
		"./Tulus/x.flac",
		"Tulus//x.flac",
	}
	for _, key := range bad {
		if _, err := l.Head(context.Background(), key); err == nil {
			t.Errorf("Head(%q) diterima, mau ditolak", key)
		}
		if _, err := l.Open(context.Background(), key, 0); err == nil {
			t.Errorf("Open(%q) diterima, mau ditolak", key)
		}
	}
}

// Local tidak pernah menandatangani URL dan tidak menerima unggahan: handler
// harus tahu bedanya, bukan menebak dari error.
func TestLocalIsReadOnly(t *testing.T) {
	l, _ := newLocal(t)
	if url, ok, err := l.Presign(context.Background(), "Tulus/Kelana/02. Kelana.flac", 0); ok || url != "" || err != nil {
		t.Fatalf("Presign = %q/%v/%v, mau tidak didukung", url, ok, err)
	}
	if err := l.Put(context.Background(), "x", strings.NewReader("y"), 1, "audio/flac", ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Put = %v, mau ErrReadOnly", err)
	}
}
