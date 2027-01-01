package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The pages' layout, as the design's ContentPage lays out its
// own: content no wider than MaxContentAreaWidth, centred, and inset by
// pageInset from the page's edges; under the transport bar, which pages
// scroll under, a page's title in ExtraLargeTitleEmph, then its sections,
// each a header over a shelf of lockups that pages sideways.

const (
	// maxContentWidth is MaxContentAreaWidth: wider, the content centres.
	maxContentWidth = 1680
	// pageTopGap is the room between the transport bar and the first of
	// a page, and pageFootGap the room under its last.
	pageTopGap  = 30
	pageFootGap = 40
	// The design's type ramp, where it isn't Fluent's: LargeTitle,
	// Title1, Title2 (a section's title) and Title3.
	typeLargeTitle   = 26
	typeTitle1       = 24
	typeSectionTitle = 17
	typeTitle3       = 16
	weightBold       = 700
	// lockupRadius rounds a lockup's artwork (LockupMediumCornerRadius),
	// detailArtRadius the artwork heading an album or a playlist, and
	// heroRadius the card leading Home.
	lockupRadius    = 8
	detailArtRadius = 14
	heroRadius      = 12
	// lockupGap is the room between two lockups: a GridViewItem's margin
	// and padding on both.
	lockupGap = 20
)

// effectiveWidth is the window's width, or its last non-zero width while
// minimized (Windows reports a 0x0 client area while minimized), so minimizing
// never collapses breakpoints or the navigation pane to the rail.
func (a *app) effectiveWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	if w <= 0 && a.lastWinW > 0 {
		return a.lastWinW
	}
	return w
}

// expectedPageOff is the width taken beside the page before the first layout
// pass has measured pageRoot's bounds: the sidebar or navigation pane (and
// main's 1px left border in the layered shell), plus an inline side pane.
func (a *app) expectedPageOff(c *ui.Context) float32 {
	w := a.effectiveWidth(c)
	var off float32
	if layered {
		if a.wide(c) && !a.paneCompact {
			off = paneWidth + 1
		} else {
			off = railWidth + 1
		}
	} else {
		off = sidebarWidth
	}
	if a.sidePane != sideNone && w >= sidePaneSnap {
		off += sidePaneWidth
	}
	return off
}

// pageWidth is the width of the page showing: the window's, less what the
// panes beside it took as it last laid out, which the page measures.
func (a *app) pageWidth(c *ui.Context) float32 {
	w := a.effectiveWidth(c)
	if a.pageOffOK {
		return max(w-a.pageOff, 0)
	}
	return max(w-a.expectedPageOff(c), 0)
}

// viewPortSmall, viewPortMedium and viewPortLarge are where the design's
// breakpoints are (ViewPortSizeSmallMin, MediumMin and LargeMin): of the
// window's width, as its AdaptiveTriggers' MinWindowWidth has them.
const (
	viewPortSmall  = 740
	viewPortMedium = 1000
	viewPortLarge  = 1320
)

// windowWidth is the width of the window, which the design's breakpoints
// go by.
func windowWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	return w
}

// pageRoot is the element a page is built in, keyed by the page: content
// that comes once the page loaded enters it, as the design's does, in
// place of the skeleton it was built in first. It measures the page's
// width, and builds the page again if what it was built for has changed.
func (a *app) pageRoot(c *ui.Context) ui.Element { return a.pageRootKeyed(c, a.route) }

// pageRootKeyed is pageRoot keyed by key: a page whose tabs are routes of
// their own keeps its root as they switch, for them to slide.
func (a *app) pageRootKeyed(c *ui.Context, key any) ui.Element {
	if a.shelfRoute != a.route {
		a.shelfRoute, a.shelves = a.route, nil
	}
	root := ui.Box(c.Key(key)).Grow(1).MinWidth(0)
	// Skip measuring on frames whose layout is snapping (startup, resize,
	// maximize, unmaximize, minimize, restore): root.Bounds() still reflects
	// the previous frame's window size, so w - b.W would record a stale offset
	// and bounce the page width on the next frame.
	if !a.snapPane(c) {
		if b := root.Bounds(); b.W > 0 {
			w, _ := c.Size()
			off := w - b.W
			prev := a.pageOff
			if !a.pageOffOK {
				prev = a.expectedPageOff(c)
			}
			a.pageOff, a.pageOffOK = off, true
			if off != prev {
				c.AnimationFrame()
			}
		}
	}
	return root
}

