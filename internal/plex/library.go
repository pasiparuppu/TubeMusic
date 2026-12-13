package plex

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// The numbers Plex gives the kinds of a music library.
const (
	typeArtist = "8"
	typeAlbum  = "9"
	typeTrack  = "10"
)

// favorite is the rating a like gives: five stars. Four and up count as
// liked.
const (
	favorite   = "10"
	likedFloor = 8
	// likedFilter lists what's rated above three and a half stars. Plex reads
	// >>= as "greater than", which url.Values would escape.
	likedFilter = "userRating>>=7"
)

const (
	searchPage = 50
	likedPage  = 100
)

// image is a picture of the server at the size the app asks for, which the
// server scales, with the token, as the app fetches it without headers.
func (c *conn) image(path string) string {
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return c.Base + "/photo/:/transcode?width={size}&height={size}&minSize=1&upscale=1&url=" +
		url.QueryEscape(path) + "&X-Plex-Token=" + url.QueryEscape(c.Token)
}

// sectionPath is a path of the music library.
func (c *conn) sectionPath(tail string) string {
	return "/library/sections/" + url.PathEscape(c.Section) + tail
}

func (c *conn) track(it item) music.Track {
	t := music.Track{
		ID: it.RatingKey, Source: SourceID, Name: it.Title, Duration: it.Duration,
		Album: music.Album{ID: it.ParentRatingKey, Name: it.ParentTitle, ImageURL: c.image(first(it.ParentThumb, it.Thumb, it.GrandparentThumb))},
	}
	// A track credited apart from its album, as on a compilation, names its
	// artist by name alone: Plex keeps no key for them.
	switch {
	case it.OriginalTitle != "" && it.OriginalTitle != it.GrandparentTitle:
		t.Artists = []music.Artist{{Name: it.OriginalTitle}}
	case it.GrandparentTitle != "":
		t.Artists = []music.Artist{{ID: it.GrandparentRatingKey, Name: it.GrandparentTitle}}
	}
	if it.GrandparentTitle != "" {
		t.Album.Artists = []music.Artist{{ID: it.GrandparentRatingKey, Name: it.GrandparentTitle}}
	}
	return t
}

func (c *conn) album(it item) music.Album {
	a := music.Album{
		ID: it.RatingKey, Name: it.Title, ImageURL: c.image(it.Thumb),
		Released: it.OriginallyAvailableAt, Saved: it.UserRating >= likedFloor,
	}
	if a.Released == "" && it.Year > 0 {
		a.Released = fmt.Sprint(it.Year)
	}
	if it.ParentTitle != "" {
		a.Artists = []music.Artist{{ID: it.ParentRatingKey, Name: it.ParentTitle}}
	}
	return a
}

func (c *conn) artist(it item) music.Artist {
	return music.Artist{ID: it.RatingKey, Name: it.Title, ImageURL: c.image(it.Thumb), Following: it.UserRating >= likedFloor}
}

func (c *conn) playlist(it item) music.Playlist {
	return music.Playlist{
		ID: it.RatingKey, Name: it.Title, ImageURL: c.image(first(it.Composite, it.Thumb)),
		Description: it.Summary, TrackCount: it.LeafCount,
		// A smart playlist is filled by its rules, not by hand.
		Mine: true, Fixed: bool(it.Smart),
	}
}

func (c *conn) tracks(items []item) []music.Track {
	out := make([]music.Track, 0, len(items))
	for _, it := range items {
		out = append(out, c.track(it))
	}
	return out
}

func (c *conn) albums(items []item) []music.Album {
	out := make([]music.Album, 0, len(items))
	for _, it := range items {
		out = append(out, c.album(it))
	}
	return out
}

func (c *conn) artists(items []item) []music.Artist {
	out := make([]music.Artist, 0, len(items))
	for _, it := range items {
		out = append(out, c.artist(it))
	}
	return out
}

// section reads items of every kind into one section.
func (c *conn) section(title string, items []item) music.Section {
	sec := music.Section{Title: title}
	for _, it := range items {
		switch it.Type {
		case "track":
			sec.Tracks = append(sec.Tracks, c.track(it))
		case "album":
			sec.Albums = append(sec.Albums, c.album(it))
		case "artist":
			sec.Artists = append(sec.Artists, c.artist(it))
		case "playlist":
			sec.Playlists = append(sec.Playlists, c.playlist(it))
		}
	}
	return sec
}

