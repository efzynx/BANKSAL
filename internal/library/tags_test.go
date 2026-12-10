package library

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// bytesReaderAt membungkus slice menjadi io.ReaderAt (yang dibutuhkan parser).
func bytesReaderAt(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// ---- pembangun fixture: byte audio dibuat di kode, bukan file biner di repo ----

// makeFLAC menyusun berkas FLAC minimal: magic, STREAMINFO, VORBIS_COMMENT,
// lalu beberapa byte "audio" palsu supaya hash-nya berbeda antar berkas.
func makeFLAC(t *testing.T, rate, depth, channels int, totalSamples int64, comments [][2]string, tail string) []byte {
	t.Helper()

	si := make([]byte, 34)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(depth-1)<<36 | uint64(totalSamples)
	binary.BigEndian.PutUint64(si[10:18], packed)

	body := make([]byte, 0, 64)
	vendor := "banksal-test"
	vb := make([]byte, 0, 32)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	out := []byte("fLaC")
	out = append(out, 0x00) // tipe 0, bukan blok terakhir
	out = append(out, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	out = append(out, 0x84) // tipe 4 + flag last
	out = append(out, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	body = append(body, out...)
	return append(body, []byte(tail)...)
}

// atom menyusun satu atom ISO-BMFF.
func atom(typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	return append(out, payload...)
}

// dataAtom menyusun atom `data` ilst: 4 byte tipe, 4 byte locale, nilai.
func dataAtom(dataType uint32, value []byte) []byte {
	payload := make([]byte, 8, 8+len(value))
	binary.BigEndian.PutUint32(payload[0:4], dataType)
	return atom("data", append(payload, value...))
}

// makeMP4 menyusun M4A minimal berisi ALAC atau AAC, tag ilst, dan byte "audio".
func makeMP4(t *testing.T, format string, rate, depth, channels, durationMS int, tags map[string]string, tail string) []byte {
	t.Helper()

	// mvhd versi 0: 4 (versi/flag) + 8 (waktu) + 4 (timescale) + 4 (durasi).
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000) // timescale = 1/1000 detik
	binary.BigEndian.PutUint32(mvhd[16:20], uint32(durationMS))

	// AudioSampleEntry 28 byte + cookie alac.
	entry := make([]byte, 28)
	binary.BigEndian.PutUint32(entry[0:4], 0) // diisi atom()
	copy(entry[4:8], format)
	binary.BigEndian.PutUint16(entry[16:18], uint16(channels))
	binary.BigEndian.PutUint16(entry[18:20], uint16(depth))
	binary.BigEndian.PutUint32(entry[24:28], uint32(rate)<<16)

	cookie := []byte{}
	if format == "alac" {
		// payload cookie: versi(4) frameLen(4) compatible(1) bitDepth(1)
		// pb(1) mb(1) kb(1) channels(1) maxRun(2) maxFrame(4) avgBitrate(4) rate(4)
		cp := make([]byte, 28)
		cp[9] = byte(depth)
		cp[13] = byte(channels)
		binary.BigEndian.PutUint32(cp[24:28], uint32(rate))
		cookie = atom("alac", cp)
	}
	entry = append(entry, cookie...)
	binary.BigEndian.PutUint32(entry[0:4], uint32(len(entry)))

	stsd := atom("stsd", append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, entry...))
	stbl := atom("stbl", stsd)
	minf := atom("minf", stbl)
	mdhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mdhd[12:16], 1000)
	binary.BigEndian.PutUint32(mdhd[16:20], uint32(durationMS))
	mdia := atom("mdia", append(atom("mdhd", mdhd), minf...))
	trak := atom("trak", mdia)

	// udta → meta (full box: 4 byte versi/flag) → ilst
	ilst := []byte{}
	for typ, value := range tags {
		ilst = append(ilst, atom(typ, dataAtom(1, []byte(value)))...)
	}
	meta := atom("meta", append([]byte{0, 0, 0, 0}, atom("ilst", ilst)...))
	udta := atom("udta", meta)

	moovPayload := append(atom("mvhd", mvhd), trak...)
	moovPayload = append(moovPayload, udta...)
	moov := atom("moov", moovPayload)

	ftyp := atom("ftyp", []byte("M4A \x00\x00\x00\x00M4A isom"))
	mdat := atom("mdat", []byte(tail))
	out := append(ftyp, moov...)
	return append(out, mdat...)
}

// ---- test parser ----

