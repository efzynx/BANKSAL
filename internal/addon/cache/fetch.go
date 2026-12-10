package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/efzynx/bd-addon/internal/upstream"
)

// fetchBlock mengisi satu blok dari upstream.
//
// Resume selalu dari byte terakhir yang sudah ditulis: CDN di depan katalog
// rutin menutup koneksi di tengah badan, dan membuang byte yang sudah diterima
// membuat satu gangguan menjadi satu blok penuh yang diambil ulang.
func (j *Job) fetchBlock(idx int) {
	defer j.m.wg.Done()
	defer func() {
		j.mu.Lock()
		j.blocks[idx].inflight = false
		j.fetching--
		j.broadcastLocked()
		j.mu.Unlock()
	}()

	var lastErr error
	for attempt := 1; attempt <= maxFetchAttempts; attempt++ {
		if j.ctx.Err() != nil {
			return
		}

		j.mu.Lock()
		b := j.blocks[idx]
		have, want := b.have, b.end-b.start+1
		j.mu.Unlock()
		if have >= want {
			j.finishBlock(idx)
			return
		}

		err := j.pull(idx, b.start+have, b.end)
		if err == nil {
			j.mu.Lock()
			have = j.blocks[idx].have
			j.mu.Unlock()
			if have >= want {
				j.finishBlock(idx)
				return
			}
			lastErr = io.ErrUnexpectedEOF
		} else {
			lastErr = err
			// 404/429/sesi ditolak tidak membaik dengan cepat; job ditandai
			// gagal supaya handler bisa memetakan 404/429/502 dan request
			// berikutnya membangun ulang job.
			var rl *upstream.ErrRateLimited
			if errors.Is(err, upstream.ErrNotFound) || errors.Is(err, upstream.ErrSessionRejected) || errors.As(err, &rl) {
				j.fail(errUpstream("ambil blok "+j.id, err))
				return
			}
		}

		if attempt < maxFetchAttempts {
			select {
			case <-time.After(fetchBackoff * time.Duration(attempt)):
			case <-j.ctx.Done():
				return
			}
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("%w: blok %d tidak lengkap", upstream.ErrUpstream, idx)
	}
	j.mu.Lock()
	b := j.blocks[idx]
	b.failed = lastErr.Error()
	j.broadcastLocked()
	allFailed := true
	for _, other := range j.blocks {
		if other.failed == "" {
			allFailed = false
			break
		}
	}
	j.mu.Unlock()
	if allFailed {
		// Tidak ada satu byte pun: ini kegagalan upstream, bukan pembaca lambat.
		j.fail(errUpstream("unduh "+j.id, lastErr))
	}
}

// pull mengambil data [from, to] dan menuliskannya ke file. Koneksi yang diam
// lebih lama dari UPSTREAM_STALL_MS dibatalkan; percobaan berikutnya melanjutkan
// dari byte terakhir.
func (j *Job) pull(idx int, from, to int64) error {
	ctx, cancel := context.WithCancel(j.ctx)
	defer cancel()

	var watchdog *time.Timer
	if j.m.stall > 0 {
		watchdog = time.AfterFunc(j.m.stall, cancel)
		defer watchdog.Stop()
	}

	rc, _, err := j.m.client.OpenTrack(ctx, j.id, from, to)
	if err != nil {
		return err
	}
	defer rc.Close()

	buf := make([]byte, 64<<10)
	off := from
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			if _, werr := j.writeAt(buf[:n], off); werr != nil {
				return werr
			}
			off += int64(n)
			j.mu.Lock()
			b := j.blocks[idx]
			if got := off - b.start; got > b.have {
				b.have = got
			}
			j.broadcastLocked()
			j.mu.Unlock()
			if watchdog != nil {
				watchdog.Reset(j.m.stall)
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			if ctx.Err() != nil && j.ctx.Err() == nil {
				return fmt.Errorf("cache: upstream diam selama %s", j.m.stall)
			}
			if j.ctx.Err() != nil {
				return context.Canceled
			}
			return errUpstream("baca "+j.id, rerr)
		}
		if off > to {
			return nil
		}
	}
}

// writeAt menulis ke file job tanpa memegang lock (WriteAt aman bersamaan).
func (j *Job) writeAt(p []byte, off int64) (int, error) {
	j.mu.Lock()
	f := j.file
	j.mu.Unlock()
	if f == nil {
		return 0, os.ErrClosed
	}
	return f.WriteAt(p, off)
}
