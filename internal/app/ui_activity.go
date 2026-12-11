package app

import (
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/local"
	"bitchord/internal/music"
)

// Activity is the design's Activity window (ActivityWindowControl): what
// the app is busy with, and what it did, grouped by kind, each with how it
// goes (ActivityWindowItemStatusButton).

// activityState is where a piece of work is, as the design's
// ActivityWindowItemStatusButton's ItemStates name them.
type activityState int

const (
	activityWaiting    activityState = iota // asked for, not started: a still ring
	activityInProgress                      // under way: a turning ring
	activityCompleted                       // done: nothing more to show
	activityFailed                          // gone wrong: Retry, if it can be done again
	activityPaused                          // stopped by the listener: Resume
)

// activityItem is a piece of work Activity lists.
type activityItem struct {
	group  string // the heading it's listed under: Downloads, Library or Plugins
	title  string
	detail string // a line under it: how it goes, or what went wrong
	state  activityState
	// retry does the work again, after it failed; nil if it can't be.
	retry func()
	// live, if set, says how work the app asks after rather than is told of
	// goes, as a scan of the listener's folders: its state as Activity shows.
	live func() activityState
	// dl is the download it shows, once there's a place to save it; and
	// removable says the listener may take it out of Activity, by swiping
	// it away or with Delete, as a download.
	dl        *downloadJob
	removable bool
}

// activitySelection is which rows of Activity are selected, as the
// design's ListView, SelectionMode Extended, chooses them, and the one
// a Shift-click reaches from.
type activitySelection struct {
	on     map[*activityItem]bool
	anchor *activityItem
}

// stateNow is where it is as Activity shows it.
func (it *activityItem) stateNow() activityState {
	if it.live != nil {
		return it.live()
	}
	return it.state
}

// startActivity lists a new piece of work in Activity, waiting to start.
// Main thread only, as are changes to what it returns.
func (a *app) startActivity(group, title, detail string) *activityItem {
	it := &activityItem{group: group, title: title, detail: detail}
	a.activity = append(a.activity, it)
	return it
}

// dropActivity takes it out of Activity, as a download the listener didn't
// pick a place for.
func (a *app) dropActivity(it *activityItem) {
	a.activity = slices.DeleteFunc(a.activity, func(x *activityItem) bool { return x == it })
	delete(a.activitySel.on, it)
	if a.activitySel.anchor == it {
		a.activitySel.anchor = nil
	}
}

// removeActivity takes it out of Activity at the listener's asking: a
// download stops for good, what came of it taken away unless it's all
// there.
func (a *app) removeActivity(it *activityItem) {
	if !it.removable {
		return
	}
	if j := it.dl; j != nil && j.item == it && !j.removed {
		a.removeDownload(j)
	}
	a.dropActivity(it)
}

// removeSelectedActivity is Delete: it takes out what's selected that
// can be.
func (a *app) removeSelectedActivity() {
	for _, it := range slices.Clone(a.activity) {
		if a.activitySel.on[it] {
			a.removeActivity(it)
		}
	}
}

// selectActivity selects it as a click with mods does, among the rows of
// Activity in order: it alone; it too, or no longer, with Ctrl (Cmd); or
// those from the last one clicked to it, with Shift.
func (a *app) selectActivity(it *activityItem, mods ui.Modifiers, order []*activityItem) {
	sel := &a.activitySel
	from := slices.Index(order, sel.anchor)
	switch {
	case mods&ui.Shift != 0 && from >= 0:
		to := slices.Index(order, it)
		if to < from {
			from, to = to, from
		}
		sel.on = map[*activityItem]bool{}
		for _, x := range order[from : to+1] {
			sel.on[x] = true
		}
		return
	case mods&ui.Cmd != 0:
		if sel.on == nil {
			sel.on = map[*activityItem]bool{}
		}
		if sel.on[it] {
			delete(sel.on, it)
		} else {
			sel.on[it] = true
		}
	default:
		sel.on = map[*activityItem]bool{it: true}
	}
	sel.anchor = it
}

