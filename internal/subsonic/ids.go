package subsonic

import (
	"encoding/base64"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/efzynx/banksal/internal/store"
)

const (
	folderAll      = 1
	folderGlobal   = 2
	folderPersonal = 3

	artistIDPrefix = "ar:"
	albumIDPrefix  = "al:"
)

// musicFoldersList adalah 3 folder virtual BANKSAL Hybrid pada OpenSubsonic.
var musicFoldersList = []MusicFolder{
	{ID: folderAll, Name: "Semua Pustaka"},
	{ID: folderGlobal, Name: "Katalog Global"},
	{ID: folderPersonal, Name: "Vault Pribadi"},
}

func scopeFromMusicFolder(raw string) (store.ScopeFilter, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return store.ScopeAll, true
	}
	switch raw {
	case "1":
		return store.ScopeAll, true
	case "2":
		return store.ScopeGlobal, true
	case "3":
		return store.ScopePersonal, true
	default:
		return "", false
	}
}

func encodeArtistID(artist string) string {
	return artistIDPrefix + base64.RawURLEncoding.EncodeToString([]byte(artist))
}

func decodeArtistID(id string) (string, bool) {
	if !strings.HasPrefix(id, artistIDPrefix) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, artistIDPrefix))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

func encodeAlbumID(artist, album string) string {
	if strings.TrimSpace(album) == "" {
		album = store.DefaultAlbumLabel
	}
	return albumIDPrefix + base64.RawURLEncoding.EncodeToString([]byte(artist+"\x00"+album))
}

func decodeAlbumID(id string) (artist, album string, ok bool) {
	if !strings.HasPrefix(id, albumIDPrefix) {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, albumIDPrefix))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(raw), "\x00", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func trackPrimaryArtist(t store.Track) string {
	if a := strings.TrimSpace(t.AlbumArtist); a != "" {
		return a
	}
	return strings.TrimSpace(t.Artist)
}

func trackAlbumName(t store.Track) string {
	if alb := strings.TrimSpace(t.Album); alb != "" {
		return alb
	}
	return store.DefaultAlbumLabel
}

func formatISO8601(unixSec int64) string {
	if unixSec <= 0 {
		return ""
	}
	return time.Unix(unixSec, 0).UTC().Format(time.RFC3339)
}

func codecMimeAndSuffix(codec, path string) (mime, suffix string) {
	c := strings.ToLower(strings.TrimSpace(codec))
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	switch {
	case c == "flac" || ext == "flac":
		return "audio/flac", "flac"
	case c == "alac" || c == "aac" || ext == "m4a" || ext == "mp4":
		return "audio/mp4", "m4a"
	case c == "mp3" || ext == "mp3":
		return "audio/mpeg", "mp3"
	case c == "opus" || ext == "opus":
		return "audio/ogg", "opus"
	case ext == "ogg" || ext == "oga":
		return "audio/ogg", "ogg"
	case c == "wav" || c == "pcm" || ext == "wav":
		return "audio/wav", "wav"
	default:
		if ext != "" {
			return "application/octet-stream", ext
		}
		return "application/octet-stream", "flac"
	}
}

func toChild(t store.Track, starred bool) Child {
	primaryArtist := trackPrimaryArtist(t)
	albumName := trackAlbumName(t)
	albumID := encodeAlbumID(primaryArtist, albumName)
	artistID := encodeArtistID(primaryArtist)
	mime, suffix := codecMimeAndSuffix(t.Codec, t.Path)

	// Subsonic bitRate dinyatakan dalam kbps; store.Track.Bitrate dalam bps.
	bitrateKbps := t.Bitrate
	if bitrateKbps > 10000 {
		bitrateKbps = (bitrateKbps + 500) / 1000
	}

	c := Child{
		ID:           t.ID,
		Parent:       albumID,
		IsDir:        false,
		Title:        t.Title,
		Album:        t.Album,
		Artist:       t.Artist,
		Track:        t.TrackNo,
		DiscNumber:   t.DiscNo,
		Year:         t.Year,
		CoverArt:     t.CoverHash,
		Size:         t.SizeBytes,
		ContentType:  mime,
		Suffix:       suffix,
		Duration:     t.DurationSeconds(),
		BitRate:      bitrateKbps,
		BitDepth:     t.BitDepth,
		SamplingRate: t.SampleRate,
		ChannelCount: t.Channels,
		Path:         t.Path,
		Created:      formatISO8601(t.AddedAt),
		AlbumID:      albumID,
		ArtistID:     artistID,
		Type:         "music",
		MediaType:    "song",
	}
	if starred {
		c.Starred = formatISO8601(t.UpdatedAt)
		if c.Starred == "" {
			c.Starred = time.Now().UTC().Format(time.RFC3339)
		}
	}
	return c
}

func toAlbumID3(a store.AlbumSummary) AlbumID3 {
	durSec := int64(0)
	if a.DurationMS > 0 {
		durSec = (a.DurationMS + 500) / 1000
	}
	return AlbumID3{
		ID:        encodeAlbumID(a.Artist, a.Album),
		Name:      a.Album,
		Title:     a.Album,
		Artist:    a.Artist,
		ArtistID:  encodeArtistID(a.Artist),
		CoverArt:  a.CoverHash,
		SongCount: a.TrackCount,
		Duration:  durSec,
		Created:   formatISO8601(a.AddedAt),
		Year:      a.Year,
		IsDir:     true,
	}
}

func toArtistID3(a store.ArtistSummary) ArtistID3 {
	return ArtistID3{
		ID:         encodeArtistID(a.Artist),
		Name:       a.Artist,
		CoverArt:   a.CoverHash,
		AlbumCount: a.AlbumCount,
	}
}

func indexBucketName(name string) string {
	trimmed := strings.TrimSpace(name)
	for _, prefix := range []string{"The ", "the ", "THE "} {
		if strings.HasPrefix(trimmed, prefix) && len(trimmed) > len(prefix) {
			trimmed = strings.TrimSpace(trimmed[len(prefix):])
			break
		}
	}
	for _, r := range trimmed {
		if unicode.IsLetter(r) {
			u := unicode.ToUpper(r)
			if u >= 'A' && u <= 'Z' {
				return string(u)
			}
			return "#"
		}
		break
	}
	return "#"
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
