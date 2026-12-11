package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// suggestDelay is how long typing pauses before suggestions are asked for.
const suggestDelay = 220 * time.Millisecond

// suggestState is what a search may be after, as its query is typed.
type suggestState struct {
	query   string   // what they are for
	items   []string // what the source says it may be after
	loading bool
	failed  bool
	timer   *time.Timer // waiting for typing to pause
}

// suggest asks the source for suggestions for q, once typing pauses, if it has
// any to give.
func (a *app) suggest(q string) {
	s := &a.suggestions
	if q == s.query {
		return
	}
	a.dismissSuggestions()
	s.query = q
	lib := a.library
	if !lib.can("suggest") {
		return
	}
	s.loading = true
	s.timer = time.AfterFunc(suggestDelay, func() {
		items, err := lib.src.Suggest(q)
		a.post(func() {
			// Typed on, or searched since.
			if q != s.query {
				return
			}
			s.timer, s.loading, s.failed = nil, false, err != nil
			s.items = items[:min(len(items), 10)]
		})
	})
}

func (a *app) dismissSuggestions() {
	s := &a.suggestions
	if s.timer != nil {
		s.timer.Stop()
	}
	*s = suggestState{}
}

// searchField is the search field atop the sidebar or the pane, which lists
// search hints for its query as it is typed.
func (a *app) searchField(c *ui.Context) {
	p := a.pal
	// WinUI's AutoSuggestBox: the input fills it, so a click anywhere on
	// it focuses it, under its buttons. In the navigation pane, 272 wide
	// and 88 from its top, under the row of the hamburger; in macOS's
	// sidebar, 16 in from its edges.
	row := ui.Row(c.Key("search-field")).Height(32).Shrink(0).AlignItems(ui.Stretch)
	popupWidth := float32(sidebarWidth + 60)
	if layered {
		row.Margin(paneSearchTop-paneButtonsTop-paneButtonH, 9, 0, 9)
		popupWidth = paneWidth
	} else {
		row.Margin(0, 12, 12, 12)
	}
	field := textField(row, p, 32, c.Focused(a.searchBox))
	if layered {
		// Sidebar_SearchAutoSuggestBox's TextBoxStyle: square corners.
		field.Radius(0)
	}
	field.Children(func() {
		// With something to clear, it shows a button that clears it, as
		// AutoSuggestBox's delete button: the query, and the results the
		// sidebar goes back to.
		clearable := a.query != "" || a.searched.query != "" && a.searched.src == a.id
		end := float32(38)
		if clearable {
			end = 68
		}
		cb := ui.ComboboxBase(c.Key("search"), &a.query)
		in := cb.Input.Bind(&a.searchBox).Grow(1).MinWidth(0).PaddingStart(10).PaddingEnd(end).
			Placeholder(T("Search")).FontSize(typeBody).Label(T("Search"))
		// Its buttons, as AutoSuggestBox's, the query button last.
		ui.Row(c).Absolute().Right(4).Top(3).Children(func() {
			if clearable && fieldButton(c.Key("clear-search"), iconX, T("Clear Search"), p).Clicked() {
				cb.SetOpen(false)
				a.clearSearch()
			}
			if fieldButton(c.Key("query"), iconSearch, T("Start Search"), p).Clicked() && strings.TrimSpace(a.query) != "" {
				cb.SetOpen(false)
				a.search(strings.TrimSpace(a.query))
			}
		})
		q := strings.TrimSpace(a.query)
		s := &a.suggestions
		switch {
		case in.Focused() && cb.Open() && q != "":
			a.suggest(q)
		case s.query != "":
			a.dismissSuggestions()
		}
		// It drops down only with search hints to list, as the design's
		// AutoSuggestBox: nothing while it's empty, nor before the source
		// answers.
		if q != "" && s.query == q && len(s.items) > 0 {
			cb.Popup(func(panel ui.Element) {
				flyout(panel.AttachTo(field, ui.AnchorBottomStart, ui.AnchorTopStart).
					Margin(6, 0, 0, 0).MaxWidth(popupWidth), p)
				if w := field.Bounds().W; w > 0 {
					panel.MinWidth(w)
				}
				panel.Label(T("Suggestions"))
				// The query as typed, unseen: typing highlights the popup's
				// first option, so Enter searches for what's typed, as
				// AutoSuggestBox submits its text, until Down picks a hint;
				// Up from the first hint comes back to it.
				cb.Item(typedQuery).Label(q).Height(0).Padding(0).Margin(0).Clip()
				for _, item := range s.items {
					row := cb.Item(item).Label(item)
					menuRow(row, p, row.Highlighted())
					row.Children(func() {
						ui.Text(c, item).FontSize(typeBody).FontWeight(400).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0)
					})
				}
			})
		}
		if key, ok := cb.Chosen(); ok {
			cb.SetOpen(false)
			a.choose(key, q)
		} else if in.Submitted() && q != "" {
			cb.SetOpen(false)
			a.search(q)
		}
	})
}

// typedQuery keys the search field's option of the query as typed.
const typedQuery = "\x00typed"

// choose searches for the option chosen in the search field's popup: the
// query as typed, or a search hint.
func (a *app) choose(item, q string) {
	if item == typedQuery {
		a.search(q)
		return
	}
	a.query = item
	a.search(item)
}
