package app

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

var white = ui.RGB(255, 255, 255)

// Now Playing is the full-screen player (FullScreenPlayerView): the window
// goes full screen as it opens, and comes back as it was as it closes.
// TubeMusic lays it over the main window, which it fills.

// npFade is how Now Playing comes and goes: it fades over 200 ms, in place,
// as a window shows. The design has no storyboard for it.
var npFade = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}

// npMadeFull holds the apps whose window Now Playing put in full screen as
// it opened, to take it out again as it closes; a window already full
// screen stays so.
var npMadeFull = map[*app]bool{}

// openFullScreenPlayer opens Now Playing, the full-screen player, if
// something plays: the main menu's Full-Screen Player, Ctrl+Shift+F and the
// player bar's artwork.
func (a *app) openFullScreenPlayer() {
	if a.pl.Current() == nil {
		return
	}
	a.closeFlyouts()
	a.nowPlaying = true
}

// closeFullScreenPlayer closes Now Playing: its close button and Escape.
func (a *app) closeFullScreenPlayer() { a.nowPlaying = false }

// npState tracks Now Playing opening and closing, and reports whether it is
// open and whether it has come to rest, open or closed, as it last showed.
// Call it once a build, before the window's content. As it opens the
// window goes full screen, and its buttons light over the dark backdrop;
// as it closes they come back.
func (a *app) npState(c *ui.Context) (open, settled bool) {
	open = a.nowPlaying && a.pl.Current() != nil
	if open != a.npOpen {
		a.npOpen = open
		if w := a.win; w != nil {
			buttons := mygo.ThemeSystem
			if open {
				buttons = mygo.ThemeDark
				if !w.IsFullScreen() {
					w.SetFullScreen(true)
					npMadeFull[a] = true
				}
			} else if npMadeFull[a] {
				delete(npMadeFull, a)
				w.SetFullScreen(false)
			}
			w.SetWindowButtonsTheme(buttons)
		}
	}
	return open, a.npAtRest(open)
}

// npAtRest reports whether Now Playing showed at rest: all open, or all
// gone.
func (a *app) npAtRest(open bool) bool {
	if open {
		return a.npT >= 1
	}
	return a.npT <= 0
}

// npFullScreen reports whether the window is full screen, so that
// ExitFullScreenButton has a full screen to leave.
func (a *app) npFullScreen() bool {
	return a.win != nil && a.win.IsFullScreen()
}

// exitFullScreen is ExitFullScreenButton: the window leaves full screen
// and Now Playing closes, back to the app as it was.
func (a *app) exitFullScreen() {
	delete(npMadeFull, a)
	if a.win != nil {
		a.win.SetFullScreen(false)
	}
	a.closeFullScreenPlayer()
}

