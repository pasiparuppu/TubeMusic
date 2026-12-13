package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// shellApp is an app with a listener's playlists and a song cued, on one of
// the playlists' page.
func shellApp() *app {
	a := newTestApp()
	a.account = &music.Account{ID: "1", Name: "Alex"}
	tracks := framesTracks(a)
	a.mine = []music.Playlist{
		{ID: "10", Name: "Evening Walks", ImageURL: "cover:0", Mine: true},
		{ID: "11", Name: "Focus", ImageURL: "cover:1", Mine: true},
	}
	a.saved = []music.Playlist{{ID: "20", Name: "Staff Picks", ImageURL: "cover:2", Saved: true}}
	a.playlists["10"] = &music.Playlist{ID: "10", Name: "Evening Walks", Owner: "Alex", Description: "For the long way home.", ImageURL: "cover:0", Mine: true, Tracks: tracks}
	a.route = route{page: pagePlaylist, src: "fake", id: "10"}
	a.pl.Cue(tracks)
	return a
}

// With MM_FRAMES set, saves the main window with the pane docked, as a
// rail, and open over the content from the rail, light and dark.
func TestShellFrames(t *testing.T) {
	dir := framesDir(t)
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		for _, shot := range []struct {
			name string
			w, h int
			set  func(a *app)
		}{
			{"docked", 1440, 900, nil},
			{"rail", 1100, 800, nil},
			{"overlay", 1100, 800, func(a *app) { a.paneOpen = true }},
			{"menu", 1440, 900, func(a *app) { a.mainMenuOpen = true }},
			{"library-edit", 1440, 900, func(a *app) { a.libraryEditOpen = true }},
			{"side", 1440, 900, func(a *app) { a.sidePane = sideQueue }},
			{"side-narrow", 1100, 800, func(a *app) { a.sidePane = sideLyrics }},
			{"back", 1440, 900, func(a *app) { a.open(route{page: pageLiked}) }},
			{"back-rail", 1100, 800, func(a *app) { a.open(route{page: pageLiked}) }},
			{"bar-top", 1440, 900, func(a *app) { a.settings.PlayerAtTop = true }},
			{"bar-top-side", 1100, 800, func(a *app) { a.settings.PlayerAtTop, a.sidePane = true, sideQueue }},
			{"side-narrow-bottom", 1100, 800, func(a *app) { a.sidePane = sideQueue }},
		} {
			a := shellApp()
			tt := ui.NewTester(a.view, shot.w, shot.h)
			tt.SetDark(dark)
			settled(tt)
			if shot.set != nil {
				shot.set(a)
				settled(tt)
			}
			saveFrame(t, dir, "shell-"+shot.name+"-"+mode+".png", tt.Image())
		}
		// On their way: a page coming in, the pane folding to the rail,
		// the account's flyout, and the selection indicator stretching to
		// Home and shrinking there.
		for _, shot := range []struct {
			name string
			act  func(a *app, tt *ui.Tester)
		}{
			{"entering", func(a *app, tt *ui.Tester) { a.open(route{page: pageHome}) }},
			{"folding", func(a *app, tt *ui.Tester) { tt.Click("Close Navigation") }},
			{"account", func(a *app, tt *ui.Tester) { tt.Click("Alex") }},
			{"indicator-stretching", func(a *app, tt *ui.Tester) { tt.Click("Home") }},
			{"indicator-shrinking", func(a *app, tt *ui.Tester) {
				tt.Click("Home")
				tt.Frame()
				tt.Advance(250 * time.Millisecond)
			}},
		} {
			a := shellApp()
			tt := ui.NewTester(a.view, 1440, 900)
			tt.SetDark(dark)
			settled(tt)
			shot.act(a, tt)
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
			saveFrame(t, dir, "shell-"+shot.name+"-"+mode+".png", tt.Image())
		}
	}
}
