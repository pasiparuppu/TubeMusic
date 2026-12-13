package jellyfin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bitchord/internal/music"
)

// seen is a request the fake server got.
type seen struct {
	method, path, query, auth, body string
}

// fake is a Jellyfin server of the routes a test gives, which answers 404 to
// the rest, and keeps what it was asked.
type fake struct {
	*httptest.Server
	mu   sync.Mutex
	seen []seen
}

func newFake(t *testing.T, routes map[string]any) *fake {
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.seen = append(f.seen, seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		f.mu.Unlock()
		answer, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch a := answer.(type) {
		case int:
			w.WriteHeader(a)
		case func(*http.Request) any:
			json.NewEncoder(w).Encode(a(r))
		default:
			json.NewEncoder(w).Encode(a)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) requests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.seen...)
}

// signedIn is a source signed in to f as user u1.
func signedIn(t *testing.T, f *fake) *Source {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.st.Server, s.st.Username = f.URL, "ann"
	s.st.Token, s.st.UserID, s.st.UserName = "tok", "u1", "ann"
	return s
}

func TestSignInKeepsTheTokenNotThePassword(t *testing.T) {
	f := newFake(t, map[string]any{
		"POST /Users/AuthenticateByName": map[string]any{"AccessToken": "tok1", "User": map[string]any{"Id": "u1", "Name": "Ann"}},
		"GET /Users/Me":                  map[string]any{"Id": "u1", "Name": "Ann", "PrimaryImageTag": "p"},
	})
	dir := t.TempDir()
	s, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{keyServer: f.URL + "/", keyUsername: "ann", keyPassword: "secret"} {
		if err := s.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	acc, err := s.SignIn()
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "u1" || acc.Name != "Ann" || !strings.Contains(acc.ImageURL, "/Users/u1/Images/Primary") {
		t.Errorf("account = %+v", acc)
	}
	req := f.requests()
	if req[0].body != `{"Pw":"secret","Username":"ann"}` {
		t.Errorf("sign-in body = %s", req[0].body)
	}
	if !strings.HasPrefix(req[0].auth, `MediaBrowser Client="TubeMusic"`) || !strings.Contains(req[0].auth, `DeviceId="`+s.st.DeviceID+`"`) || strings.Contains(req[0].auth, "Token=") {
		t.Errorf("sign-in header = %s", req[0].auth)
	}
	if !strings.HasSuffix(req[1].auth, `Token="tok1"`) {
		t.Errorf("header after sign-in = %s", req[1].auth)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "jellyfin.json"))
	if strings.Contains(string(data), "secret") || !strings.Contains(string(data), "tok1") {
		t.Errorf("kept %s", data)
	}
	if s.Setting(keyPassword) != "" {
		t.Error("the password stayed")
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(dir, "jellyfin.json")); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v", fi.Mode())
		}
	}
	// The device stays the same across runs.
	again, _ := New(dir, nil)
	if again.st.DeviceID != s.st.DeviceID || again.st.Token != "tok1" {
		t.Errorf("reloaded %+v", again.st)
	}
}

func TestSignInRefused(t *testing.T) {
	f := newFake(t, map[string]any{"POST /Users/AuthenticateByName": http.StatusUnauthorized})
	s, _ := New(t.TempDir(), nil)
	s.SetSetting(keyServer, f.URL)
	s.SetSetting(keyUsername, "ann")
	s.SetSetting(keyPassword, "wrong")
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSignIn) || music.Reason(err) == "" {
		t.Errorf("err = %v", err)
	}
}

func TestMissingSettings(t *testing.T) {
	s, _ := New(t.TempDir(), nil)
	if _, err := s.Search("x", music.SearchTracks, 0); !errors.Is(err, music.ErrSetup) {
		t.Errorf("no server: %v", err)
	}
	s.SetSetting(keyServer, "jf.local:8096")
	s.SetSetting(keyPassword, "pw")
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSetup) {
		t.Errorf("no username: %v", err)
	}
	s.SetSetting(keyPassword, "")
	if _, err := s.Liked(0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("nothing filled in but the server: %v", err)
	}
	s.SetSetting(keyUsername, "ann")
	if _, err := s.Liked(0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("no password: %v", err)
	}
	if acc, err := s.Account(); acc != nil || err != nil {
		t.Errorf("account = %v, %v", acc, err)
	}
}

func TestExpiredToken(t *testing.T) {
	f := newFake(t, map[string]any{"GET /Items": http.StatusUnauthorized})
	s := signedIn(t, f)
	if _, err := s.Recent(); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("err = %v", err)
	}
	if s.st.Token != "" {
		t.Error("the token stayed")
	}
}

