package soundcloud

import (
	"net/url"
	"strings"

	"bitchord/internal/music"
)

// genreSelection starts the urn of the selection of Home that holds the
// charts of each genre.
const genreSelection = "soundcloud:selections:trending-by-genre"

// selections are the shelves of SoundCloud's own home.
func (s *Source) selections() ([]object, error) {
	var sel listing
	if err := s.c.get("mixed-selections", url.Values{"limit": {"20"}}, &sel); err != nil {
		return nil, err
	}
	return sel.Collection, nil
}

// Home is the listener's feed, of who they follow, when signed in, and the
// selections SoundCloud's own home shows.
func (s *Source) Home() (*music.Browse, error) {
	var secs []music.Section
	var firstErr error
	if s.c.signedIn() {
		var feed listing
		if err := s.c.get("stream", url.Values{"limit": {"40"}}, &feed); err == nil {
			sec := section("From Who You Follow", feed.Collection, s.myID())
			if !empty(sec) {
				secs = append(secs, sec)
			}
		} else {
			firstErr = err
		}
	}
	sel, err := s.selections()
	if err != nil && firstErr == nil {
		firstErr = err
	}
	for i := range sel {
		x := &sel[i]
		if x.Items == nil || x.Title == "" {
			continue
		}
		sec := section(x.Title, x.Items.Collection, s.myID())
		if strings.HasPrefix(x.URN, genreSelection) {
			sec.MorePage = "charts"
		}
		if !empty(sec) {
			secs = append(secs, sec)
		}
	}
	if len(secs) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return &music.Browse{Sections: secs}, nil
}

// Browse opens a page of the source's own: "charts", the charts of each
// genre; "genre:<urn>", one of them; and "user:<id>", a listener's page.
func (s *Source) Browse(page string) (*music.Browse, error) {
	switch {
	case page == "charts":
		return s.charts()
	case strings.HasPrefix(page, "genre:"+systemPrefix):
		return s.genre(strings.TrimPrefix(page, "genre:"))
	case strings.HasPrefix(page, "user:"):
		return s.userPage(strings.TrimPrefix(page, "user:"))
	}
	return nil, music.ErrUnsupported
}

func (s *Source) charts() (*music.Browse, error) {
	sel, err := s.selections()
	if err != nil {
		return nil, err
	}
	sec := music.Section{Title: "Genres", Empty: "No charts right now"}
	for i := range sel {
		if !strings.HasPrefix(sel[i].URN, genreSelection) || sel[i].Items == nil {
			continue
		}
		for j := range sel[i].Items.Collection {
			c := &sel[i].Items.Collection[j]
			p := toPlaylist(c, "")
			if !strings.HasPrefix(p.ID, systemPrefix) {
				continue
			}
			sec.Links = append(sec.Links, music.Link{Title: p.Name, Subtitle: p.Owner, ImageURL: p.ImageURL, Page: "genre:" + p.ID})
		}
	}
	return &music.Browse{Title: "Charts", Sections: []music.Section{sec}}, nil
}

// genre is a genre's chart, and the playlists of the genre.
func (s *Source) genre(urn string) (*music.Browse, error) {
	chart, err := s.set(urn)
	if err != nil {
		return nil, err
	}
	card := toPlaylist(chart, "")
	b := &music.Browse{Title: card.Name}
	if tracks := toTracks(chart.Tracks); len(tracks) > 0 {
		title := strings.TrimSpace(chart.Description)
		if title == "" {
			title = "Top Tracks"
		}
		b.Sections = append(b.Sections, music.Section{Title: title, Tracks: tracks})
	}
	lists := music.Section{Title: "Playlists", Playlists: []music.Playlist{card}}
	if !strings.HasSuffix(urn, ":all-genres") && card.Name != "" {
		var tagged listing
		q := url.Values{"q": {"*"}, "filter.genre_or_tag": {card.Name}, "limit": {"20"}}
		if err := s.c.get("search/playlists_without_albums", q, &tagged); err == nil {
			for i := range tagged.Collection {
				lists.Playlists = append(lists.Playlists, toPlaylist(&tagged.Collection[i], s.myID()))
			}
		}
	}
	b.Sections = append(b.Sections, lists)
	return b, nil
}

// userPage is a listener's page: what they posted, and their playlists.
func (s *Source) userPage(uid string) (*music.Browse, error) {
	if !numeric(uid) {
		return nil, music.ErrUnsupported
	}
	var u object
	if err := s.c.get("users/"+uid, nil, &u); err != nil {
		return nil, err
	}
	me := s.myID()
	b := &music.Browse{Title: u.Username, ImageURL: avatar(&u), Description: u.Description}
	var tracks, sets listing
	if err := s.c.get("users/"+uid+"/tracks", listQuery(), &tracks); err == nil {
		sec := section("Tracks", tracks.Collection, me)
		if len(sec.Tracks) > 0 {
			b.Sections = append(b.Sections, sec)
		}
	}
	if err := s.c.get("users/"+uid+"/playlists_without_albums", listQuery(), &sets); err == nil {
		sec := section("Playlists", sets.Collection, me)
		if len(sec.Playlists) > 0 {
			b.Sections = append(b.Sections, sec)
		}
	}
	return b, nil
}

