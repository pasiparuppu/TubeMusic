package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
	"bitchord/internal/player"
)

// A song downloaded from its menu shows in Activity, which Ctrl+Shift+L
// opens in its own window and Ctrl+W closes, as done once it's saved.
func TestDownloadShowsInActivity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("the song"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	real := saveSongAs
	saveSongAs = func(a *app, name string) string { return filepath.Join(dir, "picked.mp3") }
	defer func() { saveSongAs = real }()

	a := newTestApp()
	ch := posts(a)
	fake(a).stream = func(id, quality string) (*music.Stream, error) {
		return &music.Stream{URL: srv.URL, Type: "mp3"}, nil
	}
	a.playlists["42"] = &music.Playlist{ID: "42", Name: "飙升榜", Tracks: []music.Track{song("1", "Back in Black", "AC/DC")}}
	a.route = route{page: pagePlaylist, src: "fake", id: "42"}
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()

	if err := tt.RightClick("Back in Black"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Download…"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	until(t, ch, func() bool { return len(a.activity) == 1 && a.activity[0].state == activityCompleted })
	tt.Key(ui.Cmd|ui.Shift, ui.KeyL)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !a.activityOpen {
		t.Fatal("Ctrl+Shift+L did not open Activity")
	}
	win := ui.NewTester(a.activityView, activityWidth, activityHeight)
	win.Frame()
	if _, ok := win.Find("Back in Black"); !ok {
		t.Error("Activity does not list the download")
	}
	win.Key(ui.Cmd, ui.KeyW)
	win.Frame()
	if a.activityOpen {
		t.Error("Ctrl+W left Activity open")
	}
}

// A download that failed offers Retry in Activity, which asks the source
// for the song again.
func TestFailedDownloadRetries(t *testing.T) {
	asked := make(chan string, 2)
	a := newTestApp()
	ch := posts(a)
	fake(a).stream = func(id, quality string) (*music.Stream, error) {
		asked <- id
		return nil, errors.New("offline")
	}
	a.download(song("1", "宝船", "DOUDOU"))
	wait(t, asked, "the song")
	until(t, ch, func() bool { return len(a.activity) == 1 && a.activity[0].state == activityFailed })
	tt := ui.NewTester(a.activityView, activityWidth, activityHeight)
	tt.Frame()
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	if id := wait(t, asked, "the song again"); id != "1" {
		t.Errorf("asked for %s", id)
	}
}

// With MM_FRAMES set, saves Activity, empty and with work of each kind,
// light and dark.
func TestActivityFrames(t *testing.T) {
	dir := framesDir(t)
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		a := shellApp()
		tt := ui.NewTester(a.activityView, activityWidth, activityHeight)
		tt.SetDark(dark)
		settled(tt)
		saveFrame(t, dir, "activity-empty-"+mode+".png", tt.Image())
		a.activity = []*activityItem{
			{group: "Downloads", title: "Northern Lights", detail: "Northern Lights.mp3", state: activityCompleted},
			{group: "Downloads", title: "Slow Tide", detail: "Downloading…", state: activityInProgress},
			{group: "Downloads", title: "Paper Boats", detail: "The Polar Lights", state: activityWaiting},
			{group: "Downloads", title: "Quiet Hours", detail: "Couldn't download this song", state: activityFailed, retry: func() {}},
			{group: "Downloads", title: "Low Light", detail: "Paused", state: activityPaused, dl: &downloadJob{state: downloadPaused}},
			{group: "Library", title: "Local Files", detail: "Looking for music…", state: activityInProgress},
		}
		a.activitySel.on = map[*activityItem]bool{a.activity[1]: true}
		settled(tt)
		saveFrame(t, dir, "activity-"+mode+".png", tt.Image())
	}
}

// stallingSong serves a song that sends its first byte, then the rest only
// once release closes, for downloads that stay under way until then.
func stallingSong(t *testing.T) (url string, release func()) {
	ch := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		select {
		case <-ch:
			w.Write([]byte(" the song"))
		case <-r.Context().Done():
		}
	}))
	var once sync.Once
	release = func() { once.Do(func() { close(ch) }) }
	t.Cleanup(func() { release(); srv.Close() })
	return srv.URL, release
}

// downloadsTo saves the songs downloaded in dir, under their own names.
func downloadsTo(t *testing.T, dir string) {
	real := saveSongAs
	saveSongAs = func(a *app, name string) string { return filepath.Join(dir, name) }
	t.Cleanup(func() { saveSongAs = real })
}

// downloadStates is where each download to come is.
func downloadStates(a *app) []downloadState {
	var s []downloadState
	for _, j := range a.downloads {
		s = append(s, j.state)
	}
	return s
}

