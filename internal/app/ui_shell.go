package app

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// The shell off macOS, as its MainPage and Sidebar lay
// it out: a navigation pane, docked beside the
// content on wide windows and closed to a rail on narrow ones, where it
// opens over the content; the transport bar floating over the top of the
// content column, the page scrolling under it; and lyrics and the queue in
// a pane along the right.

// The rows of the navigation pane, from its top: the header, with the
// app's icon and name and its … button, and the back button at its start
// while it shows; the hamburger, at paneButtonsTop; the search box at 88,
// then the items, which scroll from paneItemsGap under it. The rail keeps
// the items where the pane has them, and the back button and the hamburger
// where the pane has them.
const (
	paneHeaderHeight = 40
	// paneBackTop is where the back button sits, at the top of
	// ButtonHolderGrid, over the header's start in the open pane.
	paneBackTop    = 4
	paneButtonsTop = 46
	paneSearchTop  = 88
	paneItemsGap   = 12
	// paneButtonW and paneButtonH are the hamburger's and the back
	// button's size (NavigationBackButtonWidth and Height), and the rail's
	// items'.
	paneButtonW = 40
	paneButtonH = 36
	// sidePaneSnap is RightContentPaneSnapPoint: narrower, the side pane
	// lies over the content, as ContentSplitView's Overlay, rather than
	// beside it.
	sidePaneSnap = 1440
	// mainMenuWidth is the width of the main menu (MoreButtonFlyout).
	mainMenuWidth = 311
)

// shell lays out the window as MainPage does: the pane beside the
// content column, which holds the page and the side pane under the
// transport bar; then the pane over the content, opened from the rail.
// Covered by Now Playing, the frame holds nothing, as on macOS.
func (a *app) shell(c *ui.Context, npOpen, npSettled bool) {
	p := a.pal
	// Counts the builds that showed no selection indicator.
	if !a.navInd.built {
		a.navIndMisses++
	}
	a.navInd.built = false
	expanded, overlay := a.paneMode(c)
	frame := ui.Row(c.Key("shell")).Fill().AlignItems(ui.Stretch)
	if !c.Vibrancy() {
		frame.Background(p.sidebar)
	}
	frame.Children(func() {
		if npOpen && npSettled {
			return
		}
		a.dockedPane(c, expanded, overlay)
		// Keyed, so that a popover of the pane opening or closing keeps
		// what the page holds. Its edge along the pane is the content
		// grid's, NavigationViewContentGridBorderThickness.
		main := ui.Box(c.Key("main")).Grow(1).MinWidth(0).Background(p.bg).Clip().
			BorderWidth(0, 0, 0, 1).BorderColor(p.fluent.cardStroke)
		main.Children(func() {
			ui.Row(c.Key("split")).Grow(1).AlignItems(ui.Stretch).Children(func() {
				// The page comes in as it's navigated to, up from below,
				// fading in (EntranceNavigationTransitionInfo): keyed by its
				// route, a new page is a new element, which enters.
				ui.Column(c.Key(pageKey{a.route})).Grow(1).MinWidth(0).AlignItems(ui.Stretch).
					Transition(pageEntrance).Children(func() { a.content(c) })
				a.sidePaneSplit(c)
			})
			// Over the page and the side pane alike, as the design's
			// bar spans ContentSplitView. At the foot, the strip the
			// window buttons sit in, which drags the window, takes the
			// top.
			if !a.barAtTop() {
				a.pageTop(c)
			}
			a.transportBar(c)
		})
	})
	a.overlayPane(c, overlay)
}

// pageKey keys the page's column by the route it shows.
type pageKey struct{ r route }

// wide reports whether the window has room for the pane docked open
// beside the content, the side pane too while it shows (MainPage's
// NormalWindowSnapPoint, and NormalWindowWithRightContentPaneSnapPoint).
func (a *app) wide(c *ui.Context) bool {
	w := a.effectiveWidth(c)
	snap := float32(dockSnap)
	if a.sidePane != sideNone {
		snap = dockSnapWithSidePane
	}
	return w >= snap
}

// paneMode says how the navigation pane shows: docked open beside the
// content (expanded), or as the rail, with the pane over the content
// while overlay. A wide window docks it unless the listener folded it, and
// forgets it was opened over the content, as there's no room for that.
func (a *app) paneMode(c *ui.Context) (expanded, overlay bool) {
	if a.wide(c) {
		a.paneOpen = false
		return !a.paneCompact, false
	}
	return false, a.paneOpen
}

// togglePane is the hamburger: on a wide window it folds the docked pane
// to the rail and back, and on a narrow one it opens the pane over the
// content and closes it.
func (a *app) togglePane(c *ui.Context) {
	if a.wide(c) {
		a.paneCompact = !a.paneCompact
		return
	}
	a.paneOpen = !a.paneOpen
}

// revealPane opens the pane wherever it shows, for its search box, say.
func (a *app) revealPane(c *ui.Context) {
	if a.wide(c) {
		a.paneCompact = false
		return
	}
	a.paneOpen = true
}

// closeFlyouts puts away what the pane drops, as a page is navigated to.
func (a *app) closeFlyouts() {
	a.paneOpen, a.libraryFlyout, a.playlistsFlyout, a.mainMenuOpen, a.libraryEditOpen = false, false, false, false, false
}

