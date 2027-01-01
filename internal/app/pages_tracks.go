package app

import (
	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/music"
)

// Pages of tracks, as the design lists an album's or a playlist's
// (TracklistSectionTemplate): a detail header, then a playlist's columns'
// headings over a line, then the tracks a row each, a line under each. A
// click chooses a row, a double click plays from it, as its Play button,
// over its number or its cover under the pointer, does at once.

// trackListOpts is what a page of tracks lists, and under what.
type trackListOpts struct {
	tracks []music.Track
	// covers lists the tracks as a playlist does
	// (TrackLockupMusicPlaylistTracklist): each its cover, then its
	// artists and its album in columns of their own, under headings.
	// Without, they're listed as an album's (TrackLockupAlbumTracklist):
	// numbered, its artists under its title where they aren't by.
	covers   bool
	headings bool                // the columns' headings, over a line
	sortKey  *sortKey            // when set, column headings click to sort
	by       string              // an album's artists, as artistNames joins them
	header   func(c *ui.Context) // above the headings, between the gutters
	footer   []func(c *ui.Context)
	// bleed is a header that lays itself out, from the page's top, under
	// the bar, and its sides: the artist's band.
	bleed func(c *ui.Context)
	// overlay goes over the list, as the bar over a search's songs.
	overlay func(c *ui.Context)
}

// trackRows lists tracks under a header, which scrolls with them: with
// covers, as a playlist does, under its columns' headings.
func (a *app) trackRows(c *ui.Context, tracks []music.Track, covers bool, header func(c *ui.Context), footer ...func(c *ui.Context)) {
	a.listTracks(c, trackListOpts{tracks: tracks, covers: covers, headings: covers, header: header, footer: footer})
}

// trackPick is the row of a page's tracks chosen: its track, by source and
// ID, kept with the page's root.
type trackPick struct{ src, id string }

func pickOf(tr *music.Track) trackPick { return trackPick{tr.Source, tr.ID} }

// listTracks lists o's tracks: a row each, built only as it scrolls into
// view, under the header and the columns' headings.
func (a *app) listTracks(c *ui.Context, o trackListOpts) {
	// A song's menu can take it out of the playlist it is listed in.
	var pid string
	if a.route.page == pagePlaylist {
		pid = a.route.id
	}
	top, bottom := a.insets(c)
	root := a.pageRoot(c)
	pick := ui.Local(root, "pick", func() trackPick { return trackPick{} })
	g := a.gutter(c)
	cols := a.trackCols(c, o.covers, tracksHavePlays(o.tracks), o.headings)
	cols.by = o.by
	// Rows out of view are not built, their marks with them: a list
	// scrolled away from its start or end has content under the bars.
	a.underTop, a.underBottom = true, true
	padTop := top + pageTopGap
	if o.bleed != nil {
		padTop = 0
	}
	rows := len(o.tracks) + 1 + len(o.footer)
	root.Children(func() {
		ui.List(c.Key("tracks"), &a.trackList, rows, func(i int) {
			if i == 0 {
				ui.Column(c).Children(func() {
					a.startMark(c)
					if o.bleed != nil {
						o.bleed(c)
					}
					ui.Column(c).PaddingX(g).Children(func() {
						if o.header != nil {
							o.header(c)
						}
						if o.headings && len(o.tracks) > 0 {
							a.trackHeadings(c, cols, o.sortKey)
						}
					})
				})
				return
			}
			if i == rows-1 {
				defer a.endMark(c)
			}
			if i > len(o.tracks) {
				ui.Box(c).PaddingX(g).Children(func() { o.footer[i-len(o.tracks)-1](c) })
				return
			}
			a.trackRowIn(c, o.tracks, i-1, cols, pid, pick)
		}).Grow(1).Padding(padTop, 0, bottom+pageFootGap, 0).ScrollbarInsets(top, 0, bottom, 0).Transition(entrance(24))
		if o.overlay != nil {
			o.overlay(c)
		}
	})
}

