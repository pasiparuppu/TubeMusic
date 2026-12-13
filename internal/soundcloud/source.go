// Package soundcloud is SoundCloud as a source of the app, through api-v2,
// the API of its own web player: its catalog anonymously, and the listener's
// likes, playlists and feed once they sign in.
package soundcloud

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// pageSize is how many rows a page of a list asks for.
const pageSize = 30

// WebSignInFunc shows a sign-in page in a window and answers the cookies of
// cookiesOf once all those named in until are there.
type WebSignInFunc func(url, cookiesOf string, until []string) (string, error)

// Source is SoundCloud, as a source of the app.
type Source struct {
	c      *client
	dir    string
	signIn WebSignInFunc
	hls    *relay

	mu      sync.Mutex
	me      string // who's signed in, by ID
	name    string
	recent  []music.Track
	pagers  map[string]map[int]string // the next_href of the page at an offset, by list
	radios  map[string]*radio
	liked   map[string]bool
	likedAt time.Time
}

// radio is a station playing: what it gave already, and where it goes on.
type radio struct {
	seen map[string]bool
	next string
}

// New returns the source, keeping its session in dir. signIn shows
// SoundCloud's sign-in page.
func New(dir string, signIn WebSignInFunc) (*Source, error) {
	s := &Source{
		c: newClient(dir), dir: dir, signIn: signIn, hls: &relay{},
		pagers: map[string]map[int]string{}, radios: map[string]*radio{},
	}
	s.c.renewed = s.save
	s.load()
	return s, nil
}

// saved is what the source keeps between runs.
type saved struct {
	Cookies string        `json:"cookies,omitempty"`
	User    string        `json:"user,omitempty"`
	Name    string        `json:"name,omitempty"`
	Recent  []music.Track `json:"recent,omitempty"`
}

func (s *Source) statePath() string { return filepath.Join(s.dir, "session.json") }

func (s *Source) load() {
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		return
	}
	var st saved
	if json.Unmarshal(data, &st) == nil {
		s.c.setSession(st.Cookies)
		s.me, s.name, s.recent = st.User, st.Name, st.Recent
	}
}

func (s *Source) save() {
	s.mu.Lock()
	st := saved{Cookies: s.c.session(), User: s.me, Name: s.name, Recent: append([]music.Track(nil), s.recent...)}
	s.mu.Unlock()
	if data, err := json.MarshalIndent(st, "", "  "); err == nil {
		writeFile(s.statePath(), data)
	}
}

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "SoundCloud",
		Playback: music.PlaybackStream,
		// No Download: SoundCloud's terms let its songs be heard, not kept,
		// but where an artist offers the file on their page.
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
		},
	}
}

var can = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true, "suggest": true,
	"home": true, "browse": true, "album": true, "artist": true, "playlist": true,
	"playlists": true, "liked": true, "recent": true, "played": true, "isLiked": true, "like": true,
	"stations": true, "stationNext": true, "stream": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true, "savePlaylist": true,
	"saveAlbum": true, "savedAlbums": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string          { return "" }
func (s *Source) SetSetting(key, value string) error { return nil }

// Accounts

const signInURL = "https://soundcloud.com/signin"

func (s *Source) SignIn() (*music.Account, error) {
	if s.signIn == nil {
		return nil, music.ErrUnsupported
	}
	cookies, err := s.signIn(signInURL, siteBase, []string{"oauth_token"})
	if err != nil {
		return nil, err
	}
	s.c.setSession(cookies)
	acc, err := s.Account()
	if err != nil || acc == nil {
		s.c.setSession("")
		if err == nil {
			err = music.Fail(music.ErrSignIn, "SoundCloud didn't take the sign-in")
		}
		return nil, err
	}
	s.forgetLikes()
	s.save()
	return acc, nil
}

func (s *Source) SignOut() error {
	s.c.setSession("")
	s.mu.Lock()
	s.me, s.name = "", ""
	s.mu.Unlock()
	s.forgetLikes()
	s.save()
	return nil
}

