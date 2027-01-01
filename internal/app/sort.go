package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Sorting for track lists, album grids, artist lists and playlists. Each page
// (and section of an artist's page) remembers its own sort in app.sorts without
// mutating the source's canonical slice, so Default Order restores the original
// order and pagination or playlist edits stay intact.

type sortField int

const (
	sortDefault sortField = iota
	sortTitle
	sortArtist
	sortAlbum
	sortDuration
	sortPlays
	sortReleased
	sortTrackCount
)

// sortSpec is how a list is sorted. Its zero value is the source's own order.
type sortSpec struct {
	by   sortField
	desc bool
}

// sortKey identifies a sortable list on a page.
type sortKey struct {
	route   route
	section string
}

// defaultDesc reports whether f sorts highest-first when first chosen.
func defaultDesc(f sortField) bool {
	switch f {
	case sortDuration, sortPlays, sortReleased, sortTrackCount:
		return true
	}
	return false
}

// sortFieldLabel is the translated name of f.
func sortFieldLabel(f sortField) string {
	switch f {
	case sortTitle:
		return T("Title")
	case sortArtist:
		return T("Artist")
	case sortAlbum:
		return T("Album")
	case sortDuration:
		return T("Time")
	case sortPlays:
		return T("Plays")
	case sortReleased:
		return T("Release Date")
	case sortTrackCount:
		return T("Songs")
	default:
		return T("Default Order")
	}
}

func (a *app) sortFor(r route, section string) sortSpec {
	if a.sorts == nil {
		return sortSpec{}
	}
	return a.sorts[sortKey{route: r, section: section}]
}

func (a *app) setSort(key sortKey, spec sortSpec) {
	if spec.by == sortDefault {
		delete(a.sorts, key)
		return
	}
	if a.sorts == nil {
		a.sorts = map[sortKey]sortSpec{}
	}
	a.sorts[key] = spec
}

// toggleSortColumn cycles a column header between its natural order, the
// reverse order, and back to default order.
func (a *app) toggleSortColumn(key sortKey, f sortField) {
	cur := a.sortFor(key.route, key.section)
	nat := defaultDesc(f)
	switch {
	case cur.by != f:
		a.setSort(key, sortSpec{by: f, desc: nat})
	case cur.desc == nat:
		a.setSort(key, sortSpec{by: f, desc: !nat})
	default:
		a.setSort(key, sortSpec{})
	}
}

func compareFold(a, b string) int {
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}

// compareOptional compares two optional strings, placing empty values last
// regardless of sort direction.
func compareOptional(a, b string, desc bool) int {
	if a == "" && b == "" {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	d := compareFold(a, b)
	if desc {
		return -d
	}
	return d
}

// comparePositive compares two positive counts or durations, placing zero or
// negative values last regardless of sort direction.
func comparePositive[T cmp.Ordered](a, b T, desc bool) int {
	var zero T
	if a <= zero && b <= zero {
		return 0
	}
	if a <= zero {
		return 1
	}
	if b <= zero {
		return -1
	}
	d := cmp.Compare(a, b)
	if desc {
		return -d
	}
	return d
}

// sortedTracks returns tracks ordered by s without modifying the input slice.
// Ties keep their original order.
func sortedTracks(tracks []music.Track, s sortSpec) []music.Track {
	if s.by == sortDefault || len(tracks) < 2 {
		return tracks
	}
	out := slices.Clone(tracks)
	slices.SortStableFunc(out, func(a, b music.Track) int {
		switch s.by {
		case sortTitle:
			d := compareFold(a.Name, b.Name)
			if s.desc {
				return -d
			}
			return d
		case sortArtist:
			return compareOptional(a.ArtistNames(), b.ArtistNames(), s.desc)
		case sortAlbum:
			return compareOptional(a.Album.Name, b.Album.Name, s.desc)
		case sortDuration:
			return comparePositive(a.Duration, b.Duration, s.desc)
		case sortPlays:
			return comparePositive(a.Plays, b.Plays, s.desc)
		}
		return 0
	})
	return out
}

// sortedAlbums returns albums ordered by s without modifying the input slice.
func sortedAlbums(albums []music.Album, s sortSpec) []music.Album {
	if s.by == sortDefault || len(albums) < 2 {
		return albums
	}
	out := slices.Clone(albums)
	slices.SortStableFunc(out, func(a, b music.Album) int {
		switch s.by {
		case sortTitle:
			d := compareFold(a.Name, b.Name)
			if s.desc {
				return -d
			}
			return d
		case sortArtist:
			return compareOptional(artistNames(a.Artists), artistNames(b.Artists), s.desc)
		case sortReleased:
			return compareOptional(a.Released, b.Released, s.desc)
		}
		return 0
	})
	return out
}

// sortedArtists returns artists ordered by s without modifying the input slice.
func sortedArtists(artists []music.Artist, s sortSpec) []music.Artist {
	if s.by == sortDefault || len(artists) < 2 {
		return artists
	}
	out := slices.Clone(artists)
	slices.SortStableFunc(out, func(a, b music.Artist) int {
		if s.by == sortTitle {
			d := compareFold(a.Name, b.Name)
			if s.desc {
				return -d
			}
			return d
		}
		return 0
	})
	return out
}

// sortedPlaylists returns playlists ordered by s without modifying the input slice.
func sortedPlaylists(playlists []music.Playlist, s sortSpec) []music.Playlist {
	if s.by == sortDefault || len(playlists) < 2 {
		return playlists
	}
	out := slices.Clone(playlists)
	slices.SortStableFunc(out, func(a, b music.Playlist) int {
		switch s.by {
		case sortTitle:
			d := compareFold(a.Name, b.Name)
			if s.desc {
				return -d
			}
			return d
		case sortTrackCount:
			return comparePositive(a.TrackCount, b.TrackCount, s.desc)
		}
		return 0
	})
	return out
}

// tracksHavePlays reports whether any track carries a play count.
func tracksHavePlays(tracks []music.Track) bool {
	return slices.ContainsFunc(tracks, func(t music.Track) bool { return t.Plays > 0 })
}

// trackSortFields returns the sort fields that make sense for tracks: with
// album and artist columns for multi-artist lists, and Plays whenever any track
// has a play count.
func trackSortFields(tracks []music.Track, withAlbum bool) []sortField {
	fields := []sortField{sortTitle}
	if withAlbum {
		fields = append(fields, sortArtist, sortAlbum)
	} else {
		// An album with guest/various artists can still sort by artist.
		var first string
		for i := range tracks {
			names := tracks[i].ArtistNames()
			if i == 0 {
				first = names
			} else if names != first {
				fields = append(fields, sortArtist)
				break
			}
		}
	}
	if tracksHavePlays(tracks) {
		fields = append(fields, sortPlays)
	}
	fields = append(fields, sortDuration)
	return fields
}

// sortMenu builds the Fluent menu for choosing a sort field and direction.
func (a *app) sortMenu(key sortKey, fields []sortField) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		p := a.pal
		cur := a.sortFor(key.route, key.section)
		check := func(on bool) *ui.SVG {
			if on {
				return iconCheck
			}
			return nil
		}
		if fluentItem(m, p, check(cur.by == sortDefault), T("Default Order")).Chosen() {
			a.setSort(key, sortSpec{})
		}
		m.Separator()
		for _, f := range fields {
			if fluentItem(m, p, check(cur.by == f), sortFieldLabel(f)).Chosen() {
				if cur.by == f {
					a.setSort(key, sortSpec{by: f, desc: !cur.desc})
				} else {
					a.setSort(key, sortSpec{by: f, desc: defaultDesc(f)})
				}
			}
		}
		if cur.by != sortDefault {
			m.Separator()
			if fluentItem(m, p, check(!cur.desc), T("Ascending")).Chosen() {
				a.setSort(key, sortSpec{by: cur.by, desc: false})
			}
			if fluentItem(m, p, check(cur.desc), T("Descending")).Chosen() {
				a.setSort(key, sortSpec{by: cur.by, desc: true})
			}
		}
	}
}

