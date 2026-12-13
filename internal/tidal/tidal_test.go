package tidal

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bitchord/internal/music"
)

// fake is Tidal: its routes answer by method and path, and it keeps what
// was asked of it.
type fake struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string]func(w http.ResponseWriter, r *http.Request, form url.Values)
	asked  []string // method, path and query of each call
	forms  map[string]url.Values
	heads  map[string]http.Header
}

func newFake(t *testing.T) (*fake, *Source) {
	f := &fake{t: t, routes: map[string]func(http.ResponseWriter, *http.Request, url.Values){},
		forms: map[string]url.Values{}, heads: map[string]http.Header{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.v1, s.v2, s.auth = srv.URL+"/v1", srv.URL+"/v2", srv.URL+"/oauth2"
	s.poll, s.slowing = time.Millisecond, time.Millisecond
	return f, s
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	form := url.Values{}
	if r.Method != http.MethodGet {
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		if len(r.PostForm) > 0 {
			form = r.PostForm
		}
	}
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.asked = append(f.asked, key+"?"+r.URL.RawQuery)
	f.forms[key] = form
	f.heads[key] = r.Header.Clone()
	h := f.routes[key]
	f.mu.Unlock()
	if h == nil {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"status":404,"subStatus":2001,"userMessage":"not found"}`))
		return
	}
	h(w, r, form)
}

func (f *fake) json(key string, v any) {
	f.routes[key] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
}

func signedIn(s *Source) {
	s.sess = &session{AccessToken: "tok", RefreshToken: "ref", Expires: time.Now().Add(time.Hour).Unix(), UserID: "42", Country: "NO"}
}

// Signing in shows the code, opens Tidal's page, polls until the approval
// lands, and keeps the tokens.
func TestSignIn(t *testing.T) {
	f, s := newFake(t)
	var opened string
	s.openURL = func(u string) error { opened = u; return nil }
	var prompt music.SignInPrompt
	s.OnSignInPrompt(func(p music.SignInPrompt) { prompt = p })
	f.json("POST /oauth2/device_authorization", map[string]any{
		"deviceCode": "dev", "userCode": "ABCDE", "verificationUri": "link.tidal.com",
		"verificationUriComplete": "link.tidal.com/ABCDE", "expiresIn": 300, "interval": 0,
	})
	polls := 0
	f.routes["POST /oauth2/token"] = func(w http.ResponseWriter, r *http.Request, form url.Values) {
		if form.Get("device_code") != "dev" || form.Get("grant_type") != deviceGrant || form.Get("client_id") != deviceClientID {
			t.Errorf("poll form = %v", form)
		}
		if polls++; polls < 3 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"authorization_pending"}`))
			return
		}
		w.Write([]byte(`{"access_token":"tok","refresh_token":"ref","expires_in":14400,"user":{"userId":42,"countryCode":"NO"}}`))
	}
	f.json("GET /v1/sessions", map[string]any{"countryCode": "SE"})
	f.json("GET /v1/users/42", map[string]any{"id": 42, "firstName": "Ada", "lastName": "L"})

	acc, err := s.SignIn()
	if err != nil {
		t.Fatal(err)
	}
	if acc.Name != "Ada L" || acc.ID != "42" {
		t.Errorf("account = %+v", acc)
	}
	if opened != "https://link.tidal.com/ABCDE" || prompt.QR != opened || !strings.Contains(prompt.Text, "ABCDE") {
		t.Errorf("opened %q, prompt %+v", opened, prompt)
	}
	if s.sess.Country != "SE" {
		t.Errorf("country = %q", s.sess.Country)
	}
	if h := f.heads["GET /v1/users/42"].Get("Authorization"); h != "Bearer tok" {
		t.Errorf("Authorization = %q", h)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if err != nil || !strings.Contains(string(data), `"refreshToken": "ref"`) {
		t.Errorf("kept %s, %v", data, err)
	}
	// A new source reads the sign-in back.
	again, _ := New(s.dir, nil)
	if again.sess == nil || again.sess.AccessToken != "tok" {
		t.Errorf("reloaded %+v", again.sess)
	}
}

