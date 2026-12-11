// Package subsonic mengimplementasikan lapisan kompatibilitas OpenSubsonic 1.16.1
// (/rest/*) agar BANKSAL v2 dapat dipakai langsung dari klien pihak ketiga
// (Symfonium, Tempo, Amperfy, Arpeggi, Feishin, Supersonic) dengan isolasi
// pustaka Hybrid (Global + Vault Pribadi + BYO R2) dan direct 302 presigned R2.
package subsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"regexp"
	"strings"
)

const (
	// APIVersion adalah versi protokol OpenSubsonic/Subsonic yang diiklankan.
	APIVersion = "1.16.1"
	// ServerType adalah identitas implementasi server pada envelope OpenSubsonic.
	ServerType = "BANKSAL"
	// XMLNamespace adalah namespace baku Subsonic REST API.
	XMLNamespace = "http://subsonic.org/restapi"
)

// Kode error standar Subsonic / OpenSubsonic REST API.
const (
	ErrGeneric          = 0
	ErrMissingParam     = 10
	ErrClientUpgrade    = 20
	ErrServerUpgrade    = 30
	ErrWrongCredentials = 40
	ErrAuthNotSupported = 42
	ErrConflictingAuth  = 43
	ErrInvalidAPIKey    = 44
	ErrNotAuthorized    = 50
	ErrNotFound         = 70
)

// Response adalah envelope utama OpenSubsonic yang bisa diserialisasi ke XML
// maupun JSON dari satu struktur tunggal.
type Response struct {
	XMLName       xml.Name `xml:"http://subsonic.org/restapi subsonic-response" json:"-"`
	Status        string   `xml:"status,attr" json:"status"`
	Version       string   `xml:"version,attr" json:"version"`
	Type          string   `xml:"type,attr" json:"type"`
	ServerVersion string   `xml:"serverVersion,attr" json:"serverVersion"`
	OpenSubsonic  bool     `xml:"openSubsonic,attr" json:"openSubsonic"`

	Error                  *ErrorBody              `xml:"error,omitempty" json:"error,omitempty"`
	License                *License                `xml:"license,omitempty" json:"license,omitempty"`
	OpenSubsonicExtensions []OpenSubsonicExtension `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
	TokenInfo              *TokenInfo              `xml:"tokenInfo,omitempty" json:"tokenInfo,omitempty"`
	User                   *UserInfo               `xml:"user,omitempty" json:"user,omitempty"`
	MusicFolders           *MusicFolders           `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Genres                 *Genres                 `xml:"genres,omitempty" json:"genres,omitempty"`
	Indexes                *Indexes                `xml:"indexes,omitempty" json:"indexes,omitempty"`
	Artists                *ArtistsID3             `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist                 *ArtistWithAlbumsID3    `xml:"artist,omitempty" json:"artist,omitempty"`
	Album                  *AlbumWithSongsID3      `xml:"album,omitempty" json:"album,omitempty"`
	Song                   *Child                  `xml:"song,omitempty" json:"song,omitempty"`
	AlbumList              *AlbumList              `xml:"albumList,omitempty" json:"albumList,omitempty"`
	AlbumList2             *AlbumList              `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	RandomSongs            *Songs                  `xml:"randomSongs,omitempty" json:"randomSongs,omitempty"`
	SearchResult2          *SearchResult           `xml:"searchResult2,omitempty" json:"searchResult2,omitempty"`
	SearchResult3          *SearchResult           `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	Playlists              *Playlists              `xml:"playlists,omitempty" json:"playlists,omitempty"`
	Playlist               *PlaylistWithSongs      `xml:"playlist,omitempty" json:"playlist,omitempty"`
	Starred                *Starred                `xml:"starred,omitempty" json:"starred,omitempty"`
	Starred2               *Starred                `xml:"starred2,omitempty" json:"starred2,omitempty"`
	LyricsList             *LyricsList             `xml:"lyricsList,omitempty" json:"lyricsList,omitempty"`
	Lyrics                 *LegacyLyrics           `xml:"lyrics,omitempty" json:"lyrics,omitempty"`
}

type jsonWrapper struct {
	SubsonicResponse Response `json:"subsonic-response"`
}

type ErrorBody struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr" json:"message"`
}

type License struct {
	Valid bool   `xml:"valid,attr" json:"valid"`
	Email string `xml:"email,attr,omitempty" json:"email,omitempty"`
}

type OpenSubsonicExtension struct {
	Name     string `xml:"name,attr" json:"name"`
	Versions []int  `xml:"versions" json:"versions"`
}

type TokenInfo struct {
	Username string `xml:"username,attr" json:"username"`
}

