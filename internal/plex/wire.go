package plex

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// The JSON plex.tv and a media server answer with. A server describes
// artists, albums, tracks and playlists with one shape, item, and each reader
// takes the fields its kind has.

// envelope is every answer of a media server.
type envelope struct {
	MediaContainer container `json:"MediaContainer"`
}

type container struct {
	Size              int         `json:"size"`
	TotalSize         int         `json:"totalSize"`
	Title1            string      `json:"title1"`
	MachineIdentifier string      `json:"machineIdentifier"`
	Metadata          []item      `json:"Metadata"`
	Directory         []directory `json:"Directory"`
	Hub               []hub       `json:"Hub"`
}

// directory is a library section.
type directory struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Type  string `json:"type"`
	// FastKey is the listing a filter's entry opens, such as a genre's.
	FastKey string `json:"fastKey"`
}

// hub is a shelf the server makes up, such as "More in Rock".
type hub struct {
	Title         string `json:"title"`
	Type          string `json:"type"`
	HubIdentifier string `json:"hubIdentifier"`
	Key           string `json:"key"`
	More          flag   `json:"more"`
	Metadata      []item `json:"Metadata"`
}

// item is an artist, an album, a track or a playlist.
type item struct {
	RatingKey             string  `json:"ratingKey"`
	Key                   string  `json:"key"`
	Type                  string  `json:"type"`
	Title                 string  `json:"title"`
	Summary               string  `json:"summary"`
	Thumb                 string  `json:"thumb"`
	Composite             string  `json:"composite"`
	ParentRatingKey       string  `json:"parentRatingKey"`
	ParentTitle           string  `json:"parentTitle"`
	ParentThumb           string  `json:"parentThumb"`
	GrandparentRatingKey  string  `json:"grandparentRatingKey"`
	GrandparentTitle      string  `json:"grandparentTitle"`
	GrandparentThumb      string  `json:"grandparentThumb"`
	OriginalTitle         string  `json:"originalTitle"`
	Index                 int     `json:"index"`
	ParentIndex           int     `json:"parentIndex"`
	Duration              int64   `json:"duration"`
	Year                  int     `json:"year"`
	OriginallyAvailableAt string  `json:"originallyAvailableAt"`
	LeafCount             int     `json:"leafCount"`
	Smart                 flag    `json:"smart"`
	UserRating            num     `json:"userRating"`
	LastViewedAt          int64   `json:"lastViewedAt"`
	PlaylistItemID        int64   `json:"playlistItemID"`
	Media                 []media `json:"Media"`
}

// media is a version of a track; its parts are files.
type media struct {
	Container  string `json:"container"`
	AudioCodec string `json:"audioCodec"`
	Bitrate    int    `json:"bitrate"`
	Part       []part `json:"Part"`
}

type part struct {
	Key       string   `json:"key"`
	Container string   `json:"container"`
	Size      int64    `json:"size"`
	Stream    []stream `json:"Stream"`
}

// stream is the audio of a file, or lyrics that go with it.
type stream struct {
	ID         int64  `json:"id"`
	StreamType int    `json:"streamType"` // 2 audio, 4 lyrics
	Codec      string `json:"codec"`
	Format     string `json:"format"`
	// ReplayGain in dB and linear peaks, of the track and of its album, from
	// the file's tags.
	Gain      *num `json:"gain"`
	Peak      *num `json:"peak"`
	AlbumGain *num `json:"albumGain"`
	AlbumPeak *num `json:"albumPeak"`
	// Loudness is what the server measured itself, in LUFS.
	Loudness *num `json:"loudness"`
}

const (
	audioStream  = 2
	lyricsStream = 4
)

// pin is a sign-in waiting for the listener at plex.tv.
type pin struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	AuthToken string `json:"authToken"`
}

// resource is a device of the account; servers are what's wanted of them.
type resource struct {
	Name             string       `json:"name"`
	Provides         string       `json:"provides"`
	ClientIdentifier string       `json:"clientIdentifier"`
	AccessToken      string       `json:"accessToken"`
	Owned            bool         `json:"owned"`
	Connections      []connection `json:"connections"`
}

// connection is an address a server can be reached at.
type connection struct {
	URI      string `json:"uri"`
	Protocol string `json:"protocol"`
	Local    bool   `json:"local"`
	Relay    bool   `json:"relay"`
	IPv6     bool   `json:"IPv6"`
}

// user is the plex.tv account.
type user struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Title    string `json:"title"`
	Thumb    string `json:"thumb"`
}

// num is a number Plex writes as a number or a string.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(b, `"`)
	if f, err := strconv.ParseFloat(string(b), 64); err == nil {
		*n = num(f)
	}
	return nil
}

// flag is a boolean Plex writes as true, 1 or "1".
type flag bool

func (f *flag) UnmarshalJSON(b []byte) error {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	switch v := v.(type) {
	case bool:
		*f = flag(v)
	case float64:
		*f = v != 0
	case string:
		*f = v == "1" || v == "true"
	}
	return nil
}
