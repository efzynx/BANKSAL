package library

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/efzynx/banksal/internal/audio"
)

// Tag FLAC hidup di blok VORBIS_COMMENT (tipe 4). Nama kuncinya
// case-insensitive menurut spesifikasi, jadi semuanya di-uppercase dulu.
const (
	flacBlockStreamInfo    = 0
	flacBlockVorbisComment = 4
	flacBlockPicture       = 6
	flacBlockInvalid       = 127
	// flacMaxBlocks mencegah berkas rusak yang menulis ratusan header kosong
	// membuat loop berjalan tanpa akhir yang jelas.
	flacMaxBlocks = 256
)

// parseFLAC membaca blok metadata setelah magic "fLaC": STREAMINFO,
// VORBIS_COMMENT, dan PICTURE (dibatasi maxPictureBytes).
func parseFLAC(b *budget) (Tags, error) {
	var (
		info       audio.StreamInfo
		haveInfo   bool
		comments   = make(map[string][]string)
		coverData  []byte
		coverMime  string
		coverFront bool
		off        int64 = 4
	)
	header := make([]byte, 4)
	for blocks := 0; blocks < flacMaxBlocks; blocks++ {
		if err := b.readFull(header, off); err != nil {
			return Tags{}, fmt.Errorf("library: header blok FLAC di %d: %w", off, err)
		}
		last := header[0]&0x80 != 0
		typ := header[0] & 0x7f
		length := int64(header[1])<<16 | int64(header[2])<<8 | int64(header[3])
		off += 4
		if typ == flacBlockInvalid {
			return Tags{}, fmt.Errorf("%w: blok FLAC tipe 127", ErrUnsupported)
		}
		if typ != flacBlockPicture && length > maxTagBytes {
			return Tags{}, fmt.Errorf("%w: blok FLAC %d byte", ErrUnsupported, length)
		}

		switch typ {
		case flacBlockStreamInfo:
			if length < 34 {
				return Tags{}, fmt.Errorf("%w: STREAMINFO %d byte", ErrUnsupported, length)
			}
			buf := make([]byte, 34)
			if err := b.readFull(buf, off); err != nil {
				return Tags{}, fmt.Errorf("library: STREAMINFO: %w", err)
			}
			si, ok := audio.ParseStreamInfo(buf)
			if !ok {
				return Tags{}, fmt.Errorf("%w: STREAMINFO tidak masuk akal", ErrUnsupported)
			}
			info, haveInfo = si, true
		case flacBlockVorbisComment:
			buf := make([]byte, length)
			if err := b.readFull(buf, off); err != nil {
				return Tags{}, fmt.Errorf("library: VORBIS_COMMENT: %w", err)
			}
			parseVorbisComment(buf, comments)
		case flacBlockPicture:
			// Prioritaskan Front Cover (tipe 3); bila belum ada, simpan gambar
			// sah pertama. Blok terlalu besar atau rusak dilewati tanpa gagalkan lagu.
			if !coverFront {
				if raw, ok := b.readPicture(off, length); ok {
					if picType, mime, data, pok := parseFLACPicture(raw); pok {
						if picType == 3 || len(coverData) == 0 {
							coverData, coverMime = data, mime
							if picType == 3 {
								coverFront = true
							}
						}
					}
				}
			}
		}

		off += length
		if last {
			break
		}
	}

	if !haveInfo && len(comments) == 0 {
		return Tags{}, fmt.Errorf("%w: FLAC tanpa STREAMINFO dan tanpa tag", ErrUnsupported)
	}

	tags := Tags{
		Codec:     CodecFLAC,
		Container: ContainerFLAC,
		MimeType:  "audio/flac",
		CoverData: coverData,
		CoverMime: coverMime,
	}
	if haveInfo {
		tags.SampleRate = info.SampleRate
		tags.BitDepth = info.BitDepth
		tags.Channels = info.Channels
		tags.DurationMS = info.DurationMS()
	}
	applyVorbisTags(&tags, comments)
	return tags, nil
}