// gutter is how far in from the page's sides its content is: pageInset,
// and more on a page wider than the content may be.
func (a *app) gutter(c *ui.Context) float32 {
	return pageInset + max(0, (a.pageWidth(c)-2*pageInset-maxContentWidth)/2)
}

// contentWidth is the width of the page's content, between its gutters.
func (a *app) contentWidth(c *ui.Context) float32 {
	return max(min(a.pageWidth(c)-2*pageInset, maxContentWidth), 0)
}

// lockupsAcross is how many lockups a shelf or a grid shows in a window w
// wide, by the design's breakpoints: five in a large window, four in a
// medium one, three in a small one, two narrower; a round lockup, an
// artist's, one more.
func lockupsAcross(w float32, round bool) int {
	n := 2
	switch {
	case w >= viewPortLarge:
		n = 5
	case w >= viewPortMedium:
		n = 4
	case w >= viewPortSmall:
		n = 3
	}
	if round {
		n++
	}
	return n
}

// lockupWidth is the width of each of n lockups across the content.
func (a *app) lockupWidth(c *ui.Context, n int) float32 {
	return max((a.contentWidth(c)-lockupGap*float32(n-1))/float32(n), 40)
}

// scrollPage scrolls a page of cards and rows between the gutters, under
// the transport bar: content, which comes once the page has loaded, enters
// as it does.
func (a *app) scrollPage(c *ui.Context, content func()) {
	top, bottom := a.insets(c)
	g := a.gutter(c)
	a.pageRoot(c).Children(func() {
		ui.Scroll(c.Key("scroll")).TrackScroll(&a.pageScroll).Grow(1).
			Padding(top+pageTopGap, g, bottom+pageFootGap, g).ScrollbarInsets(top, 0, bottom, 0).
			Transition(entrance(24)).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			content()
		})
	})
}

// pageTitle heads a page as PageFlatHeaderTemplate does: its title in
// ExtraLargeTitleEmph, padded 33 over and 7 under, and what goes with it,
// as its tabs, at its end, 20 from it and centred on it.
func (a *app) pageTitle(c *ui.Context, title string, accessory func()) {
	ui.Row(c).AlignItems(ui.Center).Gap(20).Padding(3, 0, 7, 0).Children(func() {
		ui.Text(c, title).FontSize(typePageTitle).FontWeight(weightBold).LineHeight(40.0 / typePageTitle).Grow(1).Shrink(1).MinWidth(0)
		if accessory != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(accessory)
		}
	})
}

// sectionTitle heads a section as DefaultSectionHeaderTemplate does: its
// title in Title2Emph, which, if more is set, is a link to all of it, a
// chevron after it.
func (a *app) sectionTitle(c *ui.Context, title string, more func()) {
	a.sectionHeader(c, title, "", more)
}

// sectionHeader is sectionTitle with the line under the title that
// DefaultSectionHeaderTemplate's subtitles take, in the secondary color,
// if sub is set; the two 15 from what is over and under them.
func (a *app) sectionHeader(c *ui.Context, title, sub string, more func()) {
	p := a.pal
	ui.Column(c).Margin(15, 0).AlignItems(ui.Start).Children(func() {
		if more == nil {
			ui.Text(c, title).FontSize(typeSectionTitle).FontWeight(weightBold).LineHeight(22.0 / typeSectionTitle).SingleLine()
		} else {
			// The Hyperlink, UnderlineStyle None: its text dims under the
			// pointer.
			link := ui.ButtonBase(c.Key("more")).Row().Gap(4).AlignItems(ui.Center).FocusRing(false).Label(title)
			fg := p.text
			switch {
			case link.Pressed():
				fg = p.faint
			case link.Hovered():
				fg = p.muted
			}
			link.TextColor(link.AnimateColor("fg", fg, fluentFast)).Children(func() {
				ui.Text(c, title).FontSize(typeSectionTitle).FontWeight(weightBold).LineHeight(22.0 / typeSectionTitle).SingleLine().Shrink(1).MinWidth(0)
				// ChevronFontSize 14.
				ui.Icon(c, atWeight(iconForward, symbolMedium)).Size(symbolSize(14), symbolSize(14))
			})
			if link.Clicked() {
				more()
			}
		}
		if sub != "" {
			ui.Text(c, sub).FontSize(typeBody).LineHeight(16.0 / typeBody).TextColor(p.muted).MaxLines(2)
		}
	})
}

