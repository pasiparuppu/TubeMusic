// Package subsonic is the listener's own music server as a source: any that
// speaks the Subsonic API, such as Navidrome, Gonic or Airsonic, and the
// OpenSubsonic extensions of those that have them.
package subsonic

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// SourceID is the ID the Subsonic source's tracks carry.
const SourceID = "subsonic"

// Source is a Subsonic server, signed in to with the listener's username and
// password.
type Source struct {
	dir     string
	openURL func(string) error
	hc      *http.Client

	mu sync.Mutex
	st saved
	// password is what the listener typed, kept only until signing in makes
	// a token of it.
	password string
	songs    map[string]song // what was shown, for Stream and Lyrics
	liked    map[string]bool
	likedAt  time.Time
	radios   map[string]map[string]bool // the songs each station gave already
}

// saved is what the source keeps between runs. Auth holds a token and its
// salt, not the password, unless the server takes no tokens: then it has to
// keep the password to sign each call with.
type saved struct {
	Server     string        `json:"server,omitempty"`
	Username   string        `json:"username,omitempty"`
	Auth       auth          `json:"auth"`
	Name       string        `json:"name,omitempty"`
	Extensions []string      `json:"extensions,omitempty"`
	Recent     []music.Track `json:"recent,omitempty"`
}

// New returns the source, keeping its settings and session in dir.
func New(dir string, openURL func(string) error) (*Source, error) {
	s := &Source{
		dir: dir, openURL: openURL,
		hc:     &http.Client{Timeout: 30 * time.Second},
		songs:  map[string]song{},
		radios: map[string]map[string]bool{},
	}
	s.load()
	return s, nil
}

func (s *Source) statePath() string { return filepath.Join(s.dir, "subsonic.json") }

func (s *Source) load() {
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		return
	}
	json.Unmarshal(data, &s.st)
}

func (s *Source) save() {
	s.mu.Lock()
	data, _ := json.MarshalIndent(s.st, "", "  ")
	s.mu.Unlock()
	os.MkdirAll(s.dir, 0o700)
	tmp := s.statePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, s.statePath())
	}
}

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "Subsonic",
		Playback: music.PlaybackStream,
		// The listener's own server: their songs are theirs to keep.
		Download: true,
		Settings: []music.Setting{
			{Key: "server", Label: "Server address", Help: "Such as https://music.example.com"},
			{Key: "username", Label: "Username"},
			{Key: "password", Label: "Password", Type: "password", Help: "Used to sign in. Only a token made from it is kept."},
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Artists", Page: "artists", Icon: "artist"},
			{Title: "Albums", Page: "albums:alphabeticalByName", Icon: "album"},
			{Builtin: "savedAlbums"},
			{Builtin: "stations"},
			{Builtin: "liked"},
		},
	}
}

var can = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true,
	"home":   true, "browse": true, "album": true, "artist": true, "playlist": true,
	"playlists": true, "liked": true, "recent": true, "isLiked": true, "like": true,
	"followArtist": true, "saveAlbum": true, "savedAlbums": true,
	"stations": true, "stationNext": true,
	"lyrics": true, "stream": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch key {
	case "server":
		return s.st.Server
	case "username":
		return s.st.Username
	case "password":
		return s.password
	}
	return ""
}

// SetSetting keeps a setting. Another server or username signs out; a
// password waits in memory for SignIn.
func (s *Source) SetSetting(key, value string) error {
	value = strings.TrimSpace(value)
	s.mu.Lock()
	switch key {
	case "server", "username":
		old := &s.st.Server
		if key == "username" {
			old = &s.st.Username
		}
		if *old != value {
			*old = value
			s.signedOut()
		}
	case "password":
		s.password = value
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	s.save()
	return nil
}

// signedOut forgets the session. Called with s.mu held.
func (s *Source) signedOut() {
	s.st.Auth, s.st.Name, s.st.Extensions = auth{}, "", nil
	s.liked, s.likedAt = nil, time.Time{}
}

// creds are the server and auth to call with.
func (s *Source) creds() (string, auth) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return normalizeServer(s.st.Server), s.st.Auth
}

func (s *Source) has(ext string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.st.Extensions, ext)
}

var errSetup = music.Fail(music.ErrSetup, "Fill in the server address, username and password in Settings")

