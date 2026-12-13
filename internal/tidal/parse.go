package tidal

import (
	"encoding/json"
	"fmt"
	"strings"

	"bitchord/internal/music"
)

// SourceID is the ID the Tidal source's tracks carry.
const SourceID = "tidal"

const (
	images  = "https://resources.tidal.com/images/"
	browse  = "https://tidal.com/browse/"
	mixID   = "mix:" // a mix's playlist ID is this and its own
	pagesID = "pages/"
)

// id is an ID as Tidal gives it, a number or a string. Tidal's zero is none.
type id string

func (i *id) UnmarshalJSON(b []byte) error {
	s := string(b)
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	}
	if s == "null" || s == "0" {
		s = ""
	}
	*i = id(s)
	return nil
}

// image is the URL of a picture of Tidal's, by its UUID, at a size it keeps.
func image(uuid string, w, h int) string {
	if uuid == "" || strings.HasPrefix(uuid, "http") {
		return uuid
	}
	return fmt.Sprintf("%s%s/%dx%d.jpg", images, strings.ReplaceAll(uuid, "-", "/"), w, h)
}

type wArtist struct {
	ID       id     `json:"id"`
	Name     string `json:"name"`
	Picture  string `json:"picture"`
	Fallback string `json:"selectedAlbumCoverFallback"`
}

type wAlbum struct {
	ID              id        `json:"id"`
	Title           string    `json:"title"`
	Version         string    `json:"version"`
	Cover           string    `json:"cover"`
	ReleaseDate     string    `json:"releaseDate"`
	StreamStartDate string    `json:"streamStartDate"`
	Artists         []wArtist `json:"artists"`
	Artist          *wArtist  `json:"artist"`
}

type wTrack struct {
	ID             id        `json:"id"`
	Title          string    `json:"title"`
	Version        string    `json:"version"`
	Duration       int64     `json:"duration"` // seconds
	Explicit       bool      `json:"explicit"`
	AllowStreaming *bool     `json:"allowStreaming"`
	StreamReady    *bool     `json:"streamReady"`
	AudioModes     []string  `json:"audioModes"`
	Type           string    `json:"type"`
	Artists        []wArtist `json:"artists"`
	Artist         *wArtist  `json:"artist"`
	Album          wAlbum    `json:"album"`
}

