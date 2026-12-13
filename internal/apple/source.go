package apple

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"bitchord/internal/music"
	"bitchord/internal/widevine"
)

// Source is Apple Music as a TubeMusic music.Source.
type Source struct {
	c      *client
	dir    string
	signIn WebSignInFunc
	relay  *streamRelay

	// openCDMFunc is injectable for tests; defaults to widevine.Open("").
	openCDMFunc func() (decryptor, error)

	cdmMu sync.Mutex
	cdm   decryptor

	mu           sync.Mutex
	userToken    string
	storefront   string
	accountName  string
	accountImg   string
	widevinePath string
	recent       []music.Track
	songStations map[string]string // catalog trackID -> Apple continuous station ID
}

type savedSession struct {
	UserToken    string        `json:"userToken,omitempty"`
	Storefront   string        `json:"storefront,omitempty"`
	Name         string        `json:"name,omitempty"`
	ImageURL     string        `json:"imageUrl,omitempty"`
	WidevinePath string        `json:"widevinePath,omitempty"`
	Recent       []music.Track `json:"recent,omitempty"`
}

// New constructs an Apple Music source storing its session and cached bearer
// token inside dir. signIn opens the web sign-in window when SignIn is called.
func New(dir string, signIn WebSignInFunc) (*Source, error) {
	s := &Source{
		c:            newClient(dir),
		dir:          dir,
		signIn:       signIn,
		relay:        newStreamRelay(),
		songStations: map[string]string{},
	}
	s.load()
	return s, nil
}

func (s *Source) sessionPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, "session.json")
}

func (s *Source) load() {
	if p := s.sessionPath(); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			var st savedSession
			if json.Unmarshal(data, &st) == nil {
				s.userToken = st.UserToken
				s.storefront = st.Storefront
				s.accountName = st.Name
				s.accountImg = st.ImageURL
				s.widevinePath = st.WidevinePath
				s.recent = st.Recent
			}
		}
	}
	if s.userToken == "" {
		if envTok := envUserTokenValue(); envTok != "" {
			s.userToken = envTok
		}
	}
	if s.userToken != "" {
		s.c.setUserToken(s.userToken)
	}
	if s.storefront != "" {
		s.c.setStorefront(s.storefront)
	}
	if s.widevinePath != "" {
		widevine.SetConfigured(s.widevinePath)
	}
}

func (s *Source) save() {
	p := s.sessionPath()
	if p == "" {
		return
	}
	s.mu.Lock()
	st := savedSession{
		UserToken:    s.userToken,
		Storefront:   s.storefront,
		Name:         s.accountName,
		ImageURL:     s.accountImg,
		WidevinePath: s.widevinePath,
		Recent:       append([]music.Track(nil), s.recent...),
	}
	s.mu.Unlock()
	if data, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = writeFile(p, data)
	}
}

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "Apple Music",
		Playback: music.PlaybackStream,
		// Strict non-piracy compliance: encrypted Apple Music streams may never be downloaded or exported.
		Download: false,
		Settings: []music.Setting{
			{
				Key:   "userToken",
				Label: "Media User Token",
				Help:  "Optional media-user-token cookie from music.apple.com for manual sign-in.",
				Type:  "password",
			},
			{
				Key:   "widevinePath",
				Label: "Widevine CDM Path",
				Help:  "Optional path to the system Widevine CDM library. Leave empty to auto-detect from installed browsers.",
				Type:  "text",
			},
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "New", Page: "new", Icon: "star"},
			{Title: "Charts", Page: "charts", Icon: "chart"},
			{Title: "Genres", Page: "genres", Icon: "note"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
		},
	}
}

var capabilities = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true, "suggest": true,
	"home": true, "browse": true, "album": true, "artist": true,
	"playlist": true, "playlists": true,
	"liked": true, "recent": true, "played": true, "isLiked": true, "like": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true,
	"savePlaylist": true,
	"followArtist": true,
	"saveAlbum": true, "savedAlbums": true,
	"stations": true, "stationNext": true,
	"lyrics": true,
	"stream": true,
}