// signedIn answers the server and auth to call with, signing in first if the
// listener gave a password but hasn't yet.
func (s *Source) signedIn() (string, auth, error) {
	server, a := s.creds()
	if a.ok() {
		return server, a, nil
	}
	s.mu.Lock()
	pending := s.password != "" && s.st.Username != ""
	s.mu.Unlock()
	if server == "" || !pending {
		return "", auth{}, errSetup
	}
	if _, err := s.SignIn(); err != nil {
		return "", auth{}, err
	}
	server, a = s.creds()
	return server, a, nil
}

// call makes a call as the listener.
func (s *Source) call(method string, args url.Values) (*response, error) {
	server, a, err := s.signedIn()
	if err != nil {
		return nil, err
	}
	return get(s.hc, server, a, method, args)
}

// Accounts

// SignIn checks the server takes the listener's password, then keeps a token
// of it in its place, or the password, for a server that takes no tokens.
func (s *Source) SignIn() (*music.Account, error) {
	s.mu.Lock()
	server, username, password, old := normalizeServer(s.st.Server), s.st.Username, s.password, s.st.Auth
	s.mu.Unlock()
	if server == "" || username == "" {
		return nil, errSetup
	}
	var a auth
	switch {
	case password != "":
		a = tokenAuth(username, password)
	case old.ok() && old.Username == username:
		a = old // signed in already: check it still holds
	default:
		return nil, errSetup
	}
	r, err := get(s.hc, server, a, "ping", nil)
	if refusesTokens(err) && password != "" {
		a = auth{Username: username, Password: password}
		r, err = get(s.hc, server, a, "ping", nil)
	}
	if err != nil {
		return nil, err
	}
	name := username
	if u, err := get(s.hc, server, a, "getUser", url.Values{"username": {username}}); err == nil && u.User != nil && u.User.Username != "" {
		name = u.User.Username
	} else if errors.Is(err, music.ErrSignIn) {
		return nil, err
	}
	var exts []string
	if r.OpenSubsonic {
		if e, err := get(s.hc, server, a, "getOpenSubsonicExtensions", nil); err == nil {
			for _, x := range e.OpenSubsonicExtensions {
				exts = append(exts, x.Name)
			}
		}
	}
	s.mu.Lock()
	s.signedOut()
	s.st.Auth, s.st.Name, s.st.Extensions = a, name, exts
	s.password = ""
	s.mu.Unlock()
	s.save()
	return &music.Account{ID: username, Name: name}, nil
}

func (s *Source) SignOut() error {
	s.mu.Lock()
	s.signedOut()
	s.password = ""
	s.mu.Unlock()
	s.save()
	return nil
}

func (s *Source) Account() (*music.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.st.Auth.ok() {
		return nil, nil
	}
	name := s.st.Name
	if name == "" {
		name = s.st.Auth.Username
	}
	return &music.Account{ID: s.st.Auth.Username, Name: name}, nil
}

func (s *Source) owner() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Auth.Username
}

// remember keeps songs' details for Stream and Lyrics, which get only an ID.
func (s *Source) remember(xs []song) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range xs {
		if len(s.songs) > 20000 {
			clear(s.songs)
		}
		s.songs[string(x.ID)] = x
	}
}

// song is a song's details, from what was shown or else from the server.
func (s *Source) song(trackID string) (song, error) {
	s.mu.Lock()
	x, ok := s.songs[trackID]
	s.mu.Unlock()
	if ok {
		return x, nil
	}
	r, err := s.call("getSong", url.Values{"id": {trackID}})
	if err != nil {
		return song{}, err
	}
	if r.Song == nil {
		return song{}, music.ErrUnavailable
	}
	s.remember([]song{*r.Song})
	return *r.Song, nil
}

// Search

const searchPage = 30

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	args := url.Values{"query": {query}, "songCount": {"0"}, "albumCount": {"0"}, "artistCount": {"0"}}
	n, off := strconv.Itoa(searchPage), strconv.Itoa(offset)
	switch kind {
	case music.SearchTracks:
		args.Set("songCount", n)
		args.Set("songOffset", off)
	case music.SearchAlbums:
		args.Set("albumCount", n)
		args.Set("albumOffset", off)
	case music.SearchArtists:
		args.Set("artistCount", n)
		args.Set("artistOffset", off)
	case music.SearchPlaylists:
		return s.searchPlaylists(query, offset)
	default:
		return nil, music.ErrUnsupported
	}
	r, err := s.call("search3", args)
	if err != nil {
		return nil, err
	}
	res := &music.SearchResult{}
	if l := r.SearchResult3; l != nil {
		res.Tracks = s.tracks(l.Song)
		res.Albums = s.albums(l.Album)
		res.Artists = s.artists(l.Artist)
	}
	res.More = res.Len() == searchPage
	return res, nil
}