// snapPane reports whether panes should jump straight to their target widths
// rather than animating: while the window is hidden/minimized or on the first
// frame after opening, restoring, maximizing, unmaximizing, or resizing, so
// window-size transitions never animate panes or bounce content across frames.
func (a *app) snapPane(c *ui.Context) bool {
	w, h := c.Size()
	return a.snapLayout || w <= 0 || h <= 0 || c.WindowHidden() || (a.win != nil && (!a.win.IsVisible() || a.win.IsMinimized()))
}

// dockedPane is the pane beside the content: paneWidth wide and open, or
// the rail, railWidth wide, going from one to the other over
// fluentNormal. Where nothing in it takes the press, it moves the window,
// as the title bar it reaches up into would.
func (a *app) dockedPane(c *ui.Context, expanded, overlay bool) {
	target := float32(railWidth)
	if expanded {
		target = paneWidth
	}
	col := ui.Column(c.Key("nav-pane")).Shrink(0).ClipX().DragWindow()
	var w float32
	if a.snapPane(c) {
		w = col.Jump("w", target)
	} else {
		w = col.AnimateTo("w", target, fluentNormal)
	}
	col.Width(w).Children(func() {
		if expanded {
			a.navPane(c)
		} else {
			a.rail(c, overlay)
		}
	})
}

// overlayPane is the pane opened from the rail over the content, as
// NavigationView's in its compact mode: on acrylic, with a shadow and the
// corners at its end rounded, sliding in from the window's edge and back.
// A click beside it, on what SplitViewLightDismiss covers, or Escape
// (shortcuts) closes it.
func (a *app) overlayPane(c *ui.Context, open bool) {
	if !open {
		return
	}
	p := a.pal
	dismiss := ui.ButtonBase(c.Key("light-dismiss")).Absolute().Top(0).Left(railWidth).Right(0).Bottom(0).
		FocusRing(false).TabStop(false).AccessHidden(true)
	if dismiss.Clicked() {
		a.paneOpen = false
	}
	slide := ui.ElementTransition{
		Duration: fluentNormal.Duration, Ease: fluentDecelerate,
		ExitDuration: 167 * time.Millisecond, ExitEase: fluentAccelerate,
		Enter: &ui.Motion{X: -paneWidth, Opacity: 1},
		Exit:  &ui.Motion{X: -paneWidth, Opacity: 1},
	}
	// Above the frame as it slides out too: the copy leaving keeps its
	// z-index.
	ui.Column(c.Key("overlay-pane")).Absolute().Top(0).Left(0).Bottom(0).Width(paneWidth).ZIndex(10).
		Material(paneAcrylic(p)).Radius(0, radiusOverlay, radiusOverlay, 0).
		BorderWidth(0, 1, 0, 0).BorderColor(p.fluent.surfaceStroke).Shadow(0, 8, 32, 0, p.fluent.shadow).
		DragWindow().Transition(slide).Children(func() { a.navPane(c) })
}

// sidePaneSplit is the pane along the right of the content, as
// ContentSplitView's (PanePlacement Right): sidePaneWidth wide while it
// shows the lyrics or the queue, sliding in from the window's edge and out
// over fluentNormal; on acrylic, edged at its start, its top left to the
// transport bar over it. Beside the page on a wide window, as its Inline
// mode; over it on a narrower one, as its Overlay.
func (a *app) sidePaneSplit(c *ui.Context) {
	p := a.pal
	target := float32(0)
	if a.sidePane != sideNone {
		target = sidePaneWidth
	}
	box := ui.Box(c.Key("side-pane")).Shrink(0).ClipX()
	var w float32
	if a.snapPane(c) {
		w = box.Jump("w", target)
	} else {
		w = box.AnimateTo("w", target, fluentNormal)
	}
	box.Width(w)
	if a.effectiveWidth(c) < sidePaneSnap {
		// After the page, it paints over it; the transport bar, after it
		// in turn, over both.
		box.Absolute().Top(0).Right(0).Bottom(0)
	}
	if w < 0.5 {
		return
	}
	box.Children(func() {
		// Laid out at its full width, at the box's start: as the box
		// widens, the pane comes in with its edge.
		ui.Column(c.Key("side-pane-content")).Absolute().Top(0).Left(0).Bottom(0).Width(sidePaneWidth).
			Material(paneAcrylic(p)).BorderWidth(0, 0, 0, 1).BorderColor(p.fluent.controlStroke).
			AlignItems(ui.Stretch).Children(func() {
			top, bottom := a.insets(c)
			ui.Box(c).Height(top).Shrink(0)
			a.sidePaneView(c)
			ui.Box(c).Height(bottom).Shrink(0)
		})
	})
}

