package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
	"bitchord/internal/plugin"
)

// Installing a plugin shows it on the settings' General page, marked, until
// the listener leaves the page.
func TestInstallShowsThePlugin(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "plugin.json"), []byte(`{"id":"shown","name":"Shown"}`), 0o644)
	os.WriteFile(filepath.Join(src, "index.js"), []byte(""), 0o644)
	was := fetchPlugin
	defer func() { fetchPlugin = was }()
	fetchPlugin = func(_, dir string) (*plugin.Pending, error) { return plugin.Open(src, dir) }
	a := newTestApp()
	ch := posts(a)
	a.settingsPage = settingsPlayback
	tt := ui.NewTester(a.settingsView, 780, 800)
	tt.Frame()
	a.installRepo("x/shown")
	runPost(t, ch)
	settled(tt)
	if err := tt.Click("Install Shown"); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	until(t, ch, func() bool { return a.installer.marked == "shown" })
	tt.Frame()
	if a.settingsPage != settingsGeneral {
		t.Errorf("the settings show %q, not the plugins", a.settingsPage)
	}
	if _, ok := tt.Find("Enable Shown"); !ok {
		t.Errorf("the plugin isn't on the page: %q", tt.Texts())
	}

	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.installer.marked != "" {
		t.Error("still marked after leaving the page")
	}
	settled(tt)
}

// A plugin installed below the fold scrolls into view.
func TestInstalledScrollsIntoView(t *testing.T) {
	a := newTestApp()
	for i := range 10 {
		s := newFakeSource(fmt.Sprintf("p%d", i))
		s.info.Name = fmt.Sprintf("P%d", i)
		s.info.Settings = []music.Setting{{Key: "k", Label: "Key"}, {Key: "r", Label: "Region", Help: fmt.Sprintf("Help %d", i)}}
		addFake(a, s)
	}
	a.enabledChanged()
	last := a.allLibs[len(a.allLibs)-1]
	const h = 800
	tt := pluginsView(a, h)
	settled(tt)
	a.showInstalled(last.id)
	settled(tt)
	head, ok1 := tt.Find("Enable " + last.name())
	foot, ok2 := tt.Find("Help 9")
	if !ok1 || !ok2 {
		t.Fatalf("the card isn't there: %q", tt.Texts())
	}
	if head.Y < 0 || foot.Y+foot.H > h {
		t.Errorf("the card runs from %v to %v, outside the window", head.Y, foot.Y+foot.H)
	}
}
