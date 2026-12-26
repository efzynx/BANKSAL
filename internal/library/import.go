package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/store"
)

// audioExt adalah ekstensi yang diimpor. `.alac` jarang tapi ada operator yang
// menyimpannya begitu; isinya tetap container MP4.
var audioExt = map[string]bool{
	".flac": true,
	".m4a":  true,
	".alac": true,
}

// IsAudioFilename melaporkan apakah nama berkas memakai ekstensi audio yang
// didukung katalog (.flac, .m4a, .alac).
func IsAudioFilename(name string) bool {
	return audioExt[strings.ToLower(filepath.Ext(strings.TrimSpace(name)))]
}

// ImportOptions mengatur satu kali jalan importer.
type ImportOptions struct {
	// Dir adalah akar pustaka di disk. Path relatif terhadap dir inilah yang
	// disimpan sebagai kunci objek (`path` di tabel tracks).
	Dir string
	// DryRun hanya membaca dan melaporkan, tidak menulis ke DB.
	DryRun bool
	// Prune menghapus baris yang berkasnya sudah tidak ada di Dir.
	Prune bool
	// Now mengganti sumber waktu (test).
	Now func() time.Time

	// Upload mengunggah byte setiap berkas yang berhasil dibaca ke Store.
	// Idempoten: objek yang sudah ada dengan ukuran sama dilewati.
	Upload bool
	// Store wajib bila Upload true.
	Store storage.Store
}

// ImportStats adalah ringkasan satu kali impor.
type ImportStats struct {
	Scanned   int
	Inserted  int
	Updated   int
	Unchanged int
	Duplicate int
	Failed    int
	NoTag     int
	Pruned    int
	// Uploaded menghitung objek yang benar-benar dikirim; SkippedUpload yang
	// sudah ada di bucket dengan ukuran sama.
	Uploaded      int
	SkippedUpload int
	// Ready adalah jumlah berkas yang berhasil dibaca pada --dry-run (yang
	// akan diimpor bila tidak dry-run).
	Ready int
	// Errors berisi kegagalan per berkas, dibatasi maxReportedErrors supaya
	// folder yang isinya bukan audio tidak membanjiri terminal.
	Errors []string
}

// maxReportedErrors membatasi daftar error yang dicetak (sisanya dihitung).
const maxReportedErrors = 20

