package app

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

// The pane along the right of the content, under the transport bar, shows
// what a.sidePane says: the songs playing next and those played, as the
// design's PlayQueueView, or the lyrics, as its LyricsView. The shell
// lays the pane out, sidePaneWidth wide, on paneAcrylic; sidePaneView
// fills it. The transport bar's toggles open and close it.

const (
	// sideHeaderPad is the margin round the queue's switch (8,8,8,8 in
	// PlayQueueView), and sideSwitchHeight the switch's height: ToggleButtons
	// 32 tall in a border of 2.
	sideHeaderPad    = 8
	sideSwitchHeight = 36
	// queueRowHeight is the least height of a song's row
	// (PlayQueueListViewTemplate's MinHeight), and queueArt its artwork's
	// side, its corners SmallLockupCornerRadius.
	queueRowHeight = 52
	queueArt       = 40
	queueArtRadius = 4
	// queueSwipeDelete is how far a row is swiped to the left to take it
	// out, as DeleteSwipeItem executes.
	queueSwipeDelete = 96
	// lyricLineSize is LyricsListViewItem's LineFontSize, in Title1Emph,
	// and lyricLineHeight its LineHeight, 28 for 24.
	lyricLineSize   = 24
	lyricLineHeight = 28.0 / 24
)

// The tabs of the queue's switch (PlayQueueView_NowPlayingButton and
// PlayQueueView_HistoryButton).
const (
	queueUpNext = iota
	queuePlayed
)

// sidePaneView fills the pane along the right with the lyrics or the queue,
// as a.sidePane says. What it shows comes in as EntranceThemeTransition
// brings content in, up from below and fading in, as the pane opens and as
// it changes from one to the other.
func (a *app) sidePaneView(c *ui.Context) {
	body := ui.Column(c.Key("side-pane-body")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch)
	// The element's own state goes with it as the pane closes, so the pane
	// opening again comes in afresh.
	shown := ui.Local(body, "shown", func() int { return sideNone })
	fresh := *shown != a.sidePane
	*shown = a.sidePane
	var in float32
	if fresh {
		in = body.Jump("in", 0)
		c.AnimationFrame()
	} else {
		in = body.AnimateTo("in", 1, ui.Animation{Duration: 333 * time.Millisecond, Ease: fluentDecelerate})
	}
	if in < 1 {
		body.Opacity(max(in, 0)).Translate(0, 28*(1-in))
	}
	body.Children(func() {
		switch a.sidePane {
		case sideQueue:
			a.sideQueue(c)
		case sideLyrics:
			a.sideLyrics(c)
		}
	})
}

// paneSwitch is the design's two ToggleButtons on SelectorBackground, as
// the queue chooses between the songs playing next and those played: the
// one chosen on white in the light, black in the dark, TextFillColorTertiary
// under the pointer and Secondary pressed; the others filled
// SubtleFillColorTertiary under the pointer and Secondary pressed. Pressed,
// their labels are secondary text. It reports whether the listener chose
// another.
func paneSwitch(c *ui.Context, p palette, sel *int, labels ...string) bool {
	before := *sel
	face := ui.RGB(255, 255, 255)
	if p.dark {
		face = ui.RGB(0, 0, 0)
	}
	ui.Row(c.Key("switch")).Grow(1).MinWidth(0).Height(sideSwitchHeight).Padding(2).Gap(2).AlignItems(ui.Stretch).
		Radius(radiusControl).Background(p.fluent.subtleSecondary).Children(func() {
		for i, l := range labels {
			b := ui.ButtonBase(c.Key(i)).Grow(1).Basis(0).MinWidth(0).Center().Radius(radiusControl).
				FocusRing(false).Label(l)
			on := *sel == i
			bg, fg := ui.Transparent, p.text
			switch {
			case on && b.Pressed():
				bg, fg = p.fluent.textSecondary, p.muted
			case on && b.Hovered():
				bg = p.fluent.textTertiary
			case on:
				bg = face
			case b.Pressed():
				bg, fg = p.fluent.subtleSecondary, p.muted
			case b.Hovered():
				bg = p.fluent.subtleTertiary
			}
			b.Background(b.AnimateColor("bg", bg, fluentFast)).Checked(on)
			b.Children(func() { ui.Text(c, l).FontSize(typeBody).TextColor(fg).SingleLine() })
			if b.Clicked() {
				*sel = i
			}
		}
	})
	return *sel != before
}

// queueEntry is a row of the queue's list: a section's header, the song at
// i in the queue, of ID id, or the song i in the history. The ID tells a
// song from the one that takes its place in the queue as songs before it go.
type queueEntry struct {
	kind int
	i    int
	id   string
}

