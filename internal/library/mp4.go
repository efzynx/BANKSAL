package library

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Atom MP4/ISO-BMFF yang dibaca parser ini.
const (
	atomMoov = "moov"
	atomMvhd = "mvhd"
	atomTrak = "trak"
	atomMdia = "mdia"
	atomMdhd = "mdhd"
	atomMinf = "minf"
	atomStbl = "stbl"
	atomStsd = "stsd"
	atomUdta = "udta"
	atomMeta = "meta"
	atomIlst = "ilst"
	atomData = "data"
	atomCovr = "covr"
)

// parseMP4 menelusuri atom moov. Tag ada di moov/udta/meta/ilst, kualitas di
// moov/trak/mdia/minf/stbl/stsd. Atom lain (mdat, yang berisi audio) dilewati
// dengan melompati offset, jadi tidak ada byte audio yang dibaca.
func parseMP4(b *budget, size int64) (Tags, error) {
	var (
		tags     Tags
		mvhdDur  int64
		mdhdDur  int64
		aacCodec bool
		gotCodec bool
		haveMoov bool
	)

	err := walkAtoms(b, 0, size, func(typ string, payload, end int64) error {
		if typ != atomMoov {
			return nil // ftyp, mdat, free, … tidak dibaca
		}
		haveMoov = true
		return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
			switch typ {
			case atomMvhd:
				mvhdDur = max64(mvhdDur, readMvhd(b, payload))
			case atomTrak:
				return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
					if typ != atomMdia {
						return nil
					}
					return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
						switch typ {
						case atomMdhd:
							mdhdDur = max64(mdhdDur, readMdhd(b, payload))
						case atomMinf:
							return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
								if typ != atomStbl {
									return nil
								}
								return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
									if typ != atomStsd {
										return nil
									}
									codec, depth, channels, rate, err := readStsd(b, payload, end)
									if err != nil {
										return err
									}
									if codec != "" {
										gotCodec = true
										aacCodec = codec == CodecAAC
										tags.SampleRate, tags.BitDepth, tags.Channels = rate, depth, channels
									}
									return nil
								})
							})
						}
						return nil
					})
				})
			case atomUdta:
				return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
					if typ != atomMeta {
						return nil
					}
					// meta adalah full box: 4 byte version+flags sebelum anaknya.
					return walkAtoms(b, payload+4, end, func(typ string, payload, end int64) error {
						if typ != atomIlst {
							return nil
						}
						return walkAtoms(b, payload, end, func(typ string, payload, end int64) error {
							applyIlstItem(&tags, b, typ, payload, end)
							return nil
						})
					})
				})
			}
			return nil
		})
	})
	if err != nil {
		return Tags{}, err
	}
	if !haveMoov {
		return Tags{}, fmt.Errorf("%w: MP4 tanpa atom moov", ErrUnsupported)
	}
	if !gotCodec {
		return Tags{}, fmt.Errorf("%w: MP4 tanpa stsd yang dikenal", ErrUnsupported)
	}

	tags.Codec = CodecALAC
	tags.Container = ContainerMP4
	tags.MimeType = "audio/mp4"
	if aacCodec {
		// AAC bukan lossless; bitDepth-nya tidak berarti. Kosongkan supaya
		// tidak ada label "16 bit" untuk audio yang tidak punya bit depth.
		tags.Codec = CodecAAC
		tags.BitDepth = 0
	}
	switch {
	case mvhdDur > 0:
		tags.DurationMS = mvhdDur
	case mdhdDur > 0:
		tags.DurationMS = mdhdDur
	}
	return tags, nil
}

// walkAtoms menelusuri atom bersaudara di [off,end) dan memanggil visit untuk
// masing-masing dengan offset payload dan batas akhirnya.
func walkAtoms(b *budget, off, end int64, visit func(typ string, payload, end int64) error) error {
	header := make([]byte, 8)
	for off+8 <= end {
		if err := b.readFull(header, off); err != nil {
			return fmt.Errorf("library: header atom di %d: %w", off, err)
		}
		size := int64(binary.BigEndian.Uint32(header[0:4]))
		typ := string(header[4:8])
		hdrLen := int64(8)
		switch size {
		case 0: // atom terakhir: sampai akhir induknya
			size = end - off
		case 1: // largesize 64 bit
			big := make([]byte, 8)
			if err := b.readFull(big, off+8); err != nil {
				return fmt.Errorf("library: largesize atom %q: %w", typ, err)
			}
			size = int64(binary.BigEndian.Uint64(big))
			hdrLen = 16
		}
		if size < hdrLen || off+size > end {
			return fmt.Errorf("%w: atom %q berukuran %d di %d (induk berakhir %d)",
				ErrUnsupported, typ, size, off, end)
		}
		if err := visit(typ, off+hdrLen, off+size); err != nil {
			return err
		}
		off += size
	}
	return nil
}

