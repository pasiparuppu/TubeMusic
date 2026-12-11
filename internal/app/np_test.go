package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

// noLyrics is what Now Playing's lyrics say of a song without any.
const noLyrics = "No lyrics. Enjoy the music."

// coverApp is Now Playing showing the second of three songs, and where its
// cover is.
func coverApp(t *testing.T) (*app, *ui.Tester, ui.Rect) {
	t.Helper()
	a := newTestApp()
	a.pl.Cue([]music.Track{{ID: "1", Name: "一"}, {ID: "2", Name: "二"}, {ID: "3", Name: "三"}})
	a.pl.Next()
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 860, 560)
	settled(tt)
	r, ok := tt.Find("Album Cover")
	if !ok {
		t.Fatal("no cover")
	}
	return a, tt, r
}

// Previous plays the song before, however far this one has played: a few
// seconds in, it went back to this one's start, and took a second click.
func TestPrevGoesBackASong(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "一"), song("2", "二")})
	a.pl.SetLyrics(nil)
	a.pl.Hold(30 * time.Second)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if err := tt.Click("Previous"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if id := a.pl.Current().ID; id != "2" {
		t.Errorf("playing %s, want the one before, 2", id)
	}
}

// Now Playing holds still as the quality's badge goes, while the next song
// loads, and comes back: the row of times grew with it, moving the column.
func TestNowPlayingHoldsStillWithoutBadge(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "一")})
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	var at []float32
	for _, st := range []*music.Stream{{Quality: "lossless"}, nil} {
		a.pl.SetStream(st)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		r, ok := tt.Find("Album Cover")
		if !ok {
			t.Fatal("no cover")
		}
		at = append(at, r.Y)
	}
	if at[0] != at[1] {
		t.Errorf("the cover moved from %v to %v as the badge went", at[0], at[1])
	}
}

// The close button at the top right closes Now Playing, and the page shows
// again.
func TestCloseButtonClosesNowPlaying(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "宝船", "DOUDOU")})
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if a.nowPlaying || tt.HasText(noLyrics) {
		t.Errorf("still open after Close: %v", a.nowPlaying)
	}
}

// The line sung sits in the middle of the lyrics, as the full screen's
// LyricsView has it (CurrentLineAlignment Center): in a window taller than
// wide the lyrics started level with the cover, which sits ever lower in the
// middle of its column, leaving the lines before cut off.
func TestLyricsFillATallWindow(t *testing.T) {
	var lines []lyrics.Line
	for i := range 30 {
		at := time.Duration(i) * 5 * time.Second
		lines = append(lines, lyrics.Line{At: at, End: at + 5*time.Second, Text: fmt.Sprintf("第%02d句", i)})
	}
	for _, size := range [][2]int{{1200, 800}, {880, 1330}} {
		a := newTestApp()
		a.pl.Cue([]music.Track{song("1", "改变", "与非门")})
		a.pl.SetLyrics(lines)
		a.pl.Hold(77 * time.Second) // 第15句
		a.nowPlaying = true
		w, h := size[0], size[1]
		tt := ui.NewTester(a.view, w, h)
		settled(tt)
		settled(tt)
		lit, ok := tt.Find("第15句")
		if !ok {
			t.Fatalf("%dx%d: the line sung isn't shown", w, h)
		}
		// The lyrics run from 8 under the top to 8 over the foot.
		mid := lit.Y + lit.H/2
		if want := float32(h) / 2; mid < want-60 || mid > want+60 {
			t.Errorf("%dx%d: the line sung is at %v, want about %v, the middle of the lyrics", w, h, mid, want)
		}
	}
}

// With MM_FRAMES set, saves Now Playing with its lyrics, timed and none, and
// with the LyricsButton hiding them, at two sizes, playing a lossless stream.
func TestNowPlayingFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	var lines []lyrics.Line
	for i := range 30 {
		at := time.Duration(i) * 5 * time.Second
		lines = append(lines, lyrics.Line{At: at, End: at + 5*time.Second, Text: fmt.Sprintf("Line number %02d of the song", i)})
	}
	for _, size := range [][2]int{{1280, 800}, {1920, 1080}} {
		for _, shot := range []struct {
			name  string
			lines []lyrics.Line
			solo  bool
		}{{"lyrics", lines, false}, {"none", nil, false}, {"solo", lines, true}} {
			a := newTestApp()
			tr := song("1", "NAINAINAI", "ATARASHII GAKKO!")
			tr.Album.ImageURL = "cover"
			a.pl.Cue([]music.Track{tr})
			a.pl.SetLyrics(shot.lines)
			a.pl.Hold(52 * time.Second)
			a.pl.SetStream(&music.Stream{Quality: "lossless"})
			giveCover(a, "cover", coverImage(ui.RGB(230, 120, 60), ui.RGB(60, 40, 140)))
			a.nowPlaying, a.npSolo = true, shot.solo
			tt := ui.NewTester(a.view, size[0], size[1])
			tt.Move(-10, -10)
			settled(tt)
			settled(tt)
			saveFrame(t, dir, fmt.Sprintf("np-%s-%d.png", shot.name, size[0]), tt.Image())
		}
	}
}
