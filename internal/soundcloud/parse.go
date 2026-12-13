package soundcloud

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// SourceID is the ID the SoundCloud source's tracks carry.
const SourceID = "soundcloud"

// systemPrefix starts the IDs of SoundCloud's own playlists: its stations,
// mixes and charts, which go by urn.
const systemPrefix = "soundcloud:system-playlists:"

// trackAlbum starts the ID of the album a track names, by the track's ID:
// api-v2 names the album, not the set it is.
const trackAlbum = "track:"

// id is an ID of api-v2, a number, or a string such as a urn.
type id string

func (i *id) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*i = id(s)
		return nil
	}
	if string(b) == "null" {
		*i = ""
		return nil
	}
	*i = id(b)
	return nil
}

// object is any of what api-v2 answers: a track, a user, a playlist, or a
// row of a listing that wraps one, told apart by Kind, or by which is set.
type object struct {
	Kind string `json:"kind"`
	ID   id     `json:"id"`
	URN  string `json:"urn"`

	Title        string `json:"title"`
	ShortTitle   string `json:"short_title"`
	Description  string `json:"description"`
	PermalinkURL string `json:"permalink_url"`
	ArtworkURL   string `json:"artwork_url"`
	// CalculatedArtworkURL is the cover SoundCloud draws for its own mixes.
	CalculatedArtworkURL string `json:"calculated_artwork_url"`
	Duration             int64  `json:"duration"`
	FullDuration         int64  `json:"full_duration"`
	Policy               string `json:"policy"`
	Streamable           *bool  `json:"streamable"`
	TrackAuthorization   string `json:"track_authorization"`
	Media                struct {
		Transcodings []transcoding `json:"transcodings"`
	} `json:"media"`
	Publisher *struct {
		Artist     string `json:"artist"`
		AlbumTitle string `json:"album_title"`
		Explicit   bool   `json:"explicit"`
	} `json:"publisher_metadata"`
	ReleaseDate string `json:"release_date"`
	DisplayDate string `json:"display_date"`
	PublishedAt string `json:"published_at"`
	CreatedAt   string `json:"created_at"`
	// A comment's
	Body string  `json:"body"`
	User *object `json:"user"`

	// A user's
	Username  string `json:"username"`
	AvatarURL string `json:"avatar_url"`
	Visuals   *struct {
		Visuals []struct {
			URL string `json:"visual_url"`
		} `json:"visuals"`
	} `json:"visuals"`

	// A playlist's
	IsAlbum    bool     `json:"is_album"`
	TrackCount int      `json:"track_count"`
	Tracks     []object `json:"tracks"`

	// A row of a listing
	Type           string  `json:"type"`
	Track          *object `json:"track"`
	Playlist       *object `json:"playlist"`
	SystemPlaylist *object `json:"system_playlist"`
	// A selection of Home
	Items *listing `json:"items"`
}

// listing is a page of a list, and where the next one is.
type listing struct {
	Collection []object `json:"collection"`
	NextHref   string   `json:"next_href"`
}

// transcoding is one way api-v2 streams a track.
type transcoding struct {
	URL     string `json:"url"`
	Preset  string `json:"preset"`
	Snipped bool   `json:"snipped"`
	Quality string `json:"quality"`
	Format  struct {
		Protocol string `json:"protocol"`
		MimeType string `json:"mime_type"`
	} `json:"format"`
}

// stub says the track is listed by no more than its ID, as a playlist lists
// all but its first few.
func (o *object) stub() bool { return o.Title == "" }

func (o *object) system() bool {
	return o.Kind == "system-playlist" || strings.HasPrefix(o.URN, systemPrefix) || strings.HasPrefix(string(o.ID), systemPrefix)
}

// playlistID is the ID a playlist goes by here: its number, or the urn of
// one of SoundCloud's own.
func (o *object) playlistID() string {
	if o.system() {
		if strings.HasPrefix(o.URN, systemPrefix) {
			return o.URN
		}
	}
	return string(o.ID)
}

// sizes are the sizes sndcdn.com serves a picture at, named at the end of
// its file's name.
var sizes = []string{"mini", "tiny", "small", "badge", "t67x67", "large", "t120x120", "t200x200", "t240x240",
	"t300x300", "crop", "t500x500", "t1080x1080", "t1240x260", "t2480x520", "original"}

const (
	listed = "t500x500"   // what lists show a picture at
	large  = "t1080x1080" // a page's heading picture, the largest made of every upload
	banner = "t2480x520"  // an artist's banner, as the web player draws it
)

// artwork is the picture at u at the size lists show it.
func artwork(u string) string { return sized(u, listed) }

// sized is the picture at u at size, where its URL says its size.
func sized(u, size string) string {
	if u == "" {
		return ""
	}
	slash := strings.LastIndexByte(u, '/')
	dash := strings.LastIndexByte(u, '-')
	dot := strings.LastIndexByte(u, '.')
	if !strings.Contains(u, "sndcdn.com/") || dash < slash || dot < dash {
		return u
	}
	for _, s := range sizes {
		if u[dash+1:dot] == s {
			return u[:dash+1] + size + u[dot:]
		}
	}
	return u
}