func (s *Source) Can(what string) bool { return capabilities[what] }

func (s *Source) Setting(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch key {
	case "userToken":
		return s.userToken
	case "widevinePath":
		return s.widevinePath
	default:
		return ""
	}
}

func (s *Source) SetSetting(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case "userToken":
		var tok string
		if value != "" {
			var err error
			tok, err = parseUserToken(value)
			if err != nil {
				return err
			}
		}
		s.mu.Lock()
		s.userToken = tok
		s.storefront = ""
		s.accountName = ""
		s.accountImg = ""
		s.mu.Unlock()
		s.c.setUserToken(tok)
		s.save()
		return nil
	case "widevinePath":
		s.mu.Lock()
		s.widevinePath = value
		s.mu.Unlock()
		widevine.SetConfigured(value)
		s.resetCDM()
		s.save()
		return nil
	default:
		return nil
	}
}

// --- Accounts ---

func (s *Source) SignIn() (*music.Account, error) {
	var raw string
	s.mu.Lock()
	existing := s.userToken
	s.mu.Unlock()

	if s.signIn != nil {
		cookies, err := s.signIn(playerPage, playerOrigin, []string{mediaUserTokenCookie})
		if err != nil {
			return nil, err
		}
		raw = cookies
	} else if existing != "" {
		raw = existing
	} else if envTok := envUserTokenValue(); envTok != "" {
		raw = envTok
	} else {
		return nil, music.ErrUnsupported
	}

	tok, err := parseUserToken(raw)
	if err != nil {
		return nil, music.Fail(music.ErrSignIn, err.Error())
	}

	s.c.setUserToken(tok)
	sf, err := s.c.fetchStorefront()
	if err != nil {
		s.c.setUserToken(existing)
		return nil, err
	}
	s.c.setStorefront(sf)

	if active, err := s.c.checkSubscription(); err == nil && !active {
		s.c.setUserToken(existing)
		return nil, music.Fail(music.ErrSignIn, "This Apple ID does not have an active Apple Music subscription")
	}

	name, img := s.c.fetchProfile()
	s.mu.Lock()
	s.userToken = tok
	s.storefront = sf
	s.accountName = name
	s.accountImg = img
	s.mu.Unlock()
	s.save()

	return &music.Account{ID: sf, Name: name, ImageURL: img}, nil
}

func (s *Source) SignOut() error {
	s.c.setUserToken("")
	s.mu.Lock()
	s.userToken = ""
	s.storefront = ""
	s.accountName = ""
	s.accountImg = ""
	clear(s.songStations)
	s.mu.Unlock()
	s.save()
	return nil
}

func (s *Source) Account() (*music.Account, error) {
	if !s.c.signedIn() {
		return nil, nil
	}
	sf, err := s.c.fetchStorefront()
	if err != nil {
		if errors.Is(err, music.ErrSignIn) {
			return nil, nil
		}
		return nil, err
	}
	s.c.setStorefront(sf)
	name, img := s.c.fetchProfile()

	s.mu.Lock()
	changed := s.storefront != sf || s.accountName != name || s.accountImg != img
	s.storefront = sf
	s.accountName = name
	s.accountImg = img
	s.mu.Unlock()
	if changed {
		s.save()
	}
	return &music.Account{ID: sf, Name: name, ImageURL: img}, nil
}

// --- Search & Suggestions ---

