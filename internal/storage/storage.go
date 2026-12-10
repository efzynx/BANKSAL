// Package storage adalah abstraksi tempat byte audio disimpan.
//
// Dua implementasi: disk lokal (mode impor/uji) dan Cloudflare R2 (produksi).
// Handler addon tidak pernah tahu yang mana: ia meminta URL (untuk redirect
// presigned) atau reader (untuk proxy Range), dan storage yang memutuskan.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotExist menandai objek yang tidak ada di storage.
var ErrNotExist = errors.New("storage: objek tidak ada")

// ErrReadOnly menandai storage yang tidak bisa menerima unggahan (disk lokal
// mode baca, atau bucket tanpa kredensial tulis).
var ErrReadOnly = errors.New("storage: hanya baca")

// Store adalah kontrak minimum yang dibutuhkan addon dan importer.
type Store interface {
	// Presign mengembalikan URL yang bisa diambil klien langsung. ok=false
	// berarti storage tidak bisa memberi URL (disk lokal) dan pemanggil harus
	// memproksi byte-nya lewat /media.
	Presign(ctx context.Context, key string, ttl time.Duration) (url string, ok bool, err error)
	// Open membuka objek untuk diproksi. size adalah ukuran yang diharapkan;
	// implementasi boleh memakainya untuk validasi.
	Open(ctx context.Context, key string, size int64) (io.ReadSeekCloser, error)
	// Head mengembalikan ukuran objek, atau ErrNotExist.
	Head(ctx context.Context, key string) (int64, error)
	// Put mengunggah objek. Implementasi wajib idempoten untuk key yang sama.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
}

// ReadSeekCloser menggabungkan tiga antarmuka yang dibutuhkan penyaji Range.
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}