// Import menelusuri Dir, membaca tag tiap berkas audio, dan menyimpannya ke
// tabel tracks. Idempoten: berkas yang isinya tidak berubah tidak menyentuh DB.
//
// Unggahan hanya terjadi bila opts.Upload — langkah terpisah supaya impor bisa
// diuji tanpa kredensial.
func Import(ctx context.Context, db *sql.DB, opts ImportOptions) (ImportStats, error) {
	var stats ImportStats
	if db == nil {
		return stats, errors.New("library: import: db nil")
	}
	if opts.Upload && opts.Store == nil {
		// Kesalahan perakitan, bukan berkas buruk: hentikan sebelum menulis
		// katalog yang isinya tidak pernah sampai ke bucket.
		return stats, errors.New("library: import: --upload butuh storage.Store")
	}
	if opts.Upload && opts.DryRun {
		return stats, errors.New("library: import: --upload tidak bisa digabung --dry-run")
	}
	if strings.TrimSpace(opts.Dir) == "" {
		return stats, errors.New("library: import: --dir wajib diisi")
	}
	root, err := filepath.Abs(opts.Dir)
	if err != nil {
		return stats, fmt.Errorf("library: import: dir %s: %w", opts.Dir, err)
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return stats, fmt.Errorf("library: import: %s bukan direktori", root)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	seen := make(map[string]struct{}, 1024)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			stats.Failed++
			stats.note(fmt.Sprintf("%s: %v", p, walkErr))
			return nil // lanjut ke berkas berikutnya
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			// Direktori tersembunyi (mis. .cache, .git) dilewati.
			if p != root && strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if !audioExt[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			stats.Failed++
			stats.note(fmt.Sprintf("%s: %v", p, err))
			return nil
		}
		key := path.Clean(filepath.ToSlash(rel))
		seen[key] = struct{}{}
		stats.Scanned++

		track, cover, tagged, err := readOne(p, key)
		if err != nil {
			stats.Failed++
			stats.note(fmt.Sprintf("%s: %v", key, err))
			return nil
		}
		if !tagged {
			stats.NoTag++
			if !opts.DryRun {
				store.LogEvent(db, "import_notag", nil, nil, key)
			}
		}
		if opts.DryRun {
			// Dry-run tetap membaca dan menghitung hash, tapi tidak menulis.
			stats.Ready++
			return nil
		}
		if cover != nil {
			if err := store.UpsertCover(db, *cover); err != nil {
				stats.Failed++
				stats.note(fmt.Sprintf("%s: sampul: %v", key, err))
				return nil
			}
		}
		track.AddedAt = nowFn().Unix()
		got, err := store.UpsertTrack(db, track)
		if err != nil {
			stats.Failed++
			stats.note(fmt.Sprintf("%s: %v", key, err))
			return nil
		}
		_ = store.ReconcileCollabAlbumArtist(db, &track)
		stats.count(got)

		if opts.Upload && !opts.DryRun {
			uploaded, err := uploadOne(ctx, opts.Store, p, track)
			if err != nil {
				stats.Failed++
				stats.note(fmt.Sprintf("%s: unggah: %v", key, err))
				return nil
			}
			if uploaded {
				stats.Uploaded++
			} else {
				stats.SkippedUpload++
			}
		}
		return nil
	})
	if err != nil {
		return stats, err
	}

	if opts.Prune {
		pruned, err := prune(ctx, db, seen, opts.DryRun)
		if err != nil {
			return stats, err
		}
		stats.Pruned = pruned
	}

	if !opts.DryRun {
		store.LogEvent(db, "import", nil, nil, fmt.Sprintf(
			"scan=%d baru=%d diperbarui=%d tetap=%d duplikat=%d gagal=%d prune=%d",
			stats.Scanned, stats.Inserted, stats.Updated, stats.Unchanged,
			stats.Duplicate, stats.Failed, stats.Pruned))
	}
	return stats, nil
}

