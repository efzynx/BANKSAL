package library

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/efzynx/banksal/internal/store"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeFLACPicturePayload(picType uint32, mime string, imgData []byte) []byte {
	out := make([]byte, 0, 32+len(mime)+len(imgData))
	out = binary.BigEndian.AppendUint32(out, picType)
	out = binary.BigEndian.AppendUint32(out, uint32(len(mime)))
	out = append(out, mime...)
	out = binary.BigEndian.AppendUint32(out, 0) // descLen
	out = binary.BigEndian.AppendUint32(out, 0) // width
	out = binary.BigEndian.AppendUint32(out, 0) // height
	out = binary.BigEndian.AppendUint32(out, 0) // depth
	out = binary.BigEndian.AppendUint32(out, 0) // colors
	out = binary.BigEndian.AppendUint32(out, uint32(len(imgData)))
	out = append(out, imgData...)
	return out
}

func makeFLACWithPictures(t *testing.T, comments [][2]string, pictures [][]byte, tail string) []byte {
	t.Helper()
	const rate, depth, channels, totalSamples = 48000, 24, 2, 48000 * 165
	si := make([]byte, 34)
	packed := uint64(rate)<<44 | uint64(channels-1)<<41 | uint64(depth-1)<<36 | uint64(totalSamples)
	binary.BigEndian.PutUint64(si[10:18], packed)

	vendor := "banksal-test"
	vb := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	vb = append(vb, vendor...)
	vb = binary.LittleEndian.AppendUint32(vb, uint32(len(comments)))
	for _, c := range comments {
		entry := c[0] + "=" + c[1]
		vb = binary.LittleEndian.AppendUint32(vb, uint32(len(entry)))
		vb = append(vb, entry...)
	}

	out := []byte("fLaC")
	// STREAMINFO (type 0)
	out = append(out, 0x00, 0x00, 0x00, byte(len(si)))
	out = append(out, si...)
	// VORBIS_COMMENT (type 4)
	vcFlag := byte(0x04)
	if len(pictures) == 0 {
		vcFlag |= 0x80
	}
	out = append(out, vcFlag, byte(len(vb)>>16), byte(len(vb)>>8), byte(len(vb)))
	out = append(out, vb...)
	// PICTURE blocks (type 6)
	for i, pic := range pictures {
		flag := byte(0x06)
		if i == len(pictures)-1 {
			flag |= 0x80
		}
		out = append(out, flag, byte(len(pic)>>16), byte(len(pic)>>8), byte(len(pic)))
		out = append(out, pic...)
	}
	return append(out, []byte(tail)...)
}

