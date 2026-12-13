package app

import (
	"runtime"

	"github.com/egoist/mygo"
)

// The Dock icon's menu on macOS, as Music's: what plays, then Play or
// Pause, Next, Previous, and Like or Unlike, above the system's items. It's
// macOS's answer to Windows' buttons under the taskbar thumbnail
// (thumbbar.go).

// dockMenuState is what the Dock menu shows, to make it anew only as that
// changes.
type dockMenuState struct {
	id, name, artists string
	playing, liked    bool
}

// syncDockMenu shows the player as it is now in the Dock icon's menu. It
// runs with each redraw, which follows each change: what plays, whether it
// plays, whether it's liked.
func (a *app) syncDockMenu() {
	// Not without the window, as in tests, where there's no app to ask.
	if runtime.GOOS != "darwin" || a.pl == nil || a.win == nil {
		return
	}
	s := dockMenuState{playing: a.pl.Playing()}
	tr := a.pl.Current()
	if tr != nil {
		s.id, s.name, s.artists, s.liked = tr.ID, tr.Name, tr.ArtistNames(), a.isLiked(tr)
	}
	if a.dockMenu != nil && *a.dockMenu == s {
		return
	}
	a.dockMenu = &s
	mygo.App.Dock.SetMenu(a.dockMenuOf(s, tr != nil))
}

// refreshDockMenu makes the Dock menu anew, as in another language.
func (a *app) refreshDockMenu() {
	a.dockMenu = nil
	a.syncDockMenu()
}

func (a *app) dockMenuOf(s dockMenuState, hasTrack bool) *mygo.Menu {
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			fn()
			a.redraw()
		}
	}
	var items []*mygo.MenuItem
	if hasTrack {
		items = append(items, &mygo.MenuItem{Label: s.name, Disabled: true})
		if s.artists != "" {
			items = append(items, &mygo.MenuItem{Label: s.artists, Disabled: true})
		}
		items = append(items, mygo.Separator())
	}
	play := T("Play")
	if s.playing {
		play = T("Pause")
	}
	like := T("Like")
	if s.liked {
		like = T("Unlike")
	}
	items = append(items,
		&mygo.MenuItem{Label: play, Disabled: !hasTrack, Click: run(func() { a.pl.TogglePlay() })},
		&mygo.MenuItem{Label: T("Next"), Disabled: !hasTrack, Click: run(func() { a.pl.Next() })},
		&mygo.MenuItem{Label: T("Previous"), Disabled: !hasTrack, Click: run(func() { a.pl.Prev() })},
		mygo.Separator(),
		&mygo.MenuItem{Label: like, Disabled: !hasTrack, Click: run(a.likeCurrent)},
	)
	return mygo.NewMenu(items)
}
