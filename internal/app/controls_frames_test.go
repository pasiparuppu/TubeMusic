package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// appearances are the light and the dark appearance, by name.
var appearances = []struct {
	name string
	dark bool
}{{"light", false}, {"dark", true}}

// With MM_FRAMES set, saves the controls of ui_kit.go and controls.go side by
// side: buttons at rest, hovered and disabled, a switch, a combo box, a text
// box, a segmented control, a pivot's headers and an expander, then the combo
// box open, in the light and the dark.
func TestControlsFrames(t *testing.T) {
	dir := framesDir(t)
	for _, ap := range appearances {
		on, off, open := true, false, true
		text, choice := "Text", "Medium"
		seg, tab := 1, 0
		tt := ui.NewTester(func(c *ui.Context) {
			th := *c.Theme()
			p := paletteFor(&th)
			useFluent(&th, p)
			c.SetTheme(&th)
			c.Root().Background(settingsPageColor(p))
			ui.Column(c).Padding(24).Gap(16).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					accentButton(c.Key("accent"), nil, "Accent", p, false)
					accentButton(c.Key("accent-off"), nil, "Disabled", p, true)
					standardButton(c.Key("standard"), iconPlus, "Standard", p)
					textButton(c.Key("text-off"), "Disabled", p, true)
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					pillStandardButton(c.Key("pill-std"), iconShuffle, "Shuffle", p)
					iconButton(c.Key("round16"), iconMore, 16, p.text, "More")
					iconButton(c.Key("round24"), iconHeart, 24, p.text, "Like")
				})
				ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
					fluentSwitch(c.Key("on"), &on, false, p)
					fluentSwitch(c.Key("off"), &off, false, p)
					comboBox(c.Key("combo"), &choice, []string{"Low", "Medium", "High"}, p)
					textBox(c.Key("text"), &text, p).Width(160)
					progressRing(c, 32, p.faint)
				})
				ui.Row(c).Gap(24).AlignItems(ui.Center).Children(func() {
					segmented(c.Key("seg"), &seg, "All", "Songs", "Albums")
					pivotHeaders(c.Key("pivot"), &tab, p, "Details", "Artwork", "Lyrics")
				})
				ui.Column(c).Width(560).Children(func() {
					settingsExpander(c, p, &open, "Expander", "What it holds shows below it", "Current", func() {
						ui.Text(c, "Inside the expander")
					})
				})
			})
		}, 640, 440)
		tt.SetScale(2)
		tt.SetDark(ap.dark)
		settled(tt)
		// Hover the standard button, to see its state.
		if r, ok := tt.Find("Standard"); ok {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			settled(tt)
		}
		saveFrame(t, dir, "controls-"+ap.name+".png", tt.Image())
		// Open the combo box, its choice over it.
		if err := tt.Click("Medium"); err != nil {
			t.Fatal(err)
		}
		settled(tt)
		saveFrame(t, dir, "controls-combo-"+ap.name+".png", tt.Image())
	}
}

// With MM_FRAMES set, saves the menu behind a song's dots in Now Playing,
// open, and the song's menu with the pointer on Share, a moment into its
// coming in, in the light and the dark.
func TestSongMenuFrames(t *testing.T) {
	dir := framesDir(t)
	for _, ap := range appearances {
		a := newTestApp()
		a.settings.Appearance = ap.name
		tracks := framesTracks(a)
		tr := tracks[0]
		tr.URL = "https://example.com/song/1"
		a.pl.Cue([]music.Track{tr})
		a.nowPlaying = true
		tt := ui.NewTester(a.view, 1180, 780)
		tt.SetDark(ap.dark)
		settled(tt)
		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		saveFrame(t, dir, "songmenu-opening-"+ap.name+".png", tt.Image())
		settled(tt)
		if r, ok := tt.Find("Share"); ok {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			settled(tt)
		}
		saveFrame(t, dir, "songmenu-"+ap.name+".png", tt.Image())
	}
}

// With MM_FRAMES set, saves the dialog asking for a repository to install a
// plugin from, a moment into its coming in and at rest, in the light and the
// dark.
func TestInstallDialogFrames(t *testing.T) {
	dir := framesDir(t)
	for _, ap := range appearances {
		a := newTestApp()
		tt := pluginsView(a, 780)
		tt.SetDark(ap.dark)
		settled(tt)
		a.askForRepo()
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		saveFrame(t, dir, "dialog-opening-"+ap.name+".png", tt.Image())
		settled(tt)
		saveFrame(t, dir, "dialog-"+ap.name+".png", tt.Image())
	}
}

// With MM_FRAMES set, saves the settings window on its main page and the
// pages under it, a card under the pointer, and a combo box open, in the
// light and the dark.
func TestSettingsFrames(t *testing.T) {
	dir := framesDir(t)
	checks, downloads, checked := true, false, 0
	defer fakeUpdater(&checks, &downloads, &checked)()
	for _, ap := range appearances {
		a := newTestApp()
		a.updates = true
		tt := ui.NewTester(a.settingsView, 780, 640)
		tt.SetDark(ap.dark)
		for _, page := range []string{settingsMain, settingsGeneral, settingsAppearance, settingsPlayback, settingsFiles, settingsAdvanced} {
			a.settingsPage = page
			settled(tt)
			name := page
			if name == "" {
				name = "main"
			}
			saveFrame(t, dir, fmt.Sprintf("settings-%s-%s.png", name, ap.name), tt.Image())
		}
		a.settingsPage = settingsMain
		settled(tt)
		if r, ok := tt.Find("Playback"); ok {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			settled(tt)
			saveFrame(t, dir, "settings-hover-"+ap.name+".png", tt.Image())
		}
		a.settingsPage = settingsPlayback
		settled(tt)
		if err := tt.Click("High"); err != nil {
			t.Fatal(err)
		}
		settled(tt)
		saveFrame(t, dir, "settings-combo-"+ap.name+".png", tt.Image())
		tt.Key(0, ui.KeyEscape)
		settled(tt)
	}
}
