package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
	"bitchord/internal/plugin"
)

// Escape puts away the dialog asking about a plugin on its way in, which
// forgets the plugin, as Cancel does.
func TestEscapePutsInstallDialogAway(t *testing.T) {
	a := newTestApp()
	a.installer.open = true
	a.installer.pending = &plugin.Pending{Manifest: plugin.Manifest{ID: "radio", Name: "Radio"}}
	tt := pluginsView(a, 800)
	settled(tt)
	if _, ok := tt.Find("Install Radio"); !ok {
		t.Fatalf("the dialog isn't up: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	settled(tt)
	if a.installer.open || a.installer.pending != nil {
		t.Errorf("open %v, still asks about %v", a.installer.open, a.installer.pending)
	}
}

// The menu behind a song's dots, drawn in the window, is chosen from with
// the keys as the system's is: Down goes to its first item, and Enter
// chooses it.
func TestSongMenuByKeys(t *testing.T) {
	a := newTestApp()
	// A song with nothing to do but Get Info, which comes first then.
	without(a, "stream", "addToPlaylist", "like")
	tr := song("1859", "宝船", "DOUDOU")
	tr.Unavailable = true
	a.pl.Cue([]music.Track{tr})
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settled(tt)
	if got := a.infoTrack(); !a.info.open || got == nil || got.ID != tr.ID {
		t.Errorf("the Info Panel shows %+v, open %v", got, a.info.open)
	}
	if tt.Menu() != nil {
		t.Errorf("the menu stays: %q", tt.Menu())
	}
}

// settingsSwitchX is the middle of the switch at the end of a settings card,
// across a settings window w wide: the card's end, the page's inset in from
// the window's, less its padding, the control's margin and half a switch.
func settingsSwitchX(w float32) float32 { return w - settingsInsetEnd - 8 - 10 - 20 }