// nowPlayingLayer holds Now Playing over the whole window, fading in as it
// opens and out as it closes.
func (a *app) nowPlayingLayer(c *ui.Context, open, settled bool) {
	layer := ui.Box(c.Key("now-playing-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0)
	t := layer.AnimateTo("open", on01(open), npFade)
	was := a.npT
	a.npT = t
	if a.npAtRest(open) != settled {
		// Another build, for the page under it to come or go.
		c.AnimationFrame()
	}
	if t <= 0 && !open && was <= 0 || a.pl.Current() == nil {
		// Closed: nothing to paint or click.
		layer.Invisible()
		return
	}
	if t < 1 {
		layer.Opacity(max(t, 0))
	}
	if open {
		// Escape closes it.
		c.OnShortcut(0, ui.KeyEscape, a.closeFullScreenPlayer)
	} else {
		// On its way out, the window under it takes the clicks.
		layer.PassThrough()
	}
	layer.Children(func() { a.nowPlayingView(c) })
}

// nowPlayingView is FullScreenPlayerPage: ImmersionLockup, the cover
// blurred, over PaneBackgroundBrush, and FullScreenPlayerView over them.
func (a *app) nowPlayingView(c *ui.Context) {
	pl := a.pl
	tr := pl.Current()
	w, h := c.Size()
	art := a.art.get(sized(tr.Album.ImageURL, 600), true)
	// The backdrop stays the last song's while its cover loads, rather than
	// going blank between the two.
	shown := art
	if art == nil && tr.Album.ImageURL != "" {
		shown = a.npArt
	}
	a.npArt = shown
	root := ui.Box(c.Key("now-playing")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
		Background(npPaneBackground).TextColor(white)
	root.Children(func() {
		a.backdrop(c, shown)
		full := a.npFullScreen()
		if !full {
			// In a window, the strip along its top drags it.
			ui.Box(c.Key("drag")).Absolute().Top(0).Left(0).Right(0).Height(topBar(c)).DragWindow()
		}
		// Over the backdrop, which is positioned too: positioned elements
		// paint over those in the flow.
		ui.Row(c.Key("np-main")).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Stretch).Children(func() {
			a.nowPlayingBody(c, tr, art, w, h)
		})
		a.npCornerButtons(c, full)
	})
}

// npCornerButtons are the StackPanel at the view's top right, over the rest
// (ZIndex 1): ExitFullScreenButton, while the window is full screen, and
// CloseFullScreenButton, each 8 from the top and from the next. In a
// window, they keep clear of its buttons.
func (a *app) npCornerButtons(c *ui.Context, full bool) {
	inset := float32(npEdge)
	if !full {
		inset = npCaptionInset()
	}
	ui.Row(c.Key("np-corner")).Absolute().Top(npEdge).Right(inset).Gap(npEdge).Children(func() {
		if full {
			if npCornerButton(c.Key("exit"), iconExitFullScreen, T("Exit Full Screen")).Clicked() {
				a.exitFullScreen()
			}
		}
		if npCornerButton(c.Key("close"), iconX, T("Close")).Clicked() {
			a.closeFullScreenPlayer()
		}
	})
}

// npEdge is how far the corner's buttons sit in from the view's top and
// end, and apart (their Margin 0,8,8,0).
const npEdge = 8

// npCaptionInset is how far the corner's buttons sit in from the end of a
// window that isn't full screen: clear of its buttons, where they are
// there.
func npCaptionInset() float32 {
	if runtime.GOOS == "darwin" {
		return npEdge
	}
	return captionButtonsWidth + npEdge
}

// npCornerButton is ExitFullScreenButton or CloseFullScreenButton:
// ChromeButtonStyle, Padding 10 round a glyph of 14
// (ChromeSymbolSmallFontIconStyle), in secondary text; under the pointer
// in primary on SubtleFillColorSecondary, pressed in secondary on
// ControlFillColorTertiary.
func npCornerButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	const glyph = 14
	b := ui.ButtonBase(c).Size(glyph+20, glyph+20).Center().Radius(radiusControl).FocusRing(false).Label(label)
	bg, fg := ui.Transparent, npSecondary
	switch {
	case b.Pressed():
		bg = argb("#08FFFFFF")
	case b.Hovered():
		bg, fg = argb("#0FFFFFFF"), npPrimary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(fg)
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(glyph), symbolSize(glyph)) })
	return b
}

// nowPlayingBody lays out FullScreenPlayerView's MainGrid across a view w by
// h: the padding, the column of the cover and the controls, and, while the
// LyricsButton shows it, the lyrics' column. As PaneStates goes the columns
// jump to their places; the lyrics go at once and come in over the second
// half of 0.2 s.
func (a *app) nowPlayingBody(c *ui.Context, tr *music.Track, art *artwork, w, h float32) {
	paneOpen := !a.npSolo
	cols := npColumns(w, paneOpen)
	ui.Box(c).Width(cols.left).Shrink(0)
	a.npPlayer(c, tr, art, cols.art, h)
	if !paneOpen {
		return
	}
	ui.Box(c).Width(cols.gap).Shrink(0)
	// LyricsView spans the lyrics' column and the padding after it, 23 in
	// from them and 8 from the top and the foot.
	paneW := max(cols.pane+cols.right-2*npPaneInset, 0)
	pane := ui.Column(c.Key("pane")).Width(paneW).Shrink(0).Margin(npEdge, 0, npEdge, npPaneInset).Clip()
	if in := pane.AnimateTo("in", 1, npPaneIn); in < 1 {
		pane.Opacity(in)
	}
	pane.Children(func() { a.lyricsPane(c, tr, h-2*npEdge) })
}

