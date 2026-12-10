// Package audio berisi parsing header audio tingkat byte yang dipakai bersama
// oleh probe cache addon dan importer pustaka. Satu implementasi per format:
// dua salinan parser STREAMINFO berarti dua tempat yang bisa berbeda menjawab
// kualitas satu berkas.
package audio

import "encoding/binary"

// StreamInfo adalah isi blok FLAC STREAMINFO (tipe 0), 34 byte.
type StreamInfo struct {
	SampleRate   int
	Channels     int
	BitDepth     int
	TotalSamples int64
}

// ParseStreamInfo membaca payload STREAMINFO (34 byte, tanpa header blok).
// Format: 16 bit blocksize min, 16 bit blocksize maks, 24 bit framesize min,
// 24 bit framesize maks, lalu 8 byte berisi sample rate 20 bit, channel 3 bit
// (dikurangi 1), bit depth 5 bit (dikurangi 1), dan total sample 36 bit.
//
// ok=false untuk payload pendek atau nilai mustahil (sample rate 0).
func ParseStreamInfo(block []byte) (StreamInfo, bool) {
	if len(block) < 34 {
		return StreamInfo{}, false
	}
	packed := binary.BigEndian.Uint64(block[10:18])
	si := StreamInfo{
		SampleRate:   int(packed >> 44),
		Channels:     int((packed>>41)&0x7) + 1,
		BitDepth:     int((packed>>36)&0x1f) + 1,
		TotalSamples: int64(packed & (1<<36 - 1)),
	}
	if si.SampleRate <= 0 || si.Channels <= 0 || si.BitDepth <= 0 {
		return StreamInfo{}, false
	}
	return si, true
}

// DurationMS menghitung durasi dari total sample. 0 bila sample rate tidak ada.
func (s StreamInfo) DurationMS() int64 {
	if s.SampleRate <= 0 || s.TotalSamples <= 0 {
		return 0
	}
	return s.TotalSamples * 1000 / int64(s.SampleRate)
}
