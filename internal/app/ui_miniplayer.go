package app

import (
	"encoding/json"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// The mini player is a small window of
// its own, always dark (RequestedTheme Dark) and kept on top, which stands
// in for the main window while it shows. Its height follows what it shows,
// as its CommonStates: Default, the cover small at its start over the
// controls; AlbumView, the cover filling the window and the controls fading
// in over it under the pointer; and Expanded, the lyrics or the queue
// between the display and the controls. In DIPs.
const (
	miniWidth          = 350 // MiniPlayerControl's Width
	miniDefaultHeight  = 160 // DefaultHeight
	miniAlbumHeight    = 350 // AlbumViewHeight, and ArtworkDimensionExpanded
	miniExpandedHeight = 640 // ExpandedHeight
	// miniArt is the cover's side in the Default view (ArtworkDimension),
	// miniArtInset how far in from the corner it sits (ArtworkMargin), and
	// miniLCD how tall the now-playing display is: the cover and its
	// margins.
	miniArt      = 60
	miniArtInset = 16
	miniLCD      = miniArtInset + miniArt + 4
	// miniPlaceholderInset is how far in PlaceHolderArtwork sits, nothing
	// playing (its Margin, 12 where the cover's is 16).
	miniPlaceholderInset = 12
	// miniDrop is how far the display and the transport move down while
	// the window is low on its display (the Bottom VerticalAlignment
	// state: LCD's top margin, and TransportGrid's bottom one, 6.5).
	miniDrop = 6.5
	// miniColumn is how wide the display's columns on either side of the
	// titles are.
	miniColumn = 76
	// The titles are two rows TickerTapeHeight tall in 15, their foot 12 up
	// from the display's in the Default view, and 85 up from the window's
	// in the AlbumView.
	miniTapeHeight = 20
	miniTitleSize  = 15
	miniTitleFoot  = 12
	miniAlbumFoot  = 85
	// The controls at the foot: the progress, 20 tall, over the transport,
	// 42, 14 in from the sides and 16 up from the foot.
	miniTimesRow      = 20
	miniTransportRow  = 42
	miniControlsInset = 14
	miniControlsFoot  = 16
	miniControls      = miniTimesRow + miniTransportRow
	// miniTrack is how tall the Scrubber's track is.
	miniTrack = 4
	// miniSide is the width of the transport row's ends, the volume and the
	// song's menu at its start and the lyrics and the queue at its end.
	miniSide = 90
	// The caption buttons, 40 by 28 (WindowCaptionButtonStyle).
	miniCaptionW = 40
	miniCaptionH = 28
)

// The mini player's colors, always the dark ones: the text ramp, and what
// its buttons fill with under the pointer and pressed (TextFillColorQuinary
// and Quaternary), as its BottomContent's resources have them.
var (
	miniPrimary    = designDark.textPrimary
	miniSecondary  = designDark.textSecondary
	miniTertiary   = designDark.textTertiary
	miniQuaternary = argb("#1AFFFFFF")
	miniQuinary    = argb("#0CFFFFFF")
	// The caption buttons: SubtleFillColorSecondary under the pointer and
	// Tertiary pressed, the glyph WindowCaptionForegroundDisabled then; the
	// close button red.
	captionHover        = argb("#0FFFFFFF")
	captionPressed      = argb("#0AFFFFFF")
	captionCloseHover   = argb("#FFC42B1C")
	captionClosePressed = argb("#E6C42B1C")
)

// Motion of the mini player.
var (
	// miniArtMotion grows the cover into the AlbumView and shrinks it back
	// (CubicEase EaseOut over ControlNormalAnimationDuration).
	miniArtMotion = ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.CubicBezier(0.215, 0.61, 0.355, 1)}
	// miniFade brings the AlbumView's controls in as the pointer comes over
	// it and takes them away as it leaves (AlbumViewPointerHover and Out).
	miniFade = ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.Linear, NonMotion: true}
	// captionFade fades the caption buttons in and out (NormalFade).
	captionFade = ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.CubicBezier(0, 0.35, 0.15, 1), NonMotion: true}
)

