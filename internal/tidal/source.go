// Package tidal is Tidal, as a source of the app: the listener's catalog and
// library once they sign in with their Tidal account, which plays what their
// plan lets it.
package tidal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// Source is Tidal, as a source of the app.
type Source struct {
	http          *http.Client
	v1, v2, auth  string // the APIs' addresses, which tests point elsewhere
	dir           string
	openURL       func(string) error
	poll, slowing time.Duration // the shortest wait between sign-in polls, and what slow_down adds

	renew sync.Mutex // held while a token is read or renewed
	mu    sync.Mutex
	sess  *session
	show  func(music.SignInPrompt)
	owner string // the listener's name, which credits their own playlists

	recent []music.Track
	radios map[string]*radio
	// favs are the IDs of the listener's favorites by kind (TRACK, ALBUM,
	// ARTIST, PLAYLIST), read at favsAt.
	favs   map[string]map[string]bool
	favsAt time.Time
}

// radio is a station playing: what it gave already, and where it goes on.
type radio struct {
	seen   map[string]bool
	offset int
	done   bool
}

// New returns the source, keeping its sign-in in dir. openURL opens the page
// where the listener approves the sign-in.
func New(dir string, openURL func(string) error) (*Source, error) {
	s := &Source{
		http: &http.Client{Timeout: 30 * time.Second},
		v1:   apiV1, v2: apiV2, auth: authAPI,
		dir: dir, openURL: openURL,
		poll: time.Second, slowing: 5 * time.Second,
		radios: map[string]*radio{},
	}
	s.load()
	return s, nil
}

// saved is what the source keeps between runs.
type saved struct {
	Session *session      `json:"session,omitempty"`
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
		if st.Session != nil && st.Session.RefreshToken != "" {
			s.sess = st.Session
		}
		s.recent = st.Recent
	}
}

func (s *Source) save() {
	s.mu.Lock()
	st := saved{Session: s.sess, Recent: append([]music.Track(nil), s.recent...)}
	s.mu.Unlock()
	data, _ := json.MarshalIndent(st, "", "  ")
	os.MkdirAll(s.dir, 0o700)
	tmp := s.statePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, s.statePath())
	}
}

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "Tidal",
		Playback: music.PlaybackStream,
		// No Download: Tidal lets songs be kept only in its own apps.
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Explore", Page: "pages/explore", Icon: "star"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
		},
	}
}

var can = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true, "home": true, "browse": true,
	"album": true, "artist": true, "playlist": true, "playlists": true,
	"liked": true, "recent": true, "isLiked": true, "like": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true, "savePlaylist": true,
	"followArtist": true, "saveAlbum": true, "savedAlbums": true,
	"stations": true, "stationNext": true,
	"lyrics": true, "stream": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string          { return "" }
func (s *Source) SetSetting(key, value string) error { return nil }

// OnSignInPrompt says what to do with the code the listener approves.
func (s *Source) OnSignInPrompt(show func(music.SignInPrompt)) {
	s.mu.Lock()
	s.show = show
	s.mu.Unlock()
}

// user is who's signed in, by Tidal's ID.
func (s *Source) user() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess == nil {
		return "", music.ErrSignIn
	}
	return s.sess.UserID, nil
}

// Accounts

