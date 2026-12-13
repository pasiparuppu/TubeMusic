package soundcloud

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bitchord/internal/music"
)

const captchaURL = "https://geo.captcha-delivery.com/captcha/?initialCid=x&cid=y&t=fe"

// botCheck answers search/tracks with the bot check's 403 until the request
// carries the datadome cookie pass, both as the cookie and in the header the
// check's script adds.
func botCheck(f *fake, pass, ddb string) {
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/search/tracks" {
			return false
		}
		c, _ := r.Cookie("datadome")
		if c != nil && c.Value == pass && r.Header.Get("X-Datadome-Clientid") == pass {
			w.Header().Add("X-Set-Cookie", "datadome=renewed; Max-Age=31536000; Domain=.soundcloud.com; Path=/")
			fmt.Fprint(w, `{"collection":[]}`)
			return true
		}
		w.Header().Set("X-DataDome", "protected")
		if ddb != "" {
			w.Header().Set("X-DD-B", ddb)
		}
		w.Header().Add("Set-Cookie", "datadome=refused; Path=/")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"url":%q}`, captchaURL)
		return true
	}
}

func TestTheBotCheckIsSolvedByTheListener(t *testing.T) {
	f := newFake(t)
	botCheck(f, "solved", "")
	var shown []string
	s := newSource(t, f, func(u, of string, until []string) (string, error) {
		shown = append([]string{u, of}, until...)
		return "datadome=solved; other=1", nil
	})
	s.c.setSession("oauth_token=tok; oauth_refresh_token=r; datadome=old")
	if _, err := s.Search("song", music.SearchTracks, 0); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 3 || shown[0] != captchaURL || shown[1] != siteBase || shown[2] != "datadome" {
		t.Errorf("showed %v", shown)
	}
	// The cookie renewed on the answer is kept, with the rest of the jar.
	jar := s.c.session()
	if cookieValue(jar, "datadome") != "renewed" || cookieValue(jar, "oauth_refresh_token") != "r" {
		t.Errorf("jar %q", jar)
	}
	data, _ := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if !strings.Contains(string(data), "datadome=renewed") {
		t.Errorf("not kept: %s", data)
	}
	if f.siteHits != 1 {
		t.Errorf("read the site %d times for the client_id", f.siteHits)
	}
}

func TestTheBotCheckUnsolved(t *testing.T) {
	f := newFake(t)
	botCheck(f, "solved", "")
	s := newSource(t, f, nil)
	_, err := s.Search("song", music.SearchTracks, 0)
	if !errors.Is(err, music.ErrSignIn) || music.Reason(err) == "" {
		t.Errorf("without a window: %v", err)
	}

	s = newSource(t, f, func(string, string, []string) (string, error) { return "", errors.New("closed") })
	if _, err := s.Search("song", music.SearchTracks, 0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("window closed: %v", err)
	}
}

func TestABlockIsNotAChallenge(t *testing.T) {
	f := newFake(t)
	botCheck(f, "solved", "258") // low byte 2
	asked := false
	s := newSource(t, f, func(string, string, []string) (string, error) {
		asked = true
		return "datadome=solved", nil
	})
	if _, err := s.Search("song", music.SearchTracks, 0); err != errBlocked {
		t.Errorf("got %v", err)
	}
	if asked {
		t.Error("showed a captcha for a block")
	}
	if s.c.datadome() == "refused" {
		t.Error("kept the cookie of a refusal")
	}
}

func TestABotCheckOnATrackIsNotItGone(t *testing.T) {
	f := newFake(t)
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/tracks/1" {
			return false
		}
		w.Header().Set("X-DataDome", "protected")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"url":%q}`, captchaURL)
		return true
	}
	s := newSource(t, f, nil)
	_, err := s.Stream("1", "high")
	if !errors.Is(err, music.ErrSignIn) || strings.Contains(music.Reason(err), "anymore") {
		t.Errorf("got %v", err)
	}
}

func jwt(exp time.Time) string {
	claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return "eyJhbGciOiJIUzI1NiJ9." + claims + ".sig"
}