// openMiniPlayer switches to the mini player: its window shows, made the
// first time, and the main window hides.
func (a *app) openMiniPlayer() {
	if !a.miniOpen {
		a.miniOpen = true
		a.volumeOpen = false // the flyout of the window that hides
		a.keepMini()
	}
	if a.win == nil {
		return // no windows, as in tests
	}
	a.hookMain()
	if a.miniWin == nil {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:          Tf("%s Mini Player", mygo.App.Name()),
			Width:          miniWidth,
			Height:         a.miniHeight(),
			UseContentSize: true,
			// Where it was left, kept apart from the main window's.
			StateKey: "mini",
			// It draws its own caption buttons, which fade with the pointer
			// (CustomCaptionButtons), and its height follows what it shows.
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			DisableResize:     true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			AlwaysOnTop:       a.settings.MiniOnTop, // KeepMiniplayerOnTop
			AutoHideMenuBar:   true,
			BackgroundColor:   "#282828", // PaneBackgroundBrush, dark
			Content:           ui.View(a.miniView),
		})
		a.miniWin, a.miniH = w, 0
		w.OnClosed(func() {
			if a.miniWin == w {
				a.miniWin = nil
			}
			// Closed by the system, as with Alt+F4: back to the main window.
			if a.miniOpen && !a.quitting {
				a.closeMiniPlayer()
			}
		})
	}
	a.fitMini()
	a.saveWindowState()
	a.miniWin.Show()
	a.miniWin.Focus()
	a.win.Hide()
}

// closeMiniPlayer switches back from the mini player to the main window.
func (a *app) closeMiniPlayer() {
	if !a.miniOpen {
		return
	}
	a.leaveMini()
	a.showMain()
}

// toggleMiniPlayer switches to the mini player, or back from it.
func (a *app) toggleMiniPlayer() {
	if a.miniOpen {
		a.closeMiniPlayer()
	} else {
		a.openMiniPlayer()
	}
}

// miniFullScreen is the mini player's ShowFullScreenPlayer: back to the
// main window, Now Playing open over it.
func (a *app) miniFullScreen() {
	a.closeMiniPlayer()
	a.openFullScreenPlayer()
}

// leaveMini closes the mini player's window, leaving the main window as it
// is.
func (a *app) leaveMini() {
	a.miniOpen = false
	a.volumeOpen = false
	a.keepMini()
	if w := a.miniWin; w != nil {
		a.miniWin = nil
		w.Close()
	}
}

// hookMain makes the main window, shown in any way, as from the tray or
// the Dock, close the mini player it stood in for.
func (a *app) hookMain() {
	if a.miniHooked {
		return
	}
	a.miniHooked = true
	a.win.OnShow(func() {
		if a.miniOpen {
			a.leaveMini()
		}
	})
}

// miniShortcuts are the main window's keys of the mini player: Ctrl+Shift+M
// switches to it.
func (a *app) miniShortcuts(c *ui.Context) {
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyM, a.openMiniPlayer)
}

// miniHeight is how tall the mini player's window is for what it shows.
func (a *app) miniHeight() int {
	switch {
	case a.miniPane != sideNone:
		return miniExpandedHeight
	case a.miniAlbum && a.pl.Current() != nil:
		return miniAlbumHeight
	}
	return miniDefaultHeight
}

// fitMini gives the mini player's window the height of what it shows at
// once, as it opens. Low on its display it grows up, its foot staying
// where it is; else down from its top (the VerticalAlignment states).
func (a *app) fitMini() {
	h := a.miniHeight()
	w := a.miniWin
	if w == nil || h == a.miniH {
		return
	}
	a.miniH = h
	w.SetContentBounds(miniPlace(w.ContentBounds(), h))
}

// miniPlace is where the mini player's window, at r, goes to be h tall:
// up from its foot low on its display, else down from its top, and kept
// on the display.
func miniPlace(r mygo.Rectangle, h int) mygo.Rectangle {
	work := mygo.Screen.DisplayMatching(r).WorkArea
	if miniLow(r) {
		r.Y += r.Height - h
	}
	r.Width, r.Height = miniWidth, h
	if work.Height >= h {
		r.Y = max(work.Y, min(r.Y, work.Y+work.Height-h))
	}
	return r
}

// miniLow tells whether the mini player's window, at r, is low on its
// display: its middle below the display's. Then it grows up from its foot,
// and its display and transport sit miniDrop lower.
func miniLow(r mygo.Rectangle) bool {
	work := mygo.Screen.DisplayMatching(r).WorkArea
	return r.Height > 0 && r.Y+r.Height/2 > work.Y+work.Height/2
}

