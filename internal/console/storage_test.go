package console_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// fakeBucket adalah storage yang bisa dijelajahi, meniru R2 untuk halaman
// /admin/storage. Isinya sengaja kecil: satu folder semu, satu objek di akar,
// satu objek yang sudah terindeks (dibuat lewat store pada test).
type fakeBucket struct {
	page  storage.ListPage
	opens int
}

func (f *fakeBucket) Presign(context.Context, string, time.Duration) (string, bool, error) {
	return "https://bucket.example/unduh?X-Amz-Signature=uji", true, nil
}
func (f *fakeBucket) Open(context.Context, string, int64) (io.ReadSeekCloser, error) {
	f.opens++
	return nil, storage.ErrNotExist
}

// Head sengaja melaporkan objek ada: test ini menguji alur batch (berapa kali
// objek dibuka), bukan validasi keberadaan. Open-nya yang gagal.
func (f *fakeBucket) Head(context.Context, string) (int64, error) { return 1024, nil }
func (f *fakeBucket) Put(context.Context, string, io.Reader, int64, string, string) error {
	return storage.ErrReadOnly
}
func (f *fakeBucket) List(context.Context, string, string, string, int) (storage.ListPage, error) {
	return f.page, nil
}

// TestStoragePageTanpaR2: mode disk tidak punya kunci objek, jadi halaman
// menjelaskan kenapa, bukan menampilkan tabel kosong yang membingungkan.
func TestStoragePageTanpaR2(t *testing.T) {
	h := newHarness(t)
	h.login()

	resp, body := h.get("/admin/storage")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(body, "Penjelajah tidak aktif") {
		t.Fatal("halaman tidak menjelaskan penjelajah nonaktif")
	}
}

// TestStoragePageMenampilkanIsi: folder semu, objek, status katalog, dan tautan
// unduh presigned tampil; tombol Indeks mengirim key relatif.
func TestStoragePageMenampilkanIsi(t *testing.T) {
	bucket := &fakeBucket{page: storage.ListPage{
		Prefixes: []string{
			"Tulus/",
		},
		Objects: []storage.ObjectInfo{
			{Key: "Tulus/Kelana/02. Kelana.flac", Size: 14225407, LastModified: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)},
		},
	}}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-music-flac"
	}, bucket)
	h.login()

	resp, body := h.get("/admin/storage?prefix=Tulus/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, want := range []string{"Kelana.flac", "13.6 MB", "10 Des 2026, 16:00", "Belum", "Indeks", "bucket.example", "bank-music-flac", `form="indeks-0"`, `value="Tulus/Kelana/02. Kelana.flac"`} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman tidak memuat %q", want)
		}
	}
	if !strings.Contains(body, `value="Tulus/Kelana/02. Kelana.flac"`) {
		t.Error("form indeks tidak mengirim key objek")
	}
}

// TestStorageIndeksButuhCSRF: aksi yang menyentuh katalog tidak boleh lolos
// tanpa token, sama seperti POST admin lain.
func TestStorageIndeksButuhCSRF(t *testing.T) {
	bucket := &fakeBucket{}
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bank-music-flac"
	}, bucket)
	h.login()

	resp, _ := h.post("/admin/storage/indeks", url.Values{"key": {"a.flac"}}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
}

// TestStoragePageMemberDitolak: halaman owner tidak boleh dibuka member.
func TestStoragePageMemberDitolak(t *testing.T) {
	h := newHarness(t)
	h.newMember("bunda", "rahasia-bunda")
	h.loginAs("bunda", "rahasia-bunda")

	resp, _ := h.get("/admin/storage")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status member = %d, mau 403", resp.StatusCode)
	}
}

// bucketDengan membuat fake bucket berisi objek dengan key yang diberikan,
// semuanya dianggap belum terindeks kecuali ditambahkan ke katalog oleh test.
func bucketDengan(keys ...string) *fakeBucket {
	b := &fakeBucket{}
	for _, k := range keys {
		b.page.Objects = append(b.page.Objects, storage.ObjectInfo{Key: k, Size: 1024})
	}
	return b
}

// TestStorageFilterStatus: filter "belum"/"sudah" hanya menampilkan objek yang
// cocok, dan hitungannya dihitung dari seluruh halaman.
func TestStorageFilterStatus(t *testing.T) {
	bucket := bucketDengan("belum.flac", "sudah.flac")
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bucket"
	}, bucket)
	if _, err := store.UpsertTrack(h.db, store.Track{
		Path: "sudah.flac", Title: "Sudah", Artist: "X", Codec: "flac", ContentHash: "h",
	}); err != nil {
		t.Fatalf("UpsertTrack: %v", err)
	}
	h.login()

	_, body := h.get("/admin/storage?status=belum")
	if !strings.Contains(body, "belum.flac") || strings.Contains(body, "sudah.flac") {
		t.Fatal("filter belum menampilkan objek yang salah")
	}
	if !strings.Contains(body, "Belum terindeks (1)") {
		t.Fatal("hitungan filter belum salah")
	}

	_, body = h.get("/admin/storage?status=sudah")
	if !strings.Contains(body, "sudah.flac") || strings.Contains(body, "belum.flac") {
		t.Fatal("filter sudah menampilkan objek yang salah")
	}
}

// TestStorageIndeksMassal: beberapa checkbox diproses dalam satu permintaan,
// duplikat tidak diunduh dua kali, dan kegagalan dilaporkan tanpa menggagalkan
// sisanya.
func TestStorageIndeksMassal(t *testing.T) {
	bucket := bucketDengan("a.flac", "b.flac")
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bucket"
	}, bucket)
	csrf := h.login()

	resp, body := h.post("/admin/storage/indeks", url.Values{
		"csrf":   {csrf},
		"prefix": {""},
		"key":    {"a.flac", "a.flac", "b.flac"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if bucket.opens != 2 {
		t.Fatalf("objek diunduh %d kali, mau 2 (duplikat tidak diulang)", bucket.opens)
	}
	if !strings.Contains(body, "0 objek diindeks, 2 gagal") {
		t.Fatalf("ringkasan batch tidak tampil: %s", firstLine(body))
	}
}

// TestStorageIndeksSemuaBelum: tombol "Indeks semua yang belum" memperluas di
// server (jalan tanpa JavaScript) dan dibatasi bulkIndexMax per permintaan.
func TestStorageIndeksSemuaBelum(t *testing.T) {
	keys := make([]string, 0, 30)
	for i := 0; i < 30; i++ {
		keys = append(keys, fmt.Sprintf("lagu-%02d.flac", i))
	}
	bucket := bucketDengan(keys...)
	h := newHarnessWith(t, func(c *config.Config) {
		c.LibraryMode = config.LibraryLocal
		c.R2AccountID = "acc"
		c.R2AccessKeyID = "AK"
		c.R2SecretAccessKey = "SK"
		c.R2Bucket = "bucket"
	}, bucket)
	csrf := h.login()

	resp, body := h.post("/admin/storage/indeks", url.Values{
		"csrf": {csrf},
		"mode": {"belum"},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if bucket.opens != 25 {
		t.Fatalf("diproses %d objek, mau 25 (batas batch)", bucket.opens)
	}
	if !strings.Contains(body, "Batas 25") || !strings.Contains(body, "5 sisanya") {
		t.Fatal("pesan batas batch tidak tampil")
	}
}