// trackCols is how a list's rows lay out: as a playlist's, with covers, and
// then which of a track's columns its row shows, its artists and its album
// each in their own on a page wide enough; plays says any track has a play
// count and there is room to show it; by is an album's artists.
type trackCols struct {
	covers, artist, album, plays, headings bool
	by                                     string
}

func (a *app) trackCols(c *ui.Context, covers, plays, headings bool) trackCols {
	w := a.contentWidth(c)
	return trackCols{
		covers:   covers,
		artist:   covers && w >= 600,
		album:    covers && w >= 820,
		plays:    plays && (!covers || w >= 520),
		headings: headings,
	}
}

// The widths of a row's columns, as TracklistGrid's and the album
// tracklist's: its favourite and its number 32, its plays 76, its length 60,
// its "…" 32. A row reaches 35 into the gutter before it, the favourite's
// column in it, and 10 into the one after.
const (
	trackFavW   = 32
	trackNumW   = 32
	trackPlaysW = 76
	trackTimeW  = 60
	trackMoreW  = 32
	trackLeadL  = 35
	trackLeadR  = 10
)

// trackRowPad is how far a page's rows are in from its sides.
func trackRowPad(g float32) (left, right float32) {
	return max(g-trackLeadL, 0), max(g-trackLeadR, 0)
}

// trackHeadings heads the columns of a playlist's tracks as
// ColumnSectionHeaderTemplate does: 32 tall, in CalloutEmph in the
// secondary color, from the favourite's column, then a line. When key is set,
// each column heading clicks to sort by that column.
func (a *app) trackHeadings(c *ui.Context, cols trackCols, key *sortKey) ui.Element {
	p := a.pal
	var cur sortSpec
	if key != nil {
		cur = a.sortFor(key.route, key.section)
	}
	head := func(text string, field sortField, justify ui.Align) ui.Element {
		if key == nil {
			el := ui.Text(c, text).FontSize(typeCaption).FontWeight(weightSemibold).LineHeight(15.0 / typeCaption).TextColor(p.muted).SingleLine()
			if justify != ui.Start {
				el.TextAlign(justify)
			}
			return el
		}
		active := cur.by == field
		b := ui.ButtonBase(c.Key(text)).Row().Height(24).Gap(4).AlignItems(ui.Center).Justify(justify).FocusRing(false).Label(text)
		fg := p.muted
		switch {
		case b.Pressed():
			fg = p.faint
		case active, b.Hovered():
			fg = p.text
		}
		b.Children(func() {
			ui.Text(c, text).FontSize(typeCaption).FontWeight(weightSemibold).LineHeight(15.0 / typeCaption).TextColor(fg).SingleLine()
			if active {
				rot := float32(0)
				if !cur.desc {
					rot = 180
				}
				ui.Icon(c, atWeight(iconDown, symbolMedium)).Size(10, 10).TextColor(p.accentText).Rotate(rot).Shrink(0)
			}
		})
		if b.Clicked() {
			a.toggleSortColumn(*key, field)
		}
		return b
	}
	return ui.Column(c.Key("headings")).Margin(0, -trackLeadR+2, 0, -trackFavW).Children(func() {
		ui.Row(c).Height(32).Padding(0, 10, 0, 0).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(trackFavW).Shrink(0)
			ui.Row(c).Grow(4).Basis(0).MinWidth(0).Margin(0, 12, 0, 0).AlignItems(ui.Center).Children(func() { head(T("Song"), sortTitle, ui.Start) })
			if cols.artist {
				ui.Row(c).Grow(3).Basis(0).MinWidth(0).AlignItems(ui.Center).Children(func() { head(T("Artist"), sortArtist, ui.Start) })
			}
			if cols.album {
				ui.Row(c).Grow(3).Basis(0).MinWidth(0).AlignItems(ui.Center).Children(func() { head(T("Album"), sortAlbum, ui.Start) })
			}
			if cols.plays {
				ui.Row(c).Width(trackPlaysW).Shrink(0).Margin(0, 12, 0, 0).AlignItems(ui.Center).Justify(ui.End).Children(func() { head(T("Plays"), sortPlays, ui.End) })
			}
			ui.Row(c).Width(trackTimeW).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() { head(T("Time"), sortDuration, ui.Center) })
			ui.Box(c).Width(trackMoreW).Shrink(0)
		})
		ui.Box(c).Height(1).Margin(0, 0, 0, trackFavW).Background(p.design.separator)
	})
}