// SignIn signs in with Tidal's device flow: the listener approves a code on
// Tidal's page, which opens, while the source polls for the approval.
func (s *Source) SignIn() (*music.Account, error) {
	var dev struct {
		DeviceCode              string `json:"deviceCode"`
		UserCode                string `json:"userCode"`
		VerificationURI         string `json:"verificationUri"`
		VerificationURIComplete string `json:"verificationUriComplete"`
		ExpiresIn               int64  `json:"expiresIn"`
		Interval                int64  `json:"interval"`
	}
	status, oe, err := s.oauth("/device_authorization", url.Values{"client_id": {deviceClientID}, "scope": {scope}}, &dev)
	if err != nil {
		return nil, err
	}
	if status/100 != 2 || dev.DeviceCode == "" {
		return nil, fmt.Errorf("tidal: couldn't start the sign-in: HTTP %d %s", status, oe.Error)
	}
	approve := dev.VerificationURIComplete
	if approve == "" {
		approve = linkHost + "/" + dev.UserCode
	}
	if !strings.HasPrefix(approve, "http") {
		approve = "https://" + approve
	}
	shown := strings.TrimPrefix(dev.VerificationURI, "https://")
	if shown == "" {
		shown = linkHost
	}
	s.mu.Lock()
	show := s.show
	s.mu.Unlock()
	if show != nil {
		show(music.SignInPrompt{QR: approve, Text: fmt.Sprintf("Approve the sign-in on Tidal's page, or go to %s and enter %s", shown, dev.UserCode)})
	}
	if s.openURL != nil {
		s.openURL(approve)
	}

	wait := max(time.Duration(dev.Interval)*time.Second, s.poll)
	if dev.ExpiresIn <= 0 {
		dev.ExpiresIn = 300
	}
	deadline := time.Now().Add(time.Duration(dev.ExpiresIn) * time.Second)
	expired := music.Fail(music.ErrSignIn, "The Tidal sign-in code expired. Try again.")
	for {
		time.Sleep(wait)
		if time.Now().After(deadline) {
			return nil, expired
		}
		var tok tokenAnswer
		status, oe, err := s.oauth("/token", url.Values{
			"client_id":     {deviceClientID},
			"client_secret": {deviceClientSecret},
			"device_code":   {dev.DeviceCode},
			"grant_type":    {deviceGrant},
			"scope":         {scope},
		}, &tok)
		if err != nil {
			continue // a poll that fails says nothing of the approval
		}
		if status/100 == 2 {
			if err := s.start(tok); err != nil {
				return nil, err
			}
			break
		}
		switch oe.Error {
		case "authorization_pending":
		case "slow_down", "":
			wait += s.slowing
		case "expired_token":
			return nil, expired
		case "access_denied":
			return nil, music.Fail(music.ErrSignIn, "The Tidal sign-in was declined")
		default:
			return nil, music.Fail(music.ErrSignIn, "Tidal refused the sign-in: "+oe.Error)
		}
	}
	acc, err := s.Account()
	if err == nil && acc == nil {
		err = music.Fail(music.ErrSignIn, "Tidal didn't take the sign-in")
	}
	return acc, err
}

// start keeps the session a device approval gave.
func (s *Source) start(tok tokenAnswer) error {
	user := tok.User.UserID
	if user == "" {
		user = tok.UserID
	}
	if tok.AccessToken == "" || tok.RefreshToken == "" || user == "" {
		return music.Fail(music.ErrSignIn, "Tidal didn't take the sign-in")
	}
	country := tok.User.CountryCode
	if country == "" {
		country = "US"
	}
	s.mu.Lock()
	s.sess = &session{AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken,
		Expires: time.Now().Unix() + tok.ExpiresIn, UserID: string(user), Country: country}
	s.favs, s.owner = nil, ""
	s.mu.Unlock()
	// The session's country is where the listener is now, which decides
	// what the catalog holds.
	var cur struct {
		CountryCode string `json:"countryCode"`
	}
	if s.get(s.v1+"/sessions", nil, &cur) == nil && cur.CountryCode != "" {
		s.mu.Lock()
		if s.sess != nil {
			moved := *s.sess
			moved.Country = cur.CountryCode
			s.sess = &moved
		}
		s.mu.Unlock()
	}
	s.save()
	return nil
}

func (s *Source) SignOut() error {
	s.mu.Lock()
	s.sess, s.favs, s.owner = nil, nil, ""
	s.mu.Unlock()
	s.save()
	return nil
}

