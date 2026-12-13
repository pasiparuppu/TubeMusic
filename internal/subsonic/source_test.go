package subsonic

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"bitchord/internal/music"
)

const password = "sesame"

// fakeServer is a Subsonic server of one user, ada, answering each call with
// what answers holds for it, and keeping the calls it was made.
type fakeServer struct {
	*httptest.Server
	noTokens bool
	answers  map[string]any

	mu    sync.Mutex
	calls []url.Values // with "method" set
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{answers: map[string]any{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	q := r.Form
	method := strings.TrimPrefix(r.URL.Path, "/rest/")
	q.Set("method", method)
	q.Set("http", r.Method)
	f.mu.Lock()
	f.calls = append(f.calls, q)
	f.mu.Unlock()
	body := map[string]any{"status": "ok", "version": "1.16.1", "openSubsonic": true}
	fail := func(code int) {
		body = map[string]any{"status": "failed", "error": map[string]any{"code": code, "message": "no"}}
	}
	switch {
	case q.Get("u") != "ada":
		fail(40)
	case q.Get("t") != "":
		sum := md5.Sum([]byte(password + q.Get("s")))
		if f.noTokens {
			fail(41)
		} else if q.Get("t") != hex.EncodeToString(sum[:]) {
			fail(40)
		}
	case q.Get("p") != "enc:"+hex.EncodeToString([]byte(password)):
		fail(40)
	}
	if body["status"] == "ok" {
		m, _ := f.answers[method].(map[string]any)
		if fn, ok := f.answers[method].(func(url.Values) map[string]any); ok {
			m = fn(q)
		}
		for k, v := range m {
			body[k] = v
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"subsonic-response": body})
}

// last is the last call of the method.
func (f *fakeServer) last(t *testing.T, method string) url.Values {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].Get("method") == method {
			return f.calls[i]
		}
	}
	t.Fatalf("no %s call", method)
	return nil
}

func (f *fakeServer) answer(method string, v any) { f.answers[method] = v }

func signInAnswers(f *fakeServer) {
	f.answer("ping", map[string]any{})
	f.answer("getUser", map[string]any{"user": map[string]any{"username": "ada"}})
	if f.answers["getOpenSubsonicExtensions"] == nil {
		f.answer("getOpenSubsonicExtensions", map[string]any{"openSubsonicExtensions": []any{
			map[string]any{"name": "songLyrics", "versions": []int{1}},
		}})
	}
}

// signedIn is a source of f, signed in as ada.
func signedIn(t *testing.T, f *fakeServer) *Source {
	t.Helper()
	signInAnswers(f)
	s, _ := New(t.TempDir(), nil)
	s.SetSetting("server", f.URL)
	s.SetSetting("username", "ada")
	s.SetSetting("password", password)
	if _, err := s.SignIn(); err != nil {
		t.Fatal(err)
	}
	return s
}

// Signing in keeps a token of the password, not the password, and finds the
// server's extensions.
func TestSignInKeepsToken(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	if s.Setting("password") != "" {
		t.Error("the password is still kept")
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "subsonic.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), password) {
		t.Error("the password was saved")
	}
	if !strings.Contains(string(data), `"token"`) {
		t.Errorf("no token saved: %s", data)
	}
	if !s.has("songLyrics") {
		t.Error("songLyrics not found")
	}
	if c := f.last(t, "ping"); c.Get("c") != clientName || c.Get("v") != apiVersion || c.Get("f") != "json" {
		t.Errorf("ping %v", c)
	}
	acc, _ := s.Account()
	if acc == nil || acc.Name != "ada" {
		t.Errorf("account %+v", acc)
	}
	// A new run signs in from what was saved.
	again, _ := New(s.dir, nil)
	if acc, _ := again.Account(); acc == nil {
		t.Error("not signed in after loading")
	}
}

