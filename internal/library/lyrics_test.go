package library

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanLyricsAndParseLRC(t *testing.T) {
	raw := "\uFEFF[ar:Ariana Grande]\r\n[00:12.50]Baris pertama\r\n[00:05.10][01:02.005]Reff\r\n"
	cleaned, synced := CleanLyrics(raw)
	if !synced {
		t.Fatal("seharusnya terdeteksi sebagai lirik sinkron LRC")
	}
	lines := ParseLRC(cleaned)
	if len(lines) != 3 {
		t.Fatalf("len(lines) = %d, mau 3 (%+v)", len(lines), lines)
	}
	if lines[0].TimeMS != 5100 || lines[0].Text != "Reff" {
		t.Fatalf("baris 0 = %+v, mau 5100/Reff", lines[0])
	}
	if lines[1].TimeMS != 12500 || lines[1].Text != "Baris pertama" {
		t.Fatalf("baris 1 = %+v, mau 12500/Baris pertama", lines[1])
	}
	if lines[2].TimeMS != 62005 || lines[2].Text != "Reff" {
		t.Fatalf("baris 2 = %+v, mau 62005/Reff", lines[2])
	}

	plain, syncedPlain := CleanLyrics("Bait satu\nBait dua\x00")
	if syncedPlain {
		t.Fatal("lirik polos tidak boleh ditandai synced")
	}
	if plain != "Bait satu\nBait dua" {
		t.Fatalf("plain = %q", plain)
	}

	// Enhanced LRC / Apple Music word-sync & penanda vokalis (v1:, v2:, bg:) harus dibersihkan.
	enhanced := "[00:16.864]v1: <00:16.864>꾸<00:17.038>미<00:17.355>지 <00:17.600>않아 <00:17.995>Easy <00:18.469>peasy<00:19.185>\n[00:44.938]bg: <00:44.938>Hey!<00:45.343>\n"
	el := ParseLRC(enhanced)
	if len(el) != 2 {
		t.Fatalf("len(el) = %d, mau 2", len(el))
	}
	if el[0].Text != "꾸미지 않아 Easy peasy" {
		t.Fatalf("el[0].Text = %q, mau %q", el[0].Text, "꾸미지 않아 Easy peasy")
	}
	if el[1].Text != "Hey!" {
		t.Fatalf("el[1].Text = %q, mau %q", el[1].Text, "Hey!")
	}
}

func TestReadFLACEmbeddedLyrics(t *testing.T) {
	raw := buildFLACWithComments(t, []string{
		"TITLE=Dandelion",
		"ARTIST=Ariana Grande",
		"LYRICS=[00:01.20]Floating into the night\n[00:04.50]Clear as glass",
	})
	tags, err := ReadTags(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("ReadTags FLAC: %v", err)
	}
	if !tags.LyricsSynced {
		t.Fatal("tags.LyricsSynced = false, mau true")
	}
	lines := ParseLRC(tags.Lyrics)
	if len(lines) != 2 || lines[0].TimeMS != 1200 || lines[1].Text != "Clear as glass" {
		t.Fatalf("lirik FLAC tidak cocok: %+v", lines)
	}
}

func TestReadSidecarLRC(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "01. Kelana.flac")
	lrc := filepath.Join(dir, "01. Kelana.lrc")
	if err := os.WriteFile(audio, []byte("fLaC"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:10.00]Menyusuri jalan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	txt, synced, ok := ReadSidecarLRC(audio)
	if !ok || !synced || txt == "" {
		t.Fatalf("ReadSidecarLRC = (%q, %v, %v), mau synced=true ok=true", txt, synced, ok)
	}
}

func buildFLACWithComments(t *testing.T, comments []string) []byte {
	t.Helper()
	var vc bytes.Buffer
	vendor := []byte("banksal-test")
	_ = binary.Write(&vc, binary.LittleEndian, uint32(len(vendor)))
	vc.Write(vendor)
	_ = binary.Write(&vc, binary.LittleEndian, uint32(len(comments)))
	for _, c := range comments {
		_ = binary.Write(&vc, binary.LittleEndian, uint32(len(c)))
		vc.WriteString(c)
	}

	var out bytes.Buffer
	out.WriteString("fLaC")
	// STREAMINFO (34 byte)
	si := make([]byte, 34)
	packed := uint64(44100)<<44 | uint64(1)<<41 | uint64(15)<<36 | uint64(44100*60)
	binary.BigEndian.PutUint64(si[10:18], packed)
	out.Write([]byte{0x00, 0x00, 0x00, 34})
	out.Write(si)

	// VORBIS_COMMENT (last block = 0x80 | 4)
	vcBytes := vc.Bytes()
	out.Write([]byte{0x84, byte(len(vcBytes) >> 16), byte(len(vcBytes) >> 8), byte(len(vcBytes))})
	out.Write(vcBytes)
	return out.Bytes()
}
