package cache

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/efzynx/bd-addon/internal/config"
	"github.com/efzynx/bd-addon/internal/upstream"
)

const testSize = 300 << 10

// fakeUpstream melayani Range untuk satu track 300 KiB deterministik dan bisa
// disetel gagal.
type fakeUpstream struct {
	srv  *httptest.Server
	data []byte

	mu         sync.Mutex
	mode       string
	blockHits  int // permintaan badan (Range selain 0-0)
	sizeHits   int // permintaan ukuran (Range 0-0)
	ranges     []string
	truncated  bool
	failOnOnce int
}

func newFakeUpstream(t *testing.T, n int) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{data: fakeAudio(n)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeUpstream) setMode(m string) {
	f.mu.Lock()
	f.mode = m
	f.mu.Unlock()
}

func (f *fakeUpstream) counts() (block, size int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.blockHits, f.sizeHits
}

func (f *fakeUpstream) resetCounts() {
	f.mu.Lock()
	f.blockHits, f.sizeHits = 0, 0
	f.ranges = nil
	f.mu.Unlock()
}

func (f *fakeUpstream) recordedRanges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.ranges))
	copy(out, f.ranges)
	return out
}

func (f *fakeUpstream) handle(w http.ResponseWriter, r *http.Request) {
	rh := r.Header.Get("Range")

	f.mu.Lock()
	mode := f.mode
	if rh == "bytes=0-0" {
		f.sizeHits++
	} else {
		f.blockHits++
		if rh != "" {
			f.ranges = append(f.ranges, rh)
		}
	}
	truncate := mode == "truncate" && !f.truncated
	if truncate {
		f.truncated = true
	}
	f.mu.Unlock()

	switch mode {
	case "404":
		http.Error(w, "gone", http.StatusNotFound)
		return
	case "429":
		w.Header().Set("Retry-After", "3")
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	case "502":
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	case "stall":
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(f.data)))
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusPartialContent)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}

	total := int64(len(f.data))
	if rh == "" {
		w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(f.data)
		return
	}

	spec := strings.TrimPrefix(rh, "bytes=")
	first, last, _ := strings.Cut(spec, "-")
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	end := total - 1
	if last != "" {
		if v, err := strconv.ParseInt(last, 10, 64); err == nil {
			end = v
		}
	}
	if start >= total || end < start {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if end >= total {
		end = total - 1
	}
	body := f.data[start : end+1]
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusPartialContent)
	if truncate {
		// Separuh badan lalu tutup koneksi: klien melihat unexpected EOF dan
		// harus melanjutkan dari byte terakhir.
		_, _ = w.Write(body[:len(body)/2])
		return
	}
	_, _ = w.Write(body)
}

// fakeAudio membuat 300 KiB deterministik dengan header FLAC sah (24 bit,
// 96 kHz, stereo) supaya probe punya sesuatu untuk dibaca.
func fakeAudio(n int) []byte {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = byte(i*7 + 13)
	}
	copy(buf[0:4], "fLaC")
	buf[4], buf[5], buf[6], buf[7] = 0x80, 0x00, 0x00, 0x22
	for i := 8; i < 42; i++ {
		buf[i] = 0
	}
	const rate, channels, bits = 96000, 2, 24
	samples := uint64(n) / uint64(rate*channels*(bits/8)) * uint64(rate)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(bits-1)<<36 | (samples & ((1 << 36) - 1))
	binary.BigEndian.PutUint64(buf[18:26], packed)
	return buf
}

// testConfig memberi layout blok kecil supaya test cepat: blok 0 = 8 KiB,
// sisanya 32 KiB.
func testConfig(base string) *config.Config {
	return &config.Config{
		CatalogBase:          base,
		StreamBase:           []string{base},
		DownloadConnections:  3,
		DownloadBlockKB:      32,
		DownloadFirstKB:      8,
		DownloadAheadSeconds: 45,
		DownloadAheadMaxMB:   48,
		DownloadIdleMS:       500,
		UpstreamStallMS:      2000,
		CacheMaxMB:           64,
		CachePruneMS:         60000,
	}
}

// newTestManager merakit Manager di direktori sementara.
func newTestManager(t *testing.T, base string) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m := New(dir, testConfig(base))
	t.Cleanup(m.Close)
	return m, dir
}

// readRange membaca [start, end] dari job sampai habis.
func readRange(t *testing.T, job *Job, start, end int64) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body := job.Stream(ctx, start, end)
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("baca [%d,%d]: %v", start, end, err)
	}
	return data
}

