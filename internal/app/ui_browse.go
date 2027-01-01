package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Pages a source makes up itself: what its Home shows, and any other, opened
// from a link, a section's "see all" or an entry it adds to the sidebar. A page
// goes in rows of a list, built only as they scroll into view: a library's
// albums can be thousands.

// browseData is what the app has of a page, kept as it loads anew.
type browseData struct {
	page    *music.Browse
	at      time.Time // when page came
	loading bool
	err     string
}

// loadBrowse loads a page, unless it has, or again. One loaded longer than
// listsFresh ago is asked for anew, as it may change as the app plays, such
// as songs played lately, and shows as it was while it is.
func (a *app) loadBrowse(lib *library, page string, again bool) {
	if lib == nil {
		return
	}
	d := lib.browses[page]
	if d == nil {
		d = &browseData{}
		lib.browses[page] = d
	}
	if d.loading || d.page != nil && !again && time.Since(d.at) <= listsFresh {
		return
	}
	d.loading, d.err = true, ""
	go func() {
		b, err := answered(lib.src.Browse(page))
		a.post(func() {
			d.loading = false
			if err != nil {
				d.err = a.problem(lib, err, T("Couldn't load this page"))
				return
			}
			d.page, d.at = b, time.Now()
		})
	}()
}

func (a *app) browsePage(c *ui.Context) {
	lib := a.library
	id := a.route.id
	d := lib.browses[id]
	if d == nil || d.page == nil {
		if d != nil && !d.loading {
			a.centered(c, d.err, func() { a.loadBrowse(lib, id, true) })
			return
		}
		a.trackSkeleton(c, a.pageShimmer(c), true, func(c *ui.Context) {})
		return
	}
	a.browseRows(c, d.page, id, func(c *ui.Context, accessory func()) { a.browseHeader(c, d.page, accessory) })
}

// browseHeader heads a page the source made up: its title, and what it says
// of it, a line to each line. With a picture, it's of someone, and headed as
// an artist's page is, their photo round.
func (a *app) browseHeader(c *ui.Context, page *music.Browse, accessory func()) {
	p := a.pal
	var lines []string
	for line := range strings.SplitSeq(page.Description, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	about := func() {
		for i, line := range lines {
			ui.Text(c.Key(i), line).FontSize(typeBody).TextColor(p.muted).MaxLines(2).LineHeight(1.45).MaxWidth(720)
		}
	}
	if page.ImageURL == "" {
		if page.Title == "" && len(lines) == 0 && accessory == nil {
			return
		}
		a.pageTitle(c, page.Title, accessory)
		ui.Column(c).Gap(2).Margin(0, 0, 8, 0).Children(about)
		return
	}
	size := a.detailArtSize(c) * 0.75
	ui.Row(c).Gap(34).AlignItems(ui.End).Margin(10, 0, 24, 0).Children(func() {
		ui.Box(c).Size(size, size).Shrink(0).Radius(size/2).Shadow(0, 8, 28, -4, p.cardShade).Children(func() {
			a.coverFill(c, page.ImageURL, 600, size/2)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Text(c, page.Title).FontSize(typePageTitle).FontWeight(weightBold).MaxLines(2).LineHeight(40.0 / typePageTitle).Grow(1).Shrink(1).MinWidth(0)
				if accessory != nil {
					accessory()
				}
			})
			about()
		})
	})
}

// A browseRow is a row of a page: a section's title, or its tracks one to a
// row, or its lockups, on a shelf, or so many to a row of a grid.
type browseRow struct {
	kind     rowKind
	section  int
	from, to int
	shelf    bool // its section's lockups of the kind, all on a shelf
	first    bool // the first section's title: no line above it
}

type rowKind int

const (
	rowTitle rowKind = iota
	rowTrack         // a song a row, or, on a shelf, all of them
	rowAlbums
	rowArtists
	rowPlaylists
	rowStations
	rowLinks
	rowEmpty
)

// browseLayout lays out page in rows. With shelves, each kind of a section's
// lockups is a shelf; else they're in rows of a grid, cols across, as a page of
// one section shows them all.
func browseLayout(page *music.Browse, cols int, shelves bool) []browseRow {
	var rows []browseRow
	cards := func(kind rowKind, s, n int) {
		if n == 0 {
			return
		}
		if shelves {
			rows = append(rows, browseRow{kind: kind, section: s, to: n, shelf: true})
			return
		}
		for from := 0; from < n; from += cols {
			rows = append(rows, browseRow{kind: kind, section: s, from: from, to: min(from+cols, n)})
		}
	}
	titled := false
	for s := range page.Sections {
		sec := &page.Sections[s]
		if sec.Title != "" || sec.MorePage != "" {
			rows = append(rows, browseRow{kind: rowTitle, section: s, first: !titled})
			titled = true
		}
		switch {
		case len(sec.Tracks) == 0:
		case shelves:
			rows = append(rows, browseRow{kind: rowTrack, section: s, to: len(sec.Tracks), shelf: true})
		default:
			for i := range sec.Tracks {
				rows = append(rows, browseRow{kind: rowTrack, section: s, from: i, to: i})
			}
		}
		cards(rowAlbums, s, len(sec.Albums))
		cards(rowArtists, s, len(sec.Artists))
		cards(rowPlaylists, s, len(sec.Playlists))
		cards(rowStations, s, len(sec.Stations))
		cards(rowLinks, s, len(sec.Links))
		if sec.Empty != "" && len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists)+len(sec.Stations)+len(sec.Links) == 0 {
			rows = append(rows, browseRow{kind: rowEmpty, section: s})
		}
	}
	return rows
}

