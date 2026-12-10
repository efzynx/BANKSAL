package console

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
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
	Key      string
	Name     string
	Size     string
	Modified string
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
}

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
func (s *server) storagePage(ctx context.Context, prefix, token string) (*StorageVM, error) {
	vm := &StorageVM{Prefix: prefix, Available: false}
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
		item := StorageObjectVM{
			Key:      o.Key,
			Name:     strings.TrimPrefix(o.Key, prefix),
			Size:     humanBytes(o.Size),
			Modified: objectTime(o.LastModified),
			TrackID:  indexed[o.Key],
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
	vm, err := s.storagePage(r.Context(), q.Get("prefix"), q.Get("after"))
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

// handleStorageIndex memasukkan satu objek bucket ke katalog. Objek diunduh
// sekali ke berkas sementara (sambil di-hash), tag dibaca, lalu baris tracks
// ditulis — tanpa perlu salinan permanen di disk.
func (s *server) handleStorageIndex(w http.ResponseWriter, r *http.Request) {
	sess, _ := auth.FromContext(r.Context())
	key := strings.TrimSpace(formValue(r, "key"))
	prefix := formValue(r, "prefix")

	back := "/admin/storage"
	if prefix != "" {
		back += "?prefix=" + url.QueryEscape(prefix)
	}

	_, out, err := library.IndexObject(r.Context(), s.db, s.blob, key)
	if err != nil {
		slogWarn(r, err)
		s.redirectFlash(w, r, back, flashIndeksGagal, path.Base(key))
		return
	}

	detail := fmt.Sprintf("%s (%s)", key, out)
	store.LogEventUser(s.db, "object_index", &sess.Identity.UserID, nil, nil, detail)
	s.redirectFlash(w, r, back, flashIndeks, "")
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

// objectTime menampilkan waktu objek dalam WIB, atau "—" bila tidak diketahui.
func objectTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(config.WIB).Format("2 Jan 2006 15:04")
}