// navPane is the navigation pane open, paneWidth wide, as Sidebar
// fills NavigationView's: its header, with the back button at its start
// while there's a page to go back to, the hamburger, the search box, the items, which scroll, and the footer,
// pinned under them past a separator.
func (a *app) navPane(c *ui.Context) {
	p := a.pal
	ui.Column(c.Key("pane")).Width(paneWidth).Grow(1).AlignItems(ui.Stretch).Children(func() {
		// PaneHeader: the app's icon, 22 across, 14 in, its name at 48, and
		// the … button at the end, 40 by 28. The back button, while there's
		// a page to go back to, sits at its start, at the top of the
		// template's ButtonHolderGrid, and the header's content moves over
		// for it, as NavigationView widens PaneHeaderCloseButtonColumn.
		back := a.canGoBack()
		header := ui.Row(c.Key("pane-header")).Height(paneHeaderHeight).Shrink(0).PaddingStart(14).PaddingEnd(7).
			AlignItems(ui.Center)
		if back {
			header.PaddingStart(4 + paneButtonW + 10)
		}
		header.Children(func() {
			if back {
				ui.Box(c).Absolute().Left(4).Top(paneBackTop).Children(func() { a.backButton(c) })
			}
			appIcon(c, 22)
			ui.Text(c, mygo.App.Name()).FontSize(typeBody).SingleLine().TextColor(p.text).
				Grow(1).Shrink(1).MinWidth(0).MarginStart(12).IgnoreInput(true)
			more := a.paneButton(c, "main-menu-button", iconMore, 12, 40, 28, T("Sidebar Actions"), false).
				HasPopup(ui.PopupMenu).Expanded(a.mainMenuOpen)
			if more.Clicked() {
				a.mainMenuOpen = !a.mainMenuOpen
			}
			a.mainMenu(c, more)
		})
		// The hamburger, at the foot of ButtonHolderGrid.
		ui.Row(c.Key("pane-buttons")).Height(paneButtonH).Shrink(0).Margin(paneButtonsTop-paneHeaderHeight, 0, 0, 0).
			PaddingStart(4).AlignItems(ui.Center).Children(func() {
			a.hamburger(c, true)
		})
		if a.can("search") {
			a.searchField(c)
		}
		// The items, which scroll between the search box and the footer
		// (MenuItemsScrollViewer).
		ui.Scroll(c.Key("nav")).TrackScroll(&a.navScroll).Grow(1).Margin(paneItemsGap, 0, 0, 0).Children(func() {
			ui.Column(c).AlignItems(ui.Stretch).Children(func() { a.navItems(c) })
		})
		ui.Column(c.Key("pane-footer")).Shrink(0).PaddingY(3).AlignItems(ui.Stretch).Children(func() {
			// NavigationViewItemSeparator, as wide as the items.
			ui.Box(c).Height(1).Margin(0, 4, 2, 4).Background(p.hairline)
			a.footerItems(c, false)
		})
	})
}

// rail is the pane closed, as NavigationView's compact pane: the back button
// and the hamburger at its top, a search button where the search box would
// be, the items' icons where the items would be, those of a section
// dropping its items beside it, and the footer's at its foot. Under the
// pane opened over it, it neither takes the pointer nor reads to
// assistive technology, nor marks the item selected, which the pane does.
func (a *app) rail(c *ui.Context, covered bool) {
	col := ui.Column(c.Key("rail")).Width(railWidth).Grow(1).AlignItems(ui.Center)
	if covered {
		col.AccessHidden(true).IgnoreInput(true)
	}
	col.Children(func() {
		// ButtonHolderGrid: the back button at its top, while there's a
		// page to go back to, else the app's icon in its place, and the
		// hamburger at its foot.
		ui.Column(c).Margin(paneBackTop, 0, 0, 0).Gap(paneButtonsTop - paneButtonH - paneBackTop).Shrink(0).Children(func() {
			if a.canGoBack() {
				a.backButton(c)
			} else {
				ui.Box(c.Key("rail-app-icon")).Size(paneButtonW, paneButtonH).Center().Children(func() { appIcon(c, 20) })
			}
			a.hamburger(c, false)
		})
		if a.can("search") {
			// AutoSuggestBox's button in the compact pane: it opens the
			// pane with the focus in its box.
			b := a.paneButton(c, "rail-search", atWeight(iconSearch, symbolRegular), 16, paneButtonW, paneButtonH, T("Search"), false).Margin(6, 0, 0, 0)
			if b.Clicked() {
				a.focusSearch(c)
			}
		}
		ui.Scroll(c.Key("rail-items")).Grow(1).Margin(paneItemsGap-4, 0, 0, 0).Scrollbars(false).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Children(func() { a.railItems(c, !covered) })
		})
		ui.Column(c.Key("rail-footer")).Shrink(0).PaddingY(3).AlignItems(ui.Center).Children(func() {
			a.footerItems(c, true)
		})
	})
}

// hamburger opens and closes the pane, as NavigationView's TogglePaneButton:
// 40 by 36, named for what it does.
func (a *app) hamburger(c *ui.Context, open bool) {
	label := T("Open Navigation")
	if open {
		label = T("Close Navigation")
	}
	b := a.paneButton(c, "hamburger", atWeight(iconHamburger, symbolRegular), 16, paneButtonW, paneButtonH, label, false).Expanded(open)
	if b.Clicked() {
		if open && a.paneOpen {
			a.paneOpen = false
		} else {
			a.togglePane(c)
		}
	}
}

// canGoBack reports whether there's a page to go back to, which the back
// button shows for.
func (a *app) canGoBack() bool { return len(a.history) > 0 }