// npPaneIn is how the lyrics come in as the LyricsButton shows them: from
// none, after 0.1 s, to all there at 0.2 (the LyricsViewOpen storyboard).
var npPaneIn = ui.Animation{Duration: 100 * time.Millisecond, Delay: 100 * time.Millisecond,
	Ease: ui.CubicBezier(0, 0.35, 0.15, 1), NonMotion: true}

// npPlayer is MainContent, in its column colW wide, in a view h tall: 80
// from the top and 20 from the foot, its rows 32 apart and in the middle of
// what is left, the cover, as large as the column and the height allow up
// to 800; the title and the artists; and the controls, as wide as eight
// tenths of the cover, the progress over the transport.
func (a *app) npPlayer(c *ui.Context, tr *music.Track, art *artwork, colW, h float32) {
	room := h - npContentTop - npContentFoot - 2*npRowGap - npTitleHeight - npControlsHeight
	size := max(0, min(colW, npArtMax, room))
	ctrlW := size * 0.8
	ui.Column(c.Key("np-player")).Width(colW).Shrink(0).Padding(npContentTop, 0, npContentFoot, 0).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		a.npCover(c, art, size)
		ui.Column(c.Key("np-title")).Width(size).Height(npTitleHeight).Margin(npRowGap, 0, 0, 0).
			AlignItems(ui.Center).Children(func() {
			// TickerTapeGrid: two rows 30 tall, the text 20 in from either
			// side.
			ui.Row(c).Height(npTapeHeight).MaxWidth(size).PaddingX(npTapeInset).AlignItems(ui.Center).Children(func() {
				tapeText(c.Key("title"), tr.Name, typeSubtitle, weightSemibold, npPrimary, 0)
			})
			ui.Row(c).Height(npTapeHeight).MaxWidth(size).PaddingX(npTapeInset).AlignItems(ui.Center).Children(func() {
				// ArtistTitleTickerTape, each artist a link to their page.
				tape(c.Key("artists"), 0, func() ui.Element {
					return a.artistLinks(c, tr, npSecondary, npPrimary).FontSize(typeSubtitle).NoWrap()
				})
			})
		})
		ui.Column(c.Key("np-controls")).Width(ctrlW).Height(npControlsHeight).Margin(npRowGap, 0, 0, 0).Children(func() {
			a.npTimes(c, ctrlW)
			a.npTransport(c, tr)
		})
	})
}

// npTimes is the row of the progress, 20 tall: where the song is and how
// long it has to go in columns 64 wide either side of the Scrubber, its
// track 8 tall, and the quality's badge over its middle, 44 up, out of the
// flow.
func (a *app) npTimes(c *ui.Context, w float32) {
	pl := a.pl
	a.tickTimes(c)
	stamp := func(s string) {
		ui.Box(c).Width(npTimeWidth).Shrink(0).Center().Children(func() {
			ui.Text(c, s).FontSize(npTimeSize).LineHeight(1).FontFeatures("tnum").TextColor(npSecondary).SingleLine()
		})
	}
	ui.Row(c).Height(20).AlignItems(ui.Center).Children(func() {
		stamp(clock(pl.Position()))
		ui.Box(c).Grow(1).MinWidth(0).Margin(0, 4).Children(func() {
			a.trackScrubber(c.Key("np-scrub"), &a.npScrub, npTrack, false)
			ui.Row(c).Absolute().Bottom(24).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
				qualityBadge(c, pl.Stream())
			})
		})
		left := "-" + clock(pl.Duration()-pl.Position())
		if pl.Loading() {
			left = T("Buffering…")
		}
		stamp(left)
	})
}

