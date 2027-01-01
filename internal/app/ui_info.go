package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dhowden/tag"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/local"
	"bitchord/internal/lyrics"
	"bitchord/internal/music"
)

// The Info Panel (Get Info) of a song, as the design's InfoPanelControl
// shows it: a header of its artwork, title, artist and album, tabs of what's
// known of it, and a footer that steps through the songs it was opened
// among, with OK and Cancel. It only shows: no source of TubeMusic's takes
// changes to a song, and the built-in one reads its files' tags without
// writing them.

// The Info Panel's tabs.
const (
	infoDetails = iota
	infoArtwork
	infoLyrics
	infoFile // a song on disk's alone
)

// infoPanel is the Info Panel as it shows.
type infoPanel struct {
	open bool
	list []music.Track // what Previous and Next step through
	at   int           // the song shown, in list
	tab  int
	// gen counts the songs shown, for what's read of one to be dropped
	// once another shows.
	gen int

	file     *fileInfo // what the song's file says, once read: a song on disk's
	lyrics   string    // its words, a line each, once they came
	lyricsOK bool      // its words came, or it's known to have none
}

// fileInfo is what the Info Panel reads of a song's file: its tags, and
// the file itself.
type fileInfo struct {
	path     string
	kind     string // its type, as its stream says it: mp3, flac, …
	size     int64
	modified time.Time

	albumArtist, composer, genre, comment string
	year, track, tracks, disc, discs      int
}

// openInfo opens the Info Panel of t, stepping through the songs listed
// with it: on the page showing, or in the queue.
func (a *app) openInfo(t music.Track) { a.openInfoIn(a.songListOf(&t, ""), t) }

// openInfoIn opens the Info Panel of t, stepping through list.
func (a *app) openInfoIn(list []music.Track, t music.Track) {
	at := slices.IndexFunc(list, func(x music.Track) bool { return sameTrack(&x, &t) })
	if at < 0 {
		list, at = []music.Track{t}, 0
	}
	a.closeFlyouts()
	a.info = infoPanel{open: true, list: slices.Clone(list), gen: a.info.gen}
	a.showInfo(at)
}

// songListOf returns the songs tr is listed among: the playlist pid, if
// set and tr is in it; the page showing's; the queue's; or tr alone.
func (a *app) songListOf(tr *music.Track, pid string) []music.Track {
	var lists [][]music.Track
	if lib := a.trackLib(tr); pid != "" && lib.playlists[pid] != nil {
		tracks := lib.playlists[pid].Tracks
		if a.route.page == pagePlaylist && a.route.src == lib.id && a.route.id == pid {
			tracks = sortedTracks(tracks, a.sortFor(a.route, ""))
		}
		lists = append(lists, tracks)
	}
	if lib := a.libOf(a.route.src); lib != nil {
		id := a.route.id
		switch a.route.page {
		case pagePlaylist:
			if pl := lib.playlists[id]; pl != nil {
				lists = append(lists, sortedTracks(pl.Tracks, a.sortFor(a.route, "")))
			}
		case pageAlbum:
			if d := lib.albums[id]; d != nil && d.album != nil {
				lists = append(lists, sortedTracks(d.album.Tracks, a.sortFor(a.route, "")))
			}
		case pageArtist:
			if d := lib.artists[id]; d != nil && d.page != nil {
				lists = append(lists, sortedTracks(d.page.Tracks, a.sortFor(a.route, "songs")))
			}
		case pageLiked:
			lists = append(lists, sortedTracks(lib.likedList, a.sortFor(a.route, "")))
		case pageSearch:
			if a.route.kind == music.SearchTracks {
				if d := lib.searches[a.route]; d != nil {
					lists = append(lists, sortedTracks(d.res.Tracks, a.sortFor(a.route, "")))
				}
			}
		case pageBrowse:
			if d := lib.browses[id]; d != nil && d.page != nil && len(d.page.Sections) == 1 && len(d.page.Sections[0].Tracks) > 0 {
				lists = append(lists, sortedTracks(d.page.Sections[0].Tracks, a.sortFor(a.route, "")))
			}
		}
	}
	lists = append(lists, a.pl.Queue())
	for _, list := range lists {
		if slices.ContainsFunc(list, func(x music.Track) bool { return sameTrack(&x, tr) }) {
			return list
		}
	}
	return []music.Track{*tr}
}

// infoTrack is the song the Info Panel shows.
func (a *app) infoTrack() *music.Track {
	d := &a.info
	if d.at < 0 || d.at >= len(d.list) {
		return nil
	}
	return &d.list[d.at]
}

