package console

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/auth"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// ---- admin: penjelajah storage (R2) ---------------------------------------
//
// Halaman ini menjawab pertanyaan "apa yang ada di bucket?" tanpa membuka
// dashboard Cloudflare. Yang ditampilkan adalah key relatif terhadap R2_PREFIX,
// jadi sama dengan kolom tracks.path — objek yang sudah diindeks ditandai, dan
// objek yang belum bisa diindeks dari sini.
//
// Dua hal yang sengaja TIDAK ada di sini: unggah dan hapus. Unggah butuh
// presigned PUT + UI berbasis JS, hapus butuh keputusan cascade katalog;
// keduanya belum disepakati, jadi tidak setengah-setengah dibuat.

// StorageObjectVM adalah satu objek/berkas di bucket.
type StorageObjectVM struct {
	Key       string
	Name      string
	Size      string
	SizeBytes int64
	Modified  string
	// DownloadURL adalah presigned GET berumur pendek (5 menit). Kosong bila
	// storage tidak bisa memberi URL.
	DownloadURL string
	// TrackID terisi bila path ini sudah ada di katalog.
	TrackID string
}

// StorageVM adalah isi halaman /admin/storage.
type StorageVM struct {
	Available bool
	Reason    string
	Prefix    string
	Segments  []StorageCrumb
	Folders   []StorageFolderVM
	Objects   []StorageObjectVM
	Next      string
	Bucket    string
	// Status adalah filter aktif: "" (semua), "belum", atau "sudah".
	Status string
	// CountSudah/CountBelum dihitung untuk seluruh objek di halaman ini,
	// sebelum filter diterapkan.
	CountSudah int
	CountBelum int
	// Truncated menandakan masih ada halaman berikutnya; filter status bekerja
	// per halaman, bukan seluruh bucket.
	Truncated bool
	// BulkLimit adalah plafon objek per satu permintaan indeks massal.
	BulkLimit int
}

// bulkIndexMax membatasi jumlah objek per satu permintaan indeks massal.
// Setiap objek diunduh penuh untuk hash, jadi batching besar hanya membuat
// satu request HTTP menggantung lama tanpa progres.
const bulkIndexMax = 25

// StorageCrumb adalah satu potongan breadcrumb.
type StorageCrumb struct {
	Name string
	Path string
}

// StorageFolderVM adalah "folder semu" (common prefix) satu tingkat.
type StorageFolderVM struct {
	Name string
	Path string
}

// storagePage menyusun VM halaman penjelajah untuk satu prefix.
func (s *server) storagePage(ctx context.Context, prefix, token, status string) (*StorageVM, error) {
	vm := &StorageVM{Prefix: prefix, Available: false, Status: status, BulkLimit: bulkIndexMax}
	if s.blob == nil || !s.cfg.R2Configured() {
		vm.Reason = "Penjelajah hanya tersedia pada LIBRARY_MODE=local dengan R2 terkonfigurasi. " +
			"Pada mode disk, berkas dibaca dari mesin ini dan tidak punya kunci objek."
		return vm, nil
	}
	browser, ok := s.blob.(storage.Browser)
	if !ok {
		vm.Reason = "Storage yang aktif tidak mendukung penelusuran (bukan R2)."
		return vm, nil
	}

	prefix = strings.TrimPrefix(strings.TrimSpace(prefix), "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	page, err := browser.List(ctx, prefix, "/", token, 200)
	if err != nil {
		return vm, err
	}

	vm.Available = true
	vm.Prefix = prefix
	vm.Bucket = s.cfg.R2Bucket
	vm.Next = page.Next

	// Breadcrumb: "Tulus/Kelana/" → [Tulus, Kelana].
	parts := strings.Split(strings.Trim(prefix, "/"), "/")
	cur := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		cur += p + "/"
		vm.Segments = append(vm.Segments, StorageCrumb{Name: p, Path: cur})
	}
	for _, f := range page.Prefixes {
		name := strings.TrimSuffix(strings.TrimPrefix(f, prefix), "/")
		vm.Folders = append(vm.Folders, StorageFolderVM{Name: name, Path: f})
	}

	// Dashboard R2 membuat objek penanda 0 byte saat "membuat folder"
	// (key = "Music/"), yang setelah prefix dipotong menjadi key kosong. Itu
	// bukan berkas; menampilkannya menghasilkan baris tanpa nama.
	objects := page.Objects[:0]
	for _, o := range page.Objects {
		if o.Key != "" {
			objects = append(objects, o)
		}
	}
	page.Objects = objects

	paths := make([]string, 0, len(page.Objects))
	for _, o := range page.Objects {
		paths = append(paths, o.Key)
	}
	indexed, err := store.TracksByPath(s.db, paths)
	if err != nil {
		return vm, err
	}

	for _, o := range page.Objects {
		if indexed[o.Key] != "" {
			vm.CountSudah++
		} else {
			vm.CountBelum++
		}
	}
	vm.Truncated = page.Next != ""

	for _, o := range page.Objects {
		trackID := indexed[o.Key]
		switch status {
		case "belum":
			if trackID != "" {
				continue
			}
		case "sudah":
			if trackID == "" {
				continue
			}
		}
		item := StorageObjectVM{
			Key:       o.Key,
			Name:      strings.TrimPrefix(o.Key, prefix),
			Size:      humanBytes(o.Size),
			SizeBytes: o.Size,
			Modified:  objectTime(o.LastModified),
			TrackID:   trackID,
		}
		if url, ok, err := s.blob.Presign(ctx, o.Key, 5*time.Minute); err == nil && ok {
			item.DownloadURL = url
		}
		vm.Objects = append(vm.Objects, item)
	}
	return vm, nil
}