// uploadOne mengunggah satu berkas bila objeknya belum ada di storage (atau
// ukurannya berbeda). Booleannya berarti "benar-benar mengunggah".
func uploadOne(ctx context.Context, st storage.Store, fullPath string, t store.Track) (bool, error) {
	if st == nil {
		return false, errors.New("storage belum dirakit")
	}
	if size, err := st.Head(ctx, t.Path); err == nil {
		if size == t.SizeBytes {
			return false, nil // sudah ada dan utuh
		}
	} else if !errors.Is(err, storage.ErrNotExist) {
		return false, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return true, st.Put(ctx, t.Path, f, t.SizeBytes, mimeOfCodec(t.Codec), t.ContentHash)
}

// mimeOfCodec menamai isi objek sesuai codec yang tercatat.
func mimeOfCodec(codec string) string {
	switch codec {
	case CodecFLAC:
		return "audio/flac"
	case CodecALAC, CodecAAC:
		return "audio/mp4"
	default:
		return "application/octet-stream"
	}
}

// count menambah penghitung sesuai hasil upsert.
func (s *ImportStats) count(o store.UpsertOutcome) {
	switch o {
	case store.TrackInserted:
		s.Inserted++
	case store.TrackUpdated:
		s.Updated++
	case store.TrackUnchanged:
		s.Unchanged++
	case store.TrackDuplicate:
		s.Duplicate++
	}
}

// note menyimpan kegagalan, dibatasi maxReportedErrors.
func (s *ImportStats) note(msg string) {
	if len(s.Errors) < maxReportedErrors {
		s.Errors = append(s.Errors, msg)
	}
}

// TrackOwnership menentukan kepemilikan track saat indeks/unggah:
// Scope kosong = katalog global; Scope "personal" = Vault Pribadi milik OwnerUserID
// (opsional menunjuk StorageID untuk BYO R2).
type TrackOwnership struct {
	Scope       string
	OwnerUserID *int64
	StorageID   *string
}

// IndexObject memasukkan satu objek storage (R2) ke katalog global.
func IndexObject(ctx context.Context, db *sql.DB, st storage.Store, key string) (store.Track, store.UpsertOutcome, error) {
	return IndexObjectProgress(ctx, db, st, key, nil)
}

// IndexObjectProgress sama seperti IndexObject dengan callback progres unduh.
func IndexObjectProgress(
	ctx context.Context,
	db *sql.DB,
	st storage.Store,
	key string,
	onProgress func(done, total int64),
) (store.Track, store.UpsertOutcome, error) {
	return IndexObjectScoped(ctx, db, st, key, TrackOwnership{}, onProgress)
}

// IndexObjectScoped mengindeks satu objek dari storage (utama maupun BYO R2)
// dengan kepemilikan eksplisit (global atau personal).
func IndexObjectScoped(
	ctx context.Context,
	db *sql.DB,
	st storage.Store,
	key string,
	own TrackOwnership,
	onProgress func(done, total int64),
) (store.Track, store.UpsertOutcome, error) {
	var zero store.Track
	key = strings.TrimPrefix(strings.TrimSpace(key), "/")
	if key == "" {
		return zero, store.TrackNone, errors.New("library: indeks: key objek kosong")
	}
	if strings.Contains(key, "..") {
		return zero, store.TrackNone, fmt.Errorf("library: indeks: key %q tidak boleh memuat '..'", key)
	}
	if st == nil {
		return zero, store.TrackNone, errors.New("library: indeks: storage nil")
	}
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}

	var (
		r    io.ReadCloser
		size int64
		err  error
	)
	if streamer, ok := st.(storage.Streamer); ok {
		// Jalur utama R2: 1 buah HTTP GET streaming (1 operasi Class B) tanpa
		// HEAD terpisah maupun ratusan GET Range 32 KiB.
		r, size, err = streamer.Stream(ctx, key)
		if err != nil {
			return zero, store.TrackNone, err
		}
	} else {
		size, err = st.Head(ctx, key)
		if err != nil {
			return zero, store.TrackNone, err
		}
		r, err = st.Open(ctx, key, size)
		if err != nil {
			return zero, store.TrackNone, err
		}
	}
	defer r.Close()
	if onProgress != nil {
		onProgress(0, size)
	}

	tmp, err := os.CreateTemp("", "banksal-indeks-*")
	if err != nil {
		return zero, store.TrackNone, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	defer tmp.Close()

	h := sha256.New()
	dst := io.MultiWriter(h, tmp)
	if onProgress != nil {
		dst = io.MultiWriter(h, tmp, &progressWriter{total: size, onProgress: onProgress})
	}
	written, err := io.Copy(dst, &ctxReader{ctx: ctx, r: r})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return zero, store.TrackNone, err
		}
		return zero, store.TrackNone, fmt.Errorf("unduh objek %s: %w", key, err)
	}
	if size <= 0 {
		size = written
	}
	if onProgress != nil {
		onProgress(size, size)
	}
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return zero, store.TrackNone, err
	}

	tags, err := ReadTags(tmp, size)
	if err != nil {
		return zero, store.TrackNone, err
	}
	track := trackFromTags(key, key, size, tags, hex.EncodeToString(h.Sum(nil)))
	track.Scope = own.Scope
	track.OwnerUserID = own.OwnerUserID
	track.StorageID = own.StorageID
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}
	if len(tags.CoverData) > 0 {
		if cover, ok := normalizeCover(tags.CoverData); ok {
			if err := ctx.Err(); err != nil {
				return zero, store.TrackNone, err
			}
			if err := store.UpsertCover(db, cover); err != nil {
				return zero, store.TrackNone, err
			}
			track.CoverHash = cover.Hash
		}
	}
	if err := ctx.Err(); err != nil {
		if track.CoverHash != "" {
			_, _ = store.PruneOrphanCovers(db)
		}
		return zero, store.TrackNone, err
	}
	out, err := store.UpsertTrack(db, track)
	if err != nil {
		if track.CoverHash != "" {
			_, _ = store.PruneOrphanCovers(db)
		}
		return zero, out, err
	}
	_ = store.ReconcileCollabAlbumArtist(db, &track)
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}
	return track, out, nil
}