func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	if !numeric(id) {
		return nil, music.ErrUnavailable
	}
	var u object
	if err := s.c.get("users/"+id, nil, &u); err != nil {
		return nil, err
	}
	p := &music.ArtistPage{Artist: toArtist(&u)}
	p.Artist.ImageURL = sized(p.Artist.ImageURL, large)
	var top listing
	if err := s.c.get("users/"+id+"/toptracks", url.Values{"limit": {"10"}}, &top); err == nil {
		p.Tracks = toTracks(top.Collection)
	}
	if len(p.Tracks) == 0 {
		var all listing
		if err := s.c.get("users/"+id+"/tracks", listQuery(), &all); err == nil {
			p.Tracks = toTracks(all.Collection)
		}
	}
	var albums listing
	if err := s.c.get("users/"+id+"/albums", url.Values{"limit": {"24"}}, &albums); err == nil {
		for i := range albums.Collection {
			p.Albums = append(p.Albums, toAlbum(&albums.Collection[i]))
		}
	}
	return p, nil
}

// Album opens an album: a set, or the album a track names, "track:<id>",
// which is the set of that title it's in, else one of its uploader's that
// holds it, else the track alone as a single.
func (s *Source) Album(id string) (*music.AlbumPage, error) {
	if tid, ok := strings.CutPrefix(id, trackAlbum); ok {
		return s.trackAlbum(tid)
	}
	set, err := s.set(id)
	if err != nil {
		return nil, err
	}
	a := toAlbum(set)
	a.ImageURL = sized(a.ImageURL, large)
	return &music.AlbumPage{Album: a, Tracks: toTracks(set.Tracks)}, nil
}

func (s *Source) trackAlbum(tid string) (*music.AlbumPage, error) {
	if !numeric(tid) {
		return nil, music.ErrUnavailable
	}
	var t object
	if err := s.c.get("tracks/"+tid, nil, &t); err != nil {
		return nil, err
	}
	named := ""
	if t.Publisher != nil {
		named = plain(t.Publisher.AlbumTitle)
	}
	var sets listing
	s.c.get("tracks/"+tid+"/albums", url.Values{"representation": {"mini"}, "limit": {"20"}}, &sets)
	pick := ""
	for _, set := range sets.Collection {
		if named != "" && plain(set.Title) == named {
			pick = string(set.ID)
			break
		}
	}
	if pick == "" && t.User != nil {
		for _, set := range sets.Collection {
			if set.User != nil && set.User.ID == t.User.ID {
				pick = string(set.ID)
				break
			}
		}
	}
	if pick != "" && numeric(pick) {
		return s.Album(pick)
	}
	tr, ok := toTrack(&t)
	if !ok {
		return nil, music.ErrUnavailable
	}
	a := music.Album{ID: trackAlbum + tid, Name: tr.Album.Name, ImageURL: sized(tr.Album.ImageURL, large),
		Artists: tr.Artists, Released: tr.Album.Released, URL: tr.URL}
	if a.Name == "" {
		a.Name = tr.Name
	}
	return &music.AlbumPage{Album: a, Tracks: []music.Track{tr}}, nil
}

// plain is a title as it compares.
func plain(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func (s *Source) Playlist(id string) (*music.Playlist, error) {
	set, err := s.set(id)
	if err != nil {
		return nil, err
	}
	p := toPlaylist(set, s.myID())
	p.ImageURL = sized(p.ImageURL, large)
	p.Tracks = toTracks(set.Tracks)
	p.TrackCount = len(p.Tracks)
	return &p, nil
}

// set reads a playlist or an album with all its tracks: those it lists by ID
// alone are read in batches.
func (s *Source) set(sid string) (*object, error) {
	var set object
	var err error
	switch {
	case strings.HasPrefix(sid, systemPrefix):
		err = s.c.get("system-playlists/"+url.PathEscape(sid), nil, &set)
	case numeric(sid):
		err = s.c.get("playlists/"+sid, nil, &set)
	default:
		return nil, music.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, t := range set.Tracks {
		if t.stub() && t.ID != "" {
			missing = append(missing, string(t.ID))
		}
	}
	if len(missing) > 0 {
		full := map[id]object{}
		for start := 0; start < len(missing); start += 50 {
			end := min(start+50, len(missing))
			var got []object
			if err := s.c.get("tracks", url.Values{"ids": {strings.Join(missing[start:end], ",")}}, &got); err != nil {
				return nil, err
			}
			for _, t := range got {
				full[t.ID] = t
			}
		}
		for i, t := range set.Tracks {
			if f, ok := full[t.ID]; ok && t.stub() {
				set.Tracks[i] = f
			}
		}
	}
	return &set, nil
}

// Recent is the listener's play history when signed in, what played in the
// app when not.
func (s *Source) Recent() ([]music.Track, error) {
	if s.c.signedIn() {
		var l listing
		if err := s.c.get("me/play-history/tracks", url.Values{"limit": {"500"}, "linked_partitioning": {"1"}}, &l); err == nil {
			var out []music.Track
			for i := range l.Collection {
				if t, ok := toTrack(l.Collection[i].Track); ok {
					out = append(out, t)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]music.Track(nil), s.recent...), nil
}

// Played keeps what played, for Recent and the stations, and adds it to the
// listener's history at SoundCloud.
func (s *Source) Played(t music.Track) {
	s.mu.Lock()
	out := []music.Track{t}
	for _, r := range s.recent {
		if r.ID != t.ID && len(out) < 50 {
			out = append(out, r)
		}
	}
	s.recent = out
	s.mu.Unlock()
	s.save()
	if s.c.signedIn() && numeric(t.ID) {
		go s.c.call("POST", "me/play-history", nil, map[string]string{"track_urn": "soundcloud:tracks:" + t.ID}, nil)
	}
}
