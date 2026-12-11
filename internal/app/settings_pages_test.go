package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/local"
	"bitchord/internal/music"
)

// A folder's Remove on the settings' Files page lets the folder go.
func TestFilesPageRemovesAFolder(t *testing.T) {
	a := newTestApp()
	a.local = local.New(t.TempDir())
	addFake(a, a.local)
	keep, drop := t.TempDir(), t.TempDir()
	a.local.AddFolders(keep, drop)
	drop = a.local.Folders()[1]
	a.settingsPage = settingsFiles
	tt := ui.NewTester(a.settingsView, 780, 800)
	settled(tt)
	if err := tt.Click("Remove " + drop); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	if got := a.local.Folders(); len(got) != 1 || slices.Contains(got, drop) {
		t.Errorf("the folders are %q", got)
	}
}

// A plugin's chevron shuts its card on its settings, which stays shut as
// the page draws again, and opens it again.
func TestPluginCardShuts(t *testing.T) {
	a := newTestApp()
	s := newFakeSource("keyed")
	s.info.Name = "Keyed"
	s.info.Settings = []music.Setting{{Key: "k", Label: "API Key"}}
	addFake(a, s)
	a.enabledChanged()
	tt := pluginsView(a, 1000)
	settled(tt)
	if _, ok := tt.Find("API Key"); !ok {
		t.Fatalf("its settings don't show: %q", tt.Texts())
	}
	if err := tt.Click("Settings for Keyed"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	tt.Frame()
	if _, ok := tt.Find("API Key"); ok {
		t.Fatal("its settings still show")
	}
	if err := tt.Click("Settings for Keyed"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if _, ok := tt.Find("API Key"); !ok {
		t.Error("its settings don't show again")
	}
}

// Ctrl+, opens Settings as a page of the main window, under the transport
// bar, whose cards lead on to their pages, and Back leaves it for the page
// before.
func TestSettingsOpensInMainWindow(t *testing.T) {
	if !layered {
		t.Skip("macOS opens Settings from its menu bar")
	}
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "宝船")})
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if a.route.page != pageSettings {
		t.Fatalf("Ctrl+, showed page %d", a.route.page)
	}
	if _, ok := tt.Find("Volume"); !ok {
		t.Error("the transport bar went with the settings")
	}
	if err := tt.Click("Playback"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settingsPage != settingsPlayback {
		t.Fatalf("the Playback card showed %q", a.settingsPage)
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.route.page != pageHome {
		t.Errorf("Back went to page %d", a.route.page)
	}
}

// A click on a plugin card's header shuts and opens its body, as its
// chevron does, but a click on a control in the header is the control's.
func TestPluginHeaderToggles(t *testing.T) {
	a := newTestApp()
	s := newFakeSource("keyed")
	s.info.Name = "Keyed"
	s.info.Settings = []music.Setting{{Key: "k", Label: "API Key"}}
	lib := addFake(a, s)
	a.enabledChanged()
	tt := pluginsView(a, 1000)
	settled(tt)
	name, ok := tt.Find("Keyed")
	if !ok {
		t.Fatalf("no card: %q", tt.Texts())
	}
	tt.ClickAt(name.X+name.W/2, name.Y+name.H/2)
	settled(tt)
	if _, ok := tt.Find("API Key"); ok || !a.settingsUI().shut[lib.id] {
		t.Fatal("its settings still show")
	}
	tt.ClickAt(name.X+name.W/2, name.Y+name.H/2)
	settled(tt)
	if _, ok := tt.Find("API Key"); !ok {
		t.Fatal("its settings don't show again")
	}
	if err := tt.Click("Enable Keyed"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if a.pluginEnabled(lib) || a.settingsUI().shut[lib.id] {
		t.Errorf("on %v, shut %v", a.pluginEnabled(lib), a.settingsUI().shut[lib.id])
	}
}