// UploadAndIndexFile membaca tag + sampul dari berkas sementara hasil unggahan
// web, menyusun kunci objek R2 (opsional otomatis berdasarkan Artis/Album),
// mengunggah sekali ke storage R2, lalu menyimpannya ke katalog SQLite.
// Tidak ada pengunduhan ulang dari R2 — seluruh hash & metadata dibaca langsung
// dari berkas sementara sebelum dihapus oleh pemanggil.
func UploadAndIndexFile(
	ctx context.Context,
	db *sql.DB,
	st storage.Store,
	tmp *os.File,
	size int64,
	prefix, filename string,
	autoOrganize bool,
) (store.Track, store.UpsertOutcome, error) {
	return UploadAndIndexFileScoped(ctx, db, st, tmp, size, prefix, filename, autoOrganize, TrackOwnership{})
}

// UploadAndIndexFileScoped sama seperti UploadAndIndexFile dengan kepemilikan
// eksplisit (katalog global atau Vault Pribadi/BYO R2 milik satu akun).
func UploadAndIndexFileScoped(
	ctx context.Context,
	db *sql.DB,
	st storage.Store,
	tmp *os.File,
	size int64,
	prefix, filename string,
	autoOrganize bool,
	own TrackOwnership,
) (store.Track, store.UpsertOutcome, error) {
	var zero store.Track
	if db == nil {
		return zero, store.TrackNone, errors.New("library: unggah: db nil")
	}
	if st == nil {
		return zero, store.TrackNone, errors.New("library: unggah: storage nil")
	}
	if tmp == nil || size <= 0 {
		return zero, store.TrackNone, errors.New("library: unggah: berkas kosong")
	}
	base := sanitizePathSegment(filepath.Base(strings.ReplaceAll(filename, "\\", "/")))
	if base == "" || !IsAudioFilename(base) {
		return zero, store.TrackNone, fmt.Errorf("%w: hanya menerima .flac, .m4a, atau .alac", ErrUnsupported)
	}
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}

	tags, err := ReadTags(tmp, size)
	if err != nil {
		return zero, store.TrackNone, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return zero, store.TrackNone, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, &ctxReader{ctx: ctx, r: tmp}); err != nil {
		return zero, store.TrackNone, err
	}
	shaHex := hex.EncodeToString(h.Sum(nil))

	key := buildUploadKey(prefix, base, tags, autoOrganize)
	if key == "" || strings.Contains(key, "..") {
		return zero, store.TrackNone, errors.New("library: unggah: key tujuan tidak valid")
	}

	// Unggah ke R2 bila belum ada atau ukurannya berbeda.
	needPut := true
	if existingSize, err := st.Head(ctx, key); err == nil {
		if existingSize == size {
			needPut = false
		}
	} else if !errors.Is(err, storage.ErrNotExist) {
		return zero, store.TrackNone, fmt.Errorf("periksa objek R2 %s: %w", key, err)
	}
	uploadedKey := ""
	if needPut {
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return zero, store.TrackNone, err
		}
		if err := st.Put(ctx, key, tmp, size, mimeOfCodec(tags.Codec), shaHex); err != nil {
			return zero, store.TrackNone, fmt.Errorf("unggah ke R2 %s: %w", key, err)
		}
		uploadedKey = key
	}

	track := trackFromTags(base, key, size, tags, shaHex)
	track.Scope = own.Scope
	track.OwnerUserID = own.OwnerUserID
	track.StorageID = own.StorageID
	cleanupOrphan := func(cause error) {
		if uploadedKey == "" {
			return
		}
		if inUse, ierr := store.TrackPathInUse(db, uploadedKey); ierr == nil && inUse {
			return
		}
		if del, ok := st.(storage.Deleter); ok {
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			derr := del.Delete(delCtx, uploadedKey)
			cancel()
			if derr == nil {
				return
			}
			cause = derr
		}
		if own.Scope == store.TrackScopePersonal && own.StorageID == nil {
			_ = store.EnqueuePendingBlobDelete(db, uploadedKey, cause.Error())
		}
	}
	if err := ctx.Err(); err != nil {
		cleanupOrphan(err)
		return zero, store.TrackNone, err
	}
	if len(tags.CoverData) > 0 {
		if cover, ok := normalizeCover(tags.CoverData); ok {
			if err := ctx.Err(); err != nil {
				cleanupOrphan(err)
				return zero, store.TrackNone, err
			}
			if err := store.UpsertCover(db, cover); err != nil {
				cleanupOrphan(err)
				return zero, store.TrackNone, err
			}
			track.CoverHash = cover.Hash
		}
	}
	if err := ctx.Err(); err != nil {
		if track.CoverHash != "" {
			_, _ = store.PruneOrphanCovers(db)
		}
		cleanupOrphan(err)
		return zero, store.TrackNone, err
	}
	out, err := store.UpsertTrack(db, track)
	if err != nil {
		if track.CoverHash != "" {
			_, _ = store.PruneOrphanCovers(db)
		}
		cleanupOrphan(err)
		return zero, out, err
	}
	_ = store.ReconcileCollabAlbumArtist(db, &track)
	if err := ctx.Err(); err != nil {
		return zero, store.TrackNone, err
	}
	if own.Scope == "" || own.Scope == store.TrackScopeGlobal {
		if meta, merr := store.TracksMetaByPath(db, []string{key}); merr == nil {
			if saved, ok := meta[key]; ok {
				track = saved
			}
		}
	} else if own.OwnerUserID != nil {
		storageID := ""
		if own.StorageID != nil {
			storageID = *own.StorageID
		}
		if rows, _, lerr := store.ListTracksScoped(db, *own.OwnerUserID, store.TrackListOpts{
			Scope:     store.ScopePersonal,
			StorageID: storageID,
			Limit:     500,
		}); lerr == nil {
			for _, saved := range rows {
				if saved.Path == key {
					track = saved
					break
				}
			}
		}
	}
	return track, out, nil
}

