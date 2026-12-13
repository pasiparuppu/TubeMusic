package app

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
	"bitchord/internal/player"
)

// scrubState is a progress bar's own: the value dragged, while it is.
type scrubState struct {
	v float64
	// held is set while the pointer pressed on the bar is down, wherever
	// it has gone since: Pressed is false off the bar, which is thin.
	held   bool
	active bool // dragged since the last frame, to seek once let go
}

func secs(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// scrubber shows how far the track is, and seeks where it is dragged or
// clicked, as the design's Scrubber: a track of track, filled with fill
// as far as the song has played. Without a thumb color, the bar thickens
// under the pointer and its knob shows; with one, it is WinUI's slider,
// its thumb always showing. smoke is unused.
func (a *app) scrubber(c *ui.Context, st *scrubState, track, fill ui.Color, height float32, smoke, thumb ui.Color) ui.Element {
	pl := a.pl
	dur := pl.Duration().Seconds()
	if !st.active && !st.held {
		st.v = pl.Position().Seconds()
	}
	s := ui.SliderBase(c, &st.v, 0, max(dur, 1)).Height(height).FocusRing(false).Label(T("Progress")).Cursor(ui.CursorPointer)
	pressed := a.scrubSeek(st, s, dur)
	hot := s.Hovered() || pressed
	thick := float32(4)
	if hot && thumb.A == 0 {
		thick = 6
	}
	thick = s.AnimateTo("thick", thick, ui.Snappy)
	knob := float32(0)
	if hot {
		knob = 1
	}
	knob = s.AnimateTo("knob", knob, ui.Snappy)
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pl.Position().Seconds()
		}
		frac := float32(0)
		if dur > 0 {
			frac = float32(min(1, max(0, at/dur)))
		}
		y := r.Y + (r.H-thick)/2
		head, cy := r.X+r.W*frac, r.Y+r.H/2
		if thumb.A > 0 {
			// As WinUI's slider, the thumb stays on the rail.
			head = r.X + 10 + (r.W-20)*frac
		}
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, track, thick/2)
		// What has downloaded, a shade lighter.
		if got, ok := pl.Downloaded(); ok && float32(got) < 1 {
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W * float32(got), H: thick}, track, thick/2)
		}
		p.Fill(ui.Rect{X: r.X, Y: y, W: max(thick, head-r.X), H: thick}, fill, thick/2)
		if thumb.A > 0 {
			// WinUI's slider: its thumb always shows.
			drawThumb(p, head, cy, thumb, a.pal.fluent.controlStroke, fill, thumbDot(s.Hovered(), pressed))
		} else if knob > 0.01 {
			k := 12 * knob
			p.Shadow(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, k/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.3))
			p.Fill(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, fill, k/2)
		}
		if pl.Playing() && !st.active && dur > 0 {
			// Again when the fill has moved a pixel of the screen, which
			// takes a good part of a second, rather than every frame.
			perPixel := dur / float64(r.W*p.Scale())
			p.After(max(16*time.Millisecond, secs(perPixel)))
		}
	})
	return s
}

// scrubSeek seeks as s, a progress bar of a track dur seconds long showing
// st, is let go after a drag, or clicked, and reports whether it is held.
func (a *app) scrubSeek(st *scrubState, s ui.Element, dur float64) bool {
	// The press and its release come to the bar wherever the pointer is,
	// and go on to the slider, which follows the pointer.
	s.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			st.held = ev.Button == 0
		case ui.InputPointerUp:
			st.held = false
		}
		return false
	})
	pressed := st.held
	switch {
	case pressed:
		st.active = true
	case st.active:
		// Let go: there, but not right at the end, which would end the
		// song as it begins to play.
		st.active = false
		a.pl.Seek(secs(min(st.v, max(0, dur-1))))
	case s.Changed():
		a.pl.Seek(secs(min(st.v, max(0, dur-1))))
	}
	return pressed
}

// tickTimes redraws the view as the next second of the track begins, for
// the times shown.
func (a *app) tickTimes(c *ui.Context) {
	if a.pl.Playing() && a.pl.Ready() {
		pos := a.pl.Position()
		c.After(time.Second - pos%time.Second + 10*time.Millisecond)
	}
}

// volumeButton is the speaker: a chrome button 44
// wide, which opens the volume in a flyout to its right, a little lower
// (VolumeControl_FlyoutOffsetX and Y): the speaker, which mutes, a slider
// and the loudest speaker, on the acrylic of flyouts. The wheel over the
// speaker turns it up and down without opening it.
func (a *app) volumeButton(c *ui.Context, color ui.Color) {
	p := a.pal
	b := a.chromeButton(c.Key("volume-button"), chromeToggleWidth, chromeToggleH, T("Volume"), color)
	b.Children(func() { ui.Icon(c, volumeIcon(a.volume)).Size(symbolSize(14), symbolSize(14)) })
	if b.Clicked() {
		a.volumeOpen = !a.volumeOpen
	}
	b.HandleInput(func(ev ui.InputEvent) bool { return a.scrollVolume(ev) })
	pop := popoverColors(p.dark)
	ui.PopoverBase(c.Key("volume-popover"), b, &a.volumeOpen, func(panel ui.Element) {
		// Placement Right centers it on the speaker, then it moves
		// down by the offset, a little past the bar.
		// Along the foot of the window, it moves up by as much instead.
		offset := float32(16.5)
		if layered && !a.barAtTop() {
			offset = -offset
		}
		panel.AttachTo(b, ui.AnchorRight, ui.AnchorLeft).MarginStart(2).Top(offset).Padding(3, 5, 3, 5).
			Radius(radiusOverlay).Material(paneAcrylic(p)).Border(1, pop.edge).Shadow(0, 8, 16, 0, pop.shadow).
			Label(T("Volume"))
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			m := a.chromeButton(c.Key("mute"), 36, chromeToggleH, T("Mute"), p.text)
			m.Children(func() { ui.Icon(c, volumeIcon(a.volume)).Size(symbolSize(14), symbolSize(14)) })
			if m.Clicked() {
				a.toggleMute()
			}
			a.volumeFlyoutSlider(c).Margin(2, 0, 0, 0)
			ui.Box(c).Size(36, chromeToggleH).Center().TextColor(p.text).Children(func() {
				ui.Icon(c, iconVolume).Size(symbolSize(14), symbolSize(14))
			})
		})
	})
}

