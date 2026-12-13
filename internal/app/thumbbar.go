package app

// The buttons under the main window's thumbnail, as the pointer rests on
// its taskbar button on Windows: Previous, Play or Pause, and Next, as
// media players have. Elsewhere there are none (thumbbar_other.go).

// thumbCmd is a button of the thumbnail's toolbar.
type thumbCmd int

const (
	thumbPrev thumbCmd = iota
	thumbPlayPause
	thumbNext
)

// setupThumbBar puts the buttons under the main window's thumbnail and has
// them drive the player.
func (a *app) setupThumbBar() {
	if a.win == nil {
		return
	}
	a.thumbBar = newThumbBar(a.win, func(cmd thumbCmd) {
		switch cmd {
		case thumbPrev:
			a.pl.Prev()
		case thumbPlayPause:
			a.pl.TogglePlay()
		case thumbNext:
			a.pl.Next()
		}
		a.redraw()
	})
	a.syncThumbBar()
}

// syncThumbBar shows Play or Pause as the player plays, and the buttons
// greyed out while nothing's in it.
func (a *app) syncThumbBar() {
	if a.thumbBar == nil || a.pl == nil {
		return
	}
	a.thumbBar.set(a.pl.Current() != nil, a.pl.Playing())
}