// miniDropBy is how far the display and the transport sit lower, as the
// window is low on its display or not.
func (a *app) miniDropBy() float32 {
	if a.miniWin != nil && miniLow(a.miniWin.ContentBounds()) {
		return miniDrop
	}
	return 0
}

// miniHeightMotion is how MainGrid's height goes from one CommonStates
// height to another: over ControlNormalAnimationDuration, along KeySpline
// 0,0.35 0.15,1.
var miniHeightMotion = ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.CubicBezier(0, 0.35, 0.15, 1)}

// miniGrow is the window's way from one height to another: where it was,
// where it goes, and since when, zero once it's there.
type miniGrow struct {
	from, to mygo.Rectangle
	start    time.Time
}

// growMini takes the mini player's window to the height of what it shows,
// as MainGrid's height follows CommonStates and the window follows it
// (AutoResizeWindow): up from its foot low on its display, else down from
// its top. The window moves between frames, from a goroutine of its own,
// as the frame it resizes in is not shown: each step draws the view at the
// window's new size. root keeps the way.
func (a *app) growMini(c *ui.Context, root ui.Element) {
	w := a.miniWin
	if w == nil || a.miniH == 0 {
		return
	}
	g := ui.Local(root, "grow", func() miniGrow { return miniGrow{} })
	h := a.miniHeight()
	if h == g.to.Height {
		return
	}
	if h == a.miniH {
		// There already, as fitMini put it.
		*g = miniGrow{to: w.ContentBounds()}
		return
	}
	from := w.ContentBounds()
	running := !g.start.IsZero()
	*g = miniGrow{from: from, to: miniPlace(from, h), start: time.Now()}
	if c.Preferences().ReduceMotion {
		g.start = time.Time{}
		a.miniH = h
		w.SetContentBounds(g.to)
		return
	}
	if running {
		return // the goroutine follows the new way
	}
	go func() {
		for done := false; !done; time.Sleep(8 * time.Millisecond) {
			mygo.RunOnMain(func() { done = a.stepMini(w, g) })
		}
	}()
}

// stepMini moves the mini player's window w a step along g, and reports
// whether it's there.
func (a *app) stepMini(w *mygo.Window, g *miniGrow) bool {
	if a.miniWin != w || g.start.IsZero() {
		return true
	}
	r, d := g.to, miniHeightMotion.Duration
	if t := time.Since(g.start); t >= d {
		g.start = time.Time{}
	} else {
		k := miniHeightMotion.Ease(float32(t) / float32(d))
		r.Y = g.from.Y + int(float32(g.to.Y-g.from.Y)*k+0.5)
		r.Height = g.from.Height + int(float32(g.to.Height-g.from.Height)*k+0.5)
	}
	a.miniH = r.Height
	w.SetContentBounds(r)
	w.Invalidate()
	return g.start.IsZero()
}

// miniKept is what's kept of the mini player between runs, in
// miniplayer.json: whether it stood in for the main window as the app last
// quit, and whether it showed the AlbumView. Its window keeps its own place
// (StateKey).
type miniKept struct {
	Open  bool `json:"open"`
	Album bool `json:"album,omitempty"`
}

func miniKeptPath() string { return userDataDir("miniplayer.json") }

func loadMini() miniKept {
	var k miniKept
	if b, err := os.ReadFile(miniKeptPath()); err == nil {
		json.Unmarshal(b, &k)
	}
	return k
}

// keepMini keeps whether the mini player shows, and how.
func (a *app) keepMini() {
	if b, err := json.Marshal(miniKept{Open: a.miniOpen, Album: a.miniAlbum}); err == nil {
		os.WriteFile(miniKeptPath(), b, 0o600)
	}
}

// miniWasOpen reports whether the mini player stood in for the main window
// as the app last quit: the main window then starts hidden.
func miniWasOpen() bool { return loadMini().Open }

// restoreMiniPlayer shows the mini player as it was left, if it was.
func (a *app) restoreMiniPlayer() {
	k := loadMini()
	a.miniAlbum = k.Album
	if k.Open {
		a.openMiniPlayer()
	}
}