// popover holds the colors of a popover, as Windows 11 draws its flyouts:
// the acrylic's opaque fallback, edged and lifted by elevation 16's shadow;
// and of the volume slider in one.
type popover struct {
	fill, edge, shadow, track, knob ui.Color
}

func popoverColors(dark bool) popover {
	if dark {
		f := fluentDark
		return popover{fill: f.flyoutFill, edge: f.flyoutStroke, shadow: f.shadow, track: f.controlStrongFill, knob: f.controlSolidFill}
	}
	f := fluentLight
	return popover{fill: f.flyoutFill, edge: f.flyoutStroke, shadow: f.shadow, track: f.controlStrongFill, knob: f.controlSolidFill}
}

// volumeFlyoutSlider is the slider of the volume's flyout, 112 by 34: a
// WinUI slider in the system's grays rather than the accent, as
// VolumeControl colors it, its rail and what it has filled the base
// color at a fifth and three fifths, more under the pointer and as it is
// dragged, round a thumb whose dot is the base color.
func (a *app) volumeFlyoutSlider(c *ui.Context) ui.Element {
	const knob, track = 20, 4
	p := a.pal
	s := ui.SliderBase(c.Key("volume"), &a.volume, 0, 1).Size(112, 34).PaddingX(knob / 2).
		Step(0.05).AutoFocus().FocusRing(false).Label(T("Volume"))
	if s.Changed() {
		a.pl.SetVolume(a.volume)
	}
	s.HandleInput(func(ev ui.InputEvent) bool { return a.scrollVolume(ev) })
	pressed, hovered := s.Pressed(), s.Hovered()
	base := ui.RGB(0, 0, 0)
	if p.dark {
		base = ui.RGB(255, 255, 255)
	}
	// SystemBaseMediumColor, MediumLow under the pointer and MediumHigh
	// dragged; the thumb's dot BaseHigh, MediumHigh under the pointer.
	fill, dot := base.Alpha(0.6), base
	switch {
	case pressed:
		fill = base.Alpha(0.8)
	case hovered:
		fill, dot = base.Alpha(0.4), base.Alpha(0.8)
	}
	pop := popoverColors(p.dark)
	v := float32(a.volume)
	s.Draw(func(pt *ui.Painter, r ui.Rect) {
		left, right := r.X+knob/2, r.X+r.W-knob/2
		y := r.Y + r.H/2
		x := left + (right-left)*v
		pt.Fill(ui.Rect{X: left - track/2, Y: y - track/2, W: right - left + track, H: track}, base.Alpha(0.2), track/2)
		pt.Fill(ui.Rect{X: left - track/2, Y: y - track/2, W: x - left + track, H: track}, fill, track/2)
		drawThumb(pt, x, y, pop.knob, p.fluent.controlStroke, dot, thumbDot(hovered, pressed))
	})
	a.volumeThumbTip(c, s, pressed, (112-knob)*(v-0.5))
	return s
}

// volumeThumbTip is the volume slider's thumb tooltip, its value as a
// percentage (ThumbToolTipValueConverter, RatioToPercentageConverter), as
// WinUI's Slider shows it: over the thumb, dx from the slider's middle, at
// once while the thumb is dragged, and as a tooltip as the pointer rests
// on the slider. It looks as fluentTip's.
func (a *app) volumeThumbTip(c *ui.Context, s ui.Element, dragged bool, dx float32) {
	p := a.pal
	text := strconv.Itoa(int(math.Round(a.volume*100))) + "%"
	look := func(tip ui.Element) {
		fill := ui.Hex("#f2f2f2")
		if p.dark {
			fill = ui.Hex("#2b2b2b")
		}
		tip.AttachTo(s, ui.AnchorTop, ui.AnchorBottom).Left(dx).Margin(0, 0, 4, 0).Padding(6, 9, 8, 9).
			Radius(radiusControl).Background(fill).Border(1, p.fluent.flyoutStroke).Shadow(0, 4, 8, 0, p.fluent.shadow).
			TextColor(p.text).IgnoreInput(true)
		tip.Children(func() { ui.Text(c, text).FontSize(typeCaption).FontFeatures("tnum") })
	}
	if dragged {
		ui.Overlay(c, func() { look(ui.Box(c.Key("volume-tip"))) })
		return
	}
	ui.TooltipBase(c, s, look)
}

// drawThumb draws WinUI's slider thumb centered on (x, y): a disc 20
// across of a control's solid fill, edged, round a dot of the accent dot
// across.
func drawThumb(p *ui.Painter, x, y float32, solid, edge, accent ui.Color, dot float32) {
	const size = 20
	k := ui.Rect{X: x - size/2, Y: y - size/2, W: size, H: size}
	p.Shadow(k, size/2, 0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.12))
	p.Fill(k, solid, size/2)
	p.Stroke(k, edge, size/2, 1)
	p.Fill(ui.Rect{X: x - dot/2, Y: y - dot/2, W: dot, H: dot}, accent, dot/2)
}

// thumbDot is the size of the dot of a slider's thumb: 12, growing to 14
// under the pointer and shrinking to 10 as it's dragged.
func thumbDot(hovered, pressed bool) float32 {
	switch {
	case pressed:
		return 10
	case hovered:
		return 14
	}
	return 12
}

