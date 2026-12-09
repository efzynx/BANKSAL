package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/efzynx/bd-addon/internal/upstream"
)

// block adalah satu potongan file. `have` adalah prefiks yang sudah ditulis ke
// disk (selalu dari start); `done` berarti seluruh potongan sudah ada.
type block struct {
	start    int64
	end      int64
	have     int64
	done     bool
	inflight bool
	demanded bool // ada pembaca yang menunggu blok ini
	failed   string
	retried  bool // pembaca sudah mencoba ulang sekali (§8.5)
}

// readyLocked mengembalikan jumlah byte valid dari awal blok.
func (b *block) readyLocked() int64 {
	if b == nil {
		return 0
	}
	if b.done {
		return b.end - b.start + 1
	}
	return b.have
}

// reader adalah satu pembaca aktif beserta posisi byte terakhirnya.
type reader struct {
	pos int64
}

// Job adalah satu track di cache.
type Job struct {
	m         *Manager
	id        string
	audioPath string
	metaPath  string

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	changed chan struct{}
	closed  bool

	started bool
	err     error
	total   int64
	blocks  []*block
	probe   *ProbeInfo

	file     *os.File
	fetching int
	readers  map[*reader]struct{}
	lastRead time.Time
	lastPos  int64
	lastUsed time.Time

	metaMu   sync.Mutex
	stopOnce sync.Once
}

// newJob menyiapkan job baru; pengunduhan dimulai oleh run.
func newJob(m *Manager, id string) *Job {
	ctx, cancel := context.WithCancel(context.Background())
	now := m.now()
	return &Job{
		m:         m,
		id:        id,
		audioPath: m.audioPath(id),
		metaPath:  m.metaPath(id),
		ctx:       ctx,
		cancel:    cancel,
		changed:   make(chan struct{}),
		readers:   make(map[*reader]struct{}),
		lastRead:  now,
		lastUsed:  now,
	}
}

// ID mengembalikan id track.
func (j *Job) ID() string { return j.id }

// usable melaporkan apakah job ini masih boleh dipakai ulang Open.
func (j *Job) usable() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.err != nil {
		return false
	}
	if !j.started {
		return true
	}
	if _, err := os.Stat(j.audioPath); err != nil {
		return false
	}
	return true
}

// touch menandai job baru saja dipakai (dasar LRU prune).
func (j *Job) touch() {
	j.mu.Lock()
	j.lastUsed = j.m.now()
	j.mu.Unlock()
}

// hasReaders melaporkan apakah ada pembaca aktif.
func (j *Job) hasReaders() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.readers) > 0
}

// idleForEviction melaporkan apakah job boleh dihapus prune: tidak ada pembaca
// dan tidak sedang mengambil byte.
func (j *Job) idleForEviction() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.readers) == 0 && j.fetching == 0
}

// lastUsedAt adalah waktu pakai terakhir (LRU).
func (j *Job) lastUsedAt() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.lastUsed
}

// stop menghentikan job: goroutine berhenti, handle ditutup, pembaca bangun.
func (j *Job) stop(reason string) {
	j.stopOnce.Do(func() {
		j.cancel()
		j.mu.Lock()
		j.closed = true
		f := j.file
		j.file = nil
		j.broadcastLocked()
		j.mu.Unlock()
		if f != nil {
			f.Close()
		}
	})
}

// broadcastLocked membangunkan semua penunggu. Pemanggil harus memegang mu.
func (j *Job) broadcastLocked() {
	close(j.changed)
	j.changed = make(chan struct{})
}

// run menyiapkan layout lalu menjalankan pump sampai job berhenti.
func (j *Job) run() {
	defer j.m.wg.Done()
	if err := j.setup(); err != nil {
		j.fail(err)
		return
	}
	j.pump()
}

// fail menandai job gagal permanen (ukuran tidak bisa ditentukan, 404, dst).
func (j *Job) fail(err error) {
	j.mu.Lock()
	if j.err == nil {
		j.err = err
	}
	j.broadcastLocked()
	j.mu.Unlock()
}