// on01 is 1 if b, else 0, a target to animate to.
func on01(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// miniView is the mini player's window, MiniPlayerView: the now-playing
// display, the cover and the titles, over the progress and the transport,
// and the caption buttons in its corner, all of which the window moves by.
func (a *app) miniView(c *ui.Context) {
	t := *ui.DarkTheme()
	a.pal = paletteFor(&t)
	p := a.pal
	useFluent(&t, p)
	t.Selection = p.accent.Alpha(0.3)
	c.SetTheme(&t)
	c.Root().Background(p.design.pane)
	pl := a.pl
	tr := pl.Current()
	a.miniKeys(c)
	album := a.miniAlbum && tr != nil && a.miniPane == sideNone
	root := ui.Box(c.Key("mini")).Fill().Clip()
	root.OnShortcut(0, ui.KeySpace, pl.TogglePlay)
	hovered := root.Hovered()
	at := root.AnimateTo("album", on01(album), miniArtMotion)
	shown := root.AnimateTo("controls", on01(!album || hovered), miniFade)
	// The tapes run again as the pointer comes over the window.
	tick := ui.Local(root, "ticker", func() lcdTicker { return lcdTicker{} })
	if hovered && !tick.hovered {
		tick.run++
	}
	tick.hovered = hovered
	root.Children(func() {
		drag := ui.Box(c.Key("drag")).Absolute().Top(0).Left(0).Right(0).Bottom(0).DragWindow()
		drag.WindowDoubleClicked() // no maximizing it
		a.miniImmersion(c, root, tr)
		a.miniArtwork(c, tr, at, album)
		if fade := at * shown; fade > 0.01 {
			// BlurControl: the cover blurs and darkens under the AlbumView's
			// controls.
			ui.Box(c.Key("scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Opacity(fade).
				Material(acrylic{Blur: 24, Tint: ui.RGBA(0, 0, 0, 0.4)}).PassThrough()
		}
		a.miniTitles(c, tr, at, shown, tick.run)
		if album && shown > 0.01 {
			a.miniDefaultViewButton(c, shown)
		}
		if a.miniPane != sideNone {
			a.miniPaneView(c)
		}
		if shown > 0.01 {
			a.miniControls(c, tr, shown)
		}
		a.captionButtons(c, captionsShown(c, root))
	})
	a.growMini(c, root)
	a.syncWindows()
}

// miniEffect fades the mini player's ImmersionLockup in and out
// (EffectStates: its Opacity, linearly, over a second).
var miniEffect = ui.Animation{Duration: time.Second, Ease: ui.Linear, NonMotion: true}

// miniLockup is what the mini player's ImmersionLockup keeps: the cover it
// shows, the last song's while the next one's loads or as it goes, and its
// fade from one to the next.
type miniLockup struct {
	art   *artwork
	cache backdropCache
}

// miniImmersion is MiniPlayerPage's ImmersionLockup, behind MiniPlayerView
// in every view: the cover of the song playing, blurred and dimmed as Now
// Playing's backdrop, over PaneBackgroundBrush. It comes in as the song's
// cover does (EffectOpen) and goes with it (EffectClosed).
func (a *app) miniImmersion(c *ui.Context, root ui.Element, tr *music.Track) {
	st := ui.Local(root, "lockup", func() miniLockup { return miniLockup{} })
	var art *artwork
	if tr != nil && tr.Album.ImageURL != "" {
		art = a.art.get(sized(tr.Album.ImageURL, 600), true)
		if art == nil || art.backdrop == nil {
			art = st.art // the last song's, while this one's loads
		}
	}
	open := art != nil && art.backdrop != nil
	if open {
		st.art = art // and as it goes, the last one's
	}
	o := root.AnimateTo("effect", on01(open), miniEffect)
	if o <= 0.01 {
		return
	}
	lockup := backdropIn(c.Key("lockup"), &st.cache, st.art)
	if o < 1 {
		lockup.Opacity(o)
	}
}

// miniKeys are the mini player's keys: Ctrl+Shift+M switches back to the
// main window, Ctrl+Shift+F to Now Playing in it (FullScreenAccelerator),
// and Space and Ctrl with the arrows play as in the main window.
func (a *app) miniKeys(c *ui.Context) {
	pl := a.pl
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyM, a.closeMiniPlayer)
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyF, a.miniFullScreen)
	c.OnShortcut(0, ui.KeySpace, pl.TogglePlay)
	c.OnShortcut(ui.Cmd, ui.KeyRight, pl.Next)
	c.OnShortcut(ui.Cmd, ui.KeyLeft, pl.Prev)
}

// miniArtwork is the cover, ActualArtwork: miniArt across at the display's
// start, or filling the window in the AlbumView, at how far it has grown
// into it. Small, it is ThumbnailHoverButton, which dims under the pointer
// to show the glyph that grows it.
func (a *app) miniArtwork(c *ui.Context, tr *music.Track, at float32, album bool) {
	p := a.pal
	if tr == nil {
		// PlaceHolderArtwork: a note on the pane's color.
		ui.Box(c.Key("placeholder")).Absolute().Left(miniPlaceholderInset).Top(miniPlaceholderInset+a.miniDropBy()).
			Size(miniArt, miniArt).Radius(4).
			Background(p.design.lcd).Center().TextColor(p.faint).PassThrough().Children(func() {
			ui.Icon(c, iconNote).Size(18, 18)
		})
		return
	}
	off := miniArtInset * (1 - at)
	// The AlbumView's cover fills the window from its top.
	top := off + a.miniDropBy()*(1-at)
	size := miniArt + (miniAlbumHeight-miniArt)*at
	// One picture for both sizes, so that growing shows no other loading.
	a.cover(c.Key("art"), tr.Album.ImageURL, 600, size, 4*(1-at)).Absolute().Left(off).Top(top).PassThrough()
	if album || at > 0.5 {
		return
	}
	b := ui.ButtonBase(c.Key("thumb")).Absolute().Left(miniArtInset).Top(miniArtInset+a.miniDropBy()).Size(miniArt, miniArt).Radius(4).
		Border(0.5, p.design.separator).Clip().Label(T("Expand Artwork"))
	over := float32(0)
	if b.Hovered() || b.Focused() {
		over = 1
	}
	over = b.AnimateTo("over", over, fluentFast)
	if over > 0.01 {
		b.Children(func() {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Opacity(0.7 * over).Background(p.design.hoverUI).
				Center().TextColor(white).Children(func() { ui.Icon(c, iconExpand).Size(symbolSize(16), symbolSize(16)) })
		})
	}
	if b.Clicked() {
		a.miniAlbum = true
		a.keepMini()
	}
}

// miniDefaultViewButton is DefaultViewButton, at the AlbumView's start
// beside the titles: it shrinks the cover back.
func (a *app) miniDefaultViewButton(c *ui.Context, shown float32) {
	b := miniButton(c.Key("default-view"), 28, 28, T("Shrink Artwork"), miniSecondary, false).
		Absolute().Left(miniArtInset).Top(miniAlbumHeight - miniAlbumFoot - 28)
	if shown < 1 {
		b.Opacity(shown)
	}
	b.Children(func() { ui.Icon(c, iconExitFullScreen).Size(symbolSize(12), symbolSize(12)) })
	if b.Clicked() {
		a.miniAlbum = false
		a.keepMini()
	}
}

// miniTitles are the title and the artist between the display's columns,
// each scrolling to show what doesn't fit, at the display's foot or, as the
// cover grows into the AlbumView, over the controls. Nothing playing, a
// note shows where the design has its logo.
func (a *app) miniTitles(c *ui.Context, tr *music.Track, at, shown float32, run uint64) {
	p := a.pal
	pl := a.pl
	if tr == nil {
		ui.Box(c.Key("logo")).Absolute().Left(miniColumn).Right(miniColumn).Top(a.miniDropBy()).Height(miniLCD).Center().
			TextColor(p.faint).PassThrough().Children(func() { ui.Icon(c, iconNote).Size(20, 20) })
		return
	}
	sub, subColor := tr.ArtistNames(), miniSecondary
	if sub == "" {
		sub = tr.Album.Name
	}
	switch {
	case pl.Loading():
		sub = T("Buffering…")
	case pl.Err() != "":
		sub, subColor = pl.Err(), p.fluent.critical
	}
	small, big := float32(miniLCD-miniTitleFoot), float32(miniAlbumHeight-miniAlbumFoot)
	top := small + (big-small)*at - 2*miniTapeHeight + a.miniDropBy()*(1-at)
	col := ui.Column(c.Key("titles:" + tr.Source + ":" + tr.ID)).Absolute().Top(top).Left(miniColumn).Right(miniColumn).
		Transition(entrance(12)).PassThrough()
	if shown < 1 {
		col.Opacity(shown)
	}
	col.Children(func() {
		// 2 and then 14 in from the column's sides, each.
		ui.Row(c).Height(miniTapeHeight).PaddingX(16).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			tapeText(c.Key("title"), tr.Name, miniTitleSize, weightSemibold, miniPrimary, run)
		})
		ui.Row(c).Height(miniTapeHeight).PaddingX(16).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			tapeText(c.Key("artist"), sub, miniTitleSize, weightRegular, subColor, run)
		})
	})
}

