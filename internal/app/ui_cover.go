package app

import (
	"github.com/egoist/mygo/ui"
)

// npArtStroke edges the cover inside (InnerStrokeBrush in the dark), half
// a pixel wide.
var npArtStroke = argb("#3BEEF2FF").Alpha(0.5)

// npCover is FullScreenPlayerView's ActualArtwork, size across: the cover
// in art, its corners rounded 10, and while it loads, or for a song without
// one, the AspectRatioGrid behind it, PaneBackgroundBrush with the music
// note in its middle third at LowOpacity, edged by InnerStrokeBrush.
func (a *app) npCover(c *ui.Context, art *artwork, size float32) {
	box := ui.Box(c.Key("np-cover")).Size(size, size).Radius(npArtRadius).Label(T("Album Cover"))
	bmp := bitmap(art)
	in := artIn(box, bmp)
	if in < 1 {
		box.Background(npPaneBackground)
	}
	box.Children(func() {
		if in < 1 {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Opacity(1 - in).PassThrough().Children(func() {
				ui.Icon(c, iconNote).Size(size/3, size/3).TextColor(npPrimary).Opacity(0.2)
			})
		}
		artImage(c, bmp, npArtRadius, in)
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(npArtRadius).Border(0.5, npArtStroke).PassThrough()
	})
}
