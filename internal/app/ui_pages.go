package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/local"
	"bitchord/internal/music"
	"bitchord/internal/player"
)

// homeTitle heads Home as the design's does: its name.
func (a *app) homeTitle(c *ui.Context) { a.pageTitle(c, a.builtinTitle("home"), nil) }

// homePage is what the source makes up itself, if it does; else what it played
// lately and its playlists; else, with nothing yet, a way to get started.
func (a *app) homePage(c *ui.Context) {
	lib := a.library
	if lib.home != nil && len(lib.home.Sections) > 0 {
		a.browseRows(c, lib.home, "", func(c *ui.Context, _ func()) { a.homeTitle(c) })
		return
	}
	loading := lib.homeLoading || !lib.started || lib.accountUnknown()
	// A source that makes up its own Home shows none of this one until it said
	// it has none: its playlists, loaded first, would show here, then make way.
	nothing := len(lib.recent) == 0 && len(lib.mine) == 0 && len(lib.saved) == 0 || lib.can("home") && loading
	if nothing && !loading {
		if lib.homeErr != "" {
			a.centered(c, lib.homeErr, func() { a.loadHome(lib) })
			return
		}
		a.emptyHome(c)
		return
	}
	top, bottom := a.insets(c)
	g := a.gutter(c)
	a.pageRoot(c).Children(func() {
		// The skeleton and what takes its place are of a key: the one
		// enters as the other goes.
		key := "home"
		if nothing {
			key = "home-skeleton"
		}
		ui.Scroll(c.Key(key)).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageTopGap, 0, bottom+pageFootGap, 0).ScrollbarInsets(top, 0, bottom, 0).
			Transition(entrance(24)).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			ui.Box(c).PaddingX(g).Children(func() { a.homeTitle(c) })
			if nothing {
				a.homeSkeleton(c, a.pageShimmer(c))
				return
			}
			if len(lib.recent) > 0 {
				ui.Column(c).PaddingX(g).Children(func() { a.sectionTitle(c, T("Recently Played"), nil) })
				a.trackShelf(c, "recent", lib.recent[:min(len(lib.recent), 16)])
			}
			lists := append(append([]music.Playlist(nil), lib.mine...), lib.saved...)
			if len(lists) > 0 {
				ui.Column(c).PaddingX(g).Margin(cardRowGap, 0, 0, 0).Children(func() {
					if len(lib.recent) > 0 {
						a.separator(c)
					}
					a.sectionTitle(c, T("Playlists"), nil)
				})
				a.shelf(c, "playlists", len(lists), false, func(c *ui.Context, i int) {
					a.playlistCard(c.Key(lists[i].ID), &lists[i])
				})
			}
		})
	})
}

// pickFolders asks the listener for folders with a native dialog, on a
// goroutine, for it blocks; tests replace it.
var pickFolders = func(a *app, got func([]string)) {
	go func() {
		paths, err := mygoOpenFolders(a)
		if err == nil && len(paths) > 0 {
			a.post(func() { got(paths) })
		}
	}()
}

// addMusicFolder asks for folders of music and starts looking through them.
func (a *app) addMusicFolder() {
	pickFolders(a, func(paths []string) {
		if a.local != nil {
			a.local.AddFolders(paths...)
		}
	})
}

