package library

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// maxLyricsBytes membatasi ukuran lirik per track agar tag korup atau berkas
// .lrc raksasa tidak membengkakkan SQLite.
const maxLyricsBytes = 64 << 10

// LyricLine adalah satu baris lirik sinkron hasil parsing timestamp LRC.
type LyricLine struct {
	TimeMS int64  `json:"time_ms"`
	Text   string `json:"text"`
}

// lrcTagRe mencocokkan timestamp LRC baku: [mm:ss], [mm:ss.xx], [mm:ss.xxx].
var lrcTagRe = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)

// enhancedLRCTagRe mencocokkan timestamp kata inline format Enhanced LRC / Apple
// Music TTML-to-LRC: <00:16.864>, <01:02.50>, <00:19>.
var enhancedLRCTagRe = regexp.MustCompile(`<\d{1,3}:\d{2}(?:[.:]\d{1,3})?>`)

// speakerPrefixRe mencocokkan penanda vokalis di awal baris (v1:, v2:, bg:).
var speakerPrefixRe = regexp.MustCompile(`(?i)^\s*(?:v\d+|bg)\s*:\s*`)

var multiSpaceRe = regexp.MustCompile(`[ \t]{2,}`)

// CleanLyricLine membersihkan tag Enhanced LRC (<mm:ss.xxx>) dan awalan vokalis
// (v1:, v2:, bg:) agar baris lirik rapi di seluruh pemutar.
func CleanLyricLine(raw string) string {
	s := enhancedLRCTagRe.ReplaceAllString(raw, "")
	s = speakerPrefixRe.ReplaceAllString(s, "")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// CleanLyrics menormalkan baris baru (\r\n dan \r → \n), membuang karakter
// kontrol berbahaya, membatasi panjang, dan mendeteksi apakah lirik berisi
// timestamp LRC sinkron.
func CleanLyrics(raw string) (text string, synced bool) {
	if raw == "" {
		return "", false
	}
	// Buang UTF-8 BOM bila ada (umum pada file .lrc buatan Windows).
	raw = strings.TrimPrefix(raw, "\uFEFF")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")

	var b strings.Builder
	if len(raw) > maxLyricsBytes {
		raw = raw[:maxLyricsBytes]
	}
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return "", false
	}
	return cleaned, len(ParseLRC(cleaned)) > 0
}

// ParseLRC mem-parse format LRC menjadi daftar LyricLine terurut kronologis.
// Mendukung beberapa timestamp dalam satu baris (mis. "[00:12.00][01:02.50]Reff").
// Mengembalikan nil bila teks tidak memuat timestamp LRC yang valid.
func ParseLRC(raw string) []LyricLine {
	if raw == "" || !strings.Contains(raw, "[") {
		return nil
	}
	var out []LyricLine
	for _, line := range strings.Split(raw, "\n") {
		matches := lrcTagRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		// Teks lirik berada setelah timestamp terakhir pada baris tersebut.
		lastEnd := matches[len(matches)-1][1]
		body := CleanLyricLine(line[lastEnd:])
		for _, m := range matches {
			minStr := line[m[2]:m[3]]
			secStr := line[m[4]:m[5]]
			mins, err1 := strconv.ParseInt(minStr, 10, 64)
			secs, err2 := strconv.ParseInt(secStr, 10, 64)
			if err1 != nil || err2 != nil || secs >= 60 {
				continue
			}
			var ms int64
			if m[6] >= 0 && m[7] > m[6] {
				frac := line[m[6]:m[7]]
				v, err := strconv.ParseInt(frac, 10, 64)
				if err == nil {
					switch len(frac) {
					case 1:
						ms = v * 100
					case 2:
						ms = v * 10
					default:
						ms = v
					}
				}
			}
			out = append(out, LyricLine{
				TimeMS: (mins*60+secs)*1000 + ms,
				Text:   body,
			})
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].TimeMS < out[j].TimeMS
	})
	return out
}

// ReadSidecarLRC membaca berkas .lrc pendamping dengan nama dasar sama di
// direktori yang sama dengan audioPath (mis. "01. Lagu.flac" → "01. Lagu.lrc").
func ReadSidecarLRC(audioPath string) (text string, synced bool, ok bool) {
	if strings.TrimSpace(audioPath) == "" {
		return "", false, false
	}
	ext := filepath.Ext(audioPath)
	base := strings.TrimSuffix(audioPath, ext)
	for _, candidate := range []string{base + ".lrc", base + ".LRC"} {
		st, err := os.Stat(candidate)
		if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxLyricsBytes {
			continue
		}
		raw, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		cleaned, isSynced := CleanLyrics(string(raw))
		if cleaned != "" {
			return cleaned, isSynced, true
		}
	}
	return "", false, false
}