// backButton is NavigationView's back button: 40 by 36. It shows only while
// there's a page to go back to, as the design's pane on its home page has
// none.
func (a *app) backButton(c *ui.Context) {
	b := a.paneButton(c, "back", atWeight(iconBack, symbolRegular), 16, paneButtonW, paneButtonH, T("Back"), false)
	if b.Clicked() {
		a.back()
	}
}

// paneButton is a button of the pane's chrome, as SidebarButtonStyle and
// NavigationBackButtonNormalStyle: w by h, its icon iconSize across in
// primary text, subtle as the items are under the pointer and pressed, its
// icon in secondary text as it's pressed and in disabled text while it's
// disabled; its label shows in a tip.
func (a *app) paneButton(c *ui.Context, key string, icon *ui.SVG, iconSize, w, h float32, label string, disabled bool) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c.Key(key)).Size(w, h).Shrink(0).Center().Radius(radiusControl).FocusRing(false).
		Label(label).Disabled(disabled)
	bg, fg := rowFill(b, p, false), p.text
	switch {
	case disabled:
		bg, fg = ui.Transparent, p.fluent.textDisabled
	case b.Pressed():
		fg = p.muted
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	b.Children(func() { ui.Icon(c, icon).Size(iconSize, iconSize) })
	fluentTip(c, b, label, p)
	return b
}

// navOpts say how an item of the pane shows.
type navOpts struct {
	selected  bool // what it opens shows
	indicator bool // it marks so with the selection indicator
	compact   bool // in the rail: 40 wide, its icon alone
}

// navButton is a NavigationViewItem: 36 tall, 2 from the next above and
// below and 4 in from the pane's sides, or 40 wide in the rail; subtle,
// filled as rowFill says, its label in secondary text as it's pressed, and
// marked by the selection indicator while it's selected. content lays out
// what it holds. Its label names it, and shows in a tip in the rail.
func (a *app) navButton(c *ui.Context, key any, label string, o navOpts, content func()) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c.Key(key)).Height(navRowHeight).Margin(2, 4, 2, 4).Shrink(0).Radius(radiusControl).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(label)
	if o.compact {
		b.Width(paneButtonW).Margin(2, 0, 2, 0).Justify(ui.Center)
		fluentTip(c, b, label, p)
	}
	fg := p.text
	if b.Pressed() {
		fg = p.muted
	}
	b.Background(b.AnimateColor("bg", rowFill(b, p, o.selected), fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	b.Children(func() {
		if o.selected && o.indicator {
			a.navIndicator(c, b, navIndicatorOwner{key, o.compact})
		}
		content()
	})
	return b
}

// navIndicatorAt is where the selection indicator showed.
type navIndicatorAt struct {
	owner any     // the item it marked: navIndicatorOwner
	top   float32 // its top, in the window
	ok    bool    // it showed where it rests, so top is known
	built bool    // the shell's build under way showed it
}

// navIndicatorOwner names an item that the indicator marks: its key, and
// whether it's in the rail, as the pane and the rail list the same pages.
type navIndicatorOwner struct {
	key     any
	compact bool
}

// The selection indicator's motion, as NavigationView's
// PlayIndicatorAnimations: over 600 ms, the edge leading the way reaches
// the item selected in the first third, speeding up, as the indicator
// stretches over the way; the other edge follows over the rest, slowing
// down, as it shrinks back.
var (
	navIndicatorLead  = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(0.9, 0.1, 1, 0.2)}
	navIndicatorTrail = ui.Animation{Duration: 400 * time.Millisecond, Delay: 200 * time.Millisecond, Ease: ui.CubicBezier(0.1, 0.9, 0.2, 1)}
)

// navIndicatorLeadKey and navIndicatorTrailKey key the offsets of the
// indicator's edges from where it rests, the leading one and the other.
type (
	navIndicatorLeadKey  struct{}
	navIndicatorTrailKey struct{}
)

// navIndicatorHeight is the indicator's height at rest.
const navIndicatorHeight = 16

// navIndicator is NavigationViewItem's SelectionIndicator: a pill of the
// accent 3 by 16 at the leading edge of item, which owner names. Where
// it just showed at another item, it comes from there, stretching and
// shrinking as navIndicatorLead and navIndicatorTrail say. One build of
// the shell without it doesn't count, as the one where an item's click
// changes the page halfway through; more, as on a page the pane doesn't
// list, and it shows where it rests, as NavigationView's does.
func (a *app) navIndicator(c *ui.Context, item ui.Element, owner navIndicatorOwner) {
	const h = navIndicatorHeight
	rest := item.Bounds()
	restTop := rest.Y + (navRowHeight-h)/2
	ind := ui.Box(c.Key("indicator")).Absolute().Left(0).Width(3).Radius(1.5).
		Background(a.pal.accent).PassThrough()
	// Its motion is kept by the window's root, which lasts, where the
	// pill is new with each item it marks.
	host := c.Root()
	if a.snapPane(c) {
		host.Jump(navIndicatorLeadKey{}, 0)
		host.Jump(navIndicatorTrailKey{}, 0)
		ind.Top((navRowHeight - h) / 2).Height(h)
		a.navInd = navIndicatorAt{owner: owner, top: restTop, ok: rest.H > 0, built: true}
		a.navIndMisses = 0
		return
	}
	prev := a.navInd
	if moved := prev.ok && a.navIndMisses <= 1 && prev.owner != owner; moved {
		if rest.H == 0 {
			// The item is new, so where it is shows next build: the
			// indicator waits for it, unseen, and goes from there.
			a.navInd.built = true
			ind.Top((navRowHeight - h) / 2).Height(h).Opacity(0)
			c.Invalidate()
			return
		}
		if d := prev.top - restTop; d != 0 {
			host.Jump(navIndicatorLeadKey{}, d)
			host.Jump(navIndicatorTrailKey{}, d)
			a.navIndDown = d < 0
		}
	}
	lead := host.AnimateTo(navIndicatorLeadKey{}, 0, navIndicatorLead)
	trail := host.AnimateTo(navIndicatorTrailKey{}, 0, navIndicatorTrail)
	top, bottom := trail, lead+h
	if !a.navIndDown {
		top, bottom = lead, trail+h
	}
	ind.Top((navRowHeight-h)/2 + top).Height(bottom - top)
	a.navInd = navIndicatorAt{owner: owner, top: restTop + top, ok: rest.H > 0, built: true}
	a.navIndMisses = 0
}

