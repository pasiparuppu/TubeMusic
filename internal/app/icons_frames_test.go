package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// sheetIcons are all the app's icons, by name, for the contact sheet.
var sheetIcons = []struct {
	name string
	icon *ui.SVG
}{
	{"Play", iconPlay},
	{"Pause", iconPause},
	{"Next", iconNext},
	{"Prev", iconPrev},
	{"Shuffle", iconShuffle},
	{"Repeat", iconRepeat},
	{"Repeat1", iconRepeat1},
	{"Volume", iconVolume},
	{"VolumeLow", iconVolumeLow},
	{"Mute", iconMute},
	{"Search", iconSearch},
	{"Home", iconHome},
	{"Calendar", iconCalendar},
	{"Album", iconAlbum},
	{"Playlist", iconPlaylist},
	{"Star", iconStar},
	{"Folder", iconFolder},
	{"Charts", iconCharts},
	{"Queue", iconQueue},
	{"Lyrics", iconLyrics},
	{"Down", iconDown},
	{"Back", iconBack},
	{"Forward", iconForward},
	{"Note", iconNote},
	{"Heart", iconHeart},
	{"HeartFill", iconHeartFill},
	{"User", iconUser},
	{"Podcast", iconPodcast},
	{"Radio", iconRadio},
	{"Trash", iconTrash},
	{"Plus", iconPlus},
	{"Check", iconCheck},
	{"X", iconX},
	{"More", iconMore},
	{"UpDown", iconUpDown},
	{"Plug", iconPlug},
	{"Laptop", iconLaptop},
	{"Database", iconDatabase},
	{"Flask", iconFlask},
	{"Refresh", iconRefresh},
	{"Settings", iconSettings},
	{"Globe", iconGlobe},
	{"Terminal", iconTerminal},
	{"SignOut", iconSignOut},
	{"Rename", iconRename},
	{"MenuLibrary", iconMenuLibrary},
	{"MenuUpdate", iconMenuUpdate},
	{"MenuImportFolder", iconMenuImportFolder},
	{"MenuStop", iconMenuStop},
	{"MenuEqualiser", iconMenuEqualiser},
	{"MenuMiniPlayer", iconMenuMiniPlayer},
	{"MenuActivity", iconMenuActivity},
	{"MenuHelp", iconMenuHelp},
	{"MenuPlayNext", iconMenuPlayNext},
	{"MenuPlayLast", iconMenuPlayLast},
	{"MenuAddTo", iconMenuAddTo},
	{"MenuDownload", iconMenuDownload},
	{"MenuShare", iconMenuShare},
	{"MenuLink", iconMenuLink},
	{"MenuAlbum", iconMenuAlbum},
	{"MenuArtist", iconMenuArtist},
	{"MenuInfo", iconMenuInfo},
	{"MenuRemove", iconMenuRemove},
	{"MenuMoveUp", iconMenuMoveUp},
	{"MenuMoveDown", iconMenuMoveDown},
	{"MenuRetry", iconMenuRetry},
	{"Minimize", iconMinimize},
	{"ExitFullScreen", iconExitFullScreen},
	{"Infinity", iconInfinity},
	{"XBold", iconXBold},
	{"Hamburger", iconHamburger},
	{"Library", iconLibrary},
	{"Chevron", iconChevron},
	{"VolumeUp", iconVolumeUp},
	{"VolumeDown", iconVolumeDown},
	{"GoTo", iconGoTo},
	{"Expand", iconExpand},
}

// With MM_FRAMES set, saves every icon large, and as the design draws a
// 16-point symbol at Regular, Semibold and Bold, in light and dark, to look
// over as a set.
func TestIconSheetFrame(t *testing.T) {
	dir := framesDir(t)
	for _, look := range []struct {
		name string
		f    fluentColors
	}{{"icons.png", fluentLight}, {"icons-dark.png", fluentDark}} {
		f := look.f
		sheet := func(c *ui.Context) {
			ui.Grid(c).Columns(10).Gap(8).Padding(16).Background(f.solidBase).Children(func() {
				for _, s := range sheetIcons {
					ui.Column(c.Key(s.name)).Gap(6).Padding(8).Center().Children(func() {
						ui.Icon(c, s.icon).Size(40, 40).TextColor(f.textPrimary)
						ui.Row(c).Gap(6).Center().Children(func() {
							for _, w := range []symbolWeight{symbolRegular, symbolSemibold, symbolBold} {
								n := symbolSize(16)
								ui.Icon(c, atWeight(s.icon, w)).Size(n, n).TextColor(f.textPrimary)
							}
						})
						ui.Text(c, s.name).FontSize(10).TextColor(f.textSecondary).SingleLine()
					})
				}
			})
		}
		tt := ui.NewTester(sheet, 1100, 900)
		settled(tt)
		saveFrame(t, dir, look.name, tt.Image())
	}
}
