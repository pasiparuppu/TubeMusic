// Package deezer implements Deezer as a TubeMusic streaming source using
// Deezer's public catalog REST API, authenticated web gateway, and on-the-fly
// in-memory BF_CBC_STRIPE decryption served over a private loopback HTTP relay.
package deezer

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// WebSignInFunc shows a sign-in page in a window and returns the cookies of
// cookiesOf once every cookie named in until is present.
type WebSignInFunc func(url, cookiesOf string, until []string) (string, error)

// Source is Deezer as a music.Source.
type Source struct {
	c      *client
	dir    string
	signIn WebSignInFunc
	relay  *decryptRelay

	mu       sync.Mutex
	arlInput string // optional ARL entered via Settings
	profile  string // optional Deezer Family profile ID
	user     string
	name     string
	imageURL string
	profiles []familyProfile
	recent   []music.Track

	flows  map[string]music.Station
	radios map[string]*radioState

	liked             map[string]bool
	likedAt           time.Time
	savedAlbums       map[string]bool
	savedAlbumsAt     time.Time
	followedArtists   map[string]bool
	followedArtistsAt time.Time
	savedPlaylists    map[string]bool
	savedPlaylistsAt  time.Time
}

// New creates a Deezer source keeping its credentials and recent history in dir.
func New(dir string, signIn WebSignInFunc) (*Source, error) {
	c := newClient()
	s := &Source{
		c:      c,
		dir:    dir,
		signIn: signIn,
		relay:  newDecryptRelay(c.http),
		flows:  map[string]music.Station{},
		radios: map[string]*radioState{},
	}
	c.onARLChanged = func(newARL string) {
		s.mu.Lock()
		if s.arlInput != "" {
			s.arlInput = newARL
		}
		s.mu.Unlock()
		s.save()
	}
	s.load()
	return s, nil
}

func (s *Source) statePath() string { return filepath.Join(s.dir, "session.json") }

func (s *Source) load() {
	st, ok := loadSaved(s.statePath())
	if !ok {
		return
	}
	s.mu.Lock()
	s.profile = st.Profile
	s.user = st.User
	s.name = st.Name
	s.imageURL = st.ImageURL
	s.profiles = slices.Clone(st.Profiles)
	s.recent = slices.Clone(st.Recent)
	s.mu.Unlock()
	if st.ARL != "" {
		s.c.setCredentials(st.ARL, st.Profile)
	}
}

func (s *Source) save() {
	if s.dir == "" {
		return
	}
	snap := s.c.snapshot()
	s.mu.Lock()
	st := saved{
		ARL:      snap.arl,
		Profile:  s.profile,
		User:     s.user,
		Name:     s.name,
		ImageURL: s.imageURL,
		Profiles: slices.Clone(s.profiles),
		Recent:   slices.Clone(s.recent),
	}
	s.mu.Unlock()
	_ = saveState(s.statePath(), st)
}

func (s *Source) Info() music.Info {
	profileSetting := music.Setting{
		Key:   "profile",
		Label: "Family profile",
		Help:  "Optional. Family profile user ID for Deezer Family accounts.",
	}
	s.mu.Lock()
	profiles := slices.Clone(s.profiles)
	s.mu.Unlock()
	if len(profiles) > 1 {
		profileSetting.Type = "select"
		profileSetting.Help = "Choose which Deezer Family profile to use."
		for _, p := range profiles {
			label := p.Name
			if p.Caption != "" {
				label += " (" + p.Caption + ")"
			}
			profileSetting.Options = append(profileSetting.Options, music.SettingOption{
				Value: p.ID,
				Label: label,
			})
		}
	}

	return music.Info{
		ID:       SourceID,
		Name:     "Deezer",
		Playback: music.PlaybackStream,
		// Download is explicitly false: encrypted Deezer streams are played in
		// memory only and must never be exported or written to disk cache.
		Download: false,
		Settings: []music.Setting{
			{
				Key:   "arl",
				Label: "ARL cookie",
				Type:  "password",
				Help:  "Optional. Paste a Deezer arl token or Cookie header to sign in without the browser window.",
			},
			profileSetting,
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Explore", Page: explorePage, Icon: "star"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
			{Title: "Artists", Page: followedPage, Icon: "artist"},
		},
	}
}