// parseFLACPicture mem-parse struktur RFC 9639 METADATA_BLOCK_PICTURE.
// MIME "-->" (URL eksternal) diabaikan; hanya byte gambar asli yang diterima.
func parseFLACPicture(buf []byte) (picType uint32, mime string, data []byte, ok bool) {
	if len(buf) < 32 {
		return 0, "", nil, false
	}
	picType = binary.BigEndian.Uint32(buf[0:4])
	mimeLen := int(binary.BigEndian.Uint32(buf[4:8]))
	pos := 8
	if mimeLen < 0 || pos+mimeLen+4 > len(buf) {
		return 0, "", nil, false
	}
	declaredMime := string(buf[pos : pos+mimeLen])
	if declaredMime == "-->" {
		return 0, "", nil, false
	}
	pos += mimeLen

	descLen := int(binary.BigEndian.Uint32(buf[pos : pos+4]))
	pos += 4
	if descLen < 0 || pos+descLen+20 > len(buf) {
		return 0, "", nil, false
	}
	pos += descLen + 16 // lewati description + width/height/depth/colors (16 byte)

	dataLen := int(binary.BigEndian.Uint32(buf[pos : pos+4]))
	pos += 4
	if dataLen <= 0 || pos+dataLen > len(buf) {
		return 0, "", nil, false
	}
	img := buf[pos : pos+dataLen]
	sniffed := sniffCoverMime(img)
	if sniffed == "" {
		return 0, "", nil, false
	}
	return picType, sniffed, img, true
}

// parseVorbisComment membaca blok: 4 byte panjang vendor (LE), vendor, 4 byte
// jumlah entri (LE), lalu per entri 4 byte panjang + "KEY=value". Semua offset
// diperiksa; tag yang melewati buffer diabaikan, bukan panic.
func parseVorbisComment(buf []byte, out map[string][]string) {
	if len(buf) < 8 {
		return
	}
	vendorLen := int(binary.LittleEndian.Uint32(buf[0:4]))
	if vendorLen < 0 || 4+vendorLen+4 > len(buf) {
		return
	}
	pos := 4 + vendorLen
	count := int(binary.LittleEndian.Uint32(buf[pos : pos+4]))
	pos += 4
	for i := 0; i < count && pos+4 <= len(buf); i++ {
		n := int(binary.LittleEndian.Uint32(buf[pos : pos+4]))
		pos += 4
		if n < 0 || pos+n > len(buf) {
			return
		}
		entry := string(buf[pos : pos+n])
		pos += n
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key = strings.ToUpper(trimSpace(key))
		if key == "" || value == "" {
			continue
		}
		out[key] = append(out[key], value)
	}
}

// applyVorbisTags memetakan nama tag Vorbis ke field Tags. ARTIST bisa muncul
// berkali-kali (duet); semuanya digabung, berurutan, tanpa duplikat.
func applyVorbisTags(t *Tags, c map[string][]string) {
	t.Title = cleanText(first(c, "TITLE"), 300)
	t.Album = cleanText(first(c, "ALBUM"), 300)
	t.AlbumArtist = cleanText(first(c, "ALBUMARTIST", "ALBUM ARTIST", "ENSEMBLE"), 300)
	t.Artist = cleanText(joinUnique(c["ARTIST"], 5), 300)
	t.TrackNo = atoiTag(first(c, "TRACKNUMBER", "TRACK"))
	t.DiscNo = atoiTag(first(c, "DISCNUMBER", "DISC"))
	if y := atoiTag(first(c, "DATE", "YEAR", "ORIGINALDATE")); y > 0 {
		t.Year = y
	}
	t.ISRC = cleanText(first(c, "ISRC"), 32)
	// Prioritaskan lirik sinkron (LRC) bila ada lebih dari satu tag lirik.
	for _, key := range []string{"SYNCEDLYRICS", "LYRICS", "UNSYNCEDLYRICS"} {
		for _, v := range c[key] {
			txt, synced := CleanLyrics(v)
			if txt == "" {
				continue
			}
			if synced {
				t.Lyrics, t.LyricsSynced = txt, true
				break
			}
			if t.Lyrics == "" {
				t.Lyrics = txt
			}
		}
		if t.LyricsSynced {
			break
		}
	}
	// Beberapa tagger menaruh gambar sebagai METADATA_BLOCK_PICTURE (base64)
	// di dalam VORBIS_COMMENT alih-alih blok tipe 6.
	if len(t.CoverData) == 0 {
		for _, enc := range c["METADATA_BLOCK_PICTURE"] {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
			if err != nil {
				continue
			}
			if _, mime, data, ok := parseFLACPicture(raw); ok {
				t.CoverData, t.CoverMime = data, mime
				break
			}
		}
	}
}

// first mengembalikan nilai pertama yang tidak kosong dari daftar kunci.
func first(c map[string][]string, keys ...string) string {
	for _, k := range keys {
		for _, v := range c[k] {
			if s := trimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// joinUnique menggabungkan nilai unik dengan ", " dan membatasi jumlahnya.
func joinUnique(values []string, max int) string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		s := trimSpace(v)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
		if len(out) >= max {
			break
		}
	}
	return strings.Join(out, ", ")
}