// trackRowFill is what fills a row, as ListViewItem's are: nothing as it
// rests, SubtleFillColorSecondary under the pointer and chosen,
// SubtleFillColorTertiary as both, and as it's pressed.
func trackRowFill(p palette, hovered, pressed, chosen bool) ui.Color {
	f := p.fluent
	switch {
	case pressed, chosen && hovered:
		return f.subtleTertiary
	case hovered, chosen:
		return f.subtleSecondary
	}
	return ui.Transparent
}

// trackRow is trackRowIn of a list whose rows aren't chosen.
func (a *app) trackRow(c *ui.Context, tracks []music.Track, i int, cols trackCols, pid string) {
	a.trackRowIn(c, tracks, i, cols, pid, nil)
}

// trackRowIn is a row of the list tracks, its track i, as the design's
// TrackLockupAlbumTracklist, or, with cols.covers,
// TrackLockupMusicPlaylistTracklist: the favourite, under the pointer or
// once it is one; its number, which is Play under the pointer and bars as
// it plays, or its cover, which Play covers; its title, its artists and
// album, as cols has them; its length; its "…". A click chooses it, in
// pick, if set, and a double click plays the list from it.
func (a *app) trackRowIn(c *ui.Context, tracks []music.Track, i int, cols trackCols, pid string, pick *trackPick) {
	p := a.pal
	tr := &tracks[i]
	playing := sameTrack(a.pl.Current(), tr)
	chosen := pick != nil && *pick == pickOf(tr)
	h := float32(46)
	if cols.covers {
		h = 56
	}
	l, r := trackRowPad(a.gutter(c))
	play := func() {
		if !tr.Unavailable {
			a.pl.PlayTrack(tracks, i)
		}
	}
	ui.Box(c.Key(tr.ID)).Padding(0, r, 0, l).Children(func() {
		row := ui.ButtonBase(c).Height(h).Padding(0, 12, 0, trackLeadL-trackFavW).Radius(radiusControl).AlignItems(ui.Center).FocusRing(false).Label(tr.Name).
			ContextMenu(a.songItems(tr, pid))
		hovered := row.Hovered()
		row.Background(row.AnimateColor("bg", trackRowFill(p, hovered, row.Pressed(), chosen), fluentFast))
		if tr.Unavailable {
			// DimmedOrDisabled.
			row.Opacity(0.6)
		}
		row.Children(func() {
			if chosen {
				// The selection indicator, of the accent.
				ui.Box(c).Absolute().Left(0).Top((h-16)/2).Size(3, 16).Radius(1.5).Background(p.accent)
			}
			// The line under the row, from its title to its end.
			lineAt := float32(trackLeadL - trackFavW + trackFavW + trackNumW)
			if cols.covers {
				lineAt = trackLeadL - trackFavW + trackFavW + 48
			}
			ui.Box(c).Absolute().Left(lineAt).Right(0).Bottom(1).Height(1).Background(p.design.separator).PassThrough()
			ui.Box(c).Width(trackFavW).Shrink(0).Center().Children(func() {
				if hovered || a.isLiked(tr) {
					a.rowFavorite(c.Key("fav"), tr)
				} else {
					a.wantLike(tr)
				}
			})
			if cols.covers {
				a.trackTitleCovered(c, tr, cols, hovered, playing, play)
			} else {
				a.trackTitleNumbered(c, tr, i, cols, hovered, playing, play)
			}
			if cols.artist {
				a.artistLinks(c, tr, p.muted, p.text).FontSize(typeBody).SingleLine().Grow(3).Basis(0).MinWidth(0)
			}
			if cols.album {
				ui.RichText(c).Grow(3).Basis(0).MinWidth(0).FontSize(typeBody).TextColor(p.muted).SingleLine().Children(func() {
					if tr.Album.ID == "" || !a.trackLib(tr).can("album") {
						ui.Text(c, tr.Album.Name)
					} else {
						a.link(c.Key("album"), tr.Album.Name, p.muted, p.text, route{page: pageAlbum, src: tr.Source, id: tr.Album.ID})
					}
				})
			}
			if cols.plays {
				if cols.headings {
					s := ""
					if tr.Plays > 0 {
						s = i18n.ShortCount(tr.Plays)
					}
					ui.Text(c, s).FontSize(typeBody).FontFeatures("tnum").TextColor(p.muted).Width(trackPlaysW).Shrink(0).Margin(0, 12, 0, 0).TextAlign(ui.End).SingleLine()
				} else if tr.Plays > 0 {
					ui.Text(c, i18n.Plays(tr.Plays)).FontSize(typeBody).FontFeatures("tnum").TextColor(p.muted).Shrink(0).Margin(0, 12, 0, 8).SingleLine()
				}
			}
			ui.Text(c, clock(tr.Length())).FontSize(typeBody).FontFeatures("tnum").TextColor(p.muted).Width(trackTimeW).Shrink(0).TextAlign(ui.Center)
			// MoreGlyphButton, AccessorySecondaryButtonStyle: always there.
			ui.Box(c).Width(trackMoreW).Shrink(0).Children(func() {
				a.accessoryButton(c.Key("more"), iconMore, T("More"), p.muted).AlignSelf(ui.End).Menu(a.songItems(tr, pid))
			})
		})
		if row.Clicked() && pick != nil {
			*pick = pickOf(tr)
		}
		if row.DoubleClicked() {
			play()
		}
	})
}