const (
	entrySong = iota
	entryAdded
	entryNext
	entryAutoPlay
	entryHistoryHead
	entryHistory
)

// sideQueue is PlayQueueView: the switch between the songs playing next and
// those played, and their list.
func (a *app) sideQueue(c *ui.Context) {
	ui.Row(c).Padding(sideHeaderPad).AlignItems(ui.Center).Children(func() {
		if paneSwitch(c, a.pal, &a.sideQueueTab, T("Playing Next"), T("History")) {
			// Another list in the same place: it starts at its top.
			a.sideList = ui.ListState{}
		}
	})
	if a.sideQueueTab == queuePlayed {
		a.sideHistory(c)
	} else {
		a.sideUpNext(c)
	}
}

// sideUpNext lists what plays after the song playing, which the display
// shows: the songs added to play next (UpNextManualHeaderTemplate); the
// rest of the queue under Playing Next (UpNextHeaderTemplate), or, while a
// radio plays, what it brings under AutoPlay (AutoplayHeaderTemplate). The
// first section has the Clear button, which takes out what is queued but
// what AutoPlay brings, and, while AutoPlay is off, its toggle. A click on
// a song plays it; Ctrl and Shift with the click choose several, as
// SelectionMode Extended, which the row's menu takes out together. Songs
// are dragged to another place, among those added or the rest (as the
// lists' CanReorderItems and AllowDrop), with the mouse or by touch; a
// song to play can be taken out
// with its delete button or by swiping it to the left. With nothing to
// come, it says so, as PlayQueue_NoActivity.
func (a *app) sideUpNext(c *ui.Context) {
	pl := a.pl
	order, at := pl.PlayOrder()
	if pl.Current() == nil || at < 0 {
		a.sideNote(c, T("Nothing is playing"))
		return
	}
	added, rest := pl.UpNext()
	autoplay := pl.Radio() != ""
	if len(added) == 0 && len(rest) == 0 && !autoplay {
		a.sideNote(c, T("Nothing is playing next"))
		return
	}
	queue := pl.Queue()
	song := func(i int) queueEntry { return queueEntry{kind: entrySong, i: i, id: queue[i].ID} }
	var rows []queueEntry
	if len(added) > 0 {
		rows = append(rows, queueEntry{kind: entryAdded})
		for _, i := range added {
			rows = append(rows, song(i))
		}
	}
	if autoplay {
		rows = append(rows, queueEntry{kind: entryAutoPlay})
	} else {
		rows = append(rows, queueEntry{kind: entryNext})
	}
	for _, i := range rest {
		rows = append(rows, song(i))
	}
	a.keepChosen(rows)
	playing := order[at]
	editable := pl.Editable()
	// What Clear would take out: those added, and the rest but AutoPlay's.
	clearable := editable && (len(added) > 0 || !autoplay && len(rest) > 0)
	// AutoPlay can turn on from the song playing, if its source has a
	// radio of it.
	canAutoPlay := editable && !autoplay && a.songStation(pl.Current()) != nil
	colors := queueColorsOf(a.pal)
	a.sideList.Key = func(r int) any { return rows[r] }
	isAdded := make(map[int]bool, len(added))
	for _, i := range added {
		isAdded[i] = true
	}
	// Where the songs' rows were in the last frame, for a drag to find
	// where it goes.
	was := a.sideRows
	a.sideRows = nil
	last := -1
	for r, e := range rows {
		if e.kind == entrySong {
			last = r
		}
	}
	ui.List(c.Key("side-queue"), &a.sideList, len(rows), func(r int) {
		switch e := rows[r]; e.kind {
		case entryAdded:
			a.queueHeader(c, T("Added by You"), colors, clearable, canAutoPlay)
		case entryNext:
			first := len(added) == 0
			a.queueHeader(c, T("Playing Next"), colors, clearable && first, canAutoPlay && first)
		case entryAutoPlay:
			a.autoPlayHeader(c, colors)
		default:
			i := e.i
			var remove func()
			if editable && i != playing {
				remove = func() { a.removeQueued([]int{i}) }
			}
			ch := &rowChoice{chosen: a.sideChosen[e], click: func(mods ui.Modifiers) bool { return a.chooseQueued(rows, e, mods) }}
			if editable {
				ch.menu = func(m *ui.Menu) { a.queueRowItems(m, rows, e) }
				ch.drag = func(y float32) { a.sideDrop = dropRow(was, y, len(rows)) + 1 }
				ch.drop = func() {
					to := a.sideDrop - 1
					a.sideDrop = 0
					if to >= 0 {
						a.reorderUpNext(rows, r, to, isAdded)
					}
				}
				switch {
				case a.sideDrop == r+1:
					ch.mark = markAbove
				case a.sideDrop == len(rows)+1 && r == last:
					ch.mark = markBelow
				}
			}
			el := a.songRow(c, e, &queue[i], i == playing, colors, func() { pl.Jump(i) }, remove, ch)
			a.sideRows = append(a.sideRows, rowBox{r, el.LayoutBounds()})
		}
	}).Grow(1).Basis(0).MinHeight(0).Padding(0, 0, 8, 1)
}