type wPlaylist struct {
	UUID           string `json:"uuid"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	SquareImage    string `json:"squareImage"`
	Image          string `json:"image"`
	NumberOfTracks int    `json:"numberOfTracks"`
	Creator        struct {
		ID   id     `json:"id"`
		Name string `json:"name"`
	} `json:"creator"`
}

type wMix struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	SubTitle      string `json:"subTitle"`
	TitleTextInfo struct {
		Text string `json:"text"`
	} `json:"titleTextInfo"`
	Images map[string]struct {
		URL string `json:"url"`
	} `json:"images"`
	MixImages []struct {
		URL string `json:"url"`
	} `json:"mixImages"`
}

// unwrap answers what a row of a list holds: the row itself, or the item it
// wraps, with the row's type.
func unwrap(raw json.RawMessage) (json.RawMessage, string) {
	var w struct {
		Item json.RawMessage `json:"item"`
		Type string          `json:"type"`
	}
	if json.Unmarshal(raw, &w) == nil && len(w.Item) > 0 && w.Item[0] == '{' {
		return w.Item, w.Type
	}
	return raw, ""
}

func artists(list []wArtist, one *wArtist) []music.Artist {
	if len(list) == 0 && one != nil {
		list = []wArtist{*one}
	}
	var out []music.Artist
	for _, a := range list {
		if a.Name != "" {
			out = append(out, artistOf(a))
		}
	}
	return out
}

func artistOf(a wArtist) music.Artist {
	pic := a.Picture
	if pic == "" {
		pic = a.Fallback
	}
	out := music.Artist{ID: string(a.ID), Name: a.Name, ImageURL: image(pic, 750, 750)}
	if a.ID != "" {
		out.URL = browse + "artist/" + string(a.ID)
	}
	return out
}

func albumOf(a wAlbum) music.Album {
	name := a.Title
	if a.Version != "" && !strings.Contains(name, a.Version) {
		name += " (" + a.Version + ")"
	}
	released := a.ReleaseDate
	if released == "" && len(a.StreamStartDate) >= 10 {
		released = a.StreamStartDate[:10]
	}
	out := music.Album{ID: string(a.ID), Name: name, ImageURL: image(a.Cover, 640, 640),
		Artists: artists(a.Artists, a.Artist), Released: released}
	if a.ID != "" {
		out.URL = browse + "album/" + string(a.ID)
	}
	return out
}

func trackOf(raw json.RawMessage) (music.Track, bool) {
	body, kind := unwrap(raw)
	if kind == "video" {
		return music.Track{}, false
	}
	var t wTrack
	if json.Unmarshal(body, &t) != nil || t.ID == "" || t.Title == "" || t.Type == "Music Video" {
		return music.Track{}, false
	}
	name := t.Title
	if t.Version != "" && !strings.Contains(name, t.Version) {
		name += " (" + t.Version + ")"
	}
	album := albumOf(t.Album)
	album.Artists = nil // a track's album names none
	atmosOnly := len(t.AudioModes) > 0
	for _, m := range t.AudioModes {
		if m != "DOLBY_ATMOS" {
			atmosOnly = false
		}
	}
	return music.Track{
		ID: string(t.ID), Source: SourceID, Name: name,
		Artists:     artists(t.Artists, t.Artist),
		Album:       album,
		Duration:    t.Duration * 1000,
		URL:         browse + "track/" + string(t.ID),
		Explicit:    t.Explicit,
		Unavailable: t.AllowStreaming != nil && !*t.AllowStreaming || t.StreamReady != nil && !*t.StreamReady || atmosOnly,
	}, true
}

func tracksOf(items []json.RawMessage) []music.Track {
	var out []music.Track
	for _, raw := range items {
		if t, ok := trackOf(raw); ok {
			out = append(out, t)
		}
	}
	return out
}

func albumFrom(raw json.RawMessage) (music.Album, bool) {
	body, _ := unwrap(raw)
	var a wAlbum
	if json.Unmarshal(body, &a) != nil || a.ID == "" || a.Title == "" {
		return music.Album{}, false
	}
	return albumOf(a), true
}

func albumsOf(items []json.RawMessage) []music.Album {
	var out []music.Album
	for _, raw := range items {
		if a, ok := albumFrom(raw); ok {
			out = append(out, a)
		}
	}
	return out
}

func artistFrom(raw json.RawMessage) (music.Artist, bool) {
	body, _ := unwrap(raw)
	var a wArtist
	if json.Unmarshal(body, &a) != nil || a.ID == "" || a.Name == "" {
		return music.Artist{}, false
	}
	return artistOf(a), true
}

func artistsOf(items []json.RawMessage) []music.Artist {
	var out []music.Artist
	for _, raw := range items {
		if a, ok := artistFrom(raw); ok {
			out = append(out, a)
		}
	}
	return out
}

// playlistFrom reads a playlist, which is the listener's own if user made it.
func playlistFrom(raw json.RawMessage, user string) (music.Playlist, bool) {
	body, _ := unwrap(raw)
	var w struct {
		Playlist json.RawMessage `json:"playlist"`
	}
	if json.Unmarshal(body, &w) == nil && len(w.Playlist) > 0 && w.Playlist[0] == '{' {
		body = w.Playlist
	}
	var p wPlaylist
	if json.Unmarshal(body, &p) != nil || p.UUID == "" {
		return music.Playlist{}, false
	}
	img := image(p.SquareImage, 750, 750)
	if img == "" {
		img = image(p.Image, 750, 500)
	}
	owner := p.Creator.Name
	if p.Creator.ID == "" && owner == "" {
		owner = "TIDAL"
	}
	return music.Playlist{
		ID: p.UUID, Name: p.Title, ImageURL: img, Description: p.Description,
		Owner: owner, TrackCount: p.NumberOfTracks,
		Mine: user != "" && string(p.Creator.ID) == user,
		URL:  browse + "playlist/" + p.UUID,
	}, true
}

func playlistsOf(items []json.RawMessage, user string) []music.Playlist {
	var out []music.Playlist
	for _, raw := range items {
		if p, ok := playlistFrom(raw, user); ok {
			out = append(out, p)
		}
	}
	return out
}

// mixFrom reads one of Tidal's mixes, which plays as a playlist.
func mixFrom(raw json.RawMessage) (music.Playlist, bool) {
	body, _ := unwrap(raw)
	var m wMix
	if json.Unmarshal(body, &m) != nil || m.ID == "" {
		return music.Playlist{}, false
	}
	name := m.Title
	if name == "" {
		name = m.TitleTextInfo.Text
	}
	if name == "" {
		return music.Playlist{}, false
	}
	img := ""
	for _, size := range []string{"MEDIUM", "LARGE", "SMALL"} {
		if im, ok := m.Images[size]; ok && im.URL != "" {
			img = im.URL
			break
		}
	}
	if img == "" && len(m.MixImages) > 0 {
		img = m.MixImages[0].URL
	}
	return music.Playlist{ID: mixID + m.ID, Name: name, Description: m.SubTitle, ImageURL: img,
		Owner: "TIDAL", URL: browse + "mix/" + m.ID}, true
}

// addCard adds what a card of a page shows to sec, by the card's kind.
func addCard(sec *music.Section, kind string, raw json.RawMessage, user string) {
	switch strings.ToUpper(kind) {
	case "TRACK", "TRACK_LIST":
		if t, ok := trackOf(raw); ok {
			sec.Tracks = append(sec.Tracks, t)
		}
	case "ALBUM", "ALBUM_LIST":
		if a, ok := albumFrom(raw); ok {
			sec.Albums = append(sec.Albums, a)
		}
	case "ARTIST", "ARTIST_LIST":
		if a, ok := artistFrom(raw); ok {
			sec.Artists = append(sec.Artists, a)
		}
	case "PLAYLIST", "PLAYLIST_LIST", "USER_PLAYLIST":
		if p, ok := playlistFrom(raw, user); ok {
			sec.Playlists = append(sec.Playlists, p)
		}
	case "MIX", "MIX_LIST":
		if p, ok := mixFrom(raw); ok {
			sec.Playlists = append(sec.Playlists, p)
		}
	case "PAGE_LINKS", "PAGE_LINKS_CLOUD", "PAGE_LINK":
		var l struct {
			Title   string `json:"title"`
			APIPath string `json:"apiPath"`
			ImageID string `json:"imageId"`
		}
		if json.Unmarshal(raw, &l) == nil && l.Title != "" {
			if page := strings.TrimPrefix(l.APIPath, "/"); strings.HasPrefix(page, pagesID) {
				sec.Links = append(sec.Links, music.Link{Title: l.Title, Page: page})
			}
		}
	}
}

// wPage is one of Tidal's pages, as its v1 API gives it: rows of modules.
type wPage struct {
	Title string `json:"title"`
	Rows  []struct {
		Modules []wModule `json:"modules"`
	} `json:"rows"`
}

type wModule struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	PagedList list   `json:"pagedList"`
	ShowMore  *struct {
		APIPath string `json:"apiPath"`
	} `json:"showMore"`
	Mix json.RawMessage `json:"mix"`
}

// sections reads the modules of a page that list music.
func (p *wPage) sections(user string) []music.Section {
	var out []music.Section
	for _, row := range p.Rows {
		for _, m := range row.Modules {
			sec := music.Section{Title: m.Title}
			for _, raw := range m.PagedList.Items {
				if m.Type == "MIXED_TYPES_LIST" {
					body, kind := unwrap(raw)
					addCard(&sec, kind, body, user)
				} else {
					addCard(&sec, m.Type, raw, user)
				}
			}
			if m.ShowMore != nil {
				if more := strings.TrimPrefix(m.ShowMore.APIPath, "/"); strings.HasPrefix(more, pagesID) {
					sec.MorePage = more
				}
			}
			if len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists)+len(sec.Links) > 0 {
				out = append(out, sec)
			}
		}
	}
	return out
}

// mixPage reads a mix's page: the mix, and its tracks.
func (p *wPage) mix() (music.Playlist, []music.Track) {
	var pl music.Playlist
	var tracks []music.Track
	for _, row := range p.Rows {
		for _, m := range row.Modules {
			if len(m.Mix) > 0 && pl.ID == "" {
				pl, _ = mixFrom(m.Mix)
			}
			if m.Type == "TRACK_LIST" {
				tracks = append(tracks, tracksOf(m.PagedList.Items)...)
			}
		}
	}
	if pl.Name == "" {
		pl.Name = p.Title
	}
	return pl, tracks
}
