package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/music"
)

// searchKinds are the kinds a search of the source's catalog looks for, each
// a shelf of its results, with what the source has to have for the kind's
// results to go anywhere.
var searchKinds = []struct {
	kind  music.SearchKind
	needs string
}{
	{music.SearchTracks, ""},
	{music.SearchArtists, "artist"},
	{music.SearchAlbums, "album"},
	{music.SearchPlaylists, "playlist"},
}

// The scopes of a search, as the design's SearchPageSelector has them: a
// route's kind left empty searches the source's catalog for every kind, one
// shelf each, and searchLibrary looks through what the listener keeps. A
// route of one kind is the page of all a catalog search found of it, which
// its shelf's title opens. The design's Store has no counterpart.
const searchLibrary music.SearchKind = "library"

// searchKindsOf are the kinds of searchKinds lib's results of go anywhere.
func searchKindsOf(lib *library) []music.SearchKind {
	var kinds []music.SearchKind
	for _, k := range searchKinds {
		if k.needs == "" || lib.can(k.needs) {
			kinds = append(kinds, k.kind)
		}
	}
	return kinds
}

// canSearchLibrary reports whether lib keeps anything of the listener's for
// the Library scope to look through.
func canSearchLibrary(lib *library) bool {
	return lib.can("liked") || lib.can("playlists") || lib.can("savedAlbums")
}

// searchData is what a search found, as far as its pages have loaded.
type searchData struct {
	res  music.SearchResult
	page paged
}

// search searches for q, of the kind last searched for.
func (a *app) search(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	// The scope searched last, its kind's page leading back to the catalog.
	var kind music.SearchKind
	if a.searched.kind == searchLibrary {
		kind = searchLibrary
	}
	a.searchFor(route{page: pageSearch, src: a.id, query: q, kind: kind})
}

// searchFor opens the page of a search. Searched for again, it loads anew.
func (a *app) searchFor(r route) {
	a.dismissSuggestions()
	if r == a.route {
		a.nowPlaying = false
		a.loadSearch(r, true)
		return
	}
	a.open(r)
}

// loadSearch loads the first page of a search, unless it has, or again: of
// each kind, for the catalog; for the library, the first of the liked songs
// and saved albums it looks through, unless they have.
func (a *app) loadSearch(r route, again bool) {
	lib := a.libOf(r.src)
	if lib == nil {
		return
	}
	switch r.kind {
	case "":
		for _, k := range searchKindsOf(lib) {
			kr := r
			kr.kind = k
			a.loadSearch(kr, again)
		}
		return
	case searchLibrary:
		if lib.can("liked") && !lib.likedPaged.loaded && !lib.likedPaged.loading {
			a.loadLikedPage(lib)
		}
		if lib.can("savedAlbums") && !lib.savedAlbumsPaged.loaded && !lib.savedAlbumsPaged.loading {
			a.loadSavedAlbums(lib)
		}
		return
	}
	if lib.searches[r] != nil && !again {
		return
	}
	d := &searchData{}
	lib.searches[r] = d
	a.moreResults(lib, r, d)
}

// moreResults loads the next page of a search. A search done again has
// new data, so the last one's pages land where nothing shows them.
func (a *app) moreResults(lib *library, r route, d *searchData) {
	if d.page.loading {
		return
	}
	d.page.loading, d.page.err = true, ""
	offset := d.res.Len()
	go func() {
		res, err := answered(lib.src.Search(r.query, r.kind, offset))
		a.post(func() {
			d.page.loading = false
			if err != nil {
				d.page.err = a.problem(lib, err, T("The search failed"))
				return
			}
			d.res.Tracks = append(d.res.Tracks, res.Tracks...)
			d.res.Albums = append(d.res.Albums, res.Albums...)
			d.res.Artists = append(d.res.Artists, res.Artists...)
			d.res.Playlists = append(d.res.Playlists, res.Playlists...)
			// A server can claim more while sending none.
			d.page.loaded, d.page.more = true, res.More && res.Len() > 0
		})
	}()
}