// tapeText is TickerTapeControl in type size: text in weight and color,
// scrolling as tape has it.
func tapeText(c *ui.Context, text string, size float32, weight int, color ui.Color, run uint64) ui.Element {
	return tape(c, run, func() ui.Element {
		return ui.Text(c, text).FontSize(size).FontWeight(weight).TextColor(color).NoWrap()
	})
}

// tape is TickerTapeControl round the run of text content builds, on one
// line: all of it while it fits. What doesn't fit scrolls into view after a
// second, over three, and back after another, each time run changes and
// as the tape first shows, as the player bar's tapes do (tickerTape); its
// edges fade 20 in where text is hidden past them (LinearGradientWidth).
// What the run holds, such as links, takes clicks where it shows.
func tape(c *ui.Context, run uint64, content func() ui.Element) ui.Element {
	tape := ui.Row(c).Shrink(1).MinWidth(0).ClipX()
	var t ui.Element
	tape.Children(func() { t = content().Shrink(0) })
	w := tape.LayoutBounds().W
	over := t.LayoutBounds().W - w
	if over < 0.5 || w <= 0 {
		return tape
	}
	v := tape.Keyframes("tick", tickerFrames, ui.KeyframeOptions{Run: run, Delay: time.Second})
	t.Translate(-over*v, 0)
	const edge = 20
	black := ui.RGB(0, 0, 0)
	start, end := min(1, v*over/edge), min(1, (1-v)*over/edge)
	tape.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: black.Alpha(1 - start), At: 0}, {Color: black, At: edge / w},
		{Color: black, At: 1 - edge/w}, {Color: black.Alpha(1 - end), At: 1},
	}})
	return tape
}

