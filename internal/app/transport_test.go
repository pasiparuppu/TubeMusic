package app

import (
	"image"
	"image/draw"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
	"bitchord/internal/player"
)

// barView builds the transport bar alone, as the shell lays it over the
// top of the content: over a page's color, in the app's theme.
func barView(a *app) func(c *ui.Context) {
	return func(c *ui.Context) {
		t := *c.Theme()
		a.pal = paletteFor(&t)
		useFluent(&t, a.pal)
		c.SetTheme(&t)
		ui.Box(c).Fill().Background(a.pal.bg).Children(func() { a.transportBar(c) })
		a.askLikes()
	}
}

// barApp is an app whose bar plays a song of a minute and 40 seconds out of
// silence, 1300 wide.
func barApp(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a := newTestApp()
	a.pl.Cue([]music.Track{song("7", "宝船", "DOUDOU"), song("8", "下一首")})
	a.pl.SetLyrics(nil)
	out := audio.NewPlayer(&silence{})
	out.SetVolume(0)
	out.Play()
	a.pl.Attach(out)
	t.Cleanup(func() { out.Close() })
	tt := ui.NewTester(barView(a), 1300, 200)
	tt.Frame()
	return a, tt
}

// The lyrics and queue toggles show their pane along the right, the other
// one's in its place, and close it as they're clicked again.
func TestSideToggles(t *testing.T) {
	a, tt := barApp(t)
	for _, step := range []struct {
		click string
		want  int
	}{
		{"Lyrics", sideLyrics},
		{"Queue", sideQueue},
		{"Queue", sideNone},
		{"Queue", sideQueue},
		{"Lyrics", sideLyrics},
		{"Lyrics", sideNone},
	} {
		if err := tt.Click(step.click); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.sidePane != step.want {
			t.Fatalf("clicked %s: side pane %d, want %d", step.click, a.sidePane, step.want)
		}
	}
}