// activityGroups lists what Activity lists, by group, in the order the
// groups first come: the work of the plugins being installed and updated
// as it goes, after what's been reported.
func (a *app) activityGroups() (groups []string, items map[string][]*activityItem) {
	items = map[string][]*activityItem{}
	add := func(it *activityItem) {
		if _, ok := items[it.group]; !ok {
			groups = append(groups, it.group)
		}
		items[it.group] = append(items[it.group], it)
	}
	for _, it := range a.activity {
		add(it)
	}
	if a.installer.busy {
		add(&activityItem{group: T("Plugins"), title: T("Installing a plugin"), detail: T("Downloading…"), state: activityInProgress})
	}
	for _, lib := range a.allLibs {
		if a.installer.updating[lib.id] {
			add(&activityItem{group: T("Plugins"), title: Tf("Updating %s", lib.name()), detail: T("Downloading…"), state: activityInProgress})
		}
	}
	return groups, items
}

// openActivity shows Activity's window, opening it the first time.
func (a *app) openActivity() {
	a.closeFlyouts()
	a.activityOpen = true
	if a.win == nil {
		return // no app to show a window in, as in tests
	}
	if a.activityWin != nil {
		a.activityWin.Show()
		a.activityWin.Focus()
		return
	}
	opts := mygo.WindowOptions{
		Title: T("Activity"),
		// ActivityWindowControl: 480 wide, at least 520 tall.
		Width:           activityWidth,
		Height:          activityHeight,
		UseContentSize:  true,
		MinWidth:        activityWidth,
		MaxWidth:        activityWidth,
		MinHeight:       activityHeight,
		StateKey:        "activity",
		Parent:          a.win,
		DisableMaximize: true,
		DisableMinimize: true,
		AutoHideMenuBar: true,
		BackgroundColor: "light-dark(#f9f9f9, #282828)", // the pane's, design.go
		Content:         ui.View(a.activityView),
	}
	// Off macOS, its title bar is the view's (GetTitleBarElement), the
	// window's close button over its header's end.
	if runtime.GOOS != "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHidden
	}
	w := mygo.NewWindow(opts)
	a.activityWin = w
	w.OnClosed(func() {
		if a.activityWin == w {
			a.activityWin = nil
			a.activityOpen = false
		}
	})
}

// closeActivity closes Activity's window.
func (a *app) closeActivity() {
	a.activityOpen = false
	if w := a.activityWin; w != nil {
		a.activityWin = nil
		w.Close()
	}
}

// Activity's size, ActivityWindowControl's, and the room its header leaves
// at its end for the window's close button off macOS (46 wide, as the
// main window's caption buttons).
const (
	activityWidth       = 480
	activityHeight      = 520
	activityCaptionRoom = 46
)

// updateLibrary asks the active source anew for what the listener keeps
// there, as the design's Update Cloud Library does: the built-in source
// looks through the listener's folders again; another reloads their
// playlists and the page showing. Activity shows it going.
func (a *app) updateLibrary() {
	lib := a.library
	if lib == nil {
		return
	}
	if lib.id == local.ID && a.local != nil {
		src := a.local
		src.Rescan()
		it := a.startActivity(T("Library"), lib.name(), T("Looking for music…"))
		it.live = func() activityState {
			if src.Scanning() {
				return activityInProgress
			}
			it.detail = T("Up to date")
			return activityCompleted
		}
		return
	}
	if !lib.can("playlists") {
		return
	}
	it := a.startActivity(T("Library"), lib.name(), T("Updating…"))
	it.state = activityInProgress
	a.loadMineThen(lib, func(err error) {
		if err != nil {
			it.state, it.detail, it.retry = activityFailed, T("Couldn't load your playlists"), a.updateLibrary
			return
		}
		it.state, it.detail = activityCompleted, T("Up to date")
	})
	if r := a.route; r.src == lib.id && (r.page == pagePlaylist || r.page == pageLiked) {
		a.load(r)
	}
}