// layout menyusun blok: blok 0 = DOWNLOAD_FIRST_KB, sisanya DOWNLOAD_BLOCK_KB.
func (j *Job) layout(total int64) []*block {
	first := j.m.first
	if first > total {
		first = total
	}
	out := []*block{{start: 0, end: first - 1}}
	for s := first; s < total; s += j.m.block {
		end := s + j.m.block
		if end > total {
			end = total
		}
		out = append(out, &block{start: s, end: end - 1})
	}
	return out
}

// setup menentukan ukuran, menyiapkan file sparse, dan memuat bitmap lama.
func (j *Job) setup() error {
	if err := os.MkdirAll(j.m.dir, 0o750); err != nil {
		return fmt.Errorf("cache: siapkan direktori: %w", err)
	}
	total, err := j.m.client.TrackSize(j.ctx, j.id)
	if err != nil {
		return errUpstream("ukuran "+j.id, err)
	}
	if total <= 0 {
		return fmt.Errorf("cache: ukuran %s tidak diketahui: %w", j.id, upstream.ErrUpstream)
	}

	blocks := j.layout(total)
	done, layoutOK := j.readBitmap(total)

	f, err := os.OpenFile(j.audioPath, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("cache: buka %s: %w", j.audioPath, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return fmt.Errorf("cache: stat %s: %w", j.audioPath, err)
	}
	// File tanpa bitmap (atau bitmap dengan layout lain) tidak bisa dipercaya:
	// hole sparse terbaca sebagai nol, jadi isi lama dibuang, bukan dipakai.
	if !layoutOK || st.Size() != total {
		if err := f.Truncate(0); err != nil {
			f.Close()
			return fmt.Errorf("cache: truncate %s: %w", j.audioPath, err)
		}
		if err := f.Truncate(total); err != nil {
			f.Close()
			return fmt.Errorf("cache: sparse %s: %w", j.audioPath, err)
		}
		_ = os.Remove(j.metaPath)
		done = nil
	}

	if done != nil {
		for i, b := range blocks {
			if i < len(done) && done[i] {
				b.done = true
				b.have = b.end - b.start + 1
			}
		}
	}

	j.mu.Lock()
	j.total = total
	j.blocks = blocks
	j.file = f
	j.started = true
	j.broadcastLocked()
	j.mu.Unlock()
	return nil
}

// pump mengambil blok-blok yang layak diambil, sebanyak DOWNLOAD_CONNECTIONS,
// dan berhenti mengambil saat tidak ada pembaca lebih dari DOWNLOAD_IDLE_MS.
func (j *Job) pump() {
	for {
		select {
		case <-j.ctx.Done():
			return
		default:
		}

		j.mu.Lock()
		if j.closed {
			j.mu.Unlock()
			return
		}
		remaining := 0
		for _, b := range j.blocks {
			if !b.done {
				remaining++
			}
		}
		if remaining == 0 {
			j.mu.Unlock()
			// Semua blok ada (mis. dari bitmap): tidak ada yang perlu diambil.
			j.saveBitmap()
			return
		}

		idle := len(j.readers) == 0 && j.m.now().Sub(j.lastRead) > j.m.idle
		budget := j.m.conns - j.fetching
		var picks []int
		if !idle {
			picks = j.pickLocked(budget)
			for _, idx := range picks {
				j.blocks[idx].inflight = true
				j.fetching++
			}
		}
		wait := pollInterval
		if idle {
			wait = idlePollInterval
		}
		ch := j.changed
		j.mu.Unlock()

		for _, idx := range picks {
			j.m.wg.Add(1)
			go j.fetchBlock(idx)
		}
		if len(picks) > 0 {
			continue
		}

		timer := time.NewTimer(wait)
		select {
		case <-ch:
		case <-timer.C:
		case <-j.ctx.Done():
			timer.Stop()
			return
		}
		timer.Stop()
	}
}

// pickLocked memilih blok berikutnya: blok yang ditunggu pembaca dulu (terdekat
// dulu), lalu window run-ahead dari posisi pembaca paling belakang.
func (j *Job) pickLocked(budget int) []int {
	if budget <= 0 || len(j.blocks) == 0 {
		return nil
	}
	picked := make([]int, 0, budget)
	taken := make(map[int]struct{}, budget)
	add := func(i int) bool {
		if i < 0 || i >= len(j.blocks) {
			return false
		}
		if _, ok := taken[i]; ok {
			return false
		}
		b := j.blocks[i]
		if b.done || b.inflight || b.failed != "" {
			return false
		}
		taken[i] = struct{}{}
		picked = append(picked, i)
		return true
	}

	if len(j.readers) > 0 {
		type cand struct {
			idx  int
			dist int64
		}
		cands := make([]cand, 0, len(j.blocks))
		for i, b := range j.blocks {
			if b.done || b.inflight || b.failed != "" || !b.demanded {
				continue
			}
			d := int64(math.MaxInt64)
			for r := range j.readers {
				if r.pos >= b.start && r.pos <= b.end {
					d = 0
					break
				}
				x := b.start - r.pos
				if x < 0 {
					x = -x
				}
				if x < d {
					d = x
				}
			}
			cands = append(cands, cand{idx: i, dist: d})
		}
		sort.Slice(cands, func(a, b int) bool { return cands[a].dist < cands[b].dist })
		for _, c := range cands {
			if len(picked) >= budget {
				break
			}
			add(c.idx)
		}
	}
	if len(picked) >= budget {
		return picked
	}

	from, limit := j.windowLocked()
	for i := from; i < len(j.blocks) && i < from+limit; i++ {
		if len(picked) >= budget {
			break
		}
		add(i)
	}
	return picked
}

// windowLocked mengembalikan blok awal dan jumlah blok window run-ahead.
//
// Tanpa pembaca ini spekulasi, jadi hanya kepala track yang dipanaskan: /stream
// memanggil Open sebelum pemutar meminta byte pertama, dan menarik seluruh track
// yang mungkin tidak diputar justru yang ingin dihindari.
func (j *Job) windowLocked() (from, limit int) {
	limit = j.aheadBlocksLocked()
	if len(j.readers) == 0 {
		if limit > warmBlocks {
			limit = warmBlocks
		}
		return 0, limit
	}

	minPos := int64(math.MaxInt64)
	maxPos := int64(-1)
	for r := range j.readers {
		if r.pos < minPos {
			minPos = r.pos
		}
		if r.pos > maxPos {
			maxPos = r.pos
		}
	}
	if minPos == math.MaxInt64 {
		minPos = 0
	}
	from = j.blockAtLocked(minPos)
	if from < 0 {
		from = 0
	}
	// Window harus setidaknya mencakup blok yang sedang dibaca pembaca terjauh.
	if maxPos >= 0 {
		if last := j.blockAtLocked(maxPos); last >= from {
			if need := last - from + 1; need > limit {
				limit = need
			}
		}
	}
	return from, limit
}

// aheadBlocksLocked mengubah DOWNLOAD_AHEAD_SECONDS × bitrate/8 menjadi jumlah
// blok, dibatasi DOWNLOAD_AHEAD_MAX_MB; tanpa bitrate dipakai 24 blok (§8.5).
func (j *Job) aheadBlocksLocked() int {
	maxBlocks := int(j.m.aheadMax / j.m.block)
	if maxBlocks < minAheadBlocks {
		maxBlocks = minAheadBlocks
	}
	n := fallbackAheadBlocks
	if j.probe != nil && j.probe.Bitrate > 0 {
		bytesPerSec := float64(j.probe.Bitrate) / 8
		n = int(math.Ceil(bytesPerSec * float64(j.m.aheadSeconds) / float64(j.m.block)))
	}
	if n < minAheadBlocks {
		n = minAheadBlocks
	}
	if n > maxBlocks {
		n = maxBlocks
	}
	return n
}

// blockAtLocked mengembalikan indeks blok yang memuat pos, -1 bila di luar.
func (j *Job) blockAtLocked(pos int64) int {
	lo, hi := 0, len(j.blocks)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		b := j.blocks[mid]
		switch {
		case pos < b.start:
			hi = mid - 1
		case pos > b.end:
			lo = mid + 1
		default:
			return mid
		}
	}
	return -1
}