// trackTitleNumbered is an album's track's number and title: the number
// in the secondary color, Play under the pointer, bars as it plays; under
// the title, its artists, where they aren't the album's.
func (a *app) trackTitleNumbered(c *ui.Context, tr *music.Track, i int, cols trackCols, hovered, playing bool, play func()) {
	p := a.pal
	ui.Box(c).Width(trackNumW).Shrink(0).Margin(0, 0, 0, -4).Center().Children(func() {
		switch {
		case hovered && !tr.Unavailable:
			// PlayItemStatusButton, AccessoryButtonStyle: in the accent.
			if a.accessoryButton(c.Key("play"), iconPlay, T("Play"), p.accentText).Clicked() {
				play()
			}
		case playing:
			a.nowPlayingBarsIn(c, p.accent)
		default:
			ui.Textf(c, "%d", i+1).FontSize(typeBody).FontFeatures("tnum").TextColor(p.muted)
		}
	})
	ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Margin(8, 0, 8, 4).Children(func() {
		ui.Text(c, tr.Name).FontSize(typeBody).LineHeight(16.0 / typeBody).SingleLine()
		if names := artistNames(tr.Artists); names != "" && names != cols.by {
			a.artistLinks(c, tr, p.muted, p.text).FontSize(typeBody).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}

// trackTitleCovered is a playlist's track's cover and title: on the cover,
// under the pointer, Play on HoverUIHighlightBrush, and bars as it plays;
// under the title, where they have no column, its artists.
func (a *app) trackTitleCovered(c *ui.Context, tr *music.Track, cols trackCols, hovered, playing bool, play func()) {
	p := a.pal
	ui.Row(c).Grow(4).Basis(0).MinWidth(0).Margin(0, 12, 0, 0).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(40, 40).Shrink(0).Margin(0, 8, 0, 0).Children(func() {
			a.coverFill(c, tr.Album.ImageURL, 96, radiusControl)
			if !hovered && !playing {
				return
			}
			b := ui.ButtonBase(c.Key("play")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Radius(radiusControl).FocusRing(false).Label(T("Play")).
				Background(p.design.hoverUI).TextColor(white)
			b.Children(func() {
				if playing && !hovered {
					a.nowPlayingBarsIn(c, white)
					return
				}
				// ChromeSymbolFontIconStyle.
				ui.Icon(c, iconPlay).Size(symbolSize(16), symbolSize(16))
			})
			if b.Clicked() {
				play()
			}
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Margin(0, 0, 0, 4).Children(func() {
			ui.Text(c, tr.Name).FontSize(typeBody).LineHeight(16.0 / typeBody).SingleLine()
			if !cols.artist {
				a.artistLinks(c, tr, p.muted, p.text).FontSize(typeBody).SingleLine().Shrink(1).MinWidth(0)
			}
		})
	})
}

// accessoryButton is an AccessoryButtonStyle button of an icon alone, at
// least 29 square, its glyph ChromeSymbolSmall in color: no fill, but
// SubtleFillColorSecondary under the pointer and Tertiary as it's pressed.
func (a *app) accessoryButton(c *ui.Context, icon *ui.SVG, label string, color ui.Color) ui.Element {
	f := a.pal.fluent
	b := ui.ButtonBase(c).Size(29, 29).Center().Radius(radiusControl).FocusRing(false).Label(label).TextColor(color)
	bg := ui.Transparent
	switch {
	case b.Pressed():
		bg = f.subtleTertiary
	case b.Hovered():
		bg = f.subtleSecondary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast))
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(14), symbolSize(14)) })
	return b
}