// emptyHome invites the listener to do what gets the source going, in a card
// in the middle of the page (EmptyStateLockup).
func (a *app) emptyHome(c *ui.Context) {
	lib := a.library
	top, bottom := a.insets(c)
	icon := iconNote
	if lib.id == local.ID {
		icon = iconFolder
	}
	a.pageRoot(c).Children(func() {
		ui.Column(c.Key("empty-home")).Grow(1).Padding(top, 40, bottom, 40).Center().Children(func() {
			switch {
			case lib.id == local.ID && a.local != nil && a.local.Scanning():
				a.emptyState(c, icon, T("Looking for music…"), T("Songs will show here as they're found."), nil)
			case lib.id == local.ID:
				title, sub := T("Add a music folder"), T("Choose where your music lives, and it will all be here: MP3, FLAC, Ogg, WAV and M4A files, with their tags, covers and lyrics.")
				if a.local != nil && len(a.local.Folders()) > 0 {
					title, sub = T("No music found"), T("There are no music files in the folders you chose. Try another.")
				}
				a.emptyState(c, icon, title, sub, func() {
					if a.emptyAction(c.Key("add-folder"), T("Add a Music Folder")).Clicked() {
						a.addMusicFolder()
					}
				})
			case lib.signedOut():
				a.emptyState(c, iconUser, Tf("Sign in to %s", lib.name()), "", func() {
					if a.emptyAction(c.Key("sign-in"), T("Sign In")).Clicked() {
						a.promptSignIn(lib)
					}
				})
			default:
				sub := ""
				if a.can("search") {
					sub = T("Search for something to play.")
				}
				a.emptyState(c, icon, T("Nothing here yet"), sub, nil)
			}
		})
	})
}

// playlistCard is a playlist's lockup: its cover over its name and who made
// it, which opens its page, and plays it from its Play button.
func (a *app) playlistCard(c *ui.Context, pl *music.Playlist) {
	lib := a.library
	id := pl.ID
	l := lockup{name: pl.Name, sub: playlistLine(pl), cover: pl.ImageURL, icon: iconPlaylist, play: func() { a.loadPlaylist(lib, id, true) }}
	if menu := a.playlistLockupMenu(pl); menu != nil {
		l.menu = menu
	}
	if a.lockupCard(c, l) {
		a.open(route{page: pagePlaylist, id: id})
	}
}

// playlistLockupMenu is the menu of a playlist's … button: saving it to the
// library, or letting it go, and renaming and deleting one of the
// listener's own. It's nil with none of these.
func (a *app) playlistLockupMenu(pl *music.Playlist) func(m *ui.Menu) {
	savable := a.savable(pl)
	mine := a.editable(pl.ID)
	edits := mine != nil && (a.can("renamePlaylist") || a.can("deletePlaylist"))
	if !savable && !edits {
		return nil
	}
	pl2 := *pl
	return func(m *ui.Menu) {
		if savable {
			label := TC("Save", "library")
			if a.isSaved(&pl2) {
				label = T("Saved")
			}
			if m.Item(label).Chosen() {
				a.toggleSaved(pl2)
			}
		}
		if edits {
			if savable {
				m.Separator()
			}
			a.playlistMenu(m, mine)
		}
	}
}

// playlistLine is what a playlist's card says under its name: how many songs
// it has and who made it, as strangers' playlists are told apart by their
// makers.
func playlistLine(pl *music.Playlist) string {
	var meta []string
	if pl.TrackCount > 0 {
		meta = append(meta, i18n.Songs(pl.TrackCount))
	}
	if pl.Owner != "" {
		meta = append(meta, pl.Owner)
	}
	return strings.Join(meta, " · ")
}

// coverCard is a lockup of a show, a station or a link: its cover over its
// name and a line under that, an icon where there's no cover, as a source
// needn't have one. The button on the cover, if there's something for it
// to call, calls play; it reports whether the rest was clicked.
func (a *app) coverCardWith(c *ui.Context, name, cover string, icon *ui.SVG, sub string, play func()) bool {
	return a.lockupCard(c, lockup{name: name, sub: sub, cover: cover, icon: icon, play: play})
}

// coverFill fills its parent with a cover, its corners rounded by radius.
// The cover rounds itself rather than its parent clipping it: a clip moved
// by a transform, as a card lifting under the pointer, is drawn on the CPU.
func (a *app) coverFill(c *ui.Context, url string, px int, radius float32) {
	bmp := bitmap(a.art.get(sized(url, px), false))
	box := ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radius)
	in := artIn(box, bmp)
	if in < 1 {
		box.Background(a.pal.hover)
	}
	box.Children(func() { artImage(c, bmp, radius, in) })
}