// searchPlaylists finds the playlists by name: the API searches no others.
func (s *Source) searchPlaylists(query string, offset int) (*music.SearchResult, error) {
	all, err := s.Playlists()
	if err != nil {
		return nil, err
	}
	res := &music.SearchResult{}
	q := strings.ToLower(query)
	for _, p := range all {
		if strings.Contains(strings.ToLower(p.Name), q) {
			res.Playlists = append(res.Playlists, p)
		}
	}
	if offset >= len(res.Playlists) {
		res.Playlists = nil
	} else {
		res.Playlists = res.Playlists[offset:]
	}
	return res, nil
}

func (s *Source) Suggest(string) ([]string, error) { return nil, music.ErrUnsupported }

// Pages

func (s *Source) Album(albumID string) (*music.AlbumPage, error) {
	r, err := s.call("getAlbum", url.Values{"id": {albumID}})
	if err != nil {
		return nil, err
	}
	if r.Album == nil {
		return nil, music.ErrUnavailable
	}
	return &music.AlbumPage{Album: s.album(*r.Album), Tracks: s.tracks(r.Album.Song)}, nil
}

func (s *Source) Artist(artistID string) (*music.ArtistPage, error) {
	r, err := s.call("getArtist", url.Values{"id": {artistID}})
	if err != nil {
		return nil, err
	}
	if r.Artist == nil {
		return nil, music.ErrUnavailable
	}
	p := &music.ArtistPage{Artist: s.artist(*r.Artist), Albums: s.albums(r.Artist.Album)}
	if top, err := s.call("getTopSongs", url.Values{"artist": {r.Artist.Name}, "count": {"10"}}); err == nil && top.TopSongs != nil {
		p.Tracks = s.tracks(top.TopSongs.Song)
	}
	return p, nil
}

func (s *Source) Playlist(playlistID string) (*music.Playlist, error) {
	r, err := s.call("getPlaylist", url.Values{"id": {playlistID}})
	if err != nil {
		return nil, err
	}
	if r.Playlist == nil {
		return nil, music.ErrUnavailable
	}
	p := s.playlist(*r.Playlist, s.owner())
	p.Tracks = s.tracks(r.Playlist.Entry)
	p.TrackCount = len(p.Tracks)
	return &p, nil
}

// albumLists are the lists of albums the server keeps, by getAlbumList2's type.
var albumLists = map[string]string{
	"newest":             "Recently Added",
	"recent":             "Recently Played",
	"frequent":           "Most Played",
	"random":             "Random Albums",
	"alphabeticalByName": "Albums",
}

func (s *Source) albumList(kind string, size int) ([]music.Album, error) {
	r, err := s.call("getAlbumList2", url.Values{"type": {kind}, "size": {strconv.Itoa(size)}})
	if err != nil {
		return nil, err
	}
	if r.AlbumList2 == nil {
		return nil, nil
	}
	return s.albums(r.AlbumList2.Album), nil
}

// Home is the server's lists of albums, and some songs at random.
func (s *Source) Home() (*music.Browse, error) {
	kinds := []string{"newest", "recent", "frequent", "random"}
	secs := make([]music.Section, len(kinds)+1)
	errs := make([]error, len(secs))
	var wg sync.WaitGroup
	for i, k := range kinds {
		wg.Go(func() {
			var albums []music.Album
			albums, errs[i] = s.albumList(k, 12)
			secs[i] = music.Section{Title: albumLists[k], Albums: albums, MorePage: "albums:" + k}
		})
	}
	wg.Go(func() {
		i := len(kinds)
		var r *response
		r, errs[i] = s.call("getRandomSongs", url.Values{"size": {"10"}})
		secs[i] = music.Section{Title: "Random Songs"}
		if r != nil && r.RandomSongs != nil {
			secs[i].Tracks = s.tracks(r.RandomSongs.Song)
		}
	})
	wg.Wait()
	b := &music.Browse{}
	for i, sec := range secs {
		if errs[i] != nil && (errors.Is(errs[i], music.ErrSignIn) || errors.Is(errs[i], music.ErrSetup)) {
			return nil, errs[i]
		}
		if len(sec.Albums)+len(sec.Tracks) > 0 {
			b.Sections = append(b.Sections, sec)
		}
	}
	if len(b.Sections) == 0 {
		for _, err := range errs {
			if err != nil {
				return nil, err
			}
		}
	}
	return b, nil
}