// wheelVolumeStep is how much one mouse-wheel event turns the volume.
const wheelVolumeStep = 0.03

// scrollVolume turns the volume up as the wheel or the fingers scroll up.
// Fingers on a touchpad turn it as far as they scroll; a mouse wheel turns
// it a fixed step per event, as how far a notch scrolls depends on the
// system's lines-per-notch setting, so a notch was a third of the volume
// on some machines.
func (a *app) scrollVolume(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll {
		return false
	}
	a.volume = min(1, max(0, a.volume-volumeScroll(ev)))
	a.pl.SetVolume(a.volume)
	return true
}

// volumeScroll is how much a scroll turns the volume down.
func volumeScroll(ev ui.InputEvent) float64 {
	if ev.Precise {
		return float64(ev.DY) / 400
	}
	switch {
	case ev.DY > 0:
		return wheelVolumeStep
	case ev.DY < 0:
		return -wheelVolumeStep
	}
	return 0
}

// volumeIcon is the speaker for volume v: silent, or with one or two waves.
func volumeIcon(v float64) *ui.SVG {
	switch {
	case v == 0:
		return iconMute
	case v < 0.4:
		return iconVolumeLow
	default:
		return iconVolume
	}
}

// muteButton is the speaker, which mutes and unmutes.
func (a *app) muteButton(c *ui.Context, color ui.Color) {
	icon := iconVolume
	if a.volume == 0 {
		icon = iconMute
	}
	if iconButton(c.Key("mute"), icon, 16, color, T("Mute")).Clicked() {
		a.toggleMute()
	}
}

// toggleMute mutes, or turns the volume back up to where it was muted.
func (a *app) toggleMute() {
	if a.volume > 0 {
		a.mutedFrom, a.volume = a.volume, 0
	} else {
		a.volume = max(a.mutedFrom, 0.5)
	}
	a.pl.SetVolume(a.volume)
}

// volumeSlider is a slim slider with the speaker before it, which mutes.
func (a *app) volumeSlider(c *ui.Context, color, track ui.Color, width float32) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		a.muteButton(c, color)
		s := ui.SliderBase(c.Key("volume"), &a.volume, 0, 1).Width(width).Height(16).FocusRing(false).Label(T("Volume"))
		if s.Changed() {
			a.pl.SetVolume(a.volume)
		}
		hot := s.Hovered() || s.Pressed()
		thick := float32(4)
		if hot {
			thick = 5
		}
		thick = s.AnimateTo("thick", thick, ui.Snappy)
		v := float32(a.volume)
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			y := r.Y + (r.H-thick)/2
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, track, thick/2)
			p.Fill(ui.Rect{X: r.X, Y: y, W: max(thick, r.W*v), H: thick}, color, thick/2)
		})
	})
}

// transport is the row of controls: shuffle, previous, play, next, repeat,
// their glyphs sized after size.
func (a *app) transport(c *ui.Context, color, dim, on ui.Color, size float32) {
	a.transportOf(c, color, dim, on, transportGlyphs{toggle: size * 0.62, skip: size * 0.85, play: size * 1.25, gap: size * 0.5})
}

// transportGlyphs are how transportOf draws its buttons: the glyphs of
// shuffle and repeat, at toggleWeight, of previous and next, and of play,
// and the gap between the buttons. Each button is box square, or, box 0,
// its glyph and 16 more, as iconButton makes it.
type transportGlyphs struct {
	toggle, skip, play, gap, box float32
	toggleWeight                 symbolWeight
}

// npTransportGlyphs are FullScreenPlayerView's TransportControl: buttons
// 40 square that touch (TransportAppButtonStyle), previous, play and next
// fitted to the AppBarButton's ContentViewbox, 16 tall, and shuffle and
// repeat at 13, Normal, as their FontIcons set.
var npTransportGlyphs = transportGlyphs{
	toggle: symbolSize(13), toggleWeight: symbolRegular,
	skip: symbolSize(boxedPt(16)), play: symbolSize(boxedPt(16)), box: transportButton,
}

// transportOf is transport, drawn as g has it.
func (a *app) transportOf(c *ui.Context, color, dim, on ui.Color, g transportGlyphs) {
	pl := a.pl
	button := func(key string, icon *ui.SVG, glyph float32, fg ui.Color, label string) ui.Element {
		if g.box == 0 {
			return iconButton(c.Key(key), icon, glyph, fg, label)
		}
		b := roundButton(c.Key(key), g.box-16, fg, label)
		b.Children(func() { ui.Icon(c, icon).Size(glyph, glyph) })
		return b
	}
	ui.Row(c).Gap(g.gap).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		shuffle := dim
		if pl.Shuffle() {
			shuffle = on
		}
		if button("shuffle", atWeight(iconShuffle, g.toggleWeight), g.toggle, shuffle, T("Shuffle")).Clicked() {
			pl.ToggleShuffle()
		}
		if button("prev", iconPrev, g.skip, color, T("Previous")).Clicked() {
			pl.Prev()
		}
		var play ui.Element
		if g.box == 0 {
			play = playButton(c.Key("play"), pl.Playing(), g.play, color)
		} else {
			play = roundButton(c.Key("play"), g.box-16, color, T("Play/Pause")).Radius(999)
			play.Children(func() { playPause(c, play, pl.Playing(), g.play) })
		}
		if play.Clicked() {
			pl.TogglePlay()
		}
		if button("next", iconNext, g.skip, color, T("Next")).Clicked() {
			pl.Next()
		}
		repeat, ricon := dim, iconRepeat
		switch pl.Repeat() {
		case player.RepeatAll:
			repeat = on
		case player.RepeatOne:
			repeat, ricon = on, iconRepeat1
		}
		if button("repeat", atWeight(ricon, g.toggleWeight), g.toggle, repeat, T("Repeat")).Clicked() {
			pl.CycleRepeat()
		}
	})
}

