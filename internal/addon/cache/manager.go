// Package cache menyimpan window blok per track di disk dan menyajikan byte
// range darinya (docs/ARCHITECTURE.md §8.5).
//
// Satu Manager per proses. Setiap track yang diminta menjadi satu Job yang
// hidup selama proses: ia menentukan ukuran lewat upstream, menyusun layout blok
// (blok 0 kecil supaya pemutaran cepat, sisanya 256 KiB), lalu mengisi blok
// sesuai posisi pembaca — bukan menyalin seluruh file. Bitmap blok disimpan
// supaya restart tidak mengulang unduhan.
package cache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/efzynx/bd-addon/internal/config"
	"github.com/efzynx/bd-addon/internal/upstream"
)

// Nilai default mengikuti §4 bila config kosong (mis. di test yang hanya
// mengisi sebagian field).
const (
	defaultFirstKB      = 64
	defaultBlockKB      = 256
	defaultConns        = 6
	defaultAheadSeconds = 45
	defaultAheadMaxMB   = 48
	defaultIdleMS       = 20000
	defaultStallMS      = 15000
	defaultCacheMaxMB   = 2048
	defaultPruneMS      = 60000

	// minAheadBlocks menjaga window tetap berguna walau bitrate sangat tinggi.
	minAheadBlocks = 4
	// fallbackAheadBlocks dipakai sebelum bitrate diketahui (24 blok, §8.5).
	fallbackAheadBlocks = 24
	// warmBlocks adalah jumlah blok yang dipanaskan tanpa pembaca sama sekali.
	warmBlocks = 4
	// pollInterval menentukan seberapa sering pump memeriksa ulang keadaan saat
	// ada pembaca tetapi tidak ada blok yang bisa diambil.
	pollInterval = 100 * time.Millisecond
	// idlePollInterval dipakai saat job menganggur tanpa pembaca.
	idlePollInterval = time.Second
	// maxFetchAttempts adalah batas percobaan satu blok (§8.5).
	maxFetchAttempts = 4
	// fetchBackoff adalah backoff 300 ms × percobaan (§8.5).
	fetchBackoff = 300 * time.Millisecond
	// readWait adalah batas tunggu satu blok oleh pembaca (§8.5).
	readWait = 90 * time.Second
	// probeWait adalah batas Probe menunggu byte pertama (§8.5).
	probeWait = 3 * time.Second
	// totalWait adalah batas menunggu ukuran file.
	totalWait = 15 * time.Second

	audioSuffix = ".audio"
	metaSuffix  = ".blocks.json"
)

// Error yang dikenali handler.
var (
	// ErrClosed: manager sudah ditutup.
	ErrClosed = errors.New("cache: manager ditutup")
	// ErrNotReady: data yang diminta belum tersedia dalam batas waktu.
	ErrNotReady = errors.New("cache: belum siap")
	// ErrTimeout: pembaca menunggu blok terlalu lama (90 detik).
	ErrTimeout = errors.New("cache: menunggu byte timeout")
	// ErrInvalidID: id track kosong.
	ErrInvalidID = errors.New("cache: id track kosong")
)