func (a *app) playlistPage(c *ui.Context) {
	id := a.route.id
	pl := a.playlists[id]
	if pl == nil {
		if !a.loadingPl[id] {
			a.centered(c, a.plErr[id], func() { a.loadPlaylist(a.library, id, false) })
			return
		}
		s := a.pageShimmer(c)
		a.trackSkeleton(c, s, true, func(c *ui.Context) { a.detailHeaderSkeleton(c, s, false) })
		return
	}
	key := sortKey{route: a.route}
	curSort := a.sortFor(a.route, "")
	tracks := sortedTracks(pl.Tracks, curSort)
	a.listTracks(c, trackListOpts{
		tracks:   tracks,
		covers:   true,
		headings: true,
		sortKey:  &key,
		header:   func(c *ui.Context) { a.playlistHeader(c, pl, tracks, curSort, &key) },
	})
}

// playlistHeader heads a playlist's page: its cover, its name, who made it,
// and its buttons, with Save if it isn't the listener's, and the menu of
// one that is.
func (a *app) playlistHeader(c *ui.Context, pl *music.Playlist, tracks []music.Track, curSort sortSpec, key *sortKey) {
	d := detail{
		art:         a.coverArt(pl.ImageURL),
		kind:        T("Playlist"),
		title:       pl.Name,
		meta:        i18n.Songs(len(tracks)),
		about:       strings.ReplaceAll(strings.TrimSpace(pl.Description), "\n", " "),
		tracks:      tracks,
		jumpTargets: trackLetterTargets(tracks, curSort, 1),
		sortKey:     key,
		sortFields:  trackSortFields(tracks, true),
		link:        pl.URL,
	}
	if pl.Owner != "" {
		owner := pl.Owner
		d.by = func(c *ui.Context) { ui.Text(c, owner) }
	}
	if a.savable(pl) {
		d.buttons = func() {
			icon, label := iconPlus, TC("Save", "library")
			if a.isSaved(pl) {
				icon, label = iconCheck, T("Saved")
			}
			if a.glyphButton(c.Key("save"), icon, label).Clicked() {
				a.toggleSaved(*pl)
			}
		}
	}
	if mine := a.editable(pl.ID); mine != nil && (a.can("renamePlaylist") || a.can("deletePlaylist")) {
		d.menu = func(m *ui.Menu) { a.playlistMenu(m, mine) }
	}
	a.detailHeader(c, d)
}

// likedArt is the artwork of the liked songs: a heart on a gradient.
func likedArt(c *ui.Context, size float32) {
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(detailArtRadius).Center().TextColor(white).
		LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, From: ui.Oklch(0.72, 0.17, 10), To: ui.Oklch(0.58, 0.22, 350)}).
		Children(func() { ui.Icon(c, iconHeartFill).Size(size*0.4, size*0.4) })
}

// likedPage lists the songs the listener likes, loaded a page at a time.
func (a *app) likedPage(c *ui.Context) {
	lib := a.library
	key := sortKey{route: a.route}
	curSort := a.sortFor(a.route, "")
	tracks := sortedTracks(lib.likedList, curSort)
	header := func(c *ui.Context) {
		d := detail{
			art:         likedArt,
			kind:        T("Playlist"),
			title:       a.builtinTitle("liked"),
			tracks:      tracks,
			jumpTargets: trackLetterTargets(tracks, curSort, 1),
			sortKey:     &key,
			sortFields:  trackSortFields(tracks, true),
		}
		if lib.likedPaged.loaded {
			d.meta = i18n.Songs(len(tracks))
		}
		a.detailHeader(c, d)
	}
	if !lib.likedPaged.loaded {
		if lib.likedPaged.err != "" {
			a.centered(c, lib.likedPaged.err, func() { a.loadLikedPage(lib) })
			return
		}
		a.trackSkeleton(c, a.pageShimmer(c), true, header)
		return
	}
	a.listTracks(c, trackListOpts{
		tracks:   tracks,
		covers:   true,
		headings: true,
		sortKey:  &key,
		header:   header,
		footer: []func(c *ui.Context){func(c *ui.Context) {
			a.pageFoot(c, &lib.likedPaged, func() { a.loadLikedPage(lib) })
			if len(lib.likedList) == 0 {
				a.empty(c, T("Songs you like will show here"))
			}
		}},
	})
}