// showInfo shows the song at i of the Info Panel's list, and reads what
// its tabs show of it: its words, and its file's tags if it's on disk.
func (a *app) showInfo(i int) {
	d := &a.info
	if i < 0 || i >= len(d.list) {
		return
	}
	d.at, d.gen = i, d.gen+1
	d.file, d.lyrics, d.lyricsOK = nil, "", false
	tr := d.list[i]
	lib := a.trackLib(&tr)
	if d.tab == infoFile && lib.id != local.ID {
		d.tab = infoDetails
	}
	gen := d.gen
	if cur := a.pl.Current(); sameTrack(cur, &tr) {
		if lines, ok := a.pl.Lyrics(); ok {
			d.lyrics, d.lyricsOK = lyricText(lines), true
		}
	}
	if !d.lyricsOK {
		if lib.can("lyrics") {
			go func() {
				l, err := lib.src.Lyrics(tr.ID)
				text := ""
				if err == nil && l != nil {
					text = lyricText(lyrics.FromSource(l))
				}
				a.post(func() {
					if a.info.gen == gen {
						a.info.lyrics, a.info.lyricsOK = text, true
					}
				})
			}()
		} else {
			d.lyricsOK = true
		}
	}
	if lib.id == local.ID {
		go func() {
			fi := readFileInfo(lib.src, tr.ID)
			a.post(func() {
				if a.info.gen == gen {
					a.info.file = fi
				}
			})
		}()
	}
}

// lyricText is the words of lines, a line each, without the credits some
// sources put among them.
func lyricText(lines []lyrics.Line) string {
	var out []string
	for _, l := range lines {
		if l.Text == "" || lyrics.IsCredit(l.Text) {
			continue
		}
		out = append(out, l.Text)
	}
	return strings.Join(out, "\n")
}

// readFileInfo reads the file of the song id of src, a source of files on
// disk, and its tags; nil if it isn't there.
func readFileInfo(src music.Source, id string) *fileInfo {
	st, err := src.Stream(id, "")
	if err != nil || st == nil {
		return nil
	}
	path, ok := music.PathOf(st.URL)
	if !ok {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil
	}
	fi := &fileInfo{path: path, kind: st.Type, size: stat.Size(), modified: stat.ModTime()}
	if m, err := tag.ReadFrom(f); err == nil {
		fi.albumArtist, fi.composer, fi.genre, fi.comment = m.AlbumArtist(), m.Composer(), m.Genre(), m.Comment()
		fi.year = m.Year()
		fi.track, fi.tracks = m.Track()
		fi.disc, fi.discs = m.Disc()
	}
	return fi
}

// infoDialog is the Info Panel: 600 by 640 (InfoPanelControl), its header
// over the tabs (a Pivot of CenterPivotStyle) over its footer.
func (a *app) infoDialog(c *ui.Context) {
	p := a.pal
	f := p.fluent
	d := &a.info
	ui.DialogBase(c.Key("info-panel"), &d.open, func(backdrop, panel ui.Element) {
		tr := a.infoTrack()
		if tr == nil {
			d.open = false
			return
		}
		_, h := c.Size()
		backdrop.Background(fluentSmoke).Transition(dialogMotion(nil))
		panel.Width(600).Height(min(640, h-48)).Radius(radiusOverlay).Clip().Background(f.layerAlt.Over(f.solidBase)).
			Border(1, f.surfaceStroke).Shadow(0, 32, 64, 0, f.shadow).Label(T("Song Info")).
			Transition(dialogMotion(&ui.Motion{Scale: 1.05, Opacity: 0}))
		if panel.OverlayShortcut(0, ui.KeyEnter) {
			d.open = false
		}
		ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			a.infoHeader(c, tr)
			a.infoTabs(c, tr)
			a.infoFooter(c)
		})
	})
}

// infoHeader is InfoPanelHeaderControl: the artwork, 90 across, beside
// the title in Title3 over the artist and the album in secondary Body,
// padded 20 but at its foot, at least 115 tall.
func (a *app) infoHeader(c *ui.Context, tr *music.Track) {
	p := a.pal
	ui.Row(c).MinHeight(115).Padding(20, 20, 0, 20).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
		a.cover(c, tr.Album.ImageURL, 240, 90, lockupRadius).Shrink(0)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Margin(0, 20, 0, 0).Children(func() {
			textTitle3.on(ui.Text(c, tr.Name).SingleLine())
			if names := tr.ArtistNames(); names != "" {
				textBody.on(ui.Text(c, names).SingleLine().TextColor(p.muted))
			}
			if tr.Album.Name != "" {
				textBody.on(ui.Text(c, tr.Album.Name).SingleLine().TextColor(p.muted))
			}
		})
	})
}

