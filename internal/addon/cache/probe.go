package cache

import (
	"context"
	"math"
	"time"
)

// ProbeInfo adalah metadata yang dibaca dari byte awal track (§6.3, §8.5).
type ProbeInfo struct {
	Total      int64
	Mime       string
	Codec      string
	Container  string
	SampleRate int
	BitDepth   int
	Channels   int
	Bitrate    int64   // bit/detik
	Duration   float64 // detik, dihitung dari ukuran total dan format PCM
}

const (
	// headBytes adalah jumlah byte yang dibaca untuk menamai container + FLAC
	// STREAMINFO (byte 8–42).
	headBytes = 64
	// mimeWait adalah batas menunggu 8 byte pertama untuk Content-Type.
	mimeWait = 5 * time.Second
)

// Probe menunggu maksimal 3 detik (atau ctx, bila lebih pendek) sampai byte
// awal tersedia, lalu melaporkan mime/codec/container dan (untuk FLAC)
// sampleRate/bitDepth/channels/bitrate.
//
// ErrNotReady dikembalikan bila byte awal belum tiba dalam batas itu — handler
// /stream memakai hint dari cache pencarian dan tetap menjawab 200.
func (j *Job) Probe(ctx context.Context) (ProbeInfo, error) {
	if d, ok := ctx.Deadline(); !ok || time.Until(d) > probeWait {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, probeWait)
		defer cancel()
	}
	timer := time.NewTimer(probeWait)
	defer timer.Stop()

	for {
		j.mu.Lock()
		if j.err != nil {
			err := j.err
			j.mu.Unlock()
			return ProbeInfo{}, err
		}
		total := j.total
		if j.probe != nil {
			p := *j.probe
			p.Total = total
			j.mu.Unlock()
			return p, nil
		}
		if p := j.computeProbeLocked(); p != nil {
			j.probe = p
			out := *p
			out.Total = total
			j.mu.Unlock()
			return out, nil
		}
		if len(j.blocks) > 0 {
			j.blocks[0].demanded = true
			j.broadcastLocked()
		}
		ch := j.changed
		j.mu.Unlock()

		select {
		case <-ch:
		case <-timer.C:
			return ProbeInfo{Total: total}, ErrNotReady
		case <-ctx.Done():
			return ProbeInfo{Total: total}, ErrNotReady
		case <-j.ctx.Done():
			j.mu.Lock()
			err := j.err
			j.mu.Unlock()
			if err != nil {
				return ProbeInfo{}, err
			}
			return ProbeInfo{Total: total}, ErrNotReady
		}
	}
}

// computeProbeLocked membaca byte awal dari file. Pemanggil harus memegang mu.
func (j *Job) computeProbeLocked() *ProbeInfo {
	if j.file == nil || j.total <= 0 || len(j.blocks) == 0 {
		return nil
	}
	avail := j.blocks[0].readyLocked()
	if avail < 8 {
		return nil
	}
	n := avail
	if n > headBytes {
		n = headBytes
	}
	buf := make([]byte, n)
	got, err := j.file.ReadAt(buf, 0)
	if err != nil && got < 8 {
		return nil
	}
	buf = buf[:got]

	mime, codec, container := sniff(buf)
	if codec == "" {
		// Container belum dikenal: tunggu byte berikutnya (bisa jadi ini bukan
		// audio yang bisa diputar).
		return nil
	}
	p := &ProbeInfo{Total: j.total, Mime: mime, Codec: codec, Container: container}
	if container == "flac" {
		if si, ok := parseStreamInfo(buf); ok {
			p.SampleRate, p.BitDepth, p.Channels = si.sampleRate, si.bitDepth, si.channels
		}
	}
	if p.SampleRate > 0 && p.Channels > 0 && p.BitDepth > 0 {
		bytesPerSec := float64(p.SampleRate*p.Channels*p.BitDepth) / 8
		if bytesPerSec > 0 {
			p.Duration = float64(j.total) / bytesPerSec
			// Bitrate FLAC = total byte × 8 / durasi; durasi berasal dari format
			// PCM, jadi hasilnya kembali ke rate × channel × bit.
			if p.Duration > 0 {
				p.Bitrate = int64(math.Round(float64(j.total) * 8 / p.Duration))
			}
		}
	}
	return p
}