// loadLikedPage loads the next page of the songs the listener likes.
func (a *app) loadLikedPage(lib *library) {
	if lib.likedPaged.loading {
		return
	}
	lib.likedPaged.loading, lib.likedPaged.err = true, ""
	offset := len(lib.likedList)
	if offset == 0 {
		lib.likedAt = time.Now()
	}
	go func() {
		page, err := answered(lib.src.Liked(offset))
		a.post(func() {
			lib.likedPaged.loading = false
			if err != nil {
				lib.likedPaged.err = a.problem(lib, err, T("Couldn't load your liked songs"))
				return
			}
			lib.likedList = append(lib.likedList, page.Tracks...)
			lib.likedPaged.loaded, lib.likedPaged.more = true, page.More && len(page.Tracks) > 0
			if lib.liked == nil {
				lib.liked = map[string]bool{}
			}
			for i := range page.Tracks {
				lib.liked[page.Tracks[i].ID] = true
			}
		})
	}()
}

// freshenLiked asks for the first page of the liked songs anew, a while after
// it was: it takes the place of what's listed, which shows until it comes.
// Songs listed before and not now are asked about again as their hearts show.
func (a *app) freshenLiked(lib *library) {
	if lib.likedFresh || lib.likedPaged.loading || time.Since(lib.likedAt) <= listsFresh {
		return
	}
	lib.likedFresh, lib.likedAt = true, time.Now()
	was := lib.likedList
	who := lib.listener()
	go func() {
		page, err := answered(lib.src.Liked(0))
		a.post(func() {
			lib.likedFresh = false
			// Liked or not in the app meanwhile, or more of it loaded, or
			// forgotten: what's there is newer than what was asked for.
			if err != nil || !sameList(lib.likedList, was) || lib.likedPaged.loading || lib.listener() != who {
				return
			}
			lib.likedList = page.Tracks
			lib.likedPaged.more = page.More && len(page.Tracks) > 0
			if lib.liked == nil {
				lib.liked = map[string]bool{}
			}
			now := make(map[string]bool, len(page.Tracks))
			for i := range page.Tracks {
				now[page.Tracks[i].ID] = true
				lib.liked[page.Tracks[i].ID] = true
			}
			for i := range was {
				if !now[was[i].ID] {
					delete(lib.liked, was[i].ID)
				}
			}
		})
	}()
}

// sameTrack reports whether two tracks are one: IDs are their source's.
func sameTrack(x, y *music.Track) bool {
	return x != nil && y != nil && x.ID == y.ID && x.Source == y.Source
}

// nowPlayingBars dance in the row of the track playing.
func (a *app) nowPlayingBars(c *ui.Context) { a.nowPlayingBarsIn(c, a.pal.accent) }

// nowPlayingBarsIn is nowPlayingBars in color.
func (a *app) nowPlayingBarsIn(c *ui.Context, color ui.Color) {
	ui.Box(c).Size(16, 14).Draw(func(p *ui.Painter, r ui.Rect) {
		lv, live := a.pl.Levels()
		a.rowBars.step(p.Now(), lv, live)
		drawBars(p, r, &a.rowBars, 4, color, 2.5)
		if live || a.rowBars.group(0, player.Bands) > 0.01 {
			p.AnimationFrame()
		}
	})
}

// sized names a cover by the size it shows at: the cache keeps it no bigger.
func sized(url string, px int) string {
	if url == "" {
		return ""
	}
	return fmt.Sprintf("%s#%d", url, px)
}