// miniPaneView is LyricsGrid, in the Expanded view: the side pane's lyrics
// or queue, as a.miniPane says, between the display and the controls. The
// side pane's own a.sidePane stands aside meanwhile, so that its close
// button closes this one.
func (a *app) miniPaneView(c *ui.Context) {
	ui.Column(c.Key("mini-pane")).Absolute().Top(miniLCD + a.miniDropBy()).Left(0).Right(0).Bottom(miniControlsFoot + miniControls).
		Padding(8).AlignItems(ui.Stretch).Children(func() {
		side := a.sidePane
		a.sidePane = a.miniPane
		a.sidePaneView(c)
		a.miniPane, a.sidePane = a.sidePane, side
	})
}

// miniControls are the progress, the times either side of it, over the
// transport row, at the window's foot, shown as far as shown says.
func (a *app) miniControls(c *ui.Context, tr *music.Track, shown float32) {
	col := ui.Column(c.Key("controls")).Absolute().Left(miniControlsInset).Right(miniControlsInset).
		Bottom(miniControlsFoot).Height(miniControls).AlignItems(ui.Stretch)
	if shown < 1 {
		col.Opacity(shown)
	}
	col.Children(func() {
		a.miniTimes(c, tr)
		a.miniTransport(c, tr)
	})
}

// miniTimes are where the track is, the progress, and how long it has to
// go, in caption type (TickerTapeTextStyle) in columns 48 wide.
func (a *app) miniTimes(c *ui.Context, tr *music.Track) {
	pl := a.pl
	a.tickTimes(c)
	var at, left string
	if tr != nil {
		pos := pl.Position()
		at, left = clock(pos), "-"+clock(pl.Duration()-pos)
	}
	stamp := func(s string) {
		ui.Box(c).Width(48).Shrink(0).Center().Children(func() {
			ui.Text(c, s).FontSize(typeCaption).LineHeight(13.0 / 12).FontFeatures("tnum").TextColor(miniSecondary).SingleLine()
		})
	}
	ui.Row(c).Height(miniTimesRow).AlignItems(ui.Center).Children(func() {
		stamp(at)
		a.trackScrubber(c.Key("mini-scrub"), &a.miniScrub, miniTrack, tr == nil).Grow(1).Margin(3.27, 4, 0, 4)
		stamp(left)
	})
}