// navLabel is the label of an item, at 44 from its edge, or 74 nested:
// after an icon box 16 wide at 12, or at 42, a gap of 16.
func navLabel(c *ui.Context, label string) ui.Element {
	return ui.Text(c, label).FontSize(typeBody).FontWeight(weightRegular).SingleLine().
		Grow(1).Shrink(1).MinWidth(0).MarginStart(16)
}

// navIconAt is an item's icon, centered on a column 16 across, start from
// the item's edge.
func navIconAt(c *ui.Context, icon *ui.SVG, start float32) {
	e := symbolIn(c, navGlyph(icon), navPt, 16)
	e.MarginStart(start + (16-symbolSize(navPt))/2)
}

// navPt is the size the design draws an item's FontIcon at: its IconBox
// is a Viewbox 20 tall, which fits the glyph whatever its FontSize.
var navPt = boxedPt(20)

// navGlyph is icon as SidebarItemRegularTemplate draws it:
// ChromeSymbolSmallFontIconStyle at FontWeight Light, which is drawn at
// the lightest weight there is here.
func navGlyph(icon *ui.SVG) *ui.SVG { return atWeight(icon, symbolRegular) }

// isCurrent reports whether r is the page that shows.
func (a *app) isCurrent(r route) bool {
	return a.route.page == r.page && !a.nowPlaying && (r.page != pageBrowse && r.page != pageSearch || a.route.id == r.id && a.route.query == r.query)
}

// inLibrary reports whether the sidebar lists r under Library: the
// listener's own collections.
func inLibrary(r route) bool {
	switch r.page {
	case pageLiked, pageSavedAlbums:
		return true
	}
	return false
}

// navEntries splits the source's sidebar into what the pane lists at its
// top, as Home and Radio, and what it lists under Library, with Search
// Results last at the top while there are some.
func (a *app) navEntries() (top, library []sidebarItem) {
	for _, n := range a.sidebarItems() {
		if inLibrary(n.route) {
			library = append(library, n)
		} else {
			top = append(top, n)
		}
	}
	if a.searched.query != "" && a.searched.src == a.id {
		top = append(top, sidebarItem{iconSearch, T("Search Results"), a.searched})
	}
	return top, library
}

// navItems are the pane's items: the source's pages, then the sections,
// Library, of the listener's collections, and Playlists.
func (a *app) navItems(c *ui.Context) {
	top, all := a.navEntries()
	for _, n := range top {
		a.navPage(c, n, 0, true)
	}
	if len(all) > 0 {
		library := a.shownInLibrary(all)
		holds := slices.ContainsFunc(library, func(n sidebarItem) bool { return a.isCurrent(n.route) })
		// Its More (Sidebar_MoreButton) chooses which of its items show.
		more := func(c *ui.Context) { a.libraryEdit(c, all) }
		a.navSection(c, "library", T("Library"), iconLibrary, &a.libraryCollapsed, holds, more, func() {
			for _, n := range library {
				a.navPage(c, n, navNestedIndent, true)
			}
		})
	}
	if a.showsPlaylists() {
		var action func(c *ui.Context)
		if a.can("createPlaylist") {
			action = func(c *ui.Context) {
				// Sidebar_PlusButton.
				if a.paneButton(c, "new-playlist", atWeight(iconPlus, symbolRegular), 12, 28, 28, T("New"), false).Clicked() {
					a.newPlaylist(nil)
				}
			}
		}
		a.navSection(c, "playlists", T("Playlists"), iconPlaylist, &a.mineCollapsed, a.playlistShows(), action, func() {
			a.playlistEntries(c, navNestedIndent, true)
		})
	}
}

// libraryKey names an item of Library, for the listener's choice of those
// that show (libraryHidden).
func libraryKey(n sidebarItem) string { return fmt.Sprint(n.route.page, ":", n.route.id) }