func (a *app) searchPage(c *ui.Context) {
	r := a.route
	lib := a.library
	switch r.kind {
	case "":
		a.searchCatalogPage(c, lib, r)
		return
	case searchLibrary:
		a.searchLibraryPage(c, lib, r)
		return
	}
	d := lib.searches[r]
	if d == nil {
		a.loadSearch(r, false)
		d = lib.searches[r]
	}
	more := func() { a.moreResults(lib, r, d) }
	top, bottom := a.insets(c)
	g := a.gutter(c)
	// The list starts under the header bar, which holds under the transport
	// bar.
	inset := top + searchBarHeight
	status := ""
	if d.page.loaded && r.kind == music.SearchTracks {
		status = i18n.Songs(len(d.res.Tracks))
	}
	key := sortKey{route: r}
	curSort := a.sortFor(r, "")
	var sortFields []sortField
	var jumpTargets map[string]int
	var jumpFn func(int)
	var tracks []music.Track
	var albums []music.Album
	var artists []music.Artist
	var playlists []music.Playlist
	switch r.kind {
	case music.SearchTracks:
		tracks = sortedTracks(d.res.Tracks, curSort)
		if len(tracks) > 1 {
			sortFields = trackSortFields(tracks, true)
			jumpTargets = trackLetterTargets(tracks, curSort, 1)
			jumpFn = a.scrollToListRow
		}
	case music.SearchAlbums:
		albums = sortedAlbums(d.res.Albums, curSort)
		if len(albums) > 1 {
			sortFields = []sortField{sortTitle, sortArtist, sortReleased}
			jumpTargets = buildLetterTargets(len(albums), func(i int) string {
				if curSort.by == sortArtist {
					return artistNames(albums[i].Artists)
				}
				return albums[i].Name
			}, func(i int) int { return i })
			jumpFn = func(i int) { a.scrollToGridRow(c, i, false) }
		}
	case music.SearchArtists:
		artists = sortedArtists(d.res.Artists, curSort)
		if len(artists) > 1 {
			sortFields = []sortField{sortTitle}
			jumpTargets = buildLetterTargets(len(artists), func(i int) string { return artists[i].Name }, func(i int) int { return i })
			jumpFn = func(i int) { a.scrollToGridRow(c, i, true) }
		}
	case music.SearchPlaylists:
		playlists = sortedPlaylists(d.res.Playlists, curSort)
		if len(playlists) > 1 {
			sortFields = []sortField{sortTitle, sortTrackCount}
			jumpTargets = buildLetterTargets(len(playlists), func(i int) string { return playlists[i].Name }, func(i int) int { return i })
			jumpFn = func(i int) { a.scrollToGridRow(c, i, false) }
		}
	}
	var sortControl func(c *ui.Context)
	if len(sortFields) > 0 || len(jumpTargets) > 0 {
		sortControl = func(c *ui.Context) {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if len(jumpTargets) > 0 {
					a.jumpPill(c.Key("jump"), jumpTargets, jumpFn)
				}
				if len(sortFields) > 0 {
					a.sortPill(c.Key("sort"), key, sortFields)
				}
			})
		}
	}
	bar := func(c *ui.Context) { a.searchBar(c, status, sortControl) }
	if r.kind == music.SearchTracks {
		if !d.page.loaded && d.page.loading {
			a.trackSkeletonWith(c, a.pageShimmer(c), true, func(c *ui.Context) { ui.Box(c).Height(searchBarHeight) }, bar)
		} else {
			a.listTracks(c, trackListOpts{tracks: tracks, covers: true, headings: true, sortKey: &key, header: func(c *ui.Context) {
				ui.Box(c).Height(searchBarHeight)
				if curSort.by == sortDefault && len(d.res.Tracks) > 0 {
					a.topResult(c, d.res.Tracks)
				}
			}, footer: []func(c *ui.Context){func(c *ui.Context) {
				a.pageFoot(c, &d.page, more)
				a.searchEmpty(c, d)
			}}, overlay: bar})
		}
		return
	}
	a.pageRoot(c).Children(func() {
		ui.Scroll(c.Key("results")).TrackScroll(&a.pageScroll).Grow(1).Padding(inset+pageTopGap, g, bottom+pageFootGap, g).ScrollbarInsets(top, 0, bottom, 0).
			Transition(entrance(24)).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			switch r.kind {
			case music.SearchArtists:
				a.lockupGrid(c, len(artists), true, func(c *ui.Context, i int) {
					a.artistCard(c.Key(artists[i].ID), &artists[i])
				})
			case music.SearchAlbums:
				a.albumGrid(c, albums)
			case music.SearchPlaylists:
				a.lockupGrid(c, len(playlists), false, func(c *ui.Context, i int) {
					a.playlistCard(c.Key(playlists[i].ID), &playlists[i])
				})
			}
			if !d.page.loaded && d.page.loading {
				a.lockupsSkeleton(c, a.pageShimmer(c), lockupsAcross(windowWidth(c), false), false)
				return
			}
			a.pageFoot(c, &d.page, more)
			a.searchEmpty(c, d)
		})
		bar(c)
	})
}