// infoTabs are the Info Panel's tabs, CenterPivotStyle's headers in
// BodyEmph (pivotHeaders), and what the one showing holds, 20 in from the
// start (PivotItemMargin).
func (a *app) infoTabs(c *ui.Context, tr *music.Track) {
	p := a.pal
	d := &a.info
	labels := []string{T("Details"), T("Artwork"), T("Lyrics")}
	if a.trackLib(tr).id == local.ID {
		labels = append(labels, T("File"))
	}
	ui.Row(c.Key("info-tabs")).Margin(8, 0, 0, 0).Justify(ui.Center).Shrink(0).Children(func() {
		pivotHeaders(c, &d.tab, p, labels...)
	})
	ui.Column(c.Key(d.tab)).Grow(1).Basis(0).MinHeight(0).Margin(10, 0, 0, 20).AlignItems(ui.Stretch).Children(func() {
		switch d.tab {
		case infoArtwork:
			a.infoArtwork(c, tr)
		case infoLyrics:
			a.infoLyrics(c)
		case infoFile:
			a.infoRows(c, a.fileRows(tr))
		default:
			a.infoRows(c, a.detailRows(tr))
		}
	})
}

// infoRow is a row of the Info Panel: what it's of, and what it says.
type infoRow struct{ title, value string }

// detailRows are the Details tab's rows of tr, those it has: what its
// source says, and what its file's tags add.
func (a *app) detailRows(tr *music.Track) []infoRow {
	fi := a.info.file
	if fi == nil {
		fi = &fileInfo{}
	}
	albumArtist := fi.albumArtist
	if albumArtist == "" && len(tr.Album.Artists) > 0 {
		names := make([]string, len(tr.Album.Artists))
		for i, ar := range tr.Album.Artists {
			names[i] = ar.Name
		}
		albumArtist = strings.Join(names, ", ")
	}
	year := ""
	switch {
	case fi.year > 0:
		year = fmt.Sprint(fi.year)
	case len(tr.Album.Released) >= 4:
		year = tr.Album.Released[:4]
	}
	rows := []infoRow{
		{T("Title"), tr.Name},
		{T("Artist"), tr.ArtistNames()},
		{T("Album"), tr.Album.Name},
		{T("Album Artist"), albumArtist},
		{T("Composer"), fi.composer},
		{T("Genre"), fi.genre},
		{T("Year"), year},
		{T("Track"), ofCount(fi.track, fi.tracks)},
		{T("Disc Number"), ofCount(fi.disc, fi.discs)},
	}
	if tr.Duration > 0 {
		rows = append(rows, infoRow{T("Duration"), clock(tr.Length())})
	}
	if tr.Plays > 0 {
		rows = append(rows, infoRow{T("Plays"), i18n.ShortCount(tr.Plays)})
	}
	rows = append(rows,
		infoRow{T("Comments"), fi.comment},
		infoRow{T("Source"), a.trackLib(tr).name()},
		infoRow{T("Link"), tr.URL},
	)
	return rows
}

// ofCount says n of all, as a track or disc number is, or n alone; "" for
// none.
func ofCount(n, all int) string {
	switch {
	case n <= 0:
		return ""
	case all > 0:
		return Tf("%d of %d", n, all)
	}
	return fmt.Sprint(n)
}

// fileRows are the File tab's rows of tr, once its file was read.
func (a *app) fileRows(tr *music.Track) []infoRow {
	fi := a.info.file
	if fi == nil {
		return nil
	}
	rows := []infoRow{
		{T("Kind"), Tf("%s audio file", strings.ToUpper(fi.kind))},
		{T("Duration"), clock(tr.Length())},
		{T("Size"), Tf("%.1f MB", float64(fi.size)/1e6)},
	}
	if tr.Duration > 0 {
		rows = append(rows, infoRow{T("Bit Rate"), Tf("%d kbps", fi.size*8/tr.Duration)})
	}
	return append(rows,
		infoRow{T("Date Modified"), fi.modified.Format("2006-01-02 15:04")},
		infoRow{T("Location"), fi.path},
	)
}