// browseSort returns the sortable fields for a single-section browse page, and
// a shallow copy of page with that section sorted by spec. Multi-section pages
// and Home return page unchanged.
func browseSort(page *music.Browse, pageID string, spec sortSpec) (*music.Browse, []sortField, bool) {
	if pageID == "" || len(page.Sections) != 1 {
		return page, nil, false
	}
	sec := page.Sections[0]
	tracksOnly := len(sec.Tracks) > 0 && len(sec.Albums)+len(sec.Artists)+len(sec.Playlists)+len(sec.Stations)+len(sec.Links) == 0
	var fields []sortField
	switch {
	case tracksOnly && len(sec.Tracks) > 1:
		fields = trackSortFields(sec.Tracks, true)
		sec.Tracks = sortedTracks(sec.Tracks, spec)
	case len(sec.Albums) > 1 && len(sec.Tracks) == 0 && len(sec.Artists) == 0 && len(sec.Playlists) == 0:
		fields = []sortField{sortTitle, sortArtist, sortReleased}
		sec.Albums = sortedAlbums(sec.Albums, spec)
	case len(sec.Artists) > 1 && len(sec.Tracks) == 0 && len(sec.Albums) == 0 && len(sec.Playlists) == 0:
		fields = []sortField{sortTitle}
		sec.Artists = sortedArtists(sec.Artists, spec)
	case len(sec.Playlists) > 1 && len(sec.Tracks) == 0 && len(sec.Albums) == 0 && len(sec.Artists) == 0:
		fields = []sortField{sortTitle, sortTrackCount}
		sec.Playlists = sortedPlaylists(sec.Playlists, spec)
	default:
		return page, nil, tracksOnly
	}
	cp := *page
	cp.Sections = []music.Section{sec}
	return &cp, fields, tracksOnly
}

