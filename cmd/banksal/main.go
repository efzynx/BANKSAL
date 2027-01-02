// Command banksal adalah satu binary dengan dua listener HTTP:
// konsol (BANKSAL_PORTAL_ADDR) dan addon (BANKSAL_ADDON_ADDR).
//
// Alur boot: config → slog JSON → store + migrasi → dua http.Server →
// graceful shutdown pada SIGINT/SIGTERM.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/efzynx/banksal/internal/addon"
	"github.com/efzynx/banksal/internal/billing"
	"github.com/efzynx/banksal/internal/config"
	"github.com/efzynx/banksal/internal/console"
	"github.com/efzynx/banksal/internal/library"
	"github.com/efzynx/banksal/internal/limits"
	"github.com/efzynx/banksal/internal/storage"
	"github.com/efzynx/banksal/internal/storage/r2"
	"github.com/efzynx/banksal/internal/store"
)

const (
	// readHeaderTimeout membatasi waktu baca header request.
	readHeaderTimeout = 10 * time.Second
	// readTimeout membatasi baca header + body request kecil (audit §4.8).
	readTimeout = 15 * time.Second
	// maxHeaderBytes membatasi ukuran header request (audit §4.8).
	maxHeaderBytes = 1 << 20
	// idleTimeout membatasi koneksi keep-alive yang menganggur.
	idleTimeout = 120 * time.Second
	// shutdownTimeout batas total Shutdown untuk kedua server.
	shutdownTimeout = 15 * time.Second
	// eventRetention adalah umur maksimum baris audit `events`.
	eventRetention = 90 * 24 * time.Hour
	// revokedTokenRetention adalah umur maksimum `api_tokens` yang sudah dicabut.
	revokedTokenRetention = 7 * 24 * time.Hour
	// pruneInterval adalah jeda pemangkasan berkala saat server berjalan lama.
	pruneInterval = 24 * time.Hour
)

func main() {
	// Logger darurat: dipakai sebelum config terbaca (LOG_LEVEL belum diketahui).
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	// Subcommand `import` berjalan sekali lalu keluar; tidak menyalakan listener.
	if len(os.Args) > 1 && os.Args[1] == "import" {
		if err := runImport(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "import gagal: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// Subcommand `backup` membuat snapshot SQLite konsisten (aman saat layanan hidup).
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := runBackup(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "backup gagal: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println(console.Version)
		return
	}

	if err := run(); err != nil {
		slog.Error("berhenti karena error", "error", err.Error())
		os.Exit(1)
	}
}

// runBackup menjalankan `banksal backup --out <berkas.db>`.
func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	out := fs.String("out", "", "berkas tujuan snapshot .db (wajib, belum boleh ada)")
	dbPath := fs.String("db", "", "path database sumber (default: BANKSAL_DB_PATH dari env/.env)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("--out wajib diisi")
	}
	path := *dbPath
	if path == "" {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		path = cfg.DBPath
	}
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.BackupTo(db, *out); err != nil {
		return err
	}
	fmt.Printf("backup tersimpan: %s\n", *out)
	return nil
}

// runImport menjalankan `banksal import --dir <path> [--dry-run] [--prune]`.
//
// Keluaran ringkasan ditulis ke stdout sebagai teks biasa (bukan JSON log),
// karena ini perintah yang dibaca manusia di terminal.
func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	dir := fs.String("dir", "", "akar direktori musik yang diimpor (wajib)")
	dryRun := fs.Bool("dry-run", false, "baca dan laporkan saja, tanpa menulis database")
	prune := fs.Bool("prune", false, "hapus baris yang berkasnya sudah tidak ada")
	upload := fs.Bool("upload", false, "unggah byte ke R2 untuk berkas yang belum ada di bucket")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.Migrate(db); err != nil {
		return err
	}

	opts := library.ImportOptions{Dir: *dir, DryRun: *dryRun, Prune: *prune}
	if *upload {
		if *dryRun {
			return errors.New("--upload tidak bisa digabung dengan --dry-run")
		}
		st, err := buildStorage(cfg)
		if err != nil {
			return err
		}
		if cfg.R2Configured() == false {
			return errors.New("--upload membutuhkan R2_* (mode disk lokal tidak menerima unggahan)")
		}
		opts.Upload, opts.Store = true, st
	}

	stats, err := library.Import(context.Background(), db, opts)
	if err != nil {
		return err
	}

	mode := "impor"
	if *dryRun {
		mode = "dry-run (tidak ada yang ditulis)"
	}
	fmt.Printf("%s: %d berkas dipindai\n", mode, stats.Scanned)
	if *dryRun {
		fmt.Printf("  siap diimpor : %d\n", stats.Ready)
	} else {
		fmt.Printf("  baru         : %d\n", stats.Inserted)
		fmt.Printf("  diperbarui   : %d\n", stats.Updated)
		fmt.Printf("  tetap        : %d\n", stats.Unchanged)
		fmt.Printf("  duplikat     : %d\n", stats.Duplicate)
	}
	fmt.Printf("  tanpa tag    : %d\n", stats.NoTag)
	fmt.Printf("  gagal        : %d\n", stats.Failed)
	if *prune {
		fmt.Printf("  dipangkas    : %d\n", stats.Pruned)
	}
	if *upload {
		fmt.Printf("  diunggah     : %d\n", stats.Uploaded)
		fmt.Printf("  sudah ada    : %d\n", stats.SkippedUpload)
	}
	if len(stats.Errors) > 0 {
		fmt.Println("berkas yang dilewati:")
		for _, e := range stats.Errors {
			fmt.Printf("  - %s\n", e)
		}
		if stats.Failed > len(stats.Errors) {
			fmt.Printf("  … dan %d lainnya\n", stats.Failed-len(stats.Errors))
		}
	}
	if stats.Failed > 0 {
		return fmt.Errorf("%d berkas gagal dibaca", stats.Failed)
	}
	return nil
}