// With Simultaneous Downloads off, a second download waits for the first;
// ticking it starts it, and Pause All and Resume All stop and start them
// all, which then finish.
func TestDownloadsTakeTurns(t *testing.T) {
	url, release := stallingSong(t)
	dir := t.TempDir()
	downloadsTo(t, dir)
	a := newTestApp()
	a.settings.SimultaneousDownloads = false
	ch := posts(a)
	fake(a).stream = func(id, quality string) (*music.Stream, error) {
		return &music.Stream{URL: url, Type: "mp3"}, nil
	}
	a.download(song("1", "Back in Black", "AC/DC"))
	until(t, ch, func() bool { return len(a.downloads) == 1 })
	a.download(song("2", "Thunderstruck", "AC/DC"))
	until(t, ch, func() bool { return len(a.downloads) == 2 })
	if s := downloadStates(a); !slices.Equal(s, []downloadState{downloadRunning, downloadQueued}) {
		t.Fatalf("one at a time: %v", s)
	}

	a.activityOpen = true
	tt := ui.NewTester(a.activityView, activityWidth, activityHeight)
	settled(tt)
	if err := tt.Click("Simultaneous Downloads"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s := downloadStates(a); !a.settings.SimultaneousDownloads || !slices.Equal(s, []downloadState{downloadRunning, downloadRunning}) {
		t.Fatalf("ticked: %v", s)
	}

	if err := tt.Click("Pause All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	until(t, ch, func() bool { return !a.downloads[0].busy && !a.downloads[1].busy })
	if s := downloadStates(a); !slices.Equal(s, []downloadState{downloadPaused, downloadPaused}) {
		t.Fatalf("paused: %v", s)
	}
	settled(tt)
	if err := tt.Click("Resume All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s := downloadStates(a); !slices.Equal(s, []downloadState{downloadRunning, downloadRunning}) {
		t.Fatalf("resumed: %v", s)
	}
	release()
	until(t, ch, func() bool { return len(a.downloads) == 0 })
	for _, name := range []string{"AC_DC - Back in Black.mp3", "AC_DC - Thunderstruck.mp3"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); string(b) != "x the song" {
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
}

// A paused download swiped away leaves Activity, and what came of it is
// taken away; a short swipe leaves it be.
func TestSwipeRemovesDownload(t *testing.T) {
	url, _ := stallingSong(t)
	dir := t.TempDir()
	downloadsTo(t, dir)
	a := newTestApp()
	ch := posts(a)
	fake(a).stream = func(id, quality string) (*music.Stream, error) {
		return &music.Stream{URL: url, Type: "mp3"}, nil
	}
	a.download(song("1", "Back in Black", "AC/DC"))
	until(t, ch, func() bool { return len(a.downloads) == 1 })
	part := player.PartPath(filepath.Join(dir, "AC_DC - Back in Black.mp3"))
	for i := 0; ; i++ {
		if fi, err := os.Stat(part); err == nil && fi.Size() > 0 {
			break
		}
		if i > 2000 {
			t.Fatal("nothing came")
		}
		time.Sleep(time.Millisecond)
	}
	a.activityOpen = true
	tt := ui.NewTester(a.activityView, activityWidth, activityHeight)
	settled(tt)
	if err := tt.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	until(t, ch, func() bool { return !a.downloads[0].busy })
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("pausing took away what came: %v", err)
	}

	swipe := func(by float32) {
		r, ok := tt.Find("Back in Black")
		if !ok {
			t.Fatal("no row")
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
	settled(tt)
	swipe(30)
	if len(a.activity) != 1 || len(a.downloads) != 1 {
		t.Fatal("a short swipe took the download out")
	}
	swipe(150)
	if len(a.activity) != 0 || len(a.downloads) != 0 {
		t.Fatalf("swiped away: Activity lists %d, %d to come", len(a.activity), len(a.downloads))
	}
	if _, err := os.Stat(part); err == nil {
		t.Error("left what came of it")
	}
}

// Clicking a row then Shift-clicking another selects those between, and
// Delete takes out the downloads among them, leaving other work.
func TestDeleteSelectedActivity(t *testing.T) {
	a := newTestApp()
	a.activity = []*activityItem{
		{group: "Downloads", title: "Northern Lights", state: activityFailed, removable: true},
		{group: "Downloads", title: "Slow Tide", state: activityCompleted, removable: true},
		{group: "Library", title: "Local Files", state: activityCompleted},
		{group: "Downloads", title: "Paper Boats", state: activityFailed, removable: true},
	}
	a.activityOpen = true
	tt := ui.NewTester(a.activityView, activityWidth, activityHeight)
	settled(tt)
	if err := tt.Click("Slow Tide"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ClickWith(ui.Shift, "Local Files"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	var left []string
	for _, it := range a.activity {
		left = append(left, it.title)
	}
	if !slices.Equal(left, []string{"Northern Lights", "Local Files"}) {
		t.Errorf("left %q", left)
	}
}