// buildUploadKey menyusun kunci objek R2 tujuan. Bila autoOrganize aktif dan
// tag memuat Artis (utamakan AlbumArtist agar album kompilasi/duet tetap satu
// folder) serta Album, path menjadi <prefix/><Artis>/<Album>/<nama>.
func buildUploadKey(prefix, base string, tags Tags, autoOrganize bool) string {
	var parts []string
	for _, seg := range strings.Split(strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/"), "/") {
		if s := sanitizePathSegment(seg); s != "" {
			parts = append(parts, s)
		}
	}
	if autoOrganize {
		artist := sanitizePathSegment(tags.AlbumArtist)
		if artist == "" {
			artist = sanitizePathSegment(tags.Artist)
		}
		album := sanitizePathSegment(tags.Album)
		if artist != "" {
			parts = append(parts, artist)
			if album != "" {
				parts = append(parts, album)
			}
		}
	}
	parts = append(parts, base)
	return path.Clean(strings.Join(parts, "/"))
}

// sanitizePathSegment membersihkan satu segmen nama folder/berkas agar aman
// sebagai key S3/R2 (bebas slash, traversal '..', karakter kontrol, dan tanda
// ilegal lintas sistem operasi).
func sanitizePathSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	runes := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			r = '-'
		}
		if r == ' ' || r == '\t' {
			if lastSpace {
				continue
			}
			lastSpace = true
			r = ' '
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
		runes++
		if runes >= 120 {
			break
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" || out == "." || out == ".." || strings.Contains(out, "..") {
		return ""
	}
	return out
}

