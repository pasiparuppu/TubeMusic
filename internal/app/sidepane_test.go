package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

// sidePaneHarness builds the pane along the right as the shell lays it out:
// sidePaneWidth wide at the window's end, on paneAcrylic, edged at its
// start, under room as tall as the transport bar.
func sidePaneHarness(a *app) func(c *ui.Context) {
	return func(c *ui.Context) {
		t := *c.Theme()
		a.pal = paletteFor(&t)
		p := a.pal
		useFluent(&t, p)
		c.SetTheme(&t)
		ui.Row(c).Fill().AlignItems(ui.Stretch).Background(p.bg).Children(func() {
			ui.Box(c).Grow(1)
			ui.Column(c.Key("side-pane")).Width(sidePaneWidth).Material(paneAcrylic(p)).
				BorderWidth(0, 0, 0, 1).BorderColor(p.design.separator).Children(func() {
				ui.Box(c).Height(transportBarHeight)
				a.sidePaneView(c)
			})
		})
	}
}

// sideSongs are a dozen songs, 歌00 to 歌11.
func sideSongs() []music.Track {
	var tracks []music.Track
	for i := range 12 {
		tracks = append(tracks, song(fmt.Sprint(i+1), fmt.Sprintf("歌%02d", i), "DOUDOU"))
	}
	return tracks
}