// setPosLocked mencatat posisi pembaca (dasar prioritas + window).
func (j *Job) setPosLocked(r *reader, pos int64) {
	if r == nil {
		return
	}
	if _, ok := j.readers[r]; ok {
		r.pos = pos
	}
	if pos > j.lastPos {
		j.lastPos = pos
	}
	j.lastRead = j.m.now()
	j.lastUsed = j.lastRead
}

// addReader mendaftarkan satu pembaca pada posisi awal.
func (j *Job) addReader(pos int64) *reader {
	r := &reader{pos: pos}
	j.mu.Lock()
	j.readers[r] = struct{}{}
	j.setPosLocked(r, pos)
	j.broadcastLocked()
	j.mu.Unlock()
	return r
}

// removeReader melepas pembaca dan menyegarkan mtime file (dasar LRU).
func (j *Job) removeReader(r *reader) {
	j.mu.Lock()
	delete(j.readers, r)
	j.lastRead = j.m.now()
	j.lastUsed = j.lastRead
	j.mu.Unlock()
	now := j.m.now()
	_ = os.Chtimes(j.audioPath, now, now)
}

// Total menunggu ukuran file diketahui (maks 15 detik atau ctx).
func (j *Job) Total(ctx context.Context) (int64, error) {
	timer := time.NewTimer(totalWait)
	defer timer.Stop()
	for {
		j.mu.Lock()
		if j.total > 0 {
			t := j.total
			j.mu.Unlock()
			return t, nil
		}
		if j.err != nil {
			err := j.err
			j.mu.Unlock()
			return 0, err
		}
		ch := j.changed
		j.mu.Unlock()

		select {
		case <-ch:
		case <-timer.C:
			return 0, ErrNotReady
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-j.ctx.Done():
			j.mu.Lock()
			err := j.err
			closed := j.closed && err == nil
			j.mu.Unlock()
			if err != nil {
				return 0, err
			}
			if closed {
				return 0, ErrClosed
			}
		}
	}
}