func TestSignInFallsBackToPassword(t *testing.T) {
	f := newFake(t)
	f.noTokens = true
	s := signedIn(t, f)
	if c := f.last(t, "getUser"); c.Get("p") == "" || c.Get("t") != "" {
		t.Errorf("getUser %v", c)
	}
	if _, a := s.creds(); a.Password != password {
		t.Error("the password isn't kept for a server without tokens")
	}
}

func TestSignInWrongPassword(t *testing.T) {
	f := newFake(t)
	signInAnswers(f)
	s, _ := New(t.TempDir(), nil)
	s.SetSetting("server", f.URL)
	s.SetSetting("username", "ada")
	s.SetSetting("password", "wrong")
	_, err := s.SignIn()
	if !errors.Is(err, music.ErrSignIn) || music.Reason(err) == "" {
		t.Fatalf("err %v", err)
	}
	if acc, _ := s.Account(); acc != nil {
		t.Error("signed in")
	}
}

func TestMissingSettings(t *testing.T) {
	s, _ := New(t.TempDir(), nil)
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSetup) {
		t.Errorf("sign in: %v", err)
	}
	if _, err := s.Playlists(); !errors.Is(err, music.ErrSetup) {
		t.Errorf("playlists: %v", err)
	}
}

var flacSong = map[string]any{
	"id": "s1", "title": "Song", "album": "Record", "albumId": "al1", "artist": "Band", "artistId": "ar1",
	"duration": 200, "coverArt": "al1", "suffix": "flac", "bitRate": 900, "size": 22000000, "starred": "2024-01-01T00:00:00Z",
	"replayGain": map[string]any{"trackGain": -6.5, "trackPeak": 0.9},
}

func TestSearchTracks(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("search3", map[string]any{"searchResult3": map[string]any{"song": []any{flacSong}}})
	res, err := s.Search("song", music.SearchTracks, 30)
	if err != nil {
		t.Fatal(err)
	}
	c := f.last(t, "search3")
	if c.Get("songOffset") != "30" || c.Get("albumCount") != "0" {
		t.Errorf("search3 %v", c)
	}
	if len(res.Tracks) != 1 {
		t.Fatalf("tracks %+v", res.Tracks)
	}
	tr := res.Tracks[0]
	if tr.Source != SourceID || tr.Duration != 200000 || tr.ArtistNames() != "Band" || tr.Album.ID != "al1" {
		t.Errorf("track %+v", tr)
	}
	u, _ := url.Parse(tr.Album.ImageURL)
	if u.Path != "/rest/getCoverArt" || u.Query().Get("id") != "al1" || u.Query().Get("t") == "" {
		t.Errorf("cover %s", tr.Album.ImageURL)
	}
}

