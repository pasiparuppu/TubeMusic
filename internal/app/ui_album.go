package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/music"
)

// albumData is what the app has of an album.
type albumData struct {
	album   *music.AlbumPage
	loading bool
	saving  bool
	err     string
}

func (a *app) loadAlbum(lib *library, id string) {
	d := lib.albums[id]
	if d == nil {
		d = &albumData{}
		lib.albums[id] = d
	}
	if d.album != nil || d.loading {
		return
	}
	d.loading, d.err = true, ""
	go func() {
		al, err := answered(lib.src.Album(id))
		a.post(func() {
			d.loading = false
			if err != nil {
				d.err = a.problem(lib, err, T("Couldn't load this album"))
				return
			}
			d.album = al
			// A lockup's Play asked for it: it plays as it comes.
			if a.albumToPlay == id {
				a.albumToPlay = ""
				a.playInOrder(al.Tracks)
			}
		})
	}()
}

// playAlbum plays an album from its lockup: at once if it's loaded, else as
// it comes.
func (a *app) playAlbum(lib *library, id string) {
	a.loadAlbum(lib, id)
	if d := lib.albums[id]; d != nil && d.album != nil {
		a.albumToPlay = ""
		a.playInOrder(d.album.Tracks)
		return
	}
	a.albumToPlay = id
}

func (a *app) albumPage(c *ui.Context) {
	id := a.route.id
	lib := a.library
	d := a.albums[id]
	if d == nil {
		a.loadAlbum(lib, id)
		d = a.albums[id]
	}
	if d.album == nil {
		if !d.loading {
			a.centered(c, d.err, func() { a.loadAlbum(lib, id) })
			return
		}
		s := a.pageShimmer(c)
		a.trackSkeleton(c, s, false, func(c *ui.Context) { a.detailHeaderSkeleton(c, s, false) })
		return
	}
	key := sortKey{route: a.route}
	curSort := a.sortFor(a.route, "")
	tracks := sortedTracks(d.album.Tracks, curSort)
	a.listTracks(c, trackListOpts{
		tracks: tracks,
		by:     artistNames(d.album.Album.Artists),
		header: func(c *ui.Context) { a.albumHeader(c, d, tracks, curSort, &key) },
	})
}

// albumHeader heads an album's page: its cover, its name, its artists, each a
// link to their page, when it came out, and Save.
func (a *app) albumHeader(c *ui.Context, d *albumData, tracks []music.Track, curSort sortSpec, key *sortKey) {
	p := a.pal
	al := &d.album.Album
	var meta []string
	if al.Released != "" {
		meta = append(meta, al.Released)
	}
	meta = append(meta, i18n.Songs(len(tracks)))
	h := detail{
		art:         a.coverArt(al.ImageURL),
		kind:        T("Album"),
		title:       al.Name,
		meta:        strings.Join(meta, " · "),
		tracks:      tracks,
		jumpTargets: trackLetterTargets(tracks, curSort, 1),
		sortKey:     key,
		sortFields:  trackSortFields(tracks, false),
		link:        al.URL,
	}
	if len(al.Artists) > 0 {
		h.by = func(c *ui.Context) {
			for i, ar := range al.Artists {
				if i > 0 {
					ui.Text(c, ", ")
				}
				if ar.ID != "" && a.can("artist") {
					a.link(c.Key(i), ar.Name, p.accentText, p.accentText.Alpha(0.8), route{page: pageArtist, id: ar.ID})
				} else {
					ui.Text(c, ar.Name)
				}
			}
		}
	}
	if a.can("saveAlbum") {
		h.buttons = func() {
			icon, label := iconPlus, TC("Save", "library")
			if al.Saved {
				icon, label = iconCheck, T("Saved")
			}
			if a.glyphButton(c.Key("save"), icon, label).Clicked() {
				a.toggleAlbumSaved(a.library, d)
			}
		}
	}
	a.detailHeader(c, h)
}

// toggleAlbumSaved saves an album or lets it go, at once in the app and then
// with its source, going back if it refuses.
func (a *app) toggleAlbumSaved(lib *library, d *albumData) {
	if lib.signedOut() {
		a.promptSignIn(lib)
		return
	}
	if d.saving {
		return
	}
	al := &d.album.Album
	save := !al.Saved
	al.Saved, d.saving = save, true
	id := al.ID
	go func() {
		err := lib.src.SaveAlbum(id, save)
		a.post(func() {
			d.saving = false
			if err != nil {
				al.Saved = !save
				a.actionFailed(lib, err, T("That didn't work. Try again later."))
				return
			}
			// Their page lists it, or doesn't, once it loads anew.
			lib.savedAlbums, lib.savedAlbumsPaged = nil, paged{}
			if a.route.page == pageSavedAlbums && a.route.src == lib.id {
				a.loadSavedAlbums(lib)
			}
		})
	}()
}