func (s *Source) Account() (*music.Account, error) {
	if !s.c.signedIn() {
		return nil, nil
	}
	var me object
	if err := s.c.get("me", nil, &me); err != nil {
		if errors.Is(err, music.ErrSignIn) {
			return nil, nil
		}
		return nil, err
	}
	if me.ID == "" {
		return nil, nil
	}
	s.mu.Lock()
	changed := s.me != string(me.ID) || s.name != me.Username
	s.me, s.name = string(me.ID), me.Username
	s.mu.Unlock()
	if changed {
		s.save()
	}
	return &music.Account{ID: string(me.ID), Name: me.Username, ImageURL: avatar(&me), Page: "user:" + string(me.ID)}, nil
}

// user is the ID of who's signed in, asked for if it isn't known.
func (s *Source) user() (string, error) {
	if !s.c.signedIn() {
		return "", music.ErrSignIn
	}
	s.mu.Lock()
	me := s.me
	s.mu.Unlock()
	if me != "" {
		return me, nil
	}
	acc, err := s.Account()
	if err != nil {
		return "", err
	}
	if acc == nil {
		return "", music.ErrSignIn
	}
	return acc.ID, nil
}

// myID is who's signed in, or empty, without asking.
func (s *Source) myID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.me
}

// Lists a page at a time

// page reads the page of list key at offset: from path at 0, and from the
// next_href the page before named after.
func (s *Source) page(key, path string, query url.Values, offset int) (*listing, error) {
	if offset > 0 {
		s.mu.Lock()
		next := s.pagers[key][offset]
		s.mu.Unlock()
		if next == "" {
			return &listing{}, nil
		}
		path, query = next, nil
	}
	var l listing
	if err := s.c.get(path, query, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

// more keeps where the page after the one at offset of n rows starts, and
// reports whether there is one.
func (s *Source) more(key string, offset, n int, next string) bool {
	if next == "" || n == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pagers[key]
	if p == nil {
		if len(s.pagers) > 200 {
			clear(s.pagers)
		}
		p = map[int]string{}
		s.pagers[key] = p
	}
	p[offset+n] = next
	return true
}

func listQuery(kv ...string) url.Values {
	q := url.Values{"limit": {strconv.Itoa(pageSize)}, "linked_partitioning": {"1"}}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return q
}

// Search

var searchPaths = map[music.SearchKind]string{
	music.SearchTracks:    "search/tracks",
	music.SearchAlbums:    "search/albums",
	music.SearchArtists:   "search/users",
	music.SearchPlaylists: "search/playlists_without_albums",
}

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	path, ok := searchPaths[kind]
	if !ok {
		return nil, music.ErrUnsupported
	}
	var l listing
	q := listQuery("q", query, "offset", strconv.Itoa(offset))
	if err := s.c.get(path, q, &l); err != nil {
		return nil, err
	}
	res := &music.SearchResult{More: l.NextHref != ""}
	me := s.myID()
	for i := range l.Collection {
		o := &l.Collection[i]
		switch kind {
		case music.SearchTracks:
			if t, ok := toTrack(o); ok {
				res.Tracks = append(res.Tracks, t)
			}
		case music.SearchAlbums:
			res.Albums = append(res.Albums, toAlbum(o))
		case music.SearchArtists:
			res.Artists = append(res.Artists, toArtist(o))
		case music.SearchPlaylists:
			res.Playlists = append(res.Playlists, toPlaylist(o, me))
		}
	}
	res.More = res.More && res.Len() > 0
	return res, nil
}

func (s *Source) Suggest(query string) ([]string, error) {
	var l struct {
		Collection []struct {
			Output string `json:"output"`
			Query  string `json:"query"`
		} `json:"collection"`
	}
	if err := s.c.get("search/queries", url.Values{"q": {query}, "limit": {"10"}}, &l); err != nil {
		return nil, err
	}
	var out []string
	for _, c := range l.Collection {
		if t := c.Output; t != "" {
			out = append(out, t)
		} else if c.Query != "" {
			out = append(out, c.Query)
		}
	}
	return out, nil
}

// Pages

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
	var sel listing
	if err := s.c.get("mixed-selections", url.Values{"limit": {"20"}}, &sel); err == nil {
		for i := range sel.Collection {
			x := &sel.Collection[i]
			if x.Items == nil || x.Title == "" {
				continue
			}
			sec := section(x.Title, x.Items.Collection, s.myID())
			if !empty(sec) {
				secs = append(secs, sec)
			}
		}
	} else if firstErr == nil {
		firstErr = err
	}
	if len(secs) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return &music.Browse{Sections: secs}, nil
}

