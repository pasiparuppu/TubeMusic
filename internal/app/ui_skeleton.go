package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Skeletons stand in for what is loading: gray blocks in its shape, which
// it takes the place of without moving anything, and over them a lighter
// band sweeping, across all the blocks of a view in step.

// shimmer is how the blocks of a skeleton look.
type shimmer struct {
	base, sheen ui.Color
	span        float32 // the width the band crosses: the window's
	still       bool    // the desktop asks for less motion: no band
}

const (
	shimmerPeriod = 1600 * time.Millisecond
	shimmerSweep  = 1100 * time.Millisecond // of the period, the band crossing; then it rests
	shimmerBand   = 260                     // DIPs
)

// pageShimmer is the shimmer of the pages, on their background.
func (a *app) pageShimmer(c *ui.Context) shimmer {
	s := shimmer{base: ui.RGBA(0, 0, 0, 0.06), sheen: ui.RGBA(0, 0, 0, 0.022)}
	if a.pal.dark {
		s.base, s.sheen = white.Alpha(0.07), white.Alpha(0.13)
	}
	return s.in(c)
}

// npShimmer is the shimmer over the now playing view's backdrop.
func npShimmer(c *ui.Context) shimmer {
	return shimmer{base: white.Alpha(0.1), sheen: white.Alpha(0.2)}.in(c)
}

func (s shimmer) in(c *ui.Context) shimmer {
	s.span, _ = c.Size()
	s.still = c.Preferences().ReduceMotion
	return s
}

// paint fills r, its corners rounded by radius, as a block of the skeleton.
func (s shimmer) paint(p *ui.Painter, r ui.Rect, radius float32) {
	if s.still || r.W <= 0 {
		p.Fill(r, s.base, radius)
		return
	}
	at := time.Duration(p.Now().UnixNano() % int64(shimmerPeriod))
	if at >= shimmerSweep {
		p.Fill(r, s.base, radius)
		p.After(shimmerPeriod - at)
		return
	}
	p.AnimationFrameRate(60)
	t := float32(at) / float32(shimmerSweep)
	x := -shimmerBand/2 + t*(s.span+shimmerBand)
	if x+shimmerBand/2 < r.X || x-shimmerBand/2 > r.X+r.W {
		p.Fill(r, s.base, radius)
		return
	}
	// The band's place along the block, which it may lie partly beyond.
	along := func(x float32) float32 { return (x - r.X) / r.W }
	p.FillGradient(r, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: s.base, At: along(x - shimmerBand/2)},
		{Color: s.sheen, At: along(x)},
		{Color: s.base, At: along(x + shimmerBand/2)},
	}}, radius)
}

// bone is a block of the skeleton, as big as it is laid out.
func (s shimmer) bone(c *ui.Context, radius float32) ui.Element {
	return ui.Box(c).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) { s.paint(p, r, radius) })
}

// text is a line of text at size, as tall as the line and as wide as it
// is laid out, its block the height of the letters.
func (s shimmer) text(c *ui.Context, size, lineHeight float32) ui.Element {
	return ui.Box(c).Shrink(0).Height(size * lineHeight).Draw(func(p *ui.Painter, r ui.Rect) {
		h := size * 0.78
		s.paint(p, ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, h*0.32)
	})
}

// boneWidths vary the lines of a skeleton, as the lengths of what they
// stand for do, as percentages.
var boneWidths = [...]float32{62, 44, 78, 53, 70, 38, 66, 49, 82, 57, 41, 73}

func boneWidth(i int) float32 { return boneWidths[i%len(boneWidths)] }

// Skeletons of the pages, shaped as homePage, listTracks and the lockups they
// show.

// homeSkeleton is homePage's shelves while they load: two, each under a
// title.
func (a *app) homeSkeleton(c *ui.Context, s shimmer) {
	g := a.gutter(c)
	across := lockupsAcross(windowWidth(c), false)
	ui.Column(c.Key("home-skeleton")).PaddingX(g).Children(func() {
		ui.Box(c).Margin(15, 0).Children(func() { s.text(c, typeSectionTitle, 22.0/typeSectionTitle).Width(140) })
		a.lockupsSkeleton(c.Key("lockups"), s, across, false)
		ui.Box(c).Margin(cardRowGap+15, 0, 15, 0).Children(func() { s.text(c, typeSectionTitle, 22.0/typeSectionTitle).Width(110) })
		a.lockupsSkeleton(c.Key("more"), s, across, false)
	})
}

// lockupsSkeleton is a row of n lockups, as many as a shelf shows across,
// with a line for how often they update if freq.
func (a *app) lockupsSkeleton(c *ui.Context, s shimmer, n int, freq bool) {
	across := lockupsAcross(windowWidth(c), false)
	ui.Grid(c).Columns(across).GapX(lockupGap).GapY(24).Children(func() {
		for i := range n {
			ui.Column(c.Key(i)).AlignItems(ui.Stretch).Children(func() {
				s.bone(c, lockupRadius).AspectRatio(1)
				ui.Column(c).Margin(6, 0, 0, 0).MinHeight(60).Children(func() {
					s.text(c, typeBody, 16.0/typeBody).WidthPercent(boneWidth(i) + 20)
					s.text(c, typeBody, 16.0/typeBody).WidthPercent(boneWidth(i+3) * 0.7)
					if freq {
						s.text(c, typeCaption, 1.3).WidthPercent(40)
					}
				})
			})
		}
	})
}