// found is what a search found, of every kind, for its shelves.
type found struct {
	tracks    []music.Track
	artists   []music.Artist
	albums    []music.Album
	playlists []music.Playlist
}

func (f *found) len() int {
	return len(f.tracks) + len(f.artists) + len(f.albums) + len(f.playlists)
}

// searchCatalogPage shows what a search of the source's catalog found, as
// the design's search content page does: the song found first, then a
// shelf of each kind, as they come, its title opening all of the kind.
func (a *app) searchCatalogPage(c *ui.Context, lib *library, r route) {
	var f found
	waiting := true
	var failed []func(c *ui.Context)
	for _, k := range searchKindsOf(lib) {
		kr := r
		kr.kind = k
		d := lib.searches[kr]
		if d == nil {
			a.loadSearch(kr, false)
			d = lib.searches[kr]
		}
		if d.page.loaded || !d.page.loading {
			waiting = false
		}
		f.tracks = append(f.tracks, d.res.Tracks...)
		f.artists = append(f.artists, d.res.Artists...)
		f.albums = append(f.albums, d.res.Albums...)
		f.playlists = append(f.playlists, d.res.Playlists...)
		if d.page.err != "" {
			// Its foot, to try again, without what loads more of it here.
			pg := d.page
			pg.more = false
			failed = append(failed, func(c *ui.Context) {
				a.pageFoot(c.Key(string(k)), &pg, func() { a.moreResults(lib, kr, d) })
			})
		}
	}
	more := func(k music.SearchKind) func() {
		kr := r
		kr.kind = k
		return func() { a.open(kr) }
	}
	a.searchShelves(c, "", f, true, waiting, more, func(c *ui.Context) {
		for _, foot := range failed {
			foot(c)
		}
		if !waiting && len(failed) == 0 && f.len() == 0 {
			a.emptyState(c, iconSearch, T("Nothing found"), "", nil)
		}
	})
}

// searchLibraryPage shows what of the listener's matches a search: the
// songs they like, their playlists and the albums they saved, as far as
// these have loaded, the rest loading as the page's foot comes into view.
func (a *app) searchLibraryPage(c *ui.Context, lib *library, r route) {
	a.loadSearch(r, false)
	q := strings.ToLower(strings.TrimSpace(r.query))
	var f found
	for _, tr := range lib.likedList {
		if trackMatches(&tr, q) {
			f.tracks = append(f.tracks, tr)
		}
	}
	for _, list := range [][]music.Playlist{lib.mine, lib.saved} {
		for _, pl := range list {
			if matches(q, pl.Name, pl.Owner) {
				f.playlists = append(f.playlists, pl)
			}
		}
	}
	for _, al := range lib.savedAlbums {
		if matches(q, al.Name, artistNames(al.Artists)) {
			f.albums = append(f.albums, al)
		}
	}
	waiting := lib.can("liked") && !lib.likedPaged.loaded && lib.likedPaged.loading
	status := ""
	if !waiting {
		status = i18n.Songs(len(f.tracks))
	}
	a.searchShelves(c, status, f, false, waiting, nil, func(c *ui.Context) {
		if lib.can("liked") {
			ui.Box(c.Key("liked")).Children(func() { a.pageFoot(c, &lib.likedPaged, func() { a.loadLikedPage(lib) }) })
		}
		if lib.can("savedAlbums") {
			ui.Box(c.Key("albums")).Children(func() { a.pageFoot(c, &lib.savedAlbumsPaged, func() { a.loadSavedAlbums(lib) }) })
		}
		loading := lib.likedPaged.loading || lib.likedPaged.more || lib.savedAlbumsPaged.loading || lib.savedAlbumsPaged.more
		if !loading && f.len() == 0 {
			a.emptyState(c, iconSearch, T("Nothing found"), "", nil)
		}
	})
}

// matches reports whether any of texts holds q, which is in lower case.
func matches(q string, texts ...string) bool {
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}