var can = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true, "suggest": true,
	"home": true, "browse": true, "album": true, "artist": true, "playlist": true,
	"playlists": true, "liked": true, "recent": true, "played": true, "isLiked": true, "like": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true, "savePlaylist": true,
	"followArtist": true, "saveAlbum": true, "savedAlbums": true,
	"stations": true, "stationNext": true,
	"lyrics": true, "stream": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string {
	switch key {
	case "arl":
		s.mu.Lock()
		in := s.arlInput
		s.mu.Unlock()
		if in != "" {
			return in
		}
		return s.c.snapshot().arl
	case "profile":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.profile
	}
	return ""
}

func (s *Source) SetSetting(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case "arl":
		if value == "" {
			s.mu.Lock()
			s.arlInput = ""
			s.mu.Unlock()
			return nil
		}
		arl, err := parseARL(value)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.arlInput = arl
		profile := s.profile
		s.mu.Unlock()
		s.c.setCredentials(arl, profile)
		s.forgetCaches()
		s.save()
		return nil

	case "profile":
		s.mu.Lock()
		changed := s.profile != value
		s.profile = value
		s.mu.Unlock()
		if changed && s.c.hasARL() {
			if st := s.c.snapshot(); st.apiToken != "" && st.userID != "" {
				if err := s.c.switchProfile(value); err != nil {
					return err
				}
				s.syncFromSession(s.c.snapshot())
			} else {
				s.c.setCredentials(s.c.snapshot().arl, value)
			}
			s.forgetCaches()
		}
		s.save()
		return nil
	}
	return nil
}

func (s *Source) syncFromSession(st sessionState) {
	s.mu.Lock()
	s.user = st.userID
	s.name = st.userName
	s.imageURL = st.userImage
	if len(st.profiles) > 0 {
		s.profiles = slices.Clone(st.profiles)
	}
	s.mu.Unlock()
}

// SignIn signs in using the configured arl setting (if provided) or the
// browser WebSignIn flow on deezer.com waiting for the arl cookie.
func (s *Source) SignIn() (*music.Account, error) {
	s.mu.Lock()
	rawARL := s.arlInput
	profile := s.profile
	s.mu.Unlock()

	if rawARL == "" {
		if s.signIn == nil {
			return nil, music.ErrUnsupported
		}
		cookies, err := s.signIn(signInURL, siteBase, []string{"arl"})
		if err != nil {
			return nil, err
		}
		rawARL = cookies
	}

	arl, err := parseARL(rawARL)
	if err != nil {
		return nil, music.Fail(music.ErrSignIn, err.Error())
	}

	s.c.setCredentials(arl, profile)
	st, err := s.c.connect()
	if err != nil {
		s.c.clearSession()
		return nil, err
	}
	s.syncFromSession(st)
	s.forgetCaches()
	s.save()
	return &music.Account{
		ID:       st.userID,
		Name:     st.userName,
		ImageURL: st.userImage,
	}, nil
}

// SignOut forgets the stored session and resets account state.
func (s *Source) SignOut() error {
	s.c.clearSession()
	s.mu.Lock()
	s.arlInput = ""
	s.user = ""
	s.name = ""
	s.imageURL = ""
	s.profiles = nil
	clear(s.flows)
	clear(s.radios)
	s.mu.Unlock()
	s.forgetCaches()
	s.save()
	return nil
}

// Account returns the signed-in Deezer account, or nil when signed out.
func (s *Source) Account() (*music.Account, error) {
	if !s.c.hasARL() {
		return nil, nil
	}
	st, err := s.c.ensureSession()
	if err != nil {
		if errors.Is(err, music.ErrSignIn) {
			return nil, nil
		}
		return nil, err
	}
	if st.userID == "" {
		return nil, nil
	}
	s.mu.Lock()
	changed := s.user != st.userID || s.name != st.userName || s.imageURL != st.userImage
	s.mu.Unlock()
	s.syncFromSession(st)
	if changed {
		s.save()
	}
	return &music.Account{
		ID:       st.userID,
		Name:     st.userName,
		ImageURL: st.userImage,
	}, nil
}

// Unsupported capabilities (podcasts, comments, remote playback).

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
	_ music.SongRadio = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
)
