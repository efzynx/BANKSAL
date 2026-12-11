// Package library membaca metadata audio dari tag FLAC/MP4, menyimpannya di
// SQLite, dan menyajikan byte-nya ke handler addon.
//
// Dua format, dua container. Parser di sini hanya membaca header dan blok tag,
// bukan audio: berkas 200 MB tidak pernah masuk RAM, dan jumlah byte yang dibaca
// dibatasi maxTagBytes. Berkas rusak menghasilkan error bertipe, bukan panic —
// importer melanjutkan ke berkas berikutnya.
package library

import (
	"errors"
	"fmt"
	"io"
)

// Codec dan container yang dikenal.
const (
	CodecFLAC = "flac"
	CodecALAC = "alac"
	CodecAAC  = "aac"

	ContainerFLAC = "flac"
	ContainerMP4  = "mp4"
)

// ErrUnsupported menandai berkas yang bukan FLAC/MP4 — bukan kegagalan server.
var ErrUnsupported = errors.New("library: format tidak dikenal")

// maxTagBytes membatasi total byte header+tag yang boleh dibaca per berkas.
// Blok metadata FLAC dan `ilst` M4A normalnya jauh di bawah ini; berkas yang
// melewatinya dianggap aneh dan dilewati.
const maxTagBytes = 4 << 20

// Tags adalah metadata satu berkas audio. Field bertipe string boleh kosong;
// importer mengisinya dari nama berkas/folder bila tag tidak ada.
type Tags struct {
	Title        string
	Artist       string
	Album        string
	AlbumArtist  string
	TrackNo      int
	DiscNo       int
	Year         int
	ISRC         string
	Lyrics       string
	LyricsSynced bool
	CoverData    []byte
	CoverMime    string

	Codec     string // CodecFLAC | CodecALAC | CodecAAC
	Container string // ContainerFLAC | ContainerMP4
	MimeType  string
	// SampleRate dalam Hz, BitDepth dalam bit, Channels jumlah kanal.
	SampleRate int
	BitDepth   int
	Channels   int
	// DurationMS dari total sample (FLAC) atau timescale (MP4).
	DurationMS int64
	// Bitrate dalam bit/detik, dihitung importer dari ukuran berkas dan durasi
	// (bukan dari tag, yang sering berbohong).
	Bitrate int64
}

// ReadTags membaca tag dari r. size adalah ukuran total berkas; dipakai untuk
// menolak berkas yang terlalu kecil dan untuk menghitung letak atom terakhir.
func ReadTags(r io.ReaderAt, size int64) (Tags, error) {
	if size < 8 {
		return Tags{}, fmt.Errorf("%w: berkas %d byte", ErrUnsupported, size)
	}
	b := &budget{r: r, size: size, left: maxTagBytes}
	head := make([]byte, 8)
	n, err := b.readAt(head, 0)
	if err != nil && n < 8 {
		return Tags{}, fmt.Errorf("library: baca header: %w", err)
	}
	switch {
	case string(head[0:4]) == "fLaC":
		return parseFLAC(b)
	case string(head[4:8]) == "ftyp":
		return parseMP4(b, size)
	default:
		return Tags{}, fmt.Errorf("%w: magic %q", ErrUnsupported, head[0:4])
	}
}

// budget membatasi total byte yang boleh dibaca dari satu berkas.
type budget struct {
	r    io.ReaderAt
	size int64
	left int64
}

// readPicture membaca blok gambar tersemat dengan batas tersendiri
// (maxPictureBytes) tanpa menghabiskan kuota maxTagBytes untuk tag teks.
// Mengembalikan ok=false bila ukuran tidak masuk akal atau terpotong.
func (b *budget) readPicture(off, length int64) ([]byte, bool) {
	if off < 0 || length <= 0 || length > maxPictureBytes || off+length > b.size {
		return nil, false
	}
	buf := make([]byte, length)
	sr := io.NewSectionReader(b.r, off, length)
	if _, err := io.ReadFull(sr, buf); err != nil {
		return nil, false
	}
	return buf, true
}

func (b *budget) readAt(p []byte, off int64) (int, error) {
	if b.left <= 0 {
		return 0, fmt.Errorf("%w: melewati batas %d byte", ErrUnsupported, maxTagBytes)
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.ReadAt(p, off)
	b.left -= int64(n)
	return n, err
}

// readFull membaca tepat len(p) byte atau gagal. Dipakai untuk header yang
// ukurannya sudah diketahui.
func (b *budget) readFull(p []byte, off int64) error {
	n, err := b.readAt(p, off)
	if err != nil && n < len(p) {
		return err
	}
	if n < len(p) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// atoiTag mem-parse angka dari tag, mengabaikan bagian setelah '/' ("3/12") dan
// spasi. Tag sampah menghasilkan 0, bukan error: nilai 0 berarti "tidak tahu".
func atoiTag(s string) int {
	n, i := 0, 0
	s = trimSpace(s)
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		if n > 1_000_000 {
			return 0
		}
		i++
	}
	if i == 0 {
		return 0
	}
	return n
}

// trimSpace hanya memotong spasi/tab; tag tidak boleh menyimpan newline di
// tengah (itu tanda berkas rusak atau tag multibaris yang tidak didukung).
func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// cleanText membuang karakter kontrol dan memotong panjang, karena tag berasal
// dari berkas yang tidak dipercaya dan langsung dirender ke klien.
func cleanText(s string, max int) string {
	s = trimSpace(s)
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		out = append(out, r)
		if len(out) >= max {
			break
		}
	}
	return string(out)
}