// OrganizeMove adalah satu rencana pemindahan objek R2 agar rapi ke struktur
// folder <Artis>/<Album>/<berkas>.
type OrganizeMove struct {
	TrackID string
	Title   string
	Artist  string
	Album   string
	From    string
	To      string
	Size    int64
}

// OrganizePlan memeriksa semua track terindeks (opsional dibatasi prefix) dan
// mengembalikan daftar track yang key R2-nya belum mengikuti struktur
// <prefix/><Artis>/<Album>/<nama>. Bentrokan nama tujuan otomatis dilewati
// supaya tidak ada berkas yang tertimpa.
func OrganizePlan(db *sql.DB, prefix string) (moves []OrganizeMove, total int, alreadyOK int, err error) {
	tracks, err := store.ListAllTracks(db)
	if err != nil {
		return nil, 0, 0, err
	}
	cleanPrefix := strings.TrimPrefix(strings.TrimSpace(prefix), "/")
	if cleanPrefix != "" && !strings.HasSuffix(cleanPrefix, "/") {
		cleanPrefix += "/"
	}

	reserved := make(map[string]string, len(tracks))
	for _, t := range tracks {
		reserved[t.Path] = t.ID
	}

	for _, t := range tracks {
		if cleanPrefix != "" && !strings.HasPrefix(t.Path, cleanPrefix) {
			continue
		}
		total++
		base := sanitizePathSegment(path.Base(t.Path))
		if base == "" {
			alreadyOK++
			continue
		}
		artist := sanitizePathSegment(t.AlbumArtist)
		if artist == "" {
			artist = sanitizePathSegment(t.Artist)
		}
		if artist == "" || strings.EqualFold(artist, "Unknown Artist") {
			alreadyOK++
			continue
		}
		target := buildUploadKey(cleanPrefix, base, Tags{
			Artist:      t.Artist,
			AlbumArtist: t.AlbumArtist,
			Album:       t.Album,
		}, true)
		if target == "" || target == t.Path {
			alreadyOK++
			continue
		}
		if owner, taken := reserved[target]; taken && owner != t.ID {
			continue
		}
		reserved[target] = t.ID
		moves = append(moves, OrganizeMove{
			TrackID: t.ID,
			Title:   t.Title,
			Artist:  t.Artist,
			Album:   t.Album,
			From:    t.Path,
			To:      target,
			Size:    t.SizeBytes,
		})
	}
	return moves, total, alreadyOK, nil
}

