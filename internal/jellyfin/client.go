package jellyfin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// conn is a session with the server: where it is, and who's signed in.
type conn struct {
	src      *Source
	server   string
	deviceID string
	token    string
	userID   string
	userName string
}

// errNotFound is the server's 404, which a route of an older or newer server
// answers in place of another.
var errNotFound = errors.New("not found on the server")

// header is the Authorization header Jellyfin reads the client and its token
// from. The server decodes each value, so each is escaped.
func (c *conn) header() string {
	device, _ := os.Hostname()
	if device == "" {
		device = client
	}
	h := fmt.Sprintf(`MediaBrowser Client="%s", Device="%s", DeviceId="%s", Version="%s"`,
		escape(client), escape(device), escape(c.deviceID), escape(version))
	if c.token != "" {
		h += fmt.Sprintf(`, Token="%s"`, escape(c.token))
	}
	return h
}

// escape percent-encodes a value of the header, a space as %20.
func escape(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }

// user is a query of the signed-in user's, which most routes take.
func (c *conn) user() url.Values { return url.Values{"userId": {c.userID}} }

// do sends a request, with body as JSON if there is one, and reads the JSON
// answer into out, if it's wanted.
func (c *conn) do(method, path string, query url.Values, body, out any) error {
	u := c.server + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return music.Fail(music.ErrSetup, "The server address isn't valid")
	}
	req.Header.Set("Authorization", c.header())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", music.Agent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.src.http.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach the Jellyfin server: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		c.src.expire(c.token)
		return music.Fail(music.ErrSignIn, "Sign in to your Jellyfin server again")
	case res.StatusCode == http.StatusNotFound:
		return errNotFound
	case res.StatusCode/100 != 2:
		return fmt.Errorf("the Jellyfin server answered %s", res.Status)
	}
	if out == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// doAny tries each path in turn while the server hasn't the one before:
// routes newer servers have first, then those older ones had.
func (c *conn) doAny(method string, paths []string, query url.Values, body, out any) error {
	var err error
	for _, p := range paths {
		if err = c.do(method, p, query, body, out); !errors.Is(err, errNotFound) {
			return err
		}
	}
	return err
}

// items lists the items of the user's libraries the query asks for.
func (c *conn) items(q url.Values) (*itemList, error) {
	q.Set("userId", c.userID)
	if q.Get("Fields") == "" {
		q.Set("Fields", fields)
	}
	var out itemList
	err := c.doAny("GET", []string{"/Items", "/Users/" + url.PathEscape(c.userID) + "/Items"}, q, nil, &out)
	return &out, err
}

// fields are the fields beyond the usual that lists ask for.
const fields = "ChildCount,DateCreated"

// kind is a query for items of one kind from anywhere in the libraries.
func kind(kinds string) url.Values {
	return url.Values{"IncludeItemTypes": {kinds}, "Recursive": {"true"}}
}

// page sets where a page of a list starts, and how long it is.
func page(q url.Values, offset, limit int) url.Values {
	q.Set("StartIndex", strconv.Itoa(offset))
	q.Set("Limit", strconv.Itoa(limit))
	return q
}

// sorted sets the order of a list: Ascending or Descending.
func sorted(q url.Values, by, order string) url.Values {
	q.Set("SortBy", by)
	q.Set("SortOrder", order)
	return q
}

// What the server answers, of what the app reads.

type itemList struct {
	Items            []item
	TotalRecordCount int
}

type item struct {
	ID                   string `json:"Id"`
	Name                 string
	Type                 string
	Album                string
	AlbumID              string `json:"AlbumId"`
	AlbumArtists         []nameID
	ArtistItems          []nameID
	RunTimeTicks         int64
	ProductionYear       int
	PremiereDate         string
	ChildCount           int
	ImageTags            map[string]string
	AlbumPrimaryImageTag string
	UserData             *struct{ IsFavorite bool }
	PlaylistItemID       string `json:"PlaylistItemId"`
	NormalizationGain    *float64
	Container            string
	MediaSources         []mediaSource
	Overview             string
}