func TestStream(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	s.remember([]song{{ID: "s1", Suffix: "flac", BitRate: 900, Size: 22000000, ReplayGain: &replayGain{TrackGain: -6.5, TrackPeak: 0.9}}})
	st, err := s.Stream("s1", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(st.URL)
	if st.Type != "flac" || st.Quality != "lossless" || u.Query().Get("format") != "raw" || st.Gain != -6.5 || st.Size != 22000000 {
		t.Errorf("lossless %+v", st)
	}
	st, _ = s.Stream("s1", "high")
	u, _ = url.Parse(st.URL)
	if st.Type != "mp3" || u.Query().Get("format") != "mp3" || u.Query().Get("maxBitRate") != "320" || u.Query().Get("id") != "s1" {
		t.Errorf("high %+v", st)
	}
}

func TestPlanStream(t *testing.T) {
	for _, c := range []struct {
		suffix  string
		bitRate int
		quality string
		format  string
		typ     string
	}{
		{"mp3", 320, "high", "raw", "mp3"},
		{"mp3", 320, "standard", "mp3", "mp3"},
		{"mp3", 128, "standard", "raw", "mp3"},
		{"opus", 128, "lossless", "mp3", "mp3"},
		{"oga", 192, "", "raw", "ogg"},
		{"m4a", 256, "high", "raw", "m4a"},
		{"m4a", 1000, "high", "mp3", "mp3"},
		{"wma", 192, "high", "mp3", "mp3"},
		{"wav", 1411, "lossless", "raw", "wav"},
	} {
		p := planStream(song{Suffix: c.suffix, BitRate: c.bitRate}, c.quality)
		if p.format != c.format || p.typ != c.typ {
			t.Errorf("%s %d %s: %+v", c.suffix, c.bitRate, c.quality, p)
		}
	}
}

func TestLyrics(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getLyricsBySongId", map[string]any{"lyricsList": map[string]any{"structuredLyrics": []any{
		map[string]any{"lang": "eng", "synced": false, "line": []any{map[string]any{"value": "plain"}}},
		map[string]any{"lang": "eng", "synced": true, "offset": 100, "line": []any{
			map[string]any{"start": 1000, "value": "one"}, map[string]any{"start": 2000, "value": "two"},
		}},
	}}})
	l, err := s.Lyrics("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Lines) != 2 || l.Lines[0].Start != 900 || l.Lines[1].Text != "two" {
		t.Errorf("lines %+v", l.Lines)
	}

	// Without timed structured lyrics, getLyrics by artist and title.
	f.answer("getLyricsBySongId", map[string]any{"lyricsList": map[string]any{}})
	s.remember([]song{{ID: "s2", Title: "Song", Artist: "Band"}})
	f.answer("getLyrics", map[string]any{"lyrics": map[string]any{"value": "[00:01.00]one\n[00:02.00]two"}})
	l, err = s.Lyrics("s2")
	if err != nil || !strings.Contains(l.LRC, "two") {
		t.Fatalf("%+v %v", l, err)
	}
	if c := f.last(t, "getLyrics"); c.Get("artist") != "Band" || c.Get("title") != "Song" {
		t.Errorf("getLyrics %v", c)
	}
	f.answer("getLyrics", map[string]any{"lyrics": map[string]any{"value": "untimed words"}})
	if _, err := s.Lyrics("s2"); !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("untimed: %v", err)
	}
}

func playlistOf(ids ...string) map[string]any {
	var entries []any
	for _, id := range ids {
		entries = append(entries, map[string]any{"id": id, "title": id})
	}
	return map[string]any{"playlist": map[string]any{"id": "p1", "name": "Mix", "owner": "ada", "entry": entries}}
}

func TestPlaylistEdits(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getPlaylist", playlistOf("a", "b", "c", "b"))
	f.answer("createPlaylist", map[string]any{})
	f.answer("updatePlaylist", map[string]any{})

	p, err := s.Playlist("p1")
	if err != nil || !p.Mine || p.TrackCount != 4 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := s.MovePlaylistTrack("p1", 0, 2); err != nil {
		t.Fatal(err)
	}
	if c := f.last(t, "createPlaylist"); c.Get("playlistId") != "p1" || !slices.Equal(c["songId"], []string{"b", "c", "a", "b"}) {
		t.Errorf("move %v", c)
	}
	if err := s.RemoveFromPlaylist("p1", []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if c := f.last(t, "updatePlaylist"); !slices.Equal(c["songIndexToRemove"], []string{"1", "3"}) {
		t.Errorf("remove %v", c)
	}
	if err := s.AddToPlaylist("p1", []string{"x", "y"}); err != nil {
		t.Fatal(err)
	}
	if c := f.last(t, "updatePlaylist"); !slices.Equal(c["songIdToAdd"], []string{"x", "y"}) {
		t.Errorf("add %v", c)
	}
}

func TestLiked(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getStarred2", map[string]any{"starred2": map[string]any{"song": []any{flacSong}}})
	f.answer("star", map[string]any{})
	f.answer("unstar", map[string]any{})
	liked, err := s.IsLiked([]string{"s1", "s2"})
	if err != nil || !liked["s1"] || liked["s2"] {
		t.Fatalf("%v %v", liked, err)
	}
	if err := s.Like("s2", true); err != nil {
		t.Fatal(err)
	}
	if c := f.last(t, "star"); c.Get("id") != "s2" {
		t.Errorf("star %v", c)
	}
	if liked, _ := s.IsLiked([]string{"s2"}); !liked["s2"] {
		t.Error("s2 not liked")
	}
	if err := s.SaveAlbum("al1", false); err != nil {
		t.Fatal(err)
	}
	if c := f.last(t, "unstar"); c.Get("albumId") != "al1" {
		t.Errorf("unstar %v", c)
	}
}

func TestHome(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getAlbumList2", map[string]any{"albumList2": map[string]any{"album": []any{
		map[string]any{"id": 7, "name": "Record", "artist": "Band", "year": 2020},
	}}})
	f.answer("getRandomSongs", map[string]any{"randomSongs": map[string]any{"song": []any{flacSong}}})
	b, err := s.Home()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sections) != 5 || b.Sections[0].MorePage != "albums:newest" || b.Sections[4].Tracks[0].ID != "s1" {
		t.Fatalf("%+v", b.Sections)
	}
	if al := b.Sections[0].Albums[0]; al.ID != "7" || al.Released != "2020" {
		t.Errorf("album %+v", al)
	}
}