// finishBlock menandai blok selesai, menyimpan bitmap, dan menyegarkan probe
// bila blok itu kepala file.
func (j *Job) finishBlock(idx int) {
	j.mu.Lock()
	b := j.blocks[idx]
	b.have = b.end - b.start + 1
	b.done = true
	b.failed = ""
	b.demanded = false
	if idx == 0 {
		if p := j.computeProbeLocked(); p != nil {
			j.probe = p
		}
	}
	j.broadcastLocked()
	j.mu.Unlock()
	j.saveBitmap()
}

// saveBitmap menulis .blocks.json secara atomik (temp + rename).
//
// Snapshot diambil setelah metaMu dipegang: kalau diambil sebelumnya, dua blok
// yang selesai bersamaan bisa menulis snapshot yang lebih tua setelah yang lebih
// baru, dan file bitmap berakhir kurang lengkap.
func (j *Job) saveBitmap() {
	j.metaMu.Lock()
	defer j.metaMu.Unlock()

	j.mu.Lock()
	if j.total <= 0 || len(j.blocks) == 0 {
		j.mu.Unlock()
		return
	}
	done := make([]int, 0, len(j.blocks))
	for i, b := range j.blocks {
		if b.done {
			done = append(done, i)
		}
	}
	payload := bitmapFile{
		Total:   j.total,
		FirstKB: j.m.firstKB,
		BlockKB: j.m.blockKB,
		Done:    done,
	}
	path := j.metaPath
	j.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

// bitmapFile adalah bentuk .blocks.json (§8.5).
type bitmapFile struct {
	Total   int64 `json:"total"`
	FirstKB int   `json:"firstKB"`
	BlockKB int   `json:"blockKB"`
	Done    []int `json:"done"`
}

// readBitmap memuat bitmap lama; hanya dipakai bila layout-nya cocok.
func (j *Job) readBitmap(total int64) ([]bool, bool) {
	data, err := os.ReadFile(j.metaPath)
	if err != nil {
		return nil, false
	}
	var meta bitmapFile
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, false
	}
	if meta.Total != total || meta.FirstKB != j.m.firstKB || meta.BlockKB != j.m.blockKB {
		return nil, false
	}
	n := len(j.layout(total))
	done := make([]bool, n)
	for _, idx := range meta.Done {
		if idx >= 0 && idx < n {
			done[idx] = true
		}
	}
	return done, true
}

// Stream mengembalikan byte [start, end] inklusif dari cache. Pembaca menunggu
// blok yang belum ada (maks 90 detik); ctx membatalkan saat klien memutus.
func (j *Job) Stream(ctx context.Context, start, end int64) io.ReadCloser {
	pr, pw := io.Pipe()
	r := j.addReader(start)
	s := &stream{pr: pr, job: j, token: r}
	go func() {
		err := j.copyRange(ctx, pw, r, start, end)
		pw.CloseWithError(err)
	}()
	return s
}

