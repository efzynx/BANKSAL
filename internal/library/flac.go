package library

import (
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

// parseFLAC membaca blok metadata setelah magic "fLaC". Hanya STREAMINFO dan
// VORBIS_COMMENT yang dibaca; PICTURE dilewati tanpa dimuat (bisa megabytes).
func parseFLAC(b *budget) (Tags, error) {
	var (
		info     audio.StreamInfo
		haveInfo bool
		comments       = make(map[string][]string)
		off      int64 = 4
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
		if length > maxTagBytes {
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
			// Sampul bisa puluhan KB–MB; dilewati dengan melompati offset.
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
