package subsonic

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

const (
	apiVersion = "1.16.1"
	clientName = "TubeMusic"
)

// auth is how calls prove who they're from: a token of the password, or,
// for a server that takes no tokens, the password itself.
type auth struct {
	Username string `json:"username,omitempty"`
	Salt     string `json:"salt,omitempty"`
	Token    string `json:"token,omitempty"`
	Password string `json:"password,omitempty"` // only for a server that takes no tokens
}

func (a auth) ok() bool { return a.Username != "" && (a.Token != "" || a.Password != "") }

// tokenAuth signs the password with a fresh salt.
func tokenAuth(username, password string) auth {
	b := make([]byte, 8)
	rand.Read(b)
	salt := hex.EncodeToString(b)
	sum := md5.Sum([]byte(password + salt))
	return auth{Username: username, Salt: salt, Token: hex.EncodeToString(sum[:])}
}

func (a auth) values() url.Values {
	v := url.Values{"u": {a.Username}, "v": {apiVersion}, "c": {clientName}}
	if a.Token != "" {
		v.Set("t", a.Token)
		v.Set("s", a.Salt)
	} else {
		v.Set("p", "enc:"+hex.EncodeToString([]byte(a.Password)))
	}
	return v
}

// serverError is an error the server answered.
type serverError struct {
	Code    int
	Message string
}

func (e *serverError) Error() string {
	if e.Message == "" {
		return "the server answered error " + strconv.Itoa(e.Code)
	}
	return e.Message
}

// Error codes of the API.
const (
	codeWrongCredentials = 40
	codeNoTokens         = 41
	codeAuthUnsupported  = 42 // OpenSubsonic's: the way of signing in isn't taken
	codeNotFound         = 70
)

// refusesTokens says err is the server not taking token auth.
func refusesTokens(err error) bool {
	var se *serverError
	return errors.As(err, &se) && (se.Code == codeNoTokens || se.Code == codeAuthUnsupported)
}

// normalizeServer makes what the listener typed a base URL: http:// unless
// they said otherwise, without a trailing slash or /rest.
func normalizeServer(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	s = strings.TrimRight(s, "/")
	s = strings.TrimSuffix(s, "/rest")
	return s
}

// endpoint is the URL of a call, with its arguments and auth.
func endpoint(server string, a auth, method string, args url.Values) string {
	q := a.values()
	for k, vs := range args {
		q[k] = vs
	}
	return server + "/rest/" + method + "?" + q.Encode()
}

// get makes a call and reads its answer.
func get(hc *http.Client, server string, a auth, method string, args url.Values) (*response, error) {
	return request(hc, server, a, method, args, false)
}

// request makes a call, its arguments in the URL or, posted, as a form, for
// servers with the formPost extension: a long list of songs can outgrow what
// a server or a proxy takes in a URL.
func request(hc *http.Client, server string, a auth, method string, args url.Values, post bool) (*response, error) {
	if args == nil {
		args = url.Values{}
	}
	args.Set("f", "json")
	var resp *http.Response
	var err error
	if post {
		form := a.values()
		for k, vs := range args {
			form[k] = vs
		}
		resp, err = hc.PostForm(server+"/rest/"+method, form)
	} else {
		resp, err = hc.Get(endpoint(server, a, method, args))
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, music.Fail(music.ErrSignIn, "Wrong username or password")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	var env envelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&env); err != nil {
		return nil, errors.New("the server didn't answer as a Subsonic server")
	}
	r := &env.Response
	if r.Status == "" {
		return nil, errors.New("the server didn't answer as a Subsonic server")
	}
	if r.Status != "ok" {
		e := apiError{}
		if r.Error != nil {
			e = *r.Error
		}
		switch e.Code {
		case codeWrongCredentials:
			return nil, music.Fail(music.ErrSignIn, "Wrong username or password")
		case codeNotFound:
			return nil, music.ErrUnavailable
		}
		return nil, &serverError{e.Code, e.Message}
	}
	return r, nil
}

// Conversions to the app's music.

// cover is the URL of a cover art, which carries the auth, as the app fetches
// pictures by URL alone. Without a cover art ID, servers mostly take the ID
// of what it's of, the fallback.
func (s *Source) cover(art, fallback id) string {
	if art == "" {
		art = fallback
	}
	if art == "" {
		return ""
	}
	server, a := s.creds()
	if server == "" {
		return ""
	}
	return endpoint(server, a, "getCoverArt", url.Values{"id": {string(art)}, "size": {"600"}})
}

func (s *Source) track(x song) music.Track {
	t := music.Track{
		ID:       string(x.ID),
		Source:   SourceID,
		Name:     x.Title,
		Artists:  artistsOf(x.Artists, x.Artist, x.ArtistID),
		Album:    music.Album{ID: string(x.AlbumID), Name: x.Album, ImageURL: s.cover(x.CoverArt, x.ID)},
		Duration: int64(x.Duration * 1000),
		Explicit: x.ExplicitStatus == "explicit",
	}
	if x.Year > 0 {
		t.Album.Released = strconv.Itoa(x.Year)
	}
	return t
}

func (s *Source) tracks(xs []song) []music.Track {
	out := make([]music.Track, 0, len(xs))
	for _, x := range xs {
		out = append(out, s.track(x))
	}
	s.remember(xs)
	return out
}

func (s *Source) album(x album) music.Album {
	al := music.Album{
		ID:       string(x.ID),
		Name:     x.Name,
		ImageURL: s.cover(x.CoverArt, x.ID),
		Artists:  artistsOf(x.Artists, x.Artist, x.ArtistID),
		Released: x.ReleaseDate.String(),
		Saved:    x.Starred != "",
	}
	if al.Name == "" {
		al.Name = x.Title
	}
	if al.Released == "" && x.Year > 0 {
		al.Released = strconv.Itoa(x.Year)
	}
	return al
}

func (s *Source) albums(xs []album) []music.Album {
	out := make([]music.Album, 0, len(xs))
	for _, x := range xs {
		out = append(out, s.album(x))
	}
	return out
}

func (s *Source) artist(x artist) music.Artist {
	ar := music.Artist{ID: string(x.ID), Name: x.Name, ImageURL: x.ArtistImageURL, Following: x.Starred != ""}
	if ar.ImageURL == "" {
		ar.ImageURL = s.cover(x.CoverArt, x.ID)
	}
	return ar
}

func (s *Source) artists(xs []artist) []music.Artist {
	out := make([]music.Artist, 0, len(xs))
	for _, x := range xs {
		out = append(out, s.artist(x))
	}
	return out
}

func (s *Source) playlist(x playlist, owner string) music.Playlist {
	p := music.Playlist{
		ID:          string(x.ID),
		Name:        x.Name,
		ImageURL:    s.cover(x.CoverArt, ""),
		Description: x.Comment,
		Owner:       x.Owner,
		TrackCount:  x.SongCount,
		Mine:        x.Owner == "" || strings.EqualFold(x.Owner, owner),
	}
	// A smart playlist is the server's to fill: the listener can't edit it.
	if x.Readonly {
		p.Mine, p.Fixed = false, p.Mine
	}
	p.Saved = !p.Mine && !p.Fixed
	return p
}

// artistsOf is OpenSubsonic's list of artists, or the one the older field
// names.
func artistsOf(list []idName, name string, artistID id) []music.Artist {
	var out []music.Artist
	for _, a := range list {
		out = append(out, music.Artist{ID: string(a.ID), Name: a.Name})
	}
	if len(out) == 0 && name != "" {
		out = append(out, music.Artist{ID: string(artistID), Name: name})
	}
	return out
}