// rowFavorite is a row's FavoriteButton (AccessoryTertiaryAccentButtonStyle):
// a star, filled once the track is a favourite, in the accent's text
// color, which makes it one or not. A source that can't keep favourites
// shows none.
func (a *app) rowFavorite(c *ui.Context, tr *music.Track) {
	lib := a.trackLib(tr)
	if !lib.canLike(tr) {
		return
	}
	a.wantLike(tr)
	icon, label := iconStar, T("Like")
	if a.isLiked(tr) {
		icon, label = iconStarFill, T("Unlike")
	}
	if a.accessoryButton(c, icon, label, a.pal.accentText).Clicked() {
		a.toggleLike(tr)
	}
}

// detail is what a detail header shows (DetailHeaderLockup): artwork, what
// it is, a title, who it's by, a line of what more there is to know, and
// what's said of it, over the buttons that play it.
type detail struct {
	art   func(c *ui.Context, size float32) // fills the artwork's square, size across
	kind  string                            // the badge over the title, as "Album"
	title string
	by    func(c *ui.Context) // who it's by, in the accent: links, as RichText's children
	meta  string
	about string
	// tracks are what Play and Shuffle play; play, if set, is Play's alone,
	// as a podcast's, which isn't shuffled.
	tracks []music.Track
	play   func()
	// buttons go after Play, as the library's; at the end, A–Z jump (when
	// jumpTargets is set), Sort (when sortKey and sortFields are set and there
	// are multiple tracks), Share, if there is a link to share, and the … button
	// with menu, if set.
	buttons     func()
	jumpTargets map[string]int
	sortKey     *sortKey
	sortFields  []sortField
	link        string
	menu        func(m *ui.Menu)
}

// detailArtSize is the side of a detail header's artwork on the page: 270
// on a page wide enough, less on narrower ones.
func (a *app) detailArtSize(c *ui.Context) float32 {
	switch w := a.contentWidth(c); {
	case w >= 900:
		return 270
	case w >= 600:
		return 220
	}
	return 160
}