// MoveTrackObject memindahkan satu objek R2 sisi server (CopyObject → update
// tracks.path di SQLite → hapus objek lama di R2). Tidak ada byte audio yang
// diunduh lewat VPS dan ID track tetap sama.
func MoveTrackObject(ctx context.Context, db *sql.DB, st storage.Store, m OrganizeMove) error {
	if db == nil || st == nil {
		return errors.New("library: auto-sync: db atau storage nil")
	}
	if m.From == "" || m.To == "" || m.From == m.To {
		return nil
	}
	copier, ok := st.(storage.Copier)
	if !ok {
		return errors.New("library: auto-sync: storage tidak mendukung salin objek sisi server")
	}
	deleter, ok := st.(storage.Deleter)
	if !ok {
		return errors.New("library: auto-sync: storage tidak mendukung hapus objek")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	copiedHere := false
	if existingSize, err := st.Head(ctx, m.To); err == nil {
		if m.Size > 0 && existingSize != m.Size {
			return fmt.Errorf("tujuan %s sudah ada dengan ukuran berbeda (%d vs %d)", m.To, existingSize, m.Size)
		}
	} else if errors.Is(err, storage.ErrNotExist) {
		if err := copier.Copy(ctx, m.From, m.To); err != nil {
			return fmt.Errorf("salin R2 %s -> %s: %w", m.From, m.To, err)
		}
		copiedHere = true
	} else {
		return fmt.Errorf("periksa tujuan R2 %s: %w", m.To, err)
	}

	if err := store.RenameTrackPath(db, m.TrackID, m.To); err != nil {
		if copiedHere {
			_ = deleter.Delete(context.Background(), m.To)
		}
		return err
	}
	if err := deleter.Delete(ctx, m.From); err != nil {
		return fmt.Errorf("hapus asal R2 %s (katalog sudah menunjuk tujuan): %w", m.From, err)
	}
	return nil
}

// ctxReader memeriksa pembatalan konteks sebelum tiap Read agar io.Copy
// langsung berhenti saat job dibatalkan pengguna.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// progressWriter melaporkan jumlah byte yang sudah diunduh dengan jeda
// minimum 64 KiB supaya callback tidak membanjiri lock.
type progressWriter struct {
	written      int64
	lastReported int64
	total        int64
	onProgress   func(done, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n := len(b)
	p.written += int64(n)
	if p.written-p.lastReported >= 64<<10 || (p.total > 0 && p.written >= p.total) {
		p.lastReported = p.written
		p.onProgress(p.written, p.total)
	}
	return n, nil
}

// readOne membaca tag + hash satu berkas dan menyusun baris track beserta
// sampul yang sudah dinormalisasi (bila ada). Ukuran dan hash dihitung
// streaming; berkas tidak pernah dimuat ke RAM.
func readOne(fullPath, key string) (store.Track, *store.Cover, bool, error) {
	f, err := os.Open(fullPath)
	if err != nil {
		return store.Track{}, nil, false, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return store.Track{}, nil, false, err
	}
	tags, err := ReadTags(f, st.Size())
	if err != nil {
		return store.Track{}, nil, false, err
	}
	if !tags.LyricsSynced {
		if lrcText, lrcSynced, ok := ReadSidecarLRC(fullPath); ok {
			if lrcSynced || tags.Lyrics == "" {
				tags.Lyrics, tags.LyricsSynced = lrcText, lrcSynced
			}
		}
	}

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return store.Track{}, nil, false, fmt.Errorf("hash isi: %w", err)
	}

	track := trackFromTags(fullPath, key, st.Size(), tags, hex.EncodeToString(h.Sum(nil)))
	var coverPtr *store.Cover
	if len(tags.CoverData) > 0 {
		if cover, ok := normalizeCover(tags.CoverData); ok {
			track.CoverHash = cover.Hash
			coverPtr = &cover
		}
	}
	// "Tanpa tag" berarti tag yang benar-benar dibutuhkan katalog tidak ada;
	// judul dari nama berkas adalah cadangan, bukan metadata.
	tagged := tags.Title != "" && tags.Artist != ""
	return track, coverPtr, tagged, nil
}

// trackFromTags menyusun baris tracks dari hasil parser. nameForTitle dipakai
// sebagai cadangan judul/artis saat tag tidak lengkap: path lokal untuk importer
// disk, key objek untuk indeks R2 (keduanya berakhir di nama berkas yang sama).
func trackFromTags(nameForTitle, key string, size int64, tags Tags, hash string) store.Track {
	title := tags.Title
	if title == "" {
		title = titleFromName(nameForTitle)
	}
	artist := tags.Artist
	if artist == "" {
		artist = artistFromDir(key)
	}

	bitrate := int64(0)
	if tags.DurationMS > 0 {
		bitrate = size * 8 * 1000 / tags.DurationMS
	}

	return store.Track{
		Path:         key,
		Title:        title,
		Artist:       artist,
		Album:        tags.Album,
		AlbumArtist:  primaryAlbumArtist(artist, tags.AlbumArtist, title),
		TrackNo:      tags.TrackNo,
		DiscNo:       tags.DiscNo,
		Year:         tags.Year,
		DurationMS:   tags.DurationMS,
		Codec:        tags.Codec,
		SampleRate:   tags.SampleRate,
		BitDepth:     tags.BitDepth,
		Channels:     tags.Channels,
		Bitrate:      bitrate,
		SizeBytes:    size,
		ContentHash:  hash,
		ISRC:         tags.ISRC,
		LyricsText:   tags.Lyrics,
		LyricsSynced: tags.LyricsSynced,
	}
}

// primaryAlbumArtist preserves explicit album_artist unless it merely mirrors
// a collaboration artist string, in which case the lead artist is extracted.
func primaryAlbumArtist(artist, albumArtist, title string) string {
	aa := strings.TrimSpace(albumArtist)
	ar := strings.TrimSpace(artist)
	if aa != "" && !strings.EqualFold(aa, ar) {
		return aa
	}
	if lead := collabPrimaryArtist(ar, title); lead != "" {
		return lead
	}
	return aa
}

func collabPrimaryArtist(artist, title string) string {
	lowerArtist := strings.ToLower(artist)
	for _, sep := range []string{" feat. ", " feat ", " ft. ", " ft ", " featuring "} {
		if idx := strings.Index(lowerArtist, sep); idx > 0 {
			if lead := strings.TrimSpace(artist[:idx]); lead != "" {
				return lead
			}
		}
	}
	// Only split comma/semicolon lists when title names a featured guest so bands like "Tyler, The Creator" stay intact.
	lowerTitle := strings.ToLower(title)
	featPart := ""
	for _, marker := range []string{"feat. ", "feat ", "ft. ", "ft ", "featuring ", "with "} {
		if idx := strings.Index(lowerTitle, marker); idx >= 0 {
			featPart = strings.TrimRight(lowerTitle[idx+len(marker):], ")] ")
			break
		}
	}
	if featPart == "" {
		return ""
	}
	for _, sep := range []string{", ", "; "} {
		if !strings.Contains(artist, sep) {
			continue
		}
		parts := strings.Split(artist, sep)
		lead := strings.TrimSpace(parts[0])
		if lead == "" {
			continue
		}
		for _, guest := range parts[1:] {
			g := strings.ToLower(strings.TrimSpace(guest))
			if g != "" && strings.Contains(featPart, g) {
				return lead
			}
		}
	}
	return ""
}

// titleFromName memakai nama berkas tanpa ekstensi, membuang nomor track di
// depan ("02 - Kelana" → "Kelana") supaya hasilnya tidak "02 - Kelana".
func titleFromName(fullPath string) string {
	base := strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath))
	base = strings.TrimSpace(base)
	// Pola umum: "02 - Judul", "02. Judul", "02 Judul".
	if len(base) > 3 {
		i := 0
		for i < len(base) && base[i] >= '0' && base[i] <= '9' {
			i++
		}
		if i > 0 && i < 4 {
			rest := strings.TrimLeft(base[i:], " -._")
			if rest != "" {
				// Hanya dipakai bila setelah nomor ada pemisah, supaya judul
				// seperti "1984" tidak dipotong.
				if len(base[i:]) > len(rest) {
					return rest
				}
			}
		}
	}
	return base
}

// artistFromDir memakai nama folder induk sebagai artis cadangan. Bila berkas
// langsung di akar pustaka, tidak ada tebakan yang jujur: "Unknown Artist".
func artistFromDir(key string) string {
	dir := path.Dir(key)
	if dir == "." || dir == "" || dir == "/" {
		return "Unknown Artist"
	}
	return path.Base(dir)
}

// prune menghapus baris yang path-nya tidak lagi terlihat saat penelusuran.
// Dry-run menghitung saja.
func prune(ctx context.Context, db *sql.DB, seen map[string]struct{}, dryRun bool) (int, error) {
	paths, err := store.TrackPaths(db)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if _, ok := seen[p]; ok {
			continue
		}
		n++
		if dryRun {
			continue
		}
		if err := store.DeleteTrackByPath(db, p); err != nil {
			return n, err
		}
	}
	if !dryRun && n > 0 {
		_, _ = store.PruneOrphanCovers(db)
	}
	return n, nil
}
