package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// dragRow drags the row named from with the mouse to the top edge of the
// row named to, moving 10 DIPs a frame, and lets go there.
func dragRow(t *testing.T, tt *ui.Tester, from, to string) {
	t.Helper()
	r, ok := tt.Find(from)
	if !ok {
		t.Fatalf("no %s", from)
	}
	d, ok := tt.Find(to)
	if !ok {
		t.Fatalf("no %s", to)
	}
	x, y, end := r.X+r.W/2, r.Y+r.H/2, d.Y+4
	tt.Move(x, y)
	tt.Frame()
	tt.Press(x, y)
	tt.Frame()
	step := float32(10)
	if end < y {
		step = -10
	}
	for yy := y; (end-yy)*step > 0; yy += step {
		tt.Move(x, yy)
		tt.Frame()
	}
	tt.Move(x, end)
	tt.Frame()
	tt.Release(x, end)
	settled(tt)
}

// Dragging a song of the queue with the mouse puts it where it's let go,
// and plays nothing; a song added to play next dragged among the rest
// stops being one added.
func TestSideQueueDragReorders(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.playNext(song("99", "加歌", "DOUDOU"))
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	dragRow(t, tt, "歌05", "歌02")
	want := []string{"加歌", "歌01", "歌05", "歌02", "歌03", "歌04", "歌06", "歌07", "歌08", "歌09", "歌10", "歌11"}
	if names := upNextNames(a); !slices.Equal(names, want) || a.pl.Current().Name != "歌00" {
		t.Fatalf("playing %q, to play %q", a.pl.Current().Name, names)
	}
	dragRow(t, tt, "歌03", "加歌")
	if added, _ := a.pl.UpNext(); len(added) != 2 || a.pl.Queue()[added[0]].Name != "歌03" {
		t.Errorf("added %v, to play %q", added, upNextNames(a))
	}
}

// Ctrl-click and Shift-click choose several songs of the queue, playing
// none, and Remove from Queue in a chosen song's menu takes them all out.
func TestSideQueueChooseSeveral(t *testing.T) {
	a := newTestApp()
	a.pl.Cue(sideSongs())
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	for _, c := range []struct {
		mods ui.Modifiers
		name string
	}{{ui.Ctrl, "歌02"}, {ui.Shift, "歌04"}, {ui.Ctrl, "歌08"}} {
		if err := tt.ClickWith(c.mods, c.name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if a.pl.Current().Name != "歌00" || len(a.sideChosen) != 4 {
		t.Fatalf("playing %q, %d chosen", a.pl.Current().Name, len(a.sideChosen))
	}
	if err := tt.RightClick("歌03"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Remove from Queue"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	settled(tt)
	want := []string{"歌01", "歌05", "歌06", "歌07", "歌09", "歌10", "歌11"}
	if names := upNextNames(a); !slices.Equal(names, want) || a.pl.Current().Name != "歌00" {
		t.Errorf("playing %q, to play %q", a.pl.Current().Name, names)
	}
}

// The AutoPlay toggle, off under Playing Next, turns AutoPlay on with the
// radio of the song playing, after the songs queued.
func TestSideQueueAutoPlayOn(t *testing.T) {
	a := newTestApp()
	ch := posts(a)
	src := fake(a)
	src.songStation = func(t music.Track) (music.Station, bool) {
		return music.Station{ID: "rd-" + t.ID, Name: t.Name + " Radio"}, true
	}
	asked := make(chan string, 1)
	src.stationNext = func(id string) ([]music.Track, error) {
		asked <- id
		return []music.Track{song("r1", "电台一", "X"), song("r2", "电台二", "X")}, nil
	}
	tracks := sideSongs()[:4]
	for i := range tracks {
		tracks[i].Source = "fake"
	}
	a.pl.Cue(tracks)
	a.sidePane = sideQueue
	tt := ui.NewTester(sidePaneHarness(a), sidePaneWidth, 800)
	settled(tt)
	if err := tt.Click("AutoPlay"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if id := <-asked; id != "rd-1" {
		t.Fatalf("asked station %q", id)
	}
	runPost(t, ch)
	settled(tt)
	want := []string{"歌01", "歌02", "歌03", "电台一", "电台二"}
	if names := upNextNames(a); a.pl.Radio() == "" || !slices.Equal(names, want) {
		t.Fatalf("radio %q, to play %q", a.pl.Radio(), names)
	}
}