func TestSearchTracks(t *testing.T) {
	f := newFake(t, map[string]any{"GET /Items": map[string]any{
		"TotalRecordCount": 120,
		"Items": []map[string]any{{
			"Id": "t1", "Name": "Song", "Type": "Audio", "RunTimeTicks": 2_000_000_000,
			"Album": "Record", "AlbumId": "a1", "AlbumPrimaryImageTag": "tag1",
			"ArtistItems":  []map[string]any{{"Id": "ar1", "Name": "Band"}},
			"AlbumArtists": []map[string]any{{"Id": "ar1", "Name": "Band"}},
		}},
	}})
	s := signedIn(t, f)
	res, err := s.Search("so ng", music.SearchTracks, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks) != 1 || !res.More {
		t.Fatalf("result = %+v", res)
	}
	tr := res.Tracks[0]
	if tr.Source != SourceID || tr.Duration != 200_000 || tr.ArtistNames() != "Band" || tr.Album.ID != "a1" {
		t.Errorf("track = %+v", tr)
	}
	if want := f.URL + "/Items/a1/Images/Primary?maxWidth={size}&maxHeight={size}&quality=90&tag=tag1"; tr.Album.ImageURL != want {
		t.Errorf("cover = %s", tr.Album.ImageURL)
	}
	q := f.requests()[0].query
	for _, part := range []string{"SearchTerm=so+ng", "IncludeItemTypes=Audio", "StartIndex=50", "userId=u1"} {
		if !strings.Contains(q, part) {
			t.Errorf("query %s lacks %s", q, part)
		}
	}
	if _, err := s.Search("x", music.SearchShows, 0); !errors.Is(err, music.ErrUnsupported) {
		t.Errorf("shows: %v", err)
	}
}