func TestStationNext(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getSimilarSongs", map[string]any{"similarSongs": map[string]any{"song": []any{
		map[string]any{"id": "s1"}, map[string]any{"id": "s9"},
	}}})
	f.answer("getRandomSongs", map[string]any{"randomSongs": map[string]any{"song": []any{map[string]any{"id": "r1"}}}})
	got, err := s.StationNext("song:s1")
	if err != nil || len(got) != 1 || got[0].ID != "s9" {
		t.Fatalf("%+v %v", got, err)
	}
	// Run out of like songs, it goes on at random.
	got, _ = s.StationNext("song:s1")
	if len(got) != 1 || got[0].ID != "r1" {
		t.Errorf("%+v", got)
	}
}

// Played says what's playing now; only Scrobble counts it.
func TestScrobble(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("scrobble", map[string]any{})
	tr := music.Track{ID: "s1", Name: "Song"}
	s.Played(tr)
	if c := f.last(t, "scrobble"); c.Get("submission") != "false" || c.Get("id") != "s1" {
		t.Errorf("played %v", c)
	}
	s.Scrobble(tr)
	if c := f.last(t, "scrobble"); c.Get("submission") != "true" || c.Get("time") == "" {
		t.Errorf("scrobbled %v", c)
	}
	if r, _ := s.Recent(); len(r) != 1 || r[0].ID != "s1" {
		t.Errorf("recent %+v", r)
	}
}

// A list of albums is read page by page to its end.
func TestBrowseAlbumsPages(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getAlbumList2", func(q url.Values) map[string]any {
		n := 0
		switch q.Get("offset") {
		case "0":
			n = listPage
		case strconv.Itoa(listPage):
			n = 3
		}
		var albums []any
		for i := range n {
			albums = append(albums, map[string]any{"id": q.Get("offset") + "-" + strconv.Itoa(i), "name": "A"})
		}
		return map[string]any{"albumList2": map[string]any{"album": albums}}
	})
	b, err := s.Browse("albums:alphabeticalByName")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(b.Sections[0].Albums); n != listPage+3 {
		t.Errorf("%d albums", n)
	}
	if c := f.last(t, "getAlbumList2"); c.Get("offset") != strconv.Itoa(listPage) || c.Get("type") != "alphabeticalByName" {
		t.Errorf("last page %v", c)
	}
}