// playerBar runs along the foot of the content: what plays, its controls
// and its progress, and the volume.
func (a *app) playerBar(c *ui.Context) {
	p := a.pal
	pl := a.pl
	tr := pl.Current()
	a.tickTimes(c)
	// Over the foot of the page: while content is under it, its edge frosts
	// it, with a hairline along the top.
	edge := ui.Box(c.Key("bottom-edge")).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).
		Material(glass.ScrollEdge{Hard: true, Bottom: true, Background: p.bg})
	edge.Opacity(edgeShown(edge, a.underBottom))
	// The controls keep the middle, between sides that share what is left:
	// narrower, the middle gives up to 140 DIPs, and what plays keeps room
	// for its cover, some of its title and its heart.
	const controls = 3*32 + 2*4 // lyrics, queue and the speaker
	ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).PaddingX(20).Gap(20).AlignItems(ui.Center).Children(func() {
		// What plays.
		ui.Row(c).Grow(1).Basis(0).MinWidth(150).Children(func() {
			if tr == nil {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(48, 48).Radius(radiusControl).Background(p.hover).Center().Children(func() {
						ui.Icon(c, iconNote).Size(18, 18).TextColor(p.faint)
					})
					ui.Text(c, T("Not Playing")).FontSize(typeBody).TextColor(p.muted)
				})
				return
			}
			info := ui.ButtonBase(c.Key("info")).Gap(12).AlignItems(ui.Center).FocusRing(false).Shrink(1).MinWidth(0).Label(T("Open Now Playing"))
			hovered := info.Hovered()
			info.Children(func() {
				ui.Box(c.Key("mini-cover")).Size(48, 48).Shrink(0).Children(func() {
					a.cover(c, tr.Album.ImageURL, 120, 48, radiusControl).Shadow(0, 2, 8, 0, p.cardShade)
					if hovered {
						ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radiusControl).Center().
							Background(ui.RGBA(0, 0, 0, 0.35)).TextColor(ui.RGB(255, 255, 255)).Children(func() {
							ui.Icon(c, iconDown).Size(18, 18).Rotate(180)
						})
					}
				})
				ui.Column(c).Shrink(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, tr.Name).FontSize(typeBody).FontWeight(weightSemibold).SingleLine()
					// What it is waiting on shows in place of the artists.
					var sub string
					color := p.muted
					switch {
					case pl.Loading():
						sub = T("Buffering…")
					case pl.Err() != "":
						sub, color = pl.Err(), p.fluent.critical
					}
					if sub == "" {
						a.artistLinks(c, tr, p.muted, p.text).FontSize(typeCaption).SingleLine()
					} else {
						ui.Text(c, sub).FontSize(typeCaption).TextColor(color).SingleLine()
					}
				})
			})
			if info.Clicked() {
				a.nowPlaying = true
			}
			a.likeButton(c.Key("like"), tr, 16, p.muted).Margin(0, 0, 0, 4).Shrink(0)
		})

		// Controls over the progress.
		ui.Column(c).Width(440).Shrink(1).MinWidth(300).Gap(0).AlignItems(ui.Stretch).Children(func() {
			a.transport(c, p.text, p.muted, p.accent, 18)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(-4, 0, 0, 0).Children(func() {
				ui.Text(c, clock(pl.Position())).FontSize(typeCaption).FontFeatures("tnum").TextColor(p.faint).Width(34).TextAlign(ui.End)
				a.scrubber(c.Key("bar-scrub"), &a.barScrub, p.fluent.controlStrongFill, p.accent, 20, p.accent, p.fluent.controlSolidFill).Grow(1)
				ui.Text(c, clock(pl.Duration())).FontSize(typeCaption).FontFeatures("tnum").TextColor(p.faint).Width(34)
			})
		})

		// Lyrics and volume.
		ui.Row(c).Grow(1).Basis(0).MinWidth(controls).Justify(ui.End).AlignItems(ui.Center).Gap(4).Children(func() {
			lyr := p.muted
			if a.nowPlaying {
				lyr = p.accentText
			}
			if iconButton(c.Key("lyrics"), iconLyrics, 16, lyr, T("Lyrics")).Clicked() && tr != nil {
				a.nowPlaying, a.npSolo = true, false
			}
			// The queue is in the pane along the right, as off macOS.
			queue := p.muted
			if a.sidePane == sideQueue {
				queue = p.accentText
			}
			if iconButton(c.Key("queue"), iconQueue, 16, queue, T("Queue")).Clicked() {
				a.toggleSidePane(sideQueue)
			}
			a.volumeButton(c, p.text.Alpha(0.75))
		})
	})
}

// transportBar is the bar across the top of the content, as the
// TransportBar: the transport at its start,
// the now-playing display in its middle, then the volume, the lyrics and
// the queue, and room for the window buttons at its end. It lies over the
// page, which scrolls under it and blurs in its acrylic, and moves the
// window where nothing in it takes the pointer.
func (a *app) transportBar(c *ui.Context) {
	p := a.pal
	atTop := a.barAtTop()
	bar := ui.Box(c.Key("transport-bar")).Absolute().Left(0).Right(0).Height(transportBarHeight).
		Material(barAcrylic(p)).BorderColor(p.fluent.controlStroke).DragWindow()
	if atTop {
		bar.Top(0).BorderWidth(0, 0, 1, 0)
	} else {
		// Along the foot, its edge along its top.
		bar.Bottom(0).BorderWidth(1, 0, 0, 0)
	}
	bar.Children(func() {
		// The grid's columns, 3* (202 at least), 4* (324) and 3*, spaced
		// 4, and 50 more for the last, which holds the toggles and the
		// window buttons' room.
		const last = 50 + 4
		ui.Row(c).Fill().MinWidth(780).Gap(4).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Grow(3).Basis(0).MinWidth(202).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				a.transportControls(c)
			})
			ui.Row(c).Grow(4).Basis(0).MinWidth(324).Justify(ui.Center).AlignItems(ui.Stretch).Children(func() {
				a.lcd(c)
			})
			ui.Row(c).Grow(3).Basis(last).MinWidth(226 + last).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(2).Children(func() {
					a.volumeButton(c, p.text)
					a.sideToggles(c)
				})
				// CaptionButtonsOcclusionBorder, while the bar is
				// under the window buttons.
				if atTop {
					ui.Box(c).Width(captionButtonsWidth).Shrink(0)
				}
			})
		})
	})
}

