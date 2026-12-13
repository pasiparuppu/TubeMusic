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

	mu sync.Mutex
	st state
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
// isn't used yet: signing in takes a password.
func New(dir string, openURL func(string) error) (*Source, error) {
	s := &Source{dir: dir, http: &http.Client{Timeout: 30 * time.Second}, radios: map[string]*radio{}}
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

func (s *Source) SignIn() (*music.Account, error) {
	s.mu.Lock()
	server, username, password, deviceID := normalize(s.st.Server), s.st.Username, s.st.Password, s.st.DeviceID
	s.mu.Unlock()
	if err := needSetup(server, username); err != nil {
		return nil, err
	}
	if _, err := url.Parse(server); err != nil {
		return nil, music.Fail(music.ErrSetup, "The server address isn't valid")
	}
	c := &conn{src: s, server: server, deviceID: deviceID}
	var ans struct {
		AccessToken string
		User        struct{ ID, Name string } `json:"User"`
	}
	err := c.do("POST", "/Users/AuthenticateByName", nil, map[string]string{"Username": username, "Pw": password}, &ans)
	if errors.Is(err, music.ErrSignIn) {
		return nil, music.Fail(music.ErrSignIn, "The server didn't take the username and password")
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

func (s *Source) SignOut() error {
	c, err := s.conn()
	if err == nil {
		// Ends the session on the server too, as far as it can be reached.
		c.do("POST", "/Sessions/Logout", nil, nil, nil)
	}
	s.mu.Lock()
	s.st.Token, s.st.UserID, s.st.UserName, s.st.Password = "", "", "", ""
	s.mu.Unlock()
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
		if err := needSetup(server, st.Username); err != nil {
			return nil, err
		}
		if st.Password == "" {
			return nil, music.ErrSignIn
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
)