// trackScrubber is ScrubberControl as the mini player and Now Playing have
// it: a track h tall with rounded ends (TrackRectRadius h/2) and no thumb,
// TextFillColorQuaternary, Tertiary under the pointer and held, filled in
// primary text as far as the song has played. It seeks as scrubber does,
// where it's let go.
func (a *app) trackScrubber(c *ui.Context, st *scrubState, h float32, disabled bool) ui.Element {
	pl := a.pl
	dur := pl.Duration().Seconds()
	if !st.active && !st.held {
		st.v = pl.Position().Seconds()
	}
	// The track's row, 3 over and under it.
	s := ui.SliderBase(c, &st.v, 0, max(dur, 1)).Height(h + 6).FocusRing(false).Label(T("Progress")).
		Cursor(ui.CursorPointer).Disabled(disabled)
	pressed := a.scrubSeek(st, s, dur)
	rail := miniQuaternary
	if pressed || s.Hovered() {
		rail = miniTertiary
	}
	rail = s.AnimateColor("rail", rail, fluentFast)
	s.Draw(func(pt *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pl.Position().Seconds()
		}
		frac := float32(0)
		if dur > 0 {
			frac = float32(min(1, max(0, at/dur)))
		}
		y := r.Y + (r.H-h)/2
		pt.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: h}, rail, h/2)
		if frac > 0 {
			pt.Fill(ui.Rect{X: r.X, Y: y, W: max(h, r.W*frac), H: h}, miniPrimary, h/2)
		}
		if pl.Playing() && !st.active && dur > 0 {
			// Again when the fill has moved a pixel of the screen.
			perPixel := dur / float64(r.W*pt.Scale())
			pt.After(max(16*time.Millisecond, secs(perPixel)))
		}
	})
	return s
}

// miniTransport is TransportGrid: the volume and the song's menu
// (ActionButton) at its start, previous, play and next in its middle
// (TransportControl, IsFullPlayer False), and the lyrics and the queue at
// its end, which expand the window to show them.
func (a *app) miniTransport(c *ui.Context, tr *music.Track) {
	pl := a.pl
	none := tr == nil
	row := ui.Row(c).Height(miniTransportRow).AlignItems(ui.Center).Margin(-8, 0, 0, 0)
	if d := a.miniDropBy(); d > 0 {
		row.Translate(0, d)
	}
	row.Children(func() {
		ui.Row(c).Width(miniSide).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Margin(0, 2, 0, 0).Children(func() { a.volumeButton(c, miniSecondary) })
			if tr != nil {
				// ActionButton: the song's menu.
				a.songMenu(c.Key("more"), tr, symbolSize(12), miniSecondary)
			}
		})
		ui.Row(c.Key("transport")).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Margin(-3, 0, 3, 0).Children(func() {
			glyph := symbolSize(boxedPt(16)) // fitted to the AppBarButton's ContentViewbox
			b := miniButton(c.Key("prev"), transportButton, transportButton, T("Previous"), miniPrimary, false).Disabled(none)
			b.Children(func() { ui.Icon(c, iconPrev).Size(glyph, glyph) })
			if b.Clicked() {
				pl.Prev()
			}
			b = miniButton(c.Key("play"), transportButton, transportButton, T("Play/Pause"), miniPrimary, false).Disabled(none)
			b.Children(func() { playPause(c, b, pl.Playing(), glyph) })
			if b.Clicked() {
				pl.TogglePlay()
			}
			b = miniButton(c.Key("next"), transportButton, transportButton, T("Next"), miniPrimary, false).Disabled(none)
			b.Children(func() { ui.Icon(c, iconNext).Size(glyph, glyph) })
			if b.Clicked() {
				pl.Next()
			}
		})
		ui.Row(c).Width(miniSide).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(2).Children(func() {
			toggle := func(key string, icon *ui.SVG, label string, pane int, disabled bool) {
				on := a.miniPane == pane
				b := miniButton(c.Key(key), chromeToggleWidth, chromeToggleH, label, miniSecondary, on).Disabled(disabled)
				b.Children(func() { ui.Icon(c, icon).Size(symbolSize(16), symbolSize(16)) })
				if b.Clicked() {
					if on {
						a.miniPane = sideNone
					} else {
						a.miniPane = pane
					}
				}
			}
			toggle("lyrics", iconLyrics, T("Lyrics"), sideLyrics, none)
			toggle("queue", iconQueue, T("Queue"), sideQueue, false)
		})
	})
}

