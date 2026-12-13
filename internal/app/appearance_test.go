package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The Appearance page holds the theme and, off macOS, where the player bar
// shows.
func TestAppearancePage(t *testing.T) {
	a := newTestApp()
	a.settingsPage = settingsAppearance
	tt := ui.NewTester(a.settingsView, 780, 640)
	settled(tt)
	if !tt.HasText("Theme") || !tt.HasText("Use System Setting") {
		t.Fatal("no theme on the Appearance page")
	}
	if tt.HasText("Player Position") != layered {
		t.Errorf("Player Position shown %v, want %v", tt.HasText("Player Position"), layered)
	}
}

// General no longer holds the player's position: Appearance does.
func TestGeneralPageHasNoPlayerPosition(t *testing.T) {
	a := newTestApp()
	a.settingsPage = settingsGeneral
	tt := ui.NewTester(a.settingsView, 780, 640)
	settled(tt)
	if tt.HasText("Player Position") {
		t.Error("Player Position still on the General page")
	}
}

// A theme chosen is kept; one that isn't a theme falls back to the system's.
func TestValidAppearance(t *testing.T) {
	for _, s := range []string{"system", "light", "dark"} {
		if !validAppearance(s) {
			t.Errorf("%q isn't a theme", s)
		}
	}
	if validAppearance("sepia") || validAppearance("") {
		t.Error("an unknown theme passes")
	}
}