// chromeButton is a button as the design's chrome styles draw them
// (ChromeButtonStyle, ChromeAppBarButtonStyle, ChromeToggleButtonStyle): w
// by h, transparent, SubtleFillColorSecondary under the pointer and
// Tertiary as it is pressed, which its content shows in fg; primary text
// turns secondary while pressed (ButtonForegroundPressed), while the
// accent's, as a checked toggle's, stays. Each change takes 83 ms.
func (a *app) chromeButton(c *ui.Context, w, h float32, label string, fg ui.Color) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Size(w, h).Shrink(0).Center().Radius(radiusControl).Label(label)
	bg := ui.Transparent
	switch {
	case b.Pressed():
		bg = p.pressed
		if fg == p.text {
			fg = p.fluent.textSecondary
		}
	case b.Hovered():
		bg = p.hover
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	return b
}

// transportControls is TransportControl: shuffle, previous, play,
// next and repeat, chrome buttons 40 square that touch. Shuffle and repeat
// on take the accent, with a dot of it under their glyphs; repeating one
// song shows the repeat-one glyph. They are named as the design's are
// (Shuffle, Skip Back, Play or Pause, Skip Forwards, and Do Not Repeat,
// Repeat All or Repeat One as it repeats).
func (a *app) transportControls(c *ui.Context) {
	p := a.pal
	pl := a.pl
	none := pl.Current() == nil
	ui.Row(c.Key("transport")).AlignItems(ui.Center).Children(func() {
		// Previous, play and next are AppBarButtons, which fit their
		// FontIcon to a ContentViewbox 16 tall; shuffle and repeat are
		// buttons with FontIcons at 13, Normal.
		glyph, small := symbolSize(boxedPt(16)), symbolSize(13)
		fg := func(on bool) ui.Color {
			if on {
				return p.accentText
			}
			return p.text
		}
		shuffle := pl.Shuffle()
		b := a.chromeButton(c.Key("shuffle"), transportButton, transportButton, T("Shuffle"), fg(shuffle)).Checked(shuffle)
		b.Children(func() { a.dotted(c, atWeight(iconShuffle, symbolRegular), small, shuffle) })
		if b.Clicked() {
			pl.ToggleShuffle()
		}

		// Nothing to play, their commands can't run: disabled.
		b = a.chromeDisabled(a.chromeButton(c.Key("prev"), transportButton, transportButton, T("Skip Back"), p.text), none)
		b.Children(func() { ui.Icon(c, iconPrev).Size(glyph, glyph) })
		if b.Clicked() {
			pl.Prev()
		}
		// Named for what it does, as TransportControl_PlayPauseStop is.
		playLabel := T("Play")
		if pl.Playing() {
			playLabel = T("Pause")
		}
		b = a.chromeDisabled(a.chromeButton(c.Key("play"), transportButton, transportButton, playLabel, p.text), none)
		b.Children(func() { playPause(c, b, pl.Playing(), glyph) })
		if b.Clicked() {
			pl.TogglePlay()
		}
		b = a.chromeDisabled(a.chromeButton(c.Key("next"), transportButton, transportButton, T("Skip Forwards"), p.text), none)
		b.Children(func() { ui.Icon(c, iconNext).Size(glyph, glyph) })
		if b.Clicked() {
			pl.Next()
		}

		// RepeatButton is named for how it repeats.
		repeat, icon, label := pl.Repeat() != player.RepeatOff, iconRepeat, T("Do Not Repeat")
		switch pl.Repeat() {
		case player.RepeatAll:
			label = T("Repeat All")
		case player.RepeatOne:
			icon, label = iconRepeat1, T("Repeat One")
		}
		b = a.chromeButton(c.Key("repeat"), transportButton, transportButton, label, fg(repeat)).Checked(repeat)
		b.Children(func() { a.dotted(c, atWeight(icon, symbolRegular), small, repeat) })
		if b.Clicked() {
			pl.CycleRepeat()
		}
	})
}

// dotted is the glyph of shuffle or repeat, size across, with the dot of
// the accent 3 across right under it while on (ShuffleButtonDot,
// RepeatButtonDot).
func (a *app) dotted(c *ui.Context, icon *ui.SVG, size float32, on bool) {
	ui.Box(c).Size(size, size).Children(func() {
		ui.Icon(c, icon).Size(size, size)
		if on {
			ui.Box(c).Absolute().Top(size).Left((size-3)/2).Size(3, 3).Radius(1.5).Background(a.pal.accentText)
		}
	})
}

// sideToggles are the lyrics and the queue, MainPage's LyricsToggleButton
// and PlayQueueToggleButton: chrome toggles 44 by 32, their glyphs
// ChromeSymbolFontIconStyle's 16, which show them in the pane along the
// right, or close it. Both stay enabled, as the design disables them
// only under modal content: the lyrics say there is no song to show.
func (a *app) sideToggles(c *ui.Context) {
	toggle := func(key string, icon *ui.SVG, label string, pane int) {
		b := a.chromeToggle(c.Key(key), chromeToggleWidth, chromeToggleH, label, a.sidePane == pane)
		b.Children(func() { ui.Icon(c, icon).Size(symbolSize(16), symbolSize(16)) })
		if b.Clicked() {
			a.toggleSidePane(pane)
		}
	}
	toggle("lyrics", iconLyrics, T("Lyrics"), sideLyrics)
	toggle("queue", iconQueue, T("Queue"), sideQueue)
}