// separator is the line closing a section (SecondarySeparatorBrush).
func (a *app) separator(c *ui.Context) ui.Element {
	return ui.Box(c).Height(1).Shrink(0).Background(a.pal.design.separator)
}

// lockupGrid lays n lockups out in rows, as many across as a shelf shows.
func (a *app) lockupGrid(c *ui.Context, n int, round bool, item func(c *ui.Context, i int)) {
	across := lockupsAcross(a.effectiveWidth(c), round)
	ui.Grid(c).Columns(across).GapX(lockupGap).GapY(24).Children(func() {
		for i := range n {
			item(c, i)
		}
	})
}

// shelfState is where the shelf key of the page is scrolled to.
func (a *app) shelfState(key string) *ui.ScrollState {
	if a.shelves == nil {
		a.shelves = map[string]*ui.ScrollState{}
	}
	st := a.shelves[key]
	if st == nil {
		st = &ui.ScrollState{}
		a.shelves[key] = st
	}
	return st
}

// shelfPage is how long a shelf takes to page sideways.
var shelfPage = ui.Animation{Duration: 400 * time.Millisecond, Ease: fluentDecelerate}

// shelf is a row of n lockups, as ShelfView shows a section: as many across
// as the page's breakpoint has, from the gutter, scrolling sideways to the
// page's edges. Under the pointer, arrows at its sides page it, each while
// there's more that way.
func (a *app) shelf(c *ui.Context, key string, n int, round bool, item func(c *ui.Context, i int)) {
	across := lockupsAcross(a.effectiveWidth(c), round)
	w := a.lockupWidth(c, across)
	a.shelfOf(c, key, n, across, w/2, item)
}

// shelfOf is shelf of n items, across at a time, its arrows centred on y.
func (a *app) shelfOf(c *ui.Context, key string, n, across int, y float32, item func(c *ui.Context, i int)) {
	st := a.shelfState(key)
	g := a.gutter(c)
	w := a.lockupWidth(c, across)
	pitch := w + lockupGap
	box := ui.Box(c.Key(key))
	hovered := box.Hovered()
	box.Children(func() {
		ui.ScrollHorizontal(c.Key("strip")).TrackScroll(st).Scrollbars(false).Padding(0, g).Gap(lockupGap).AlignItems(ui.Start).Children(func() {
			for i := range n {
				ui.Box(c.Key(i)).Width(w).Shrink(0).Children(func() { item(c, i) })
			}
		})
		// Paged so a lockup starts at the gutter, but at the end, where the
		// last ends at the other.
		page := func(by int) {
			x := float32(int(st.X/pitch+0.5)+by*across) * pitch
			st.ScrollTo(max(0, min(x, st.MaxX)), st.Y, shelfPage)
		}
		back := box.AnimateTo("back", b2f(hovered && st.X > 0.5), fluentNormal)
		next := box.AnimateTo("next", b2f(hovered && st.X < st.MaxX-0.5), fluentNormal)
		// ArrowGrid's padding: 20 in from the page's edges.
		if back > 0.01 && a.shelfArrow(c.Key("back"), iconBack, T("Previous Page"), back, y-20).Left(max(g-20, 4)).Clicked() {
			page(-1)
		}
		if next > 0.01 && a.shelfArrow(c.Key("next"), iconForward, T("Next Page"), next, y-20).Right(max(g-20, 4)).Clicked() {
			page(1)
		}
	})
}