// readMvhd mengembalikan durasi dalam milidetik dari atom mvhd, 0 bila tidak
// terbaca. timescale 0 berarti durasi tidak bisa dihitung.
func readMvhd(b *budget, payload int64) int64 {
	buf := make([]byte, 32)
	if err := b.readFull(buf, payload); err != nil {
		return 0
	}
	switch buf[0] {
	case 0:
		timescale := int64(binary.BigEndian.Uint32(buf[12:16]))
		duration := int64(binary.BigEndian.Uint32(buf[16:20]))
		return msFrom(timescale, duration)
	default: // versi 1: creation/modification 64 bit
		if len(buf) < 32 {
			return 0
		}
		timescale := int64(binary.BigEndian.Uint32(buf[20:24]))
		duration := int64(binary.BigEndian.Uint64(buf[24:32]))
		return msFrom(timescale, duration)
	}
}

// readMdhd sama seperti readMvhd tapi untuk satu track; dipakai bila mvhd tidak
// memberi durasi (sebagian encoder menulis 0xFFFFFFFF).
func readMdhd(b *budget, payload int64) int64 { return readMvhd(b, payload) }

// msFrom mengubah pasangan (timescale, units) menjadi milidetik.
func msFrom(timescale, units int64) int64 {
	if timescale <= 0 || units <= 0 || units == 0xFFFFFFFF {
		return 0
	}
	return units * 1000 / timescale
}

// readStsd membaca satu entri sample description pertama. Mengembalikan codec
// ("" bila tidak dikenal), bit depth, channel, dan sample rate.
func readStsd(b *budget, payload, end int64) (codec string, depth, channels, rate int, err error) {
	head := make([]byte, 16)
	if payload+16 > end {
		return "", 0, 0, 0, nil
	}
	if err := b.readFull(head, payload); err != nil {
		return "", 0, 0, 0, fmt.Errorf("library: stsd: %w", err)
	}
	count := int(binary.BigEndian.Uint32(head[4:8]))
	if count < 1 {
		return "", 0, 0, 0, nil
	}
	entryOff := payload + 8
	// Batasi ke entri pertama (sample description kedua jarang ada untuk audio
	// satu track, dan menebak yang mana yang dipakai justru menyesatkan).
	if entryOff+8 > end {
		return "", 0, 0, 0, nil
	}
	box := make([]byte, 28)
	if entryOff+28 > end {
		return "", 0, 0, 0, nil
	}
	if err := b.readFull(box, entryOff); err != nil {
		return "", 0, 0, 0, fmt.Errorf("library: entri stsd: %w", err)
	}
	entrySize := int64(binary.BigEndian.Uint32(box[0:4]))
	format := string(box[4:8])
	entryEnd := entryOff + entrySize
	if entryEnd > end || entrySize < 28 {
		entryEnd = end
	}
	switch format {
	case "alac":
		codec = CodecALAC
	case "mp4a":
		codec = CodecAAC
	default:
		return "", 0, 0, 0, nil
	}

	// AudioSampleEntry: 6 reserved, 2 data_ref_index, 8 (version/revision/
	// vendor), 2 channelcount, 2 samplesize, 2 compressionID, 2 packetsize,
	// 4 samplerate 16.16.
	channels = int(binary.BigEndian.Uint16(box[16:18]))
	depth = int(binary.BigEndian.Uint16(box[18:20]))
	rate = int(binary.BigEndian.Uint32(box[24:28]) >> 16)

	// Magic cookie 'alac' (bila ada) lebih akurat: sample rate dan bit depth
	// yang benar-benar dipakai decoder.
	child := entryOff + 28
	cbuf := make([]byte, 28)
	for child+8 <= entryEnd {
		if err := b.readFull(cbuf[:8], child); err != nil {
			break
		}
		size := int64(binary.BigEndian.Uint32(cbuf[0:4]))
		typ := string(cbuf[4:8])
		if size < 8 || child+size > entryEnd {
			break
		}
		if typ == "alac" && size >= 36 {
			if err := b.readFull(cbuf[:28], child+8); err == nil {
				if d := int(cbuf[9]); d > 0 {
					depth = d
				}
				if c := int(cbuf[13]); c > 0 {
					channels = c
				}
				if r := int(binary.BigEndian.Uint32(cbuf[24:28])); r > 0 {
					rate = r
				}
			}
		}
		child += size
	}
	return codec, depth, channels, rate, nil
}