// npTransport is TransportGrid, 50 tall and 6 under the progress, in three
// equal columns: the volume and the song's menu (ActionButton) at its
// start, TransportControl's previous, play and next in its middle, and the
// LyricsButton at its end.
func (a *app) npTransport(c *ui.Context, tr *music.Track) {
	pl := a.pl
	ui.Row(c).Height(50).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(2).AlignItems(ui.Center).Children(func() {
			a.npVolume(c)
			a.songMenu(c.Key("more"), tr, symbolSize(12), npSecondary)
		})
		ui.Row(c.Key("transport")).Grow(1).Basis(0).MinWidth(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			g := npTransportGlyphs
			button := func(key string, icon *ui.SVG, label string) ui.Element {
				b := roundButton(c.Key(key), g.box-16, npPrimary, label)
				b.Children(func() { ui.Icon(c, icon).Size(g.skip, g.skip) })
				return b
			}
			if button("prev", iconPrev, T("Previous")).Clicked() {
				pl.Prev()
			}
			play := roundButton(c.Key("play"), g.box-16, npPrimary, T("Play/Pause")).Radius(999)
			play.Children(func() { playPause(c, play, pl.Playing(), g.play) })
			if play.Clicked() {
				pl.TogglePlay()
			}
			if button("next", iconNext, T("Next")).Clicked() {
				pl.Next()
			}
		})
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			a.npPaneToggle(c).Margin(0, 2, 0, 0)
		})
	})
}

// Now Playing's measures, as FullScreenPlayerView has them.
const (
	// npContentTop and npContentFoot are MainContent's margin, and
	// npRowGap its RowSpacing.
	npContentTop  = 80
	npContentFoot = 20
	npRowGap      = 32
	// npArtMax is how large the cover goes (ArtworkMaxSize), and
	// npArtRadius how round its corners are.
	npArtMax    = 800
	npArtRadius = 10
	// npTapeHeight is TickerTapeHeight, and npTapeInset the columns either
	// side of the text; npTitleHeight is the two rows, the title's and the
	// artists'.
	npTapeHeight  = 30
	npTapeInset   = 20
	npTitleHeight = 2 * npTapeHeight
	// npControlsHeight is the progress's row, 20, over the transport's, 50
	// and 6 apart.
	npControlsHeight = 76
	// npTimeWidth is the column of each time, either side of the bar, and
	// npTimeSize their type.
	npTimeWidth = 64
	npTimeSize  = 16
	// npTrack is how tall the Scrubber's track is (TrackHeight).
	npTrack = 8
	// npPaneInset is LyricsView's margin, in from its columns.
	npPaneInset = 23
	// npLinePad is how far a line of the lyrics is padded in from the
	// pane (KaraokeLyricsLineSpacing).
	npLinePad = 20
)

// Now Playing is dark, whatever the theme, as the design's
// FullScreenPlayerPage asks for (RequestedTheme Dark): its text in the
// dark text ramp, and the fills of its buttons from the same.
var (
	npPrimary    = designDark.textPrimary
	npSecondary  = designDark.textSecondary
	npTertiary   = designDark.textTertiary
	npQuaternary = argb("#1AFFFFFF") // TextFillColorQuaternary
	npQuinary    = argb("#0CFFFFFF") // TextFillColorQuinary
	// npPaneBackground is PaneBackgroundBrush in the dark,
	// SolidBackgroundFillColorTertiary, under the backdrop.
	npPaneBackground = argb("#FF282828")
)

// npCols is how Now Playing lays out across the window: the padding at
// its start, the column of the cover and the controls, the gap after it,
// the pane's column and the padding at its end.
type npCols struct {
	left, art, gap, pane, right float32
}