// avatar is a user's picture, unless it's the one SoundCloud draws for whoever
// never set one.
func avatar(u *object) string {
	if u == nil || u.AvatarURL == "" || strings.Contains(u.AvatarURL, "default_avatar") {
		return ""
	}
	return artwork(u.AvatarURL)
}

func toArtist(u *object) music.Artist {
	if u == nil {
		return music.Artist{}
	}
	a := music.Artist{ID: string(u.ID), Name: u.Username, ImageURL: avatar(u), URL: u.PermalinkURL}
	if u.Visuals != nil && len(u.Visuals.Visuals) > 0 {
		a.Banner = sized(u.Visuals.Visuals[0].URL, banner)
	}
	return a
}

func toTrack(o *object) (music.Track, bool) {
	if o == nil || o.ID == "" || o.stub() {
		return music.Track{}, false
	}
	t := music.Track{ID: string(o.ID), Source: SourceID, Name: o.Title, URL: o.PermalinkURL}
	t.Duration = o.FullDuration
	if t.Duration == 0 {
		t.Duration = o.Duration
	}
	up := toArtist(o.User)
	if o.Publisher != nil && o.Publisher.Artist != "" && o.Publisher.Artist != up.Name {
		// A label's upload credits the artist by name; their name opens the
		// uploader's page, the only one known.
		t.Artists = []music.Artist{{ID: up.ID, Name: o.Publisher.Artist, URL: up.URL}}
	} else if up.ID != "" {
		t.Artists = []music.Artist{up}
	}
	t.Album.ImageURL = artwork(o.ArtworkURL)
	if t.Album.ImageURL == "" {
		t.Album.ImageURL = up.ImageURL
	}
	if o.Publisher != nil {
		t.Album.Name = o.Publisher.AlbumTitle
		t.Explicit = o.Publisher.Explicit
		if t.Album.Name != "" {
			// Which set it is, is looked up when it's opened.
			t.Album.ID = trackAlbum + t.ID
		}
	}
	t.Album.Released = date(o.ReleaseDate, o.DisplayDate)
	t.Unavailable = o.Policy == "BLOCK" || o.Policy == "SNIP" || (o.Streamable != nil && !*o.Streamable)
	return t, true
}

// date is the first of dates given, as a day.
func date(dates ...string) string {
	for _, d := range dates {
		if len(d) >= 10 {
			return d[:10]
		}
	}
	return ""
}

func toTracks(objs []object) []music.Track {
	var out []music.Track
	for i := range objs {
		if t, ok := toTrack(&objs[i]); ok {
			out = append(out, t)
		}
	}
	return out
}

// setCover is a set's picture, or else that of its first track that has one,
// as the web player shows it.
func setCover(o *object) string {
	if c := artwork(o.ArtworkURL); c != "" {
		return c
	}
	if o.CalculatedArtworkURL != "" {
		return artwork(o.CalculatedArtworkURL)
	}
	for i := range o.Tracks {
		if c := artwork(o.Tracks[i].ArtworkURL); c != "" {
			return c
		}
	}
	return avatar(o.User)
}

func toAlbum(o *object) music.Album {
	a := music.Album{ID: string(o.ID), Name: o.Title, ImageURL: setCover(o), URL: o.PermalinkURL,
		Released: date(o.ReleaseDate, o.PublishedAt, o.DisplayDate)}
	if o.User != nil {
		a.Artists = []music.Artist{toArtist(o.User)}
	}
	return a
}

// toPlaylist reads a playlist; me is the ID of who's signed in, whose own
// playlists are theirs to change.
func toPlaylist(o *object, me string) music.Playlist {
	p := music.Playlist{ID: o.playlistID(), Name: o.Title, ImageURL: setCover(o), Description: o.Description,
		TrackCount: o.TrackCount, URL: o.PermalinkURL}
	if o.system() && o.ShortTitle != "" {
		p.Name = o.ShortTitle
	}
	if o.User != nil {
		p.Owner = o.User.Username
		p.Mine = me != "" && string(o.User.ID) == me && !o.system()
	}
	if p.TrackCount == 0 {
		p.TrackCount = len(o.Tracks)
	}
	return p
}

// section reads the rows of a listing, of whatever kinds, into a section.
func section(title string, rows []object, me string) music.Section {
	sec := music.Section{Title: title}
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Track != nil:
			if t, ok := toTrack(r.Track); ok {
				sec.Tracks = append(sec.Tracks, t)
			}
		case r.Playlist != nil:
			addSet(&sec, r.Playlist, me)
		case r.SystemPlaylist != nil:
			sec.Playlists = append(sec.Playlists, toPlaylist(r.SystemPlaylist, me))
		case r.Kind == "track":
			if t, ok := toTrack(r); ok {
				sec.Tracks = append(sec.Tracks, t)
			}
		case r.Kind == "user":
			sec.Artists = append(sec.Artists, toArtist(r))
		case r.Kind == "playlist" || r.Kind == "system-playlist":
			addSet(&sec, r, me)
		}
	}
	return sec
}

func addSet(sec *music.Section, o *object, me string) {
	if o.IsAlbum {
		sec.Albums = append(sec.Albums, toAlbum(o))
	} else {
		sec.Playlists = append(sec.Playlists, toPlaylist(o, me))
	}
}

func empty(sec music.Section) bool {
	return len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists) == 0
}

// numeric says whether s is the ID of a track, a user or a set of their own.
func numeric(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