// keepChosen lets go of the songs chosen that the queue's rows no longer
// show, as those played or taken out.
func (a *app) keepChosen(rows []queueEntry) {
	if len(a.sideChosen) == 0 {
		return
	}
	shown := make(map[queueEntry]bool, len(rows))
	for _, e := range rows {
		shown[e] = true
	}
	for e := range a.sideChosen {
		if !shown[e] {
			delete(a.sideChosen, e)
		}
	}
}

// chooseQueued chooses the song of row e as a click with mods does, as
// ListView's SelectionMode Extended: alone, Ctrl adding it or taking it
// out, Shift choosing those from the one chosen last to it. It reports
// whether the click only chose, for a click without them plays the song.
func (a *app) chooseQueued(rows []queueEntry, e queueEntry, mods ui.Modifiers) bool {
	if a.sideChosen == nil {
		a.sideChosen = map[queueEntry]bool{}
	}
	switch {
	case mods&ui.Shift != 0:
		from, to := slices.Index(rows, a.sidePivot), slices.Index(rows, e)
		if from < 0 {
			from = to
		}
		if mods&ui.Ctrl == 0 {
			clear(a.sideChosen)
		}
		for r := min(from, to); r <= max(from, to); r++ {
			if rows[r].kind == entrySong {
				a.sideChosen[rows[r]] = true
			}
		}
		return true
	case mods&ui.Ctrl != 0:
		if a.sideChosen[e] {
			delete(a.sideChosen, e)
		} else {
			a.sideChosen[e] = true
		}
		a.sidePivot = e
		return true
	}
	clear(a.sideChosen)
	a.sideChosen[e] = true
	a.sidePivot = e
	return false
}

// chosenQueued returns the queue's songs a row's action acts on: those
// chosen, in the order the rows show them, if e is one, else e's alone.
func (a *app) chosenQueued(rows []queueEntry, e queueEntry) []int {
	if !a.sideChosen[e] {
		return []int{e.i}
	}
	var songs []int
	for _, r := range rows {
		if a.sideChosen[r] {
			songs = append(songs, r.i)
		}
	}
	return songs
}

// queueRowItems is the menu of a song of the queue: those of the song, and
// Remove from Queue, which takes out the songs chosen with it. With
// several chosen, it has what acts on them all: Play Next, which puts them
// first of those added, and Remove from Queue. A right-click on a song not
// chosen chooses it alone first.
func (a *app) queueRowItems(m *ui.Menu, rows []queueEntry, e queueEntry) {
	if !a.sideChosen[e] {
		a.sideChosen = map[queueEntry]bool{e: true}
		a.sidePivot = e
	}
	songs := a.chosenQueued(rows, e)
	if len(songs) > 1 {
		if m.Item(T("Play Next")).Icon(menuIconOf(iconMenuPlayNext)).Chosen() {
			first := -1
			if added, _ := a.pl.UpNext(); len(added) > 0 {
				first = added[0]
			}
			a.pl.Move(songs, first, true)
		}
	} else {
		a.songItems(&a.pl.Queue()[e.i], "")(m)
		m.Separator()
	}
	if m.Item(T("Remove from Queue")).Icon(menuIconOf(iconTrash)).Chosen() {
		a.removeQueued(songs)
	}
}

// removeQueued takes the queue's songs out of what is to play, and lets go
// of the songs chosen, whose places in the queue change.
func (a *app) removeQueued(songs []int) {
	a.pl.Remove(songs...)
	clear(a.sideChosen)
}

// rowBox is where a row of the queue was in the last frame.
type rowBox struct {
	r int
	b ui.Rect
}

// dropRow returns the row before which songs dropped at y go: the first
// of rows whose middle is below y, or the one after the last of them, n
// past the last row.
func dropRow(rows []rowBox, y float32, n int) int {
	to, below := -1, -1
	for _, r := range rows {
		if y < r.b.Y+r.b.H/2 {
			if to < 0 || r.r < to {
				to = r.r
			}
		} else {
			below = max(below, r.r)
		}
	}
	if to < 0 {
		return min(below+1, n)
	}
	return to
}

