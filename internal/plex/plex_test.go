package plex

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bitchord/internal/music"
)

// fake is plex.tv and a media server in one.
type fake struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	polls  int
	asked  []string // method, path and raw query of what the server was asked
	tokens map[string]string
}

func (f *fake) log(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	if f.tokens == nil {
		f.tokens = map[string]string{}
	}
	f.tokens[r.URL.Path] = r.Header.Get("X-Plex-Token")
}

func (f *fake) saw(prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.asked {
		if strings.HasPrefix(a, prefix) {
			return a
		}
	}
	return ""
}

func track(id, container, codec string, extra string) string {
	return fmt.Sprintf(`{"ratingKey":%q,"type":"track","title":"Song %s","parentRatingKey":"20","parentTitle":"Album","parentThumb":"/library/metadata/20/thumb/1",
		"grandparentRatingKey":"30","grandparentTitle":"Band","duration":180000,"userRating":%s,
		"Media":[{"container":%q,"audioCodec":%q,"bitrate":900,"Part":[{"key":"/library/parts/%s/file.%s","size":1234,
		"Stream":[{"id":6,"streamType":2,"codec":%q,"gain":"-6.5","peak":0.9}%s]}]}]}`,
		id, id, map[bool]string{true: "10", false: "0"}[id == "100"], container, codec, id, container, codec, extra)
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t}
	mux := http.NewServeMux()
	mc := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"MediaContainer":{`+body+`}}`)
	}
	mux.HandleFunc("/api/v2/pins", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Query().Get("strong") != "true" || r.Header.Get("X-Plex-Client-Identifier") == "" || r.Header.Get("X-Plex-Product") != "TubeMusic" {
			http.Error(w, "bad pin request", 400)
			return
		}
		io.WriteString(w, `{"id":42,"code":"abc123"}`)
	})
	mux.HandleFunc("/api/v2/pins/42", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.polls++
		n := f.polls
		f.mu.Unlock()
		if n < 3 {
			io.WriteString(w, `{"id":42,"code":"abc123","authToken":null}`)
			return
		}
		io.WriteString(w, `{"id":42,"code":"abc123","authToken":"tok"}`)
	})
	mux.HandleFunc("/api/v2/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "tok" {
			http.Error(w, "no", 401)
			return
		}
		io.WriteString(w, `{"id":7,"username":"lis","title":"Listener","thumb":"https://plex.tv/users/7/avatar"}`)
	})
	mux.HandleFunc("/api/v2/resources", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `[{"name":"Player","provides":"player"},
			{"name":"Home","provides":"server","clientIdentifier":"m1","accessToken":"srvtok","owned":true,"connections":[
			{"uri":"https://127.0.0.1:1","local":true},
			{"uri":"http://remote.invalid:32400","local":false},
			{"uri":%q,"local":true}]}]`, f.srv.URL)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.log(r)
		if r.Header.Get("X-Plex-Token") != "srvtok" {
			http.Error(w, "no", 401)
			return
		}
		q := r.URL.Query()
		switch p := r.URL.Path; {
		case p == "/identity":
			mc(w, `"machineIdentifier":"m1"`)
		case p == "/library/sections":
			mc(w, `"Directory":[{"key":"2","type":"movie","title":"Films"},{"key":"1","type":"artist","title":"Music"}]`)
		case p == "/library/sections/1/search" && q.Get("type") == "10":
			mc(w, `"Metadata":[`+track("100", "flac", "flac", "")+`]`)
		case p == "/library/sections/1/all" && (q.Get("type") == "8" || q.Get("type") == "9"):
			// A library of 1203, paged as asked.
			start, _ := strconv.Atoi(q.Get("X-Plex-Container-Start"))
			size, _ := strconv.Atoi(q.Get("X-Plex-Container-Size"))
			var rows []string
			for i := start; i < min(start+size, 1203); i++ {
				rows = append(rows, fmt.Sprintf(`{"ratingKey":"%d","type":"artist","title":"A%d"}`, i, i))
			}
			mc(w, fmt.Sprintf(`"totalSize":1203,"Metadata":[%s]`, strings.Join(rows, ",")))
		case p == "/library/sections/1/genre":
			mc(w, `"Directory":[{"key":"77","title":"Rock","fastKey":"/library/sections/1/all?type=9&genre=77"},`+
				`{"key":"/library/sections/1/all?genre=78","title":"Jazz"}]`)
		case p == "/library/sections/1/all":
			mc(w, `"Metadata":[`+track("100", "flac", "flac", "")+`]`)
		case p == "/library/metadata/100":
			mc(w, `"Metadata":[`+track("100", "flac", "flac", `,{"id":7,"streamType":4,"format":"lrc"}`)+`]`)
		case p == "/library/metadata/101":
			mc(w, `"Metadata":[`+track("101", "ogg", "opus", "")+`]`)
		case p == "/library/metadata/100,101":
			mc(w, `"Metadata":[`+track("100", "flac", "flac", "")+`,`+track("101", "ogg", "opus", "")+`]`)
		case p == "/library/streams/7":
			io.WriteString(w, "\xef\xbb\xbf[00:01.00]Hello\n[00:02.00]World\n")
		case p == "/:/rate" || p == "/:/timeline" || p == "/:/scrobble":
			w.WriteHeader(200)
		case p == "/playlists" && r.Method == http.MethodPost:
			mc(w, `"Metadata":[{"ratingKey":"55","type":"playlist","title":"`+q.Get("title")+`","leafCount":1}]`)
		case p == "/playlists/55/items" && r.Method == http.MethodGet:
			mc(w, `"Metadata":[`+
				`{"ratingKey":"100","type":"track","title":"A","playlistItemID":1001},`+
				`{"ratingKey":"101","type":"track","title":"B","playlistItemID":1002},`+
				`{"ratingKey":"102","type":"track","title":"C","playlistItemID":1003}]`)
		case strings.HasPrefix(p, "/playlists/55"):
			w.WriteHeader(200)
		default:
			http.NotFound(w, r)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func newSource(t *testing.T, f *fake) (*Source, *[]string) {
	var opened []string
	s, err := New(t.TempDir(), func(u string) error { opened = append(opened, u); return nil })
	if err != nil {
		t.Fatal(err)
	}
	s.tv, s.auth = f.srv.URL, "https://app.plex.tv/auth"
	s.pollEvery, s.pollFor, s.probeFor = 5*time.Millisecond, 2*time.Second, 2*time.Second
	return s, &opened
}

func signedIn(t *testing.T) (*Source, *fake) {
	f := newFake(t)
	s, _ := newSource(t, f)
	if _, err := s.SignIn(); err != nil {
		t.Fatal(err)
	}
	return s, f
}

func TestSignIn(t *testing.T) {
	f := newFake(t)
	s, opened := newSource(t, f)
	var prompt music.SignInPrompt
	s.OnSignInPrompt(func(p music.SignInPrompt) { prompt = p })
	if acc, err := s.Account(); acc != nil || err != nil {
		t.Fatalf("signed out: %v %v", acc, err)
	}
	acc, err := s.SignIn()
	if err != nil {
		t.Fatal(err)
	}
	if acc.Name != "Listener" || acc.ID != "7" {
		t.Errorf("account %+v", acc)
	}
	if len(*opened) != 1 || !strings.Contains((*opened)[0], "code=abc123") || !strings.Contains((*opened)[0], "clientID="+s.clientID()) ||
		!strings.Contains((*opened)[0], "context%5Bdevice%5D%5Bproduct%5D=TubeMusic") {
		t.Errorf("opened %v", *opened)
	}
	if prompt.QR != (*opened)[0] {
		t.Errorf("prompt %+v", prompt)
	}
	c, err := s.server()
	if err != nil {
		t.Fatal(err)
	}
	// The plain local address answers; the secure one doesn't, and the
	// plain remote one is never tried.
	if c.Base != f.srv.URL || c.Token != "srvtok" || c.Machine != "m1" || c.Section != "1" {
		t.Errorf("conn %+v", c)
	}
	if got := s.Info().Settings; len(got[0].Options) != 2 || got[0].Options[1].Label != "Home" || len(got[2].Options) != 2 || got[2].Options[1].Value != "1" {
		t.Errorf("settings %+v", got)
	}

	// Kept, with the client ID, and private.
	path := filepath.Join(s.dir, "plex.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("mode %v", info.Mode())
	}
	again, err := New(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	again.tv = f.srv.URL
	if again.clientID() != s.clientID() || again.Setting(keyLibrary) != "" {
		t.Error("client ID not kept")
	}
	if acc, err := again.Account(); err != nil || acc == nil {
		t.Errorf("account after restart: %v %v", acc, err)
	}

	// A token plex.tv no longer takes is a sign-in.
	s.mu.Lock()
	s.st.Token = "stale"
	s.mu.Unlock()
	if _, err := s.Account(); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("stale token: %v", err)
	}
	s.SignOut()
	s.dropConn()
	if _, err := s.Search("x", music.SearchTracks, 0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("signed out search: %v", err)
	}
}

func TestSearchAndTracks(t *testing.T) {
	s, f := signedIn(t)
	res, err := s.Search("song", music.SearchTracks, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks) != 1 {
		t.Fatalf("tracks %+v", res)
	}
	tr := res.Tracks[0]
	if tr.ID != "100" || tr.Source != SourceID || tr.Album.ID != "20" || tr.Artists[0].Name != "Band" || tr.Duration != 180000 {
		t.Errorf("track %+v", tr)
	}
	if !strings.Contains(tr.Album.ImageURL, "/photo/:/transcode?width={size}") || !strings.Contains(tr.Album.ImageURL, "X-Plex-Token=srvtok") {
		t.Errorf("image %s", tr.Album.ImageURL)
	}
	if a := f.saw("GET /library/sections/1/search"); !strings.Contains(a, "query=song") || !strings.Contains(a, "X-Plex-Container-Size=50") {
		t.Errorf("asked %s", a)
	}
	if _, err := s.Search("x", music.SearchShows, 0); !errors.Is(err, music.ErrUnsupported) {
		t.Errorf("shows: %v", err)
	}
}

func TestLikes(t *testing.T) {
	s, f := signedIn(t)
	if _, err := s.Liked(0); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("GET /library/sections/1/all"); !strings.Contains(a, "userRating>>=7") || !strings.Contains(a, "type=10") {
		t.Errorf("liked asked %s", a)
	}
	liked, err := s.IsLiked([]string{"100", "101"})
	if err != nil {
		t.Fatal(err)
	}
	if !liked["100"] || liked["101"] {
		t.Errorf("liked %v", liked)
	}
	if err := s.Like("101", true); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("PUT /:/rate"); !strings.Contains(a, "key=101") || !strings.Contains(a, "rating=10") || !strings.Contains(a, "identifier=com.plexapp.plugins.library") {
		t.Errorf("rate %s", a)
	}
}

func TestStream(t *testing.T) {
	s, _ := signedIn(t)
	st, err := s.Stream("100", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if st.Type != "flac" || st.Quality != "lossless" || st.URL != s.st.Conn.Base+"/library/parts/100/file.flac" || st.Headers["X-Plex-Token"] != "srvtok" || st.Gain != -6.5 || st.Peak != 0.9 {
		t.Errorf("direct %+v", st)
	}
	// Opus is beyond the player, and standard quality spares a big file.
	for _, c := range []struct{ id, quality, rate string }{{"101", "high", "320"}, {"100", "standard", "192"}} {
		st, err = s.Stream(c.id, c.quality)
		if err != nil {
			t.Fatal(err)
		}
		if st.Type != "mp3" || !strings.Contains(st.URL, "/music/:/transcode/universal/start.mp3?") || !strings.Contains(st.URL, "musicBitrate="+c.rate) ||
			!strings.Contains(st.URL, "path=%2Flibrary%2Fmetadata%2F"+c.id) {
			t.Errorf("transcode %+v", st)
		}
	}
	if _, err := s.Stream("999", ""); !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("missing: %v", err)
	}
}

func TestPlayable(t *testing.T) {
	for _, c := range []struct{ container, codec, want string }{
		{"mp3", "mp3", "mp3"}, {"flac", "flac", "flac"}, {"ogg", "vorbis", "ogg"}, {"ogg", "opus", ""},
		{"mp4", "alac", "m4a"}, {"m4a", "aac", "m4a"}, {"mp4", "eac3", ""}, {"aac", "aac", "aac"},
		{"wav", "pcm", "wav"}, {"asf", "wmav2", ""},
	} {
		if got := playable(c.container, c.codec); got != c.want {
			t.Errorf("%s/%s: %q", c.container, c.codec, got)
		}
	}
}

func TestLyrics(t *testing.T) {
	s, _ := signedIn(t)
	l, err := s.Lyrics("100")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(l.LRC, "[00:01.00]Hello") {
		t.Errorf("lyrics %q", l.LRC)
	}
	l, err = s.Lyrics("101")
	if err != nil || l.LRC != "" {
		t.Errorf("none: %+v %v", l, err)
	}
}

func TestPlaylistEdits(t *testing.T) {
	s, f := signedIn(t)
	p, err := s.CreatePlaylist("Mix")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "55" || p.Name != "Mix" || !p.Mine {
		t.Errorf("created %+v", p)
	}
	if a := f.saw("POST /playlists"); !strings.Contains(a, "uri=server%3A%2F%2Fm1%2Fcom.plexapp.plugins.library%2Flibrary%2Fmetadata%2F100") {
		t.Errorf("create %s", a)
	}
	if f.saw("DELETE /playlists/55/items?") == "" {
		t.Error("the seed wasn't taken out")
	}
	if err := s.AddToPlaylist("55", []string{"100", "101"}); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("PUT /playlists/55/items?"); !strings.Contains(a, "metadata%2F100%2C101") {
		t.Errorf("add %s", a)
	}
	if err := s.RemoveFromPlaylist("55", []string{"101"}); err != nil {
		t.Fatal(err)
	}
	if f.saw("DELETE /playlists/55/items/1002") == "" {
		t.Error("not removed")
	}
	// C to the front, then A to the end.
	if err := s.MovePlaylistTrack("55", 2, 0); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("PUT /playlists/55/items/1003/move"); a == "" || strings.Contains(a, "after") {
		t.Errorf("move first %q", a)
	}
	if err := s.MovePlaylistTrack("55", 0, 2); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("PUT /playlists/55/items/1001/move"); !strings.Contains(a, "after=1003") {
		t.Errorf("move last %q", a)
	}
	if err := s.RenamePlaylist("55", "New"); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("PUT /playlists/55?"); !strings.Contains(a, "title=New") {
		t.Errorf("rename %q", a)
	}
}

func TestStations(t *testing.T) {
	s, _ := signedIn(t)
	st, ok := s.SongStation(music.Track{ID: "100", Name: "Song", Artists: []music.Artist{{ID: "30", Name: "Band"}}})
	if !ok || st.ID != "track:100:30" {
		t.Fatalf("station %+v", st)
	}
	// No sonic match on this server: the artist's radio.
	got, err := s.StationNext(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "100" {
		t.Errorf("next %+v", got)
	}
	if _, err := s.StationNext("bogus"); !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("bogus: %v", err)
	}
}

func TestManualAddress(t *testing.T) {
	f := newFake(t)
	s, _ := newSource(t, f)
	if err := s.SetSetting(keyServerURL, f.srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	// Without a token the server turns the fake away: a sign-in.
	if _, err := s.Search("x", music.SearchTracks, 0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("no token: %v", err)
	}
	s.mu.Lock()
	s.st.Token = "srvtok"
	s.mu.Unlock()
	res, err := s.Search("x", music.SearchTracks, 0)
	if err != nil || len(res.Tracks) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if s.st.Conn.Found || s.st.Conn.Base != f.srv.URL {
		t.Errorf("conn %+v", s.st.Conn)
	}
}

func TestWholeListings(t *testing.T) {
	s, f := signedIn(t)
	b, err := s.Browse("artists")
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Sections[0].Artists; len(got) != 1203 || got[1202].ID != "1202" {
		t.Fatalf("artists: %d", len(got))
	}
	f.mu.Lock()
	pages := 0
	for _, a := range f.asked {
		if strings.HasPrefix(a, "GET /library/sections/1/all?") && strings.Contains(a, "type=8") {
			pages++
		}
	}
	f.mu.Unlock()
	if pages != 3 {
		t.Errorf("asked %d pages", pages)
	}

	g, err := s.Browse("genres")
	if err != nil {
		t.Fatal(err)
	}
	links := g.Sections[0].Links
	if len(links) != 2 || links[0].Page != "genre:77:Rock" || links[1].Page != "genre:78:Jazz" {
		t.Fatalf("genres %+v", links)
	}
	rock, err := s.Browse(links[0].Page)
	if err != nil || rock.Title != "Rock" || len(rock.Sections[0].Albums) != 1203 {
		t.Fatalf("rock %v %v", rock, err)
	}
	if a := f.saw("GET /library/sections/1/all?X-Plex-Container-Size=500&X-Plex-Container-Start=0&genre=77"); a == "" {
		t.Error("genre not asked by its key")
	}
	if _, err := s.Browse("likedArtists"); err != nil {
		t.Fatal(err)
	}
	if a := f.saw("GET /library/sections/1/all?userRating>>=7"); !strings.Contains(a, "type=8") {
		t.Errorf("liked artists %q", a)
	}
}

func TestTrackArtist(t *testing.T) {
	c := &conn{Base: "http://s"}
	tr := c.track(item{RatingKey: "1", Title: "T", GrandparentRatingKey: "30", GrandparentTitle: "Various Artists", OriginalTitle: "Singer feat. Other"})
	if len(tr.Artists) != 1 || tr.Artists[0].ID != "" || tr.Artists[0].Name != "Singer feat. Other" {
		t.Errorf("credited apart %+v", tr.Artists)
	}
	if tr.Album.Artists[0].ID != "30" {
		t.Errorf("album artist %+v", tr.Album.Artists)
	}
	tr = c.track(item{RatingKey: "1", GrandparentRatingKey: "30", GrandparentTitle: "Band", OriginalTitle: "Band"})
	if tr.Artists[0].ID != "30" || tr.Artists[0].Name != "Band" {
		t.Errorf("same artist %+v", tr.Artists)
	}
}

func TestRank(t *testing.T) {
	order := []connection{
		{URI: "https://a", Local: true},
		{URI: "https://b", Local: true, IPv6: true},
		{URI: "http://c", Local: true},
		{URI: "https://d"},
		{URI: "https://e", IPv6: true},
		{URI: "https://f", Relay: true},
	}
	last := -1
	for _, c := range order {
		r, ok := rank(c)
		if !ok || r <= last {
			t.Errorf("%s ranks %d after %d", c.URI, r, last)
		}
		last = r
	}
	for _, c := range []connection{{URI: "http://remote"}, {URI: "http://relay", Local: true, Relay: true}} {
		if _, ok := rank(c); ok {
			t.Errorf("%s would carry the token in the clear", c.URI)
		}
	}
}

func TestLoudness(t *testing.T) {
	n := func(v float64) *num { x := num(v); return &x }
	for _, c := range []struct {
		st         stream
		gain, peak float64
	}{
		{stream{Gain: n(-6), Peak: n(0.9), AlbumGain: n(-4), Loudness: n(-8)}, -6, 0.9},
		{stream{AlbumGain: n(-4), AlbumPeak: n(0.8), Loudness: n(-8)}, -4, 0.8},
		{stream{Loudness: n(-8), Peak: n(0.7)}, -10, 0.7},
		{stream{}, 0, 0},
	} {
		if g, p := loudness(c.st); g != c.gain || p != c.peak {
			t.Errorf("%+v: %v %v", c.st, g, p)
		}
	}
	var st stream
	if err := json.Unmarshal([]byte(`{"streamType":2,"loudness":"-9.5","albumPeak":"0.5"}`), &st); err != nil {
		t.Fatal(err)
	}
	if g, _ := loudness(st); g != -8.5 {
		t.Errorf("read from JSON: %v", g)
	}
}

func TestPlayedAndScrobble(t *testing.T) {
	s, f := signedIn(t)
	wait := func(prefix string) string {
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if a := f.saw(prefix); a != "" {
				return a
			}
		}
		return ""
	}
	tr := music.Track{ID: "100", Duration: 180000}
	// A track starting shows as playing, and isn't counted yet.
	s.Played(tr)
	a := wait("GET /:/timeline")
	for _, want := range []string{"ratingKey=100", "key=%2Flibrary%2Fmetadata%2F100", "state=playing", "time=0", "duration=180000", "identifier=com.plexapp.plugins.library"} {
		if !strings.Contains(a, want) {
			t.Errorf("timeline %q lacks %s", a, want)
		}
	}
	if f.saw("GET /:/scrobble") != "" {
		t.Error("a start counted as a play")
	}
	// Heard enough, it counts.
	s.Scrobble(tr)
	if a := wait("GET /:/scrobble"); !strings.Contains(a, "key=100") || !strings.Contains(a, "identifier=com.plexapp.plugins.library") {
		t.Errorf("scrobble %q", a)
	}
}