// A server with formPost gets playlist writes as a form; a move checks the
// playlist is as it was shown.
func TestFormPostAndChangedPlaylist(t *testing.T) {
	f := newFake(t)
	f.answer("getOpenSubsonicExtensions", map[string]any{"openSubsonicExtensions": []any{
		map[string]any{"name": "formPost", "versions": []int{1}},
	}})
	s := signedIn(t, f)
	f.answer("getPlaylist", playlistOf("a", "b", "c"))
	f.answer("createPlaylist", map[string]any{})
	if _, err := s.Playlist("p1"); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePlaylistTrack("p1", 2, 0); err != nil {
		t.Fatal(err)
	}
	c := f.last(t, "createPlaylist")
	if c.Get("http") != http.MethodPost || !slices.Equal(c["songId"], []string{"c", "a", "b"}) || c.Get("t") == "" {
		t.Errorf("move %v", c)
	}
	if c := f.last(t, "getPlaylist"); c.Get("http") != http.MethodGet {
		t.Errorf("a read was posted: %v", c)
	}
	// Someone else changed it meanwhile.
	f.answer("getPlaylist", playlistOf("a", "b", "c", "d"))
	if err := s.MovePlaylistTrack("p1", 0, 1); !errors.Is(err, errPlaylistChanged) {
		t.Errorf("changed: %v", err)
	}
}

// Only the main lyrics count, their times numbers of any kind.
func TestLyricsKinds(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getLyricsBySongId", map[string]any{"lyricsList": map[string]any{"structuredLyrics": []any{
		map[string]any{"kind": "translation", "synced": true, "line": []any{map[string]any{"start": 0, "value": "translated"}}},
		map[string]any{"kind": "main", "synced": true, "offset": -0.5, "line": []any{map[string]any{"start": 1000.5, "value": "sung"}}},
	}}})
	l, err := s.Lyrics("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Lines) != 1 || l.Lines[0].Text != "sung" || l.Lines[0].Start != 1001 {
		t.Errorf("%+v", l.Lines)
	}
}

func TestReadonlyPlaylist(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getPlaylists", map[string]any{"playlists": map[string]any{"playlist": []any{
		map[string]any{"id": "p1", "name": "Smart", "owner": "ada", "readonly": true},
		map[string]any{"id": "p2", "name": "Mine", "owner": "ada"},
	}}})
	ps, err := s.Playlists()
	if err != nil || len(ps) != 2 {
		t.Fatalf("%+v %v", ps, err)
	}
	if p := ps[0]; p.Mine || !p.Fixed || p.Saved {
		t.Errorf("smart %+v", p)
	}
	if p := ps[1]; !p.Mine || p.Fixed {
		t.Errorf("mine %+v", p)
	}
}

// Older servers give a list of one as the one.
func TestLoneObjects(t *testing.T) {
	var env envelope
	data := `{"subsonic-response":{"status":"ok","searchResult3":{"song":{"id":5,"title":"Only","artists":{"id":"a","name":"Band"}}},
		"playlists":{"playlist":{"id":"p","name":"P"}}}}`
	if err := json.Unmarshal([]byte(data), &env); err != nil {
		t.Fatal(err)
	}
	r := env.Response
	if len(r.SearchResult3.Song) != 1 || r.SearchResult3.Song[0].ID != "5" || r.SearchResult3.Song[0].Artists[0].Name != "Band" {
		t.Errorf("%+v", r.SearchResult3)
	}
	if len(r.Playlists.Playlist) != 1 {
		t.Errorf("%+v", r.Playlists)
	}
}

// Without a cover art ID, the picture is asked for by the album's own.
func TestCoverFallback(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	al := s.album(album{ID: "al9", Name: "A"})
	if u, _ := url.Parse(al.ImageURL); u.Query().Get("id") != "al9" {
		t.Errorf("cover %s", al.ImageURL)
	}
}

func (f *fakeServer) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.Get("method") == method {
			n++
		}
	}
	return n
}

// A new run reads the server's extensions again, once, however many calls
// come at the same time.
func TestSessionRefreshedOnce(t *testing.T) {
	f := newFake(t)
	s := signedIn(t, f)
	f.answer("getPlaylists", map[string]any{})
	before := f.count("getOpenSubsonicExtensions")
	again, _ := New(s.dir, nil)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { again.Playlists() })
	}
	wg.Wait()
	if n := f.count("getOpenSubsonicExtensions") - before; n != 1 {
		t.Errorf("extensions read %d times", n)
	}
	if !again.has("songLyrics") {
		t.Error("extensions not kept")
	}
}