func TestChoose(t *testing.T) {
	audio := func(container, codec string, bitRate int) mediaSource {
		m := mediaSource{Container: container, Bitrate: bitRate}
		m.MediaStreams = append(m.MediaStreams, struct {
			Type    string
			Codec   string
			BitRate int
		}{"Audio", codec, bitRate})
		return m
	}
	for _, c := range []struct {
		name    string
		src     mediaSource
		quality string
		want    plan
	}{
		{"flac lossless", audio("flac", "flac", 900000), "lossless", plan{direct: true, typ: "flac", codec: "flac", bitRate: 900000}},
		{"flac high", audio("flac", "flac", 900000), "high", plan{typ: "mp3", codec: "mp3", bitRate: 320000}},
		{"mp3 standard", audio("mp3", "mp3", 128000), "standard", plan{direct: true, typ: "mp3", codec: "mp3", bitRate: 128000}},
		{"alac in mp4", audio("mov,mp4,m4a,3gp,3g2,mj2", "alac", 1000000), "", plan{direct: true, typ: "m4a", codec: "alac", bitRate: 1000000}},
		{"vorbis", audio("ogg", "vorbis", 192000), "high", plan{direct: true, typ: "ogg", codec: "vorbis", bitRate: 192000}},
		{"opus", audio("ogg", "opus", 160000), "lossless", plan{typ: "mp3", codec: "mp3", bitRate: 320000}},
		{"ape", audio("ape", "ape", 800000), "lossless", plan{typ: "flac", codec: "flac"}},
		{"wma standard", audio("asf", "wmav2", 192000), "standard", plan{typ: "mp3", codec: "mp3", bitRate: 128000}},
	} {
		if got := choose(c.src, c.quality); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestStream(t *testing.T) {
	items := map[string]any{
		"f": map[string]any{"Id": "f", "NormalizationGain": -6.5, "MediaSources": []map[string]any{{"Container": "flac", "Bitrate": 900000, "Size": 1234,
			"MediaStreams": []map[string]any{{"Type": "Audio", "Codec": "flac"}}}}},
		"o": map[string]any{"Id": "o", "MediaSources": []map[string]any{{"Container": "ogg", "Bitrate": 160000,
			"MediaStreams": []map[string]any{{"Type": "Audio", "Codec": "opus"}}}}},
	}
	f := newFake(t, map[string]any{"GET /Items": func(r *http.Request) any {
		return map[string]any{"Items": []any{items[r.URL.Query().Get("Ids")]}}
	}})
	s := signedIn(t, f)
	st, err := s.Stream("f", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != f.URL+"/Audio/f/stream?static=true" || st.Type != "flac" || st.Quality != "lossless" || st.Size != 1234 || st.Gain != -6.5 ||
		!strings.Contains(st.Headers["Authorization"], `Token="tok"`) {
		t.Errorf("flac = %+v", st)
	}
	st, err = s.Stream("o", "standard")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(st.URL, f.URL+"/Audio/o/universal?") || st.Type != "mp3" || st.Quality != "standard" || st.BitRate != 128 {
		t.Errorf("opus = %+v", st)
	}
	for _, part := range []string{"container=mp3", "audioCodec=mp3", "maxStreamingBitrate=128000", "transcodingProtocol=http", "userId=u1"} {
		if !strings.Contains(st.URL, part) {
			t.Errorf("%s lacks %s", st.URL, part)
		}
	}
}

func TestLyrics(t *testing.T) {
	f := newFake(t, map[string]any{
		"GET /Audio/synced/Lyrics": map[string]any{"Metadata": map[string]any{"Offset": 0}, "Lyrics": []map[string]any{
			{"Text": "héllo world", "Start": 10_000_000, "Cues": []map[string]any{
				{"Position": 0, "EndPosition": 5, "Start": 10_000_000, "End": 15_000_000},
				{"Position": 6, "EndPosition": 11, "Start": 15_000_000, "End": 20_000_000},
			}},
			{"Text": "again", "Start": 30_000_000},
		}},
		"GET /Audio/plain/Lyrics": map[string]any{"Lyrics": []map[string]any{{"Text": "one"}, {"Text": "two"}}},
	})
	s := signedIn(t, f)
	l, err := s.Lyrics("synced")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Lines) != 2 || l.Lines[0].Start != 1000 || l.Lines[0].End != 3000 || l.Lines[1].Start != 3000 {
		t.Fatalf("lines = %+v", l.Lines)
	}
	if w := l.Lines[0].Words; len(w) != 2 || w[0].Text != "héllo" || w[1].Text != "world" || w[1].End != 2000 {
		t.Errorf("words = %+v", w)
	}
	if l, _ := s.Lyrics("plain"); l == nil || l.LRC != "one\ntwo" {
		t.Errorf("plain = %+v", l)
	}
	if l, err := s.Lyrics("none"); l != nil || err != nil {
		t.Errorf("none = %v, %v", l, err)
	}
}

func TestPlaylistEdits(t *testing.T) {
	f := newFake(t, map[string]any{
		"GET /Playlists/p1/Items": map[string]any{"Items": []map[string]any{
			{"Id": "t1", "Type": "Audio", "PlaylistItemId": "e1"},
			{"Id": "v1", "Type": "Video", "PlaylistItemId": "e2"},
			{"Id": "t2", "Type": "Audio", "PlaylistItemId": "e3"},
			{"Id": "t1", "Type": "Audio", "PlaylistItemId": "e4"},
		}},
		"DELETE /Playlists/p1/Items":         http.StatusNoContent,
		"POST /Playlists/p1/Items/e1/Move/3": http.StatusNoContent,
		"POST /Playlists/p1/Items":           http.StatusNoContent,
		"POST /Playlists":                    map[string]any{"Id": "p2"},
	})
	s := signedIn(t, f)
	if err := s.RemoveFromPlaylist("p1", []string{"t1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePlaylistTrack("p1", 0, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.AddToPlaylist("p1", []string{"t3", "t4"}); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreatePlaylist("New")
	if err != nil || p.ID != "p2" || !p.Mine {
		t.Fatalf("created %+v, %v", p, err)
	}
	var del, add, create seen
	for _, r := range f.requests() {
		switch r.method + " " + r.path {
		case "DELETE /Playlists/p1/Items":
			del = r
		case "POST /Playlists/p1/Items":
			add = r
		case "POST /Playlists":
			create = r
		}
	}
	if del.query != "entryIds=e1%2Ce4" {
		t.Errorf("removed %s", del.query)
	}
	if !strings.Contains(add.query, "ids=t3%2Ct4") {
		t.Errorf("added %s", add.query)
	}
	if !strings.Contains(create.body, `"UserId":"u1"`) || !strings.Contains(create.body, `"MediaType":"Audio"`) {
		t.Errorf("created with %s", create.body)
	}
}

func TestLikeFallsBackToTheOlderRoute(t *testing.T) {
	f := newFake(t, map[string]any{
		"POST /Users/u1/FavoriteItems/t1": map[string]any{"IsFavorite": true},
		"DELETE /UserFavoriteItems/t1":    map[string]any{"IsFavorite": false},
		"GET /Items":                      map[string]any{"Items": []map[string]any{{"Id": "t1", "UserData": map[string]any{"IsFavorite": true}}, {"Id": "t2"}}},
	})
	s := signedIn(t, f)
	if err := s.Like("t1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Like("t1", false); err != nil {
		t.Fatal(err)
	}
	liked, err := s.IsLiked([]string{"t1", "t2"})
	if err != nil || !liked["t1"] || liked["t2"] {
		t.Errorf("liked = %v, %v", liked, err)
	}
}

func TestStationNext(t *testing.T) {
	f := newFake(t, map[string]any{
		"GET /Items/t1/InstantMix": map[string]any{"Items": []map[string]any{{"Id": "t1", "Type": "Audio"}, {"Id": "t2", "Type": "Audio"}, {"Id": "t3", "Type": "Audio"}}},
		"GET /Items/t3/InstantMix": map[string]any{"Items": []map[string]any{{"Id": "t3", "Type": "Audio"}, {"Id": "t4", "Type": "Audio"}}},
	})
	s := signedIn(t, f)
	st, ok := s.SongStation(music.Track{ID: "t1", Name: "Song"})
	if !ok || st.Name != "Song Mix" {
		t.Fatalf("station = %+v", st)
	}
	first, err := s.StationNext(st.ID)
	if err != nil || len(first) != 2 || first[0].ID != "t2" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	next, err := s.StationNext(st.ID)
	if err != nil || len(next) != 1 || next[0].ID != "t4" {
		t.Errorf("next = %+v, %v", next, err)
	}
}

func TestLyricsOffsetsEndsAndPlainText(t *testing.T) {
	var ans lyricsAnswer
	json.Unmarshal([]byte(`{"Metadata":{"Offset":5000000},"Lyrics":[
		{"Text":" one two ","Start":20000000,"Cues":[
			{"Position":1,"EndPosition":4,"Start":20000000},
			{"Position":5,"EndPosition":8,"Start":25000000}]},
		{"Text":"last","Start":40000000,"Cues":[{"Position":0,"EndPosition":4,"Start":40000000}]}]}`), &ans)
	l := lyricsOf(ans)
	// The offset, of half a second, brings every time sooner.
	if len(l.Lines) != 2 || l.Lines[0].Start != 1500 || l.Lines[0].End != 3500 || l.Lines[0].Text != "one two" {
		t.Fatalf("lines = %+v", l.Lines)
	}
	w := l.Lines[0].Words
	if len(w) != 2 || w[0].Text != "one" || w[0].End != 2000 || w[1].Text != "two" || w[1].End != 3500 {
		t.Errorf("words = %+v", w)
	}
	if w := l.Lines[1].Words; len(w) != 1 || w[0].End != w[0].Start {
		t.Errorf("last words = %+v", w)
	}
	// A line without a time makes them all plain.
	ans.Lyrics[1].Start = nil
	if l := lyricsOf(ans); len(l.Lines) != 0 || l.LRC != "one two\nlast" {
		t.Errorf("plain = %+v", l)
	}
}

func TestPlaylistRights(t *testing.T) {
	f := newFake(t, map[string]any{
		"GET /Items": map[string]any{"Items": []map[string]any{
			{"Id": "own", "Name": "Mine", "Type": "Playlist"},
			{"Id": "shared", "Name": "Shared", "Type": "Playlist"},
			{"Id": "open", "Name": "Open", "Type": "Playlist"},
		}},
		"GET /Playlists/own":             map[string]any{"OpenAccess": false},
		"GET /Playlists/own/Users/u1":    map[string]any{"CanEdit": true},
		"GET /Playlists/shared":          map[string]any{"Shares": []map[string]any{{"UserId": "u1", "CanEdit": true}}},
		"GET /Playlists/shared/Users/u1": map[string]any{"CanEdit": true},
		"GET /Playlists/open":            map[string]any{"OpenAccess": true},
		"GET /Playlists/open/Users/u1":   http.StatusForbidden,
	})
	s := signedIn(t, f)
	list, err := s.Playlists()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range list {
		got[p.ID] = strconv.FormatBool(p.Mine) + "," + strconv.FormatBool(p.Saved) + "," + p.Owner
	}
	want := map[string]string{"own": "true,false,ann", "shared": "true,false,", "open": "false,true,"}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s = %s, want %s", id, got[id], w)
		}
	}
	if q := f.requests()[0].query; !strings.Contains(q, "MediaTypes=Audio") || !strings.Contains(q, "IncludeItemTypes=Playlist") {
		t.Errorf("listed with %s", q)
	}
}

func TestPlaylistRightsOnAnOlderServer(t *testing.T) {
	f := newFake(t, map[string]any{"GET /Items": map[string]any{"Items": []map[string]any{{"Id": "p", "Type": "Playlist"}}}})
	list, err := signedIn(t, f).Playlists()
	if err != nil || len(list) != 1 || !list[0].Mine {
		t.Errorf("list = %+v, %v", list, err)
	}
}

func TestSignInForbidden(t *testing.T) {
	f := newFake(t, map[string]any{"POST /Users/AuthenticateByName": http.StatusForbidden})
	s, _ := New(t.TempDir(), nil)
	s.SetSetting(keyServer, f.URL)
	s.SetSetting(keyUsername, "ann")
	s.SetSetting(keyPassword, "pw")
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSignIn) || music.Reason(err) != "The server didn't take the username and password" {
		t.Errorf("err = %v", err)
	}
}

func TestQuickConnect(t *testing.T) {
	was := quickPoll
	quickPoll = time.Millisecond
	t.Cleanup(func() { quickPoll = was })
	var polls atomic.Int32
	f := newFake(t, map[string]any{
		"GET /QuickConnect/Enabled":   true,
		"POST /QuickConnect/Initiate": map[string]any{"Secret": "sec", "Code": "123456"},
		"GET /QuickConnect/Connect": func(r *http.Request) any {
			return map[string]any{"Authenticated": polls.Add(1) >= 2 && r.URL.Query().Get("secret") == "sec"}
		},
		"POST /Users/AuthenticateWithQuickConnect": map[string]any{"AccessToken": "qt", "User": map[string]any{"Id": "u9", "Name": "Bo"}},
		"GET /Users/Me": map[string]any{"Id": "u9", "Name": "Bo"},
	})
	var opened string
	s, _ := New(t.TempDir(), func(u string) error { opened = u; return nil })
	var shown music.SignInPrompt
	s.OnSignInPrompt(func(p music.SignInPrompt) { shown = p })
	s.SetSetting(keyServer, f.URL)
	acc, err := s.SignIn()
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "u9" || s.st.Token != "qt" {
		t.Errorf("account = %+v, token %q", acc, s.st.Token)
	}
	if !strings.Contains(shown.Text, "123456") || opened != f.URL+"/web/#/quickconnect" {
		t.Errorf("shown %q, opened %q", shown.Text, opened)
	}
	for _, r := range f.requests() {
		if r.path == "/Users/AuthenticateWithQuickConnect" && r.body != `{"Secret":"sec"}` {
			t.Errorf("authenticated with %s", r.body)
		}
	}
}

func TestQuickConnectOff(t *testing.T) {
	f := newFake(t, map[string]any{"GET /QuickConnect/Enabled": false})
	s, _ := New(t.TempDir(), nil)
	s.SetSetting(keyServer, f.URL)
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSetup) {
		t.Errorf("err = %v", err)
	}
}