// Browse opens "artists", all of them, or "albums:<type>", a list of
// getAlbumList2.
func (s *Source) Browse(page string) (*music.Browse, error) {
	if page == "artists" {
		r, err := s.call("getArtists", nil)
		if err != nil {
			return nil, err
		}
		sec := music.Section{}
		if r.Artists != nil {
			for _, ix := range r.Artists.Index {
				sec.Artists = append(sec.Artists, s.artists(ix.Artist)...)
			}
		}
		return &music.Browse{Title: "Artists", Sections: []music.Section{sec}}, nil
	}
	if kind, ok := strings.CutPrefix(page, "albums:"); ok {
		title, known := albumLists[kind]
		if !known {
			return nil, music.ErrUnsupported
		}
		albums, err := s.albumList(kind, 500)
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: title, Sections: []music.Section{{Albums: albums}}}, nil
	}
	return nil, music.ErrUnsupported
}

// Library

func (s *Source) Playlists() ([]music.Playlist, error) {
	r, err := s.call("getPlaylists", nil)
	if err != nil {
		return nil, err
	}
	var out []music.Playlist
	if r.Playlists != nil {
		owner := s.owner()
		for _, p := range r.Playlists.Playlist {
			out = append(out, s.playlist(p, owner))
		}
	}
	return out, nil
}

func (s *Source) starred() (*lists, error) {
	r, err := s.call("getStarred2", nil)
	if err != nil {
		return nil, err
	}
	if r.Starred2 == nil {
		return &lists{}, nil
	}
	return r.Starred2, nil
}

// Liked is the starred songs, all on the first page.
func (s *Source) Liked(offset int) (*music.Page, error) {
	if offset > 0 {
		return &music.Page{}, nil
	}
	l, err := s.starred()
	if err != nil {
		return nil, err
	}
	liked := map[string]bool{}
	for _, x := range l.Song {
		liked[string(x.ID)] = true
	}
	s.mu.Lock()
	s.liked, s.likedAt = liked, time.Now()
	s.mu.Unlock()
	return &music.Page{Tracks: s.tracks(l.Song)}, nil
}

// Recent is what played in the app.
func (s *Source) Recent() ([]music.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]music.Track(nil), s.st.Recent...), nil
}

// Played keeps what played, for Recent and the stations, and scrobbles it to
// the server, for its own Recently Played and Most Played.
func (s *Source) Played(t music.Track) {
	s.mu.Lock()
	out := []music.Track{t}
	for _, r := range s.st.Recent {
		if r.ID != t.ID && len(out) < 50 {
			out = append(out, r)
		}
	}
	s.st.Recent = out
	signedIn := s.st.Auth.ok()
	s.mu.Unlock()
	s.save()
	if signedIn {
		s.call("scrobble", url.Values{"id": {t.ID}, "submission": {"true"},
			"time": {strconv.FormatInt(time.Now().UnixMilli(), 10)}})
	}
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	if _, a := s.creds(); !a.ok() {
		return map[string]bool{}, nil
	}
	s.mu.Lock()
	stale := s.liked == nil || time.Since(s.likedAt) > 10*time.Minute
	s.mu.Unlock()
	if stale {
		if _, err := s.Liked(0); err != nil {
			return nil, err
		}
	}
	out := map[string]bool{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		out[id] = s.liked[id]
	}
	return out, nil
}

// star stars or unstars a song (id), an album (albumId) or an artist
// (artistId).
func (s *Source) star(param, itemID string, on bool) error {
	method := "star"
	if !on {
		method = "unstar"
	}
	_, err := s.call(method, url.Values{param: {itemID}})
	return err
}

func (s *Source) Like(trackID string, on bool) error {
	if err := s.star("id", trackID, on); err != nil {
		return err
	}
	s.mu.Lock()
	if s.liked != nil {
		s.liked[trackID] = on
	}
	s.mu.Unlock()
	return nil
}

func (s *Source) FollowArtist(artistID string, on bool) error {
	return s.star("artistId", artistID, on)
}
func (s *Source) SaveAlbum(albumID string, on bool) error { return s.star("albumId", albumID, on) }