// sortDetailButton is the sort button for detail headers (playlists, albums,
// liked songs): a 36 tall subtle pill showing the sort icon and "Sort" (or the
// active field and direction arrow), matching pillPlayButton and glyphButton.
func (a *app) sortDetailButton(c *ui.Context, key sortKey, fields []sortField) ui.Element {
	p := a.pal
	cur := a.sortFor(key.route, key.section)
	active := cur.by != sortDefault
	b := ui.ButtonBase(c).Height(pillHeight).PaddingX(14).Gap(6).Radius(pillHeight / 2).
		AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label(T("Sort"))
	b.Background(b.AnimateColor("bg", a.subtleFill(b), fluentFast))
	iconColor := p.text
	label := T("Sort")
	tip := T("Sort")
	if active {
		iconColor = p.accentText
		label = sortFieldLabel(cur.by)
		tip = Tf("Sort: %s", label)
	}
	b.Children(func() {
		ui.Icon(c, atWeight(iconSort, symbolMedium)).Size(symbolSize(14), symbolSize(14)).TextColor(iconColor).Shrink(0)
		ui.Text(c, label).FontSize(typeBody).FontWeight(weightSemibold).TextColor(p.text).SingleLine()
		if active {
			rot := float32(0)
			if !cur.desc {
				rot = 180
			}
			ui.Icon(c, atWeight(iconDown, symbolMedium)).Size(10, 10).TextColor(p.accentText).Rotate(rot).Shrink(0)
		}
	})
	fluentTip(c, b, tip, p)
	return fluentMenuButton(c, b, p, a.sortMenu(key, fields))
}

// sortPill is a compact subtle menu button for page titles, section headers,
// and the search bar. It shows "Sort" in default order, or the active sort
// field and direction arrow when sorted.
func (a *app) sortPill(c *ui.Context, key sortKey, fields []sortField) ui.Element {
	p := a.pal
	cur := a.sortFor(key.route, key.section)
	active := cur.by != sortDefault
	b := ui.ButtonBase(c).Height(30).PaddingX(10).Gap(6).Radius(radiusControl).AlignItems(ui.Center).FocusRing(false).Label(T("Sort"))
	b.Background(b.AnimateColor("bg", rowFill(b, p, active), fluentFast))
	iconColor, textColor := p.muted, p.muted
	if active {
		iconColor, textColor = p.accentText, p.text
	} else if b.Hovered() {
		iconColor, textColor = p.text, p.text
	}
	label := T("Sort")
	if active {
		label = sortFieldLabel(cur.by)
	}
	b.Children(func() {
		ui.Icon(c, atWeight(iconSort, symbolMedium)).Size(14, 14).TextColor(iconColor).Shrink(0)
		ui.Text(c, label).FontSize(typeBody).TextColor(textColor).SingleLine()
		if active {
			rot := float32(0)
			if !cur.desc {
				rot = 180
			}
			ui.Icon(c, atWeight(iconDown, symbolMedium)).Size(10, 10).TextColor(p.accentText).Rotate(rot).Shrink(0)
		}
	})
	return fluentMenuButton(c, b, p, a.sortMenu(key, fields))
}