func TestPlayedAndScrobble(t *testing.T) {
	f := newFake(t, map[string]any{
		"POST /Sessions/Playing":   http.StatusNoContent,
		"POST /UserPlayedItems/t1": map[string]any{},
	})
	s := signedIn(t, f)
	s.Played(music.Track{ID: "t1"})
	if r := f.requests(); len(r) != 1 || r[0].path != "/Sessions/Playing" || !strings.Contains(r[0].body, `"ItemId":"t1"`) {
		t.Fatalf("played sent %+v", r)
	}
	s.Scrobble(music.Track{ID: "t1"})
	if r := f.requests(); len(r) != 2 || r[1].method != "POST" || r[1].path != "/UserPlayedItems/t1" {
		t.Errorf("scrobble sent %+v", r)
	}
}

func TestTrackArtistsAndDates(t *testing.T) {
	c := &conn{server: "http://jf"}
	tr := c.track(item{ID: "t", Artists: []string{"Solo"}, AlbumArtists: []nameID{{Name: "Various Artists"}}})
	if tr.ArtistNames() != "Solo" {
		t.Errorf("artists = %s", tr.ArtistNames())
	}
	for _, d := range []struct {
		it   item
		want string
	}{
		{item{PremiereDate: "2001-01-01T00:00:00Z", ProductionYear: 2001}, "2001"},
		{item{PremiereDate: "2001-05-04T00:00:00Z", ProductionYear: 2001}, "2001-05-04"},
		{item{ProductionYear: 1999}, "1999"},
	} {
		if got := released(d.it); got != d.want {
			t.Errorf("released(%+v) = %s", d.it, got)
		}
	}
}
