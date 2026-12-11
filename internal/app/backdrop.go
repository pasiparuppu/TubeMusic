package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The backdrop of Now Playing is FullScreenPlayerPage's: ImmersionLockup over
// PaneBackgroundBrush, the cover blurred until only its colors are left,
// filling the window, dimmed for white text to read over it. It stays still.
// Another song's fades in over the last one's.

// backdropFade is how long another song's backdrop takes to fade in.
const backdropFade = 700 * time.Millisecond

// backdropDim darkens the blurred cover, for the text over it.
var backdropDim = ui.RGBA(0, 0, 0, 0.4)

// backdropCache is the cover the backdrop shows, and the one before it while
// it fades out, nil for none.
type backdropCache struct {
	art    *artwork
	before *artwork
	fading bool      // before still shows, fading out
	fadeAt time.Time // when the cover changed
	drawn  bool      // it has shown
}

// backdrop paints the backdrop behind Now Playing, of art.
func (a *app) backdrop(c *ui.Context, art *artwork) ui.Element {
	return backdropIn(c, &a.backdropCache, art)
}

// backdropIn paints a backdrop of art, fading from the one bd last showed.
func backdropIn(c *ui.Context, bd *backdropCache, art *artwork) ui.Element {
	return ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Draw(func(p *ui.Painter, r ui.Rect) {
		now := p.Now()
		if art != bd.art {
			bd.before, bd.art, bd.fadeAt, bd.fading = bd.art, art, now, bd.drawn
		}
		bd.drawn = true
		k := float32(1)
		if bd.fading {
			if k = float32(now.Sub(bd.fadeAt)) / float32(backdropFade); k < 1 {
				// Eased out, as it fades.
				k = 1 - (1-k)*(1-k)*(1-k)
				drawBackdrop(p, r, bd.before, 1)
				p.AnimationFrame()
			} else {
				bd.before, bd.fading, k = nil, false, 1
			}
		}
		drawBackdrop(p, r, art, k)
		p.Fill(r, backdropDim, 0)
	})
}

// drawBackdrop paints the blurred cover of art in r, covering it, at opacity
// alpha; with none, the pane's color.
func drawBackdrop(p *ui.Painter, r ui.Rect, art *artwork, alpha float32) {
	if art == nil || art.backdrop == nil {
		p.Fill(r, npPaneBackground.Alpha(alpha), 0)
		return
	}
	w, h := art.backdrop.Size()
	p.ImageRegion(art.backdrop, ui.Rect{W: float32(w), H: float32(h)}, coverRect(r, float32(w), float32(h)), ui.ImageOptions{Tint: white.Alpha(alpha)})
}

// coverRect returns where an image of w×h goes to cover r, centered.
func coverRect(r ui.Rect, w, h float32) ui.Rect {
	s := max(r.W/w, r.H/h)
	return ui.Rect{X: r.X + (r.W-w*s)/2, Y: r.Y + (r.H-h*s)/2, W: w * s, H: h * s}
}