// activityView is Activity's window: its heading in Title1Emph 16 in,
// which moves the window, then what it lists under the headings of their
// groups in BodyEmph, each a row at least 54 tall of its title over a line
// in secondary Callout, with how it goes at its end; or, with nothing to
// list, a word that says so in the middle.
func (a *app) activityView(c *ui.Context) {
	t := *c.Theme()
	p := paletteFor(&t)
	useFluent(&t, p)
	c.SetTheme(&t)
	c.Root().Background(p.sidebar).TextColor(p.text).Label(T("Activity"))
	c.OnShortcut(ui.Cmd, ui.KeyW, a.closeActivity)
	end := float32(0)
	if layered {
		end = activityCaptionRoom
	}
	groups, items := a.activityGroups()
	ui.Column(c).Fill().Padding(16).AlignItems(ui.Stretch).Children(func() {
		// The title bar: the heading and the room around it, up to the
		// window's edges.
		ui.Row(c.Key("title-bar")).Margin(-16, -16, 10, -16).Padding(16, 16+end, 0, 16).
			AlignItems(ui.Center).Shrink(0).DragWindow().Children(func() {
			textTitle1Emph.on(ui.Text(c, T("Activity")).SingleLine().Grow(1).Shrink(1).MinWidth(0))
		})
		if len(groups) == 0 {
			textBody.on(ui.Text(c, T("There's no activity right now.")).TextColor(p.muted).TextAlign(ui.Center)).
				Grow(1).AlignSelf(ui.Center).Margin(0, 0, 40, 0).Center()
			return
		}
		var order []*activityItem
		for _, g := range groups {
			order = append(order, items[g]...)
		}
		c.OnShortcut(0, ui.KeyDelete, a.removeSelectedActivity)
		c.OnShortcut(ui.Cmd, ui.KeyA, func() {
			a.activitySel.on = map[*activityItem]bool{}
			for _, it := range order {
				a.activitySel.on[it] = true
			}
		})
		ui.Scroll(c.Key("list")).Grow(1).Margin(0, -16, 0, 0).Padding(1, 16, 1, 1).Children(func() {
			for _, g := range groups {
				textBodyEmph.on(ui.Text(c, g).SingleLine()).Margin(10, 0, 5, 0)
				for i, it := range items[g] {
					a.activityRow(c.Key(activityKey{g, i}), it, order)
				}
			}
		})
		if _, ok := items[T("Downloads")]; ok {
			a.activityFooter(c)
		}
	})
}

// activityRow is an item of Activity (ActivityWindowItemTemplate): its
// title in Body over its detail in secondary Callout, 3 apart, and how it
// goes at its end; at least 54 tall, padded 2 within a ListViewItem's
// 16 at its start and 12 at its end. A click selects it, as a
// ListViewItem, filled and marked by the accent's bar at its start; one
// that can be taken out swipes to the left past DeleteSwipeItem, on the
// accent, to be (SwipeItems Mode Execute).
func (a *app) activityRow(c *ui.Context, it *activityItem, order []*activityItem) {
	p := a.pal
	selected := a.activitySel.on[it]
	row := ui.ButtonBase(c).MinHeight(54).Radius(radiusControl).AlignItems(ui.Stretch).FocusRing(false).Label(it.title)
	row.Background(row.AnimateColor("bg", rowFill(row, p, selected), fluentFast))
	sw := ui.Local(row, "swipe", func() swipeState { return swipeState{} })
	var off float32
	if it.removable {
		off = a.dragRow(row, sw, func() { a.removeActivity(it) }, nil)
	}
	row.Children(func() {
		if off < 0 {
			ui.Row(c).Absolute().Top(0).Bottom(0).Right(0).Width(-off).Radius(radiusControl).
				Background(p.accent).Justify(ui.Center).AlignItems(ui.Center).ClipX().PassThrough().Children(func() {
				ui.Icon(c, iconTrash).Size(16, 16).TextColor(p.onAccent)
			})
		}
		if v := row.AnimateTo("pill", b2f(selected), fluentFast); v > 0.01 && off == 0 {
			ui.Box(c).Absolute().Left(0).Top(19).Size(3, 16).Radius(2).Background(p.accent).
				Scale(1, v).Opacity(v).PassThrough()
		}
		ui.Row(c).Grow(1).MinWidth(0).Padding(2, 14, 2, 18).AlignItems(ui.Center).Translate(off, 0).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
				textBody.on(ui.Text(c, it.title).SingleLine())
				if it.detail != "" {
					textCallout.on(ui.Text(c, it.detail).SingleLine().TextColor(p.muted))
				}
			})
			a.activityStatus(c, it)
		})
	})
	if row.Clicked() && !sw.swiped {
		a.selectActivity(it, row.ClickModifiers(), order)
	}
	if !row.Pressed() {
		sw.swiped = false
	}
}