func first(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// listing asks the music library for items of a kind.
func (s *Source) listing(kind string, q url.Values, raw string) (*conn, []item, error) {
	c, err := s.server()
	if err != nil {
		return nil, nil, err
	}
	if q == nil {
		q = url.Values{}
	}
	q.Set("type", kind)
	path := c.sectionPath("/all")
	if raw != "" {
		path += "?" + raw
	}
	return s.items(path, q)
}

// metadata answers an item by its ID.
func (s *Source) metadata(id string) (*conn, item, error) {
	c, items, err := s.items("/library/metadata/"+url.PathEscape(id), nil)
	if err != nil {
		if notFound(err) {
			err = music.ErrUnavailable
		}
		return nil, item{}, err
	}
	if len(items) == 0 {
		return nil, item{}, music.ErrUnavailable
	}
	return c, items[0], nil
}

// Search

var searchTypes = map[music.SearchKind]string{
	music.SearchTracks: typeTrack, music.SearchAlbums: typeAlbum, music.SearchArtists: typeArtist,
}

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	if kind == music.SearchPlaylists {
		return s.searchPlaylists(query, offset)
	}
	typ, ok := searchTypes[kind]
	if !ok {
		return nil, music.ErrUnsupported
	}
	c, err := s.server()
	if err != nil {
		return nil, err
	}
	q := paged(url.Values{"type": {typ}, "query": {query}}, offset, searchPage)
	c, items, err := s.items(c.sectionPath("/search"), q)
	if err != nil {
		return nil, err
	}
	res := &music.SearchResult{More: len(items) >= searchPage}
	switch kind {
	case music.SearchTracks:
		res.Tracks = c.tracks(items)
	case music.SearchAlbums:
		res.Albums = c.albums(items)
	case music.SearchArtists:
		res.Artists = c.artists(items)
	}
	return res, nil
}

// searchPlaylists looks through the playlists' names, which the server
// doesn't search.
func (s *Source) searchPlaylists(query string, offset int) (*music.SearchResult, error) {
	all, err := s.Playlists()
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var found []music.Playlist
	for _, p := range all {
		if strings.Contains(strings.ToLower(p.Name), query) {
			found = append(found, p)
		}
	}
	if offset >= len(found) {
		return &music.SearchResult{}, nil
	}
	return &music.SearchResult{Playlists: found[offset:]}, nil
}

// Pages

func (s *Source) Album(id string) (*music.AlbumPage, error) {
	c, it, err := s.metadata(id)
	if err != nil {
		return nil, err
	}
	_, items, err := s.items("/library/metadata/"+url.PathEscape(id)+"/children", nil)
	if err != nil {
		return nil, err
	}
	return &music.AlbumPage{Album: c.album(it), Tracks: c.tracks(items)}, nil
}

func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	c, it, err := s.metadata(id)
	if err != nil {
		return nil, err
	}
	_, albums, err := s.items("/library/metadata/"+url.PathEscape(id)+"/children", url.Values{"excludeAllLeaves": {"1"}})
	if err != nil {
		return nil, err
	}
	p := &music.ArtistPage{Artist: c.artist(it), Albums: c.albums(albums)}
	for i := range p.Albums {
		if len(p.Albums[i].Artists) == 0 {
			p.Albums[i].Artists = []music.Artist{{ID: it.RatingKey, Name: it.Title}}
		}
	}
	// Their songs played most.
	q := paged(url.Values{"artist.id": {id}, "sort": {"viewCount:desc"}}, 0, 10)
	if _, top, err := s.listing(typeTrack, q, ""); err == nil {
		p.Tracks = c.tracks(top)
	}
	return p, nil
}

// Recent is what was played last on the server, from any of its players.
func (s *Source) Recent() ([]music.Track, error) {
	return s.recent(50)
}

func (s *Source) recent(n int) ([]music.Track, error) {
	c, items, err := s.listing(typeTrack, paged(url.Values{"sort": {"lastViewedAt:desc"}}, 0, n), "")
	if err != nil {
		return nil, err
	}
	var played []item
	for _, it := range items {
		if it.LastViewedAt > 0 {
			played = append(played, it)
		}
	}
	return c.tracks(played), nil
}