// applyIlstItem membaca satu item ilst (mis. ©nam, covr, ----) dan menulis field terkait.
func applyIlstItem(t *Tags, b *budget, typ string, payload, end int64) {
	if typ == atomCovr {
		if len(t.CoverData) > 0 {
			return
		}
		_ = walkAtoms(b, payload, end, func(child string, cpay, cend int64) error {
			if child != atomData || len(t.CoverData) > 0 {
				return nil
			}
			if cpay+8 >= cend {
				return nil
			}
			raw, ok := b.readPicture(cpay+8, cend-cpay-8)
			if !ok {
				return nil
			}
			if mime := sniffCoverMime(raw); mime != "" {
				t.CoverData = raw
				t.CoverMime = mime
			}
			return nil
		})
		return
	}
	if typ == "----" {
		readIlstFreeform(t, b, payload, end)
		return
	}
	err := walkAtoms(b, payload, end, func(child string, cpay, cend int64) error {
		if child != atomData {
			return nil
		}
		return readIlstData(t, b, typ, cpay, cend)
	})
	_ = err
}

// readIlstFreeform membaca atom freeform iTunes (`----` berisi mean/name/data),
// dipakai untuk tag seperti ISRC yang tidak punya kode 4-karakter baku.
func readIlstFreeform(t *Tags, b *budget, payload, end int64) {
	var name, val string
	_ = walkAtoms(b, payload, end, func(child string, cpay, cend int64) error {
		switch child {
		case "name":
			if cpay+4 >= cend || cend-cpay-4 > 256 {
				return nil
			}
			buf := make([]byte, cend-cpay-4)
			if err := b.readFull(buf, cpay+4); err == nil {
				name = trimSpace(string(buf))
			}
		case atomData:
			if cpay+8 >= cend || cend-cpay-8 > 256 {
				return nil
			}
			head := make([]byte, 8)
			if err := b.readFull(head, cpay); err != nil {
				return nil
			}
			dataType := binary.BigEndian.Uint32(head[0:4]) & 0xFFFFFF
			buf := make([]byte, cend-cpay-8)
			if err := b.readFull(buf, cpay+8); err == nil {
				val = decodeIlstText(dataType, buf)
			}
		}
		return nil
	})
	if strings.EqualFold(name, "ISRC") && val != "" {
		t.ISRC = cleanText(val, 32)
	}
}

// readIlstData membaca isi atom data: 4 byte tipe+flag, 4 byte locale, lalu nilai.
func readIlstData(t *Tags, b *budget, typ string, payload, end int64) error {
	if payload+8 > end {
		return nil
	}
	head := make([]byte, 8)
	if err := b.readFull(head, payload); err != nil {
		return err
	}
	dataType := binary.BigEndian.Uint32(head[0:4]) & 0xFFFFFF
	valueLen := end - payload - 8
	if valueLen <= 0 {
		return nil
	}
	if valueLen > maxTagBytes {
		return nil
	}
	buf := make([]byte, valueLen)
	if err := b.readFull(buf, payload+8); err != nil {
		return nil // nilai terpotong: abaikan field ini, bukan seluruh berkas
	}

	switch typ {
	case "\xa9nam":
		t.Title = cleanText(decodeIlstText(dataType, buf), 300)
	case "\xa9ART":
		t.Artist = cleanText(decodeIlstText(dataType, buf), 300)
	case "\xa9alb":
		t.Album = cleanText(decodeIlstText(dataType, buf), 300)
	case "aART":
		t.AlbumArtist = cleanText(decodeIlstText(dataType, buf), 300)
	case "\xa9day":
		t.Year = atoiTag(decodeIlstText(dataType, buf))
	case "\xa9lyr":
		txt, synced := CleanLyrics(decodeIlstText(dataType, buf))
		if txt != "" && (synced || t.Lyrics == "") {
			t.Lyrics, t.LyricsSynced = txt, synced
		}
	case "trkn":
		t.TrackNo = beUint16At(buf, 2)
	case "disk":
		t.DiscNo = beUint16At(buf, 2)
	}
	return nil
}

// decodeIlstText mengubah nilai data menjadi string. Tipe 1 = UTF-8,
// tipe 2 = UTF-16BE; tipe lain (integer, JPEG) tidak dianggap teks.
func decodeIlstText(dataType uint32, buf []byte) string {
	switch dataType {
	case 1:
		return string(buf)
	case 2:
		if len(buf) < 2 {
			return ""
		}
		units := make([]uint16, 0, len(buf)/2)
		for i := 0; i+1 < len(buf); i += 2 {
			units = append(units, binary.BigEndian.Uint16(buf[i:i+2]))
		}
		return strings.TrimSpace(string(utf16.Decode(units)))
	default:
		return ""
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// beUint16At membaca 2 byte big-endian di offset i; 0 bila di luar buffer.
func beUint16At(buf []byte, i int) int {
	if i < 0 || i+2 > len(buf) {
		return 0
	}
	return int(binary.BigEndian.Uint16(buf[i : i+2]))
}