// loadSavedAlbums loads the next page of the albums the listener saved.
func (a *app) loadSavedAlbums(lib *library) {
	if lib.savedAlbumsPaged.loading {
		return
	}
	lib.savedAlbumsPaged.loading, lib.savedAlbumsPaged.err = true, ""
	offset := len(lib.savedAlbums)
	go func() {
		page, err := answered(lib.src.SavedAlbums(offset))
		a.post(func() {
			lib.savedAlbumsPaged.loading = false
			if err != nil {
				lib.savedAlbumsPaged.err = a.problem(lib, err, T("Couldn't load your albums"))
				return
			}
			lib.savedAlbums = append(lib.savedAlbums, page.Albums...)
			lib.savedAlbumsPaged.loaded, lib.savedAlbumsPaged.more = true, page.More && len(page.Albums) > 0
		})
	}()
}

// savedAlbumsPage lists the albums the listener saved.
func (a *app) savedAlbumsPage(c *ui.Context) {
	lib := a.library
	key := sortKey{route: a.route}
	curSort := a.sortFor(a.route, "")
	albums := sortedAlbums(lib.savedAlbums, curSort)
	jumpTargets := buildLetterTargets(len(albums), func(i int) string {
		if curSort.by == sortArtist {
			return artistNames(albums[i].Artists)
		}
		return albums[i].Name
	}, func(i int) int { return i })
	var accessory func()
	if len(albums) > 1 {
		fields := []sortField{sortTitle, sortArtist, sortReleased}
		accessory = func() {
			if len(jumpTargets) > 0 {
				a.jumpPill(c.Key("jump"), jumpTargets, func(i int) { a.scrollToGridRow(c, i, false) })
			}
			a.sortPill(c.Key("sort"), key, fields)
		}
	}
	a.scrollPage(c, func() {
		a.pageTitle(c, a.builtinTitle("savedAlbums"), accessory)
		ui.Box(c).Margin(12, 0, 0, 0).Children(func() { a.albumGrid(c, albums) })
		a.pageFoot(c, &lib.savedAlbumsPaged, func() { a.loadSavedAlbums(lib) })
		if lib.savedAlbumsPaged.loaded && len(lib.savedAlbums) == 0 {
			a.empty(c, T("Albums you save will show here"))
		}
	})
}

// albumGrid shows albums as lockups, each opening its page.
func (a *app) albumGrid(c *ui.Context, albums []music.Album) {
	a.lockupGrid(c, len(albums), false, func(c *ui.Context, i int) {
		a.albumCard(c.Key(albums[i].ID), &albums[i])
	})
}

// artistNames joins the names of an album's artists.
func artistNames(artists []music.Artist) string {
	names := make([]string, len(artists))
	for i, ar := range artists {
		names[i] = ar.Name
	}
	return strings.Join(names, ", ")
}

// albumCard is an album's lockup: its cover over its name, and its artists
// and the year it came out. It opens the album's page, plays it from its
// Play button, and its … button goes to its artist.
func (a *app) albumCard(c *ui.Context, al *music.Album) {
	lib := a.library
	var meta []string
	if a.route.page != pageArtist && len(al.Artists) > 0 {
		meta = append(meta, artistNames(al.Artists))
	}
	if len(al.Released) >= 4 {
		meta = append(meta, al.Released[:4])
	}
	l := lockup{name: al.Name, sub: strings.Join(meta, " · "), cover: al.ImageURL, icon: iconAlbum}
	id := al.ID
	if a.can("album") {
		l.play = func() { a.playAlbum(lib, id) }
	}
	if len(al.Artists) > 0 && al.Artists[0].ID != "" && a.can("artist") && a.route.page != pageArtist {
		ar := al.Artists[0]
		l.menu = func(m *ui.Menu) {
			if m.Item(Tf("Go to Artist: %s", ar.Name)).Chosen() {
				a.open(route{page: pageArtist, id: ar.ID})
			}
		}
	}
	if a.lockupCard(c, l) && a.can("album") {
		a.open(route{page: pageAlbum, id: id})
	}
}