// chromeToggle is ChromeToggleButtonStyle as MainPage's toggles override
// it: w by h, transparent at rest and SubtleFillColorSecondary under the
// pointer, ControlFillColorTertiary pressed, its glyph secondary text
// then; checked, it is WinUI's checked ToggleButton, filled with the
// accent (AccentFillColorDefault, Secondary under the pointer, Tertiary
// pressed) round a glyph of TextOnAccentFillColorPrimary, Secondary
// pressed.
func (a *app) chromeToggle(c *ui.Context, w, h float32, label string, on bool) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Size(w, h).Shrink(0).Center().Radius(radiusControl).Label(label).Checked(on)
	bg, fg := ui.Transparent, p.text
	switch {
	case on && b.Pressed():
		bg, fg = p.accentPressed, p.fluent.textOnAccentSecondary
	case on && b.Hovered():
		bg, fg = p.accentHover, p.onAccent
	case on:
		bg, fg = p.accent, p.onAccent
	case b.Pressed():
		bg, fg = p.fluent.controlFillPressed, p.fluent.textSecondary
	case b.Hovered():
		bg = p.hover
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	return b
}

// chromeDisabled disables b, a chrome button, as the design's chrome
// styles draw one disabled: transparent, its glyph TextFillColorDisabled,
// rather than at half its opacity.
func (a *app) chromeDisabled(b ui.Element, off bool) ui.Element {
	b.Disabled(off)
	if off {
		b.DimDisabled(false).Background(ui.Transparent).TextColor(a.pal.fluent.textDisabled)
	}
	return b
}

// toggleSidePane shows pane along the right, or closes it if it shows.
func (a *app) toggleSidePane(pane int) {
	if a.sidePane == pane {
		a.sidePane = sideNone
	} else {
		a.sidePane = pane
	}
}

// lcdTicker is what the now-playing display keeps of its ticker tapes:
// how many times they have been asked to run, as the pointer came over it,
// and whether the pointer was over it.
type lcdTicker struct {
	run     uint64
	hovered bool
}

// lcd is the now-playing display, NowPlayingControl: the cover at its
// start, which switches to the mini player, and the rest, which opens the
// full-screen player when clicked; the title, its heart after it,
// and the artist, centered, each scrolling to show what doesn't fit; the
// times at its foot as the pointer is over it; and the progress along its
// foot, or a sweep while the track loads. Nothing playing, it shows an
// empty cover and a note.
func (a *app) lcd(c *ui.Context) {
	p := a.pal
	pl := a.pl
	tr := pl.Current()
	lcd := ui.Row(c.Key("lcd")).Grow(1).MinWidth(260).MaxWidth(780).Margin(5, 0, 5, 0).AlignItems(ui.Stretch).
		Background(p.design.lcd).Border(1, p.design.separator).Radius(radiusControl).Clip()
	hovered := lcd.Hovered()
	// The tapes run again as the pointer comes over the display.
	tick := ui.Local(lcd, "ticker", func() lcdTicker { return lcdTicker{} })
	if hovered && !tick.hovered {
		tick.run++
	}
	tick.hovered = hovered
	lcd.Children(func() {
		a.lcdArtwork(c, tr)
		text := ui.ButtonBase(c.Key("lcd-text")).Grow(1).MinWidth(0).FocusRing(false)
		if tr != nil {
			text.Label(T("Open Now Playing"))
			if text.Clicked() {
				a.openFullScreenPlayer()
			}
		}
		text.Children(func() {
			if tr == nil {
				// Where the design shows its logo.
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().TextColor(p.faint).Children(func() {
					ui.Icon(c, iconNote).Size(20, 20)
				})
				return
			}
			a.lcdTitles(c, tr, tick.run)
			a.lcdFavoriteButton(c.Key("favorite"), tr)
			a.lcdAudioBadge(c.Key("audio-badge"))
			a.lcdTimes(c, text, hovered)
			if pl.Loading() {
				a.lcdLoading(c)
			} else {
				a.lcdScrubber(c.Key("lcd-scrub"), &a.barScrub).Absolute().Left(0).Right(0).Bottom(0)
			}
		})
	})
}

// lcdArtwork is the display's cover, lcdArt wide and as tall as the
// display, a separator at its end: under the pointer it dims, showing
// the mini player's glyph, which it switches to.
func (a *app) lcdArtwork(c *ui.Context, tr *music.Track) {
	p := a.pal
	if tr == nil {
		// PlaceHolderArtwork.
		ui.Box(c).Width(lcdArt).Shrink(0).Background(p.design.pane).BorderWidth(0, 1, 0, 0).BorderColor(p.design.separator).
			Center().TextColor(p.faint).Children(func() { ui.Icon(c, iconNote).Size(18, 18) })
		return
	}
	b := ui.ButtonBase(c.Key("lcd-art")).Width(lcdArt+1).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(p.design.separator).
		Center().Clip().FocusRing(false).Label(T("Switch to Mini Player"))
	over := float32(0)
	if b.Hovered() || b.Focused() {
		over = 1
	}
	over = b.AnimateTo("over", over, fluentFast)
	b.Children(func() {
		a.cover(c, tr.Album.ImageURL, 120, lcdArt, 0)
		if over > 0.01 {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Opacity(over).
				Background(p.design.hoverUI).TextColor(white).Children(func() {
				ui.Icon(c, atWeight(iconMenuMiniPlayer, symbolRegular)).Size(symbolSize(16), symbolSize(16))
			})
		}
	})
	if b.Clicked() {
		a.openMiniPlayer()
	}
}

