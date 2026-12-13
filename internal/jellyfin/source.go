// Package jellyfin is a Jellyfin server as a source of the app: the
// listener's own music, from their own server, signed in with their username
// and password, of which only the token the server answers is kept.
package jellyfin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// SourceID is the ID of the source, which its tracks carry.
const SourceID = "jellyfin"

// client and version are what the server's dashboard lists the session as.
const (
	client  = "TubeMusic"
	version = "1.0"
)

// Setting keys.
const (
	keyServer   = "server"
	keyUsername = "username"
	keyPassword = "password"
)

// Source is a Jellyfin server.
type Source struct {
	dir  string
	http *http.Client

	openURL func(string) error

	mu sync.Mutex
	st state
	// prompt shows the Quick Connect code while the listener approves it.
	prompt func(music.SignInPrompt)
	// radios are the instant mixes playing, by station.
	radios map[string]*radio
}

// state is what the source keeps between runs, in jellyfin.json. The
// password stays only until a sign-in takes it; the token is kept instead.
type state struct {
	Server   string `json:"server,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	Token    string `json:"token,omitempty"`
	UserID   string `json:"userId,omitempty"`
	UserName string `json:"userName,omitempty"`
}

// New returns the source, keeping its settings and session in dir. openURL
// opens the server's Quick Connect page, for a sign-in without a password.
func New(dir string, openURL func(string) error) (*Source, error) {
	s := &Source{dir: dir, http: &http.Client{Timeout: 30 * time.Second}, openURL: openURL, radios: map[string]*radio{}}
	if data, err := os.ReadFile(s.statePath()); err == nil {
		json.Unmarshal(data, &s.st)
	}
	if s.st.DeviceID == "" {
		b := make([]byte, 16)
		rand.Read(b)
		s.st.DeviceID = hex.EncodeToString(b)
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Source) statePath() string { return filepath.Join(s.dir, "jellyfin.json") }

// save writes the state, readable by the listener alone.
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

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "Jellyfin",
		Playback: music.PlaybackStream,
		// The listener's own server, of their own files.
		Download: true,
		Settings: []music.Setting{
			{Key: keyServer, Label: "Server address", Help: "Such as http://192.168.1.10:8096"},
			{Key: keyUsername, Label: "Username"},
			{Key: keyPassword, Label: "Password", Type: "password"},
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Albums", Page: pageAlbums, Icon: "album"},
			{Title: "Artists", Page: pageArtists, Icon: "artist"},
			{Title: "Songs", Page: pageSongs, Icon: "note"},
			{Title: "Genres", Page: pageGenres, Icon: "star"},
			{Title: "Favorite Artists", Page: pageFavoriteArtists, Icon: "heart"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
			{Builtin: "stations"},
		},
	}
}

var can = map[string]bool{
	"setSetting": true, "signIn": true, "signOut": true, "account": true,
	"search": true, "home": true, "browse": true,
	"album": true, "artist": true, "playlist": true, "playlists": true,
	"liked": true, "recent": true, "played": true, "isLiked": true, "like": true,
	"saveAlbum": true, "savedAlbums": true, "followArtist": true,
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
	case keyUsername:
		return s.st.Username
	case keyPassword:
		return s.st.Password
	}
	return ""
}

// SetSetting keeps a setting. Another server or user lets the session go,
// as its token is of the old one.
func (s *Source) SetSetting(key, value string) error {
	value = strings.TrimSpace(value)
	s.mu.Lock()
	switch key {
	case keyServer:
		if normalize(value) != normalize(s.st.Server) {
			s.st.Token, s.st.UserID, s.st.UserName = "", "", ""
		}
		s.st.Server = value
	case keyUsername:
		if !strings.EqualFold(value, s.st.Username) {
			s.st.Token, s.st.UserID, s.st.UserName = "", "", ""
		}
		s.st.Username = value
	case keyPassword:
		s.st.Password = value
	default:
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.save()
}

// normalize is the server's address with a scheme and no trailing slash; a
// bare host is taken to be plain http, as a server at home usually is.
func normalize(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	return raw
}

// Accounts

// OnSignInPrompt says what to do with the Quick Connect code the listener
// approves.
func (s *Source) OnSignInPrompt(show func(music.SignInPrompt)) {
	s.mu.Lock()
	s.prompt = show
	s.mu.Unlock()
}

// SignIn signs in with the username and password, or by Quick Connect when
// both are left empty: the listener approves a code from a Jellyfin app
// they're signed in to.
func (s *Source) SignIn() (*music.Account, error) {
	s.mu.Lock()
	server, username, password, deviceID := normalize(s.st.Server), s.st.Username, s.st.Password, s.st.DeviceID
	s.mu.Unlock()
	if server == "" {
		return nil, needSetup(server, username)
	}
	if _, err := url.Parse(server); err != nil {
		return nil, music.Fail(music.ErrSetup, "The server address isn't valid")
	}
	c := &conn{src: s, server: server, deviceID: deviceID}
	var ans authAnswer
	var err error
	if username == "" && password == "" {
		ans, err = s.quickConnect(c)
	} else if err = needSetup(server, username); err == nil {
		err = c.do("POST", "/Users/AuthenticateByName", nil, map[string]string{"Username": username, "Pw": password}, &ans)
		if errors.Is(err, music.ErrSignIn) || errors.Is(err, statusError(http.StatusForbidden)) {
			err = music.Fail(music.ErrSignIn, "The server didn't take the username and password")
		}
	}
	if err != nil {
		return nil, err
	}
	if ans.AccessToken == "" || ans.User.ID == "" {
		return nil, errors.New("the server answered the sign-in without a session")
	}
	s.mu.Lock()
	s.st.Token, s.st.UserID, s.st.UserName = ans.AccessToken, ans.User.ID, ans.User.Name
	if s.st.UserName == "" {
		s.st.UserName = username
	}
	// The token does from here on what the password did.
	s.st.Password = ""
	s.mu.Unlock()
	if err := s.save(); err != nil {
		return nil, err
	}
	return s.Account()
}

// authAnswer is the server's answer to a sign-in.
type authAnswer struct {
	AccessToken string
	User        struct{ ID, Name string }
}

// How often Quick Connect asks whether the code was approved, and for how
// long.
var (
	quickPoll     = 3 * time.Second
	quickPatience = 5 * time.Minute
)

// quickConnect signs in by a code the listener approves in a Jellyfin app
// they're signed in to, at the server's Quick Connect page, which it opens.
func (s *Source) quickConnect(c *conn) (authAnswer, error) {
	var ans authAnswer
	var enabled bool
	if err := c.do("GET", "/QuickConnect/Enabled", nil, nil, &enabled); err != nil || !enabled {
		return ans, music.Fail(music.ErrSetup, "Fill in your username and password: Quick Connect is off on this server")
	}
	var started struct{ Secret, Code string }
	err := c.do("POST", "/QuickConnect/Initiate", nil, nil, &started)
	if errors.Is(err, errNotFound) || errors.Is(err, statusError(http.StatusMethodNotAllowed)) {
		// Servers before 10.9 start it with a GET.
		err = c.do("GET", "/QuickConnect/Initiate", nil, nil, &started)
	}
	if err != nil {
		return ans, err
	}
	if started.Secret == "" || started.Code == "" {
		return ans, errors.New("the server gave no Quick Connect code")
	}
	s.mu.Lock()
	show := s.prompt
	s.mu.Unlock()
	if show != nil {
		show(music.SignInPrompt{Text: "Enter the code " + started.Code + " under Quick Connect in a Jellyfin app you're signed in to."})
	}
	if s.openURL != nil {
		s.openURL(c.server + "/web/#/quickconnect")
	}
	for deadline := time.Now().Add(quickPatience); ; {
		if time.Now().After(deadline) {
			return ans, music.Fail(music.ErrSignIn, "The Quick Connect code wasn't approved in time")
		}
		time.Sleep(quickPoll)
		var state struct{ Authenticated bool }
		if err := c.do("GET", "/QuickConnect/Connect", url.Values{"secret": {started.Secret}}, nil, &state); err != nil {
			return ans, err
		}
		if state.Authenticated {
			break
		}
	}
	err = c.do("POST", "/Users/AuthenticateWithQuickConnect", nil, map[string]string{"Secret": started.Secret}, &ans)
	return ans, err
}

// needSetup says which setting is missing for a sign-in.
func needSetup(server, username string) error {
	if server == "" {
		return music.Fail(music.ErrSetup, "Fill in the address of your Jellyfin server")
	}
	if username == "" {
		return music.Fail(music.ErrSetup, "Fill in your Jellyfin username")
	}
	return nil
}

// SignOut forgets the session, ending it on the server as far as it can be
// reached.
func (s *Source) SignOut() error {
	s.mu.Lock()
	c := &conn{src: s, server: normalize(s.st.Server), deviceID: s.st.DeviceID, token: s.st.Token, userID: s.st.UserID}
	s.st.Token, s.st.UserID, s.st.UserName, s.st.Password = "", "", "", ""
	s.mu.Unlock()
	if c.token != "" && c.server != "" {
		c.do("POST", "/Sessions/Logout", nil, nil, nil)
	}
	return s.save()
}

func (s *Source) Account() (*music.Account, error) {
	s.mu.Lock()
	signedIn := s.st.Token != ""
	s.mu.Unlock()
	if !signedIn {
		return nil, nil
	}
	c, err := s.conn()
	if err != nil {
		return nil, nil
	}
	var u struct {
		ID, Name        string
		PrimaryImageTag string
	}
	err = c.doAny("GET", []string{"/Users/Me", "/Users/" + url.PathEscape(c.userID)}, nil, nil, &u)
	if errors.Is(err, music.ErrSignIn) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	acc := &music.Account{ID: u.ID, Name: u.Name}
	if acc.ID == "" {
		acc.ID, acc.Name = c.userID, c.userName
	}
	if u.PrimaryImageTag != "" {
		acc.ImageURL = c.server + "/Users/" + url.PathEscape(acc.ID) + "/Images/Primary?maxWidth={size}&tag=" + url.QueryEscape(u.PrimaryImageTag)
	}
	return acc, nil
}

// conn is the session to make requests with, signing in first if the
// password is there for it.
func (s *Source) conn() (*conn, error) {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	server := normalize(st.Server)
	if st.Token == "" {
		if server == "" {
			return nil, needSetup(server, st.Username)
		}
		// Without a password, the listener signs in themselves, by
		// password or by Quick Connect.
		if st.Password == "" {
			return nil, music.ErrSignIn
		}
		if err := needSetup(server, st.Username); err != nil {
			return nil, err
		}
		if _, err := s.SignIn(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		st = s.st
		s.mu.Unlock()
	}
	return &conn{src: s, server: server, deviceID: st.DeviceID, token: st.Token, userID: st.UserID, userName: st.UserName}, nil
}

// expire forgets a token the server no longer takes.
func (s *Source) expire(token string) {
	s.mu.Lock()
	gone := token != "" && s.st.Token == token
	if gone {
		s.st.Token = ""
	}
	s.mu.Unlock()
	if gone {
		s.save()
	}
}

var (
	_ music.Source    = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
	_ music.Prompter  = (*Source)(nil)
	_ music.Scrobbler = (*Source)(nil)
)