// npColumns lays Now Playing out across a view w wide, as MainGrid's
// columns: 2*, 2*, 0, 0, 2* with the pane closed (Default), and 2*, 5*, 1*,
// 6*, 2* open (LyricsViewOpen).
func npColumns(w float32, open bool) npCols {
	if !open {
		return npCols{left: w * 2 / 6, art: w * 2 / 6, right: w * 2 / 6}
	}
	return npCols{left: w * 2 / 16, art: w * 5 / 16, gap: w / 16, pane: w * 6 / 16, right: w * 2 / 16}
}

// npChromeButton is a button of Now Playing's controls, as ChromeButtonStyle
// and ChromeToggleButtonStyle draw one there: its icon, a FontIcon of pt,
// in secondary text, filled TextFillColorQuinary under the pointer and
// Tertiary pressed; checked, Quaternary under primary, Tertiary under the
// pointer.
func npChromeButton(c *ui.Context, icon *ui.SVG, pt float32, label string, checked bool) ui.Element {
	b := ui.ButtonBase(c).Size(chromeToggleWidth, chromeToggleH).Center().Radius(radiusControl).FocusRing(false).Label(label)
	bg, fg := ui.Transparent, npSecondary
	if checked {
		bg, fg = npQuaternary, npPrimary
	}
	switch {
	case b.Pressed() && checked:
		bg = npQuaternary
	case b.Pressed():
		bg, fg = npTertiary, npPrimary
	case b.Hovered() && checked:
		bg = npTertiary
	case b.Hovered():
		bg = npQuinary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(pt), symbolSize(pt)) })
	return b
}

// npPaneToggle is the LyricsButton: it shows the lyrics beside the cover,
// or hides them (PaneStates), checked while they show.
func (a *app) npPaneToggle(c *ui.Context) ui.Element {
	label := T("Lyrics")
	if !a.npSolo {
		label = Tf("Hide %s", label)
	}
	b := npChromeButton(c.Key("pane-toggle"), iconLyrics, 16, label, !a.npSolo)
	fluentTip(c, b, label, a.pal)
	if b.Clicked() {
		a.npSolo = !a.npSolo
	}
	return b
}

// npVolume is VolumeControl: the speaker, which opens the volume in a
// flyout beside it, with the speaker that mutes before the slider.
func (a *app) npVolume(c *ui.Context) {
	b := npChromeButton(c.Key("np-volume"), volumeIcon(a.volume), 14, T("Volume"), a.npVolumeOpen)
	if b.Clicked() {
		a.npVolumeOpen = !a.npVolumeOpen
	}
	f := fluentDark
	ui.PopoverBase(c.Key("np-volume-flyout"), b, &a.npVolumeOpen, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorRight, ui.AnchorLeft).Margin(0, 0, 0, 2).Padding(3, 5).
			Radius(radiusOverlay).Background(f.flyoutFill).Border(1, f.flyoutStroke).Shadow(0, 8, 16, 0, f.shadow).
			TextColor(npPrimary).Label(T("Volume"))
		a.volumeSlider(c, npPrimary, npTertiary, 112)
	})
}

// qualityBadge marks a lossless stream, as it plays, as the full screen's
// AudioBadgeControl: the lossless mark, 17.25 by 11, 4 before its name in
// CalloutEmph, both in secondary text at MediumHighOpacity, padded 4 by 2.
func qualityBadge(c *ui.Context, st *music.Stream) {
	if st == nil || st.Quality != "lossless" && st.Type != "flac" && st.Type != "wav" {
		return
	}
	ui.Row(c.Key("np-quality")).AlignItems(ui.Center).Gap(4).Padding(2, 4).Opacity(0.8).TextColor(npSecondary).
		Label(T("Lossless")).Children(func() {
		ui.Icon(c, iconLossless).Size(17.25, 11)
		styledText(c, T("Lossless"), textCalloutEmph).TextColor(npSecondary).SingleLine().IgnoreInput(true)
	})
}