// shownInLibrary is what of items Library shows: those the listener didn't
// turn off in its More.
func (a *app) shownInLibrary(items []sidebarItem) []sidebarItem {
	hidden := a.hiddenInLibrary()
	if len(hidden) == 0 {
		return items
	}
	return slices.DeleteFunc(slices.Clone(items), func(n sidebarItem) bool { return hidden[libraryKey(n)] })
}

// libraryEdit is Library's More (Sidebar_MoreButton), 28 by 28: it drops,
// beside it and from its top (RightEdgeAlignedTop), a flyout listing the
// items Library can show, each its name and a switch that shows or hides
// it (SidebarLibraryEditItemTemplate, at least 300 wide).
func (a *app) libraryEdit(c *ui.Context, items []sidebarItem) {
	p := a.pal
	b := a.paneButton(c, "library-more", atWeight(iconMore, symbolRegular), 12, 28, 28, T("More"), false).
		HasPopup(ui.PopupDialog).Expanded(a.libraryEditOpen)
	if b.Clicked() {
		a.libraryEditOpen = !a.libraryEditOpen
	}
	ui.PopoverBase(c.Key("library-edit"), b, &a.libraryEditOpen, func(panel ui.Element) {
		// FlyoutPresenter, padded as FlyoutContentPadding.
		flyout(panel.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopStart).Margin(0, 0, 0, 4), p).
			Padding(15, 16, 17, 16).Gap(8).MinWidth(300).AlignItems(ui.Stretch).Label(T("Library"))
		hidden := a.hiddenInLibrary()
		for _, n := range items {
			key := libraryKey(n)
			ui.Row(c.Key(key)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, n.label).FontSize(typeBody).SingleLine().Grow(1).Shrink(1).MinWidth(0).IgnoreInput(true)
				on := !hidden[key]
				if fluentSwitch(c.Key("switch"), &on, false, p).Label(n.label).Changed() {
					a.setHiddenInLibrary(key, !on)
				}
			})
		}
	})
}

// showsPlaylists reports whether the pane has a Playlists section: the
// source keeps playlists, and the listener has some or can make one.
func (a *app) showsPlaylists() bool {
	return a.can("playlists") && (len(a.mine) > 0 || len(a.saved) > 0 || a.can("createPlaylist"))
}

// playlistShows reports whether the page showing is one of the listener's
// playlists, of those the pane lists.
func (a *app) playlistShows() bool {
	if a.route.page != pagePlaylist || a.nowPlaying {
		return false
	}
	is := func(pl music.Playlist) bool { return pl.ID == a.route.id }
	return slices.ContainsFunc(a.mine, is) || slices.ContainsFunc(a.saved, is)
}

// navPage is an item that opens a page: its icon, start from the item's
// edge past 12, and its label.
func (a *app) navPage(c *ui.Context, n sidebarItem, indent float32, indicator bool) {
	b := a.navButton(c, n.route, n.label, navOpts{selected: a.isCurrent(n.route), indicator: indicator}, func() {
		navIconAt(c, n.icon, 12+indent)
		navLabel(c, n.label)
	})
	if b.Clicked() {
		a.open(n.route)
	}
}

// navSection is a section of the pane, as Library and Playlists: an item
// that opens and closes the items under it, with an icon and its label as
// any, a chevron at its end, 20 wide and 14 in, that turns as it does, and
// before it an action of its own, 28 by 28. Closed over the page that
// shows, it's selected in its place.
func (a *app) navSection(c *ui.Context, key, label string, icon *ui.SVG, collapsed *bool, holds bool, action func(c *ui.Context), items func()) {
	p := a.pal
	ui.Box(c.Key(key)).Height(navRowHeight).Margin(2, 4, 2, 4).Shrink(0).Children(func() {
		b := a.navButton(c, "header", label, navOpts{selected: *collapsed && holds, indicator: true}, func() {
			navIconAt(c, icon, 12)
			navLabel(c, label)
			open := b2f(!*collapsed)
			ui.Box(c).Size(20, 20).MarginStart(38).MarginEnd(14).Shrink(0).Center().Children(func() {
				chevron := ui.Icon(c, atWeight(iconChevron, symbolRegular)).Size(12, 12).TextColor(p.muted)
				chevron.Rotate(180 * chevron.AnimateTo("open", open, fluentNormal))
			})
		})
		// Over the item, which it fills; the action, after it, over it.
		b.Absolute().Top(0).Left(0).Right(0).Bottom(0).Margin(0).Role(ui.RoleDisclosure).Expanded(!*collapsed)
		if b.Clicked() {
			*collapsed = !*collapsed
		}
		if action != nil {
			ui.Box(c).Absolute().Top(4).Right(14 + 20 + 10).Children(func() { action(c) })
		}
	})
	if !*collapsed {
		items()
	}
}