func TestTheTokenIsRenewedAhead(t *testing.T) {
	f := newFake(t)
	old, fresh := jwt(time.Now().Add(time.Minute)), jwt(time.Now().Add(24*time.Hour))
	var auth []string
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/n/api/refresh-token":
			if c, _ := r.Cookie("oauth_refresh_token"); c == nil || c.Value != "r" {
				w.WriteHeader(http.StatusUnauthorized)
				return true
			}
			w.Header().Add("Set-Cookie", "oauth_token="+fresh+"; Domain=.soundcloud.com; Path=/")
			return true
		case "/api/search/tracks":
			auth = append(auth, r.Header.Get("Authorization"))
		}
		return false
	}
	s := newSource(t, f, nil)
	s.c.setSession("oauth_token=" + old + "; oauth_refresh_token=r")
	if _, err := s.Search("song", music.SearchTracks, 0); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 1 || auth[0] != "OAuth "+fresh {
		t.Errorf("called with %v", auth)
	}
	data, _ := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if !strings.Contains(string(data), fresh) {
		t.Error("renewed token not kept")
	}
}

func TestARefusedTokenIsRenewedNotTheClientID(t *testing.T) {
	f := newFake(t)
	var tried []string
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/n/api/refresh-token":
			tried = append(tried, "site")
			w.WriteHeader(http.StatusInternalServerError)
			return true
		case "/api/-/refresh-token":
			tried = append(tried, "api")
			w.Header().Add("Set-Cookie", "oauth_token=new; Path=/")
			return true
		case "/api/search/tracks":
			if r.Header.Get("Authorization") != "OAuth new" {
				w.WriteHeader(http.StatusUnauthorized)
				return true
			}
		}
		return false
	}
	s := newSource(t, f, nil)
	s.c.clientID, s.c.readAt = goodID, time.Now().Add(-time.Hour)
	s.c.setSession("oauth_token=old; oauth_refresh_token=r")
	if _, err := s.Search("song", music.SearchTracks, 0); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(tried) != "[site api]" {
		t.Errorf("renewed through %v", tried)
	}
	if f.siteHits != 0 {
		t.Error("read the client_id again for a refused token")
	}

	// One that can't be renewed is signed out of.
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/api/search/tracks" {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return strings.Contains(r.URL.Path, "refresh-token")
	}
	if _, err := s.Search("song", music.SearchTracks, 0); !errors.Is(err, music.ErrSignIn) {
		t.Errorf("got %v", err)
	}
}

func TestSlowDownAndServerErrorsAreTriedAgain(t *testing.T) {
	f := newFake(t)
	n := 0
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/search/tracks" {
			return false
		}
		n++
		switch n {
		case 1:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		case 2:
			w.WriteHeader(http.StatusBadGateway)
			return true
		}
		return false
	}
	s := newSource(t, f, nil)
	var waits []time.Duration
	s.c.sleep = func(d time.Duration) { waits = append(waits, d) }
	if _, err := s.Search("song", music.SearchTracks, 0); err != nil {
		t.Fatal(err)
	}
	if n != 3 || len(waits) != 2 || waits[0] != time.Second {
		t.Errorf("%d tries, waited %v", n, waits)
	}
}

func TestTheSessionGoesNowhereElse(t *testing.T) {
	c := newClient(t.TempDir())
	for u, ok := range map[string]bool{
		"https://api-v2.soundcloud.com/me":               true,
		"https://graph.soundcloud.com/graphql":           true,
		"https://i1.sndcdn.com/x":                        true,
		"https://evilsoundcloud.com/next":                false,
		"https://api-v2.soundcloud.com.example.net/next": false,
		"http://api-v2.soundcloud.com/me":                false,
	} {
		if _, err := c.url(u, nil, goodID); (err == nil) != ok {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestQualityPicksAACAndSaysWhatItGot(t *testing.T) {
	opts := []option{
		{url: "p", progressive: true, typ: "mp3", kbps: 128},
		{url: "h", typ: "mp3", kbps: 128},
		{url: "a160", typ: "m4a", kbps: 160},
		{url: "a256", typ: "m4a", kbps: 256},
	}
	for quality, want := range map[string]string{"standard": "a160", "high": "a256", "lossless": "a256"} {
		o := append([]option(nil), opts...)
		rank(o, quality)
		if o[0].url != want {
			t.Errorf("%s: %s", quality, o[0].url)
		}
	}
	o := append([]option(nil), opts[:2]...)
	rank(o, "high")
	if o[0].url != "p" {
		t.Errorf("mp3: %s", o[0].url)
	}

	f := newFake(t)
	s := newSource(t, f, nil)
	st, err := s.Stream("4", "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if st.Quality != "standard" || st.BitRate != 160000 || st.Type != "m4a" {
		t.Errorf("stream %+v", st)
	}
}

func TestMovingSkipsWhatThePageLeavesOut(t *testing.T) {
	f := newFake(t)
	f.playlist = []int64{1, 99, 2, 3}
	s := newSource(t, f, nil)
	s.c.setSession("oauth_token=tok")
	s.me = "99"
	p, err := s.Playlist("10")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Tracks) != 3 {
		t.Fatalf("shows %d tracks", len(p.Tracks))
	}
	// The third shown, 3, to the top; 99, taken down, stays where it was.
	if err := s.MovePlaylistTrack("10", 2, 0); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(f.playlist); got != "[3 1 99 2]" {
		t.Errorf("playlist now %s", got)
	}
	if err := s.MovePlaylistTrack("10", 0, 2); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(f.playlist); got != "[1 99 2 3]" {
		t.Errorf("playlist now %s", got)
	}
}

func TestIsLikedReadsEveryPage(t *testing.T) {
	f := newFake(t)
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/me/track_likes/ids" {
			return false
		}
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprintf(w, `{"collection":[1,2],"next_href":"%s/api/me/track_likes/ids?cursor=2&limit=200"}`, f.srv.URL)
		} else {
			fmt.Fprint(w, `{"collection":[5]}`)
		}
		return true
	}
	s := newSource(t, f, nil)
	s.c.setSession("oauth_token=tok")
	liked, err := s.IsLiked([]string{"1", "5", "6"})
	if err != nil || !liked["1"] || !liked["5"] || liked["6"] {
		t.Errorf("%v %v", liked, err)
	}
}

