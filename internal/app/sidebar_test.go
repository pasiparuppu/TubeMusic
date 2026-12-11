package app

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// The Playlists header hides the playlists under it, the listener's and
// those they saved, without changing the page or the queue, and Enter on
// it shows them again.
func TestSidebarPlaylistCollapse(t *testing.T) {
	shellOffMac(t)
	a := editTestApp()
	a.pl.Cue(a.playlists["10"].Tracks)
	before := a.route
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()

	if err := tt.Click("Playlists"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, row := range []string{"睡前", "飙升榜"} {
		if _, ok := tt.Find(row); ok {
			t.Errorf("the closed section still lists %s", row)
		}
	}
	if a.route != before || len(a.pl.Queue()) != 2 || len(a.mine) != 2 || len(a.saved) != 1 {
		t.Error("closing the section changed the page, queue or playlists")
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if err := tt.Click("飙升榜"); err != nil {
		t.Fatalf("the playlist shown again cannot be opened: %v", err)
	}
	tt.Frame()
	if a.route != (route{page: pagePlaylist, src: "fake", id: "20"}) {
		t.Errorf("opened %+v, want playlist 20", a.route)
	}
}

// The Playlists section's + starts a new playlist with the section closed,
// without opening it.
func TestNewPlaylistInCollapsedSidebar(t *testing.T) {
	shellOffMac(t)
	a := editTestApp()
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Playlists"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("New"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.naming.open {
		t.Error("the plus did not open the naming dialog")
	}
	if !a.mineCollapsed {
		t.Error("the plus also opened the section")
	}
}

// On a wide window the hamburger folds the docked pane to its rail, which
// lists no Library pages, and opens it again.
func TestHamburgerFoldsDockedPane(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if _, ok := tt.Find("Liked Songs"); !ok {
		t.Fatal("the docked pane lists no Liked Songs")
	}
	if err := tt.Click("Close Navigation"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if _, ok := tt.Find("Liked Songs"); ok {
		t.Error("the rail lists the Library's pages")
	}
	if a.paneOpen {
		t.Error("the pane opened over the content on a wide window")
	}
	if err := tt.Click("Open Navigation"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if _, ok := tt.Find("Liked Songs"); !ok {
		t.Error("the hamburger didn't dock the pane again")
	}
}

// On a narrow window the hamburger opens the pane over the content, and a
// click on the content beside it, Escape, or a page opened in it closes it.
func TestOverlayPaneCloses(t *testing.T) {
	shellOffMac(t)
	for _, how := range []string{"click outside", "escape", "navigate"} {
		a := newTestApp()
		tt := ui.NewTester(a.view, 1100, 800)
		tt.Frame()
		if _, ok := tt.Find("Saved Albums"); ok {
			t.Fatal("a narrow window docks the pane")
		}
		if err := tt.Click("Open Navigation"); err != nil {
			t.Fatal(err)
		}
		settled(tt)
		if _, ok := tt.Find("Saved Albums"); !ok || !a.paneOpen {
			t.Fatalf("%s: the hamburger didn't open the pane", how)
		}
		switch how {
		case "click outside":
			tt.ClickAt(800, 400)
		case "escape":
			// Away from the hamburger, whose tip Escape would close first.
			tt.Move(800, 400)
			tt.Key(0, ui.KeyEscape)
		case "navigate":
			if err := tt.Click("Liked Songs"); err != nil {
				t.Fatal(err)
			}
			if a.route.page != pageLiked {
				t.Errorf("%s: opened %+v", how, a.route)
			}
		}
		settled(tt)
		if a.paneOpen {
			t.Errorf("%s: the pane stays open", how)
		}
		if _, ok := tt.Find("Saved Albums"); ok {
			t.Errorf("%s: the pane still shows", how)
		}
	}
}

// The rail's search button opens the pane with the focus in its box, so
// typing searches.
func TestRailSearchFocusesBox(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	tt := ui.NewTester(a.view, 1100, 800)
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("迷星叫")
	tt.Frame()
	if !a.paneOpen || a.query != "迷星叫" {
		t.Errorf("pane open %v, field %q", a.paneOpen, a.query)
	}
}

// The rail's Library drops its pages beside it, and one chosen opens and
// puts the flyout away.
func TestRailLibraryFlyout(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	tt := ui.NewTester(a.view, 1100, 800)
	tt.Frame()
	if err := tt.Click("Library"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Saved Albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.route.page != pageSavedAlbums || a.libraryFlyout {
		t.Errorf("on %+v, flyout open %v", a.route, a.libraryFlyout)
	}
}

// The pane's back button shows once there is a page to go back to, in the
// open pane and the rail alike, and goes to it.
func TestPaneBackButton(t *testing.T) {
	for _, width := range []int{1400, 1100} {
		a := newTestApp()
		tt := ui.NewTester(a.view, width, 800)
		tt.Frame()
		if _, ok := tt.Find("Back"); ok {
			t.Fatalf("at %v: a back button without history", width)
		}
		a.open(route{page: pageLiked})
		tt.Frame()
		if err := tt.Click("Back"); err != nil {
			t.Fatalf("at %v: %v", width, err)
		}
		tt.Frame()
		if a.route.page != pageHome {
			t.Errorf("at %v: back went to %+v", width, a.route)
		}
	}
}

// The main menu's Next skips to the next song, and its volume items, as
// Ctrl with Up and Down, raise and lower the volume.
func TestMainMenuControls(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "一张相片"), song("2", "宝船")})
	a.volume = 0.5
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Sidebar Actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" || a.mainMenuOpen {
		t.Fatalf("playing %+v, menu open %v", cur, a.mainMenuOpen)
	}
	tt.Click("Sidebar Actions")
	tt.Frame()
	if err := tt.Click("Decrease Volume"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.volume != 0.4 {
		t.Errorf("volume %v after the menu lowered it", a.volume)
	}
	tt.Key(ui.Cmd, ui.KeyUp)
	tt.Key(ui.Cmd, ui.KeyUp)
	tt.Frame()
	if a.volume < 0.59 || a.volume > 0.61 {
		t.Errorf("volume %v after Ctrl+Up twice", a.volume)
	}
}

// Space pauses after the main menu opened the full-screen player: the menu
// gives the focus back to its button, which would take Space as a click
// and open the menu again.
func TestSpaceAfterFullScreenFromMenu(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	a.pl.Cue([]music.Track{song("7", "宝船", "DOUDOU")})
	a.pl.SetLyrics(nil)
	out := audio.NewPlayer(&silence{})
	out.SetVolume(0)
	out.Play()
	a.pl.Attach(out)
	defer out.Close()

	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Sidebar Actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Full-Screen Player"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !a.nowPlaying {
		t.Fatal("the full-screen player did not open")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.pl.Playing() || a.mainMenuOpen {
		t.Errorf("Space: playing %v, menu open %v", a.pl.Playing(), a.mainMenuOpen)
	}
}

// Library's More turns one of its items off, which the pane then leaves
// out, and on again, and the choice outlasts the app.
func TestLibraryMoreHidesItems(t *testing.T) {
	shellOffMac(t)
	if path, err := sidebarPath(); err == nil {
		defer os.Remove(path)
	}
	a := newTestApp()
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if _, ok := tt.Find("Liked Songs"); !ok {
		t.Fatal("no Liked Songs under Library")
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	toggle := func() {
		t.Helper()
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "Liked Songs")
		if !ok {
			t.Fatal("no switch for Liked Songs")
		}
		tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
		tt.Frame()
	}
	toggle()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Liked Songs"); ok {
		t.Error("Liked Songs still listed once turned off")
	}
	if b := newTestApp(); !b.hiddenInLibrary()[libraryKey(sidebarItem{route: route{page: pageLiked}})] {
		t.Error("the choice wasn't kept")
	}
	toggle()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Liked Songs"); !ok {
		t.Error("Liked Songs not listed again once turned on")
	}
}
