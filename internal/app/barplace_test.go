package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Off macOS, the transport bar runs along the foot of the content by
// default, the pages padded over it and under the window buttons' strip;
// chosen, it runs across the top instead.
func TestPlayerBarPlacement(t *testing.T) {
	if !layered {
		t.Skip("the player bar's place is a choice off macOS alone")
	}
	const w, h = 1440, 900
	for _, atTop := range []bool{false, true} {
		a := shellApp()
		a.settings.PlayerAtTop = atTop
		tt := ui.NewTester(a.view, w, h)
		settled(tt)
		r, ok := tt.Find("Skip Back")
		if !ok {
			t.Fatalf("at top %v: no Skip Back button", atTop)
		}
		top, bottom := a.insets(nil)
		if atTop {
			if r.Y+r.H > transportBarHeight {
				t.Errorf("bar at top: Skip Back at %v, below the bar's %v", r, transportBarHeight)
			}
			if top != transportBarHeight || bottom != 0 {
				t.Errorf("bar at top: insets %v, %v", top, bottom)
			}
		} else {
			if r.Y < h-transportBarHeight {
				t.Errorf("bar at bottom: Skip Back at %v, above the bar's top %v", r, h-transportBarHeight)
			}
			if top != buttonsHeight || bottom != transportBarHeight {
				t.Errorf("bar at bottom: insets %v, %v", top, bottom)
			}
		}
	}
}

// The bar is at the foot until the listener moves it.
func TestPlayerBarAtBottomByDefault(t *testing.T) {
	if defaultSettings().PlayerAtTop {
		t.Error("the player bar is at the top by default")
	}
}