func TestReadTagsFLACCoverAndISRC(t *testing.T) {
	back := makeTestPNG(t, 16, 16, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	front := makeTestJPEG(t, 32, 32, color.RGBA{R: 220, G: 40, B: 60, A: 255})

	data := makeFLACWithPictures(t, [][2]string{
		{"TITLE", "bye"},
		{"ARTIST", "Ariana Grande"},
		{"ALBUM", "eternal sunshine"},
		{"ISRC", "USUM72401001"},
	}, [][]byte{
		makeFLACPicturePayload(4, "image/png", back),   // Back cover
		makeFLACPicturePayload(3, "image/jpeg", front), // Front cover (harus menang)
	}, "audio-bye")

	tags, err := ReadTags(bytesReaderAt(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.ISRC != "USUM72401001" {
		t.Fatalf("ISRC = %q, mau USUM72401001", tags.ISRC)
	}
	if tags.CoverMime != "image/jpeg" {
		t.Fatalf("CoverMime = %q, mau image/jpeg (front cover)", tags.CoverMime)
	}
	if !bytes.Equal(tags.CoverData, front) {
		t.Fatalf("CoverData tidak cocok front cover")
	}
}

func TestReadTagsFLACBase64VorbisPictureFallback(t *testing.T) {
	front := makeTestPNG(t, 20, 20, color.RGBA{R: 90, G: 180, B: 240, A: 255})
	encoded := base64.StdEncoding.EncodeToString(makeFLACPicturePayload(3, "image/png", front))

	data := makeFLACWithPictures(t, [][2]string{
		{"TITLE", "dandelion"},
		{"ARTIST", "Ariana Grande"},
		{"METADATA_BLOCK_PICTURE", encoded},
	}, nil, "audio-dandelion")

	tags, err := ReadTags(bytesReaderAt(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.CoverMime != "image/png" || !bytes.Equal(tags.CoverData, front) {
		t.Fatalf("fallback METADATA_BLOCK_PICTURE gagal: mime=%q len=%d", tags.CoverMime, len(tags.CoverData))
	}
}

func TestReadTagsMP4CoverAndFreeformISRC(t *testing.T) {
	img := makeTestJPEG(t, 24, 24, color.RGBA{R: 20, G: 200, B: 100, A: 255})

	// Susun MP4 dengan covr + freeform ISRC (----).
	base := makeMP4(t, "alac", 48000, 24, 2, 180000, map[string]string{
		"\xa9nam": "warm",
		"\xa9ART": "Ariana Grande",
	}, "audio-warm")

	// Buat MP4 utuh dengan atom covr dan ---- secara langsung di ilst.
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000)
	binary.BigEndian.PutUint32(mvhd[16:20], 180000)

	entry := make([]byte, 28)
	copy(entry[4:8], "alac")
	binary.BigEndian.PutUint16(entry[16:18], 2)
	binary.BigEndian.PutUint16(entry[18:20], 24)
	binary.BigEndian.PutUint32(entry[24:28], 48000<<16)
	binary.BigEndian.PutUint32(entry[0:4], uint32(len(entry)))

	stsd := atom("stsd", append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, entry...))
	mdhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mdhd[12:16], 1000)
	binary.BigEndian.PutUint32(mdhd[16:20], 180000)
	trak := atom("trak", atom("mdia", append(atom("mdhd", mdhd), atom("minf", atom("stbl", stsd))...)))

	ilst := append([]byte{}, atom("\xa9nam", dataAtom(1, []byte("warm")))...)
	ilst = append(ilst, atom("\xa9ART", dataAtom(1, []byte("Ariana Grande")))...)
	ilst = append(ilst, atom("covr", dataAtom(13, img))...)
	freeform := append(atom("mean", append([]byte{0, 0, 0, 0}, []byte("com.apple.iTunes")...)),
		atom("name", append([]byte{0, 0, 0, 0}, []byte("ISRC")...))...)
	freeform = append(freeform, dataAtom(1, []byte("USUM72500009"))...)
	ilst = append(ilst, atom("----", freeform)...)

	meta := atom("meta", append([]byte{0, 0, 0, 0}, atom("ilst", ilst)...))
	moov := atom("moov", append(append(atom("mvhd", mvhd), trak...), atom("udta", meta)...))
	mp4 := append(atom("ftyp", []byte("M4A \x00\x00\x00\x00M4A isom")), moov...)
	mp4 = append(mp4, atom("mdat", []byte("audio-warm"))...)
	_ = base

	tags, err := ReadTags(bytesReaderAt(mp4), int64(len(mp4)))
	if err != nil {
		t.Fatalf("ReadTags MP4: %v", err)
	}
	if tags.ISRC != "USUM72500009" {
		t.Fatalf("ISRC = %q, mau USUM72500009", tags.ISRC)
	}
	if tags.CoverMime != "image/jpeg" || !bytes.Equal(tags.CoverData, img) {
		t.Fatalf("covr MP4 gagal: mime=%q len=%d", tags.CoverMime, len(tags.CoverData))
	}
}

func TestNormalizeCoverDownscalesLargeImage(t *testing.T) {
	large := makeTestPNG(t, 1200, 1200, color.RGBA{R: 180, G: 60, B: 120, A: 255})
	cover, ok := normalizeCover(large)
	if !ok {
		t.Fatal("normalizeCover gagal pada PNG 1200x1200")
	}
	if cover.Mime != "image/jpeg" {
		t.Fatalf("Mime = %q, mau image/jpeg setelah downscale", cover.Mime)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(cover.Data))
	if err != nil {
		t.Fatalf("DecodeConfig hasil: %v", err)
	}
	if cfg.Width != coverMaxDim || cfg.Height != coverMaxDim {
		t.Fatalf("dimensi hasil = %dx%d, mau %dx%d", cfg.Width, cfg.Height, coverMaxDim, coverMaxDim)
	}
	if len(cover.Hash) != 64 {
		t.Fatalf("panjang hash = %d, mau 64", len(cover.Hash))
	}
}

func TestImportDeduplicatesAlbumCovers(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	art := makeTestJPEG(t, 64, 64, color.RGBA{R: 250, G: 45, B: 72, A: 255})
	pic := makeFLACPicturePayload(3, "image/jpeg", art)

	f1 := makeFLACWithPictures(t, [][2]string{
		{"TITLE", "bye"}, {"ARTIST", "Ariana Grande"}, {"ISRC", "USUM72400001"},
	}, [][]byte{pic}, "audio-1")
	f2 := makeFLACWithPictures(t, [][2]string{
		{"TITLE", "dandelion"}, {"ARTIST", "Ariana Grande"}, {"ISRC", "USUM72400002"},
	}, [][]byte{pic}, "audio-2")

	if err := os.WriteFile(filepath.Join(dir, "01.flac"), f1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "02.flac"), f2, 0o644); err != nil {
		t.Fatal(err)
	}

	stats, err := Import(context.Background(), db, ImportOptions{Dir: dir})
	if err != nil || stats.Inserted != 2 {
		t.Fatalf("Import = %+v err=%v", stats, err)
	}

	var coverRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM covers`).Scan(&coverRows); err != nil {
		t.Fatal(err)
	}
	if coverRows != 1 {
		t.Fatalf("jumlah baris covers = %d, mau 1 (terdeduplikasi antar lagu se-album)", coverRows)
	}

	tracks, err := store.SearchTracks(db, "ariana", 10)
	if err != nil || len(tracks) != 2 {
		t.Fatalf("SearchTracks = %d err=%v", len(tracks), err)
	}
	if tracks[0].CoverHash == "" || tracks[0].CoverHash != tracks[1].CoverHash {
		t.Fatalf("cover_hash tidak sama: %q vs %q", tracks[0].CoverHash, tracks[1].CoverHash)
	}
	if tracks[0].ISRC == "" || tracks[1].ISRC == "" {
		t.Fatalf("ISRC kosong: %+v", tracks)
	}
}