// reorderUpNext moves the song of the row dragged, or those chosen when
// it is one, before the row to: among those added if it is one of them,
// else among the rest. The place right under the header after the songs
// added is also the end of those: songs added dropped there stay added.
func (a *app) reorderUpNext(rows []queueEntry, dragged, to int, isAdded map[int]bool) {
	songs := a.chosenQueued(rows, rows[dragged])
	moving := map[int]bool{}
	for _, i := range songs {
		moving[i] = true
	}
	// Dropped among themselves, they go before the next that isn't.
	for to < len(rows) && rows[to].kind == entrySong && moving[rows[to].i] {
		to++
	}
	before, added := -1, false
	if to < len(rows) && rows[to].kind == entrySong {
		before, added = rows[to].i, isAdded[rows[to].i]
	}
	if to > 0 && (rows[to-1].kind == entryNext || rows[to-1].kind == entryAutoPlay) && len(isAdded) > 0 {
		all := true
		for _, i := range songs {
			all = all && isAdded[i]
		}
		if all {
			before, added = -1, true
		}
	}
	a.pl.Move(songs, before, added)
}

// songStation returns the radio of tr its source has (music.SongRadio),
// which AutoPlay turns on with, or nil.
func (a *app) songStation(tr *music.Track) *music.Station {
	if tr == nil {
		return nil
	}
	lib := a.libOf(tr.Source)
	if lib == nil {
		return nil
	}
	r, ok := lib.src.(music.SongRadio)
	if !ok {
		return nil
	}
	st, ok := r.SongStation(*tr)
	if !ok {
		return nil
	}
	return &st
}

// startAutoPlay turns AutoPlay on from the song playing: its radio plays
// after what is queued, which stays.
func (a *app) startAutoPlay() {
	tr := a.pl.Current()
	st := a.songStation(tr)
	if st == nil {
		return
	}
	name := radioName(tr.Source, st)
	a.pl.AutoPlay(name, a.radioFeed(name))
}

// sideHistory lists the songs played before the one playing, the last
// first, under HistoryHeaderTemplate's Clear, which forgets them. A click
// on one plays it, put in after the song playing.
func (a *app) sideHistory(c *ui.Context) {
	h := a.pl.History()
	if len(h) > 0 && a.pl.Playing() && sameTrack(&h[0], a.pl.Current()) {
		// It plays now: it is under Playing Next.
		h = h[1:]
	}
	if len(h) == 0 {
		a.sideNote(c, T("Songs you play will appear here"))
		return
	}
	colors := queueColorsOf(a.pal)
	a.sideList.Key = func(r int) any {
		if r == 0 {
			return queueEntry{kind: entryHistoryHead}
		}
		return queueEntry{kind: entryHistory, i: r - 1}
	}
	ui.List(c.Key("side-history"), &a.sideList, len(h)+1, func(r int) {
		if r == 0 {
			a.historyHeader(c, colors)
			return
		}
		tr := h[r-1]
		a.songRow(c, queueEntry{kind: entryHistory, i: r - 1}, &tr, false, colors, func() { a.pl.PlayNow(tr) }, nil, nil)
	}).Grow(1).Basis(0).MinHeight(0).Padding(0, 0, 8, 1)
}

// queueColors are the colors a queue's rows take: the theme's in the side
// pane, Now Playing's on its dark backdrop.
type queueColors struct {
	text, muted, more ui.Color
	hover, pressed    ui.Color
	line              ui.Color // under each row's words, TextFillColorQuinary
	playing           ui.Color // fills the row playing, where it is marked
}

func queueColorsOf(p palette) queueColors {
	line := argb("#0C000000")
	if p.dark {
		line = argb("#0CFFFFFF")
	}
	return queueColors{text: p.text, muted: p.muted, more: p.accentText, hover: p.fluent.subtleSecondary,
		pressed: p.fluent.subtleTertiary, line: line}
}

// queueHeader heads a section of the queue, as UpNextHeaderTemplate: Title4
// over a hairline of TextFillColorQuinary, and, if canClear, the Clear button
// after it, which takes out what is queued; with autoplay, the AutoPlay
// toggle, off, which turns it on.
func (a *app) queueHeader(c *ui.Context, title string, k queueColors, canClear, autoplay bool) {
	ui.Row(c).Padding(4, 0, 4, 10).Margin(0, 6, 0, 0).BorderWidth(0, 0, 1, 0).BorderColor(k.line).
		AlignItems(ui.Center).Children(func() {
		textTitle4.on(ui.Text(c, title)).TextColor(k.text).SingleLine().Grow(1).MinWidth(0)
		if canClear && a.clearButton(c) {
			clear(a.sideChosen)
			a.pl.ClearUpNext()
		}
		if autoplay && a.autoPlayToggle(c, false) {
			a.startAutoPlay()
		}
	})
}

