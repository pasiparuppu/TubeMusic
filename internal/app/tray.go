package app

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"log"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
	"golang.org/x/image/vector"

	"bitchord/internal/music"
)

// The app's icon in the menu bar on macOS, as the settings choose
// (appIcons), and always in the notification area on Windows and Linux.
// While it shows, closing the window leaves the music playing there, until
// the listener quits; the icon opens the window again.

// trayTemplate is the mark of the app's icon, black on transparent for
// macOS to tint: 15.6 points wide in the menu bar's 18, at 2×, as icon
// draws it.
//
//go:embed tray/tray-template.png
var trayTemplate []byte

// trayColor is the app's icon, its tile alone, for the notification area.
//
//go:embed tray/tray.png
var trayColor []byte

// appIcons are where the app's icon shows on macOS, with their names: the
// Dock and the menu bar, the Dock alone, or the menu bar alone.
var appIcons = []struct{ id, label string }{
	{"dock-and-menubar", N("Dock and Menu Bar")},
	{"dock", N("Dock Only")},
	{"menubar", N("Menu Bar Only")},
}

// showsTray tells whether the app's icon shows in the menu bar or the
// notification area.
func showsTray(s settings) bool {
	return runtime.GOOS != "darwin" || s.AppIcon != "dock"
}

// activationPolicy is macOS's for the settings: no Dock icon for the menu
// bar alone, unless a window is open, so the listener can switch to it
// with Command-Tab and the app's menu shows.
func activationPolicy(s settings, windowOpen bool) mygo.ActivationPolicy {
	if s.AppIcon == "menubar" && !windowOpen {
		return mygo.ActivationPolicyAccessory
	}
	return mygo.ActivationPolicyRegular
}

// windowOpen tells whether the main window is open: shown or minimized, as
// the notch player doesn't count.
func (a *app) windowOpen() bool {
	return a.win != nil && (a.win.IsVisible() || a.win.IsMinimized())
}

// syncDock shows or hides the Dock icon, as the settings and the open
// windows say.
func (a *app) syncDock() {
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(activationPolicy(a.settings, a.windowOpen()))
	}
}

// changeAppIcon shows the app's icon where the settings now say, as the
// listener chose another place for it.
func (a *app) changeAppIcon() {
	a.syncDock()
	a.applyTray()
}

// applyTray adds or removes the icon in the menu bar or notification area,
// as the settings say.
func (a *app) applyTray() {
	switch show := showsTray(a.settings); {
	case show && a.tray == nil:
		icon, template := trayColor, false
		if runtime.GOOS == "darwin" {
			icon, template = trayTemplate, true
		}
		t, err := mygo.NewTray(mygo.TrayOptions{ID: "tubemusic", Icon: icon, IconIsTemplate: template, ToolTip: mygo.App.Name(), Menu: a.trayMenu()})
		if err != nil {
			log.Println("tray:", err)
			return
		}
		// Windows' left click, where the right one opens the menu.
		t.OnClick(a.showMain)
		a.tray = t
	case !show && a.tray != nil:
		a.tray.Destroy()
		a.tray = nil
	}
	a.applyPlayTray()
}

// refreshTray gives the icon its menu anew, as in another language.
func (a *app) refreshTray() {
	if a.tray != nil {
		a.tray.SetMenu(a.trayMenu())
	}
	if a.playTray != nil {
		if runtime.GOOS != "darwin" {
			a.playTray.SetMenu(a.playTrayMenu())
		}
		a.playTrayTip = ""
		a.syncPlayTray()
	}
}

// applyPlayTray adds or removes a dedicated Play/Pause icon in the menu bar
// (macOS) or notification area / system tray (Windows, Linux) using each
// platform's native tray API.
func (a *app) applyPlayTray() {
	const playTrayID = "tubemusic-play"
	switch show := showsTray(a.settings); {
	case show && a.playTray == nil:
		playing := a.pl != nil && a.pl.Playing()
		// Give Windows a clean static first tooltip so Settings > Taskbar > Other
		// system tray icons labels it clearly instead of using the restored song.
		initialTip := mygo.App.Name() + " — " + T("Play/Pause")
		opts := mygo.TrayOptions{
			ID:             playTrayID,
			Icon:           trayPlayPNG(playing),
			IconIsTemplate: true,
			ToolTip:        initialTip,
		}
		// On macOS, attaching a Menu intercepts left-clicks; keep Menu nil so
		// left-click toggles Play/Pause and right/Control-click pops the menu.
		if runtime.GOOS != "darwin" {
			opts.Menu = a.playTrayMenu()
		}
		t, err := mygo.NewTray(opts)
		if err != nil {
			log.Println("play tray:", err)
			return
		}
		t.OnClick(func() {
			if a.pl != nil {
				a.pl.TogglePlay()
				a.redraw()
			}
		})
		if runtime.GOOS == "darwin" {
			t.OnRightClick(func() {
				t.SetMenu(a.playTrayMenu())
				t.PopUpMenu()
				t.SetMenu(nil)
			})
		}
		a.playTray = t
		a.playTrayOn = playing
		a.playTrayTip = initialTip
		promotePlayTray(playTrayID)
	case !show && a.playTray != nil:
		a.playTray.Destroy()
		a.playTray = nil
		a.playTrayOn = false
		a.playTrayTip = ""
	}
}