// detailHeader heads the page of an album or a playlist as the design's
// AlbumDetailHeaderLockup and ContainerDetailHeaderLockup: 40 under the bar
// and 20 over the list, the artwork, rounded and glowing, and 34 from it, in
// the middle of the room over the buttons, a badge of what it is, the title
// in LargeTitleEmph, who it's by in LargeTitle in the accent, and a line of
// CalloutEmph; what's said of it; and 27 under, Shuffle, Play and the page's
// own buttons, and Share and "…" at the end.
func (a *app) detailHeader(c *ui.Context, d detail) {
	p := a.pal
	size := a.detailArtSize(c)
	ui.Row(c).AlignItems(ui.Stretch).Margin(10, -12, 20, 0).Children(func() {
		ui.Box(c).Size(size, size).Shrink(0).AlignSelf(ui.End).Radius(detailArtRadius).Shadow(0, 8, 28, -4, p.cardShade).Children(func() {
			d.art(c, size)
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(detailArtRadius).Border(1, innerStroke(p)).PassThrough()
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Padding(0, 0, 0, 34).Children(func() {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Start).Children(func() {
				if d.kind != "" {
					a.detailBadge(c, d.kind)
				}
				ui.Text(c, d.title).FontSize(typeLargeTitle).FontWeight(weightBold).LineHeight(32.0 / typeLargeTitle).MaxLines(2).MaxWidth(500)
				if d.by != nil {
					ui.RichText(c).FontSize(typeLargeTitle).LineHeight(32.0 / typeLargeTitle).TextColor(p.accentText).MaxLines(2).Children(func() { d.by(c) })
				}
				if d.meta != "" {
					ui.Text(c, d.meta).FontSize(typeCaption).FontWeight(weightSemibold).LineHeight(15.0/typeCaption).TextColor(p.muted).Opacity(0.9).SingleLine().Margin(5, 0, 0, 0)
				}
			})
			if d.about != "" {
				ui.Text(c, d.about).FontSize(typeBody).LineHeight(16.0 / typeBody).TextColor(p.muted).MaxLines(3).MaxWidth(500)
			}
			ui.Row(c).Gap(12).AlignItems(ui.Center).Margin(27, 0, 0, 0).Children(func() {
				if d.play == nil && len(d.tracks) > 1 {
					if a.glyphButton(c.Key("shuffle"), iconShuffle, T("Shuffle")).Clicked() {
						a.pl.PlayShuffled(d.tracks)
					}
				}
				if d.play != nil || len(d.tracks) > 0 {
					if a.pillPlayButton(c.Key("play"), iconPlay, T("Play")).Clicked() {
						if d.play != nil {
							d.play()
						} else {
							a.playInOrder(d.tracks)
						}
					}
				}
				if d.buttons != nil {
					d.buttons()
				}
				canSort := d.sortKey != nil && len(d.sortFields) > 0 && len(d.tracks) > 1
				canJump := len(d.jumpTargets) > 0
				if canJump || canSort || d.link != "" || d.menu != nil {
					ui.Spacer(c)
				}
				if canJump {
					a.jumpDetailButton(c.Key("jump"), d.jumpTargets, a.scrollToListRow)
				}
				if canSort {
					a.sortDetailButton(c.Key("sort"), *d.sortKey, d.sortFields)
				}
				if d.link != "" {
					a.glyphButton(c.Key("share"), iconMenuShare, T("Share")).Menu(a.shareItems(d.link))
				}
				if d.menu != nil {
					a.glyphButton(c.Key("more"), iconMore, T("More")).Menu(d.menu)
				}
			})
		})
	})
}

// shareItems is the menu of the Share button (ShareGlyphButton) of a page
// whose source gave it a link: what the song menu's Share has.
func (a *app) shareItems(link string) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		if m.Item(T("Copy Link")).Icon(menuIconOf(iconMenuLink)).Chosen() {
			copyText(link)
		}
	}
}

// detailBadge is the badge over a detail header's title: 20 tall, 5 over
// it, on SectionAlternateBackgroundBrush, rounded by 6 and edged by half a
// DIP of InnerStrokeBrush.
func (a *app) detailBadge(c *ui.Context, text string) {
	p := a.pal
	ui.Box(c).Height(20).PaddingX(8).Margin(0, 0, 5, 0).Center().Radius(6).Background(p.fluent.solidTertiary).Border(0.5, innerStroke(p)).Children(func() {
		ui.Text(c, text).FontSize(typeCaption).FontWeight(weightSemibold).TextColor(p.muted).SingleLine()
	})
}

