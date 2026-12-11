package app

import (
	"errors"
	"fmt"
	"image"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Each artist's name opens their page: from Now Playing, which closes, and
// from a song's row, which doesn't play the song as the row's click would.
func TestArtistNameOpensTheirPage(t *testing.T) {
	a := newTestApp()
	duet := music.Track{ID: "1", Name: "广寒宫", Artists: []music.Artist{{ID: "11", Name: "甲"}, {ID: "12", Name: "乙"}}, Duration: 200000}
	a.pl.Cue([]music.Track{duet})
	a.pl.SetLyrics(nil)
	a.artists["12"] = &artistData{page: &music.ArtistPage{
		Artist: music.Artist{ID: "12", Name: "乙"},
		Tracks: []music.Track{{ID: "2", Name: "起风了", Artists: []music.Artist{{ID: "13", Name: "丙"}}, Duration: 200000}},
	}}
	tt := ui.NewTester(a.view, 1200, 800)
	a.nowPlaying = true
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// The second of two artists credited.
	if err := tt.Click("乙"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.nowPlaying || a.route != (route{page: pageArtist, src: "fake", id: "12"}) {
		t.Fatalf("after the click: Now Playing open %v, page %+v", a.nowPlaying, a.route)
	}

	tt.Advance(time.Second)
	tt.Frame()
	// Their name, at the start of the line it fills.
	r, ok := tt.Find("丙")
	if !ok {
		t.Fatal("no artist in the row")
	}
	tt.ClickAt(r.X+4, r.Y+r.H/2)
	tt.Frame()
	if a.route != (route{page: pageArtist, src: "fake", id: "13"}) {
		t.Fatalf("a row's artist opened %+v", a.route)
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != duet.ID {
		t.Errorf("a click on a row's artist played %+v", cur)
	}

	// Back goes to the artist before.
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.route.id != "12" {
		t.Errorf("back went to %+v", a.route)
	}
}

// An artist's albums, on their shelf under the songs', each open its page;
// the page comes back as it was.
func TestArtistAlbums(t *testing.T) {
	a := newTestApp()
	a.artists["12"] = &artistData{page: &music.ArtistPage{
		Artist: music.Artist{ID: "12", Name: "乙"},
		Tracks: []music.Track{song("1", "老歌")},
		Albums: []music.Album{{ID: "8", Name: "迷跡波"}},
	}}
	a.open(route{page: pageArtist, id: "12"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if err := tt.Click("迷跡波"); err != nil {
		t.Fatal(err)
	}
	if a.route != (route{page: pageAlbum, src: "fake", id: "8"}) {
		t.Fatalf("the album opened %+v", a.route)
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if _, ok := tt.Find("迷跡波"); !ok {
		t.Error("the albums went on the way back")
	}
}

// Follow follows an artist at once, and asks the source to; a second click
// waits for the first, and a follow the source refuses goes back.
func TestFollowArtist(t *testing.T) {
	asked := make(chan bool, 4)
	var answer error
	a := newTestApp()
	ch := posts(a)
	fake(a).follow = func(id string, on bool) error { asked <- on; return answer }
	a.account = &music.Account{ID: "1"}
	a.artists["12"] = &artistData{page: &music.ArtistPage{Artist: music.Artist{ID: "12", Name: "乙"}}}
	a.open(route{page: pageArtist, id: "12"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if err := tt.Click("Follow"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	artist := &a.artists["12"].page.Artist
	if !artist.Following || !wait(t, asked, "the follow") {
		t.Fatal("not followed")
	}
	if err := tt.Click("Following"); err != nil {
		t.Fatal(err)
	}
	if len(asked) > 0 || !artist.Following {
		t.Error("unfollowed before the follow landed")
	}
	runPost(t, ch)
	tt.Frame()

	answer = errors.New("offline")
	if err := tt.Click("Following"); err != nil {
		t.Fatal(err)
	}
	if artist.Following || wait(t, asked, "the unfollow") {
		t.Fatal("not unfollowed at once")
	}
	runPost(t, ch)
	if !artist.Following {
		t.Error("an unfollow the source refused stayed")
	}
}

// Now Playing's artists scroll as a ticker tape when they don't fit, and the
// one scrolled into view opens their page where it shows.
func TestNowPlayingArtistTapeLinks(t *testing.T) {
	a := newTestApp()
	var crowd []music.Artist
	for i := range 12 {
		crowd = append(crowd, music.Artist{ID: fmt.Sprint(20 + i), Name: fmt.Sprintf("Artist Number %d", i)})
	}
	last := crowd[len(crowd)-1]
	a.pl.Cue([]music.Track{{ID: "1", Name: "合唱", Artists: crowd, Duration: 200000}})
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	before, ok := tt.Find(last.Name)
	if !ok {
		t.Fatal("no last artist")
	}
	// The tape waits a second, then scrolls to its end over three.
	for range 40 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	r, ok := tt.Find(last.Name)
	if !ok || r.X >= before.X-1 {
		t.Fatalf("the artists didn't scroll: %v, then %v", before, r)
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if a.route != (route{page: pageArtist, src: "fake", id: last.ID}) {
		t.Errorf("a click on the scrolled artist opened %+v", a.route)
	}
}

// The "…" in an artist's band shares the link to their page and unfollows
// them; an artist with no link offers none to copy.
func TestArtistMenu(t *testing.T) {
	var copied string
	real := copyText
	copyText = func(s string) error { copied = s; return nil }
	defer func() { copyText = real }()

	asked := make(chan bool, 4)
	a := newTestApp()
	fake(a).follow = func(id string, on bool) error { asked <- on; return nil }
	a.account = &music.Account{ID: "1"}
	a.artists["12"] = &artistData{page: &music.ArtistPage{Artist: music.Artist{ID: "12", Name: "乙", URL: "https://example.com/artist/12", Following: true}}}
	a.artists["13"] = &artistData{page: &music.ArtistPage{Artist: music.Artist{ID: "13", Name: "丙"}}}
	a.open(route{page: pageArtist, id: "12"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()

	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Share", "Copy Link"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Frame()
	if copied != "https://example.com/artist/12" {
		t.Errorf("copied %q", copied)
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Unfollow"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Frame()
	if a.artists["12"].page.Artist.Following || wait(t, asked, "the unfollow") {
		t.Error("not unfollowed")
	}

	a.open(route{page: pageArtist, id: "13"})
	tt.Frame()
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Share", "Copy Link"); err == nil {
		t.Error("offered the link of an artist with none")
	}
}

// With MM_FRAMES set, saves an artist's page headed by a wide picture of
// them, in a narrow window and a wide one, which take it 16:7 and 18:7.
func TestArtistBannerFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, w := range []int{900, 1400} {
		for _, dark := range []bool{false, true} {
			a := catalogApp()
			ar := &a.artists["7"].page.Artist
			ar.Banner, ar.URL = "banner://7", "https://example.com/artist/7"
			img := image.NewRGBA(image.Rect(0, 0, 1600, 622))
			for y := range 622 {
				c := ui.RGB(40, 90, 160).Mix(ui.RGB(230, 140, 60), float32(y)/622)
				for x := range 1600 {
					i := img.PixOffset(x, y)
					img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
				}
			}
			a.art.art[sized(ar.Banner, 1600)] = &artwork{bmp: ui.NewBitmap(img)}
			a.open(route{page: pageArtist, id: "7"})
			tt := ui.NewTester(a.view, w, 800)
			tt.SetDark(dark)
			settled(tt)
			name := fmt.Sprintf("artist-banner-%d", w)
			if dark {
				name += "-dark"
			}
			saveFrame(t, dir, name+".png", tt.Image())
		}
	}
}