// miniButton is ChromeButtonStyle, or ChromeToggleButtonStyle checked, as
// the mini player's BottomContent colors it: its glyph fg, in primary text
// pressed, on TextFillColorQuinary under the pointer and Quaternary pressed;
// checked, on Quaternary in primary text, and Tertiary under the pointer.
func miniButton(c *ui.Context, w, h float32, label string, fg ui.Color, checked bool) ui.Element {
	b := ui.ButtonBase(c).Size(w, h).Shrink(0).Center().Radius(radiusControl).Label(label).Checked(checked)
	bg := ui.Transparent
	switch {
	case b.IsDisabled():
		fg = miniTertiary
	case checked && b.Hovered() && !b.Pressed():
		bg, fg = miniTertiary, miniPrimary
	case checked || b.Pressed():
		bg, fg = miniQuaternary, miniPrimary
	case b.Hovered():
		bg = miniQuinary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	return b
}

// captionHold is how long the caption buttons stay after the pointer last
// moved over the window (NormalFade's 3 s, the fade in its first 0.3).
const captionHold = 3 * time.Second

// captionPointer is where the pointer last moved over the mini player, and
// when.
type captionPointer struct {
	x, y float32
	over bool
	at   time.Time
}

// captionsShown reports whether the caption buttons show over root, the
// mini player, as FadeCaptionButtons has them: from when the pointer moves
// over it to captionHold after it stops, and not once it leaves
// (NormalFade, WindowInactiveFade).
func captionsShown(c *ui.Context, root ui.Element) bool {
	st := ui.Local(root, "captions", func() captionPointer { return captionPointer{} })
	x, y, over := root.PointerPosition()
	now := c.Now()
	if over && (!st.over || x != st.x || y != st.y) {
		st.at = now
	}
	st.x, st.y, st.over = x, y, over
	if !over {
		return false
	}
	left := captionHold - now.Sub(st.at)
	if left <= 0 {
		return false
	}
	c.After(left)
	return true
}

// captionButtons are CustomCaptionButtons in the window's corner: minimize,
// the full-screen player in place of maximize, and close, which switches
// back to the main window. They fade in and out as shown says
// (FadeCaptionButtons).
func (a *app) captionButtons(c *ui.Context, shown bool) {
	row := ui.Row(c.Key("captions")).Absolute().Top(0).Right(0)
	if o := row.AnimateTo("shown", on01(shown), captionFade); o < 1 {
		row.Opacity(o)
	}
	row.Children(func() {
		b := captionButton(c.Key("minimize"), T("Minimize"), false)
		b.Children(func() { ui.Icon(c, iconMinimize).Size(10, 10) })
		if b.Clicked() && a.miniWin != nil {
			a.miniWin.Minimize()
		}
		b = captionButton(c.Key("full-screen"), T("Open Now Playing"), false)
		// The maximize glyph is ChromeSymbolExtraSmallFontIconStyle (12),
		// Thin, which Regular is the nearest of.
		b.Children(func() { ui.Icon(c, atWeight(iconExpand, symbolRegular)).Size(symbolSize(12), symbolSize(12)) })
		if b.Clicked() {
			a.miniFullScreen()
		}
		b = captionButton(c.Key("close"), T("Close"), true)
		b.Children(func() { ui.Icon(c, iconX).Size(12, 12) })
		if b.Clicked() {
			a.closeMiniPlayer()
		}
	})
}

// captionButton is WindowCaptionButtonStyle: 40 by 28, its glyph white,
// on SubtleFillColorSecondary under the pointer and Tertiary pressed, or,
// the close button's, on red.
func captionButton(c *ui.Context, label string, close bool) ui.Element {
	b := ui.ButtonBase(c).Size(miniCaptionW, miniCaptionH).Center().FocusRing(false).Label(label)
	bg, fg := ui.Transparent, white
	switch {
	case close && b.Pressed():
		bg = captionClosePressed
	case close && b.Hovered():
		bg = captionCloseHover
	case b.Pressed():
		bg, fg = captionPressed, white.Alpha(0.36)
	case b.Hovered():
		bg = captionHover
	}
	return b.Background(bg).TextColor(fg)
}