// playInOrder plays tracks from the first that can play, in their order,
// whatever was shuffled before.
func (a *app) playInOrder(tracks []music.Track) {
	if a.pl.Shuffle() {
		a.pl.ToggleShuffle()
	}
	a.pl.PlayQueue(tracks, firstPlayable(tracks))
}

// coverArt is a detail header's artwork of a cover.
func (a *app) coverArt(url string) func(c *ui.Context, size float32) {
	return func(c *ui.Context, size float32) { a.coverFill(c, url, 600, detailArtRadius) }
}

// trackShelfRows is how many songs a column of a shelf of songs holds.
const trackShelfRows = 4

// trackShelfRowH is the height of a song on a shelf: its 40 cover, 10 over
// and under it.
const trackShelfRowH = 60

// trackShelf is a shelf of songs, as ShelfView lays out a section of them
// (Rows 4, GridB): columns of four, one fewer across than a shelf of
// lockups, each song a TrackLockupShelfTracklist.
func (a *app) trackShelf(c *ui.Context, key string, tracks []music.Track) {
	across := max(lockupsAcross(windowWidth(c), false)-1, 1)
	n := (len(tracks) + trackShelfRows - 1) / trackShelfRows
	rows := min(len(tracks), trackShelfRows)
	a.shelfOf(c, key, n, across, float32(rows)*trackShelfRowH/2, func(c *ui.Context, col int) {
		ui.Column(c).Children(func() {
			for i := col * trackShelfRows; i < min((col+1)*trackShelfRows, len(tracks)); i++ {
				a.trackShelfItem(c.Key(tracks[i].ID), tracks, i)
			}
		})
	})
}

// trackShelfItem is a song on a shelf (TrackLockupShelfTracklist): its
// cover, which HoverUIHighlightBrush and Play cover under the pointer; 12
// from it, its title over its artists, its "…", and a line under them. A
// click plays the shelf's songs from it.
func (a *app) trackShelfItem(c *ui.Context, tracks []music.Track, i int) {
	p := a.pal
	tr := &tracks[i]
	playing := sameTrack(a.pl.Current(), tr)
	tile := ui.ButtonBase(c).Row().Height(trackShelfRowH).AlignItems(ui.Center).FocusRing(false).Label(tr.Name).ContextMenu(a.songItems(tr, ""))
	hovered := tile.Hovered()
	if tr.Unavailable {
		tile.Opacity(0.6)
	}
	tile.Children(func() {
		ui.Box(c).Size(40, 40).Shrink(0).Children(func() {
			a.coverFill(c, tr.Album.ImageURL, 96, radiusControl)
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radiusControl).Border(1, innerStroke(p)).PassThrough()
			if hovered || playing {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radiusControl).Center().Background(p.design.hoverUI).TextColor(white).PassThrough().Children(func() {
					if playing && !hovered {
						a.nowPlayingBarsIn(c, white)
						return
					}
					ui.Icon(c, iconPlay).Size(symbolSize(16), symbolSize(16))
				})
			}
		})
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignSelf(ui.Stretch).Margin(0, 0, 0, 12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Margin(0, 4, 0, 0).Children(func() {
				ui.Text(c, tr.Name).FontSize(typeBody).LineHeight(16.0 / typeBody).SingleLine()
				a.artistLinks(c, tr, p.muted, p.text).FontSize(typeBody).SingleLine().Shrink(1).MinWidth(0)
			})
			if tr.Plays > 0 {
				ui.Text(c, i18n.Plays(tr.Plays)).FontSize(typeCaption).FontFeatures("tnum").TextColor(p.muted).SingleLine().Shrink(0).Margin(0, 4, 0, 6)
			}
			a.accessoryButton(c.Key("more"), iconMore, T("More"), p.muted).Menu(a.songItems(tr, ""))
			ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(1).Background(p.design.separator).PassThrough()
		})
	})
	if tile.Clicked() && !tr.Unavailable {
		a.pl.PlayTrack(tracks, i)
	}
}