// SavedAlbums is the starred albums, all on the first page.
func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	if offset > 0 {
		return &music.AlbumList{}, nil
	}
	l, err := s.starred()
	if err != nil {
		return nil, err
	}
	return &music.AlbumList{Albums: s.albums(l.Album)}, nil
}

// Playlists of the listener's

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	r, err := s.call("createPlaylist", url.Values{"name": {name}})
	if err != nil {
		return nil, err
	}
	if r.Playlist != nil {
		p := s.playlist(*r.Playlist, s.owner())
		return &p, nil
	}
	// Servers before API 1.14 answer nothing: the newest of that name is it.
	all, err := s.Playlists()
	if err != nil {
		return nil, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Name == name && all[i].Mine {
			return &all[i], nil
		}
	}
	return &music.Playlist{Name: name, Mine: true}, nil
}

func (s *Source) RenamePlaylist(playlistID, name string) error {
	_, err := s.call("updatePlaylist", url.Values{"playlistId": {playlistID}, "name": {name}})
	return err
}

func (s *Source) DeletePlaylist(playlistID string) error {
	_, err := s.call("deletePlaylist", url.Values{"id": {playlistID}})
	return err
}

func (s *Source) AddToPlaylist(playlistID string, trackIDs []string) error {
	_, err := s.call("updatePlaylist", url.Values{"playlistId": {playlistID}, "songIdToAdd": trackIDs})
	return err
}

// entries are the IDs of a playlist's songs, in order.
func (s *Source) entries(playlistID string) ([]string, error) {
	r, err := s.call("getPlaylist", url.Values{"id": {playlistID}})
	if err != nil {
		return nil, err
	}
	if r.Playlist == nil {
		return nil, music.ErrUnavailable
	}
	out := make([]string, len(r.Playlist.Entry))
	for i, e := range r.Playlist.Entry {
		out[i] = string(e.ID)
	}
	return out, nil
}

// RemoveFromPlaylist removes every place the tracks are in the playlist, as
// the API removes by place.
func (s *Source) RemoveFromPlaylist(playlistID string, trackIDs []string) error {
	ids, err := s.entries(playlistID)
	if err != nil {
		return err
	}
	var at []string
	for i, x := range ids {
		if slices.Contains(trackIDs, x) {
			at = append(at, strconv.Itoa(i))
		}
	}
	if len(at) == 0 {
		return nil
	}
	_, err = s.call("updatePlaylist", url.Values{"playlistId": {playlistID}, "songIndexToRemove": at})
	return err
}

// MovePlaylistTrack writes the playlist's songs back in the new order, as the
// API has no move: createPlaylist with a playlistId replaces its songs.
func (s *Source) MovePlaylistTrack(playlistID string, from, to int) error {
	ids, err := s.entries(playlistID)
	if err != nil {
		return err
	}
	if from < 0 || from >= len(ids) || to < 0 || to >= len(ids) {
		return music.ErrUnavailable
	}
	if from == to {
		return nil
	}
	moved := ids[from]
	ids = slices.Delete(ids, from, from+1)
	ids = slices.Insert(ids, to, moved)
	_, err = s.call("createPlaylist", url.Values{"playlistId": {playlistID}, "songId": ids})
	return err
}

// Stations: a mix of songs at random, and radios of the songs played last,
// of what the server finds like them.

const (
	randomStation = "random"
	songStation   = "song:"
)

func (s *Source) Stations() ([]music.Station, error) {
	out := []music.Station{{ID: randomStation, Name: "Random Mix"}}
	recent, _ := s.Recent()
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

// SongStation is a radio of a song: songs the server finds like it.
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" {
		return music.Station{}, false
	}
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{ID: songStation + t.ID, Name: t.Name + " Radio", Description: desc, ImageURL: t.Album.ImageURL}, true
}

