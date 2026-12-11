package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

// playingApp is an app playing a track with lyrics, at a position the test
// sets with pl.Seek, and the number of times its view was built.
func playingApp() (*app, *ui.Tester, *int) {
	a := newTestApp()
	a.pl.Cue([]music.Track{song("7", "宝船", "DOUDOU")})
	// A line every 10 seconds, sung over the first 5 of them.
	var lrc string
	for i := range 12 {
		lrc += "[0" + string(rune('0'+i*10/60)) + ":" + string(rune('0'+i*10%60/10)) + "0.00]一二三四五六\n"
	}
	lines := lyrics.Build(lrc, "")
	for i := range lines {
		l := &lines[i]
		l.End = l.At + 5*time.Second
		l.Words = lyrics.SpreadWords(l.Text, l.At, l.End)
	}
	a.pl.SetLyrics(lines)
	a.pl.Hold(0)
	builds := 0
	tt := ui.NewTester(func(c *ui.Context) { builds++; a.view(c) }, 1200, 800)
	return a, tt, &builds
}

// framesAt counts the frames the view asks for over a second, at 60 a
// second, with playback held at pos.
func framesAt(a *app, tt *ui.Tester, pos time.Duration) int {
	a.pl.Seek(pos)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	asked := 0
	for range 60 {
		tt.Advance(time.Second / 60)
		if tt.FramePending() {
			asked++
			tt.Frame()
		}
	}
	return asked
}

// Now Playing asks for frames only as fast as what it shows changes. The
// Tester runs timers as it settles a frame, so this counts only what does
// not change for a while: a frame log of the app (MYGO_FRAME_STATS) measures
// the rest.
func TestNowPlayingFrameBudget(t *testing.T) {
	a, tt, _ := playingApp()
	if n := framesAt(a, tt, 12*time.Second); n > 3 {
		t.Errorf("a page under the player: %d frames a second", n)
	}
	a.nowPlaying = true
	framesAt(a, tt, 12*time.Second) // as it opens
	if n := framesAt(a, tt, 18*time.Second); n > 3 {
		t.Errorf("Now Playing between lines: %d frames a second", n)
	}
}

// Home with a source's own page, while nothing plays, asks for no frames once
// shown.
func TestHomeFrameBudget(t *testing.T) {
	a := newTestApp()
	a.home = &music.Browse{Sections: []music.Section{
		{Title: "For You", Tracks: []music.Track{song("1", "一"), song("2", "二")}},
		{Title: "New Albums", Albums: []music.Album{{ID: "8", Name: "迷跡波"}}},
	}}
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	if tt.FramePending() {
		t.Error("Home asks for frames while idle")
	}
}

// Another song's backdrop fades in over the last one's, which is then let
// go, so that the backdrop stops asking for frames.
func TestBackdropFadeEnds(t *testing.T) {
	a, tt, _ := coverApp(t)
	a.art.art[sized("a", 600)+"#backdrop"] = &artwork{tint: ui.RGB(200, 40, 40)}
	a.art.art[sized("b", 600)+"#backdrop"] = &artwork{tint: ui.RGB(40, 40, 200)}
	q := a.pl.Queue()
	q[1].Album.ImageURL, q[2].Album.ImageURL = "a", "b"
	tt.Frame()
	a.pl.Next()
	tt.Frame()
	if !a.backdropCache.fading {
		t.Fatal("the backdrop changed songs without fading")
	}
	tt.Advance(backdropFade + 100*time.Millisecond)
	tt.Frame()
	if a.backdropCache.fading || a.backdropCache.before != nil {
		t.Error("the last song's backdrop still fades after the fade")
	}
}

// The mini player, paused, asks for no frames once shown, in each of its
// views, its ImmersionLockup faded in behind them.
func TestMiniPlayerFrameBudget(t *testing.T) {
	a := newTestApp()
	q := sideSongs()
	q[0].Album.ImageURL = "cover"
	giveCover(a, "cover", coverImage(ui.RGB(230, 120, 60), ui.RGB(60, 40, 140)))
	a.pl.Cue(q)
	a.pl.SetLyrics([]lyrics.Line{{At: 0, Text: "一"}, {At: 5 * time.Second, Text: "二"}})
	a.openMiniPlayer()
	tt := ui.NewTester(a.miniView, miniWidth, miniDefaultHeight)
	views := []struct {
		name  string
		album bool
		pane  int
	}{{"default", false, sideNone}, {"album", true, sideNone}, {"lyrics", false, sideLyrics}, {"queue", false, sideQueue}}
	for _, v := range views {
		a.miniAlbum, a.miniPane = v.album, v.pane
		tt.SetSize(miniWidth, a.miniHeight())
		tt.Advance(2 * time.Second)
		tt.Frame()
		tt.Advance(time.Second)
		if tt.FramePending() {
			t.Errorf("the mini player's %s view asks for frames while paused", v.name)
		}
	}
}