// waitBitmap menunggu .blocks.json memuat seluruh blok.
func waitBitmap(t *testing.T, path string, want int) bitmapFile {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last bitmapFile
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := json.Unmarshal(data, &last); err == nil && len(last.Done) == want {
				return last
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("bitmap %s tidak lengkap: %+v", path, last)
	return last
}

func TestReadFullWritesBitmap(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	m, dir := newTestManager(t, f.srv.URL)

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}
	if total != testSize {
		t.Fatalf("total = %d, mau %d", total, testSize)
	}

	got := readRange(t, job, 0, total-1)
	if !bytes.Equal(got, f.data) {
		t.Fatalf("isi cache berbeda dari upstream (%d vs %d byte)", len(got), len(f.data))
	}

	// Layout: blok 0 = 8 KiB, sisanya 32 KiB.
	wantBlocks := 1 + (testSize-8<<10+32<<10-1)/(32<<10)
	meta := waitBitmap(t, filepath.Join(dir, "tr-1.blocks.json"), wantBlocks)
	if meta.Total != testSize {
		t.Fatalf("bitmap total = %d, mau %d", meta.Total, testSize)
	}
	if meta.FirstKB != 8 || meta.BlockKB != 32 {
		t.Fatalf("bitmap layout = %d/%d, mau 8/32", meta.FirstKB, meta.BlockKB)
	}
	seen := make(map[int]bool, len(meta.Done))
	for _, idx := range meta.Done {
		seen[idx] = true
	}
	for i := 0; i < wantBlocks; i++ {
		if !seen[i] {
			t.Fatalf("blok %d tidak tercatat di bitmap: %+v", i, meta.Done)
		}
	}
}

func TestProbeReadsFlacStreamInfo(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	m, _ := newTestManager(t, f.srv.URL)

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	info, err := job.Probe(ctx)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Codec != "flac" || info.Container != "flac" || info.Mime != "audio/flac" {
		t.Fatalf("probe = %+v, mau flac/audio/flac", info)
	}
	if info.SampleRate != 96000 || info.BitDepth != 24 || info.Channels != 2 {
		t.Fatalf("STREAMINFO = %d/%d/%d", info.SampleRate, info.BitDepth, info.Channels)
	}
	if info.Bitrate != 4608000 {
		t.Fatalf("bitrate = %d, mau 4608000", info.Bitrate)
	}
	if info.Total != testSize {
		t.Fatalf("total = %d, mau %d", info.Total, testSize)
	}
}

func TestSecondReadDoesNotHitUpstream(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	m, _ := newTestManager(t, f.srv.URL)

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}
	if got := readRange(t, job, 0, total-1); !bytes.Equal(got, f.data) {
		t.Fatal("pembacaan pertama tidak identik")
	}
	waitBitmap(t, m.metaPath("tr-1"), 1+int((total-8<<10+32<<10-1)/(32<<10)))

	f.resetCounts()
	again := readRange(t, job, 0, total-1)
	if !bytes.Equal(again, f.data) {
		t.Fatal("pembacaan kedua tidak identik")
	}
	if block, size := f.counts(); block != 0 || size != 0 {
		t.Fatalf("upstream dipanggil lagi (badan %d, ukuran %d), mau 0", block, size)
	}
}

func TestResumeFromBitmapAfterRestart(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	dir := t.TempDir()

	m := New(dir, testConfig(f.srv.URL))
	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}
	if got := readRange(t, job, 0, total-1); !bytes.Equal(got, f.data) {
		t.Fatal("pembacaan pertama tidak identik")
	}
	want := 1 + int((total-8<<10+32<<10-1)/(32<<10))
	waitBitmap(t, filepath.Join(dir, "tr-1.blocks.json"), want)
	m.Close()

	f.resetCounts()
	m2 := New(dir, testConfig(f.srv.URL))
	defer m2.Close()
	job2, err := m2.Open("tr-1")
	if err != nil {
		t.Fatalf("Open kedua: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	if _, err := job2.Total(ctx2); err != nil {
		cancel2()
		t.Fatalf("Total kedua: %v", err)
	}
	cancel2()
	if got := readRange(t, job2, 0, total-1); !bytes.Equal(got, f.data) {
		t.Fatal("isi setelah restart tidak identik")
	}
	if block, _ := f.counts(); block != 0 {
		t.Fatalf("restart mengambil ulang %d blok, mau 0 (bitmap dipakai)", block)
	}
}

func TestTwoReadersGetIdenticalBytes(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	m, _ := newTestManager(t, f.srv.URL)

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}

	var (
		wg   sync.WaitGroup
		out  = make([][]byte, 2)
		errs = make([]error, 2)
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			body := job.Stream(ctx, 0, total-1)
			defer body.Close()
			out[i], errs[i] = io.ReadAll(body)
		}(i)
	}
	wg.Wait()
	for i := range out {
		if errs[i] != nil {
			t.Fatalf("pembaca %d: %v", i, errs[i])
		}
		if !bytes.Equal(out[i], f.data) {
			t.Fatalf("pembaca %d menerima %d byte yang berbeda", i, len(out[i]))
		}
	}
}