// activityStatus is ActivityWindowItemStatusButton: the room of a ring of
// 18, 11 in from its sides, while the work waits (the ring inactive, which
// WinUI doesn't draw), and the ring turning while it's under way, each with
// the PauseButton after it, 2 apart, for a download; the ResumeButton once
// it's paused; a Retry button once it failed, if it can be done again;
// nothing once it's done. Its buttons are 40 wide, in AccessoryButtonStyle,
// the accent's.
func (a *app) activityStatus(c *ui.Context, it *activityItem) {
	p := a.pal
	ui.Row(c).Gap(2).PaddingStart(5).AlignItems(ui.Center).Shrink(0).Children(func() {
		state := it.stateNow()
		switch state {
		case activityWaiting:
			ui.Box(c).Size(18, 18).Margin(0, 11).Role(ui.RoleProgress).Label(T("Waiting"))
		case activityInProgress:
			progressRing(c, 18, p.accent).Margin(0, 11).Label(T("In Progress"))
		case activityPaused:
			if j := it.dl; j != nil && a.activityButton(c.Key("resume"), iconMenuRetry, T("Resume")).Clicked() {
				a.resumeDownload(j)
			}
		case activityFailed:
			if it.retry == nil {
				return
			}
			if a.activityButton(c.Key("retry"), iconMenuRetry, T("Retry")).Clicked() {
				retry := it.retry
				a.dropActivity(it)
				retry()
			}
		}
		if j := it.dl; j != nil && (state == activityWaiting || state == activityInProgress) {
			if a.activityButton(c.Key("pause"), iconPause, TC("Pause", "download")).Clicked() {
				a.pauseDownload(j)
			}
		}
	})
}

// activityButton is a button of ActivityWindowItemStatusButton: its glyph
// alone, ChromeSymbolSmall, in AccessoryButtonStyle, 40 wide.
func (a *app) activityButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Size(40, 32).Center().Radius(radiusControl).FocusRing(false).Label(label).TextColor(p.accentText)
	b.Background(b.AnimateColor("bg", accessoryFill(b, p), fluentFast))
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(14), symbolSize(14)) })
	return b
}

// accessoryFill is what fills an AccessoryButtonStyle button b: nothing,
// but SubtleFillColorSecondary under the pointer and Tertiary pressed.
func accessoryFill(b ui.Element, p palette) ui.Color {
	switch {
	case b.Pressed():
		return p.fluent.subtleTertiary
	case b.Hovered():
		return p.fluent.subtleSecondary
	}
	return ui.Transparent
}

// activityFooter is Activity's Footer, under a list with downloads: 80
// tall, a line of SecondarySeparatorBrush (DividerStrokeColorDefault at
// 0.8) over it; the SimultaneousDownloadsButton checkbox, 1 down, then, at
// its end, Pause All while downloads are to come, or Resume All once
// they're all paused, as AccessoryButtonStyle text.
func (a *app) activityFooter(c *ui.Context) {
	p := a.pal
	ui.Row(c).Height(80).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(p.fluent.divider.Alpha(0.8)).
		AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Margin(1, 0, 0, 0).Children(func() {
			on := a.settings.SimultaneousDownloads
			if fluentCheckbox(c.Key("simultaneous"), &on, T("Simultaneous Downloads"), p).Changed() {
				a.settings.SimultaneousDownloads = on
				a.changed()
				a.pumpDownloads()
			}
		})
		paused, active := 0, 0
		for _, j := range a.downloads {
			if j.state == downloadPaused {
				paused++
			} else {
				active++
			}
		}
		switch {
		case active > 0:
			if a.activityTextButton(c.Key("pause-all"), T("Pause All")).Clicked() {
				a.pauseAllDownloads()
			}
		case paused > 0:
			if a.activityTextButton(c.Key("resume-all"), T("Resume All")).Clicked() {
				a.resumeAllDownloads()
			}
		}
	})
}

// activityTextButton is an AccessoryButtonStyle button of text: Body in the
// accent's text color, padded as ButtonPadding (11, 5, 11, 6).
func (a *app) activityTextButton(c *ui.Context, label string) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Padding(5, 11, 6, 11).Radius(radiusControl).Center().FocusRing(true).Label(label).Shrink(0)
	b.Background(b.AnimateColor("bg", accessoryFill(b, p), fluentFast))
	b.Children(func() { textBody.on(ui.Text(c, label).SingleLine().TextColor(p.accentText)) })
	return b
}

// downloadActivity lists the download of tr in Activity, waiting while
// the listener picks where it goes.
func (a *app) downloadActivity(tr *music.Track) *activityItem {
	it := a.startActivity(T("Downloads"), tr.Name, tr.ArtistNames())
	it.removable = true
	return it
}

// activityKey keys a row of Activity: its group and its place there.
type activityKey struct {
	group string
	at    int
}