// shelfArrow is one of a shelf's arrows, as ChromeButtonStyle: 24 wide and
// 40 tall, at y, filled only under the pointer, as far faded in as in.
func (a *app) shelfArrow(c *ui.Context, icon *ui.SVG, label string, in, y float32) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Absolute().Top(y).Size(24, 40).Center().Radius(radiusControl).FocusRing(false).Label(label)
	// On acrylic, for it lies over the lockup peeking in at the page's
	// edge.
	bg := ui.Transparent
	switch {
	case b.Pressed():
		bg = p.pressed
	case b.Hovered():
		bg = p.hover
	}
	b.Material(paneAcrylic(p)).Background(b.AnimateColor("bg", bg, fluentFast)).Opacity(in).TextColor(p.text)
	// PaginationChevronFontIconStyle: 24, Medium, overhanging the button
	// as the design's does (Margin -8).
	b.Children(func() { ui.Icon(c, atWeight(icon, symbolMedium)).Size(symbolSize(24), symbolSize(24)).Shrink(0) })
	return b
}

// lockup is what a lockup shows: SquareLockupTemplate's artwork over a
// title and a subtitle, or CircleLockupTemplate's, round, for a person.
type lockup struct {
	name, sub string
	cover     string
	icon      *ui.SVG // shown where there's no cover
	round     bool
	// play, if set, plays it from the button on its artwork, and menu, if
	// set, is the menu of the … button by it: both show under the pointer.
	play func()
	menu func(m *ui.Menu)
}

// lockupCard shows l: its artwork, edged inside by a hairline, which a
// dim covers under the pointer, with its buttons, fading in; under it,
// its title and subtitle. It reports whether it was clicked.
func (a *app) lockupCard(c *ui.Context, l lockup) bool {
	p := a.pal
	radius := float32(lockupRadius)
	if l.round {
		radius = 999
	}
	card := ui.ButtonBase(c).Column().AlignItems(ui.Stretch).Justify(ui.Start).FocusRing(false).Label(l.name)
	hovered := card.Hovered()
	card.Children(func() {
		art := ui.Box(c).AspectRatio(1).Radius(radius).Shadow(0, 2, 6, 0, p.fluent.shadow.Alpha(0.5))
		over := art.AnimateTo("hover", b2f(hovered), fluentNormal)
		art.Children(func() {
			a.coverFill(c, l.cover, 400, radius)
			if l.cover == "" && l.icon != nil {
				ui.Row(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, l.icon).Size(40, 40).TextColor(p.faint)
				})
			}
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radius).Border(1, innerStroke(p)).PassThrough()
			if over < 0.01 {
				return
			}
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radius).Background(argb("#4C515151")).Opacity(over).Children(func() {
				if l.play != nil && !l.round {
					if a.materialButton(c.Key("play"), iconPlay, T("Play")).Absolute().Left(8).Bottom(8).Clicked() {
						l.play()
					}
				}
				if l.menu != nil && !l.round {
					a.materialButton(c.Key("more"), iconMore, T("More")).Absolute().Right(8).Bottom(8).Menu(l.menu)
				}
			})
		})
		// TitleSubtitleControl: 6 under the artwork, at least 60 tall, the
		// title in Body on a line, the subtitle under it in secondary text
		// on two; a person's, CircleLockupTemplate's, centred, its title on
		// two lines and its subtitle on one, at least 56.
		minH := float32(60)
		if l.round {
			minH = 56
		}
		ui.Column(c).Margin(6, 0, 0, 0).MinHeight(minH).Children(func() {
			name := ui.Text(c, l.name).FontSize(typeBody).LineHeight(16.0 / typeBody).SingleLine()
			if l.round {
				name.AlignSelf(ui.Center).MaxLines(2).TextAlign(ui.Center)
			}
			if l.sub != "" {
				sub := ui.Text(c, l.sub).FontSize(typeBody).LineHeight(16.0 / typeBody).TextColor(p.muted).MaxLines(2)
				if l.round {
					sub.AlignSelf(ui.Center).TextAlign(ui.Center).SingleLine().Margin(6, 0, 0, 0)
				}
			}
		})
	})
	return card.Clicked()
}

// innerStroke edges artwork inside (InnerStrokeBrush), so that a white cover
// keeps its edge on a white page.
func innerStroke(p palette) ui.Color {
	if p.dark {
		return argb("#3BEEF2FF").Alpha(0.5)
	}
	return argb("#19000000")
}