// playlistEntries lists the listener's playlists, those they made, then
// those they saved: each its cover, 22 across, centered where icons are,
// and its name; the menu of one they made renames and deletes it, and one
// they saved unsaves it.
func (a *app) playlistEntries(c *ui.Context, indent float32, indicator bool) {
	for _, mine := range []bool{true, false} {
		lists := a.saved
		if mine {
			lists = a.mine
		}
		for i := range lists {
			pl := &lists[i]
			r := route{page: pagePlaylist, id: pl.ID}
			selected := a.route.page == pagePlaylist && a.route.id == pl.ID && !a.nowPlaying
			b := a.navButton(c, pl.ID, pl.Name, navOpts{selected: selected, indicator: indicator}, func() {
				// NavigationViewItemArtwork: 22 by 22, its corners 2.
				ui.Box(c).MarginStart(9 + indent).Shrink(0).Children(func() { a.cover(c, pl.ImageURL, 80, 22, 2) })
				navLabel(c, pl.Name).MarginStart(13)
			})
			switch {
			case mine && pl.Fixed:
			case mine && (a.can("renamePlaylist") || a.can("deletePlaylist")):
				b.ContextMenu(func(m *ui.Menu) { a.playlistMenu(m, pl) })
			case !mine && a.can("savePlaylist"):
				b.ContextMenu(func(m *ui.Menu) {
					if m.Item(T("Remove from Saved")).Chosen() {
						a.toggleSaved(*pl)
					}
				})
			}
			if b.Clicked() {
				a.open(r)
			}
		}
	}
}

// railItems are the rail's items: the pages' icons, and a section's,
// which drops its items beside it as a compact pane's NavigationViewItem
// does, marked selected while one of them shows.
func (a *app) railItems(c *ui.Context, indicator bool) {
	top, library := a.navEntries()
	library = a.shownInLibrary(library)
	for _, n := range top {
		b := a.navButton(c, n.route, n.label, navOpts{selected: a.isCurrent(n.route), indicator: indicator, compact: true}, func() {
			ui.Icon(c, navGlyph(n.icon)).Size(symbolSize(navPt), symbolSize(navPt))
		})
		if b.Clicked() {
			a.open(n.route)
		}
	}
	if len(library) > 0 {
		holds := slices.ContainsFunc(library, func(n sidebarItem) bool { return a.isCurrent(n.route) })
		a.railSection(c, "library", T("Library"), iconLibrary, holds, indicator, &a.libraryFlyout, func() {
			for _, n := range library {
				a.navPage(c, n, 0, false)
			}
		})
	}
	if a.showsPlaylists() {
		a.railSection(c, "playlists", T("Playlists"), iconPlaylist, a.playlistShows(), indicator, &a.playlistsFlyout, func() {
			if a.can("createPlaylist") {
				b := a.navButton(c, "new-playlist", T("New Playlist"), navOpts{}, func() {
					navIconAt(c, iconPlus, 12)
					navLabel(c, T("New Playlist"))
				})
				if b.Clicked() {
					a.playlistsFlyout = false
					a.newPlaylist(nil)
				}
			}
			a.playlistEntries(c, 0, false)
		})
	}
}

// railSection is a section's icon in the rail: it drops the section's items
// beside it, in a flyout as NavigationView's compact pane does
// (NavigationViewItemChildrenMenuFlyoutPadding), as tall as there's room
// for, scrolling past that.
func (a *app) railSection(c *ui.Context, key, label string, icon *ui.SVG, holds, indicator bool, open *bool, items func()) {
	p := a.pal
	b := a.navButton(c, key, label, navOpts{selected: holds, indicator: indicator, compact: true}, func() {
		ui.Icon(c, navGlyph(icon)).Size(symbolSize(navPt), symbolSize(navPt))
	}).HasPopup(ui.PopupMenu).Expanded(*open)
	if b.Clicked() {
		*open = !*open
	}
	ui.PopoverBase(c.Key(key+"-flyout"), b, open, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopStart).Margin(-8, 0, 0, 8).Width(260).
			Padding(8, 4, 8, 4).Radius(radiusOverlay).Material(paneAcrylic(p)).
			Border(1, p.fluent.flyoutStroke).Shadow(0, 8, 16, 0, p.fluent.shadow).Label(label)
		ui.Scroll(c).Shrink(1).Children(func() {
			ui.Column(c).AlignItems(ui.Stretch).Children(items)
		})
	})
}

// footerItems are the pane's FooterMenuItems: the account.
func (a *app) footerItems(c *ui.Context, compact bool) {
	a.accountItem(c, compact)
}