// stream adalah ReadCloser yang melepas pembaca saat ditutup.
type stream struct {
	pr    *io.PipeReader
	job   *Job
	token *reader
	once  sync.Once
}

func (s *stream) Read(p []byte) (int, error) { return s.pr.Read(p) }

// Close menghentikan pembacaan dan melepas slot pembaca.
func (s *stream) Close() error {
	var err error
	s.once.Do(func() {
		err = s.pr.Close()
		s.job.removeReader(s.token)
	})
	return err
}

// copyRange menulis byte [start, end] ke w, menunggu blok yang belum ada.
func (j *Job) copyRange(ctx context.Context, w io.Writer, r *reader, start, end int64) error {
	if end < start {
		return nil
	}
	buf := make([]byte, 32*1024)
	pos := start
	for pos <= end {
		if err := ctx.Err(); err != nil {
			return err
		}

		j.mu.Lock()
		if j.closed {
			j.mu.Unlock()
			return ErrClosed
		}
		if !j.started && j.err == nil {
			ch := j.changed
			j.mu.Unlock()
			if err := j.await(ctx, ch, totalWait); err != nil {
				return err
			}
			continue
		}
		if j.err != nil {
			err := j.err
			j.mu.Unlock()
			return err
		}
		j.setPosLocked(r, pos)
		idx := j.blockAtLocked(pos)
		if idx < 0 {
			j.mu.Unlock()
			return nil // ujung file sebenarnya
		}
		b := j.blocks[idx]
		ready := b.readyLocked()
		if ready > pos-b.start {
			stop := end
			if last := b.start + ready - 1; last < stop {
				stop = last
			}
			j.mu.Unlock()
			if err := j.emit(w, buf, pos, stop); err != nil {
				return err
			}
			pos = stop + 1
			continue
		}
		if b.failed != "" {
			// Satu percobaan ulang sebelum pembaca menyerah (§8.5).
			if b.retried {
				err := fmt.Errorf("cache: blok %d gagal: %s", idx, b.failed)
				j.mu.Unlock()
				return err
			}
			b.retried = true
			b.failed = ""
			b.demanded = true
			j.broadcastLocked()
			ch := j.changed
			j.mu.Unlock()
			if err := j.await(ctx, ch, readWait); err != nil {
				return err
			}
			continue
		}
		b.demanded = true
		j.broadcastLocked()
		ch := j.changed
		j.mu.Unlock()
		if err := j.await(ctx, ch, readWait); err != nil {
			return err
		}
	}
	return nil
}

// emit menyalin byte [pos, stop] dari file ke w.
func (j *Job) emit(w io.Writer, buf []byte, pos, stop int64) error {
	for pos <= stop {
		n := int64(len(buf))
		if rem := stop - pos + 1; rem < n {
			n = rem
		}
		got, err := j.readAt(buf[:n], pos)
		if err != nil {
			return err
		}
		if got <= 0 {
			return io.ErrUnexpectedEOF
		}
		if _, err := w.Write(buf[:got]); err != nil {
			return err
		}
		pos += int64(got)
	}
	return nil
}

// readAt membaca dari file job tanpa memegang lock.
func (j *Job) readAt(p []byte, off int64) (int, error) {
	j.mu.Lock()
	f := j.file
	j.mu.Unlock()
	if f == nil {
		return 0, os.ErrClosed
	}
	n, err := f.ReadAt(p, off)
	if err != nil && err != io.EOF {
		return n, err
	}
	return n, nil
}

// await menunggu satu perubahan keadaan, ctx, atau batas waktu.
func (j *Job) await(ctx context.Context, ch chan struct{}, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return nil
	case <-timer.C:
		return ErrTimeout
	case <-ctx.Done():
		return ctx.Err()
	case <-j.ctx.Done():
		j.mu.Lock()
		err := j.err
		closed := j.closed && err == nil
		j.mu.Unlock()
		if err != nil {
			return err
		}
		if closed {
			return ErrClosed
		}
		return nil
	}
}
