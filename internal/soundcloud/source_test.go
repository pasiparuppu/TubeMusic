package soundcloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bitchord/internal/music"
)

const (
	goodID = "GoodGoodGoodGoodGoodGoodGoodGood"
	oldID  = "OldOldOldOldOldOldOldOldOldOldOl"
)

// fake is SoundCloud as the tests have it: the site, api-v2 under /api, and
// media under /media.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	calls    []string // method and path of api calls
	bodies   map[string]string
	playlist []int64
	siteHits int
	// override answers a request in place of the fake, if it says so.
	override func(w http.ResponseWriter, r *http.Request) bool
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, bodies: map[string]string{}, playlist: []int64{1, 2}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	override := f.override
	f.mu.Unlock()
	if override != nil && override(w, r) {
		return
	}
	switch {
	case r.URL.Path == "/":
		f.mu.Lock()
		f.siteHits++
		f.mu.Unlock()
		fmt.Fprint(w, `<html><script crossorigin src="/assets/vendor.js"></script><script crossorigin src="/assets/app.js"></script></html>`)
		return
	case r.URL.Path == "/assets/app.js":
		fmt.Fprintf(w, `var a={client_id:"%s",x:1};`, goodID)
		return
	case r.URL.Path == "/assets/vendor.js":
		fmt.Fprint(w, `var nothing=1;`)
		return
	case strings.HasPrefix(r.URL.Path, "/media/"):
		f.media(w, r)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("client_id") != goodID {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+path)
	f.bodies[r.Method+" "+path] = string(body)
	f.mu.Unlock()
	signed := r.Header.Get("Authorization") == "OAuth tok"
	art := f.srv.URL + "/i1.sndcdn.com/artworks-abc-large.jpg"
	user := `{"kind":"user","id":7,"username":"Artist","avatar_url":"https://i1.sndcdn.com/avatars-x-large.jpg","permalink_url":"https://soundcloud.com/artist"}`
	track := func(id int, extra string) string {
		return fmt.Sprintf(`{"kind":"track","id":%d,"title":"Song %d","duration":1000,"full_duration":2000,"artwork_url":%q,"user":%s,"policy":"ALLOW"%s}`, id, id, art, user, extra)
	}
	api := f.srv.URL + "/api"
	switch path {
	case "search/tracks":
		fmt.Fprintf(w, `{"collection":[%s],"next_href":"%s/search/tracks?offset=30"}`, track(1, ""), api)
	case "search/users":
		fmt.Fprintf(w, `{"collection":[%s]}`, user)
	case "me":
		if !signed {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"id":99,"username":"Me"}`)
	case "users/99/track_likes":
		fmt.Fprintf(w, `{"collection":[{"created_at":"2024","track":%s}]}`, track(1, ""))
	case "users/99/track_likes/1":
	case "me/track_likes/ids":
		fmt.Fprint(w, `{"collection":[1]}`)
	case "playlists/10":
		f.mu.Lock()
		ids := f.playlist
		f.mu.Unlock()
		if r.Method == "PUT" {
			var b struct {
				Playlist struct {
					Tracks []int64 `json:"tracks"`
				} `json:"playlist"`
			}
			json.Unmarshal(body, &b)
			f.mu.Lock()
			f.playlist = b.Playlist.Tracks
			f.mu.Unlock()
			return
		}
		var rows []string
		for i, id := range ids {
			if i == 0 {
				rows = append(rows, track(int(id), ""))
			} else {
				rows = append(rows, fmt.Sprintf(`{"id":%d,"kind":"track"}`, id))
			}
		}
		fmt.Fprintf(w, `{"kind":"playlist","id":10,"title":"Mix","user":{"id":99,"username":"Me"},"tracks":[%s]}`, strings.Join(rows, ","))
	case "tracks":
		var rows []string
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			if id == "99" {
				continue // taken down
			}
			var n int
			fmt.Sscan(id, &n)
			rows = append(rows, track(n, ""))
		}
		fmt.Fprintf(w, `[%s]`, strings.Join(rows, ","))
	case "tracks/1":
		fmt.Fprint(w, track(1, `,"track_authorization":"auth","media":{"transcodings":[
			{"url":"`+api+`/media/enc","preset":"aac_160k","format":{"protocol":"ctr-encrypted-hls","mime_type":"audio/mp4"}},
			{"url":"`+api+`/media/opus","preset":"opus_0_0","format":{"protocol":"hls","mime_type":"audio/ogg; codecs=\"opus\""}},
			{"url":"`+api+`/media/prog","preset":"mp3_1_0","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}]}`))
	case "tracks/2":
		fmt.Fprint(w, track(2, `,"media":{"transcodings":[
			{"url":"`+api+`/media/enc","preset":"aac_160k","format":{"protocol":"ctr-encrypted-hls","mime_type":"audio/mp4"}},
			{"url":"`+api+`/media/cbc","preset":"aac_160k","format":{"protocol":"cbc-encrypted-hls","mime_type":"audio/mp4"}}]}`))
	case "tracks/3":
		fmt.Fprint(w, strings.Replace(track(3, ""), `"ALLOW"`, `"SNIP"`, 1))
	case "tracks/4":
		fmt.Fprint(w, track(4, `,"media":{"transcodings":[
			{"url":"`+api+`/media/aac","preset":"aac_160k","format":{"protocol":"hls","mime_type":"audio/mp4; codecs=\"mp4a.40.2\""}}]}`))
	case "tracks/5":
		fmt.Fprint(w, track(5, `,"media":{"transcodings":[
			{"url":"`+api+`/media/mp3","preset":"mp3_1_0","format":{"protocol":"hls","mime_type":"audio/mpeg"}}]}`))
	case "media/prog":
		if r.URL.Query().Get("track_authorization") != "auth" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"url":"%s/media/song.mp3"}`, f.srv.URL)
	case "media/aac":
		fmt.Fprintf(w, `{"url":"%s/media/aac.m3u8"}`, f.srv.URL)
	case "media/mp3":
		fmt.Fprintf(w, `{"url":"%s/media/mp3.m3u8"}`, f.srv.URL)
	case "tracks/1/related":
		fmt.Fprintf(w, `{"collection":[%s,%s]}`, track(1, ""), track(6, ""))
	default:
		f.t.Logf("unexpected call %s %s", r.Method, path)
		http.NotFound(w, r)
	}
}

func (f *fake) media(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/media/") {
	case "aac.m3u8":
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:10.0,\nseg1.m4s\n#EXTINF:10.0,\nseg2.m4s\n#EXT-X-ENDLIST\n")
	case "mp3.m3u8":
		fmt.Fprint(w, "#EXTM3U\n#EXTINF:10.0,\n#EXT-X-BYTERANGE:100@0\nwhole.mp3\n#EXTINF:10.0,\n#EXT-X-BYTERANGE:50\nwhole.mp3\n#EXT-X-ENDLIST\n")
	case "init.mp4":
		fmt.Fprint(w, "INIT")
	case "seg1.m4s":
		fmt.Fprint(w, "ONE")
	case "seg2.m4s":
		fmt.Fprint(w, "TWO")
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) called(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func newSource(t *testing.T, f *fake, signIn WebSignInFunc) *Source {
	dir := t.TempDir()
	s, err := New(dir, signIn)
	if err != nil {
		t.Fatal(err)
	}
	s.c.api, s.c.site, s.c.graph = f.srv.URL+"/api", f.srv.URL, f.srv.URL+"/graphql"
	s.c.sleep = func(time.Duration) {}
	return s
}

func TestSearchReadsTheClientIDOffTheSite(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	res, err := s.Search("song", music.SearchTracks, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks) != 1 || !res.More {
		t.Fatalf("got %+v", res)
	}
	tr := res.Tracks[0]
	if tr.ID != "1" || tr.Source != SourceID || tr.Duration != 2000 || tr.Artists[0].Name != "Artist" {
		t.Errorf("track %+v", tr)
	}
	if !strings.HasSuffix(tr.Album.ImageURL, "artworks-abc-t500x500.jpg") {
		t.Errorf("artwork %q", tr.Album.ImageURL)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "client.json"))
	if err != nil || !strings.Contains(string(data), goodID) {
		t.Errorf("client_id not kept: %s %v", data, err)
	}
	art, err := s.Search("artist", music.SearchArtists, 0)
	if err != nil || len(art.Artists) != 1 || art.Artists[0].ImageURL != "https://i1.sndcdn.com/avatars-x-t500x500.jpg" {
		t.Errorf("artists %+v %v", art, err)
	}
}

func TestARefusedClientIDIsReadAgain(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	s.c.clientID, s.c.readAt = oldID, time.Now().Add(-time.Hour)
	if _, err := s.Search("song", music.SearchTracks, 0); err != nil {
		t.Fatal(err)
	}
	if s.c.clientID != goodID {
		t.Errorf("client_id %q", s.c.clientID)
	}
}

func TestSignInAndTheLibrary(t *testing.T) {
	f := newFake(t)
	var asked []string
	s := newSource(t, f, func(u, of string, until []string) (string, error) {
		asked = append([]string{u, of}, until...)
		return "sc_anonymous_id=x; oauth_token=tok", nil
	})
	if acc, _ := s.Account(); acc != nil {
		t.Fatalf("signed in before signing in: %+v", acc)
	}
	if _, err := s.Liked(0); !errors.Is(err, music.ErrSignIn) {
		t.Fatalf("liked signed out: %v", err)
	}
	acc, err := s.SignIn()
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "99" || acc.Name != "Me" || asked[0] != "https://soundcloud.com/signin" || asked[2] != "oauth_token" {
		t.Errorf("account %+v, asked %v", acc, asked)
	}
	data, _ := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if !strings.Contains(string(data), "oauth_token=tok") {
		t.Errorf("session not kept: %s", data)
	}

	page, err := s.Liked(0)
	if err != nil || len(page.Tracks) != 1 || page.Tracks[0].ID != "1" {
		t.Fatalf("liked %+v %v", page, err)
	}
	liked, err := s.IsLiked([]string{"1", "2"})
	if err != nil || !liked["1"] || liked["2"] {
		t.Errorf("isLiked %v %v", liked, err)
	}
	if err := s.Like("1", true); err != nil || !f.called("PUT users/99/track_likes/1") {
		t.Errorf("like: %v", err)
	}

	p, err := s.Playlist("10")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Mine || len(p.Tracks) != 2 || p.Tracks[1].Name != "Song 2" {
		t.Errorf("playlist %+v", p)
	}
	if err := s.AddToPlaylist("10", []string{"3"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePlaylistTrack("10", 2, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveFromPlaylist("10", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	got := fmt.Sprint(f.playlist)
	f.mu.Unlock()
	if got != "[3 2]" {
		t.Errorf("playlist now %s", got)
	}

	if err := s.SignOut(); err != nil {
		t.Fatal(err)
	}
	if acc, _ := s.Account(); acc != nil {
		t.Errorf("still signed in")
	}
}

func TestStreamPrefersTheWholeClearFile(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	st, err := s.Stream("1", "high")
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != f.srv.URL+"/media/song.mp3" || st.Type != "mp3" {
		t.Errorf("stream %+v", st)
	}
}

func TestStreamPlaysNothingProtected(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	for _, id := range []string{"2", "3"} {
		_, err := s.Stream(id, "high")
		if !errors.Is(err, music.ErrUnavailable) || music.Reason(err) == "" {
			t.Errorf("track %s: %v", id, err)
		}
	}
	if f.called("GET media/enc") || f.called("GET media/cbc") {
		t.Error("resolved a protected stream")
	}
}

func TestStreamJoinsHLSPieces(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	st, err := s.Stream("4", "high")
	if err != nil {
		t.Fatal(err)
	}
	if st.Type != "m4a" || !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("stream %+v", st)
	}
	res, err := http.Get(st.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "INITONETWO" {
		t.Errorf("relayed %q", b)
	}

	st, err = s.Stream("5", "standard")
	if err != nil {
		t.Fatal(err)
	}
	if st.Type != "mp3" || st.URL != f.srv.URL+"/media/whole.mp3" {
		t.Errorf("mp3 in ranges of one file: %+v", st)
	}
}

func TestStationGoesOnWithRelatedTracks(t *testing.T) {
	f := newFake(t)
	s := newSource(t, f, nil)
	st, ok := s.SongStation(music.Track{ID: "1", Name: "Song 1"})
	if !ok {
		t.Fatal("no station")
	}
	got, err := s.StationNext(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "6" {
		t.Errorf("station gave %+v", got)
	}
}

func TestParseHLS(t *testing.T) {
	_, _, err := parseHLS("#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\"\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST\n", "https://x/y.m3u8")
	if !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("keyed playlist: %v", err)
	}
	_, variant, err := parseHLS("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nlow/a.m3u8\n", "https://x/y/master.m3u8")
	if err != nil || variant != "https://x/y/low/a.m3u8" {
		t.Errorf("master: %q %v", variant, err)
	}
}

func TestUnsupported(t *testing.T) {
	s := &Source{}
	if !s.Can("comments") || s.Can("lyrics") || s.Can("followArtist") || !s.Can("stream") {
		t.Error("can")
	}
	if s.Info().Download {
		t.Error("download")
	}
}