// The lyrics toggle opens its pane though nothing plays, as the design
// disables it only under modal content: it was disabled with no song.
func TestLyricsToggleWithNothingPlaying(t *testing.T) {
	a := newTestApp()
	tt := ui.NewTester(barView(a), 1300, 200)
	tt.Frame()
	if err := tt.Click("Lyrics"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.sidePane != sideLyrics {
		t.Errorf("side pane %d, want the lyrics", a.sidePane)
	}
}

// The display's "…" after the title opens the song's menu, whose Play Next
// puts the song playing next again.
func TestLCDActionButtonOpensSongMenu(t *testing.T) {
	a, tt := barApp(t)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Play Next"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Frame()
	if names := upNextNames(a); len(names) == 0 || names[0] != "宝船" {
		t.Errorf("playing next: %q", names)
	}
}

// Clicking the cover of the now-playing display switches to the mini
// player, not to the full-screen one.
func TestLCDCoverOpensMiniPlayer(t *testing.T) {
	a, tt := barApp(t)
	tt.Frame()
	if err := tt.Click("Switch to Mini Player"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.miniOpen || a.nowPlaying {
		t.Fatalf("mini player open %v, Now Playing %v", a.miniOpen, a.nowPlaying)
	}
}

// Clicking the rest of the now-playing display opens the full-screen
// player.
func TestLCDOpensNowPlaying(t *testing.T) {
	a, tt := barApp(t)
	if err := tt.Click("Open Now Playing"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.nowPlaying || a.miniOpen {
		t.Fatalf("Now Playing %v, mini player open %v", a.nowPlaying, a.miniOpen)
	}
}

// Dragging along the display's progress seeks once, where it is let go,
// though the pointer has left the thin bar.
func TestLCDScrubSeeksOnRelease(t *testing.T) {
	a, tt := barApp(t)
	bar, ok := tt.Find("Progress")
	if !ok {
		t.Fatal("no progress")
	}
	y := bar.Y + bar.H/2
	at := func(f float32) float32 { return bar.X + bar.W*f }
	tt.Press(at(0.25), y)
	tt.Frame()
	tt.Move(at(0.75), y+30) // off the bar, below the bar
	tt.Frame()
	if pos := a.pl.Position(); pos > 10*time.Second {
		t.Fatalf("seeked to %v while dragging", pos)
	}
	tt.Release(at(0.75), y+30)
	tt.Frame()
	tt.Frame()
	if pos := a.pl.Position(); pos < 140*time.Second || pos > 160*time.Second {
		t.Errorf("let go at 75%%, at %v", pos)
	}
	if a.nowPlaying {
		t.Error("seeking on the display opened Now Playing")
	}
}

// Shuffle turns shuffling on and off, and repeat goes from off to all, to
// one and off again.
func TestTransportToggles(t *testing.T) {
	a, tt := barApp(t)
	tt.Click("Shuffle")
	tt.Frame()
	if !a.pl.Shuffle() {
		t.Fatal("shuffle did not turn on")
	}
	tt.Click("Shuffle")
	tt.Frame()
	if a.pl.Shuffle() {
		t.Fatal("shuffle did not turn off")
	}
}

// The transport's buttons do what their names, which follow the player as
// the design's do, say: Pause and Play, Skip Forwards and Back, and the
// repeat button through Do Not Repeat, Repeat All and Repeat One.
func TestTransportNamesFollowState(t *testing.T) {
	a, tt := barApp(t)
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Pause")
	if a.pl.Playing() {
		t.Fatal("Pause did not pause")
	}
	click("Play")
	if !a.pl.Playing() {
		t.Fatal("Play did not play")
	}
	click("Skip Forwards")
	if id := a.pl.Current().ID; id != "8" {
		t.Fatalf("skipped forwards to %s, want 8", id)
	}
	click("Skip Back")
	if id := a.pl.Current().ID; id != "7" {
		t.Fatalf("skipped back to %s, want 7", id)
	}
	for _, step := range []struct {
		click string
		want  player.RepeatMode
	}{
		{"Do Not Repeat", player.RepeatAll},
		{"Repeat All", player.RepeatOne},
		{"Repeat One", player.RepeatOff},
	} {
		click(step.click)
		if got := a.pl.Repeat(); got != step.want {
			t.Fatalf("clicked %s: repeat %v, want %v", step.click, got, step.want)
		}
	}
}

// Dragging the volume's thumb shows its value as a percentage over it, the
// volume following, and letting go takes the tip away.
func TestVolumeThumbTipWhileDragged(t *testing.T) {
	a, tt := barApp(t)
	a.volume = 0.5
	if err := tt.Click("Volume"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	mute, ok := tt.Find("Mute")
	if !ok {
		t.Fatal("the volume's flyout did not open")
	}
	// The slider, 112 wide, 2 after the mute button; its thumb travels
	// between 10 from either end.
	x0, y := mute.X+mute.W+2+10, mute.Y+mute.H/2
	at := func(v float32) float32 { return x0 + 92*v }
	tt.Press(at(0.5), y)
	tt.Frame()
	tt.Move(at(0.8), y)
	tt.Frame()
	if a.volume < 0.75 || a.volume > 0.85 {
		t.Fatalf("dragged to 80%%, volume %v", a.volume)
	}
	if want := strconv.Itoa(int(math.Round(a.volume*100))) + "%"; !tt.HasText(want) {
		t.Errorf("no %q over the thumb while dragged; texts %q", want, tt.Texts())
	}
	tt.Release(at(0.8), y)
	tt.Frame()
	if tt.HasText("%") {
		t.Error("the tip stayed after letting go")
	}
}

// The bar asks for no frames paused, though the pointer is over the
// display; playing, a title too long for it scrolls once and stops, and
// the progress then asks for a few frames a second.
func TestTransportBarFrameBudget(t *testing.T) {
	a := newTestApp()
	long := song("7", "The Harbor at Night, and Every Light Along the Water Going Out One by One", "The Polar Lights")
	a.pl.Cue([]music.Track{long})
	a.pl.SetLyrics(nil)
	a.pl.Seek(12 * time.Second) // cued, paused
	tt := ui.NewTester(barView(a), 1300, 200)
	r, _ := tt.Find("Switch to Mini Player")
	tt.Move(r.X+r.W+40, r.Y+r.H/2)
	settled(tt)
	tt.Advance(10 * time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	if tt.FramePending() {
		t.Error("the bar paused asks for frames")
	}
	tt.Move(0, 150) // off the display
	a.pl.Hold(12 * time.Second)
	tt.Frame()
	tt.Advance(10 * time.Second)
	tt.Frame()
	if n := framesAt(a, tt, 12*time.Second); n > 3 {
		t.Errorf("the bar playing: %d frames a second", n)
	}
}

// With MM_FRAMES set, saves the transport bar playing and not, under the
// pointer and not, with the volume's flyout open and its thumb dragged,
// and with the explicit
// and lossless badges, light and dark, over a page, one under another.
func TestTransportBarFrames(t *testing.T) {
	dir := framesDir(t)
	const w, h = 1300, 90
	var shots []image.Image
	for _, dark := range []bool{false, true} {
		for _, state := range []string{"empty", "playing", "hover", "long", "volume", "volume-tip", "badges"} {
			a := newTestApp()
			a.volume = 0.6
			if state != "empty" {
				tracks := framesTracks(a)
				switch state {
				case "long":
					tracks[0].Name = "The Harbor at Night, and Every Light Along the Water Going Out One by One"
				case "badges":
					tracks[0].Explicit = true
				}
				a.pl.Cue(tracks)
				if state == "badges" {
					a.pl.SetStream(&music.Stream{Quality: "lossless"})
				}
				a.pl.SetLyrics(nil)
				a.pl.Hold(75 * time.Second)
				a.sidePane = sideLyrics
			}
			if state == "long" {
				a.pl.ToggleShuffle()
				a.pl.CycleRepeat()
				a.pl.CycleRepeat()
			}
			tt := ui.NewTester(func(c *ui.Context) {
				barView(a)(c)
			}, w, h)
			tt.SetDark(dark)
			tt.SetScale(2)
			settled(tt)
			switch state {
			case "hover":
				r, _ := tt.Find("Switch to Mini Player")
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
				settled(tt)
			case "long":
				tt.Advance(2500 * time.Millisecond)
				tt.Frame()
			case "volume":
				tt.Click("Volume")
				settled(tt)
			case "volume-tip":
				tt.Click("Volume")
				settled(tt)
				m, _ := tt.Find("Mute")
				x := m.X + m.W + 2 + 10 + 92*0.6
				tt.Press(x, m.Y+m.H/2)
				tt.Move(x+5, m.Y+m.H/2)
				settled(tt)
			}
			shots = append(shots, tt.Image())
		}
	}
	// The whole bar at its size, and the display at twice.
	strip := image.NewRGBA(image.Rect(0, 0, w, h*len(shots)))
	near := image.NewRGBA(image.Rect(0, 0, 2*560, 2*h*len(shots)))
	for i, img := range shots {
		for y := range h {
			for x := range w {
				strip.Set(x, i*h+y, img.At(2*x, 2*y))
			}
		}
		draw.Draw(near, image.Rect(0, 2*h*i, 2*560, 2*h*(i+1)), img, image.Pt(2*360, 0), draw.Src)
	}
	saveFrame(t, dir, "transport-bar.png", strip)
	saveFrame(t, dir, "transport-lcd.png", near)
}

// With MM_FRAMES set, saves the display while its track loads, the sweep
// at moments a quarter of a second apart, light and dark.
func TestLCDLoadingFrames(t *testing.T) {
	dir := framesDir(t)
	var shots []image.Image
	for _, dark := range []bool{false, true} {
		a := newTestApp()
		fake(a).stream = func(id, quality string) (*music.Stream, error) { select {} }
		a.pl.PlayQueue([]music.Track{song("7", "Slow Tide", "The Polar Lights")}, 0)
		tt := ui.NewTester(barView(a), 1300, 90)
		tt.SetDark(dark)
		tt.SetScale(2)
		tt.Frame()
		if !a.pl.Loading() {
			t.Fatal("not loading")
		}
		for range 4 {
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			shots = append(shots, tt.Image())
		}
	}
	const w, h = 560, 90
	strip := image.NewRGBA(image.Rect(0, 0, 2*w, 2*h*len(shots)))
	for i, img := range shots {
		draw.Draw(strip, image.Rect(0, 2*h*i, 2*w, 2*h*(i+1)), img, image.Pt(2*360, 0), draw.Src)
	}
	saveFrame(t, dir, "transport-loading.png", strip)
}
