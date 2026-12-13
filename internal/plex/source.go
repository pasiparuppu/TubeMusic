// Package plex is a Plex Media Server as a source of the app: the
// listener's own music library, reached through their plex.tv account or at
// an address they give.
package plex

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bitchord/internal/music"
)

// SourceID is the ID the Plex source's tracks carry.
const SourceID = "plex"

// The keys of the source's settings.
const (
	keyServer    = "server"    // the machine ID of the server chosen, or "" for any
	keyServerURL = "serverUrl" // an address that wins over plex.tv's
	keyLibrary   = "library"   // the key of the music library, or "" for the first
)

// Source is a Plex Media Server.
type Source struct {
	dir     string
	openURL func(string) error
	http    *http.Client

	// Where plex.tv is, and how long things wait; tests change them.
	tv, auth           string
	pollEvery, pollFor time.Duration
	probeFor           time.Duration
	connMu             sync.Mutex // one connecting at a time
	mu                 sync.Mutex
	st                 state
	prompt             func(music.SignInPrompt)
	radios             map[string]map[string]bool // what each station gave already
	nearestGone        map[string]bool            // track stations without a sonic match
}

// state is what the source keeps between runs.
type state struct {
	ClientID string `json:"clientId"`
	Token    string `json:"token,omitempty"`

	Server    string `json:"server,omitempty"`
	ServerURL string `json:"serverUrl,omitempty"`
	Library   string `json:"library,omitempty"`

	// What was found, for the settings' choices and the next start.
	Servers  []serverInfo `json:"servers,omitempty"`
	Sections []section    `json:"sections,omitempty"`
	Conn     *conn        `json:"conn,omitempty"`
}

type serverInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// section is a music library of the server.
type section struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// conn is how the server is reached: its address, the token that opens it,
// its machine identifier, which playlists name tracks by, and the library.
type conn struct {
	Base    string `json:"base"`
	Token   string `json:"token,omitempty"`
	Machine string `json:"machine,omitempty"`
	Section string `json:"section,omitempty"`
	// Found says plex.tv gave the address, so it may be looked for again.
	Found bool `json:"found,omitempty"`
}

