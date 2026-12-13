package jellyfin

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// Lengths of lists.
const (
	searchPage = 50
	listPage   = 100
	browsePage = 200
	homeShelf  = 20
	recentLen  = 50
	topTracks  = 10
	mixLen     = 50
)

// albumOrder is the order of an album's tracks.
const albumOrder = "ParentIndexNumber,IndexNumber,SortName"

// Search

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	res := &music.SearchResult{}
	var list *itemList
	switch kind {
	case music.SearchTracks:
		list, err = c.items(page(searchKind("Audio", query), offset, searchPage))
		if err == nil {
			res.Tracks = c.tracks(list.Items)
		}
	case music.SearchAlbums:
		list, err = c.items(page(searchKind("MusicAlbum", query), offset, searchPage))
		if err == nil {
			res.Albums = c.albums(list.Items)
		}
	case music.SearchArtists:
		q := page(c.user(), offset, searchPage)
		q.Set("SearchTerm", query)
		list = &itemList{}
		err = c.do("GET", "/Artists", q, nil, list)
		if err == nil {
			for _, it := range list.Items {
				res.Artists = append(res.Artists, c.artist(it))
			}
		}
	case music.SearchPlaylists:
		list, err = c.items(page(searchKind("Playlist", query), offset, searchPage))
		if err == nil {
			for _, it := range list.Items {
				res.Playlists = append(res.Playlists, c.playlist(it))
			}
		}
	default:
		return nil, music.ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	res.More = len(list.Items) > 0 && offset+len(list.Items) < list.TotalRecordCount
	return res, nil
}

func searchKind(kinds, query string) url.Values {
	q := kind(kinds)
	q.Set("SearchTerm", query)
	return q
}

func (s *Source) Suggest(string) ([]string, error) { return nil, music.ErrUnsupported }

// Pages

func (s *Source) Album(id string) (*music.AlbumPage, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	it, err := c.item(id)
	if err != nil {
		return nil, err
	}
	q := sorted(kind("Audio"), albumOrder, "Ascending")
	q.Set("ParentId", id)
	list, err := c.items(q)
	if err != nil {
		return nil, err
	}
	return &music.AlbumPage{Album: c.album(*it), Tracks: c.tracks(list.Items)}, nil
}

// item is the item of the ID.
func (c *conn) item(id string) (*item, error) {
	list, err := c.items(url.Values{"Ids": {id}})
	if err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, music.ErrUnavailable
	}
	return &list.Items[0], nil
}

func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	it, err := c.item(id)
	if err != nil {
		return nil, err
	}
	p := &music.ArtistPage{Artist: c.artist(*it)}
	// Their own albums, or those they're on, if they have none.
	for _, by := range []string{"AlbumArtistIds", "ArtistIds"} {
		q := sorted(kind("MusicAlbum"), "PremiereDate,ProductionYear,SortName", "Descending")
		q.Set(by, id)
		list, err := c.items(q)
		if err != nil {
			return nil, err
		}
		if p.Albums = c.albums(list.Items); len(p.Albums) > 0 {
			break
		}
	}
	q := page(sorted(kind("Audio"), "PlayCount,SortName", "Descending"), 0, topTracks)
	q.Set("ArtistIds", id)
	if list, err := c.items(q); err == nil {
		p.Tracks = c.tracks(list.Items)
	}
	return p, nil
}

// The pages of the sidebar: the whole library, a page at a time, by name.
const (
	pageAlbums  = "albums"
	pageArtists = "artists"
)