// StationNext answers songs the station hasn't given yet. A song's radio
// that runs out of like songs goes on at random.
func (s *Source) StationNext(stationID string) ([]music.Track, error) {
	var got []song
	if seed, ok := strings.CutPrefix(stationID, songStation); ok {
		r, err := s.call("getSimilarSongs", url.Values{"id": {seed}, "count": {"50"}})
		if err == nil && r.SimilarSongs != nil {
			got = r.SimilarSongs.Song
		} else if errors.Is(err, music.ErrSignIn) || errors.Is(err, music.ErrSetup) {
			return nil, err
		}
	} else if stationID != randomStation {
		return nil, music.ErrUnavailable
	}
	s.mu.Lock()
	seen := s.radios[stationID]
	if seen == nil {
		if len(s.radios) > 50 {
			clear(s.radios)
		}
		seen = map[string]bool{}
		if seed, ok := strings.CutPrefix(stationID, songStation); ok {
			seen[seed] = true
		}
		s.radios[stationID] = seen
	}
	s.mu.Unlock()
	fresh := s.unseen(seen, got)
	if len(fresh) == 0 {
		r, err := s.call("getRandomSongs", url.Values{"size": {"20"}})
		if err != nil {
			return nil, err
		}
		if r.RandomSongs != nil {
			fresh = s.unseen(seen, r.RandomSongs.Song)
		}
	}
	return s.tracks(fresh), nil
}

func (s *Source) unseen(seen map[string]bool, xs []song) []song {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []song
	for _, x := range xs {
		if !seen[string(x.ID)] {
			seen[string(x.ID)] = true
			out = append(out, x)
		}
	}
	return out
}

// Playing

// What the player decodes, by a file's suffix.
var playable = map[string]string{
	"mp3": "mp3", "flac": "flac", "ogg": "ogg", "oga": "ogg", "wav": "wav",
	"m4a": "m4a", "m4b": "m4a", "mp4": "m4a", "aac": "aac",
}

// plan is how to ask for a song: as it is (format raw) or made an MP3 of up
// to maxBitRate kbps.
type plan struct {
	format     string // raw or mp3
	maxBitRate int
	typ        string
	quality    string
}

// planStream picks the format for a song and the quality asked: the file as
// it is when the player decodes it and it's no bigger than asked, else an
// MP3 of 320 kbps (high) or 160 (standard).
func planStream(x song, quality string) plan {
	typ, ok := playable[strings.ToLower(x.Suffix)]
	lossless := typ == "flac" || typ == "wav" || typ == "m4a" && x.BitRate > 400
	limit := 320
	switch quality {
	case "lossless":
		limit = 0
	case "standard":
		limit = 160
	}
	if ok && (limit == 0 || !lossless && x.BitRate <= limit) {
		q := "high"
		switch {
		case lossless:
			q = "lossless"
		case x.BitRate > 0 && x.BitRate < 256:
			q = "standard"
		}
		return plan{format: "raw", typ: typ, quality: q}
	}
	if limit == 0 {
		limit = 320
	}
	q := "high"
	if limit < 256 {
		q = "standard"
	}
	return plan{format: "mp3", maxBitRate: limit, typ: "mp3", quality: q}
}

func (s *Source) Stream(trackID, quality string) (*music.Stream, error) {
	x, err := s.song(trackID)
	if err != nil {
		return nil, err
	}
	server, a, err := s.signedIn()
	if err != nil {
		return nil, err
	}
	p := planStream(x, quality)
	args := url.Values{"id": {trackID}, "format": {p.format}}
	st := &music.Stream{Type: p.typ, Quality: p.quality}
	if p.format == "raw" {
		st.BitRate, st.Size = x.BitRate, x.Size
	} else {
		args.Set("maxBitRate", strconv.Itoa(p.maxBitRate))
		args.Set("estimateContentLength", "true")
		st.BitRate = p.maxBitRate
	}
	if g := x.ReplayGain; g != nil {
		st.Gain, st.Peak = g.TrackGain, g.TrackPeak
		if st.Gain == 0 && st.Peak == 0 {
			st.Gain, st.Peak = g.AlbumGain, g.AlbumPeak
		}
	}
	st.URL = endpoint(server, a, "stream", args)
	return st, nil
}

// What a Subsonic server doesn't do here.

func (s *Source) SavePlaylist(string, bool) error                  { return music.ErrUnsupported }
func (s *Source) LikeEpisode(string, bool) error                   { return music.ErrUnsupported }
func (s *Source) Shows() ([]music.Show, error)                     { return nil, music.ErrUnsupported }
func (s *Source) Show(string, int) (*music.ShowPage, error)        { return nil, music.ErrUnsupported }
func (s *Source) SubscribeShow(string, bool) error                 { return music.ErrUnsupported }
func (s *Source) Comments(string, int) (*music.CommentPage, error) { return nil, music.ErrUnsupported }
func (s *Source) LikeComment(string, string, bool) error           { return music.ErrUnsupported }
func (s *Source) PostComment(string, string) (*music.Comment, error) {
	return nil, music.ErrUnsupported
}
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