// A click on a song playing next, in the side pane's queue, plays it.
func TestSideQueueRowPlays(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	if err := tt.Click("歌05"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.pl.Current().Name; got != "歌05" {
		t.Fatalf("playing %q, want 歌05", got)
	}
}

// A queue row's "…", shown under the pointer, keeps its menu open as the
// pointer leaves the row for the menu: it used to go, closing the menu
// before an item could be clicked.
func TestSideQueueMenuStaysOffRow(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	r, ok := tt.Find("歌05")
	if !ok {
		t.Fatal("no row")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	settled(tt)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Move(r.X+r.W/2, r.Y+r.H*4) // off the row, over the rows below
	settled(tt)
	if err := tt.ChooseMenuItem("Play Next"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Frame()
	if names := upNextNames(a); len(names) == 0 || names[0] != "歌05" {
		t.Errorf("playing next: %q", names)
	}
}

// upNextNames are the names of the songs to play after the one playing.
func upNextNames(a *app) []string {
	added, rest := a.pl.UpNext()
	var names []string
	for _, i := range append(append([]int(nil), added...), rest...) {
		names = append(names, a.pl.Queue()[i].Name)
	}
	return names
}

// Clear takes out the songs playing next, those added and the rest.
func TestSideQueueClear(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.playNext(song("99", "加歌", "DOUDOU"))
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	if err := tt.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if names := upNextNames(a); len(names) != 0 || tt.HasText("歌05") || tt.HasText("加歌") {
		t.Errorf("still to play: %q", names)
	}
	if a.pl.Current().Name != "歌00" {
		t.Errorf("playing %q", a.pl.Current().Name)
	}
}

// The delete button over a row's artwork, under the pointer, takes the song
// out of what plays next.
func TestSideQueueDelete(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	r, ok := tt.Find("歌05")
	if !ok {
		t.Fatal("no 歌05")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	settled(tt)
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if names := upNextNames(a); len(names) != 10 || tt.HasText("歌05") {
		t.Errorf("to play: %q", names)
	}
	if a.pl.Current().Name != "歌00" {
		t.Errorf("playing %q", a.pl.Current().Name)
	}
}

// Swiping a row far to the left takes the song out; a short swipe goes
// back, and plays nothing.
func TestSideQueueSwipe(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	swipe := func(name string, by float32) {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		tt.Move(x, y)
		tt.Frame()
		tt.Press(x, y)
		tt.Frame()
		for d := float32(10); d <= by; d += 10 {
			tt.Move(x-d, y)
			tt.Frame()
		}
		tt.Release(x-by, y)
		settled(tt)
	}
	swipe("歌05", 30)
	if names := upNextNames(a); len(names) != 11 || a.pl.Current().Name != "歌00" {
		t.Fatalf("a short swipe: playing %q, to play %q", a.pl.Current().Name, names)
	}
	swipe("歌05", 150)
	if names := upNextNames(a); len(names) != 10 || tt.HasText("歌05") || a.pl.Current().Name != "歌00" {
		t.Errorf("swiped away: playing %q, to play %q", a.pl.Current().Name, names)
	}
}

// History lists the songs played before the one playing, the last first;
// a click on one plays it, and the queue goes on after it.
func TestSideHistory(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.pl.Start()
	a.pl.Jump(3)
	a.pl.Start()
	a.pl.Jump(7)
	a.pl.Start()
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	if err := tt.Click("History"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if texts := strings.Join(tt.Texts(), " "); !strings.Contains(texts, "歌03") || !strings.Contains(texts, "歌00") ||
		strings.Index(texts, "歌03") > strings.Index(texts, "歌00") || strings.Contains(texts, "歌07") {
		t.Fatalf("history: %s", texts)
	}
	if err := tt.Click("歌00"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.pl.Current().Name; got != "歌00" {
		t.Fatalf("playing %q, want 歌00", got)
	}
	if names := upNextNames(a); len(names) == 0 || names[0] != "歌08" {
		t.Errorf("after it: %q", names)
	}
}

// A click on a line of the side pane's lyrics goes to where it is sung.
func TestSideLyricsLineSeeks(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "宝船", "DOUDOU")})
	var lines []lyrics.Line
	for i := range 8 {
		at := time.Duration(i) * 5 * time.Second
		lines = append(lines, lyrics.Line{At: at, End: at + 5*time.Second, Text: fmt.Sprintf("第%02d句", i)})
	}
	a.pl.SetLyrics(lines)
	a.pl.Hold(0)
	a.sidePane = sideLyrics
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	if err := tt.Click("第03句"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if pos := a.pl.Position(); pos != 15*time.Second {
		t.Errorf("at %v, want 15s", pos)
	}
}

// Escape closes the full-screen player.
func TestEscapeClosesNowPlaying(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.nowPlaying {
		t.Error("Escape left Now Playing open")
	}
}

// The lyrics' toggle hides the lyrics beside the cover, and shows them again.
func TestNowPlayingPaneToggles(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.pl.SetLyrics(nil)
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("Hide Lyrics"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if !a.npSolo || tt.HasText(noLyrics) {
		t.Fatalf("the lyrics still show: solo %v", a.npSolo)
	}
	if err := tt.Click("Lyrics"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if a.npSolo || !tt.HasText(noLyrics) {
		t.Errorf("the lyrics don't show again: solo %v", a.npSolo)
	}
}

// With MM_FRAMES set, saves the side pane in the light and in the dark:
// its queue, with songs added and without, under AutoPlay, a row under the
// pointer, songs chosen, one dragged, AutoPlay off; its history; nothing
// playing; and timed lyrics, plain lyrics and none, with who wrote them.
func TestSidePaneFrames(t *testing.T) {
	dir := framesDir(t)
	timed := lyrics.Build(
		"[00:04.00]The sky goes green at the edges\n[00:09.00]And everyone stops to look\n[00:14.00]Nobody says a word\n[00:19.00]Nobody needs to\n[00:24.00]We stand out on the ice\n[00:29.00]Until the light goes home\n[00:34.00]And we walk back slow\n[00:39.00]Under the last of it",
		"",
	)
	var plain []lyrics.Line
	for _, l := range timed {
		plain = append(plain, lyrics.Line{Text: l.Text})
	}
	for _, dark := range []bool{false, true} {
		for _, c := range []struct {
			name   string
			pane   int
			set    func(a *app, tracks []music.Track)
			hover  int // the row under the pointer, or -1
			lines  []lyrics.Line
			noSong bool
			drag   bool // the row under the pointer is dragged down
		}{
			{"queue", sideQueue, func(a *app, tracks []music.Track) {}, 4, timed, false, false},
			{"queue-added", sideQueue, func(a *app, tracks []music.Track) {
				a.pl.PlayNext(tracks[6])
				a.pl.PlayLast(tracks[7])
			}, -1, timed, false, false},
			{"queue-autoplay", sideQueue, func(a *app, tracks []music.Track) {
				a.pl.PlayNext(tracks[6])
				a.pl.AttachRadio(radioName("fake", &music.Station{ID: "station", Name: "Evening Radio"}), func(func([]music.Track)) {})
			}, -1, timed, false, false},
			{"queue-chosen", sideQueue, func(a *app, tracks []music.Track) {
				a.sideChosen = map[queueEntry]bool{}
				for _, i := range []int{3, 4, 6} {
					a.sideChosen[queueEntry{kind: entrySong, i: i, id: tracks[i].ID}] = true
				}
			}, -1, timed, false, false},
			{"queue-drag", sideQueue, func(a *app, tracks []music.Track) {
				a.pl.PlayNext(tracks[6])
			}, 3, timed, false, true},
			{"queue-autoplay-off", sideQueue, func(a *app, tracks []music.Track) {
				fake(a).songStation = func(t music.Track) (music.Station, bool) { return music.Station{ID: t.ID}, true }
			}, -1, timed, false, false},
			{"lyrics-writers", sideLyrics, func(a *app, tracks []music.Track) {
				a.pl.SetWriters([]string{"Ada Nilsson", "Per Holm"})
			}, -1, timed[:3], false, false},
			{"lyrics-static-writers", sideLyrics, func(a *app, tracks []music.Track) {
				a.pl.SetWriters([]string{"Ada Nilsson"})
			}, -1, plain, false, false},
			{"history", sideQueue, func(a *app, tracks []music.Track) {
				for _, i := range []int{0, 3, 2, 5} {
					a.pl.Jump(i)
					a.pl.Start()
				}
				a.sideQueueTab = queuePlayed
			}, -1, timed, false, false},
			{"queue-empty", sideQueue, nil, -1, nil, true, false},
			{"history-empty", sideQueue, func(a *app, tracks []music.Track) { a.sideQueueTab = queuePlayed }, -1, timed, false, false},
			{"lyrics", sideLyrics, func(a *app, tracks []music.Track) {}, -1, timed, false, false},
			{"lyrics-static", sideLyrics, func(a *app, tracks []music.Track) {}, -1, plain, false, false},
			{"lyrics-none", sideLyrics, func(a *app, tracks []music.Track) {}, -1, nil, false, false},
		} {
			a := newTestApp()
			tracks := framesTracks(a)
			if !c.noSong {
				a.pl.Cue(tracks)
				a.pl.Next()
				c.set(a, tracks)
				a.pl.SetLyrics(c.lines)
				a.pl.Hold(16 * time.Second)
			}
			a.sidePane = c.pane
			tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
			tt.SetDark(dark)
			settled(tt)
			settled(tt)
			if c.hover >= 0 {
				if r, ok := tt.Find(tracks[c.hover].Name); ok {
					x, y := r.X+r.W/2, r.Y+r.H/2
					tt.Move(x, y)
					settled(tt)
					if c.drag {
						tt.Press(x, y)
						tt.Frame()
						for d := float32(10); d <= 90; d += 10 {
							tt.Move(x, y+d)
							tt.Frame()
						}
						tt.Frame()
					}
				}
			}
			name := c.name
			if dark {
				name += "-dark"
			}
			saveFrame(t, dir, "side-"+name+".png", tt.Image())
		}
	}
}

// With MM_FRAMES set, saves the full-screen player at 1440×900, with the
// lyrics beside the cover and the cover alone, in a light and a dark window,
// and narrow, the cover alone.
func TestFullScreenFrames(t *testing.T) {
	dir := framesDir(t)
	for _, c := range []struct {
		name string
		w, h int
		solo bool
		dark bool
	}{
		{"lyrics", 1440, 900, false, true},
		{"lyrics-light", 1440, 900, false, false},
		{"solo", 1440, 900, true, true},
		{"solo-light", 1440, 900, true, false},
		{"lyrics-1180", 1180, 780, false, true},
		{"narrow", 700, 900, false, true},
	} {
		a := newTestApp()
		a.pl.Cue(framesTracks(a))
		a.pl.SetLyrics(lyrics.Build(
			"[00:04.00]The sky goes green at the edges\n[00:09.00]And everyone stops to look\n[00:14.00]Nobody says a word\n[00:19.00]Nobody needs to\n[00:24.00]We stand out on the ice\n[00:29.00]Until the light goes home\n[00:34.00]And we walk back slow\n[00:39.00]Under the last of it",
			"",
		))
		a.pl.Hold(16 * time.Second)
		a.nowPlaying, a.npSolo = true, c.solo
		tt := ui.NewTester(a.view, c.w, c.h)
		tt.SetDark(c.dark)
		settled(tt)
		tt.Move(float32(c.w)/2, 30)
		settled(tt)
		saveFrame(t, dir, "fullscreen-"+c.name+".png", tt.Image())
	}
}

// The side pane, paused, asks for no frames once it has come in: neither
// its queue, the song playing marked by its bars, nor its lyrics.
func TestSidePaneIdleFrameBudget(t *testing.T) {
	for _, pane := range []int{sideQueue, sideLyrics} {
		a := newTestApp()
		a.pl.Cue(sideSongs())
		a.pl.SetLyrics(lyrics.Build("[00:04.00]一二三\n[00:09.00]四五六", ""))
		a.pl.Seek(5 * time.Second) // cued, not playing
		a.sidePane = pane
		tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
		settled(tt)
		tt.Advance(2 * time.Second)
		tt.Frame()
		tt.Advance(time.Second)
		if tt.FramePending() {
			t.Errorf("pane %d paused: asks for frames", pane)
		}
	}
}