// Browse opens "albums" or "artists", or a page further of either, as
// "albums:200".
func (s *Source) Browse(name string) (*music.Browse, error) {
	what, at, _ := strings.Cut(name, ":")
	offset, _ := strconv.Atoi(at)
	if what != pageAlbums && what != pageArtists {
		return nil, music.ErrUnsupported
	}
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	var sec music.Section
	var list *itemList
	if what == pageAlbums {
		list, err = c.items(page(sorted(kind("MusicAlbum"), "SortName", "Ascending"), offset, browsePage))
		if err == nil {
			sec.Albums = c.albums(list.Items)
		}
	} else {
		list = &itemList{}
		err = c.do("GET", "/Artists/AlbumArtists", page(sorted(c.user(), "SortName", "Ascending"), offset, browsePage), nil, list)
		if err == nil {
			for _, it := range list.Items {
				sec.Artists = append(sec.Artists, c.artist(it))
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if next := offset + len(list.Items); len(list.Items) > 0 && next < list.TotalRecordCount {
		sec.MorePage = what + ":" + strconv.Itoa(next)
	}
	title := "Albums"
	if what == pageArtists {
		title = "Artists"
	}
	return &music.Browse{Title: title, Sections: []music.Section{sec}}, nil
}

// Home is what was added and played lately, what's played most, and a few
// albums by chance.
func (s *Source) Home() (*music.Browse, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	b := &music.Browse{}
	var first error
	add := func(title string, q url.Values, albums bool) {
		list, err := c.items(q)
		if err != nil {
			if first == nil {
				first = err
			}
			return
		}
		sec := music.Section{Title: title}
		if albums {
			sec.Albums = c.albums(list.Items)
		} else {
			sec.Tracks = c.tracks(list.Items)
		}
		if len(sec.Albums)+len(sec.Tracks) > 0 {
			b.Sections = append(b.Sections, sec)
		}
	}
	add("Recently Added", page(sorted(kind("MusicAlbum"), "DateCreated", "Descending"), 0, homeShelf), true)
	add("Recently Played", recentQuery(homeShelf), false)
	played := page(sorted(kind("Audio"), "PlayCount", "Descending"), 0, homeShelf)
	played.Set("Filters", "IsPlayed")
	add("Most Played", played, false)
	add("Random Albums", page(sorted(kind("MusicAlbum"), "Random", "Ascending"), 0, homeShelf), true)
	if len(b.Sections) == 0 && first != nil {
		return nil, first
	}
	return b, nil
}

func recentQuery(n int) url.Values {
	q := page(sorted(kind("Audio"), "DatePlayed", "Descending"), 0, n)
	q.Set("Filters", "IsPlayed")
	return q
}

// Recent is what the server says was played last.
func (s *Source) Recent() ([]music.Track, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	list, err := c.items(recentQuery(recentLen))
	if err != nil {
		return nil, err
	}
	return c.tracks(list.Items), nil
}

// Played tells the server the track was played, for its Recent and counts.
func (s *Source) Played(t music.Track) {
	c, err := s.conn()
	if err != nil {
		return
	}
	id := url.PathEscape(t.ID)
	c.doAny("POST", []string{"/UserPlayedItems/" + id, "/Users/" + url.PathEscape(c.userID) + "/PlayedItems/" + id}, c.user(), nil, nil)
}

// Favorites are the listener's liked songs, saved albums and followed
// artists.

func (s *Source) Liked(offset int) (*music.Page, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	q := page(sorted(kind("Audio"), "DateCreated,SortName", "Descending"), offset, listPage)
	q.Set("Filters", "IsFavorite")
	list, err := c.items(q)
	if err != nil {
		return nil, err
	}
	return &music.Page{Tracks: c.tracks(list.Items), More: len(list.Items) > 0 && offset+len(list.Items) < list.TotalRecordCount}, nil
}

func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	q := page(sorted(kind("MusicAlbum"), "SortName", "Ascending"), offset, listPage)
	q.Set("Filters", "IsFavorite")
	list, err := c.items(q)
	if err != nil {
		return nil, err
	}
	return &music.AlbumList{Albums: c.albums(list.Items), More: len(list.Items) > 0 && offset+len(list.Items) < list.TotalRecordCount}, nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	c, err := s.conn()
	if errors.Is(err, music.ErrSignIn) || errors.Is(err, music.ErrSetup) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for start := 0; start < len(ids); start += listPage {
		end := min(start+listPage, len(ids))
		list, err := c.items(url.Values{"Ids": {strings.Join(ids[start:end], ",")}, "Fields": {"ChildCount"}})
		if err != nil {
			return nil, err
		}
		for _, it := range list.Items {
			out[it.ID] = it.favorite()
		}
	}
	return out, nil
}

func (s *Source) Like(id string, on bool) error         { return s.favorite(id, on) }
func (s *Source) SaveAlbum(id string, on bool) error    { return s.favorite(id, on) }
func (s *Source) FollowArtist(id string, on bool) error { return s.favorite(id, on) }

// favorite marks an item a favorite of the listener's, or takes it off.
func (s *Source) favorite(id string, on bool) error {
	c, err := s.conn()
	if err != nil {
		return err
	}
	method := "POST"
	if !on {
		method = "DELETE"
	}
	id = url.PathEscape(id)
	return c.doAny(method, []string{"/UserFavoriteItems/" + id, "/Users/" + url.PathEscape(c.userID) + "/FavoriteItems/" + id}, c.user(), nil, nil)
}

// Stations are Jellyfin's instant mixes of the songs played last, which go
// on from each song with what's like it.

// mixPrefix starts the ID of an instant mix, before the item's.
const mixPrefix = "mix:"

// radio is an instant mix playing: what it gave already, and the song it
// goes on from.
type radio struct {
	seen map[string]bool
	seed string
}

func (s *Source) Stations() ([]music.Station, error) {
	recent, err := s.Recent()
	if err != nil {
		return nil, err
	}
	var out []music.Station
	for _, t := range recent {
		if len(out) == 12 {
			break
		}
		if st, ok := s.SongStation(t); ok {
			out = append(out, st)
		}
	}
	return out, nil
}

// SongStation is the instant mix of a song, which AutoPlay plays on with.
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" {
		return music.Station{}, false
	}
	st := music.Station{ID: mixPrefix + t.ID, Name: t.Name + " Mix", ImageURL: t.Album.ImageURL}
	if len(t.Artists) > 0 {
		st.Description = t.Artists[0].Name
	}
	return st, true
}

// StationNext answers songs of the mix not given yet, going on from the last
// it gave once the first has none left.
func (s *Source) StationNext(id string) ([]music.Track, error) {
	seed, ok := strings.CutPrefix(id, mixPrefix)
	if !ok || seed == "" {
		return nil, music.ErrUnavailable
	}
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	r := s.radios[id]
	if r == nil {
		if len(s.radios) > 50 {
			clear(s.radios)
		}
		r = &radio{seen: map[string]bool{seed: true}, seed: seed}
		s.radios[id] = r
	}
	s.mu.Unlock()
	for range 2 {
		s.mu.Lock()
		from := r.seed
		s.mu.Unlock()
		q := c.user()
		q.Set("Limit", strconv.Itoa(mixLen))
		q.Set("Fields", fields)
		var list itemList
		if err := c.do("GET", "/Items/"+url.PathEscape(from)+"/InstantMix", q, nil, &list); err != nil {
			return nil, err
		}
		s.mu.Lock()
		var fresh []music.Track
		for _, t := range c.tracks(list.Items) {
			if !r.seen[t.ID] {
				r.seen[t.ID] = true
				fresh = append(fresh, t)
			}
		}
		if len(fresh) > 0 {
			r.seed = fresh[len(fresh)-1].ID
		} else if n := len(list.Items); n > 0 && list.Items[n-1].ID != from {
			r.seed = list.Items[n-1].ID
		}
		s.mu.Unlock()
		if len(fresh) > 0 {
			return fresh, nil
		}
	}
	return nil, nil
}