// lyricsPane is the full screen's LyricsView, h tall, as its LyricsGroups
// have it: a note while the lyrics load and for a song without any, in
// secondary text in the middle, 20 in; lyrics without times as plain lines;
// and timed lyrics, the line sung in the middle of the pane (CurrentLineAlignment
// Center) and the others fading away from it while the pointer is elsewhere
// (IsFadingEnabled), the words of each line in the first three quarters of
// it (FullScreenWidthState).
func (a *app) lyricsPane(c *ui.Context, tr *music.Track, h float32) {
	pl := a.pl
	lines, loaded := pl.Lyrics()
	note := func(text string) {
		ui.Column(c.Key("note")).Grow(1).Basis(0).Center().Padding(0, npLinePad).Children(func() {
			ui.Text(c, text).FontSize(typeBody).TextColor(npSecondary).TextAlign(ui.Center)
		})
	}
	switch {
	case !loaded:
		note(T("Loading…"))
		return
	case len(lines) == 0:
		note(T("No lyrics. Enjoy the music."))
		return
	}
	if unsynced(lines) {
		lang := lyrics.Lang(lines)
		ui.Scroll(c.Key("static-lyrics")).Grow(1).Basis(0).Padding(npLinePad, 0, npLinePad, 0).Children(func() {
			ui.Column(c).Children(func() {
				for _, l := range lines {
					ui.Text(c, l.Text).Lang(lang).FontSize(typeBody).TextColor(npSecondary).Margin(0, npLinePad)
				}
			})
		})
		return
	}
	pos := pl.Position()
	cur := lyrics.Index(lines, pos)
	// Redraw as the next line begins.
	if pl.Playing() && cur+1 < len(lines) {
		c.After(lines[cur+1].At - pos + 20*time.Millisecond)
	}
	if key := tr.Source + "\x00" + tr.ID; a.lyricTrack != key {
		a.lyricTrack, a.lyricAt = key, -2
		a.lyricScroll, a.lyricGlide = ui.ScrollState{}, lyricGlide{}
	}
	lag := a.lyricGlide.step(c, &a.lyricScroll)

	scroll := ui.Scroll(c.Key("lyrics")).Grow(1).Basis(0).TrackScroll(&a.lyricScroll).Padding(0, 0, h*0.5, 0)
	a.timedLines(c, scroll, lines, pos, cur, lag, linesStyle{
		size: lyricLineSize, weight: 700, lineHeight: lyricLineHeight,
		anchor: 0.5, fade: !scroll.Hovered(), wrap: 0.75,
	}, nil)
}

// linesStyle is how timedLines sets its lines: the size, weight and
// leading of their type.
type linesStyle struct {
	size       float32
	weight     int
	lineHeight float32
	// text is the lines' color, Now Playing's primary text when unset, and
	// hover a line's under the pointer, its secondary text when unset.
	text, hover ui.Color
	// anchor is how far down the view the line sung is brought, a third of
	// the way when unset.
	anchor float32
	// fade fades the lines away from the one sung, as LyricsListViewItem's
	// _Faded states: those sung gone, those to come fainter the further.
	fade bool
	// wrap, if set, is the share of the width the words wrap in, as the
	// full screen's lines keep to three quarters (FullScreenWidthState).
	wrap float32
}

// lyricOpacity is how opaque the line i lines after the one sung shows
// (before it, i negative), as LyricsListViewItem's CurrentStates have it:
// the one sung 1, the rest a quarter; fading, those sung gone and those to
// come a quarter, a tenth, a twentieth, then gone.
func lyricOpacity(i int, fade bool) float32 {
	switch {
	case i == 0:
		return 1
	case !fade:
		return 0.25
	case i == 1:
		return 0.25
	case i == 2:
		return 0.1
	case i == 3:
		return 0.05
	}
	return 0
}

// lyricFollow is where lines that follow a song keep their place: their
// scroll, the glide to the line sung and the line it went to.
type lyricFollow struct {
	scroll *ui.ScrollState
	glide  *lyricGlide
	at     *int
}