// Mime menamai container dari 8 byte pertama (§8.5): byte yang benar-benar
// disajikan menentukan Content-Type, bukan tebakan. Probe hanya dipakai bila
// byte awal tidak kunjung datang.
func (j *Job) Mime(ctx context.Context) string {
	if m := j.headMime(); m != "" {
		return m
	}
	ctx, cancel := context.WithTimeout(ctx, mimeWait)
	defer cancel()

	for {
		j.mu.Lock()
		if len(j.blocks) > 0 {
			j.blocks[0].demanded = true
			j.broadcastLocked()
		}
		ch, err := j.changed, j.err
		j.mu.Unlock()
		if err != nil {
			return j.fallbackMime()
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return j.fallbackMime()
		}
		if m := j.headMime(); m != "" {
			return m
		}
	}
}

// headMime membaca 8 byte pertama yang sudah ada di disk.
func (j *Job) headMime() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.blocks) == 0 || j.file == nil {
		return ""
	}
	avail := j.blocks[0].readyLocked()
	if avail < 4 {
		return ""
	}
	n := avail
	if n > 8 {
		n = 8
	}
	buf := make([]byte, n)
	got, _ := j.file.ReadAt(buf, 0)
	if got < 4 {
		return ""
	}
	if mime, _, _ := sniff(buf[:got]); mime != "" {
		return mime
	}
	return "application/octet-stream"
}

// fallbackMime memakai hasil probe bila byte awal tidak terbaca.
func (j *Job) fallbackMime() string {
	j.mu.Lock()
	p := j.probe
	j.mu.Unlock()
	if p != nil && p.Mime != "" {
		return p.Mime
	}
	return "application/octet-stream"
}

// sniff menamai container dari beberapa byte pertama (§8.5).
func sniff(b []byte) (mime, codec, container string) {
	if len(b) >= 4 {
		switch string(b[0:4]) {
		case "fLaC":
			return "audio/flac", "flac", "flac"
		case "OggS":
			return "audio/ogg", "opus", "ogg"
		case "RIFF", "FORM":
			return "audio/wav", "pcm", "wav"
		}
	}
	if len(b) >= 3 && string(b[0:3]) == "ID3" {
		return "audio/mpeg", "mp3", "mp3"
	}
	if len(b) >= 2 && b[0] == 0xff && (b[1]&0xe0) == 0xe0 {
		return "audio/mpeg", "mp3", "mp3"
	}
	if len(b) >= 8 && string(b[4:8]) == "ftyp" {
		return "audio/mp4", "aac", "mp4"
	}
	return "", "", ""
}

// streamInfo adalah isi FLAC STREAMINFO yang dipakai §6.3.
type streamInfo struct {
	sampleRate int
	channels   int
	bitDepth   int
}

// parseStreamInfo membaca byte 8–42 FLAC: sample rate 20 bit, channel 3 bit,
// bit depth 5 bit, total sample 36 bit (packed di 8 byte pertama blok).
func parseStreamInfo(b []byte) (streamInfo, bool) {
	if len(b) < 42 || string(b[0:4]) != "fLaC" {
		return streamInfo{}, false
	}
	si := b[8:42]
	var packed uint64
	for i := 0; i < 8; i++ {
		packed = packed<<8 | uint64(si[10+i])
	}
	return streamInfo{
		sampleRate: int(packed >> 44),
		channels:   int((packed>>41)&0x7) + 1,
		bitDepth:   int((packed>>36)&0x1f) + 1,
	}, true
}
