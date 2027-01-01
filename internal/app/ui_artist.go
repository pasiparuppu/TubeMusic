package app

import (
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// artistLinks shows a track's artists as its credits read, each a link to
// their page in color, brightening to hover under the pointer, and then,
// with album, a link to its album, as far as the source has these pages. An
// artist credited by name alone is plain text.
func (a *app) artistLinks(c *ui.Context, tr *music.Track, color, hover ui.Color, album ...bool) ui.Element {
	lib := a.trackLib(tr)
	return ui.RichText(c).TextColor(color).Children(func() {
		for i, ar := range tr.Artists {
			if i > 0 {
				ui.Text(c, ", ")
			}
			switch {
			case ar.ID != "" && lib.can("artist"):
				a.link(c.Key(i), ar.Name, color, hover, route{page: pageArtist, src: lib.id, id: ar.ID})
			default:
				ui.Text(c, ar.Name)
			}
		}
		if len(album) > 0 && album[0] && tr.Album.Name != "" {
			if len(tr.Artists) > 0 {
				ui.Text(c, " — ")
			}
			switch {
			case tr.Album.ID != "" && lib.can("album"):
				a.link(c.Key("album"), tr.Album.Name, color, hover, route{page: pageAlbum, src: lib.id, id: tr.Album.ID})
			default:
				ui.Text(c, tr.Album.Name)
			}
		}
	})
}

// link is text in a RichText that opens a page.
func (a *app) link(c *ui.Context, text string, color, hover ui.Color, r route) {
	link := ui.Link(c, text, "").TextColor(color)
	if link.Hovered() {
		link.TextColor(hover)
	}
	// Once built: a song's row is in a list, which a new page resets.
	link.OnClick(func() { a.openPage(r) })
}

// openPage opens a page in the main window, from wherever a link to it
// shows: over Now Playing, which closes, or the notch.
func (a *app) openPage(r route) {
	a.open(r)
	a.showMain()
	a.redraw()
}

// openArtist opens an artist's page in the main window.
func (a *app) openArtist(src, id string) { a.openPage(route{page: pageArtist, src: src, id: id}) }

// artistData is what the app has of an artist: who they are, with their songs
// and albums.
type artistData struct {
	page      *music.ArtistPage
	loading   bool
	err       string
	following bool // a follow or unfollow is on its way
}

func (a *app) loadArtist(lib *library, id string) {
	d := lib.artists[id]
	if d == nil {
		d = &artistData{}
		lib.artists[id] = d
	}
	if d.page != nil || d.loading {
		return
	}
	d.loading, d.err = true, ""
	go func() {
		ar, err := answered(lib.src.Artist(id))
		a.post(func() {
			d.loading = false
			if err != nil {
				d.err = a.problem(lib, err, T("Couldn't load this artist"))
				return
			}
			d.page = ar
		})
	}()
}

// toggleFollow follows an artist, or unfollows them, at once, going back if
// the source refuses. Signed out, it asks the listener to sign in.
func (a *app) toggleFollow(lib *library, d *artistData) {
	if d.page == nil || d.following {
		return
	}
	if lib.signedOut() {
		a.promptSignIn(lib)
		return
	}
	ar := &d.page.Artist
	follow := !ar.Following
	ar.Following, d.following = follow, true
	id := ar.ID
	go func() {
		err := lib.src.FollowArtist(id, follow)
		a.post(func() {
			d.following = false
			switch {
			case err != nil:
				ar.Following = !follow
				a.actionFailed(lib, err, T("That didn't work. Try again later."))
			case follow:
				a.toast = T("Following")
			default:
				a.toast = T("Unfollowed")
			}
		})
	}()
}

// artistPage shows who an artist is, in a band across the top of the page,
// over their songs, on a shelf, and their albums, on another, each a
// section of its own (ShelfSectionTemplate).
func (a *app) artistPage(c *ui.Context) {
	id := a.route.id
	lib := a.library
	d := a.artists[id]
	if d == nil {
		a.loadArtist(lib, id)
		d = a.artists[id]
	}
	if d.page == nil && !d.loading {
		a.centered(c, d.err, func() { a.loadArtist(lib, id) })
		return
	}
	top, bottom := a.insets(c)
	g := a.gutter(c)
	a.underTop, a.underBottom = true, true
	a.pageRoot(c).Children(func() {
		key := "artist"
		if d.page == nil {
			key = "artist-skeleton"
		}
		ui.Scroll(c.Key(key)).TrackScroll(&a.pageScroll).Grow(1).Padding(0, 0, bottom+pageFootGap, 0).ScrollbarInsets(top, 0, bottom, 0).
			Transition(entrance(24)).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			if d.page == nil {
				s := a.pageShimmer(c)
				a.artistBandSkeleton(c, s)
				ui.Column(c).PaddingX(g).Children(func() {
					ui.Box(c).Margin(15, 0).Children(func() { s.text(c, typeSectionTitle, 22.0/typeSectionTitle).Width(140) })
				})
				return
			}
			songsKey := sortKey{route: a.route, section: "songs"}
			albumsKey := sortKey{route: a.route, section: "albums"}
			songs := sortedTracks(d.page.Tracks, a.sortFor(a.route, "songs"))
			albums := sortedAlbums(d.page.Albums, a.sortFor(a.route, "albums"))
			a.artistBand(c, d, songs)
			if len(songs) > 0 {
				ui.Column(c).PaddingX(g).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() { a.sectionTitle(c, T("Songs"), nil) })
						if len(songs) > 1 {
							a.sortPill(c.Key("sort-songs"), songsKey, trackSortFields(songs, false))
						}
					})
				})
				a.trackShelf(c, "songs", songs)
			}
			if len(albums) > 0 {
				ui.Column(c).PaddingX(g).Margin(cardRowGap, 0, 0, 0).Children(func() {
					if len(songs) > 0 {
						a.separator(c)
					}
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() { a.sectionTitle(c, T("Albums"), nil) })
						if len(albums) > 1 {
							a.sortPill(c.Key("sort-albums"), albumsKey, []sortField{sortTitle, sortReleased})
						}
					})
				})
				a.shelf(c, "albums", len(albums), false, func(c *ui.Context, i int) {
					a.albumCard(c.Key(albums[i].ID), &albums[i])
				})
			}
			if len(songs) == 0 && len(albums) == 0 {
				a.empty(c, T("No albums"))
			}
		})
	})
}