// browseRows shows a page under a header, which scrolls with it: Home, and a
// page of more than one section, as shelves, and a page of one as a grid.
func (a *app) browseRows(c *ui.Context, page *music.Browse, pageID string, header func(c *ui.Context, accessory func())) {
	key := sortKey{route: a.route}
	curSort := a.sortFor(a.route, "")
	page, sortFields, tracksOnly := browseSort(page, pageID, curSort)
	shelves := pageID == "" || len(page.Sections) > 1
	cols := lockupsAcross(a.effectiveWidth(c), false)
	layout := browseLayout(page, cols, shelves)
	top, bottom := a.insets(c)
	root := a.pageRoot(c)
	g := a.gutter(c)
	pick := ui.Local(root, "pick", func() trackPick { return trackPick{} })
	a.underTop, a.underBottom = true, true
	var jumpTargets map[string]int
	if !shelves && len(page.Sections) == 1 {
		sec := &page.Sections[0]
		base := 1
		if sec.Title != "" || sec.MorePage != "" {
			base = 2
		}
		switch {
		case tracksOnly:
			jumpTargets = trackLetterTargets(sec.Tracks, curSort, base)
		case len(sec.Albums) > 1 && len(sec.Tracks) == 0 && len(sec.Artists) == 0 && len(sec.Playlists) == 0:
			jumpTargets = buildLetterTargets(len(sec.Albums), func(i int) string {
				if curSort.by == sortArtist {
					return artistNames(sec.Albums[i].Artists)
				}
				return sec.Albums[i].Name
			}, func(i int) int { return base + i/max(cols, 1) })
		case len(sec.Artists) > 1 && len(sec.Tracks) == 0 && len(sec.Albums) == 0 && len(sec.Playlists) == 0:
			jumpTargets = buildLetterTargets(len(sec.Artists), func(i int) string { return sec.Artists[i].Name },
				func(i int) int { return base + i/max(cols, 1) })
		case len(sec.Playlists) > 1 && len(sec.Tracks) == 0 && len(sec.Albums) == 0 && len(sec.Artists) == 0:
			jumpTargets = buildLetterTargets(len(sec.Playlists), func(i int) string { return sec.Playlists[i].Name },
				func(i int) int { return base + i/max(cols, 1) })
		}
	}
	var accessory func()
	if len(sortFields) > 0 || len(jumpTargets) > 0 {
		accessory = func() {
			if len(jumpTargets) > 0 {
				a.jumpPill(c.Key("jump"), jumpTargets, a.scrollToListRow)
			}
			if len(sortFields) > 0 {
				a.sortPill(c.Key("sort"), key, sortFields)
			}
		}
	}
	var headCols *trackCols
	var browseTracks []music.Track
	if tracksOnly && !shelves && len(page.Sections) == 1 && len(page.Sections[0].Tracks) > 0 {
		browseTracks = page.Sections[0].Tracks
		tc := a.trackCols(c, true, tracksHavePlays(browseTracks), true)
		headCols = &tc
	}
	rows := len(layout) + 1
	root.Children(func() {
		ui.List(c.Key("browse"), &a.trackList, rows, func(i int) {
			if i == 0 {
				ui.Column(c).PaddingX(g).Children(func() {
					a.startMark(c)
					header(c, accessory)
					if len(browseTracks) > 0 {
						ui.Row(c.Key("actions")).Margin(8, 0, 12, 0).Gap(10).AlignItems(ui.Center).Children(func() {
							if accentButton(c.Key("shuffle-play"), iconShuffle, T("Shuffle and play"), a.pal, false).Clicked() {
								a.pl.PlayShuffled(browseTracks)
							}
						})
					}
					if headCols != nil {
						var sk *sortKey
						if len(sortFields) > 0 {
							sk = &key
						}
						a.trackHeadings(c, *headCols, sk)
					}
				})
				return
			}
			if i == rows-1 {
				defer a.endMark(c)
			}
			r := layout[i-1]
			sec := &page.Sections[r.section]
			switch r.kind {
			case rowTitle:
				ui.Column(c).PaddingX(g).Children(func() { a.browseTitle(c, sec, r.first) })
			case rowTrack:
				if r.shelf {
					ui.Box(c).Padding(0, 0, cardRowGap, 0).Children(func() {
						a.trackShelf(c, strconv.Itoa(r.section)+"-tracks", sec.Tracks)
					})
					return
				}
				tc := a.trackCols(c, true, tracksHavePlays(sec.Tracks), headCols != nil)
				a.trackRowIn(c, sec.Tracks, r.from, tc, "", pick)
			case rowEmpty:
				ui.Column(c).Padding(0, g, cardRowGap, g).Children(func() { a.empty(c, sec.Empty) })
			default:
				if r.shelf {
					ui.Box(c).Padding(0, 0, cardRowGap, 0).Children(func() {
						a.shelf(c, strconv.Itoa(r.section)+"-"+strconv.Itoa(int(r.kind)), r.to, r.kind == rowArtists, func(c *ui.Context, i int) {
							a.browseLockup(c, sec, r.kind, i)
						})
					})
					return
				}
				a.cardRow(c, sec, r, cols)
			}
		}).Grow(1).Padding(top+pageTopGap, 0, bottom+pageFootGap, 0).ScrollbarInsets(top, 0, bottom, 0).Transition(entrance(24))
	})
}

// browseTitle is a section's title, a link to all of it if there's more,
// under the line that ends the section before.
func (a *app) browseTitle(c *ui.Context, sec *music.Section, first bool) {
	if !first {
		a.separator(c)
	}
	var more func()
	if sec.MorePage != "" {
		page := sec.MorePage
		more = func() { a.open(route{page: pageBrowse, id: page}) }
	}
	a.sectionHeader(c, sec.Title, sec.Subtitle, more)
}

// cardRowGap is the room under a shelf or a row of lockups.
const cardRowGap = 28

// cardRow is a row of a grid of a section's lockups, which keep their columns
// whatever the number in the last row.
func (a *app) cardRow(c *ui.Context, sec *music.Section, r browseRow, cols int) {
	g := a.gutter(c)
	ui.Grid(c).Columns(cols).GapX(lockupGap).Padding(0, g, cardRowGap, g).Children(func() {
		for i := r.from; i < r.to; i++ {
			a.browseLockup(c, sec, r.kind, i)
		}
	})
}

// browseLockup is the lockup of a section's item i of kind.
func (a *app) browseLockup(c *ui.Context, sec *music.Section, kind rowKind, i int) {
	switch kind {
	case rowAlbums:
		a.albumCard(c.Key(sec.Albums[i].ID), &sec.Albums[i])
	case rowArtists:
		a.artistCard(c.Key(sec.Artists[i].ID), &sec.Artists[i])
	case rowPlaylists:
		a.playlistCard(c.Key(sec.Playlists[i].ID), &sec.Playlists[i])
	case rowStations:
		a.stationCard(c.Key(sec.Stations[i].ID), &sec.Stations[i])
	case rowLinks:
		l := &sec.Links[i]
		if a.coverCardWith(c.Key(l.Page), l.Title, l.ImageURL, iconCharts, l.Subtitle, nil) {
			a.open(route{page: pageBrowse, id: l.Page})
		}
	}
}
