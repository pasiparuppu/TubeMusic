package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// copyText puts text on the clipboard; tests replace it.
var copyText = func(text string) error { return mygo.Clipboard.Write(transfer.TextData(text)) }

// songMenu is three dots that open the menu of tr, drawn as WinUI's
// MenuFlyout (fluentMenuButton).
func (a *app) songMenu(c *ui.Context, tr *music.Track, size float32, color ui.Color) ui.Element {
	b := iconButton(c, iconMore, size, color, T("More"))
	return fluentMenuButton(c, b, a.pal, a.songItems(tr, ""))
}

// songItems builds the menu of what can be done with tr, behind its dots
// or a right click on its row, as the design's ObjectMenuTemplate lists
// a song's: downloading it; adding it to a playlist, playing it next or
// last; sharing its link; going to its album or artist; making it a
// favourite; its Info Panel; and taking it out of pid, the playlist it is
// listed in, if set, or moving it there. Only what its source can do shows.
func (a *app) songItems(tr *music.Track, pid string) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		lib := a.trackLib(tr)
		// Groups part with a line, those with nothing in them leaving none.
		started, due := false, false
		group := func() {
			due = started
		}
		item := func(icon *ui.SVG, label string) *ui.MenuItem {
			if due {
				m.Separator()
			}
			started, due = true, false
			return fluentItem(m, a.pal, icon, label)
		}
		sub := func(icon *ui.SVG, label string, build func(m *ui.Menu)) {
			if due {
				m.Separator()
			}
			started, due = true, false
			fluentSubmenu(m, a.pal, icon, label, build)
		}

		if a.canDownload(tr) && item(iconMenuDownload, T("Download…")).Chosen() {
			a.download(*tr)
		}
		group()
		if lib.canAddTo() {
			sub(iconMenuAddTo, T("Add to Playlist"), func(m *ui.Menu) { a.addToPlaylistItems(m, tr, pid) })
		}
		if !tr.Unavailable {
			if item(iconMenuPlayNext, T("Play Next")).Chosen() {
				a.playNext(*tr)
			}
			if item(iconMenuPlayLast, T("Play Last")).Chosen() {
				a.playLast(*tr)
			}
		}
		group()
		if tr.URL != "" {
			sub(iconMenuShare, T("Share"), func(m *ui.Menu) {
				if fluentItem(m, a.pal, iconMenuLink, T("Copy Link")).Chosen() {
					copyText(tr.URL)
				}
			})
		}
		group()
		if tr.Album.ID != "" && lib.can("album") && item(iconMenuAlbum, T("Go to Album")).Chosen() {
			a.openPage(route{page: pageAlbum, src: lib.id, id: tr.Album.ID})
		}
		var artists []music.Artist
		if lib.can("artist") {
			for _, ar := range tr.Artists {
				if ar.ID != "" {
					artists = append(artists, ar)
				}
			}
		}
		switch {
		case len(artists) == 1:
			if item(iconMenuArtist, T("Go to Artist")).Chosen() {
				a.openArtist(lib.id, artists[0].ID)
			}
		case len(artists) > 1:
			// One for each, as the design's subtitle links have them.
			sub(iconMenuArtist, T("Go to Artist"), func(m *ui.Menu) {
				for _, ar := range artists {
					if fluentItem(m, a.pal, nil, ar.Name).Chosen() {
						a.openArtist(lib.id, ar.ID)
					}
				}
			})
		}
		group()
		if lib.canLike(tr) {
			label := T("Favourite")
			if a.isLiked(tr) {
				label = T("Undo Favourite")
			}
			if item(iconStar, label).Chosen() {
				a.toggleLike(tr)
			}
		}
		group()
		if item(iconMenuInfo, T("Get Info")).Chosen() {
			a.openInfoIn(a.songListOf(tr, pid), *tr)
		}
		group()
		a.playlistEditItems(m, tr, pid, func(icon *ui.SVG, label string) *ui.MenuItem { return item(icon, label) })
	}
}

// helpURL is where Help takes the listener: the project's page, which its
// README is the front of.
const helpURL = "https://github.com/pasiparuppu/TubeMusic"

// openURL opens a link in the listener's browser; tests replace it.
var openURL = func(url string) { mygo.Shell.OpenExternal(url) }

// openHelp is Help, of the main menu and F1.
func (a *app) openHelp() { openURL(helpURL) }