// trackSkeleton is a page of tracks while its tracks load: rows of blocks
// under the header, which may hold blocks of its own.
func (a *app) trackSkeleton(c *ui.Context, s shimmer, covers bool, header func(c *ui.Context)) {
	a.trackSkeletonWith(c, s, covers, header, nil)
}

// trackSkeletonWith is trackSkeleton under an overlay, as the bar over a
// search's songs: rows in the shape of trackRowIn's, with covers as a
// playlist's, under its headings but for a search's.
func (a *app) trackSkeletonWith(c *ui.Context, s shimmer, covers bool, header, overlay func(c *ui.Context)) {
	_, h := c.Size()
	top, bottom := a.insets(c)
	g := a.gutter(c)
	l, r := trackRowPad(g)
	cols := a.trackCols(c, covers, false, covers && overlay == nil)
	rowH := float32(46)
	if covers {
		rowH = 56
	}
	a.underTop, a.underBottom = false, true
	a.pageRoot(c).Children(func() {
		ui.Column(c.Key("skeleton")).Grow(1).Padding(top+pageTopGap, 0, bottom+pageFootGap, 0).Children(func() {
			a.startMark(c)
			ui.Column(c).PaddingX(g).Children(func() {
				header(c)
				// A search's songs have no headings.
				if covers && overlay == nil {
					a.trackHeadings(c, cols, nil)
				}
			})
			for i := range max(8, int(h/rowH)) {
				ui.Row(c.Key(i)).Height(rowH).Shrink(0).Padding(0, r+12, 0, l+trackLeadL).AlignItems(ui.Center).Children(func() {
					if !covers {
						ui.Box(c).Width(trackNumW).Margin(0, 0, 0, -4).Center().Children(func() { s.text(c, typeBody, 1.3).Width(12) })
					}
					ui.Row(c).Grow(4).Basis(0).MinWidth(0).Margin(0, 12, 0, 0).AlignItems(ui.Center).Children(func() {
						if covers {
							s.bone(c, radiusControl).Size(40, 40).Margin(0, 8, 0, 0)
						}
						ui.Column(c).Grow(1).MinWidth(0).Margin(0, 0, 0, 4).Children(func() {
							s.text(c, typeBody, 16.0/typeBody).WidthPercent(boneWidth(i) * 0.9)
						})
					})
					if cols.artist {
						ui.Box(c).Grow(3).Basis(0).MinWidth(0).Children(func() { s.text(c, typeBody, 1.3).WidthPercent(boneWidth(i+5) * 0.7) })
					}
					if cols.album {
						ui.Box(c).Grow(3).Basis(0).MinWidth(0).Children(func() { s.text(c, typeBody, 1.3).WidthPercent(boneWidth(i+3) * 0.8) })
					}
					ui.Row(c).Width(trackTimeW).Justify(ui.Center).Children(func() { s.text(c, typeBody, 1.3).Width(30) })
					ui.Box(c).Width(trackMoreW)
				})
			}
		})
		if overlay != nil {
			overlay(c)
		}
	})
}

// detailHeaderSkeleton is detailHeader while what it heads loads, its
// artwork round if round.
func (a *app) detailHeaderSkeleton(c *ui.Context, s shimmer, round bool) {
	size := a.detailArtSize(c)
	radius := float32(detailArtRadius)
	if round {
		radius = size / 2
	}
	ui.Row(c).AlignItems(ui.Stretch).Margin(10, -12, 20, 0).Children(func() {
		s.bone(c, radius).Size(size, size).AlignSelf(ui.End)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Padding(0, 0, 0, 34).Children(func() {
			ui.Column(c).Grow(1).Justify(ui.Center).Children(func() {
				s.bone(c, 6).Size(60, 20).Margin(0, 0, 5, 0)
				s.text(c, typeLargeTitle, 32.0/typeLargeTitle).WidthPercent(44)
				s.text(c, typeLargeTitle, 32.0/typeLargeTitle).WidthPercent(28)
				s.text(c, typeCaption, 15.0/typeCaption).Width(160).Margin(5, 0, 0, 0)
			})
			ui.Row(c).Gap(12).Margin(27, 0, 0, 0).Children(func() {
				s.bone(c, pillHeight/2).Size(pillHeight, pillHeight)
				s.bone(c, pillHeight/2).Size(130, pillHeight)
			})
		})
	})
}

// Skeletons of the now playing view.

// lyricsSkeleton is lyricsPane's lines while they load.
func lyricsSkeleton(c *ui.Context, s shimmer) {
	ui.Column(c).Gap(6).Padding(0, 8, 0, 0).Children(func() {
		for i := range 7 {
			ui.Box(c.Key(i)).Padding(10, 12).Children(func() {
				s.text(c, 30, 1.25).WidthPercent(boneWidth(i+1) * 0.9)
			})
		}
	})
}
