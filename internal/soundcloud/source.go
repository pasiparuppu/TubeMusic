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

// New returns the source, keeping its session in dir. signIn shows
// SoundCloud's sign-in page.
func New(dir string, signIn WebSignInFunc) (*Source, error) {
	s := &Source{
		c: newClient(dir), dir: dir, signIn: signIn, hls: &relay{},
		pagers: map[string]map[int]string{}, radios: map[string]*radio{},
	}
	s.c.changed = s.save
	s.c.challenge = s.botCheck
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
			{Title: "Charts", Page: "charts", Icon: "chart"},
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
	"comments": true, "likeComment": true, "postComment": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string          { return "" }
func (s *Source) SetSetting(key, value string) error { return nil }

// Accounts

// botCheck shows the captcha of SoundCloud's bot check, as the sign-in page
// is shown, and answers the cookies it leaves, the check's among them.
func (s *Source) botCheck(captcha string) (string, error) {
	if s.signIn == nil {
		return "", music.ErrUnsupported
	}
	return s.signIn(captcha, siteBase, []string{"datadome"})
}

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

// What SoundCloud doesn't do here.

func (s *Source) LikeEpisode(string, bool) error            { return music.ErrUnsupported }
func (s *Source) Shows() ([]music.Show, error)              { return nil, music.ErrUnsupported }
func (s *Source) Show(string, int) (*music.ShowPage, error) { return nil, music.ErrUnsupported }
func (s *Source) SubscribeShow(string, bool) error          { return music.ErrUnsupported }
func (s *Source) Lyrics(string) (*music.Lyrics, error)      { return nil, music.ErrUnsupported }
func (s *Source) RemotePlay([]string, int, int64) error     { return music.ErrUnsupported }
func (s *Source) RemotePause() error                        { return music.ErrUnsupported }
func (s *Source) RemoteResume() error                       { return music.ErrUnsupported }
func (s *Source) RemoteSeek(int64) error                    { return music.ErrUnsupported }
func (s *Source) RemoteVolume(int) error                    { return music.ErrUnsupported }
func (s *Source) RemoteState() (*music.RemoteState, error)  { return nil, music.ErrUnsupported }
func (s *Source) RemoteDevices() ([]music.Device, error)    { return nil, music.ErrUnsupported }
func (s *Source) RemoteUse(string) error                    { return music.ErrUnsupported }

// FollowArtist isn't done: api-v2 takes a follow only with a signature the
// web player makes with a key hidden in its scripts.
func (s *Source) FollowArtist(string, bool) error { return music.ErrUnsupported }

var (
	_ music.Source    = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
)