// infoRows lists rows as InfoPanelRowStaticStringTemplate does, those that
// say something: what each is of in secondary text, 120 wide, beside what
// it says, which can be selected and wraps, 8 over and under; scrolling,
// 30 in from the end.
func (a *app) infoRows(c *ui.Context, rows []infoRow) {
	p := a.pal
	ui.Scroll(c.Key("rows")).Grow(1).Padding(0, 30, 12, 0).Children(func() {
		for _, r := range rows {
			if r.value == "" {
				continue
			}
			ui.Row(c.Key(r.title)).Margin(8, 0, 8, 0).Gap(5).AlignItems(ui.Start).Children(func() {
				textBody.on(ui.Text(c, r.title).TextColor(p.muted)).Width(120).Shrink(0)
				textBody.on(ui.Text(c, r.value).Selectable()).Grow(1).Shrink(1).MinWidth(0).Label(r.title)
			})
		}
	})
}

// infoArtwork is the Artwork tab (InfoPanelArtworkEditControl, square):
// the artwork, at least 300 and at most 400 across, 20 from the end.
func (a *app) infoArtwork(c *ui.Context, tr *music.Track) {
	_, h := c.Size()
	size := max(300, min(400, float32(min(640, h-48))-115-8-44-10-60-24))
	ui.Box(c).Grow(1).Margin(0, 20, 0, 0).AlignItems(ui.Center).Children(func() {
		a.cover(c, tr.Album.ImageURL, 600, size, lockupRadius).Label(T("Artwork"))
	})
}

// infoLyrics is the Lyrics tab (InfoPanelRowLyricsTemplate): the words,
// read-only, in a box edged with a separator 20 from the end, which
// scrolls; a ring of 50 while they come, and a word that there are none.
func (a *app) infoLyrics(c *ui.Context) {
	p := a.pal
	d := &a.info
	box := ui.Column(c).Grow(1).Margin(0, 20, 12, 0).Border(1, p.design.separator).AlignItems(ui.Stretch)
	box.Children(func() {
		switch {
		case !d.lyricsOK:
			ui.Box(c).Grow(1).Center().Children(func() { progressRing(c, 50, p.fluent.textTertiary) })
		case d.lyrics == "":
			ui.Column(c).Grow(1).Center().Gap(4).Padding(0, 20).Children(func() {
				textBodyEmph.on(ui.Text(c, T("No Lyrics")).TextAlign(ui.Center))
				textBody.on(ui.Text(c, T("There are no lyrics for this song.")).TextColor(p.muted).TextAlign(ui.Center))
			})
		default:
			ui.Scroll(c.Key("lyrics")).Grow(1).Padding(8, 12, 8, 12).Children(func() {
				textBody.on(ui.Text(c, d.lyrics).Selectable()).LineHeight(22.0 / 14).Label(T("Lyrics"))
			})
		}
	})
}

// infoFooter is InfoPanelFooterControl, 60 tall: Previous and Next 11 in
// from the start, accessory buttons in the accent, which step through the songs the panel was opened among,
// and OK and Cancel at the end, at least 100 wide, 5 apart and 20 in.
func (a *app) infoFooter(c *ui.Context) {
	p := a.pal
	d := &a.info
	ui.Row(c).Height(60).PaddingStart(11).PaddingEnd(20).AlignItems(ui.Center).Shrink(0).Children(func() {
		step := func(icon *ui.SVG, label string, to int) {
			b := ui.ButtonBase(c.Key(label)).Size(36, 32).Center().Radius(radiusControl).FocusRing(true).Label(label).
				Disabled(to < 0 || to >= len(d.list))
			// AccessoryButtonStyle: the accent's text.
			fg := p.accentText
			if b.IsDisabled() {
				fg = p.fluent.textDisabled
			}
			b.Background(b.AnimateColor("bg", rowFill(b, p, false), fluentFast)).TextColor(fg)
			b.Children(func() { ui.Icon(c, icon).Size(12, 12) })
			if b.Clicked() {
				a.showInfo(to)
			}
		}
		step(iconBack, T("Previous Song"), d.at-1)
		step(iconForward, T("Next Song"), d.at+1)
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(5).Children(func() {
			if accentButton(c.Key("ok"), nil, T("OK"), p, false).MinWidth(100).PaddingX(20).Clicked() {
				d.open = false
			}
			if standardButton(c.Key("cancel"), nil, T("Cancel"), p).MinWidth(100).PaddingX(20).Clicked() {
				d.open = false
			}
		})
	})
}