// historyHeader heads the history, as HistoryHeaderTemplate: the Clear
// button alone, in its middle, which forgets the songs played.
func (a *app) historyHeader(c *ui.Context, k queueColors) {
	ui.Row(c).Padding(4, 0, 4, 10).Margin(0, 6, 0, 0).BorderWidth(0, 0, 1, 0).BorderColor(k.line).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		if a.clearButton(c) {
			a.pl.ClearHistory()
		}
	})
}

// clearButton is PlayQueueView's ClearButtonStyle: AccessoryButtonStyle's
// bare button, its label 16 in DestructiveAccentColor, filled as a chrome
// button under the pointer and pressed. It reports a click.
func (a *app) clearButton(c *ui.Context) bool {
	p := a.pal
	red := argb("#FFFF383C")
	if p.dark {
		red = argb("#FFFF4245")
	}
	b := ui.ButtonBase(c.Key("clear")).Padding(5, 11, 6, 11).Radius(radiusControl).Center().
		FocusRing(false).Label(T("Clear"))
	bg := ui.Transparent
	switch {
	case b.Pressed():
		bg = p.fluent.subtleTertiary
	case b.Hovered():
		bg = p.fluent.subtleSecondary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast))
	b.Children(func() { ui.Text(c, T("Clear")).FontSize(16).TextColor(red).SingleLine() })
	return b.Clicked()
}

// autoPlayHeader heads the songs a radio brings, as AutoplayHeaderTemplate:
// the infinity sign and AutoPlay, in Title3, over the radio's name, with the
// AutoPlay toggle (AutoplayButtonTemplate), checked, which leaves the
// radio, the song playing playing on.
func (a *app) autoPlayHeader(c *ui.Context, k queueColors) {
	ui.Row(c).Padding(4, 0, 4, 10).Margin(0, 6, 0, 0).BorderWidth(0, 0, 1, 0).BorderColor(k.line).
		AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Height(24).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(24).Children(func() {
					ui.Icon(c, iconInfinity).Size(symbolSize(12), symbolSize(12)).TextColor(k.text)
				})
				textTitle3.on(ui.Text(c, T("AutoPlay"))).TextColor(k.text).SingleLine()
			})
			textCallout.on(ui.Text(c, radioLabel(a.pl.Radio()))).TextColor(k.muted).SingleLine().Margin(-2, 0, 0, 0)
		})
		if a.autoPlayToggle(c, true) {
			a.exitRadio()
		}
	})
}