// handleStorage merender penjelajah bucket.
func (s *server) handleStorage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "belum" && status != "sudah" {
		status = ""
	}
	vm, err := s.storagePage(r.Context(), q.Get("prefix"), q.Get("after"), status)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "admin_storage", &Page{
		Title:   "Penyimpanan",
		Nav:     "admin",
		Active:  "storage",
		Path:    r.URL.Path,
		Admin:   true,
		Storage: vm,
	})
}

// handleStorageIndex memasukkan objek bucket ke katalog. Mendukung satu objek
// (tombol Indeks per baris), beberapa objek (checkbox), atau seluruh objek yang
// belum terindeks di halaman ini (mode=belum).
//
// Objek diunduh sekali ke berkas sementara (sambil di-hash), tag dibaca, baris
// tracks ditulis, lalu berkas sementara dihapus — tidak ada salinan permanen.
func (s *server) handleStorageIndex(w http.ResponseWriter, r *http.Request) {
	sess, _ := auth.FromContext(r.Context())
	prefix := formValue(r, "prefix")
	status := formValue(r, "status")

	back := "/admin/storage"
	if prefix != "" {
		back += "?prefix=" + url.QueryEscape(prefix)
	}

	keys := r.PostForm["key"]

	// mode=belum: perluas ke semua objek yang belum terindeks di halaman ini.
	// Tanpa JavaScript ini satu-satunya cara "pilih semua".
	mode := formValue(r, "mode")
	if mode == "belum" {
		vm, err := s.storagePage(r.Context(), prefix, "", "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		keys = keys[:0]
		for _, o := range vm.Objects {
			if o.TrackID == "" {
				keys = append(keys, o.Key)
			}
		}
	}

	// Dedupe: checkbox ganda / baris terkirim dua kali tidak boleh mengunduh
	// objek yang sama dua kali.
	seen := make(map[string]struct{}, len(keys))
	unique := keys[:0]
	for _, k := range keys {
		k = strings.TrimPrefix(strings.TrimSpace(k), "/")
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		unique = append(unique, k)
	}
	if len(unique) == 0 {
		s.redirectFlash(w, r, back, flashIndeksKosong, "")
		return
	}

	limited := unique
	if len(limited) > bulkIndexMax {
		limited = limited[:bulkIndexMax]
	}

	ok, failed := 0, 0
	var firstErr error
	for _, key := range limited {
		if err := r.Context().Err(); err != nil {
			failed++
			continue
		}
		_, _, err := library.IndexObject(r.Context(), s.db, s.blob, key)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", key, err)
			}
			continue
		}
		ok++
	}

	// Satu event per batch, bukan per berkas: audit 50 baris untuk satu klik
	// hanya mengubur aktivitas lain.
	if len(limited) > 1 {
		store.LogEventUser(s.db, "object_index_bulk", &sess.Identity.UserID, nil, nil,
			fmt.Sprintf("%d objek · %s", ok, prefixOrRoot(prefix)))
	} else if ok == 1 {
		store.LogEventUser(s.db, "object_index", &sess.Identity.UserID, nil, nil, limited[0])
	}

	if failed > 0 {
		slogWarn(r, fmt.Errorf("indeks %d objek gagal: %w", failed, firstErr))
	}

	vm, err := s.storagePage(r.Context(), prefix, "", status)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := fmt.Sprintf("%d objek diindeks", ok)
	if failed > 0 {
		msg += fmt.Sprintf(", %d gagal (lihat log server)", failed)
	}
	if len(unique) > len(limited) {
		msg += fmt.Sprintf(". Batas %d per sekali proses — %d sisanya belum diproses, ulangi untuk melanjutkan.",
			bulkIndexMax, len(unique)-len(limited))
	}
	kind := "success"
	if failed > 0 {
		kind = "warning"
	}
	s.render(w, r, "admin_storage", &Page{
		Title:   "Penyimpanan",
		Nav:     "admin",
		Active:  "storage",
		Path:    r.URL.Path,
		Admin:   true,
		Storage: vm,
		Flash:   &Flash{Kind: kind, Text: msg},
	})
}

// prefixOrRoot menampilkan prefix untuk detail audit.
func prefixOrRoot(prefix string) string {
	if prefix == "" {
		return "akar bucket"
	}
	return prefix
}

// humanBytes memformat ukuran objek untuk kolom tabel.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// objectTime menampilkan waktu objek dalam WIB dengan nama bulan Indonesia
// ("11 Des 2026, 16:00"), konsisten dengan eventTime pada kartu Aktivitas.
func objectTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	tt := t.In(config.WIB)
	return fmt.Sprintf("%d %s %d, %02d:%02d", tt.Day(), monthID[int(tt.Month())-1], tt.Year(), tt.Hour(), tt.Minute())
}