// mainMenu is the menu of the pane's … button, as MoreButtonFlyout: what the
// menu bar's menus would hold, in groups apart, each item's icon in a
// column of its own and its shortcut at its end; 311 wide, below the
// button, from its start.
func (a *app) mainMenu(c *ui.Context, anchor ui.Element) {
	p := a.pal
	if !a.mainMenuOpen {
		a.libraryMenuOpen = false
	}
	ui.PopoverBase(c.Key("main-menu"), anchor, &a.mainMenuOpen, func(panel ui.Element) {
		flyout(panel.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(4, 0, 0, 0), p).
			Gap(1).Width(mainMenuWidth).Material(paneAcrylic(p)).
			Role(ui.RoleMenu).FocusGroup(ui.Vertical).Label(T("Sidebar Actions"))
		first := true
		// row is an item's button, highlighted while its submenu shows if
		// open.
		row := func(label string, disabled, open bool) ui.Element {
			b := ui.ButtonBase(c.Key(label)).Role(ui.RoleMenuItem).Label(label).FocusRing(false).Disabled(disabled)
			if first && !disabled {
				b.AutoFocus()
				first = false
			}
			return menuRow(b, p, open)
		}
		item := func(icon *ui.SVG, label, keys string, disabled bool, fn func()) {
			b := menuItem(c, row(label, disabled, false), p, icon, true, label, keys, false)
			if b.Hovered() {
				a.libraryMenuOpen = false
			}
			if b.Clicked() {
				a.mainMenuOpen, a.libraryMenuOpen = false, false
				fn()
			}
		}
		separator := func() { menuSeparator(c, p) }

		// Library ▸, its items in a submenu at its side, which the pointer
		// resting on it or Right opens.
		lib := menuItem(c, row(T("Library"), false, a.libraryMenuOpen), p, iconMenuLibrary, true, T("Library"), "", true).
			HasPopup(ui.PopupMenu).Expanded(a.libraryMenuOpen)
		lib.OnShortcut(0, ui.KeyRight, func() { a.libraryMenuOpen = true })
		if lib.Hovered() || lib.Clicked() {
			a.libraryMenuOpen = true
		}
		ui.PopoverBase(c.Key("library-menu"), lib, &a.libraryMenuOpen, func(sub ui.Element) {
			flyout(sub.AttachTo(lib, ui.AnchorTopEnd, ui.AnchorTopStart).Margin(-5, 0, 0, 4), p).
				Gap(1).MinWidth(240).Material(paneAcrylic(p)).
				Role(ui.RoleMenu).FocusGroup(ui.Vertical).Label(T("Library"))
			sub.OnShortcut(0, ui.KeyLeft, func() { a.libraryMenuOpen = false })
			first = true
			subItem := func(icon *ui.SVG, label, keys string, disabled bool, fn func()) {
				if menuItem(c, row(label, disabled, false), p, icon, true, label, keys, false).Clicked() {
					a.mainMenuOpen, a.libraryMenuOpen = false, false
					fn()
				}
			}
			subItem(iconMenuUpdate, T("Update Cloud Library"), "", false, a.updateLibrary)
			subItem(iconMenuImportFolder, T("Import Folder…"), "Ctrl+Shift+O", a.local == nil, a.addMusicFolder)
		})
		separator()

		cur := a.pl.Current()
		idle := cur == nil
		item(iconPlay, T("Play"), T("Space"), idle || a.pl.Playing(), a.pl.TogglePlay)
		item(iconPause, T("Pause"), T("Space"), idle || !a.pl.Playing(), a.pl.TogglePlay)
		item(iconMenuStop, T("Stop"), "", idle, a.stopPlayback)
		item(iconNext, T("Next"), "Ctrl+Right", idle, a.pl.Next)
		item(iconPrev, T("Previous"), "Ctrl+Left", idle, a.pl.Prev)
		item(iconShuffle, T("Shuffle"), "", false, a.pl.ToggleShuffle)
		item(iconRepeat, T("Repeat"), "", false, a.pl.CycleRepeat)
		item(iconGoTo, T("Go to Current Song"), "Ctrl+L", idle || cur.Album.ID == "", a.goToCurrent)
		separator()
		item(iconVolumeUp, T("Increase Volume"), "Ctrl+Up", false, func() { a.nudgeVolume(volumeStep) })
		item(iconVolumeDown, T("Decrease Volume"), "Ctrl+Down", false, func() { a.nudgeVolume(-volumeStep) })
		separator()
		item(iconMenuEqualiser, T("Equaliser"), "Ctrl+Shift+E", false, a.openEqualizer)
		item(iconMenuMiniPlayer, T("Switch to Mini Player"), "Ctrl+Shift+M", false, a.openMiniPlayer)
		item(iconExpand, T("Full-Screen Player"), "Ctrl+Shift+F", idle, a.openFullScreenPlayer)
		item(iconMenuActivity, T("Activity"), "Ctrl+Shift+L", false, a.openActivity)
		separator()
		item(iconSettings, T("Settings"), "", false, a.openSettings)
		item(iconMenuHelp, T("Help"), "F1", false, a.openHelp)
	})
}

// volumeStep is how far the menu and Ctrl with Up and Down move the volume.
const volumeStep = 0.1

// nudgeVolume moves the volume by d, between none and full.
func (a *app) nudgeVolume(d float64) {
	a.volume = min(1, max(0, a.volume+d))
	a.pl.SetVolume(a.volume)
}

// goToCurrent opens the album of the song playing.
func (a *app) goToCurrent() {
	if tr := a.pl.Current(); tr != nil && tr.Album.ID != "" {
		a.open(route{page: pageAlbum, id: tr.Album.ID, src: tr.Source})
	}
}

// appIconPNG is the app's icon, its tile alone, 64 across, as icon draws
// it.
//
//go:embed shell/appicon.png
var appIconPNG []byte

// appIconBitmap is the app's icon, for the pane's header, decoded once.
var appIconBitmap = sync.OnceValue(func() *ui.Bitmap {
	img, err := png.Decode(bytes.NewReader(appIconPNG))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
})

// appIcon shows the app's icon, size across.
func appIcon(c *ui.Context, size float32) {
	box := ui.Box(c).Size(size, size).Shrink(0)
	if bmp := appIconBitmap(); bmp != nil {
		box.Children(func() { ui.Image(c, bmp).Size(size, size).Fit(ui.Contain) })
	}
}