// New returns the source, keeping its sign-in and settings in dir. openURL
// opens a page in the browser, for signing in.
func New(dir string, openURL func(string) error) (*Source, error) {
	s := &Source{
		dir: dir, openURL: openURL, http: defaultHTTP(),
		tv: "https://plex.tv", auth: "https://app.plex.tv/auth",
		pollEvery: 2 * time.Second, pollFor: 15 * time.Minute, probeFor: 5 * time.Second,
		radios: map[string]map[string]bool{}, nearestGone: map[string]bool{},
	}
	if data, err := os.ReadFile(s.statePath()); err == nil {
		json.Unmarshal(data, &s.st)
	}
	if s.st.ClientID == "" {
		b := make([]byte, 16)
		rand.Read(b)
		s.st.ClientID = hex.EncodeToString(b)
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Source) statePath() string { return filepath.Join(s.dir, "plex.json") }

func (s *Source) save() error {
	s.mu.Lock()
	data, _ := json.MarshalIndent(s.st, "", "  ")
	s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

func (s *Source) clientID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.ClientID
}

func (s *Source) Info() music.Info {
	s.mu.Lock()
	servers := []music.SettingOption{{Value: "", Label: "Automatic"}}
	for _, sv := range s.st.Servers {
		servers = append(servers, music.SettingOption{Value: sv.ID, Label: sv.Name})
	}
	libs := []music.SettingOption{{Value: "", Label: "Automatic"}}
	for _, sec := range s.st.Sections {
		libs = append(libs, music.SettingOption{Value: sec.Key, Label: sec.Title})
	}
	s.mu.Unlock()
	return music.Info{
		ID:       SourceID,
		Name:     "Plex",
		Playback: music.PlaybackStream,
		// The listener's own server, of their own files.
		Download: true,
		Settings: []music.Setting{
			{Key: keyServer, Label: "Server", Type: "select", Options: servers},
			{Key: keyServerURL, Label: "Server address", Help: "Leave empty to find your server through plex.tv"},
			{Key: keyLibrary, Label: "Music library", Type: "select", Options: libs},
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Artists", Page: "artists", Icon: "artist"},
			{Title: "Albums", Page: "albums", Icon: "album"},
			{Title: "Genres", Page: "genres", Icon: "note"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
			{Title: "Liked Artists", Page: "likedArtists", Icon: "heart"},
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
	case keyServer:
		return s.st.Server
	case keyServerURL:
		return s.st.ServerURL
	case keyLibrary:
		return s.st.Library
	}
	return ""
}

// SetSetting keeps the setting; a server changed is found again, and a
// library changed is read from next.
func (s *Source) SetSetting(key, value string) error {
	s.mu.Lock()
	switch key {
	case keyServer:
		s.st.Server, s.st.Conn, s.st.Sections = value, nil, nil
	case keyServerURL:
		s.st.ServerURL, s.st.Conn, s.st.Sections = value, nil, nil
	case keyLibrary:
		s.st.Library = value
		if s.st.Conn != nil {
			s.st.Conn.Section = ""
		}
	default:
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	s.clearRadios()
	return s.save()
}

// Accounts

// OnSignInPrompt says what to do with what the sign-in wants shown: the page
// to approve it at, as a QR code for a phone.
func (s *Source) OnSignInPrompt(show func(music.SignInPrompt)) {
	s.mu.Lock()
	s.prompt = show
	s.mu.Unlock()
}

func (s *Source) SignIn() (*music.Account, error) {
	p, err := s.createPin()
	if err != nil {
		return nil, err
	}
	link := s.approveURL(p)
	s.mu.Lock()
	show := s.prompt
	s.mu.Unlock()
	if show != nil {
		show(music.SignInPrompt{QR: link, Text: "Approve TubeMusic in your browser, or scan the code with your phone."})
	}
	if s.openURL != nil {
		s.openURL(link)
	}
	token, err := s.waitPin(p)
	if err != nil {
		return nil, err
	}
	acc, err := s.user(token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.st.Token, s.st.Conn = token, nil
	s.mu.Unlock()
	s.clearRadios()
	if err := s.save(); err != nil {
		return nil, err
	}
	// Finding the server now fills in the settings' choices; one that
	// can't be reached yet is looked for again as it's needed.
	s.server()
	return acc, nil
}

func (s *Source) SignOut() error {
	s.mu.Lock()
	s.st.Token, s.st.Conn, s.st.Servers, s.st.Sections = "", nil, nil, nil
	s.mu.Unlock()
	s.clearRadios()
	return s.save()
}

// Account is the plex.tv account signed in, or nil, as when the server is
// reached by its address alone.
func (s *Source) Account() (*music.Account, error) {
	s.mu.Lock()
	token := s.st.Token
	s.mu.Unlock()
	if token == "" {
		return nil, nil
	}
	return s.user(token)
}

func (s *Source) clearRadios() {
	s.mu.Lock()
	clear(s.radios)
	clear(s.nearestGone)
	s.mu.Unlock()
}

// decodeJSON reads a JSON answer into out, leaving it as it was if it
// doesn't read.
func decodeJSON(resp *http.Response, out any) {
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err == nil {
		json.Unmarshal(data, out)
	}
}

// What Plex doesn't do here.

func (s *Source) Suggest(string) ([]string, error)                 { return nil, music.ErrUnsupported }
func (s *Source) LikeEpisode(string, bool) error                   { return music.ErrUnsupported }
func (s *Source) SavePlaylist(string, bool) error                  { return music.ErrUnsupported }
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
	_ music.Scrobbler = (*Source)(nil)
	_ music.Prompter  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
)