// Manager adalah pemilik seluruh job dan file cache. Aman dipakai bersamaan.
type Manager struct {
	dir    string
	client *upstream.Client

	firstKB int
	blockKB int
	first   int64
	block   int64

	conns        int
	aheadSeconds int
	aheadMax     int64
	idle         time.Duration
	stall        time.Duration
	cacheMax     int64
	pruneEvery   time.Duration

	now func() time.Time

	mu     sync.Mutex
	jobs   map[string]*Job
	closed bool

	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// New merakit Manager yang membuat klien upstream sendiri.
func New(dir string, cfg *config.Config) *Manager {
	return NewWith(dir, cfg, upstream.New(cfg))
}

// NewWith merakit Manager dengan klien upstream pilihan pemanggil, supaya satu
// Client bisa dipakai bersama handler addon.
func NewWith(dir string, cfg *config.Config, client *upstream.Client) *Manager {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if client == nil {
		client = upstream.New(cfg)
	}
	if strings.TrimSpace(dir) == "" {
		dir = cfg.CacheDir
	}
	if strings.TrimSpace(dir) == "" {
		dir = ".cache"
	}

	m := &Manager{
		dir:          dir,
		client:       client,
		firstKB:      positive(cfg.DownloadFirstKB, defaultFirstKB),
		blockKB:      positive(cfg.DownloadBlockKB, defaultBlockKB),
		conns:        positive(cfg.DownloadConnections, defaultConns),
		aheadSeconds: positive(cfg.DownloadAheadSeconds, defaultAheadSeconds),
		aheadMax:     int64(positive(cfg.DownloadAheadMaxMB, defaultAheadMaxMB)) << 20,
		idle:         time.Duration(positive(cfg.DownloadIdleMS, defaultIdleMS)) * time.Millisecond,
		stall:        time.Duration(positive(cfg.UpstreamStallMS, defaultStallMS)) * time.Millisecond,
		cacheMax:     int64(positive(cfg.CacheMaxMB, defaultCacheMaxMB)) << 20,
		pruneEvery:   time.Duration(positive(cfg.CachePruneMS, defaultPruneMS)) * time.Millisecond,
		now:          time.Now,
		jobs:         make(map[string]*Job),
		done:         make(chan struct{}),
	}
	m.first = int64(m.firstKB) << 10
	m.block = int64(m.blockKB) << 10

	_ = os.MkdirAll(m.dir, 0o750)

	m.wg.Add(1)
	go m.pruneLoop()
	return m
}

// Open mengembalikan job untuk track id, membuatnya bila belum ada. Idempoten:
// pemanggil berulang untuk track yang sama mendapat job yang sama selama
// filenya masih ada.
func (m *Manager) Open(id string) (*Job, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrInvalidID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	if j, ok := m.jobs[id]; ok {
		if j.usable() {
			j.touch()
			return j, nil
		}
		// File hilang di bawah handle terbuka: buang, bangun ulang (§8.5).
		j.stop("file hilang")
		delete(m.jobs, id)
	}
	j := newJob(m, id)
	m.jobs[id] = j
	m.wg.Add(1)
	go j.run()
	return j, nil
}

// Cached melaporkan jumlah track yang punya file audio di disk.
func (m *Manager) Cached() int {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), audioSuffix) {
			n++
		}
	}
	return n
}

// Known mengembalikan probe yang sudah ada untuk id tanpa memulai job. Dipakai
// /search supaya container yang sudah diketahui gratis (§8.2).
func (m *Manager) Known(id string) (ProbeInfo, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return ProbeInfo{}, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.probe == nil {
		return ProbeInfo{}, false
	}
	return *j.probe, true
}

// Close menghentikan prune, membatalkan semua job, dan menunggu goroutine
// selesai. Aman dipanggil lebih dari sekali.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		close(m.done)
		m.mu.Lock()
		m.closed = true
		jobs := make([]*Job, 0, len(m.jobs))
		for _, j := range m.jobs {
			jobs = append(jobs, j)
		}
		m.mu.Unlock()
		for _, j := range jobs {
			j.stop("manager ditutup")
		}
		m.wg.Wait()
	})
}

// pruneLoop menjalankan Prune tiap CACHE_PRUNE_MS (§8.5).
func (m *Manager) pruneLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.pruneEvery)
	defer ticker.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-ticker.C:
			m.Prune()
		}
	}
}

// drop membuang job dari peta dan menghentikannya, hanya bila tidak ada pembaca.
func (m *Manager) drop(id string, j *Job) bool {
	m.mu.Lock()
	if cur, ok := m.jobs[id]; !ok || cur != j {
		m.mu.Unlock()
		return false
	}
	if j.hasReaders() {
		m.mu.Unlock()
		return false
	}
	delete(m.jobs, id)
	m.mu.Unlock()
	j.stop("dibuang dari cache")
	return true
}

// audioPath dan metaPath menyusun nama file satu track.
func (m *Manager) audioPath(id string) string {
	return filepath.Join(m.dir, id+audioSuffix)
}

func (m *Manager) metaPath(id string) string {
	return filepath.Join(m.dir, id+metaSuffix)
}

// positive mengembalikan v bila > 0, selain itu def.
func positive(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// errUpstream membungkus error klien supaya handler tetap bisa memetakan.
func errUpstream(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("cache: %s: %w", what, err)
}
