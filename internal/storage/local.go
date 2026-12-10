package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Local menyajikan byte dari direktori di disk. Dipakai mode impor dan uji:
// /{key}/media/{id} memproksi berkas lokal, /stream menjawab URL media bertanda
// tangan (bukan presigned URL), karena disk tidak bisa ditandatangani.
type Local struct {
	Root string
}

// NewLocal merakit Local dengan akar direktori pustaka.
func NewLocal(root string) *Local { return &Local{Root: root} }

// Presign selalu melaporkan ok=false: tidak ada URL yang bisa dibuka klien.
func (l *Local) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, nil
}

// Open membuka berkas objek dengan validasi path di bawah akar pustaka.
func (l *Local) Open(_ context.Context, key string, _ int64) (io.ReadSeekCloser, error) {
	path, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("storage: buka %s: %w", key, err)
	}
	return f, nil
}

// Head mengembalikan ukuran berkas.
func (l *Local) Head(_ context.Context, key string) (int64, error) {
	path, err := l.resolve(key)
	if err != nil {
		return 0, err
	}
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNotExist
	}
	if err != nil {
		return 0, fmt.Errorf("storage: stat %s: %w", key, err)
	}
	return st.Size(), nil
}

// Put menolak: mode lokal tidak mengunggah apa pun (berkasnya sudah di sana).
func (l *Local) Put(context.Context, string, io.Reader, int64, string, string) error {
	return ErrReadOnly
}

// resolve memetakan kunci objek ke path absolut, dan menolak kunci yang bisa
// keluar dari akar pustaka ("../", path absolut, atau backslash Windows).
func (l *Local) resolve(key string) (string, error) {
	if strings.TrimSpace(l.Root) == "" {
		return "", errors.New("storage: akar pustaka kosong")
	}
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, `\`) ||
		strings.Contains(key, "\x00") {
		return "", fmt.Errorf("storage: kunci tidak sah %q", key)
	}
	for _, part := range strings.Split(key, "/") {
		if part == ".." || part == "." || part == "" {
			return "", fmt.Errorf("storage: kunci tidak sah %q", key)
		}
	}
	root, err := filepath.Abs(l.Root)
	if err != nil {
		return "", fmt.Errorf("storage: akar pustaka: %w", err)
	}
	full := filepath.Join(root, filepath.FromSlash(key))
	// Jaring pengaman terakhir: Join sudah membersihkan, tapi symlink atau akar
	// relatif bisa membuat hasilnya di luar root.
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("storage: kunci keluar dari akar pustaka %q", key)
	}
	return full, nil
}