// trackMatches reports whether a song's title, artists or album holds q,
// which is in lower case.
func trackMatches(tr *music.Track, q string) bool {
	return matches(q, tr.Name, tr.ArtistNames(), tr.Album.Name)
}

// searchShelves lays out what a search found under its bar, as the
// design's content page of a scope does: with top, the song found first
// (TopSearchLockup); then the songs, the artists, the albums and the
// playlists found, each a section of its own with a shelf, its title
// opening the page of more of the kind if more is set; then foot. While
// waiting, lockups in outline stand in for them.
func (a *app) searchShelves(c *ui.Context, status string, f found, top, waiting bool, more func(music.SearchKind) func(), foot func(c *ui.Context)) {
	insetTop, bottom := a.insets(c)
	g := a.gutter(c)
	a.pageRoot(c).Children(func() {
		ui.Scroll(c.Key("results")).TrackScroll(&a.pageScroll).Grow(1).Padding(insetTop+searchBarHeight+pageTopGap, 0, bottom+pageFootGap, 0).
			ScrollbarInsets(insetTop, 0, bottom, 0).Transition(entrance(24)).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			if waiting {
				ui.Column(c).PaddingX(g).Children(func() {
					a.lockupsSkeleton(c, a.pageShimmer(c), lockupsAcross(windowWidth(c), false), false)
				})
				return
			}
			if top && len(f.tracks) > 0 {
				ui.Column(c).PaddingX(g).Children(func() { a.topResult(c, f.tracks) })
			}
			sections := 0
			section := func(key string, k music.SearchKind, title string, fields []sortField, shelf func()) {
				var open func()
				if more != nil {
					open = more(k)
				}
				ui.Column(c.Key(key)).PaddingX(g).Children(func() {
					if sections > 0 {
						ui.Box(c).Height(cardRowGap)
						a.separator(c)
					}
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() { a.sectionTitle(c, title, open) })
						if len(fields) > 0 {
							a.sortPill(c.Key("sort-"+string(k)), sortKey{route: a.route, section: string(k)}, fields)
						}
					})
				})
				shelf()
				sections++
			}
			if len(f.tracks) > 0 {
				tracks := sortedTracks(f.tracks, a.sortFor(a.route, string(music.SearchTracks)))
				var fields []sortField
				if len(tracks) > 1 {
					fields = trackSortFields(tracks, true)
				}
				section("songs-title", music.SearchTracks, T("Songs"), fields, func() { a.trackShelf(c, "songs", tracks) })
			}
			if len(f.artists) > 0 {
				artists := sortedArtists(f.artists, a.sortFor(a.route, string(music.SearchArtists)))
				var fields []sortField
				if len(artists) > 1 {
					fields = []sortField{sortTitle}
				}
				section("artists-title", music.SearchArtists, T("Artists"), fields, func() {
					a.shelf(c, "artists", len(artists), true, func(c *ui.Context, i int) {
						a.artistCard(c.Key(artists[i].ID), &artists[i])
					})
				})
			}
			if len(f.albums) > 0 {
				albums := sortedAlbums(f.albums, a.sortFor(a.route, string(music.SearchAlbums)))
				var fields []sortField
				if len(albums) > 1 {
					fields = []sortField{sortTitle, sortArtist, sortReleased}
				}
				section("albums-title", music.SearchAlbums, T("Albums"), fields, func() {
					a.shelf(c, "albums", len(albums), false, func(c *ui.Context, i int) {
						a.albumCard(c.Key(albums[i].ID), &albums[i])
					})
				})
			}
			if len(f.playlists) > 0 {
				playlists := sortedPlaylists(f.playlists, a.sortFor(a.route, string(music.SearchPlaylists)))
				var fields []sortField
				if len(playlists) > 1 {
					fields = []sortField{sortTitle, sortTrackCount}
				}
				section("playlists-title", music.SearchPlaylists, T("Playlists"), fields, func() {
					a.shelf(c, "playlists", len(playlists), false, func(c *ui.Context, i int) {
						a.playlistCard(c.Key(playlists[i].ID), &playlists[i])
					})
				})
			}
			ui.Column(c.Key("foot")).PaddingX(g).Children(func() { foot(c) })
		})
		a.searchBar(c, status, nil)
	})
}

// searchBarHeight is the height of the bar over a search's results.
const searchBarHeight = 48