// autoPlayToggle is AutoplayButtonTemplate, the infinity sign on a
// ToggleButton: on, in the accent, at 0.8 under the pointer and 0.6
// pressed; off, in primary text, secondary under the pointer. Its fill is
// SubtleFillColorSecondary under the pointer in the light,
// ControlFillColorSecondary in the dark; pressed, ControlFillColorDisabled
// on and ControlFillColorTertiary off. It reports a click.
func (a *app) autoPlayToggle(c *ui.Context, on bool) bool {
	p := a.pal
	b := ui.ButtonBase(c.Key("autoplay")).Margin(0, 10, 0, 0).Padding(5, 8, 6, 8).Radius(radiusControl).
		Center().FocusRing(false).Label(T("AutoPlay")).Checked(on)
	fluentTip(c, b, T("AutoPlay"), p)
	fg, bg := p.text, ui.Transparent
	if on {
		fg = p.accent
	}
	hoverBg := p.fluent.subtleSecondary
	if p.dark {
		hoverBg = p.fluent.controlFillHover
	}
	switch {
	case b.Pressed() && on:
		fg, bg = fg.Alpha(0.6), p.fluent.controlFillDisabled
	case b.Pressed():
		bg = p.fluent.controlFillPressed
	case b.Hovered() && on:
		fg, bg = fg.Alpha(0.8), hoverBg
	case b.Hovered():
		fg, bg = p.muted, hoverBg
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(fg)
	b.Children(func() { ui.Icon(c, iconInfinity).Size(symbolSize(14), symbolSize(14)) })
	return b.Clicked()
}

// queueRow is the queue's song i, as songRow shows it, which a click plays.
func (a *app) queueRow(c *ui.Context, i int, tr *music.Track, playing bool, k queueColors) {
	a.songRow(c, i, tr, playing, k, func() { a.pl.Jump(i) }, nil, nil)
}

// swipeState is how far the pointer has dragged a row, and what for: to
// swipe it away to the left, or, up or down, to move it to another place.
// A press that dragged it clicks nothing.
type swipeState struct {
	x, y   float32
	mode   int
	swiped bool
}

const (
	dragNone = iota
	dragSwipe
	dragMove
)

// The marks of where songs dragged go: above a row, or below the last.
const (
	markAbove = 1 + iota
	markBelow
)

// rowChoice is how a song's row of the queue takes part in choosing
// several, and in moving: whether it is chosen, what a click does to the
// choice, which reports whether it only chose, the row's menu, and, if
// set, drag, which hears where the pointer dragging the row is, in the
// window, and drop, as it lets go; mark shows where songs dragged go.
type rowChoice struct {
	chosen bool
	click  func(mods ui.Modifiers) bool
	menu   func(m *ui.Menu)
	drag   func(y float32)
	drop   func()
	mark   int
}

// songRow is a song of the queue, keyed by key, as
// PlayQueueListViewTemplate: its artwork, 40 across, its title over its
// artists, and its length, which gives way to its menu under the pointer;
// filled SubtleFillColorSecondary under the pointer and Tertiary pressed.
// The song playing shows bars over its artwork. A click plays it, by play;
// a right click opens its menu. With remove, the DeleteGlyphButton shows
// over its artwork's corner under the pointer, and swiping it to the left
// past DeleteSwipeItem, on the accent, takes it out too. With ch, the row
// can be chosen, as ListViewItem: chosen, it is filled as under the
// pointer, with the accent's pill at its start; and dragged up or down, it
// fades where it is while a line in the accent marks where it would go,
// to be let go there, as ListView's CanReorderItems. It returns the row.
func (a *app) songRow(c *ui.Context, key any, tr *music.Track, playing bool, k queueColors, play, remove func(), ch *rowChoice) ui.Element {
	menu := a.songItems(tr, "")
	if ch != nil && ch.menu != nil {
		menu = ch.menu
	}
	row := ui.ButtonBase(c.Key(key)).MinHeight(queueRowHeight).Margin(0, 6, 0, 0).
		Radius(radiusControl).AlignItems(ui.Stretch).FocusRing(false).Label(tr.Name).
		ContextMenu(menu)
	chosen := ch != nil && ch.chosen
	if chosen {
		row.Selected(true)
	}
	hot := row.Hovered()
	// The dots stay while their menu is open, the pointer gone over it.
	menuOpen := ui.Local(row, "menu-open", func() bool { return false })
	var off float32
	sw := ui.Local(row, "swipe", func() swipeState { return swipeState{} })
	if remove != nil || ch != nil && ch.drag != nil {
		off = a.dragRow(row, sw, remove, ch)
	}
	moving := sw.mode == dragMove
	bg := ui.Transparent
	switch {
	case moving:
		bg = k.hover
	case row.Pressed() && !playing:
		bg = k.pressed
	case chosen && hot:
		bg = k.pressed
	case hot, chosen:
		bg = k.hover
	case playing && k.playing.A > 0:
		bg = k.playing
	}
	row.Background(row.AnimateColor("bg", bg, fluentFast))
	if tr.Unavailable || moving {
		row.Opacity(0.4)
	}
	row.Children(func() {
		if chosen {
			// ListViewItem's selection indicator: 3 by 16, in the accent.
			ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(3).Justify(ui.Center).PassThrough().Children(func() {
				ui.Box(c).Height(16).Radius(1.5).Background(a.pal.accent)
			})
		}
		if ch != nil && ch.mark != 0 {
			mark := ui.Box(c).Absolute().Left(4).Right(0).Height(2).Radius(1).Background(a.pal.accent).PassThrough()
			if ch.mark == markAbove {
				mark.Top(-1)
			} else {
				mark.Bottom(-1)
			}
		}
		if off < 0 {
			// DeleteSwipeItem, uncovered as the row goes.
			ui.Row(c).Absolute().Top(0).Bottom(0).Right(0).Width(-off).Radius(radiusControl).
				Background(a.pal.accent).Justify(ui.Center).AlignItems(ui.Center).ClipX().PassThrough().Children(func() {
				ui.Icon(c, iconTrash).Size(16, 16).TextColor(a.pal.onAccent)
			})
		}
		ui.Row(c).Grow(1).MinWidth(0).Padding(0, 0, 0, 13).AlignItems(ui.Stretch).Translate(off, 0).Children(func() {
			a.songRowContent(c, tr, playing, hot, k, remove, menuOpen)
		})
	})
	if row.Clicked() && !sw.swiped {
		chose := ch != nil && ch.click(row.ClickModifiers())
		if !chose && !tr.Unavailable && !playing {
			play()
		}
	}
	if !row.Pressed() {
		sw.swiped = false
	}
	return row
}

// dragRow follows the pointer dragging row, and returns how far the row
// shows swiped to the left. The pointer swipes it or moves it up or down
// to another place: which it is goes
// by where the pointer goes first: to the left swipes, with remove; up or
// down moves, with ch.drag. Let go, a row swiped far enough is taken out by
// remove, and one moved is dropped (ch.drop); one swiped less goes back.
func (a *app) dragRow(row ui.Element, sw *swipeState, remove func(), ch *rowChoice) float32 {
	dx, dy, held := row.Dragged()
	if held {
		sw.x += dx
		sw.y += dy
		if sw.mode == dragNone && max(sw.x, -sw.x, sw.y, -sw.y) > 6 {
			switch {
			case remove != nil && -sw.x > max(sw.y, -sw.y):
				sw.mode = dragSwipe
			case ch != nil && ch.drag != nil:
				sw.mode = dragMove
			}
		}
		switch sw.mode {
		case dragSwipe:
			sw.swiped = true
			return row.Jump("swipe", min(0, sw.x))
		case dragMove:
			sw.swiped = true
			b := row.LayoutBounds()
			ch.drag(b.Y + b.H/2 + sw.y)
		}
		return 0
	}
	mode, x := sw.mode, sw.x
	sw.mode, sw.x, sw.y = dragNone, 0, 0
	switch {
	case mode == dragSwipe && x <= -queueSwipeDelete:
		row.Jump("swipe", 0)
		remove()
		return 0
	case mode == dragMove:
		ch.drop()
		return 0
	}
	return row.AnimateTo("swipe", 0, fluentNormal)
}

// songRowContent is what a song's row shows: its artwork, with the bars of
// the song playing or, under the pointer, the delete button over it; its
// title over its artists; its length or menu.
func (a *app) songRowContent(c *ui.Context, tr *music.Track, playing, hot bool, k queueColors, remove func(), menuOpen *bool) {
	art := ui.Box(c).Size(queueArt, queueArt).AlignSelf(ui.Center)
	art.Children(func() {
		a.cover(c, tr.Album.ImageURL, 120, queueArt, queueArtRadius)
		if playing {
			// HoverUIButtonBackgroundBrush, under white.
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(queueArtRadius).
				Background(a.pal.design.hoverUI).Center().TextColor(white).PassThrough().Children(func() {
				a.nowPlayingBars(c)
			})
		}
		if hot && remove != nil {
			a.deleteGlyph(c, remove)
		}
	})
	ui.Row(c).Grow(1).MinWidth(0).Margin(0, 4, 0, 8).Padding(6, 0, 6, 0).Gap(4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, tr.Name).FontSize(typeBody).TextColor(k.text).SingleLine()
			ui.Text(c, artistNames(tr.Artists)).FontSize(typeCaption).TextColor(k.muted).SingleLine()
		})
		ui.Row(c).MinWidth(42).Height(32).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			if hot || *menuOpen {
				b := iconButton(c.Key("more"), iconMore, symbolSize(14), k.more, T("More"))
				fluentMenuButtonOpen(c, b, a.pal, a.songItems(tr, ""), menuOpen)
			} else {
				ui.Text(c, clock(tr.Length())).FontSize(typeBody).FontFeatures("tnum").TextColor(k.muted)
			}
		})
	})
}

