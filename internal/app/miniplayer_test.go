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

// miniApp is an app playing a song with lyrics, paused, switched to the
// mini player, and a Tester of its window at the height it asks for.
func miniApp(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a := newTestApp()
	a.pl.Cue(sideSongs())
	var lines []lyrics.Line
	for i := range 8 {
		at := time.Duration(i) * 5 * time.Second
		lines = append(lines, lyrics.Line{At: at, End: at + 5*time.Second, Text: fmt.Sprintf("第%02d句", i)})
	}
	a.pl.SetLyrics(lines)
	a.pl.Hold(0)
	a.openMiniPlayer()
	tt := ui.NewTester(a.miniView, miniWidth, a.miniHeight())
	settled(tt)
	return a, tt
}

// fitTester gives tt the height the mini player now asks of its window,
// as fitMini gives the window.
func fitTester(a *app, tt *ui.Tester) {
	tt.SetSize(miniWidth, a.miniHeight())
	settled(tt)
}

// The mini player's close button and Ctrl+Shift+M switch back to the main
// window, and its full-screen button opens Now Playing there.
func TestMiniPlayerSwitchesBack(t *testing.T) {
	a, tt := miniApp(t)
	if !a.miniOpen {
		t.Fatal("the mini player didn't open")
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.miniOpen {
		t.Fatal("the close button left the mini player open")
	}

	main := ui.NewTester(a.view, 1200, 800)
	main.Frame()
	main.Key(ui.Cmd|ui.Shift, ui.KeyM)
	main.Frame()
	if !a.miniOpen {
		t.Fatal("Ctrl+Shift+M in the main window didn't switch to the mini player")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	tt.Frame()
	if a.miniOpen {
		t.Fatal("Ctrl+Shift+M in the mini player didn't switch back")
	}

	a.openMiniPlayer()
	settled(tt)
	if err := tt.Click("Open Now Playing"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.miniOpen || !a.nowPlaying {
		t.Errorf("full screen: mini player open %v, Now Playing %v", a.miniOpen, a.nowPlaying)
	}
}

// The mini player's Lyrics button expands it to show the lyrics, and the
// button again shrinks it back.
func TestMiniPlayerLyricsButton(t *testing.T) {
	a, tt := miniApp(t)
	if err := tt.Click("Lyrics"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.miniPane != sideLyrics || a.miniHeight() != miniExpandedHeight {
		t.Fatalf("pane %d, height %d after Lyrics", a.miniPane, a.miniHeight())
	}
	fitTester(a, tt)
	if !tt.HasText("第00句") {
		t.Fatalf("no lyrics in the expanded mini player: %q", tt.Texts())
	}
	// The side pane in the main window stays as it was.
	if a.sidePane != sideNone {
		t.Errorf("the main window's side pane is %d", a.sidePane)
	}
	// The pane's title says Lyrics too: the button is the one at the foot.
	var r ui.Rect
	for _, info := range tt.AccessAll() {
		if info.Name == "Lyrics" && info.Bounds.Y > r.Y {
			r = info.Bounds
		}
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if a.miniPane != sideNone || a.miniHeight() != miniDefaultHeight {
		t.Errorf("pane %d, height %d after Lyrics again", a.miniPane, a.miniHeight())
	}
}

// In the AlbumView the controls show only while the pointer is over the
// cover, and then play.
func TestMiniAlbumViewHover(t *testing.T) {
	a, tt := miniApp(t)
	if err := tt.Click("Expand Artwork"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.miniAlbum || a.miniHeight() != miniAlbumHeight {
		t.Fatalf("album view %v, height %d", a.miniAlbum, a.miniHeight())
	}
	fitTester(a, tt)
	tt.Move(-50, -50)
	settled(tt)
	if _, ok := tt.Find("Next"); ok {
		t.Fatal("the controls show with the pointer away")
	}
	tt.Move(miniWidth/2, miniAlbumHeight/2)
	settled(tt)
	before := a.pl.Current().ID
	if err := tt.Click("Next"); err != nil {
		t.Fatalf("hovered, the controls don't show: %v", err)
	}
	tt.Frame()
	if a.pl.Current().ID == before {
		t.Error("Next over the cover didn't skip")
	}
	if err := tt.Click("Shrink Artwork"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.miniAlbum {
		t.Error("Shrink Artwork left the album view")
	}
}

// The caption buttons come as the pointer moves over the mini player, go 3 s
// after it stops (NormalFade), and come again as it moves.
func TestMiniCaptionButtonsFade(t *testing.T) {
	_, tt := miniApp(t)
	r, ok := tt.Find("Close")
	if !ok {
		t.Fatal("no close button")
	}
	// lit reports whether the close button's glyph shows, white on the
	// pane.
	lit := func() bool {
		img := tt.Image()
		sc := float32(img.Bounds().Dx()) / miniWidth
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				if v, _, _, _ := img.At(int(x*sc), int(y*sc)).RGBA(); v > 0x9000 {
					return true
				}
			}
		}
		return false
	}
	tt.Move(100, 100)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if !lit() {
		t.Fatal("the caption buttons don't show as the pointer moves over the window")
	}
	tt.Advance(4 * time.Second)
	tt.Frame()
	if lit() {
		t.Fatal("the caption buttons still show 4 s after the pointer stopped")
	}
	tt.Move(120, 100)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if !lit() {
		t.Error("the caption buttons don't come back as the pointer moves")
	}
}

// The mini player's ActionButton opens the song's menu.
func TestMiniActionButtonOpensSongMenu(t *testing.T) {
	_, tt := miniApp(t)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(tt.Menu()) == 0 {
		t.Error("no menu after More")
	}
}

// With MM_FRAMES set, saves the mini player in each of its views: Default,
// AlbumView with the pointer away and over it, the lyrics and the queue, and
// with nothing playing, with the system light and dark.
func TestMiniPlayerFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		a, tt := miniApp(t)
		tt.SetDark(dark)
		q := a.pl.Queue()
		q[0].Name, q[0].Artists = "NAINAINAI", []music.Artist{{Name: "ATARASHII GAKKO!"}}
		q[0].Album.ImageURL = "cover"
		a.pl.Cue(q)
		a.pl.Hold(70 * time.Second)
		giveCover(a, "cover", coverImage(ui.RGB(230, 120, 60), ui.RGB(60, 40, 140)))
		shot := func(name string) {
			fitTester(a, tt)
			saveFrame(t, dir, fmt.Sprintf("mini-%s-%s.png", name, theme), tt.Image())
		}
		tt.Move(-50, -50)
		shot("default")
		tt.Move(30, 30)
		shot("default-hover")
		a.miniAlbum = true
		tt.Move(-50, -50)
		shot("album")
		tt.Move(miniWidth/2, 100)
		shot("album-hover")
		a.miniAlbum = false
		a.miniPane = sideLyrics
		shot("lyrics")
		a.miniPane = sideQueue
		shot("queue")
		empty := newTestApp()
		empty.openMiniPlayer()
		et := ui.NewTester(empty.miniView, miniWidth, miniDefaultHeight)
		et.SetDark(dark)
		settled(et)
		saveFrame(t, dir, fmt.Sprintf("mini-empty-%s.png", theme), et.Image())
	}
}