// Played tells the server the track started, which shows it playing on the
// server's dashboard. It doesn't count as a play: Scrobble does.
func (s *Source) Played(t music.Track) {
	if t.ID != "" {
		go s.timeline(t)
	}
}

// Scrobble counts a play of the track heard enough, for the server's Recent
// and its counts.
func (s *Source) Scrobble(t music.Track) {
	if t.ID != "" {
		go s.scrobble(t)
	}
}

func (s *Source) timeline(t music.Track) error {
	_, err := s.pms(http.MethodGet, "/:/timeline", url.Values{
		"ratingKey": {t.ID}, "key": {"/library/metadata/" + t.ID}, "identifier": {library},
		"state": {"playing"}, "time": {"0"}, "duration": {strconv.FormatInt(t.Duration, 10)},
	}, nil)
	return err
}

func (s *Source) scrobble(t music.Track) error {
	_, err := s.pms(http.MethodGet, "/:/scrobble", url.Values{"key": {t.ID}, "identifier": {library}}, nil)
	return err
}

func (s *Source) Home() (*music.Browse, error) {
	c, err := s.server()
	if err != nil {
		return nil, err
	}
	b := &music.Browse{}
	if played, err := s.recent(25); err == nil && len(played) > 0 {
		b.Sections = append(b.Sections, music.Section{Title: "Recently Played", Tracks: played})
	}
	if _, added, err := s.listing(typeAlbum, paged(url.Values{"sort": {"addedAt:desc"}}, 0, 24), ""); err == nil && len(added) > 0 {
		b.Sections = append(b.Sections, music.Section{Title: "Recently Added", Albums: c.albums(added)})
	} else if err != nil {
		return nil, err
	}
	// The server's own shelves, but those of what's recent, given already.
	var env envelope
	if _, err := s.pms(http.MethodGet, "/hubs/sections/"+url.PathEscape(c.Section), url.Values{"count": {"12"}}, &env); err == nil {
		for _, h := range env.MediaContainer.Hub {
			if strings.Contains(strings.ToLower(h.HubIdentifier), "recent") || len(h.Metadata) == 0 {
				continue
			}
			sec := c.section(h.Title, h.Metadata)
			if bool(h.More) && strings.HasPrefix(h.Key, "/") {
				sec.MorePage = "hub:" + h.Key
			}
			b.Sections = append(b.Sections, sec)
		}
	}
	return b, nil
}

// The most a whole listing reads, and how many a request asks for.
const (
	listCap  = 20000
	listPage = 500
)

// listAll asks the music library for all its items of a kind, a page at a
// time, up to listCap.
func (s *Source) listAll(kind string, q url.Values, raw string) (*conn, []item, error) {
	c, err := s.server()
	if err != nil {
		return nil, nil, err
	}
	path := c.sectionPath("/all")
	if raw != "" {
		path += "?" + raw
	}
	var all []item
	for len(all) < listCap {
		page := url.Values{"type": {kind}}
		for k, v := range q {
			page[k] = v
		}
		var env envelope
		if c, err = s.pms(http.MethodGet, path, paged(page, len(all), listPage), &env); err != nil {
			return nil, nil, err
		}
		got := env.MediaContainer.Metadata
		all = append(all, got...)
		total := env.MediaContainer.TotalSize
		if len(got) < listPage || total > 0 && len(all) >= total {
			break
		}
	}
	if len(all) > listCap {
		all = all[:listCap]
	}
	return c, all, nil
}

