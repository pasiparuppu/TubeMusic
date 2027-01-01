package app

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The icons of the main menu, the song menu, the Info Panel and Activity,
// drawn as icons.go draws its own, after the SF Symbols the design
// names.
var (
	// iconMenuLibrary is music.square.stack: the Library submenu.
	iconMenuLibrary = strokeIcon(`<rect x="2.85" y="8.25" width="12.9" height="12.9" rx="3.5"/><path d="M8.25 2.85h9.4a3.5 3.5 0 0 1 3.5 3.5v9.4"/><path d="M10 16.8V12l2.2.9"/><circle cx="8.2" cy="16.8" r="1.9" fill="currentColor" stroke="none"/>`)
	// iconMenuUpdate is arrow.trianglehead.clockwise.icloud: Update Cloud
	// Library.
	iconMenuUpdate = strokeIcon(`<path d="M6.2 18.52A4 4 0 0 1 5.26 10.63A6 6 0 0 1 17 9.95A4.3 4.3 0 1 1 17.5 18.52z"/><path d="M14.22 11.46A2.45 2.45 0 1 1 11.7 10.05"/><path d="M11.65 9.1 13.25 10.05 11.65 11z" fill="currentColor"/>`)
	// iconMenuImportFolder is square.and.arrow.down.on.square: Import
	// Folder.
	iconMenuImportFolder = strokeIcon(`<path d="M5.85 7.65a3 3 0 0 0-3 3v7.5a3 3 0 0 0 3 3h7.5a3 3 0 0 0 3-3v-7.5a3 3 0 0 0-3-3"/><path d="M14.4 2.85h3.75a3 3 0 0 1 3 3v8.4"/><path d="M9.6 2.85V14.4"/><path d="m6.8 11.6 2.8 2.8 2.8-2.8"/>`)
	// iconMenuStop is stop.fill.
	iconMenuStop = fillIcon(`<rect x="2.85" y="2.85" width="18.3" height="18.3" rx="4"/>`)
	// iconMenuEqualiser is slider.vertical.3.
	iconMenuEqualiser = strokeIcon(`<path d="M6.6 4.4v15.2"/><path d="M12 4.4v15.2"/><path d="M17.4 4.4v15.2"/><path d="M4.4 14.6h4.4"/><path d="M9.8 8.4h4.4"/><path d="M15.2 12.6h4.4"/>`)
	// iconMenuMiniPlayer is the design's Switch to Mini Player glyph: a
	// window, an arrow inside it pointing down to its corner, and a smaller
	// solid window over that corner.
	iconMenuMiniPlayer = strokeIcon(`<rect x="2.1" y="4.5" width="14.6" height="11.4" rx="2"/><rect x="9.2" y="11.4" width="12.3" height="9.1" rx="1.4" fill="currentColor"/><path d="M4.6 7.4 7.8 10.6"/><path d="M7.9 8v2.7H5.2"/>`)
	// iconMenuActivity is arrow.trianglehead.2.clockwise.rotate.90.
	iconMenuActivity = strokeIcon(`<path d="M7.12 6.18A7.6 7.6 0 0 1 19.6 12"/><path d="M18 11h3.2l-1.6 2.4z" fill="currentColor"/><path d="M16.88 17.82A7.6 7.6 0 0 1 4.4 12"/><path d="M6 13H2.8l1.6-2.4z" fill="currentColor"/>`)
	// iconMenuHelp is questionmark.circle.
	iconMenuHelp = strokeIcon(`<circle cx="12" cy="12" r="9"/><path d="M9.5 9.3a2.5 2.5 0 1 1 3.6 2.25c-.75.4-1.1.9-1.1 1.6v.3"/><circle cx="12" cy="17.3" r="1.4" fill="currentColor" stroke="none"/>`)

	// iconMenuPlayNext is text.line.first.and.arrowtriangle.forward.
	iconMenuPlayNext = strokeIcon(`<path d="M10.4 7.55h10.7"/><path d="M10.4 12.85h10.7"/><path d="M10.4 18.15h10.7"/><path d="M2.9 5.85v3.4l3-1.7z" fill="currentColor"/>`)
	// iconMenuPlayLast is text.line.last.and.arrowtriangle.forward.
	iconMenuPlayLast = strokeIcon(`<path d="M10.4 5.85h10.7"/><path d="M10.4 11.15h10.7"/><path d="M10.4 16.45h10.7"/><path d="M2.9 14.75v3.4l3-1.7z" fill="currentColor"/>`)
	// iconMenuAddTo is text.badge.plus.
	iconMenuAddTo = strokeIcon(`<path d="M2.9 4.4h16.2"/><path d="M2.9 10h9.6"/><path d="M2.9 15.6h6.6"/><path d="M17.7 12.8v6.8"/><path d="M14.3 16.2h6.8"/>`)
	// iconMenuDownload is arrow.down.circle.
	iconMenuDownload = strokeIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 7.3v9.3"/><path d="m9 13.6 3 3 3-3"/>`)
	// iconMenuShare is square.and.arrow.up.
	iconMenuShare = strokeIcon(`<path d="M7.7 9.6a3 3 0 0 0-3 3v5.55a3 3 0 0 0 3 3h8.6a3 3 0 0 0 3-3V12.6a3 3 0 0 0-3-3"/><path d="M12 2.85V14.4"/><path d="M9 5.85l3-3 3 3"/>`)
	// iconMenuLink is link: Copy Link.
	iconMenuLink = strokeIcon(`<g transform="rotate(-45 12 12)"><path d="M9.3 8H5.7a4 4 0 0 0 0 8h3.6"/><path d="M14.7 8h3.6a4 4 0 0 1 0 8h-3.6"/><path d="M7.8 12h8.4"/></g>`)
	// iconMenuAlbum is square.stack: Go to Album.
	iconMenuAlbum = strokeIcon(`<rect x="3.55" y="11.65" width="16.9" height="9.5" rx="3"/><path d="M6.05 7.25h11.9"/><path d="M8.55 2.85h6.9"/>`)
	// iconMenuArtist is music.mic: Go to Artist.
	iconMenuArtist = strokeIcon(`<g transform="rotate(45 12 12)"><circle cx="12" cy="8.3" r="5.85"/><path d="M6.5 10.3h11"/><path d="M10.4 10.9l.7 11.7a.9.9 0 0 0 1.8 0l.7-11.7"/></g>`)
	// iconMenuInfo is info.circle: Get Info.
	iconMenuInfo = strokeIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 11.4v5.2"/><circle cx="12" cy="7.4" r="1.4" fill="currentColor" stroke="none"/>`)
	// iconMenuRemove is minus.circle: Remove from Playlist.
	iconMenuRemove = strokeIcon(`<circle cx="12" cy="12" r="9"/><path d="M8 12h8"/>`)
	// iconMenuMoveUp and iconMenuMoveDown move a song in a playlist.
	iconMenuMoveUp   = strokeIcon(`<path d="M12 20.05V3.95"/><path d="m5.5 10.45 6.5-6.5 6.5 6.5"/>`)
	iconMenuMoveDown = strokeIcon(`<path d="M12 3.95v16.1"/><path d="m5.5 13.55 6.5 6.5 6.5-6.5"/>`)
	// iconMenuRetry is arrow.clockwise: an activity's Resume and Retry.
	iconMenuRetry = strokeIcon(`<path d="M17.34 8.56A7.55 7.55 0 1 1 12 6.35"/><path d="m8.2 2.55 3.8 3.8-3.8 3.8"/>`)
	// iconSort is arrow.up.arrow.down: sorting a list.
	iconSort = strokeIcon(`<path d="M7.5 19.6V4.4"/><path d="m3.6 8.3 3.9-3.9 3.9 3.9"/><path d="M16.5 4.4v15.2"/><path d="m12.6 15.7 3.9 3.9 3.9-3.9"/>`)
)

// menuIconsMade are the menu icons made of the icons above, each once, as
// MyGo asks.
var menuIconsMade sync.Map

// menuIconOf is icon as an item of a menu MyGo draws shows it, in the color
// of its label; nil if it can't be made.
func menuIconOf(icon *ui.SVG) ui.MenuIcon {
	if m, ok := menuIconsMade.Load(icon); ok {
		return m.(ui.MenuIcon)
	}
	m, err := mygo.NewMenuIconSVG(icon, true)
	if err != nil {
		return nil
	}
	got, _ := menuIconsMade.LoadOrStore(icon, ui.MenuIcon(m))
	return got.(ui.MenuIcon)
}