// run menjalankan seluruh siklus hidup aplikasi. Error apa pun = exit 1.
func run() (err error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)
	logger.Info("config dimuat",
		"version", console.Version,
		"portal_addr", cfg.PortalAddr,
		"addon_addr", cfg.AddonAddr,
		"db_path", cfg.DBPath,
		"auth_mode", cfg.AddonAuthMode,
		"log_level", cfg.LogLevel,
	)
	for _, w := range cfg.Warnings {
		logger.Warn("konfigurasi usang", "detail", w)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if err := store.Migrate(db); err != nil {
		return err
	}
	logger.Info("store siap", "db_path", cfg.DBPath, "schema_version", store.SchemaVersion)

	// Transisi satu-kata-sandi → akun: saat tabel users masih kosong, akun
	// owner dibuat dari BANKSAL_ADMIN_PASSWORD supaya instalasi lama tetap bisa
	// masuk. Sesudah itu env tidak pernah menimpa user yang sudah ada.
	createdOwner, err := bootstrapOwner(db, cfg.AdminPassword)
	if err != nil {
		return err
	}
	if createdOwner {
		logger.Info("akun owner awal dibuat dari BANKSAL_ADMIN_PASSWORD", "username", "owner")
	}

	// Retensi audit: tabel events sekarang punya pembaca di Ringkasan, tapi
	// tetap tidak boleh tumbuh selamanya (audit §4.5).
	if n, err := store.PruneEvents(db, time.Now().Add(-eventRetention).Unix()); err != nil {
		logger.Warn("prune events gagal", "error", err.Error())
	} else if n > 0 {
		logger.Info("events lama dipangkas", "rows", n, "retention", eventRetention.String())
	}
	if n, err := store.PruneRevokedAPITokens(db, time.Now().Add(-revokedTokenRetention).Unix()); err != nil {
		logger.Warn("prune api_tokens gagal", "error", err.Error())
	} else if n > 0 {
		logger.Info("api_tokens dicabut lama dipangkas", "rows", n, "retention", revokedTokenRetention.String())
	}

	// Satu objek limits dipakai listener konsol dan addon: dua objek berarti
	// dua counter, dan angka di layar tidak akan cocok dengan penegakan limit.
	settings, err := store.LoadSettings(db, cfg)
	if err != nil {
		return err
	}
	lim := limits.New(db, cfg, settings)
	// Flush terakhir + berhenti flusher harus terjadi sebelum DB ditutup.
	defer lim.Close()

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	// Katalog dari SQLite + byte audio dari storage (Cloudflare R2 atau disk lokal).
	st, err := buildStorage(cfg)
	if err != nil {
		return err
	}
	go func() {
		retryPendingBlobDeletes(baseCtx, db, st, logger)
		ticker := time.NewTicker(pruneInterval)
		defer ticker.Stop()
		for {
			select {
			case <-baseCtx.Done():
				return
			case now := <-ticker.C:
				if n, err := store.PruneRevokedAPITokens(db, now.Add(-revokedTokenRetention).Unix()); err != nil {
					logger.Warn("prune api_tokens berkala gagal", "error", err.Error())
				} else if n > 0 {
					logger.Info("api_tokens dicabut lama dipangkas", "rows", n, "retention", revokedTokenRetention.String())
				}
				retryPendingBlobDeletes(baseCtx, db, st, logger)
			}
		}
	}()
	lib := library.New(db, st)
	logger.Info("pustaka aktif",
		"storage", storageName(cfg),
		"library_dir", cfg.LibraryDir,
		"bucket", cfg.R2Bucket,
		"presign_ttl", cfg.PresignTTLSeconds)

	billSvc := billing.NewService(billing.ServiceConfig{
		DB: db,
		Client: billing.NewClient(billing.ClientConfig{
			APIKey: cfg.MayarAPIKey,
			Env:    cfg.MayarEnv,
		}),
		WebhookSecret:      cfg.MayarWebhookSecret,
		FallbackQRISStatic: cfg.QRISStaticPayload,
	})
	if graced, downgraded, berr := billSvc.RunExpirySweep(); berr != nil {
		logger.Warn("sweep langganan awal gagal", "error", berr.Error())
	} else if graced > 0 || downgraded > 0 {
		logger.Info("sweep langganan awal selesai", "graced", graced, "downgraded", downgraded)
	}
	go func() {
		reconcileTicker := time.NewTicker(30 * time.Second)
		expiryTicker := time.NewTicker(15 * time.Minute)
		defer reconcileTicker.Stop()
		defer expiryTicker.Stop()
		for {
			select {
			case <-baseCtx.Done():
				return
			case <-reconcileTicker.C:
				billSvc.RunReconciler(baseCtx)
			case <-expiryTicker.C:
				if g, d, berr := billSvc.RunExpirySweep(); berr != nil {
					logger.Warn("sweep langganan berkala gagal", "error", berr.Error())
				} else if g > 0 || d > 0 {
					logger.Info("sweep langganan berkala selesai", "graced", g, "downgraded", d)
				}
			}
		}
	}()

	portalHandler := console.NewWithOptions(db, cfg, console.Options{
		Limits:        lim,
		Storage:       st,
		Billing:       billSvc,
		BackgroundCtx: baseCtx,
	})
	addonHandler := addon.NewServerWith(db, cfg, addon.Deps{
		Limits:  lim,
		Version: console.Version,
		Library: lib,
	})
	defer addonHandler.Close()

	portalServer := newServer(cfg.PortalAddr, portalHandler, baseCtx)
	addonServer := newServer(cfg.AddonAddr, addonHandler, baseCtx)

	// Buffer 2 supaya goroutine tidak pernah memblokir saat shutdown.
	serveErr := make(chan error, 2)
	go serve(logger, "console", cfg.PortalAddr, portalServer, serveErr)
	go serve(logger, "addon", cfg.AddonAddr, addonServer, serveErr)

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	exitErr := error(nil)
	select {
	case <-sigCtx.Done():
		logger.Info("sinyal berhenti diterima, menutup server", "timeout", shutdownTimeout.String())
	case e := <-serveErr:
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			logger.Error("listener gagal", "error", e.Error())
			exitErr = e
		}
	}

	// Drain dulu: Shutdown menunggu request aktif selesai (penting untuk stream
	// panjang). Base context TIDAK dibatalkan di sini — pembatalannya terjadi
	// lewat defer setelah drain, supaya request berjalan tidak diputus paksa.
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if serr := shutdownAll(shutdownCtx, portalServer, addonServer); serr != nil && exitErr == nil {
		exitErr = serr
	}
	logger.Info("server berhenti")
	return exitErr
}

