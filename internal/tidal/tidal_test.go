package tidal

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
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
	bodies map[string]string
	heads  map[string]http.Header
	url    string
}

func newFake(t *testing.T) (*fake, *Source) {
	f := &fake{t: t, routes: map[string]func(http.ResponseWriter, *http.Request, url.Values){},
		forms: map[string]url.Values{}, bodies: map[string]string{}, heads: map[string]http.Header{}}
	srv := httptest.NewServer(f)
	f.url = srv.URL
	t.Cleanup(srv.Close)
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.v1, s.v2, s.open, s.auth = srv.URL+"/v1", srv.URL+"/v2", srv.URL+"/open", srv.URL+"/oauth2"
	s.poll, s.pollFloor, s.slowing, s.settle = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	return f, s
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	form := url.Values{}
	var body []byte
	if r.Method != http.MethodGet {
		body, _ = io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		form, _ = url.ParseQuery(string(body))
		if len(r.PostForm) > 0 {
			form = r.PostForm
		}
	}
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.asked = append(f.asked, key+"?"+r.URL.RawQuery)
	f.forms[key] = form
	f.bodies[key] = string(body)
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
	f.json("GET /v1/users/42", map[string]any{"id": 42, "username": "ada@example.com"})
	acc, err := s.Account()
	if err != nil || acc == nil || acc.Name != "Tidal" {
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

func bts(v any) string {
	data, _ := json.Marshal(v)
	return base64.StdEncoding.EncodeToString(data)
}

func playback(level, mime, m string) map[string]any {
	return map[string]any{"assetPresentation": "FULL", "audioQuality": level, "manifestMimeType": mime,
		"manifest": m, "trackReplayGain": -7.5, "trackPeakAmplitude": 0.98}
}

// A single unencrypted file plays; what can't be played here, encrypted
// included, falls back to the level below; only a track encrypted at every
// level says so.
func TestStream(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	served := map[string]map[string]any{}
	f.routes["GET /v1/tracks/1/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		json.NewEncoder(w).Encode(served[r.URL.Query().Get("audioquality")])
	}
	flac := bts(map[string]any{"mimeType": "audio/flac", "codecs": "flac", "encryptionType": "NONE", "urls": []string{"https://cdn/a.flac"}})
	aac := bts(map[string]any{"mimeType": "audio/mp4", "codecs": "mp4a.40.2", "encryptionType": "NONE", "urls": []string{"https://cdn/a.m4a"}})
	locked := bts(map[string]any{"mimeType": "audio/flac", "codecs": "flac", "encryptionType": "OLD_AES", "keyId": "k", "urls": []string{"https://cdn/x"}})
	protected := base64.StdEncoding.EncodeToString([]byte(`<MPD><Period><AdaptationSet><ContentProtection schemeIdUri="urn:uuid:edef8ba9"/></AdaptationSet></Period></MPD>`))
	atmos := bts(map[string]any{"mimeType": "audio/mp4", "codecs": "eac3", "urls": []string{"https://cdn/x"}})
	served["HI_RES_LOSSLESS"] = playback("HI_RES_LOSSLESS", dashManifest, protected)
	served["LOSSLESS"] = playback("LOSSLESS", btsManifest, flac)
	served["HIGH"] = playback("HIGH", btsManifest, aac)
	served["LOW"] = playback("LOW", btsManifest, atmos)

	st, err := s.Stream("1", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != "https://cdn/a.flac" || st.Type != "flac" || st.Quality != "lossless" || st.Gain != -7.5 || st.Peak != 0.98 {
		t.Errorf("lossless = %+v", st)
	}
	if st, err = s.Stream("1", "hires"); err != nil || st.Type != "flac" {
		t.Errorf("protected hi-res fell back to %+v, %v", st, err)
	}
	if st, err = s.Stream("1", "high"); err != nil || st.Type != "m4a" || st.Quality != "high" {
		t.Errorf("high = %+v, %v", st, err)
	}
	if !strings.Contains(strings.Join(f.asked, "\n"), "audioquality=HIGH&countryCode=NO") {
		t.Errorf("asked %v", f.asked)
	}

	served["LOSSLESS"] = playback("LOSSLESS", btsManifest, locked)
	if st, err = s.Stream("1", "lossless"); err != nil || st.Type != "m4a" {
		t.Errorf("encrypted lossless fell back to %+v, %v", st, err)
	}
	served["HIGH"] = playback("HIGH", btsManifest, locked)
	if _, err := s.Stream("1", "lossless"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != reasonNoFormat {
		t.Errorf("nothing playable: %v", err)
	}
	served["LOW"] = playback("LOW", btsManifest, locked)
	if _, err := s.Stream("1", "hires"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != reasonEncrypted {
		t.Errorf("encrypted at every level: %v", err)
	}
	served["LOW"]["assetPresentation"] = "PREVIEW"
	if _, err := s.Stream("1", "standard"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != reasonPreview {
		t.Errorf("preview: %v", err)
	}

	f.routes["GET /v1/tracks/2/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"status":403,"subStatus":4035,"userMessage":"You need a subscription"}`))
	}
	if _, err := s.Stream("2", "high"); !errors.Is(err, music.ErrUnavailable) || music.Reason(err) != "You need a subscription" {
		t.Errorf("refused: %v", err)
	}
	f.routes["GET /v1/tracks/3/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	if _, err := s.Stream("3", "high"); err == nil || errors.Is(err, music.ErrUnavailable) {
		t.Errorf("busy: %v", err)
	}
}

func mpdOf(base, token string) string {
	return base64.StdEncoding.EncodeToString([]byte(`<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" mediaPresentationDuration="PT10S"><Period><AdaptationSet mimeType="audio/mp4">
<Representation id="FLAC,96000,24" codecs="flac" bandwidth="4000">
<SegmentTemplate timescale="96000" initialization="` + base + `/seg/0.mp4?token=` + token + `" media="` + base + `/seg/$Number$.mp4?token=` + token + `" startNumber="1">
<SegmentTimeline><S d="384000" r="1"/><S d="192000"/></SegmentTimeline></SegmentTemplate>
</Representation></AdaptationSet></Period></MPD>`))
}

// A hi-res track Tidal sends in segments plays as one file, served on this
// computer, asking Tidal again when a segment's address runs out.
func TestStreamSegments(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	infos := 0
	f.routes["GET /v1/tracks/5/playbackinfopostpaywall"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		if q := r.URL.Query().Get("audioquality"); q != "HI_RES_LOSSLESS" {
			t.Errorf("asked for %s", q)
		}
		token := "old"
		if infos++; infos > 1 {
			token = "new"
		}
		json.NewEncoder(w).Encode(map[string]any{"assetPresentation": "FULL", "audioQuality": "HI_RES_LOSSLESS",
			"manifestMimeType": dashManifest, "manifest": mpdOf(f.url, token), "bitDepth": 24, "sampleRate": 96000})
	}
	for _, n := range []string{"0", "1", "2", "3"} {
		f.routes["GET /seg/"+n+".mp4"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
			token := r.URL.Query().Get("token")
			if n == "2" && token == "old" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("a segment was sent the token")
			}
			w.Write([]byte("[" + n + "]"))
		}
	}
	st, err := s.Stream("5", "hires")
	if err != nil {
		t.Fatal(err)
	}
	if st.Type != "m4a" || st.Quality != "lossless" || !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("stream %+v", st)
	}
	res, err := http.Get(st.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "[0][1][2][3]" || infos != 2 {
		t.Errorf("served %q after %d asks", body, infos)
	}
	if res, err := http.Get(strings.TrimSuffix(st.URL, ".m4a") + "x.m4a"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("a guessed address answered %v, %v", res, err)
	}
}

func TestReadMPD(t *testing.T) {
	m, err := readMPD([]byte(`<MPD mediaPresentationDuration="PT1M"><BaseURL>https://cdn.example/a/</BaseURL><Period>
<AdaptationSet codecs="mp4a.40.2"><Representation id="r1" bandwidth="320000">
<SegmentTemplate timescale="10" initialization="$RepresentationID$/init.mp4" media="$RepresentationID$/$Number%03d$-$Time$.mp4" startNumber="0">
<SegmentTimeline><S t="0" d="200" r="-1"/></SegmentTimeline></SegmentTemplate></Representation></AdaptationSet></Period></MPD>`))
	if err != nil {
		t.Fatal(err)
	}
	if m.codec != "mp4a.40.2" || m.init != "https://cdn.example/a/r1/init.mp4" || len(m.media) != 3 ||
		m.media[2] != "https://cdn.example/a/r1/002-400.mp4" {
		t.Errorf("read %+v", m)
	}
	if secs, ok := isoSeconds("PT3M25.5S"); !ok || secs != 205.5 {
		t.Errorf("PT3M25.5S = %v", secs)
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

// fakePlaylist is a playlist of Tidal's, whose rows the newer API changes,
// dropping the first move it's sent.
type fakePlaylist struct {
	rows    []entry // a video's track is "v"
	patches int
}

func (p *fakePlaylist) items(w http.ResponseWriter, r *http.Request, _ url.Values) {
	var items []string
	for _, e := range p.rows {
		if e.track == "v" {
			items = append(items, `{"type":"video","item":{"id":99,"title":"v","itemUuid":"`+e.uuid+`"}}`)
		} else {
			items = append(items, `{"type":"track","item":{"id":`+e.track+`,"title":"t","itemUuid":"`+e.uuid+`"}}`)
		}
	}
	w.Write([]byte(`{"items":[` + strings.Join(items, ",") + `],"totalNumberOfItems":` + strconv.Itoa(len(items)) + `}`))
}

type rowsBody struct {
	Data []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Meta struct {
			ItemID string `json:"itemId"`
		} `json:"meta"`
	} `json:"data"`
	Meta struct {
		PositionBefore string `json:"positionBefore"`
	} `json:"meta"`
}

func (p *fakePlaylist) change(w http.ResponseWriter, r *http.Request, _ url.Values) {
	var b rowsBody
	if r.Header.Get("Content-Type") != "application/vnd.api+json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	body, _ := io.ReadAll(r.Body)
	json.Unmarshal(body, &b)
	switch r.Method {
	case http.MethodDelete:
		for _, d := range b.Data {
			p.rows = slices.DeleteFunc(p.rows, func(e entry) bool { return e.uuid == d.Meta.ItemID })
		}
	case http.MethodPatch:
		if p.patches++; p.patches == 1 {
			break // dropped
		}
		i := slices.IndexFunc(p.rows, func(e entry) bool { return e.uuid == b.Data[0].Meta.ItemID })
		moved := p.rows[i]
		p.rows = slices.Delete(p.rows, i, i+1)
		at := len(p.rows)
		if b.Meta.PositionBefore != "" {
			at = slices.IndexFunc(p.rows, func(e entry) bool { return e.uuid == b.Meta.PositionBefore })
		}
		p.rows = slices.Insert(p.rows, at, moved)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *fakePlaylist) order() string {
	var out []string
	for _, e := range p.rows {
		out = append(out, e.uuid)
	}
	return strings.Join(out, " ")
}

// Rows are removed and moved by their own IDs, as the app shows them, a
// video counting in Tidal's rows but not the app's; a move Tidal dropped is
// made again; and an edit refused for an old ETag is tried again.
func TestPlaylistEdits(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	pl := &fakePlaylist{rows: []entry{{"1", "u1"}, {"v", "u5"}, {"2", "u2"}, {"3", "u3"}, {"4", "u4"}}}
	tags := 0
	f.routes["GET /v1/playlists/pl"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		tags++
		w.Header().Set("ETag", `"e`+strconv.Itoa(tags)+`"`)
		w.Write([]byte(`{"uuid":"pl","title":"Mine","description":"d","creator":{"id":42}}`))
	}
	f.routes["GET /v1/playlists/pl/items"] = pl.items
	f.routes["DELETE /open/playlists/pl/relationships/items"] = pl.change
	f.routes["PATCH /open/playlists/pl/relationships/items"] = pl.change

	p, err := s.Playlist("pl")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Mine || len(p.Tracks) != 4 {
		t.Errorf("playlist %+v", p)
	}
	if err := s.RemoveFromPlaylist("pl", []string{"2"}); err != nil {
		t.Fatal(err)
	}
	if got := pl.order(); got != "u1 u5 u3 u4" {
		t.Errorf("after removing: %s", got)
	}
	// Shown: 1 3 4. Moving 1 to the end goes after 4, dropped once.
	if err := s.MovePlaylistTrack("pl", 0, 2); err != nil {
		t.Fatal(err)
	}
	if got := pl.order(); got != "u5 u3 u4 u1" || pl.patches != 2 {
		t.Errorf("after moving to the end: %s, %d patches", got, pl.patches)
	}
	// Shown: 3 4 1. Moving 1 first goes before 3, the video staying ahead.
	if err := s.MovePlaylistTrack("pl", 2, 0); err != nil {
		t.Fatal(err)
	}
	var b rowsBody
	json.Unmarshal([]byte(f.bodies["PATCH /open/playlists/pl/relationships/items"]), &b)
	if b.Meta.PositionBefore != "u3" || b.Data[0].Meta.ItemID != "u1" || b.Data[0].Type != "tracks" {
		t.Errorf("patch %s", f.bodies["PATCH /open/playlists/pl/relationships/items"])
	}
	if got := pl.order(); got != "u5 u1 u3 u4" {
		t.Errorf("after moving first: %s", got)
	}

	renames := 0
	f.routes["POST /v1/playlists/pl"] = func(w http.ResponseWriter, r *http.Request, form url.Values) {
		if renames++; renames == 1 {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if r.Header.Get("If-None-Match") == "" || form.Get("title") != "New" || form.Get("description") != "d" {
			t.Errorf("rename %v %v", r.Header, form)
		}
	}
	if err := s.RenamePlaylist("pl", "New"); err != nil || renames != 2 {
		t.Errorf("rename: %v after %d", err, renames)
	}
	f.routes["POST /v1/playlists/pl/items"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {}
	if err := s.AddToPlaylist("pl", []string{"8", "9"}); err != nil {
		t.Fatal(err)
	}
	if form := f.forms["POST /v1/playlists/pl/items"]; form.Get("trackIds") != "8,9" || form.Get("onDupes") != "ADD" {
		t.Errorf("add %v", form)
	}
}

// A listing goes on to its total even when Tidal answers a page short.
func TestAllPages(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	pages := 0
	f.routes["GET /v1/users/42/favorites/artists"] = func(w http.ResponseWriter, r *http.Request, _ url.Values) {
		pages++
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var items []string
		for i := range 90 {
			items = append(items, `{"item":{"id":`+strconv.Itoa(offset+i+1)+`,"name":"a"}}`)
		}
		w.Write([]byte(`{"items":[` + strings.Join(items, ",") + `],"totalNumberOfItems":250}`))
	}
	b, err := s.Browse(followedPage)
	if err != nil {
		t.Fatal(err)
	}
	if pages != 3 || len(b.Sections[0].Artists) != 270 || !b.Sections[0].Artists[0].Following {
		t.Errorf("read %d pages, %d artists", pages, len(b.Sections[0].Artists))
	}
}

// The account is named as the listener's profile names them, or else their
// profile name, never by their username, which is their email.
func TestAccountName(t *testing.T) {
	f, s := newFake(t)
	signedIn(s)
	f.json("GET /v1/users/42", map[string]any{"id": 42, "username": "ada@example.com", "profileName": "Ada"})
	if acc, err := s.Account(); err != nil || acc.Name != "Ada" {
		t.Errorf("account %+v, %v", acc, err)
	}
	f.json("GET /v2/profiles/42", map[string]any{"name": "Ada Lovelace", "picture": "aa-bb"})
	if acc, err := s.Account(); err != nil || acc.Name != "Ada Lovelace" || acc.ImageURL != "https://resources.tidal.com/images/aa/bb/210x210.jpg" {
		t.Errorf("account %+v, %v", acc, err)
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
	if v := f.heads["GET /v2/home/feed/static"].Get("x-tidal-client-version"); v != clientVersion {
		t.Errorf("x-tidal-client-version = %q", v)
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