// deleteGlyph is the DeleteGlyphButton over the artwork's top left corner:
// 20 across, on the accent, edged in white, its cross bold; it takes the
// song out.
func (a *app) deleteGlyph(c *ui.Context, remove func()) {
	p := a.pal
	b := ui.ButtonBase(c.Key("delete")).Absolute().Top(-2).Left(-2).Size(20, 20).Radius(10).
		Border(2, white).Center().FocusRing(false).Label(T("Remove"))
	bg := p.accent
	switch {
	case b.Pressed():
		bg = p.accentPressed
	case b.Hovered():
		bg = p.accentHover
	}
	b.Background(bg).TextColor(p.onAccent)
	b.Children(func() { ui.Icon(c, atWeight(iconXBold, symbolBold)).Size(symbolSize(8), symbolSize(8)) })
	if b.Clicked() {
		remove()
	}
}

// sideNote says, in the middle of the pane, why there is nothing to show,
// as the design's TextBlocks for no song, loading and no lyrics.
func (a *app) sideNote(c *ui.Context, text string) {
	ui.Column(c.Key("note")).Grow(1).Basis(0).Center().Padding(0, 20).Children(func() {
		ui.Text(c, text).FontSize(typeBody).TextColor(a.pal.muted).TextAlign(ui.Center)
	})
}