// searchEmpty says a search found nothing (EmptyStateLockup).
func (a *app) searchEmpty(c *ui.Context, d *searchData) {
	if !d.page.loaded || d.res.Len() > 0 {
		return
	}
	a.emptyState(c, iconSearch, T("Nothing found"), "", nil)
}

// searchBar is the bar over a search's results, as the design's
// SearchPageHeader: 48 tall under the transport bar, on acrylic, a line at
// its foot; padded 40 at its sides, what was searched for, with status after
// it, if set, in Body, and 40 from it at its end, the selector of the scopes
// (SearchPageSelector, segmented): the source's catalog, and the listener's
// library, as far as the source keeps one.
func (a *app) searchBar(c *ui.Context, status string, trailing func(c *ui.Context)) {
	p := a.pal
	r := a.route
	top, _ := a.insets(c)
	g := a.gutter(c)
	at := 0
	if r.kind == searchLibrary {
		at = 1
	}
	labels := []string{a.library.src.Info().Name}
	if canSearchLibrary(a.library) {
		labels = append(labels, T("Library"))
	}
	ui.Row(c.Key("search-bar")).Absolute().Top(top).Left(0).Right(0).Height(searchBarHeight).PaddingX(g).Gap(16).AlignItems(ui.Center).
		Material(paneAcrylic(p)).Border(1, p.design.separator).BorderWidth(0, 0, 1, 0).Children(func() {
		ui.RichText(c).FontSize(typeBody).LineHeight(16.0 / typeBody).SingleLine().Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, "“"+r.query+"”")
			if status != "" {
				ui.Text(c, " · "+status).TextColor(p.muted)
			}
		})
		if trailing != nil {
			trailing(c)
		}
		if len(labels) > 1 && segmented(c.Key("scope"), &at, labels...) {
			r.kind = ""
			if at == 1 {
				r.kind = searchLibrary
			}
			a.show(r)
		}
	})
}

// topResult is the song a search found first, as the design's
// TopSearchLockup shows it: on a card 118 tall of SectionAlternateBackground,
// its cover, 90 and 14 in, which plays it under the pointer, by what it is,
// its title in Title3 and its artists.
func (a *app) topResult(c *ui.Context, tracks []music.Track) {
	p := a.pal
	tr := &tracks[0]
	card := ui.ButtonBase(c.Key("top")).Row().Height(118).MaxWidth(480).Padding(0, 14, 0, 0).Radius(lockupRadius).AlignItems(ui.Center).
		FocusRing(false).Label(tr.Name).ContextMenu(a.songItems(tr, "")).Background(p.fluent.solidTertiary).Margin(0, 0, 16, 0)
	hovered := card.Hovered()
	card.Children(func() {
		art := ui.Box(c).Size(90, 90).Shrink(0).Margin(0, 14).Radius(radiusControl)
		art.Children(func() {
			a.coverFill(c, tr.Album.ImageURL, 240, radiusControl)
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radiusControl).Border(1, innerStroke(p)).PassThrough()
			if over := art.AnimateTo("hover", b2f(hovered), fluentNormal); over > 0.01 {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radiusControl).Center().Background(p.design.hoverUI).Opacity(over).
					TextColor(white).Children(func() { ui.Icon(c, iconPlay).Size(symbolSize(14), symbolSize(14)) })
			}
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			caption := T("Song")
			if tr.Plays > 0 {
				caption += " · " + i18n.Plays(tr.Plays)
			}
			ui.Text(c, caption).FontSize(typeCaption).LineHeight(15.0 / typeCaption).TextColor(p.muted).SingleLine()
			ui.Text(c, tr.Name).FontSize(typeTitle3).LineHeight(20.0 / typeTitle3).SingleLine().MinHeight(25)
			a.artistLinks(c, tr, p.muted, p.text, true).FontSize(typeCaption).LineHeight(15.0 / typeCaption).SingleLine().Shrink(1).MinWidth(0)
		})
	})
	if card.Clicked() && !tr.Unavailable {
		a.pl.PlayTrack(tracks, 0)
	}
}

// artistCard is an artist's lockup, their photo round over their name,
// opening their page.
func (a *app) artistCard(c *ui.Context, ar *music.Artist) {
	if a.lockupCard(c, lockup{name: ar.Name, cover: ar.ImageURL, icon: iconUser, round: true}) && a.can("artist") {
		a.open(route{page: pageArtist, id: ar.ID})
	}
}