// lyricState holds lines following a song, for a view of its own, and the
// song they follow.
type lyricState struct {
	scroll ui.ScrollState
	glide  lyricGlide
	at     int
	track  string
}

func (s *lyricState) follow() lyricFollow { return lyricFollow{&s.scroll, &s.glide, &s.at} }

// reset starts the lines afresh for the song key, at its top.
func (s *lyricState) reset(key string) {
	*s = lyricState{track: key, at: -2}
}

// timedLines fills scroll with lines that follow the track playing, in
// Now Playing (timedLinesIn).
func (a *app) timedLines(c *ui.Context, scroll ui.Element, lines []lyrics.Line, pos time.Duration, cur int, lag float32, st linesStyle, foot func()) {
	a.timedLinesIn(c, lyricFollow{&a.lyricScroll, &a.lyricGlide, &a.lyricAt}, scroll, lines, pos, cur, lag, st, foot)
}

// timedLinesIn fills scroll with lines that follow the track playing at
// pos, as KaraokeLyricsView sets them: each a button, 20 in from the sides
// and 16 from the next, the line at cur lit and its words lit as they are
// sung, the others faint, brightening to secondary text under the pointer.
// The line sung is brought to st.anchor of the way down once it changes,
// but none with cur -1 before the first; a click on one seeks to it. The
// lines are held back by lag, how far the glide to the line lit has still
// to go (lyricGlide). foot, if set, follows the lines.
func (a *app) timedLinesIn(c *ui.Context, f lyricFollow, scroll ui.Element, lines []lyrics.Line, pos time.Duration, cur int, lag float32, st linesStyle, foot func()) {
	pl := a.pl
	text, hover, anchor := st.text, st.hover, st.anchor
	if text.A == 0 {
		text = npPrimary
	}
	if hover.A == 0 {
		hover = npSecondary
	}
	if anchor == 0 {
		anchor = 0.3
	}
	var active ui.Element
	// Japanese lyrics are drawn in a Japanese font, kanji and kana alike;
	// their translations in the app's language.
	lang := lyrics.Lang(lines)
	scroll.Children(func() {
		ui.Column(c).Translate(0, -lag).Children(func() {
			for i, l := range lines {
				line := ui.ButtonBase(c.Key(i)).Column().AlignItems(ui.Start).Padding(16, npLinePad).Gap(4).FocusRing(false).Label(l.Text)
				on := i == cur
				hovered := line.Hovered() && !on
				alpha := lyricOpacity(i-cur, st.fade)
				if hovered {
					// NotCurrentHover: all there, in secondary text.
					alpha = 1
				}
				// A line lights in 0.2 s and dims over 0.8 once sung; one to
				// come fades in 0.2 s. As a pose, in frames that only paint,
				// rather than building the view at the display's rate.
				dur := 200 * time.Millisecond
				if i < cur {
					dur = 800 * time.Millisecond
				}
				line.AnimatePose(ui.Pose{Fade: 1 - alpha}, ui.Animation{Duration: dur})
				color := text
				if hovered {
					color = hover
				}
				line.Children(func() {
					words := ui.Column(c).AlignItems(ui.Start).Gap(4)
					if st.wrap > 0 {
						words.MaxWidthPercent(st.wrap * 100)
					}
					words.Children(func() {
						if on && len(l.Words) > 0 {
							// The line sung lights up word by word as it is
							// sung, from TextFillColorTertiary to Primary.
							unsung := text.Alpha(0.3)
							ui.RichText(c.Key("words")).Lang(lang).FontSize(st.size).FontWeight(st.weight).LineHeight(st.lineHeight).Children(func() {
								for wi, wd := range l.Words {
									lit := clamp01(float32((pos - wd.Start).Seconds() / max(0.05, (wd.End-wd.Start).Seconds())))
									ui.Text(c.Key(wi), wd.Text).TextColor(unsung.Mix(text, lit))
								}
							})
							if pl.Playing() {
								// Words brighten smoothly enough at 25 frames a second.
								c.After(40 * time.Millisecond)
							}
						} else {
							ui.Text(c, l.Text).Lang(lang).FontSize(st.size).FontWeight(st.weight).LineHeight(st.lineHeight).TextColor(color)
						}
						if l.Translation != "" {
							ui.Text(c, l.Translation).FontSize(st.size * 0.6).FontWeight(weightSemibold).TextColor(text.Alpha(0.6))
						}
					})
				})
				if line.Clicked() {
					pl.Seek(l.At)
				}
				if on {
					active = line
				}
			}
		})
		if foot != nil {
			foot()
		}
	})
	// Bring the line sung to its place, once it changed.
	if cur != *f.at {
		box := scroll.Bounds()
		target := float32(0)
		if active.Valid() {
			// Where the glide is going, without where it still is.
			if lb := active.LayoutBounds(); lb.H > 0 && box.H > 0 {
				target = lb.Y - box.Y + f.scroll.Y - box.H*anchor + lb.H/2
				if anchor < 0.5 {
					target = lb.Y - box.Y + f.scroll.Y - box.H*anchor
				}
			} else {
				return // not laid out yet: the next frame scrolls
			}
		}
		*f.at = cur
		f.glide.to(c, f.scroll, min(max(0, target), f.scroll.MaxY))
	}
}