// retryPendingBlobDeletes mencoba ulang penghapusan objek Vault utama yang gagal
// saat penghapusan permanen user. Berhenti lebih awal bila konteks dibatalkan.
func retryPendingBlobDeletes(ctx context.Context, db *sql.DB, st storage.Store, logger *slog.Logger) {
	del, ok := st.(storage.Deleter)
	if !ok || db == nil {
		return
	}
	items, err := store.ListPendingBlobDeletes(db, 100)
	if err != nil {
		logger.Warn("baca antrean pending_blob_deletes gagal", "error", err.Error())
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		// Jangan hapus objek yang path-nya sedang dipakai ulang oleh track aktif.
		if inUse, ierr := store.TrackPathInUse(db, item.Path); ierr != nil {
			logger.Warn("cek pemakaian path pending_blob_deletes gagal", "path", item.Path, "error", ierr.Error())
			continue
		} else if inUse {
			logger.Info("batalkan hapus blob vault karena path dipakai track aktif", "path", item.Path)
			_ = store.DeletePendingBlobDelete(db, item.ID)
			continue
		}
		delCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		derr := del.Delete(delCtx, item.Path)
		cancel()
		if derr != nil {
			if item.Attempts+1 >= 10 {
				logger.Error("retry hapus blob vault gagal berulang", "path", item.Path, "attempts", item.Attempts+1, "error", derr.Error())
			} else {
				logger.Warn("retry hapus blob vault gagal", "path", item.Path, "attempts", item.Attempts+1, "error", derr.Error())
			}
			_ = store.TouchPendingBlobDeleteError(db, item.ID, derr.Error())
			continue
		}
		if cerr := store.DeletePendingBlobDelete(db, item.ID); cerr != nil {
			logger.Warn("hapus baris pending_blob_deletes gagal", "id", item.ID, "error", cerr.Error())
		}
	}
}