func TestSignInDeclined(t *testing.T) {
	f, s := newFake(t)
	f.json("POST /oauth2/device_authorization", map[string]any{"deviceCode": "dev", "userCode": "X", "expiresIn": 300})
	f.routes["POST /oauth2/token"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"access_denied"}`))
	}
	if _, err := s.SignIn(); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("err = %v", err)
	}
}

// A token about to run out is renewed before the call, and a refused renewal
// signs out.
func TestRefresh(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	s.sess.Expires = time.Now().Unix() + 10
	f.routes["POST /oauth2/token"] = func(w http.ResponseWriter, r *http.Request, form url.Values) {
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "ref" {
			t.Errorf("refresh form = %v", form)
		}
		w.Write([]byte(`{"access_token":"new","expires_in":14400}`))
	}
	f.json("GET /v1/users/42", map[string]any{"id": 42, "username": "ada"})
	acc, err := s.Account()
	if err != nil || acc == nil || acc.Name != "ada" {
		t.Fatalf("account %+v, %v", acc, err)
	}
	if h := f.heads["GET /v1/users/42"].Get("Authorization"); h != "Bearer new" {
		t.Errorf("Authorization = %q", h)
	}
	if s.sess.RefreshToken != "ref" {
		t.Errorf("refresh token = %q", s.sess.RefreshToken)
	}

	// Tidal turns the token down: renewed, and refused.
	f.routes["GET /v1/users/42/favorites/tracks"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"status":401,"subStatus":11003,"userMessage":"expired"}`))
	}
	f.routes["POST /oauth2/token"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid_grant"}`))
	}
	if _, err := s.Liked(0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("err = %v", err)
	}
	if s.sess != nil {
		t.Error("still signed in")
	}
	if acc, err := s.Account(); acc != nil || err != nil {
		t.Errorf("account after sign-out %+v, %v", acc, err)
	}
}

func manifest(v any) string {
	data, _ := json.Marshal(v)
	return base64.StdEncoding.EncodeToString(data)
}

func playback(level, mime, m string) map[string]any {
	return map[string]any{"assetPresentation": "FULL", "audioQuality": level, "manifestMimeType": mime,
		"manifest": m, "trackReplayGain": -7.5, "trackPeakAmplitude": 0.98}
}