// lcdTitles are the title and the artist, two rows 18 tall from 4 down,
// centered, the title semibold with its heart after it; what the track is
// waiting on shows in place of the artist. Another track's come in from
// below. run runs their tapes again.
func (a *app) lcdTitles(c *ui.Context, tr *music.Track, run uint64) {
	p := a.pal
	pl := a.pl
	sub, subColor := tr.ArtistNames(), p.muted
	if sub == "" {
		sub = tr.Album.Name
	}
	// Loading shows in the sweep along the foot; an error, which nothing
	// else would tell, in the artist's place.
	if pl.Err() != "" && !pl.Loading() {
		sub, subColor = pl.Err(), p.fluent.critical
	}
	ui.Column(c.Key("titles:" + tr.Source + ":" + tr.ID)).Absolute().Top(4).Left(6).Right(6).Transition(entrance(12)).Children(func() {
		// The design keeps 66 on either side of the title, where its
		// ActionButton goes, and 54 of the artist.
		ui.Row(c).Height(18).PaddingX(66).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
				tickerTape(c.Key("title"), tr.Name, weightSemibold, p.text, run)
				// ExplicitFontIcon, then the ActionButton, in the 66 after
				// the title.
				action := float32(4)
				if tr.Explicit {
					const glyph = 11
					ui.Box(c.Key("explicit")).Absolute().LeftPercent(100).Top(0).Bottom(0).MarginStart(3).Width(symbolSize(glyph)).
						Center().Opacity(0.65).TextColor(p.text).Label(T("Explicit")).Children(func() {
						ui.Icon(c, iconExplicit).Size(symbolSize(glyph), symbolSize(glyph))
					})
					action += 3 + symbolSize(glyph)
				}
				a.lcdActionButton(c.Key("action"), tr).Absolute().LeftPercent(100).Top(0).Bottom(0).MarginStart(action)
			})
		})
		ui.Row(c).Height(18).PaddingX(54).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			tickerTape(c.Key("artist"), sub, weightRegular, subColor, run)
		})
	})
}

// lcdActionButton is the display's ActionButton,
// right after the title: an accessory button 30 by 18, its "…" in
// ChromeSymbolExtraSmallFontIconStyle (12) and the accent, which opens the
// song's menu, as its object menu.
func (a *app) lcdActionButton(c *ui.Context, tr *music.Track) ui.Element {
	b := a.chromeButton(c, 30, 18, T("More"), a.pal.accentText)
	b.Children(func() { ui.Icon(c, iconMore).Size(symbolSize(12), symbolSize(12)) })
	return fluentMenuButton(c, b, a.pal, a.songItems(tr, ""))
}

// lcdFavoriteButton is the display's FavoriteGlyphButton, in its
// RightButtonsAreaGrid at its top right (margin 1,2): an accessory button,
// padded 6,5,6,6 round a star of ChromeSymbolWeeFontIconStyle (8) in
// secondary text, filled once the song is a favourite, which makes it one
// or not, named Favourite or Undo Favourite as the song menu's item is. A
// source that can't keep favourites shows none.
func (a *app) lcdFavoriteButton(c *ui.Context, tr *music.Track) {
	lib := a.trackLib(tr)
	if !lib.canLike(tr) {
		return
	}
	a.wantLike(tr)
	icon, label := iconStar, T("Favourite")
	if a.isLiked(tr) {
		icon, label = iconStarFill, T("Undo Favourite")
	}
	b := a.chromeButton(c, 20, 19, label, a.pal.muted).Absolute().Top(2).Right(1)
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(8), symbolSize(8)) })
	if b.Clicked() {
		a.toggleLike(tr)
	}
}

// lcdAudioBadge is the display's AudioBadgeControl, compact, at its top
// left (margin 1,2): the design's lossless mark, 17.25 by 11, in
// secondary text at MediumHighOpacity, padded as a button (ButtonPadding),
// while the stream playing is lossless. The design's badge opens
// AudioQualityFlyout, whose words are set in code; this one opens nothing.
func (a *app) lcdAudioBadge(c *ui.Context) {
	if st := a.pl.Stream(); st == nil || st.Quality != "lossless" && st.Type != "flac" && st.Type != "wav" {
		return
	}
	ui.Box(c).Absolute().Top(2).Left(1).Padding(5, 11, 6, 11).Opacity(0.8).TextColor(a.pal.muted).
		Label(T("Lossless")).Children(func() {
		ui.Icon(c, iconLossless).Size(17.25, 11)
	})
}

// lcdTimes are where the track is, at the display's foot at its start, and
// how long it has to go, at its end: they fade in as the pointer comes over
// the display, text, and out as it leaves.
func (a *app) lcdTimes(c *ui.Context, text ui.Element, hovered bool) {
	p := a.pal
	pl := a.pl
	to := float32(0)
	if hovered {
		to = 1
		a.tickTimes(c)
	}
	shown := text.AnimateTo("times", to, ui.Animation{Duration: 167 * time.Millisecond})
	if shown <= 0.01 {
		return
	}
	pos := pl.Position()
	ui.Text(c, clock(pos)).Absolute().Left(4).Bottom(6).FontSize(typeCaption).FontFeatures("tnum").
		TextColor(p.text).Opacity(shown).IgnoreInput(true)
	ui.Text(c, "-"+clock(pl.Duration()-pos)).Absolute().Right(2).Bottom(6).FontSize(typeCaption).FontFeatures("tnum").
		TextColor(p.muted).Opacity(shown).IgnoreInput(true)
}