// Browse opens a page of the sidebar: Artists, Albums, Genres or Liked
// Artists; a genre's albums, "genre:<key>:<name>"; or the rest of a shelf of
// Home, "hub:<key>".
func (s *Source) Browse(page string) (*music.Browse, error) {
	byTitle := url.Values{"sort": {"titleSort"}}
	switch page {
	case "artists":
		c, items, err := s.listAll(typeArtist, byTitle, "")
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: "Artists", Sections: []music.Section{{Artists: c.artists(items)}}}, nil
	case "albums":
		c, items, err := s.listAll(typeAlbum, byTitle, "")
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: "Albums", Sections: []music.Section{{Albums: c.albums(items)}}}, nil
	case "likedArtists":
		c, items, err := s.listAll(typeArtist, url.Values{"sort": {"lastRatedAt:desc"}}, likedFilter)
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: "Liked Artists", Sections: []music.Section{{Artists: c.artists(items)}}}, nil
	case "genres":
		return s.genres()
	}
	if rest, ok := strings.CutPrefix(page, "genre:"); ok {
		key, name, _ := strings.Cut(rest, ":")
		c, items, err := s.listAll(typeAlbum, url.Values{"genre": {key}, "sort": {"titleSort"}}, "")
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: name, Sections: []music.Section{{Albums: c.albums(items)}}}, nil
	}
	key, ok := strings.CutPrefix(page, "hub:")
	if !ok || !strings.HasPrefix(key, "/") || strings.HasPrefix(key, "//") {
		return nil, music.ErrUnsupported
	}
	var env envelope
	c, err := s.pms(http.MethodGet, key, nil, &env)
	if err != nil {
		return nil, err
	}
	items := env.MediaContainer.Metadata
	for _, h := range env.MediaContainer.Hub {
		items = append(items, h.Metadata...)
	}
	return &music.Browse{Title: env.MediaContainer.Title1, Sections: []music.Section{c.section("", items)}}, nil
}

// genres lists the library's genres of albums, each a link to its albums.
func (s *Source) genres() (*music.Browse, error) {
	c, err := s.server()
	if err != nil {
		return nil, err
	}
	var env envelope
	if _, err := s.pms(http.MethodGet, c.sectionPath("/genre"), url.Values{"type": {typeAlbum}}, &env); err != nil {
		return nil, err
	}
	sec := music.Section{}
	for _, d := range env.MediaContainer.Directory {
		key := genreID(d)
		if key == "" || d.Title == "" {
			continue
		}
		sec.Links = append(sec.Links, music.Link{Title: d.Title, Page: "genre:" + key + ":" + d.Title})
	}
	return &music.Browse{Title: "Genres", Sections: []music.Section{sec}}, nil
}

// genreID is what a filter names a genre by: its key, or the genre of the
// listing its key or fastKey opens, as some servers give.
func genreID(d directory) string {
	for _, k := range []string{d.Key, d.FastKey} {
		if !strings.Contains(k, "?") {
			if k != "" && !strings.Contains(k, "/") {
				return k
			}
			continue
		}
		_, q, _ := strings.Cut(k, "?")
		if v, err := url.ParseQuery(q); err == nil && v.Get("genre") != "" {
			return v.Get("genre")
		}
	}
	return ""
}

// Likes are ratings: a like is five stars.

func (s *Source) Liked(offset int) (*music.Page, error) {
	q := paged(url.Values{"sort": {"lastRatedAt:desc"}}, offset, likedPage)
	c, items, err := s.listing(typeTrack, q, likedFilter)
	if err != nil {
		return nil, err
	}
	return &music.Page{Tracks: c.tracks(items), More: len(items) >= likedPage}, nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	for start := 0; start < len(ids); start += 50 {
		chunk := ids[start:min(start+50, len(ids))]
		escaped := make([]string, len(chunk))
		for i, id := range chunk {
			escaped[i] = url.PathEscape(id)
		}
		_, items, err := s.items("/library/metadata/"+strings.Join(escaped, ","), nil)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			out[it.RatingKey] = it.UserRating >= likedFloor
		}
	}
	return out, nil
}

// rate gives an item five stars, or takes its rating away.
func (s *Source) rate(id string, on bool) error {
	rating := "-1"
	if on {
		rating = favorite
	}
	_, err := s.pms(http.MethodPut, "/:/rate", url.Values{"key": {id}, "identifier": {library}, "rating": {rating}}, nil)
	return err
}

func (s *Source) Like(id string, on bool) error         { return s.rate(id, on) }
func (s *Source) SaveAlbum(id string, on bool) error    { return s.rate(id, on) }
func (s *Source) FollowArtist(id string, on bool) error { return s.rate(id, on) }

// SavedAlbums are the albums liked.
func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	q := paged(url.Values{"sort": {"lastRatedAt:desc"}}, offset, likedPage)
	c, items, err := s.listing(typeAlbum, q, likedFilter)
	if err != nil {
		return nil, err
	}
	return &music.AlbumList{Albums: c.albums(items), More: len(items) >= likedPage}, nil
}