func TestReadTagsFLAC(t *testing.T) {
	data := makeFLAC(t, 96000, 24, 2, 96000*180, [][2]string{
		{"TITLE", "Kelana"},
		{"ARTIST", "Tulus"},
		{"ARTIST", "Monita Tahalea"},
		{"ALBUM", "Kelana"},
		{"ALBUMARTIST", "Tulus"},
		{"TRACKNUMBER", "2/10"},
		{"DISCNUMBER", "1"},
		{"DATE", "2025-09-05"},
	}, "audio")

	tags, err := ReadTags(bytesReaderAt(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.Codec != CodecFLAC || tags.MimeType != "audio/flac" {
		t.Errorf("codec/mime = %q/%q", tags.Codec, tags.MimeType)
	}
	if tags.Title != "Kelana" || tags.Album != "Kelana" {
		t.Errorf("judul/album = %q/%q", tags.Title, tags.Album)
	}
	if tags.Artist != "Tulus, Monita Tahalea" {
		t.Errorf("artist = %q, mau gabungan dua artis", tags.Artist)
	}
	if tags.AlbumArtist != "Tulus" {
		t.Errorf("album artist = %q", tags.AlbumArtist)
	}
	if tags.TrackNo != 2 || tags.DiscNo != 1 || tags.Year != 2025 {
		t.Errorf("track/disc/year = %d/%d/%d", tags.TrackNo, tags.DiscNo, tags.Year)
	}
	if tags.SampleRate != 96000 || tags.BitDepth != 24 || tags.Channels != 2 {
		t.Errorf("kualitas = %d Hz %d bit %d ch", tags.SampleRate, tags.BitDepth, tags.Channels)
	}
	if want := int64(180000); tags.DurationMS != want {
		t.Errorf("durasi = %d ms, mau %d", tags.DurationMS, want)
	}
}

func TestReadTagsALAC(t *testing.T) {
	data := makeMP4(t, "alac", 44100, 16, 2, 214000, map[string]string{
		"\xa9nam": "Ruang",
		"\xa9ART": "Hindia",
		"\xa9alb": "Ruang",
		"aART":    "Hindia",
		"\xa9day": "2019",
		"trkn":    "\x00\x00\x00\x07\x00\x0a\x00\x00",
	}, "audio")

	tags, err := ReadTags(bytesReaderAt(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.Codec != CodecALAC || tags.Container != ContainerMP4 || tags.MimeType != "audio/mp4" {
		t.Fatalf("codec = %q/%q/%q", tags.Codec, tags.Container, tags.MimeType)
	}
	if tags.Title != "Ruang" || tags.Artist != "Hindia" || tags.AlbumArtist != "Hindia" {
		t.Errorf("tag = %+v", tags)
	}
	if tags.TrackNo != 7 {
		t.Errorf("track no = %d, mau 7", tags.TrackNo)
	}
	if tags.Year != 2019 {
		t.Errorf("year = %d", tags.Year)
	}
	if tags.SampleRate != 44100 || tags.BitDepth != 16 || tags.Channels != 2 {
		t.Errorf("kualitas = %d Hz %d bit %d ch", tags.SampleRate, tags.BitDepth, tags.Channels)
	}
	if tags.DurationMS != 214000 {
		t.Errorf("durasi = %d ms, mau 214000", tags.DurationMS)
	}
}

func TestReadTagsAACIsNotLossless(t *testing.T) {
	data := makeMP4(t, "mp4a", 44100, 16, 2, 1000, map[string]string{"\xa9nam": "Radio"}, "x")
	tags, err := ReadTags(bytesReaderAt(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.Codec != CodecAAC {
		t.Fatalf("codec = %q, mau aac", tags.Codec)
	}
	if tags.BitDepth != 0 {
		t.Errorf("bit depth AAC = %d, mau 0 (tidak ada arti)", tags.BitDepth)
	}
}

func TestReadTagsRejectsJunk(t *testing.T) {
	junk := []byte("ID3\x04\x00\x00\x00\x00\x00\x00")
	if _, err := ReadTags(bytesReaderAt(junk), int64(len(junk))); err == nil {
		t.Fatal("berkas non-FLAC/MP4 harus ditolak")
	}
	// FLAC terpotong: header blok menyebut panjang yang tidak ada.
	broken := append([]byte("fLaC"), 0x00, 0xff, 0xff, 0xff)
	if _, err := ReadTags(bytesReaderAt(broken), int64(len(broken))); err == nil {
		t.Fatal("FLAC terpotong harus menghasilkan error, bukan panic")
	}
}

func TestReadTagsIsBounded(t *testing.T) {
	// Header blok menyebut 8 MiB tag: parser harus menolak sebelum membaca
	// sebanyak itu, bukan mencoba mengalokasikannya.
	head := append([]byte("fLaC"), 0x84, 0x80, 0x00, 0x00)
	data := append(head, make([]byte, 64)...)
	if _, err := ReadTags(bytesReaderAt(data), int64(len(data))); err == nil {
		t.Fatal("blok melebihi batas harus ditolak")
	}
}