// lyricGlide scrolls the lyrics to the line sung, as a critically damped
// spring, as ScrollTo's would. ScrollTo moves the offset in every frame,
// and MyGo builds the view again in the frame after each that moved it,
// and its spring creeps over the last pixel for half a second: with a line
// following another every second or two, most of a song. So the offset
// goes to the line at once, in one frame, and the lines are held back by
// what the glide has still to go, its lag, which settles to nothing within
// half a pixel.
type lyricGlide struct {
	on bool
	// The lag t after start: (a + b·t)·e^(−ωt), in DIPs.
	a, b  float64
	start time.Time
	// The offset it goes to, set in the next frame (pending), with the lag
	// that holds the lines back from it: the layout of the frame that
	// chose it takes the offset too, the lines built without the lag.
	target  float32
	pending bool
	set     float32 // the offset it set
}

// lyricOmega is the spring's ω: a line or two away, it comes within half a
// pixel in about 800 ms.
const lyricOmega = 10

// at returns the lag at now, and how fast it changes, in DIPs a second.
func (g *lyricGlide) at(now time.Time) (lag, v float64) {
	if !g.on {
		return 0, 0
	}
	t := now.Sub(g.start).Seconds()
	e := math.Exp(-lyricOmega * t)
	return (g.a + g.b*t) * e, (g.b - lyricOmega*(g.a+g.b*t)) * e
}

// to scrolls s to target from the next frame, gliding from where it
// shows, at the speed it went if it was on its way.
func (g *lyricGlide) to(c *ui.Context, s *ui.ScrollState, target float32) {
	now := c.Now()
	lag, v := g.at(now)
	shown := float64(s.Y) + lag
	g.target, g.pending = target, true
	g.on = !c.Preferences().ReduceMotion
	g.start, g.a = now, shown-float64(target)
	g.b = v + lyricOmega*g.a
	c.AnimationFrame()
}

// step returns the lag of the lines in this frame, and asks for the next
// while there is one. The listener scrolling stops the glide where it
// shows.
func (g *lyricGlide) step(c *ui.Context, s *ui.ScrollState) float32 {
	if g.pending {
		s.Y, g.set, g.pending = g.target, g.target, false
	}
	if !g.on {
		return 0
	}
	lag, v := g.at(c.Now())
	if s.Y != g.set {
		// The listener took over: the offset takes what showed.
		s.Y, g.on = max(0, min(s.Y+float32(lag), s.MaxY)), false
		return 0
	}
	if math.Abs(lag) < 0.5 && math.Abs(v) < 20 {
		g.on = false
		return 0
	}
	c.AnimationFrame()
	return float32(lag)
}
