package subsonic

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// What the Subsonic API answers, as JSON, of what the source reads.

// id is an ID, which servers give as a string or, some of them, a number.
type id string

func (v *id) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*v = id(s)
		return nil
	}
	if string(b) == "null" {
		*v = ""
		return nil
	}
	*v = id(strings.TrimSpace(string(b)))
	return nil
}

// many is a list, which older servers give as a lone object when it has one
// thing in it.
type many[T any] []T

func (m *many[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '{' {
		var one T
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		*m = many[T]{one}
		return nil
	}
	var all []T
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*m = all
	return nil
}

type envelope struct {
	Response response `json:"subsonic-response"`
}

type response struct {
	Status       string    `json:"status"`
	Error        *apiError `json:"error"`
	OpenSubsonic bool      `json:"openSubsonic"`

	User                   *struct{ Username string } `json:"user"`
	OpenSubsonicExtensions many[extension]            `json:"openSubsonicExtensions"`

	SearchResult3 *lists   `json:"searchResult3"`
	Starred2      *lists   `json:"starred2"`
	AlbumList2    *lists   `json:"albumList2"`
	RandomSongs   *lists   `json:"randomSongs"`
	TopSongs      *lists   `json:"topSongs"`
	SimilarSongs  *lists   `json:"similarSongs"`
	SimilarSongs2 *lists   `json:"similarSongs2"`
	Artists       *indexes `json:"artists"`
	Genres        *struct {
		Genre many[genre] `json:"genre"`
	} `json:"genres"`
	MusicFolders *struct {
		MusicFolder many[idName] `json:"musicFolder"`
	} `json:"musicFolders"`
	Song      *song      `json:"song"`
	Album     *album     `json:"album"`
	Artist    *artist    `json:"artist"`
	Playlist  *playlist  `json:"playlist"`
	Playlists *playlists `json:"playlists"`
	Lyrics    *struct {
		Artist string `json:"artist"`
		Title  string `json:"title"`
		Value  string `json:"value"`
	} `json:"lyrics"`
	LyricsList *struct {
		StructuredLyrics many[structuredLyrics] `json:"structuredLyrics"`
	} `json:"lyricsList"`
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type extension struct {
	Name     string `json:"name"`
	Versions []int  `json:"versions"`
}

// lists is what several calls answer: songs, albums and artists.
type lists struct {
	Song   many[song]   `json:"song"`
	Album  many[album]  `json:"album"`
	Artist many[artist] `json:"artist"`
}

type indexes struct {
	Index many[struct {
		Artist many[artist] `json:"artist"`
	}] `json:"index"`
}

type idName struct {
	ID   id     `json:"id"`
	Name string `json:"name"`
}

type replayGain struct {
	TrackGain float64 `json:"trackGain"`
	TrackPeak float64 `json:"trackPeak"`
	AlbumGain float64 `json:"albumGain"`
	AlbumPeak float64 `json:"albumPeak"`
}

type song struct {
	ID             id           `json:"id"`
	Title          string       `json:"title"`
	Album          string       `json:"album"`
	AlbumID        id           `json:"albumId"`
	Artist         string       `json:"artist"`
	ArtistID       id           `json:"artistId"`
	Artists        many[idName] `json:"artists"`
	Duration       float64      `json:"duration"` // seconds
	CoverArt       id           `json:"coverArt"`
	Suffix         string       `json:"suffix"`
	BitRate        int          `json:"bitRate"` // kbps
	Size           int64        `json:"size"`
	Year           int          `json:"year"`
	Starred        string       `json:"starred"`
	ExplicitStatus string       `json:"explicitStatus"`
	ReplayGain     *replayGain  `json:"replayGain"`
}

type genre struct {
	Value      string `json:"value"`
	AlbumCount int    `json:"albumCount"`
}

type date struct {
	Year  int `json:"year"`
	Month int `json:"month"`
	Day   int `json:"day"`
}

type album struct {
	ID          id           `json:"id"`
	Name        string       `json:"name"`
	Title       string       `json:"title"` // of the older calls
	Artist      string       `json:"artist"`
	ArtistID    id           `json:"artistId"`
	Artists     many[idName] `json:"artists"`
	CoverArt    id           `json:"coverArt"`
	Year        int          `json:"year"`
	ReleaseDate *date        `json:"releaseDate"`
	Starred     string       `json:"starred"`
	Song        many[song]   `json:"song"`
}

type artist struct {
	ID             id          `json:"id"`
	Name           string      `json:"name"`
	CoverArt       id          `json:"coverArt"`
	ArtistImageURL string      `json:"artistImageUrl"`
	Starred        string      `json:"starred"`
	Album          many[album] `json:"album"`
}

type playlist struct {
	ID        id         `json:"id"`
	Name      string     `json:"name"`
	Comment   string     `json:"comment"`
	Owner     string     `json:"owner"`
	SongCount int        `json:"songCount"`
	CoverArt  id         `json:"coverArt"`
	Readonly  bool       `json:"readonly"`
	Entry     many[song] `json:"entry"`
}

type playlists struct {
	Playlist many[playlist] `json:"playlist"`
}

type structuredLyrics struct {
	Kind   string  `json:"kind"` // main, translation or pronunciation; none is main
	Lang   string  `json:"lang"`
	Synced bool    `json:"synced"`
	Offset float64 `json:"offset"` // milliseconds sooner
	Line   many[struct {
		Start *float64 `json:"start"` // milliseconds
		Value string   `json:"value"`
	}] `json:"line"`
}

func (d *date) String() string {
	if d == nil || d.Year == 0 {
		return ""
	}
	s := strconv.Itoa(d.Year)
	if d.Month > 0 {
		s += "-" + pad2(d.Month)
		if d.Day > 0 {
			s += "-" + pad2(d.Day)
		}
	}
	return s
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