// empty says a list has nothing in it.
func (a *app) empty(c *ui.Context, msg string) {
	ui.Text(c, msg).FontSize(typeBody).TextColor(a.pal.muted).Padding(40, 0).AlignSelf(ui.Center)
}

// artistPhotoSize is the width of an artist's round photo in their band.
const artistPhotoSize = 190

// artistBandHeight is the height of an artist's band below the transport
// bar, which it goes on under (ArtistDetailHeaderLockup's 386, less the
// bar's 64), and artistBandMin the least that of one with a wide picture
// takes, in a narrow window.
const (
	artistBandHeight = 322
	artistBandMin    = 160
)

// artistBand heads an artist's page as the design's
// ArtistDetailHeaderLockup does: across the page and up under the bar. With
// a wide picture of them (HasUberArtwork), it fills the band, 16:7, or 18:7
// in a window at least ViewPortSizeSmall wide, darkening toward its foot for
// what reads over it in white. Without (HasRegularArtwork), their photo,
// blurred, over the band's ground, the photo itself round in its middle.
// Along its foot, Play, their name, following them, and "…".
func (a *app) artistBand(c *ui.Context, d *artistData, songs []music.Track) {
	p := a.pal
	ar := &d.page.Artist
	lib := a.library
	top, _ := a.insets(c)
	g := a.gutter(c)
	uber := ar.Banner != ""
	height := top + artistBandHeight
	var banner *ui.Bitmap
	var blurred *ui.Bitmap
	if uber {
		aspect := float32(16.0 / 7)
		if windowWidth(c) >= viewPortMedium {
			aspect = 18.0 / 7
		}
		height = max(a.pageWidth(c)/aspect, top+artistBandMin)
		banner = bitmap(a.art.get(sized(ar.Banner, 1600), false))
	} else {
		blurred = backdrop(a.art.get(sized(ar.ImageURL, 600), true))
	}
	band := ui.Box(c.Key("band")).Height(height)
	in := artIn(band, blurred)
	// HasRegularArtwork: SolidBackgroundFillColorSecondary.
	ground := argb("#FFEEEEEE")
	if p.dark {
		ground = argb("#FF1C1C1C")
	}
	band.Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.Fill(r, ground, 0)
		if blurred != nil && in > 0 {
			pt.Clip(r, 0, func() {
				pt.ImageRegion(blurred, ui.Rect{W: 48, H: 48}, coverRect(r, 48, 48), ui.ImageOptions{Tint: white.Alpha(0.85 * in)})
			})
			// Toward its foot, the band goes to the page's color, which its
			// name reads over.
			pt.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
				stop(p.bg.Alpha(0.2), 0), stop(p.bg.Alpha(0.4), 0.55), stop(p.bg.Alpha(0.9), 1),
			}}, 0)
		}
	})
	fg := p.text
	if uber {
		fg = white
	}
	band.Children(func() {
		if uber {
			box := ui.Box(c.Key("banner")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough()
			bin := artIn(box, banner)
			box.Children(func() { artImage(c, banner, 0, bin) })
			// UberArtworkLegibilityBackground: 225 tall at the foot, from
			// nothing to 40% black.
			ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(min(225, height)).PassThrough().
				LinearGradient(ui.LinearGradient{Angle: 180, From: ui.RGB(0, 0, 0).Alpha(0), To: ui.RGB(0, 0, 0).Alpha(0.4)})
		} else {
			ui.Box(c).Grow(1).Padding(top, 0, 0, 0).Center().Children(func() {
				ui.Box(c).Size(artistPhotoSize, artistPhotoSize).Radius(artistPhotoSize/2).Center().Background(p.hover).
					Shadow(0, 12, 32, -8, p.cardShade).Children(func() {
					if ar.ImageURL == "" {
						ui.Icon(c, iconUser).Size(72, 72).TextColor(p.faint)
						return
					}
					a.coverFill(c, ar.ImageURL, 600, artistPhotoSize/2)
				})
			})
		}
		// Along its foot, 40 in and 24 up: Play, round, of the accent; 16
		// from it, their name in
		// LargeTitleEmph; following them (FavoriteButton,
		// MaterialSmallGlyphButtonStyle, 8 from its sides); and "…"
		// (MoreButton, of the same style).
		ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Padding(0, g, 24, g).AlignItems(ui.Center).Children(func() {
			if len(songs) > 0 {
				play := ui.ButtonBase(c.Key("play")).Size(pillHeight, pillHeight).Center().Radius(pillHeight / 2).FocusRing(false).Label(T("Play")).
					TextColor(white).Background(p.accent)
				play.Children(func() {
					ui.Icon(c, iconPlay).Size(symbolSize(14), symbolSize(14)).Margin(0, 0, 0, 2)
				})
				if play.Clicked() {
					a.playInOrder(songs)
				}
			}
			ui.Text(c, ar.Name).FontSize(typeLargeTitle).FontWeight(weightBold).LineHeight(32.0/typeLargeTitle).TextColor(fg).SingleLine().Grow(1).Shrink(1).MinWidth(0).Margin(0, 0, 0, 16)
			if a.can("followArtist") {
				icon, label := iconStar, T("Follow")
				if ar.Following {
					icon, label = iconStarFill, T("Following")
				}
				// RegularArtworkFavorited fills it with the accent, and
				// UberArtworkFavorited with white under a black glyph;
				// RegularArtworkNotFavorited has its glyph the accent's,
				// UberArtworkNotFavorited white.
				var fav ui.Element
				switch {
				case ar.Following:
					bg, glyph := p.accent, p.onAccent
					if uber {
						bg, glyph = white, ui.RGB(0, 0, 0)
					}
					fav = ui.ButtonBase(c.Key("follow")).Size(32, 32).Center().Radius(16).FocusRing(false).Label(label).
						Background(bg).TextColor(glyph).Children(func() {
						ui.Icon(c, icon).Size(symbolSize(14), symbolSize(14))
					})
				case uber:
					fav = a.materialButton(c.Key("follow"), icon, label)
				default:
					fav = a.materialButton(c.Key("follow"), icon, label).TextColor(p.accentText)
				}
				fav.Margin(0, 8)
				if fav.Clicked() {
					a.toggleFollow(lib, d)
				}
			}
			if menu := a.artistItems(lib, d, songs); menu != nil {
				// HasRegularArtwork has its glyph the accent's.
				more := a.materialButton(c.Key("more"), iconMore, T("More"))
				if !uber {
					more.TextColor(p.accentText)
				}
				more.Menu(menu)
			}
		})
	})
}