type UserInfo struct {
	Username            string `xml:"username,attr" json:"username"`
	ScrobblingEnabled   bool   `xml:"scrobblingEnabled,attr" json:"scrobblingEnabled"`
	AdminRole           bool   `xml:"adminRole,attr" json:"adminRole"`
	SettingsRole        bool   `xml:"settingsRole,attr" json:"settingsRole"`
	DownloadRole        bool   `xml:"downloadRole,attr" json:"downloadRole"`
	UploadRole          bool   `xml:"uploadRole,attr" json:"uploadRole"`
	PlaylistRole        bool   `xml:"playlistRole,attr" json:"playlistRole"`
	CoverArtRole        bool   `xml:"coverArtRole,attr" json:"coverArtRole"`
	CommentRole         bool   `xml:"commentRole,attr" json:"commentRole"`
	PodcastRole         bool   `xml:"podcastRole,attr" json:"podcastRole"`
	StreamRole          bool   `xml:"streamRole,attr" json:"streamRole"`
	JukeboxRole         bool   `xml:"jukeboxRole,attr" json:"jukeboxRole"`
	ShareRole           bool   `xml:"shareRole,attr" json:"shareRole"`
	VideoConversionRole bool   `xml:"videoConversionRole,attr" json:"videoConversionRole"`
	Folders             []int  `xml:"folder,omitempty" json:"folder,omitempty"`
}

type MusicFolders struct {
	MusicFolder []MusicFolder `xml:"musicFolder,omitempty" json:"musicFolder"`
}

type MusicFolder struct {
	ID   int    `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type Genres struct {
	Genre []Genre `xml:"genre,omitempty" json:"genre"`
}

type Genre struct {
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
	Value      string `xml:",chardata" json:"value"`
}

type Indexes struct {
	LastModified    int64         `xml:"lastModified,attr" json:"lastModified"`
	IgnoredArticles string        `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []ArtistIndex `xml:"index,omitempty" json:"index"`
}

type ArtistsID3 struct {
	IgnoredArticles string        `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []ArtistIndex `xml:"index,omitempty" json:"index"`
}

type ArtistIndex struct {
	Name   string      `xml:"name,attr" json:"name"`
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist"`
}

type ArtistID3 struct {
	ID         string `xml:"id,attr" json:"id"`
	Name       string `xml:"name,attr" json:"name"`
	CoverArt   string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
}

type ArtistWithAlbumsID3 struct {
	ID         string     `xml:"id,attr" json:"id"`
	Name       string     `xml:"name,attr" json:"name"`
	CoverArt   string     `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	AlbumCount int        `xml:"albumCount,attr" json:"albumCount"`
	Album      []AlbumID3 `xml:"album,omitempty" json:"album"`
}

type AlbumID3 struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Title     string `xml:"title,attr,omitempty" json:"title,omitempty"`
	Artist    string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID  string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int64  `xml:"duration,attr" json:"duration"`
	Created   string `xml:"created,attr,omitempty" json:"created,omitempty"`
	Year      int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	IsDir     bool   `xml:"isDir,attr,omitempty" json:"isDir,omitempty"`
}

type AlbumWithSongsID3 struct {
	ID        string  `xml:"id,attr" json:"id"`
	Name      string  `xml:"name,attr" json:"name"`
	Artist    string  `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID  string  `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt  string  `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount int     `xml:"songCount,attr" json:"songCount"`
	Duration  int64   `xml:"duration,attr" json:"duration"`
	Created   string  `xml:"created,attr,omitempty" json:"created,omitempty"`
	Year      int     `xml:"year,attr,omitempty" json:"year,omitempty"`
	Song      []Child `xml:"song,omitempty" json:"song"`
}

type AlbumList struct {
	Album []AlbumID3 `xml:"album,omitempty" json:"album"`
}

type Songs struct {
	Song []Child `xml:"song,omitempty" json:"song"`
}

type Child struct {
	ID           string `xml:"id,attr" json:"id"`
	Parent       string `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir        bool   `xml:"isDir,attr" json:"isDir"`
	Title        string `xml:"title,attr" json:"title"`
	Album        string `xml:"album,attr,omitempty" json:"album,omitempty"`
	Artist       string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Track        int    `xml:"track,attr,omitempty" json:"track,omitempty"`
	DiscNumber   int    `xml:"discNumber,attr,omitempty" json:"discNumber,omitempty"`
	Year         int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	CoverArt     string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Size         int64  `xml:"size,attr,omitempty" json:"size,omitempty"`
	ContentType  string `xml:"contentType,attr,omitempty" json:"contentType,omitempty"`
	Suffix       string `xml:"suffix,attr,omitempty" json:"suffix,omitempty"`
	Duration     int64  `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	BitRate      int64  `xml:"bitRate,attr,omitempty" json:"bitRate,omitempty"`
	BitDepth     int    `xml:"bitDepth,attr,omitempty" json:"bitDepth,omitempty"`
	SamplingRate int    `xml:"samplingRate,attr,omitempty" json:"samplingRate,omitempty"`
	ChannelCount int    `xml:"channelCount,attr,omitempty" json:"channelCount,omitempty"`
	Path         string `xml:"path,attr,omitempty" json:"path,omitempty"`
	Created      string `xml:"created,attr,omitempty" json:"created,omitempty"`
	AlbumID      string `xml:"albumId,attr,omitempty" json:"albumId,omitempty"`
	ArtistID     string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	Type         string `xml:"type,attr,omitempty" json:"type,omitempty"`
	MediaType    string `xml:"mediaType,attr,omitempty" json:"mediaType,omitempty"`
	Starred      string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
}

