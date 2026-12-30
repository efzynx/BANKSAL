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

// ErrRangeNotSatisfiable menandai rentang byte di luar ukuran objek.
var ErrRangeNotSatisfiable = errors.New("storage: rentang tidak valid")

// ErrRangeUnsupported menandai upstream mengabaikan header Range (menjawab 200).
var ErrRangeUnsupported = errors.New("storage: upstream tidak mendukung range")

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
	// Put mengunggah objek. sha256Hex adalah hash isi objek: S3 menandatangani
	// hash body, dan pemanggil (importer) sudah menghitungnya saat membaca
	// berkas — jadi tidak ada pembacaan kedua. Implementasi yang tidak butuh
	// hash (disk lokal) boleh mengabaikannya.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType, sha256Hex string) error
}

// ReadSeekCloser menggabungkan tiga antarmuka yang dibutuhkan penyaji Range.
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

// ObjectInfo adalah satu objek di bucket, dengan key relatif terhadap prefix
// yang dikonfigurasi (bukan key mentah S3).
type ObjectInfo struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// ListPage adalah satu halaman hasil daftar objek. Prefixes memuat "folder"
// (common prefix) satu tingkat; Next diisi bila masih ada halaman berikutnya.
type ListPage struct {
	Objects  []ObjectInfo
	Prefixes []string
	Next     string
}

// Browser adalah storage yang isinya bisa dijelajahi (R2). Storage disk lokal
// tidak memenuhinya: isinya bukan kunci objek, melainkan path di mesin ini.
type Browser interface {
	// List mendaftar objek di bawah prefix (relatif terhadap R2_PREFIX).
	// delimiter "/" menghasilkan common prefix satu tingkat (folder semu).
	List(ctx context.Context, prefix, delimiter, token string, max int) (ListPage, error)
}

// Deleter adalah storage yang mendukung penghapusan objek berdasarkan key (R2).
type Deleter interface {
	Delete(ctx context.Context, key string) error
}

// Copier adalah storage yang mendukung salin objek sisi server tanpa mengunduh
// ulang byte lewat server ini (S3/R2 CopyObject).
type Copier interface {
	Copy(ctx context.Context, srcKey, dstKey string) error
}

// Streamer adalah storage yang dapat mengalirkan seluruh isi objek dalam satu
// permintaan GET tunggal (tanpa memecah menjadi ratusan GET Range 32 KiB).
type Streamer interface {
	Stream(ctx context.Context, key string) (io.ReadCloser, int64, error)
}

// RangeStreamResult berisi body dan metadata respons dari satu GET Range.
type RangeStreamResult struct {
	Body          io.ReadCloser
	StatusCode    int
	ContentRange  string
	ContentLength int64
	TotalSize     int64
}

// RangeStreamer adalah storage yang dapat mengalirkan satu rentang byte
// (start..end inklusif, atau sampai EOF bila end < 0) dalam 1 permintaan GET.
type RangeStreamer interface {
	StreamRange(ctx context.Context, key string, start, end int64) (*RangeStreamResult, error)
}