// artistItems is the menu of the "…" in an artist's band: shuffling their
// songs, following them or no longer, and sharing their page, as far as
// there are songs, the source follows artists and it gave a link; nil if
// none of it is.
func (a *app) artistItems(lib *library, d *artistData, songs []music.Track) func(m *ui.Menu) {
	ar := &d.page.Artist
	follow := lib.can("followArtist")
	if len(songs) < 2 && !follow && ar.URL == "" {
		return nil
	}
	return func(m *ui.Menu) {
		if len(songs) > 1 && m.Item(T("Shuffle")).Icon(menuIconOf(iconShuffle)).Chosen() {
			a.pl.PlayShuffled(songs)
		}
		if follow {
			label := T("Follow")
			if ar.Following {
				label = T("Unfollow")
			}
			if m.Item(label).Icon(menuIconOf(iconStar)).Chosen() {
				a.toggleFollow(lib, d)
			}
		}
		if ar.URL != "" {
			m.Submenu(T("Share"), a.shareItems(ar.URL)).Icon(menuIconOf(iconMenuShare))
		}
	}
}

// artistBandSkeleton is artistBand while the artist loads.
func (a *app) artistBandSkeleton(c *ui.Context, s shimmer) {
	top, _ := a.insets(c)
	g := a.gutter(c)
	ui.Box(c.Key("band")).Height(top + artistBandHeight).Children(func() {
		ui.Box(c).Grow(1).Padding(top, 0, 0, 0).Center().Children(func() {
			s.bone(c, artistPhotoSize/2).Size(artistPhotoSize, artistPhotoSize)
		})
		ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Padding(0, g, 24, g).Gap(16).AlignItems(ui.Center).Children(func() {
			s.bone(c, pillHeight/2).Size(pillHeight, pillHeight)
			s.text(c, typeLargeTitle, 32.0/typeLargeTitle).Width(220)
		})
	})
}