// A single unencrypted file plays; segments fall back to the level below,
// and anything encrypted doesn't play.
func TestStream(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	served := map[string]map[string]any{}
	f.routes["GET /v1/tracks/1/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		json.NewEncoder(w).Encode(served[r.URL.Query().Get("audioquality")])
	}
	flac := manifest(map[string]any{"mimeType": "audio/flac", "codecs": "flac", "encryptionType": "NONE", "urls": []string{"https://cdn/a.flac"}})
	dash := base64.StdEncoding.EncodeToString([]byte(`<MPD><Period><AdaptationSet><Representation codecs="flac"><SegmentTemplate initialization="i" media="m$Number$"/></Representation></AdaptationSet></Period></MPD>`))
	served["HI_RES_LOSSLESS"] = playback("HI_RES_LOSSLESS", dashManifest, dash)
	served["LOSSLESS"] = playback("LOSSLESS", btsManifest, flac)
	served["HIGH"] = playback("HIGH", btsManifest, manifest(map[string]any{"mimeType": "audio/mp4", "codecs": "mp4a.40.2", "encryptionType": "NONE", "urls": []string{"https://cdn/a.m4a"}}))

	st, err := s.Stream("1", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != "https://cdn/a.flac" || st.Type != "flac" || st.Quality != "lossless" || st.Gain != -7.5 || st.Peak != 0.98 {
		t.Errorf("lossless = %+v", st)
	}
	st, err = s.Stream("1", "hires")
	if err != nil || st.Type != "flac" {
		t.Errorf("hi-res fell back to %+v, %v", st, err)
	}
	st, err = s.Stream("1", "high")
	if err != nil || st.Type != "m4a" || st.Quality != "high" {
		t.Errorf("high = %+v, %v", st, err)
	}
	if !strings.Contains(strings.Join(f.asked, "\n"), "audioquality=HIGH&countryCode=NO") {
		t.Errorf("asked %v", f.asked)
	}

	served["LOSSLESS"] = playback("LOSSLESS", btsManifest, manifest(map[string]any{"mimeType": "audio/flac", "codecs": "flac", "encryptionType": "OLD_AES", "keyId": "k", "urls": []string{"https://cdn/x"}}))
	if _, err := s.Stream("1", "lossless"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != reasonEncrypted {
		t.Errorf("encrypted: %v", err)
	}
	served["HI_RES_LOSSLESS"] = playback("HI_RES_LOSSLESS", dashManifest, base64.StdEncoding.EncodeToString([]byte(`<MPD><ContentProtection schemeIdUri="urn:uuid:edef8ba9"/></MPD>`)))
	if _, err := s.Stream("1", "hires"); !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("protected DASH: %v", err)
	}
	served["HIGH"]["assetPresentation"] = "PREVIEW"
	if _, err := s.Stream("1", "high"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != reasonPreview {
		t.Errorf("preview: %v", err)
	}

	f.routes["GET /v1/tracks/2/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"status":403,"subStatus":4035,"userMessage":"You need a subscription"}`))
	}
	if _, err := s.Stream("2", "high"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != "You need a subscription" {
		t.Errorf("refused: %v", err)
	}
}

const trackJSON = `{"id":7,"title":"Song","version":"Live","duration":180,"explicit":true,"allowStreaming":true,"streamReady":true,
"artists":[{"id":3,"name":"Band"}],"album":{"id":9,"title":"Record","cover":"aa-bb-cc"}}`

func TestSearchAndLike(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	f.routes["GET /v1/search"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		if r.URL.Query().Get("types") != "TRACKS" || r.URL.Query().Get("query") != "song" {
			t.Errorf("search %v", r.URL.Query())
		}
		w.Write([]byte(`{"tracks":{"items":[` + trackJSON + `],"totalNumberOfItems":3}}`))
	}
	res, err := s.Search("song", music.SearchTracks, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks) != 1 || !res.More {
		t.Fatalf("result %+v", res)
	}
	tr := res.Tracks[0]
	if tr.ID != "7" || tr.Source != SourceID || tr.Name != "Song (Live)" || tr.Duration != 180000 || !tr.Explicit ||
		tr.Artists[0].Name != "Band" || tr.Album.ImageURL != "https://resources.tidal.com/images/aa/bb/cc/640x640.jpg" ||
		tr.URL != "https://tidal.com/browse/track/7" {
		t.Errorf("track %+v", tr)
	}

	f.json("GET /v1/users/42/favorites/ids", map[string]any{"TRACK": []string{"7"}, "ALBUM": []any{9}})
	liked, _ := s.IsLiked([]string{"7", "8"})
	if !liked["7"] || liked["8"] {
		t.Errorf("liked %v", liked)
	}
	f.json("POST /v1/users/42/favorites/tracks", map[string]any{})
	if err := s.Like("8", true); err != nil {
		t.Fatal(err)
	}
	if got := f.forms["POST /v1/users/42/favorites/tracks"].Get("trackIds"); got != "8" {
		t.Errorf("liked %q", got)
	}
	if liked, _ := s.IsLiked([]string{"8"}); !liked["8"] {
		t.Error("like not remembered")
	}
	f.json("DELETE /v1/users/42/favorites/tracks/8", map[string]any{})
	if err := s.Like("8", false); err != nil {
		t.Fatal(err)
	}
	if !s.favorite("ALBUM", "9") {
		t.Error("album 9 not saved")
	}
}

// Edits of a playlist go with its ETag, by where its items are, a video
// counting in Tidal's places but not in the app's.
func TestPlaylistEdits(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	f.routes["GET /v1/playlists/pl"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.Header().Set("ETag", `"e1"`)
		w.Write([]byte(`{"uuid":"pl","title":"Mine","description":"d","creator":{"id":42}}`))
	}
	item := func(id string) string { return `{"type":"track","item":{"id":` + id + `,"title":"t` + id + `"}}` }
	f.routes["GET /v1/playlists/pl/items"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.Write([]byte(`{"items":[` + item("1") + `,{"type":"video","item":{"id":5,"title":"v"}},` + item("2") + `,` + item("3") + `],"totalNumberOfItems":4}`))
	}
	ok := func(w http.ResponseWriter, r *http.Request, _ url.Values) { w.Write([]byte(`{}`)) }
	f.routes["DELETE /v1/playlists/pl/items/2,3"] = ok
	f.routes["POST /v1/playlists/pl/items/0"] = ok
	f.routes["POST /v1/playlists/pl"] = ok
	f.routes["POST /v1/playlists/pl/items"] = ok

	p, err := s.Playlist("pl")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Mine || len(p.Tracks) != 3 {
		t.Errorf("playlist %+v", p)
	}
	if err := s.RemoveFromPlaylist("pl", []string{"2", "3"}); err != nil {
		t.Fatal(err)
	}
	if h := f.heads["DELETE /v1/playlists/pl/items/2,3"].Get("If-None-Match"); h != `"e1"` {
		t.Errorf("If-None-Match = %q", h)
	}
	if err := s.MovePlaylistTrack("pl", 0, 1); err != nil {
		t.Fatal(err)
	}
	if got := f.forms["POST /v1/playlists/pl/items/0"].Get("toIndex"); got != "2" {
		t.Errorf("toIndex = %q", got)
	}
	if err := s.RenamePlaylist("pl", "New"); err != nil {
		t.Fatal(err)
	}
	if form := f.forms["POST /v1/playlists/pl"]; form.Get("title") != "New" || form.Get("description") != "d" {
		t.Errorf("rename %v", form)
	}
	if err := s.AddToPlaylist("pl", []string{"8", "9"}); err != nil {
		t.Fatal(err)
	}
	if form := f.forms["POST /v1/playlists/pl/items"]; form.Get("trackIds") != "8,9" || form.Get("onDupes") != "ADD" {
		t.Errorf("add %v", form)
	}
}

func TestLyrics(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	f.json("GET /v1/tracks/7/lyrics", map[string]any{"lyrics": "la", "subtitles": "[00:01.00] la"})
	l, err := s.Lyrics("7")
	if err != nil || l.LRC != "[00:01.00] la" {
		t.Errorf("lyrics %+v, %v", l, err)
	}
	if _, err := s.Lyrics("8"); !errors.Is(err, music.ErrUnavailable) {
		t.Errorf("missing lyrics: %v", err)
	}
}

func TestHomeAndMix(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	f.routes["GET /v2/home/feed/static"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.Write([]byte(`{"items":[{"title":"For You","items":[{"type":"MIX","data":{"id":"m1","title":"My Mix 1","images":{"MEDIUM":{"url":"https://img/m1.jpg"}}}},{"type":"TRACK","data":` + trackJSON + `}]},{"title":"Empty","items":[]}]}`))
	}
	b, err := s.Home()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sections) != 1 || b.Sections[0].Playlists[0].ID != "mix:m1" || len(b.Sections[0].Tracks) != 1 {
		t.Fatalf("home %+v", b)
	}
	f.routes["GET /v1/pages/mix"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		if r.URL.Query().Get("mixId") != "m1" {
			t.Errorf("mix %v", r.URL.Query())
		}
		w.Write([]byte(`{"title":"My Mix 1","rows":[{"modules":[{"type":"MIX_HEADER","mix":{"id":"m1","title":"My Mix 1"}}]},{"modules":[{"type":"TRACK_LIST","pagedList":{"items":[` + trackJSON + `]}}]}]}`))
	}
	p, err := s.Playlist("mix:m1")
	if err != nil || p.Name != "My Mix 1" || len(p.Tracks) != 1 {
		t.Errorf("mix %+v, %v", p, err)
	}
	next, err := s.StationNext("mix:m1")
	if err != nil || len(next) != 1 {
		t.Errorf("station %v, %v", next, err)
	}
	if next, _ := s.StationNext("mix:m1"); len(next) != 0 {
		t.Errorf("station again %v", next)
	}
}

func TestCan(t *testing.T) {
	_, s := newFake(t)
	if !s.Can("stream") || !s.Can("movePlaylistTrack") || s.Can("shows") || s.Can("suggest") {
		t.Error("can")
	}
	if s.Info().Download || s.Info().Playback != music.PlaybackStream {
		t.Error("info")
	}
	if _, err := s.Liked(0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("signed out: %v", err)
	}
}