func TestPruneKeepsActiveReader(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	dir := t.TempDir()
	m := New(dir, testConfig(f.srv.URL))
	defer m.Close()
	// Plafon kecil: satu track 300 KiB sudah melewati cap.
	m.cacheMax = 64 << 10

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}

	// Pembaca aktif dimulai sebelum prune.
	readCtx, readCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer readCancel()
	body := job.Stream(readCtx, 0, total-1)
	defer body.Close()

	head := make([]byte, 1024)
	if _, err := io.ReadFull(body, head); err != nil {
		t.Fatalf("baca awal: %v", err)
	}

	// Prune berulang saat pembaca aktif: file tidak boleh hilang.
	for i := 0; i < 3; i++ {
		m.Prune()
		if _, err := os.Stat(m.audioPath("tr-1")); err != nil {
			t.Fatalf("prune menghapus file pembaca aktif: %v", err)
		}
	}

	rest, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("baca sisa: %v", err)
	}
	if !bytes.Equal(append(head, rest...), f.data) {
		t.Fatal("pembaca aktif menerima byte yang tidak utuh")
	}

	// Setelah pembaca selesai, eviction boleh berjalan.
	body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.Prune()
		if _, err := os.Stat(m.audioPath("tr-1")); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("file tidak pernah di-evict setelah pembaca selesai")
}

func TestEvictionDropsIdleJobAndRebuilds(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	dir := t.TempDir()
	m := New(dir, testConfig(f.srv.URL))
	defer m.Close()
	m.cacheMax = 64 << 10

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}
	if got := readRange(t, job, 0, total-1); !bytes.Equal(got, f.data) {
		t.Fatal("pembacaan pertama tidak identik")
	}

	// Job selesai (semua blok ada) dan tidak ada pembaca: eviction boleh jalan.
	// Prune diulang karena goroutine fetch terakhir bisa belum melepas hitungan
	// fetching tepat saat pembacaan selesai.
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.Prune()
		if _, err := os.Stat(m.audioPath("tr-1")); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("file seharusnya sudah dibuang setelah prune")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Request berikutnya membangun ulang job dan tetap menyajikan byte benar.
	job2, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open ulang: %v", err)
	}
	if job2 == job {
		t.Fatal("job lama seharusnya dibuang")
	}
	if got := readRange(t, job2, 0, total-1); !bytes.Equal(got, f.data) {
		t.Fatal("isi setelah rebuild tidak identik")
	}
}

func TestTruncatedBodyResumesFromLastByte(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	f.setMode("truncate")
	m, _ := newTestManager(t, f.srv.URL)

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}

	got := readRange(t, job, 0, total-1)
	if !bytes.Equal(got, f.data) {
		t.Fatalf("isi setelah resume berbeda (%d vs %d byte)", len(got), len(f.data))
	}
	resumed := false
	for _, rh := range f.recordedRanges() {
		if rh != "bytes=0-0" && !strings.HasPrefix(rh, "bytes=0-") {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("tidak ada Range yang melanjutkan dari byte terakhir: %v", f.recordedRanges())
	}
}

func TestProbeNotFound(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	f.setMode("404")
	m, _ := newTestManager(t, f.srv.URL)

	job, err := m.Open("tidak-ada")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := job.Probe(ctx); !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("err = %v, mau ErrNotFound", err)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	m, _ := newTestManager(t, f.srv.URL)

	first, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	second, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open kedua: %v", err)
	}
	if first != second {
		t.Fatal("Open untuk id yang sama harus mengembalikan job yang sama")
	}
	if _, err := m.Open("  "); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("Open id kosong err = %v, mau ErrInvalidID", err)
	}
}

func TestIdleStopsFetching(t *testing.T) {
	f := newFakeUpstream(t, testSize)
	dir := t.TempDir()
	cfg := testConfig(f.srv.URL)
	cfg.DownloadIdleMS = 50
	cfg.DownloadConnections = 1
	m := New(dir, cfg)
	defer m.Close()

	job, err := m.Open("tr-1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	total, err := job.Total(ctx)
	cancel()
	if err != nil {
		t.Fatalf("Total: %v", err)
	}
	if total != testSize {
		t.Fatalf("total = %d, mau %d", total, testSize)
	}
	head := readRange(t, job, 0, 4096)
	if !bytes.Equal(head, f.data[:4097]) {
		t.Fatal("kepala track tidak identik")
	}

	// Biarkan menganggur > DOWNLOAD_IDLE_MS, lalu pastikan pengambilan berhenti.
	time.Sleep(500 * time.Millisecond)
	f.resetCounts()
	time.Sleep(500 * time.Millisecond)
	if block, _ := f.counts(); block != 0 {
		t.Fatalf("job masih mengambil %d blok walau menganggur", block)
	}

	// Job tetap hidup: permintaan berikutnya dilayani dari blok yang sama.
	if _, err := os.Stat(m.audioPath("tr-1")); err != nil {
		t.Fatalf("file cache hilang: %v", err)
	}
	if again := readRange(t, job, 0, 4096); !bytes.Equal(again, head) {
		t.Fatal("pembacaan ulang setelah idle berbeda")
	}
}