// sideLyrics is LyricsView, as its LyricsGroups have it: a note with no
// song (NoSong), while the lyrics load (Loading) and for a song without
// any (NoLyrics); lyrics without times as plain lines (StaticLyricsLoaded);
// timed lyrics with the line sung lit and kept a third of the way down
// (TimeBasedLyricsLoaded). Who wrote the song, where the lyrics' source
// says, follows the lines (LyricsFooterTemplate).
func (a *app) sideLyrics(c *ui.Context) {
	pl := a.pl
	tr := pl.Current()
	if tr == nil {
		a.sideNote(c, T("Nothing is playing"))
		return
	}
	lines, loaded := pl.Lyrics()
	switch {
	case !loaded:
		a.sideNote(c, T("Loading…"))
		return
	case len(lines) == 0:
		a.sideNote(c, T("No lyrics. Enjoy the music."))
		return
	case unsynced(lines):
		a.staticLyrics(c, tr, lines)
		return
	}
	f := &a.sideLyricFollow
	if key := tr.Source + "\x00" + tr.ID; f.track != key {
		f.reset(key)
	}
	pos := pl.Position()
	cur := lyrics.Index(lines, pos)
	if pl.Playing() && cur+1 < len(lines) {
		c.After(lines[cur+1].At - pos + 20*time.Millisecond)
	}
	lag := f.glide.step(c, &f.scroll)
	scroll := ui.Scroll(c.Key("side-lyrics")).Grow(1).Basis(0).TrackScroll(&f.scroll).Padding(0, 0, 400, 0)
	a.timedLinesIn(c, f.follow(), scroll, lines, pos, cur, lag, linesStyle{
		size: lyricLineSize, weight: 700, lineHeight: lyricLineHeight,
		text: a.pal.text, hover: a.pal.muted, anchor: 0.3,
	}, a.lyricsFooter(c))
}

// lyricsFooter is LyricsFooterTemplate, if the lyrics' source says who
// wrote the song: under a hairline of SecondarySeparatorBrush, 20 in, "Written
// by" in bold and their names, in Body.
func (a *app) lyricsFooter(c *ui.Context) func() {
	writers := a.pl.Writers()
	if len(writers) == 0 {
		return nil
	}
	return func() {
		p := a.pal
		ui.Column(c.Key("lyrics-footer")).Margin(20).BorderWidth(1, 0, 0, 0).BorderColor(p.design.separator).Children(func() {
			ui.RichText(c,
				ui.Span{Text: T("Written by"), Weight: 700},
				ui.Span{Text: " " + strings.Join(writers, ", ")},
			).Margin(10, 0, 0, 0).FontSize(typeBody).TextColor(p.text)
		})
	}
}

// unsynced reports whether lines have no times to follow, all at one.
func unsynced(lines []lyrics.Line) bool {
	for _, l := range lines[1:] {
		if l.At != lines[0].At {
			return false
		}
	}
	return len(lines) > 1
}

// staticLyrics shows lyrics without times as StaticLyrics does: lines of
// secondary body text, 20 in from the sides, under 20 at the top.
func (a *app) staticLyrics(c *ui.Context, tr *music.Track, lines []lyrics.Line) {
	lang := lyrics.Lang(lines)
	ui.Scroll(c.Key(tr.ID)).Grow(1).Basis(0).Padding(20, 20, 20, 20).Children(func() {
		ui.Column(c).Children(func() {
			for _, l := range lines {
				textBody.on(ui.Text(c, l.Text).Lang(lang)).LineHeight(20.0 / 14).MinHeight(16).TextColor(a.pal.muted)
			}
		})
		if foot := a.lyricsFooter(c); foot != nil {
			ui.Box(c).Margin(0, -20).Children(foot)
		}
	})
}

// playNext puts t right after the song playing, as the design's Play
// Next; with nothing playing, it plays t. While a remote source plays, whose
// queue can't change (player.Editable), it does nothing.
func (a *app) playNext(t music.Track) { a.pl.PlayNext(t) }

// playLast puts t after the songs added to play next, as Play Last; with
// nothing playing, it plays t. While a remote source plays it does nothing.
func (a *app) playLast(t music.Track) { a.pl.PlayLast(t) }

// stopPlayback stops the song playing, back at its start.
func (a *app) stopPlayback() { a.pl.Stop() }