// Browse opens "user:<id>", a listener's page: what they posted, and their
// playlists.
func (s *Source) Browse(page string) (*music.Browse, error) {
	uid, ok := strings.CutPrefix(page, "user:")
	if !ok || !numeric(uid) {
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

func (s *Source) Album(id string) (*music.AlbumPage, error) {
	set, err := s.set(id)
	if err != nil {
		return nil, err
	}
	return &music.AlbumPage{Album: toAlbum(set), Tracks: toTracks(set.Tracks)}, nil
}

func (s *Source) Playlist(id string) (*music.Playlist, error) {
	set, err := s.set(id)
	if err != nil {
		return nil, err
	}
	p := toPlaylist(set, s.myID())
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
		if err := s.c.get("me/play-history/tracks", url.Values{"limit": {"50"}, "linked_partitioning": {"1"}}, &l); err == nil {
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

// Stations are radios of the songs played last: SoundCloud's related tracks
// of each, which go on with what's like it.

const stationPrefix = "related:"

func station(t music.Track) music.Station {
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{ID: stationPrefix + t.ID, Name: t.Name + " Radio", Description: desc, ImageURL: t.Album.ImageURL}
}

func (s *Source) Stations() ([]music.Station, error) {
	s.mu.Lock()
	recent := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	var out []music.Station
	for _, t := range recent {
		if len(out) == 12 {
			break
		}
		out = append(out, station(t))
	}
	return out, nil
}

// SongStation is the radio of a song's related tracks, which AutoPlay plays
// on with.
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if !numeric(t.ID) {
		return music.Station{}, false
	}
	return station(t), true
}

func (s *Source) StationNext(id string) ([]music.Track, error) {
	tid, ok := strings.CutPrefix(id, stationPrefix)
	if !ok || !numeric(tid) {
		return nil, music.ErrUnavailable
	}
	s.mu.Lock()
	r := s.radios[id]
	if r == nil {
		if len(s.radios) > 100 {
			clear(s.radios)
		}
		r = &radio{seen: map[string]bool{tid: true}}
		s.radios[id] = r
	}
	path, query := r.next, url.Values(nil)
	s.mu.Unlock()
	if path == "" {
		path, query = "tracks/"+tid+"/related", listQuery()
	}
	var l listing
	if err := s.c.get(path, query, &l); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var fresh []music.Track
	for _, t := range toTracks(l.Collection) {
		if !r.seen[t.ID] && !t.Unavailable {
			r.seen[t.ID] = true
			fresh = append(fresh, t)
		}
	}
	r.next = l.NextHref
	return fresh, nil
}

// What SoundCloud doesn't do here.

func (s *Source) LikeEpisode(string, bool) error                   { return music.ErrUnsupported }
func (s *Source) FollowArtist(string, bool) error                  { return music.ErrUnsupported }
func (s *Source) Shows() ([]music.Show, error)                     { return nil, music.ErrUnsupported }
func (s *Source) Show(string, int) (*music.ShowPage, error)        { return nil, music.ErrUnsupported }
func (s *Source) SubscribeShow(string, bool) error                 { return music.ErrUnsupported }
func (s *Source) Comments(string, int) (*music.CommentPage, error) { return nil, music.ErrUnsupported }
func (s *Source) LikeComment(string, string, bool) error           { return music.ErrUnsupported }
func (s *Source) PostComment(string, string) (*music.Comment, error) {
	return nil, music.ErrUnsupported
}
func (s *Source) Lyrics(string) (*music.Lyrics, error)     { return nil, music.ErrUnsupported }
func (s *Source) RemotePlay([]string, int, int64) error    { return music.ErrUnsupported }
func (s *Source) RemotePause() error                       { return music.ErrUnsupported }
func (s *Source) RemoteResume() error                      { return music.ErrUnsupported }
func (s *Source) RemoteSeek(int64) error                   { return music.ErrUnsupported }
func (s *Source) RemoteVolume(int) error                   { return music.ErrUnsupported }
func (s *Source) RemoteState() (*music.RemoteState, error) { return nil, music.ErrUnsupported }
func (s *Source) RemoteDevices() ([]music.Device, error)   { return nil, music.ErrUnsupported }
func (s *Source) RemoteUse(string) error                   { return music.ErrUnsupported }

var (
	_ music.Source    = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
)