type nameID struct {
	Name string
	ID   string `json:"Id"`
}

type mediaSource struct {
	Container    string
	Bitrate      int
	Size         int64
	MediaStreams []struct {
		Type    string
		Codec   string
		BitRate int
	}
}

// ticksPerMs is how many of Jellyfin's ticks, of 100ns, make a millisecond.
const ticksPerMs = 10000

func (it *item) favorite() bool { return it.UserData != nil && it.UserData.IsFavorite }

// image is the URL of an item's picture, sized as the app asks. Jellyfin
// serves pictures to anyone, so it carries no token.
func (c *conn) image(id, tag string) string {
	if id == "" || tag == "" {
		return ""
	}
	return c.server + "/Items/" + url.PathEscape(id) + "/Images/Primary?maxWidth={size}&maxHeight={size}&quality=90&tag=" + url.QueryEscape(tag)
}

// page is an item's page on the server's web client, for sharing.
func (c *conn) page(id string) string { return c.server + "/web/#/details?id=" + url.QueryEscape(id) }

func (c *conn) artists(list []nameID) []music.Artist {
	var out []music.Artist
	for _, a := range list {
		if a.Name != "" {
			out = append(out, music.Artist{ID: a.ID, Name: a.Name})
		}
	}
	return out
}

func (c *conn) track(it item) music.Track {
	t := music.Track{
		ID: it.ID, Source: SourceID, Name: it.Name,
		Artists:  c.artists(it.ArtistItems),
		Duration: it.RunTimeTicks / ticksPerMs,
		URL:      c.page(it.ID),
		Album:    music.Album{ID: it.AlbumID, Name: it.Album, Artists: c.artists(it.AlbumArtists)},
	}
	if len(t.Artists) == 0 {
		t.Artists = t.Album.Artists
	}
	if it.AlbumID != "" {
		t.Album.URL = c.page(it.AlbumID)
	}
	if tag := it.ImageTags["Primary"]; tag != "" {
		t.Album.ImageURL = c.image(it.ID, tag)
	} else {
		t.Album.ImageURL = c.image(it.AlbumID, it.AlbumPrimaryImageTag)
	}
	return t
}

func (c *conn) tracks(list []item) []music.Track {
	out := make([]music.Track, 0, len(list))
	for _, it := range list {
		if it.Type == "" || it.Type == "Audio" {
			out = append(out, c.track(it))
		}
	}
	return out
}

func (c *conn) album(it item) music.Album {
	a := music.Album{
		ID: it.ID, Name: it.Name, Artists: c.artists(it.AlbumArtists),
		ImageURL: c.image(it.ID, it.ImageTags["Primary"]),
		URL:      c.page(it.ID), Saved: it.favorite(),
	}
	switch {
	case len(it.PremiereDate) >= 10:
		a.Released = it.PremiereDate[:10]
	case it.ProductionYear > 0:
		a.Released = strconv.Itoa(it.ProductionYear)
	}
	return a
}

func (c *conn) albums(list []item) []music.Album {
	out := make([]music.Album, 0, len(list))
	for _, it := range list {
		out = append(out, c.album(it))
	}
	return out
}

func (c *conn) artist(it item) music.Artist {
	return music.Artist{
		ID: it.ID, Name: it.Name, ImageURL: c.image(it.ID, it.ImageTags["Primary"]),
		URL: c.page(it.ID), Following: it.favorite(),
	}
}

func (c *conn) playlist(it item) music.Playlist {
	// Jellyfin lists the playlists the user may open, which are mostly
	// their own; it doesn't say whose they are without asking of each.
	return music.Playlist{
		ID: it.ID, Name: it.Name, ImageURL: c.image(it.ID, it.ImageTags["Primary"]),
		Description: it.Overview, TrackCount: it.ChildCount, Mine: true,
		Owner: c.userName, URL: c.page(it.ID),
	}
}