func (a *app) currentTrack() *music.Track {
	if a.pl == nil {
		return nil
	}
	return a.pl.Current()
}

// syncPlayTray updates the Windows taskbar Play/Pause icon and tooltip when
// playback state or the current song changes.
func (a *app) syncPlayTray() {
	if a.playTray == nil || a.pl == nil {
		return
	}
	playing := a.pl.Playing()
	if playing != a.playTrayOn {
		a.playTrayOn = playing
		_ = a.playTray.SetIcon(trayPlayPNG(playing), true)
	}
	if tip := playTrayTooltip(a.pl.Current(), playing); tip != a.playTrayTip {
		a.playTrayTip = tip
		a.playTray.SetToolTip(tip)
	}
}

func playTrayTooltip(tr *music.Track, playing bool) string {
	if tr == nil || tr.Name == "" {
		return T("Play/Pause")
	}
	action := T("Play")
	if playing {
		action = T("Pause")
	}
	if ar := tr.ArtistNames(); ar != "" {
		return action + " · " + tr.Name + " — " + ar
	}
	return action + " · " + tr.Name
}

func (a *app) playTrayMenu() *mygo.Menu {
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			fn()
			a.redraw()
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: T("Play/Pause"), Click: run(func() { a.pl.TogglePlay() })},
		{Label: T("Next"), Click: run(func() { a.pl.Next() })},
		{Label: T("Previous"), Click: run(func() { a.pl.Prev() })},
		mygo.Separator(),
		{Label: Tf("Open %s", mygo.App.Name()), Click: run(a.showMain)},
	})
}

var (
	trayPlayOnce  sync.Once
	trayPlayIcon  []byte
	trayPauseIcon []byte
)

// trayPlayPNG returns a crisp 32x32 black-on-transparent PNG of Play or Pause
// for mygo's template tray icon (which Windows tints to match the taskbar).
func trayPlayPNG(playing bool) []byte {
	trayPlayOnce.Do(func() {
		trayPlayIcon = renderTrayGlyph(false, 32)
		trayPauseIcon = renderTrayGlyph(true, 32)
	})
	if playing {
		return trayPauseIcon
	}
	return trayPlayIcon
}

func renderTrayGlyph(pause bool, size int) []byte {
	s := float32(size)
	z := vector.NewRasterizer(size, size)
	poly := func(pts ...float32) {
		z.MoveTo(pts[0]*s, pts[1]*s)
		for i := 2; i < len(pts); i += 2 {
			z.LineTo(pts[i]*s, pts[i+1]*s)
		}
		z.ClosePath()
	}
	rect := func(x0, y0, x1, y1 float32) { poly(x0, y0, x1, y0, x1, y1, x0, y1) }
	if pause {
		rect(0.24, 0.17, 0.42, 0.83)
		rect(0.58, 0.17, 0.76, 0.83)
	} else {
		poly(0.27, 0.16, 0.85, 0.50, 0.27, 0.84)
	}
	alpha := image.NewAlpha(image.Rect(0, 0, size, size))
	z.Draw(alpha, alpha.Bounds(), image.Opaque, image.Point{})
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			a := alpha.AlphaAt(x, y).A
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: a})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// trayMenu is the icon's menu: the window, the player's controls,
// settings, updates, and quitting.
func (a *app) trayMenu() *mygo.Menu {
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			fn()
			a.redraw()
		}
	}
	// In front, as from the menu bar alone, where the app may not be.
	front := func(fn func()) func() {
		return func() {
			mygo.App.Focus()
			fn()
		}
	}
	name := mygo.App.Name()
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: Tf("Open %s", name), Click: run(a.showMain)},
		mygo.Separator(),
		{Label: T("Play/Pause"), Click: run(func() { a.pl.TogglePlay() })},
		{Label: T("Next"), Click: run(func() { a.pl.Next() })},
		{Label: T("Previous"), Click: run(func() { a.pl.Prev() })},
		{Label: T("Like/Unlike"), Click: run(a.likeCurrent)},
		mygo.Separator(),
		{Label: T("Settings…"), Click: run(front(a.openSettings))},
		{Label: T("Check for Updates…"), Click: run(front(checkForUpdates))},
		mygo.Separator(),
		{Label: Tf("Quit %s", name), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}
