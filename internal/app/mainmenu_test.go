package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/local"
	"bitchord/internal/music"
)

// clickMenuItem clicks the item of a menu drawn in the window named name,
// rather than a button of the same name elsewhere, as the transport bar's
// Next.
func clickMenuItem(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	it, ok := tt.AccessByRole(ui.RoleMenuItem, name)
	if !ok {
		t.Fatalf("no menu item %q", name)
	}
	r := it.Bounds
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
}

// The main menu's Pause pauses the song playing and its Play plays it
// again, and its Next skips to the next song: its own items, not the
// transport bar's.
func TestMainMenuPlayPauseNext(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "一张相片"), song("2", "宝船")})
	out := audio.NewPlayer(&silence{})
	out.SetVolume(0)
	out.Play()
	a.pl.Attach(out)
	defer out.Close()
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()

	open := func() {
		t.Helper()
		if err := tt.Click("Sidebar Actions"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	open()
	clickMenuItem(t, tt, "Pause")
	if a.pl.Playing() || a.mainMenuOpen {
		t.Fatalf("Pause: playing %v, menu open %v", a.pl.Playing(), a.mainMenuOpen)
	}
	open()
	clickMenuItem(t, tt, "Play")
	if !a.pl.Playing() {
		t.Fatal("Play did not play")
	}
	open()
	clickMenuItem(t, tt, "Next")
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" {
		t.Errorf("Next: playing %+v", cur)
	}
}

// The main menu's Library opens its submenu as the pointer rests on it,
// whose Import Folder asks for folders for the built-in source.
func TestMainMenuImportsFolder(t *testing.T) {
	shellOffMac(t)
	asked := 0
	real := pickFolders
	pickFolders = func(*app, func([]string)) { asked++ }
	defer func() { pickFolders = real }()

	a := newTestApp()
	a.local = local.New(t.TempDir())
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Sidebar Actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	lib, ok := tt.AccessByRole(ui.RoleMenuItem, "Library")
	if !ok {
		t.Fatal("no Library in the main menu")
	}
	tt.Move(lib.Bounds.X+lib.Bounds.W/2, lib.Bounds.Y+lib.Bounds.H/2)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	clickMenuItem(t, tt, "Import Folder…")
	if asked != 1 || a.mainMenuOpen || a.libraryMenuOpen {
		t.Errorf("asked %d times, menu open %v, submenu open %v", asked, a.mainMenuOpen, a.libraryMenuOpen)
	}
}

// The Library submenu's Update Cloud Library asks the source for the
// listener's playlists anew, and Activity shows it done.
func TestMainMenuUpdatesLibrary(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	ch := posts(a)
	fake(a).playlists = func() ([]music.Playlist, error) {
		return []music.Playlist{{ID: "10", Name: "Evening Walks", Mine: true}}, nil
	}
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Sidebar Actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	clickMenuItem(t, tt, "Library")
	clickMenuItem(t, tt, "Update Cloud Library")
	until(t, ch, func() bool { return len(a.activity) == 1 && a.activity[0].state == activityCompleted })
	if len(a.mine) != 1 || a.mine[0].ID != "10" {
		t.Errorf("the listener's playlists are %+v", a.mine)
	}
}

// F1, the main menu's Help, opens the project's page.
func TestHelpOpensPage(t *testing.T) {
	var opened []string
	real := openURL
	openURL = func(url string) { opened = append(opened, url) }
	defer func() { openURL = real }()

	a := newTestApp()
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	tt.Key(0, ui.KeyF1)
	tt.Frame()
	if len(opened) != 1 || opened[0] != helpURL {
		t.Errorf("opened %q", opened)
	}
}

// With MM_FRAMES set, saves the main menu with its Library submenu open,
// light and dark.
func TestMainMenuFrames(t *testing.T) {
	dir := framesDir(t)
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		a := shellApp()
		tt := ui.NewTester(a.view, 1440, 900)
		tt.SetDark(dark)
		settled(tt)
		a.mainMenuOpen = true
		settled(tt)
		saveFrame(t, dir, "main-menu-"+mode+".png", tt.Image())
		a.libraryMenuOpen = true
		settled(tt)
		saveFrame(t, dir, "main-menu-library-"+mode+".png", tt.Image())
	}
}

// Ctrl+L, Go to Current Song's, opens the album of the song playing.
func TestGoToCurrentSongShortcut(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	tr := song("1", "一张相片")
	tr.Album = music.Album{ID: "8", Name: "迷跡波"}
	a.pl.Cue([]music.Track{tr})
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if a.route.page != pageAlbum || a.route.id != "8" {
		t.Errorf("Ctrl+L opened %+v", a.route)
	}
}