func TestRelayRenewsLapsedPieces(t *testing.T) {
	f := newFake(t)
	lapsedOnce := true
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/media/seg1.m4s" && lapsedOnce {
			lapsedOnce = false
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	}
	s := newSource(t, f, nil)
	st, err := s.Stream("4", "high")
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(st.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || string(b) != "INITONETWO" {
		t.Errorf("relayed %q %v", b, err)
	}
	if lapsedOnce {
		t.Error("the lapsed piece wasn't asked for")
	}
}

func TestComments(t *testing.T) {
	f := newFake(t)
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/tracks/1/comments":
			if r.Method == "POST" {
				r.ParseForm()
				fmt.Fprintf(w, `{"id":9,"body":%q,"created_at":"2024-05-01T10:00:00Z","user":{"id":99,"username":"Me"}}`, r.PostForm.Get("body"))
				return true
			}
			fmt.Fprint(w, `{"collection":[{"kind":"comment","id":8,"body":"nice","created_at":"2024-05-01T10:00:00Z","user":{"id":7,"username":"Artist"}}]}`)
			return true
		case "/graphql":
			fmt.Fprint(w, `{"data":{"user":[{"targetUrn":"soundcloud:comments:8","userInteraction":"sc:interactiontypevalue:like","interactionCounts":[{"count":3,"interactionTypeValueUrn":"sc:interactiontypevalue:like"}]}]}}`)
			return true
		}
		return false
	}
	s := newSource(t, f, nil)
	page, err := s.Comments("1", 0)
	if err != nil || len(page.Comments) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	c := page.Comments[0]
	if c.Text != "nice" || c.Author != "Artist" || c.Likes != 3 || !c.Liked || c.Time == 0 {
		t.Errorf("comment %+v", c)
	}
	s.c.setSession("oauth_token=tok")
	s.me = "99"
	made, err := s.PostComment("1", " hello ")
	if err != nil || made.Text != "hello" {
		t.Errorf("posted %+v %v", made, err)
	}
	if err := s.LikeComment("1", "8", true); err != nil {
		t.Error(err)
	}
}

func TestTrackAlbumLinksToItsSet(t *testing.T) {
	f := newFake(t)
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/tracks/7":
			fmt.Fprint(w, `{"kind":"track","id":7,"title":"Song","user":{"id":7,"username":"A"},"publisher_metadata":{"album_title":"The Mix"}}`)
		case "/api/tracks/7/albums":
			fmt.Fprint(w, `{"collection":[{"kind":"playlist","id":11,"title":"Other","user":{"id":5}},{"kind":"playlist","id":10,"title":"the  mix","user":{"id":5}}]}`)
		default:
			return false
		}
		return true
	}
	s := newSource(t, f, nil)
	var tr object
	if err := s.c.get("tracks/7", nil, &tr); err != nil {
		t.Fatal(err)
	}
	track, _ := toTrack(&tr)
	if track.Album.ID != "track:7" {
		t.Fatalf("album %+v", track.Album)
	}
	page, err := s.Album(track.Album.ID)
	if err != nil || page.Album.ID != "10" {
		t.Errorf("%+v %v", page, err)
	}
}