func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return &music.SearchResult{}, nil
	}
	var typ string
	q := url.Values{
		"term":  {query},
		"limit": {strconv.Itoa(searchPageSize)},
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	switch kind {
	case music.SearchTracks:
		typ = "songs"
		q.Set("include[songs]", "artists,albums")
	case music.SearchAlbums:
		typ = "albums"
		q.Set("include[albums]", "artists")
	case music.SearchArtists:
		typ = "artists"
	case music.SearchPlaylists:
		typ = "playlists"
		q.Set("extend", "trackCount")
	default:
		return nil, music.ErrUnsupported
	}
	q.Set("types", typ)

	var ans wireAnswer
	if err := s.c.get(s.c.catalogPath("/search"), q, &ans); err != nil {
		return nil, err
	}
	var results wireSearchResults
	if len(ans.Results) > 0 {
		_ = json.Unmarshal(ans.Results, &results)
	}

	sf := s.c.storefrontName()
	out := &music.SearchResult{}
	switch kind {
	case music.SearchTracks:
		for i := range results.Songs.Data {
			if tr, ok := toTrack(&results.Songs.Data[i], sf); ok {
				out.Tracks = append(out.Tracks, tr)
			}
		}
		out.More = results.Songs.Next != "" && len(out.Tracks) > 0
	case music.SearchAlbums:
		for i := range results.Albums.Data {
			if alb, ok := toAlbum(&results.Albums.Data[i], sf); ok {
				out.Albums = append(out.Albums, alb)
			}
		}
		out.More = results.Albums.Next != "" && len(out.Albums) > 0
	case music.SearchArtists:
		for i := range results.Artists.Data {
			if ar, ok := toArtist(&results.Artists.Data[i], sf); ok {
				out.Artists = append(out.Artists, ar)
			}
		}
		out.More = results.Artists.Next != "" && len(out.Artists) > 0
	case music.SearchPlaylists:
		for i := range results.Playlists.Data {
			if pl, ok := toPlaylist(&results.Playlists.Data[i], sf); ok {
				out.Playlists = append(out.Playlists, pl)
			}
		}
		out.More = results.Playlists.Next != "" && len(out.Playlists) > 0
	}
	return out, nil
}

func (s *Source) Suggest(query string) ([]string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	q := url.Values{
		"term":  {query},
		"kinds": {"terms"},
		"limit": {"10"},
	}
	var resp struct {
		Results struct {
			Suggestions []struct {
				DisplayTerm string `json:"displayTerm"`
				SearchTerm  string `json:"searchTerm"`
			} `json:"suggestions"`
		} `json:"results"`
	}
	if err := s.c.get(s.c.catalogPath("/search/suggestions"), q, &resp); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(resp.Results.Suggestions))
	for _, sg := range resp.Results.Suggestions {
		term := strings.TrimSpace(sg.DisplayTerm)
		if term == "" {
			term = strings.TrimSpace(sg.SearchTerm)
		}
		if term != "" {
			out = append(out, term)
		}
	}
	return out, nil
}

// --- Unsupported methods ---

func (s *Source) LikeEpisode(string, bool) error            { return music.ErrUnsupported }
func (s *Source) Shows() ([]music.Show, error)              { return nil, music.ErrUnsupported }
func (s *Source) Show(string, int) (*music.ShowPage, error) { return nil, music.ErrUnsupported }
func (s *Source) SubscribeShow(string, bool) error          { return music.ErrUnsupported }
func (s *Source) Comments(string, int) (*music.CommentPage, error) {
	return nil, music.ErrUnsupported
}
func (s *Source) LikeComment(string, string, bool) error       { return music.ErrUnsupported }
func (s *Source) PostComment(string, string) (*music.Comment, error) { return nil, music.ErrUnsupported }
func (s *Source) RemotePlay([]string, int, int64) error        { return music.ErrUnsupported }
func (s *Source) RemotePause() error                           { return music.ErrUnsupported }
func (s *Source) RemoteResume() error                          { return music.ErrUnsupported }
func (s *Source) RemoteSeek(int64) error                       { return music.ErrUnsupported }
func (s *Source) RemoteVolume(int) error                       { return music.ErrUnsupported }
func (s *Source) RemoteState() (*music.RemoteState, error)     { return nil, music.ErrUnsupported }
func (s *Source) RemoteDevices() ([]music.Device, error)       { return nil, music.ErrUnsupported }
func (s *Source) RemoteUse(string) error                       { return music.ErrUnsupported }

var (
	_ music.Source    = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
	_ music.Scrobbler = (*Source)(nil)
)