// materialButton is a round button over artwork (MaterialSmallGlyphButton):
// 32 across, of acrylic gray, lighter under the pointer, its glyph white.
func (a *app) materialButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Size(32, 32).Center().Radius(16).FocusRing(false).Label(label).TextColor(white)
	tint := argb("#4D808080")
	switch {
	case b.Pressed():
		tint = argb("#33808080")
	case b.Hovered():
		tint = argb("#66A0A0A0")
	}
	b.Material(acrylic{Blur: 20, Tint: b.AnimateColor("tint", tint, fluentFast)})
	b.Children(func() {
		// ChromeSymbolSmallFontIconStyle: 14.
		size := symbolSize(14)
		if icon == iconPlay {
			ui.Icon(c, icon).Size(size, size).Margin(0, 0, 0, 2)
			return
		}
		ui.Icon(c, icon).Size(size, size)
	})
	return b
}

// pillPlayButton is the pill that plays a page: 36 tall,
// at least 130 wide and round at its ends, gray as subtleFill has it, its
// icon 5 from its label in Title3Emph.
func (a *app) pillPlayButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Height(pillHeight).MinWidth(130).PaddingX(20).Gap(5).Radius(pillHeight / 2).
		AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label(label)
	b.Background(b.AnimateColor("bg", a.subtleFill(b), fluentFast)).TextColor(a.pal.text)
	b.Children(func() {
		// ChromeSymbolMediumFontIconStyle: 16, Medium.
		ui.Icon(c, atWeight(icon, symbolMedium)).Size(symbolSize(16), symbolSize(16))
		ui.Text(c, label).FontSize(typeTitle3).FontWeight(weightBold).LineHeight(20.0 / typeTitle3).SingleLine()
	})
	return b
}

// glyphButton is a round button of an icon alone, beside the play pills,
// as gray as the one that isn't the accent's.
func (a *app) glyphButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Size(pillHeight, pillHeight).Center().Radius(pillHeight / 2).FocusRing(false).Label(label).TextColor(a.pal.text)
	b.Background(b.AnimateColor("bg", a.subtleFill(b), fluentFast))
	// ChromeSymbolMediumFontIconStyle: 16, Medium.
	b.Children(func() { ui.Icon(c, atWeight(icon, symbolMedium)).Size(symbolSize(16), symbolSize(16)) })
	return b
}

// subtleFill is what fills a gray pill, b, as it rests, is hovered and is
// pressed: ControlAltFillColorTertiary in the light, ControlFillColorDefault
// in the dark.
func (a *app) subtleFill(b ui.Element) ui.Color {
	f := a.pal.fluent
	rest, hover, press := f.controlAltTertiary, f.controlAltQuarternary, f.controlAltSecondary
	if a.pal.dark {
		rest, hover, press = f.controlFill, f.controlFillHover, f.controlFillPressed
	}
	switch {
	case b.Pressed():
		return press
	case b.Hovered():
		return hover
	}
	return rest
}

// emptyState is EmptyStateLockup: an icon, 20 over a title in Title2Emph,
// what to do in Title3 in the secondary color, and the action that does it,
// centred, no wider than 440.
func (a *app) emptyState(c *ui.Context, icon *ui.SVG, title, sub string, action func()) {
	p := a.pal
	ui.Column(c.Key("empty-state")).MaxWidth(440).Margin(40).AlignSelf(ui.Center).AlignItems(ui.Center).Children(func() {
		// ChromeSymbolEmptyStateFontIconStyle: 50.
		ui.Icon(c, icon).Size(symbolSize(50), symbolSize(50)).TextColor(p.muted).Margin(0, 0, 20, 0)
		ui.Text(c, title).FontSize(typeSectionTitle).FontWeight(weightBold).LineHeight(22.0 / typeSectionTitle).TextAlign(ui.Center)
		if sub != "" {
			ui.Text(c, sub).FontSize(typeTitle3).LineHeight(20.0/typeTitle3).TextColor(p.muted).TextAlign(ui.Center).Margin(2, 0, 0, 0)
		}
		if action != nil {
			ui.Box(c).Margin(16, 0).Children(action)
		}
	})
}

// emptyAction is EmptyStateLockup's ActionButton: a standard button, its
// label in the accent's text color.
func (a *app) emptyAction(c *ui.Context, label string) ui.Element {
	return standardButton(c, nil, label, a.pal).TextColor(a.pal.accentText)
}