// buildStorage memilih tempat byte audio: R2 bila kredensialnya lengkap,
// selain itu disk lokal. Gagal boot bila kredensial R2 setengah jadi.
func buildStorage(cfg *config.Config) (storage.Store, error) {
	if !cfg.R2Configured() {
		if cfg.R2AnySet() {
			return nil, errors.New("R2 tidak lengkap; isi semua R2_* atau kosongkan semuanya")
		}
		return storage.NewLocal(cfg.LibraryDir), nil
	}
	return r2.New(r2.Config{
		AccountID: cfg.R2AccountID,
		AccessKey: cfg.R2AccessKeyID,
		SecretKey: cfg.R2SecretAccessKey,
		Bucket:    cfg.R2Bucket,
		Endpoint:  cfg.R2Endpoint,
		Prefix:    cfg.R2Prefix,
	})
}

// storageName dipakai log boot: satu kata yang menjawab "byte dari mana".
func storageName(cfg *config.Config) string {
	if cfg.R2Configured() {
		return "r2"
	}
	return "disk"
}

// newServer menyiapkan http.Server dengan timeout yang disepakati.
// WriteTimeout sengaja 0: /media melakukan streaming byte range panjang.
func newServer(addr string, handler http.Handler, baseCtx context.Context) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// WriteTimeout 0 eksplisit: /media melakukan streaming byte range panjang.
		WriteTimeout: 0,
		IdleTimeout:  idleTimeout,
		BaseContext:  func(net.Listener) context.Context { return baseCtx },
	}
}

// serve menjalankan satu listener dan melaporkan error-nya ke ch.
func serve(logger *slog.Logger, name, addr string, srv *http.Server, ch chan<- error) {
	logger.Info("listening", "listener", name, "addr", addr)
	err := srv.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		ch <- err
		return
	}
	ch <- nil
}

// shutdownAll menutup semua server bersamaan dalam satu deadline.
func shutdownAll(ctx context.Context, servers ...*http.Server) error {
	var wg sync.WaitGroup
	errs := make([]error, len(servers))
	for i, srv := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = srv.Shutdown(ctx)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// logLevel memetakan LOG_LEVEL ke slog.Level (sudah divalidasi config.Load).
func logLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