func (s *Source) Account() (*music.Account, error) {
	user, err := s.user()
	if err != nil {
		return nil, nil
	}
	var u struct {
		ID        id     `json:"id"`
		Username  string `json:"username"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Picture   string `json:"picture"`
	}
	if err := s.get(s.v1+"/users/"+esc(user), nil, &u); err != nil {
		if errors.Is(err, music.ErrSignIn) {
			return nil, nil
		}
		return nil, err
	}
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = u.Username
	}
	if name == "" {
		name = "Tidal"
	}
	s.mu.Lock()
	s.owner = name
	s.mu.Unlock()
	return &music.Account{ID: user, Name: name, ImageURL: image(u.Picture, 210, 210)}, nil
}

// Search

var searchTypes = map[music.SearchKind]string{
	music.SearchTracks: "TRACKS", music.SearchAlbums: "ALBUMS",
	music.SearchArtists: "ARTISTS", music.SearchPlaylists: "PLAYLISTS",
}

const searchPage = 50

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	types, ok := searchTypes[kind]
	if !ok {
		return nil, music.ErrUnsupported
	}
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	var found map[string]list
	err = s.get(s.v1+"/search", url.Values{
		"query": {query}, "types": {types},
		"limit": {strconv.Itoa(searchPage)}, "offset": {strconv.Itoa(offset)},
	}, &found)
	if err != nil {
		return nil, err
	}
	l := found[strings.ToLower(types)]
	res := &music.SearchResult{}
	switch kind {
	case music.SearchTracks:
		res.Tracks = tracksOf(l.Items)
	case music.SearchAlbums:
		res.Albums = albumsOf(l.Items)
	case music.SearchArtists:
		res.Artists = artistsOf(l.Items)
	case music.SearchPlaylists:
		res.Playlists = playlistsOf(l.Items, user)
	}
	res.More = len(l.Items) > 0 && offset+len(l.Items) < l.Total
	return res, nil
}

func (s *Source) Suggest(string) ([]string, error) { return nil, music.ErrUnsupported }

// Pages

// Home is Tidal's own home feed, or its older home page if the feed fails.
func (s *Source) Home() (*music.Browse, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	var feed struct {
		Items []struct {
			Title string            `json:"title"`
			Items []json.RawMessage `json:"items"`
		} `json:"items"`
	}
	err = s.get(s.v2+"/home/feed/static", url.Values{"deviceType": {"BROWSER"}, "locale": {"en_US"}, "platform": {"WEB"}}, &feed)
	if errors.Is(err, music.ErrSignIn) {
		return nil, err
	}
	var secs []music.Section
	if err == nil {
		for _, m := range feed.Items {
			sec := music.Section{Title: m.Title}
			for _, raw := range m.Items {
				var card struct {
					Type string          `json:"type"`
					Data json.RawMessage `json:"data"`
				}
				if json.Unmarshal(raw, &card) == nil && len(card.Data) > 0 {
					addCard(&sec, card.Type, card.Data, user)
				}
			}
			if len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists) > 0 {
				secs = append(secs, sec)
			}
		}
	}
	if len(secs) == 0 {
		b, err := s.Browse("pages/home")
		if err != nil {
			return nil, err
		}
		b.Title = ""
		return b, nil
	}
	return &music.Browse{Sections: secs}, nil
}

// Browse opens one of Tidal's pages, by its path, such as pages/explore.
func (s *Source) Browse(page string) (*music.Browse, error) {
	if !strings.HasPrefix(page, pagesID) || strings.Contains(page, "..") || strings.ContainsAny(page, "?#") {
		return nil, music.ErrUnsupported
	}
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	var p wPage
	if err := s.get(s.v1+"/"+page, url.Values{"deviceType": {"BROWSER"}}, &p); err != nil {
		return nil, err
	}
	return &music.Browse{Title: p.Title, Sections: p.sections(user)}, nil
}

func (s *Source) Album(albumID string) (*music.AlbumPage, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	var a wAlbum
	if err := s.get(s.v1+"/albums/"+esc(albumID), nil, &a); err != nil {
		return nil, err
	}
	items, err := s.all(s.v1+"/albums/"+esc(albumID)+"/tracks", nil, 100)
	if err != nil {
		return nil, err
	}
	p := &music.AlbumPage{Album: albumOf(a), Tracks: tracksOf(items)}
	p.Album.Saved = s.favorite("ALBUM", albumID)
	for i := range p.Tracks {
		if p.Tracks[i].Album.ImageURL == "" {
			p.Tracks[i].Album.ImageURL = p.Album.ImageURL
		}
	}
	return p, nil
}

func (s *Source) Artist(artistID string) (*music.ArtistPage, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	base := s.v1 + "/artists/" + esc(artistID)
	var a wArtist
	if err := s.get(base, nil, &a); err != nil {
		return nil, err
	}
	p := &music.ArtistPage{Artist: artistOf(a)}
	p.Artist.Following = s.favorite("ARTIST", artistID)
	if top, err := s.page(base+"/toptracks", nil, 0, 20); err == nil {
		p.Tracks = tracksOf(top.Items)
	}
	seen := map[string]bool{}
	for _, filter := range []string{"", "EPSANDSINGLES"} {
		q := url.Values{}
		if filter != "" {
			q.Set("filter", filter)
		}
		l, err := s.page(base+"/albums", q, 0, 50)
		if err != nil {
			continue
		}
		for _, al := range albumsOf(l.Items) {
			if !seen[al.ID] {
				seen[al.ID] = true
				p.Albums = append(p.Albums, al)
			}
		}
	}
	return p, nil
}

func (s *Source) Playlist(playlistID string) (*music.Playlist, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	if mix, ok := strings.CutPrefix(playlistID, mixID); ok {
		pl, tracks, err := s.mix(mix)
		if err != nil {
			return nil, err
		}
		pl.Tracks, pl.TrackCount = tracks, len(tracks)
		return &pl, nil
	}
	_, data, err := s.do(call{url: s.v1 + "/playlists/" + esc(playlistID)})
	if err != nil {
		return nil, err
	}
	p, ok := playlistFrom(data, user)
	if !ok {
		return nil, fmt.Errorf("tidal: unreadable playlist %s", playlistID)
	}
	items, err := s.all(s.v1+"/playlists/"+esc(playlistID)+"/items", nil, 100)
	if err != nil {
		return nil, err
	}
	p.Tracks = tracksOf(items)
	p.TrackCount = len(p.Tracks)
	s.credit(&p)
	if !p.Mine {
		p.Saved = s.favorite("PLAYLIST", playlistID)
	}
	return &p, nil
}

// mix reads a mix of Tidal's, which plays as a playlist.
func (s *Source) mix(mix string) (music.Playlist, []music.Track, error) {
	var p wPage
	if err := s.get(s.v1+"/pages/mix", url.Values{"mixId": {mix}, "deviceType": {"BROWSER"}}, &p); err != nil {
		return music.Playlist{}, nil, err
	}
	pl, tracks := p.mix()
	pl.ID, pl.Owner, pl.URL = mixID+mix, "TIDAL", browse+"mix/"+mix
	if pl.ImageURL == "" && len(tracks) > 0 {
		pl.ImageURL = tracks[0].Album.ImageURL
	}
	return pl, tracks, nil
}

// credit names the listener as the owner of their own playlist.
func (s *Source) credit(p *music.Playlist) {
	if !p.Mine || p.Owner != "" {
		return
	}
	s.mu.Lock()
	p.Owner = s.owner
	s.mu.Unlock()
}

// Library

func (s *Source) Playlists() ([]music.Playlist, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	items, err := s.all(s.v1+"/users/"+esc(user)+"/playlistsAndFavoritePlaylists",
		url.Values{"order": {"DATE"}, "orderDirection": {"DESC"}}, 50)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	known := s.owner != ""
	s.mu.Unlock()
	if !known {
		s.Account()
	}
	out := playlistsOf(items, user)
	for i := range out {
		s.credit(&out[i])
		out[i].Saved = !out[i].Mine
	}
	// The mixes the listener saved, which only the newer API lists.
	cursor := ""
	for range maxPages {
		q := url.Values{"limit": {"50"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Items  []json.RawMessage `json:"items"`
			Cursor string            `json:"cursor"`
		}
		if s.get(s.v2+"/favorites/mixes", q, &page) != nil {
			break
		}
		for _, raw := range page.Items {
			if m, ok := mixFrom(raw); ok {
				m.Saved = true
				out = append(out, m)
			}
		}
		if cursor = page.Cursor; cursor == "" {
			break
		}
	}
	return out, nil
}

const likedPage = 100

func (s *Source) Liked(offset int) (*music.Page, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	l, err := s.page(s.v1+"/users/"+esc(user)+"/favorites/tracks",
		url.Values{"order": {"DATE"}, "orderDirection": {"DESC"}}, offset, likedPage)
	if err != nil {
		return nil, err
	}
	return &music.Page{Tracks: tracksOf(l.Items), More: len(l.Items) > 0 && offset+len(l.Items) < l.Total}, nil
}

func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	l, err := s.page(s.v1+"/users/"+esc(user)+"/favorites/albums",
		url.Values{"order": {"DATE"}, "orderDirection": {"DESC"}}, offset, 50)
	if err != nil {
		return nil, err
	}
	albums := albumsOf(l.Items)
	for i := range albums {
		albums[i].Saved = true
	}
	return &music.AlbumList{Albums: albums, More: len(l.Items) > 0 && offset+len(l.Items) < l.Total}, nil
}

// Recent is what played in the app: Tidal keeps no history the API reads.
func (s *Source) Recent() ([]music.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]music.Track(nil), s.recent...), nil
}

// Played keeps what played, for Recent and the stations.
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
}

// favorites are the IDs of the listener's favorites, read again after a while.
func (s *Source) favorites() map[string]map[string]bool {
	s.mu.Lock()
	favs, at := s.favs, s.favsAt
	s.mu.Unlock()
	if favs != nil && time.Since(at) < 5*time.Minute {
		return favs
	}
	user, err := s.user()
	if err != nil {
		return nil
	}
	var ids map[string][]id
	if err := s.get(s.v1+"/users/"+esc(user)+"/favorites/ids", nil, &ids); err != nil {
		return favs
	}
	favs = map[string]map[string]bool{}
	for kind, list := range ids {
		set := map[string]bool{}
		for _, i := range list {
			set[string(i)] = true
		}
		favs[kind] = set
	}
	s.mu.Lock()
	s.favs, s.favsAt = favs, time.Now()
	s.mu.Unlock()
	return favs
}

func (s *Source) favorite(kind, itemID string) bool {
	favs := s.favorites()
	s.mu.Lock()
	defer s.mu.Unlock()
	return favs[kind][itemID]
}

// setFavorite adds an item to the listener's favorites of a kind, or takes it
// out: tracks, albums, artists or playlists, by the field that names it.
func (s *Source) setFavorite(kind, field, itemID string, on bool) error {
	user, err := s.user()
	if err != nil {
		return err
	}
	base := s.v1 + "/users/" + esc(user) + "/favorites/" + kind
	if on {
		_, _, err = s.do(call{method: http.MethodPost, url: base, form: url.Values{field: {itemID}}})
	} else {
		_, _, err = s.do(call{method: http.MethodDelete, url: base + "/" + esc(itemID)})
	}
	if err != nil {
		return err
	}
	key := strings.ToUpper(strings.TrimSuffix(kind, "s"))
	s.mu.Lock()
	if s.favs != nil {
		if s.favs[key] == nil {
			s.favs[key] = map[string]bool{}
		}
		s.favs[key][itemID] = on
	}
	s.mu.Unlock()
	return nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	favs := s.favorites()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range ids {
		out[i] = favs["TRACK"][i]
	}
	return out, nil
}

func (s *Source) Like(trackID string, on bool) error {
	return s.setFavorite("tracks", "trackIds", trackID, on)
}

func (s *Source) SaveAlbum(albumID string, on bool) error {
	return s.setFavorite("albums", "albumIds", albumID, on)
}

func (s *Source) FollowArtist(artistID string, on bool) error {
	return s.setFavorite("artists", "artistIds", artistID, on)
}

// SavePlaylist saves someone else's playlist, or one of Tidal's mixes, to
// the listener's, or lets it go.
func (s *Source) SavePlaylist(playlistID string, on bool) error {
	mix, ok := strings.CutPrefix(playlistID, mixID)
	if !ok {
		return s.setFavorite("playlists", "uuids", playlistID, on)
	}
	change := "remove"
	if on {
		change = "add"
	}
	_, _, err := s.do(call{method: http.MethodPut, url: s.v2 + "/favorites/mixes/" + change,
		query: url.Values{"mixIds": {mix}, "onArtifactNotFound": {"FAIL"}}})
	return err
}

// Stations are radios of the songs played last: Tidal's own radio of each.

const (
	trackRadio  = "track:"
	artistRadio = "artist:"
)

func (s *Source) Stations() ([]music.Station, error) {
	s.mu.Lock()
	recent := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	var out []music.Station
	for _, t := range recent {
		if len(out) == 12 {
			break
		}
		st, _ := s.SongStation(t)
		out = append(out, st)
	}
	return out, nil
}

// SongStation is Tidal's radio of a song, which AutoPlay plays on with.
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" {
		return music.Station{}, false
	}
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{ID: trackRadio + t.ID, Name: t.Name + " Radio", Description: desc, ImageURL: t.Album.ImageURL}, true
}

// StationNext answers the next tracks of a radio of a track, of an artist or
// of a mix, leaving out those it gave already.
func (s *Source) StationNext(stationID string) ([]music.Track, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	r := s.radios[stationID]
	if r == nil {
		if len(s.radios) > 100 {
			clear(s.radios)
		}
		r = &radio{seen: map[string]bool{}}
		s.radios[stationID] = r
	}
	offset, done := r.offset, r.done
	s.mu.Unlock()
	if done {
		return nil, nil
	}
	var tracks []music.Track
	var got int
	var err error
	switch kind, rest, _ := strings.Cut(stationID, ":"); kind + ":" {
	case trackRadio, artistRadio:
		path := "/tracks/"
		if kind+":" == artistRadio {
			path = "/artists/"
		}
		var l list
		l, err = s.page(s.v1+path+esc(rest)+"/radio", nil, offset, 100)
		tracks, got = tracksOf(l.Items), len(l.Items)
		if kind+":" == trackRadio && offset == 0 && (err != nil || got == 0) {
			// A track with no radio may still have a mix of its own.
			var m struct {
				ID string `json:"id"`
			}
			if err = s.get(s.v1+"/tracks/"+esc(rest)+"/mix", nil, &m); err == nil && m.ID != "" {
				_, tracks, err = s.mix(m.ID)
			}
			got = 0
		}
	case mixID:
		_, tracks, err = s.mix(rest)
	default:
		return nil, music.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.offset += got
	r.done = got == 0
	var fresh []music.Track
	for _, t := range tracks {
		if !r.seen[t.ID] && !t.Unavailable {
			r.seen[t.ID] = true
			fresh = append(fresh, t)
		}
	}
	return fresh, nil
}

// Lyrics are Tidal's timed lyrics of the track; it has untimed ones for more
// tracks, which the app has nowhere to show.
func (s *Source) Lyrics(trackID string) (*music.Lyrics, error) {
	var l struct {
		Lyrics    string `json:"lyrics"`
		Subtitles string `json:"subtitles"`
	}
	err := s.get(s.v1+"/tracks/"+esc(trackID)+"/lyrics", nil, &l)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil, music.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(l.Subtitles) == "" {
		return nil, music.ErrUnavailable
	}
	return &music.Lyrics{LRC: l.Subtitles}, nil
}

// What Tidal doesn't do here.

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
	_ music.Prompter  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
)