// lcdLoading is IndeterminateAnimation: a gradient along the display's foot,
// 3 tall, whose middle stop sweeps to its start over a second and back.
func (a *app) lcdLoading(c *ui.Context) {
	bar := ui.Box(c.Key("lcd-loading")).Absolute().Left(0).Right(0).Bottom(0).Height(3)
	t := bar.Loop("sweep", 2*time.Second, ui.Linear)
	at := float32(math.Abs(float64(2*t - 1)))
	light, dark := argb("#FFCCCCCC"), argb("#FF888888")
	bar.LinearGradient(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{{Color: light, At: 0}, {Color: dark, At: at}, {Color: light, At: at}, {Color: light, At: 1}}})
}

// Where the display's progress is drawn from, at rest, under the pointer
// and as it's dragged, light and dark (ScrubberControl): its rail
// (ScrubberTrackRect…), what has played (ScrubberDecreaseRect…), and its
// thumb (ScrubberThumb…).
var (
	lcdRailLight  = [3]ui.Color{argb("#FFCECECE"), argb("#FFAAAAAA"), argb("#FF888888")}
	lcdRailDark   = [3]ui.Color{argb("#FF666666"), argb("#FF888888"), argb("#FF555555")}
	lcdFillLight  = [3]ui.Color{argb("#FF676767"), argb("#FF555555"), argb("#FF555555")}
	lcdFillDark   = [3]ui.Color{argb("#FFDDDDDD"), argb("#FFDDDDDD"), argb("#FFDDDDDD")}
	lcdThumbLight = [3]ui.Color{argb("#FF666666"), argb("#FF555555"), argb("#FF333333")}
	lcdThumbDark  = [3]ui.Color{argb("#FF999999"), argb("#FF555555"), argb("#FF000000")}
)

// lcdScrubber is ScrubberControl along the display's foot, 6 tall: a rail
// 3 tall at its foot, filled in its gray as far as the track has played.
// Under the pointer the rail darkens and its thumb shows, a bar 4 by 8
// edged in white. It seeks as scrubber does, where it's let go.
func (a *app) lcdScrubber(c *ui.Context, st *scrubState) ui.Element {
	p := a.pal
	pl := a.pl
	dur := pl.Duration().Seconds()
	if !st.active && !st.held {
		st.v = pl.Position().Seconds()
	}
	s := ui.SliderBase(c, &st.v, 0, max(dur, 1)).Height(6).FocusRing(false).Label(T("Progress")).Cursor(ui.CursorPointer)
	pressed := a.scrubSeek(st, s, dur)
	hovered := s.Hovered()
	rails, fills, thumbs := lcdRailLight, lcdFillLight, lcdThumbLight
	if p.dark {
		rails, fills, thumbs = lcdRailDark, lcdFillDark, lcdThumbDark
	}
	state := 0
	switch {
	case pressed:
		state = 2
	case hovered:
		state = 1
	}
	rail := s.AnimateColor("rail", rails[state], fluentFast)
	fill := s.AnimateColor("fill", fills[state], fluentFast)
	knob := thumbs[state]
	thumb := float32(0)
	if hovered || pressed {
		thumb = 1
	}
	thumb = s.AnimateTo("thumb", thumb, fluentFast)
	s.Draw(func(pt *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pl.Position().Seconds()
		}
		frac := float32(0)
		if dur > 0 {
			frac = float32(min(1, max(0, at/dur)))
		}
		const h = 3
		y := r.Y + r.H - h
		head := r.X + r.W*frac
		pt.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: h}, rail, 0)
		pt.Fill(ui.Rect{X: r.X, Y: y, W: head - r.X, H: h}, fill, 0)
		if thumb > 0.01 {
			k := ui.Rect{X: head - 2, Y: r.Y + r.H - 8, W: 4, H: 8}
			pt.Fill(k, knob.Alpha(thumb), 0)
			pt.Stroke(k, white.Alpha(thumb), 0, 1)
		}
		if pl.Playing() && !st.active && dur > 0 {
			// Again when the fill has moved a pixel of the screen.
			perPixel := dur / float64(r.W*pt.Scale())
			pt.After(max(16*time.Millisecond, secs(perPixel)))
		}
	})
	return s
}

// tickerTape is TickerTapeControl: text in caption type, weight and color,
// all of it while it fits. What doesn't fit scrolls into view after a
// second, over three, and back after another, each time run changes and
// as the tape first shows; its edges fade where text is hidden past them.
func tickerTape(c *ui.Context, text string, weight int, color ui.Color, run uint64) ui.Element {
	tape := ui.Row(c).Shrink(1).MinWidth(0).ClipX()
	var t ui.Element
	tape.Children(func() {
		t = ui.Text(c, text).FontSize(typeCaption).FontWeight(weight).TextColor(color).NoWrap().Shrink(0)
	})
	w := tape.LayoutBounds().W
	over := t.LayoutBounds().W - w
	if over < 0.5 || w <= 0 {
		return tape
	}
	v := tape.Keyframes("tick", tickerFrames, ui.KeyframeOptions{Run: run, Delay: time.Second})
	t.Translate(-over*v, 0)
	// LinearGradientWidth: 20 at either edge, as much as is hidden there.
	const edge = 20
	black := ui.RGB(0, 0, 0)
	start, end := min(1, v*over/edge), min(1, (1-v)*over/edge)
	tape.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: black.Alpha(1 - start), At: 0}, {Color: black, At: edge / w},
		{Color: black, At: 1 - edge/w}, {Color: black.Alpha(1 - end), At: 1},
	}})
	return tape
}

// tickerFrames take a ticker tape from its start to its end, as far as it
// overflows, and back.
var tickerFrames = []ui.Keyframe{
	{At: 0, Value: 0},
	{At: 3 * time.Second, Value: 1, Ease: ui.EaseInOut},
	{At: 4 * time.Second, Value: 1},
	{At: 7 * time.Second, Value: 0, Ease: ui.EaseInOut},
}