type SearchResult struct {
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist"`
	Album  []AlbumID3  `xml:"album,omitempty" json:"album"`
	Song   []Child     `xml:"song,omitempty" json:"song"`
}

type Playlists struct {
	Playlist []PlaylistSummary `xml:"playlist,omitempty" json:"playlist"`
}

type PlaylistSummary struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Comment   string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string `xml:"owner,attr" json:"owner"`
	Public    bool   `xml:"public,attr" json:"public"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int64  `xml:"duration,attr" json:"duration"`
	Created   string `xml:"created,attr" json:"created"`
	Changed   string `xml:"changed,attr" json:"changed"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
}

type PlaylistWithSongs struct {
	ID        string  `xml:"id,attr" json:"id"`
	Name      string  `xml:"name,attr" json:"name"`
	Comment   string  `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string  `xml:"owner,attr" json:"owner"`
	Public    bool    `xml:"public,attr" json:"public"`
	SongCount int     `xml:"songCount,attr" json:"songCount"`
	Duration  int64   `xml:"duration,attr" json:"duration"`
	Created   string  `xml:"created,attr" json:"created"`
	Changed   string  `xml:"changed,attr" json:"changed"`
	CoverArt  string  `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Entry     []Child `xml:"entry,omitempty" json:"entry"`
}

type Starred struct {
	Artist []ArtistID3 `xml:"artist,omitempty" json:"artist"`
	Album  []AlbumID3  `xml:"album,omitempty" json:"album"`
	Song   []Child     `xml:"song,omitempty" json:"song"`
}

type LyricsList struct {
	StructuredLyrics []StructuredLyrics `xml:"structuredLyrics,omitempty" json:"structuredLyrics"`
}

type StructuredLyrics struct {
	DisplayArtist string                `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayTitle  string                `xml:"displayTitle,attr,omitempty" json:"displayTitle,omitempty"`
	Lang          string                `xml:"lang,attr" json:"lang"`
	Synced        bool                  `xml:"synced,attr" json:"synced"`
	Line          []StructuredLyricLine `xml:"line,omitempty" json:"line"`
}

type StructuredLyricLine struct {
	Start *int64 `xml:"start,attr,omitempty" json:"start,omitempty"`
	Value string `xml:",chardata" json:"value"`
}

type LegacyLyrics struct {
	Artist string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Title  string `xml:"title,attr,omitempty" json:"title,omitempty"`
	Value  string `xml:",chardata" json:"value,omitempty"`
}

var jsonpCallbackRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]{0,63}$`)

func (s *Server) okResponse() Response {
	return Response{
		Status:        "ok",
		Version:       APIVersion,
		Type:          ServerType,
		ServerVersion: s.version,
		OpenSubsonic:  true,
	}
}

func (s *Server) writeOK(w http.ResponseWriter, params paramBag, resp Response) {
	if resp.Status == "" {
		resp.Status = "ok"
	}
	if resp.Version == "" {
		resp.Version = APIVersion
	}
	if resp.Type == "" {
		resp.Type = ServerType
	}
	if resp.ServerVersion == "" {
		resp.ServerVersion = s.version
	}
	resp.OpenSubsonic = true
	s.writeEnvelope(w, params, resp)
}

func (s *Server) writeError(w http.ResponseWriter, params paramBag, code int, msg string) {
	resp := Response{
		Status:        "failed",
		Version:       APIVersion,
		Type:          ServerType,
		ServerVersion: s.version,
		OpenSubsonic:  true,
		Error: &ErrorBody{
			Code:    code,
			Message: msg,
		},
	}
	s.writeEnvelope(w, params, resp)
}

func (s *Server) writeEnvelope(w http.ResponseWriter, params paramBag, resp Response) {
	w.Header().Set("Cache-Control", "no-store")
	format := strings.ToLower(strings.TrimSpace(params.get("f")))
	switch format {
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(jsonWrapper{SubsonicResponse: resp})
	case "jsonp":
		cb := strings.TrimSpace(params.get("callback"))
		if !jsonpCallbackRe.MatchString(cb) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(jsonWrapper{SubsonicResponse: resp})
			return
		}
		b, err := json.Marshal(jsonWrapper{SubsonicResponse: resp})
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(cb))
		_, _ = w.Write([]byte("("))
		_, _ = w.Write(b)
		_, _ = w.Write([]byte(");"))
	default: // xml (default resmi spesifikasi Subsonic)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(xml.Header))
		_ = xml.NewEncoder(w).Encode(resp)
	}
}
