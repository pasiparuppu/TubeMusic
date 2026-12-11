package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/player"
)

// palette holds the app's colors, for the light and the dark appearance.
type palette struct {
	dark     bool
	fluent   fluentColors
	design   designColors // the design's own colors (design.go)
	bg       ui.Color     // the content's background
	sidebar  ui.Color     // under the sidebar where no material shows
	text     ui.Color
	muted    ui.Color
	faint    ui.Color
	hairline ui.Color
	// Subtle controls and rows, as WinUI's NavigationViewItem and
	// MenuFlyoutItem: hovered, SubtleFillColorSecondary; pressed, a little
	// less, SubtleFillColorTertiary; selected as hovered, and lighter again
	// when a selected one is hovered. hover also fills placeholders.
	hover, pressed          ui.Color
	selected, selectedHover ui.Color
	accent                  ui.Color // what accent buttons and checked controls fill with
	accentText              ui.Color // the accent as text takes it, readable on bg
	// accentHover and accentPressed fill accent controls as they're
	// hovered and pressed (AccentFillColorSecondary and Tertiary).
	accentHover, accentPressed ui.Color
	onAccent                   ui.Color
	cardShade                  ui.Color
}

// useFluent dresses the theme's own controls in Fluent's colors and type
// and the design's accent: left alone, they stay MyGo's. Accent buttons
// take AccentFillColorSecondary under the pointer and Tertiary as they're
// pressed, as WinUI's do.
func useFluent(t *ui.Theme, p palette) {
	f := p.fluent
	t.Font, t.Radius = fluentFont, radiusControl
	t.Accent, t.AccentText = p.accent, p.onAccent
	t.AccentHover, t.AccentPressed = p.accentHover, p.accentPressed
	t.Surface, t.SurfaceHover, t.SurfacePressed = f.controlFill, f.controlFillHover, f.controlFillPressed
	t.Border = f.controlStroke
	t.Text, t.TextMuted = f.textPrimary, f.textSecondary
	t.Danger, t.Warning, t.Success = f.critical, f.caution, f.success
	t.Focus = f.focusOuter
}

// paletteFor returns the app's colors for the theme's appearance: Windows
// 11's, as the design overrides them, in its own accent (not the
// desktop's). The page is ContentAreaBackgroundBrush, opaque so that what
// scrolls under its bars fades.
func paletteFor(t *ui.Theme) palette {
	f, shade := fluentLight, ui.RGBA(0, 0, 0, 0.16)
	if t.Dark {
		f, shade = fluentDark, ui.RGBA(0, 0, 0, 0.45)
	}
	d := designFor(t.Dark)
	return palette{
		dark:          t.Dark,
		fluent:        f,
		design:        d,
		bg:            d.content,
		sidebar:       d.pane,
		text:          d.textPrimary,
		muted:         d.textSecondary,
		faint:         d.textTertiary,
		hairline:      f.divider,
		hover:         f.subtleSecondary,
		pressed:       f.subtleTertiary,
		selected:      f.subtleSecondary,
		selectedHover: f.subtleTertiary,
		accent:        f.accent,
		accentText:    f.accent,
		accentHover:   f.accentHover,
		accentPressed: f.accentPressed,
		onAccent:      f.textOnAccent,
		cardShade:     shade,
	}
}

// iconButton is a borderless button showing an icon, which a soft circle
// marks under the pointer and which gives a little as it is pressed.
func iconButton(c *ui.Context, icon *ui.SVG, size float32, color ui.Color, label string) ui.Element {
	b := roundButton(c, size, color, label)
	b.Children(func() { ui.Icon(c, icon).Size(size, size) })
	return b
}

// playButton is the icon button that plays and pauses, its icon turning
// from one into the other.
func playButton(c *ui.Context, playing bool, size float32, color ui.Color) ui.Element {
	b := roundButton(c, size, color, T("Play/Pause")).Radius(999)
	b.Children(func() { playPause(c, b, playing, size) })
	return b
}

// playPause draws the icon of b, a button that plays and pauses: as it
// goes from one to the other, the icon going shrinks and fades as the one
// coming grows in, with a little spring.
func playPause(c *ui.Context, b ui.Element, playing bool, size float32) {
	to := float32(0)
	if playing {
		to = 1
	}
	v := b.AnimateTo("playing", to, ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.3}})
	ui.Box(c).Size(size, size).Children(func() {
		for _, icon := range []struct {
			svg   *ui.SVG
			shown float32
		}{{iconPlay, 1 - v}, {iconPause, v}} {
			if icon.shown <= 0.01 {
				continue
			}
			s := 0.4 + 0.6*icon.shown
			ui.Icon(c, icon.svg).Absolute().Top(0).Left(0).Size(size, size).Scale(s, s).Opacity(min(icon.shown, 1))
		}
	})
}

// fluentFast is how long a control takes to show it's hovered or pressed,
// WinUI's ControlFasterAnimationDuration.
var fluentFast = ui.Animation{Duration: 83 * time.Millisecond}

// roundButton is the button of iconButton, without its icon: one of the
// design's round buttons (RoundButtonSize and RoundButtonCornerRadius:
// a 16 icon makes one 32 across, a 24 one 40) in its ChromeButtonStyle:
// clear, ChromeButtonBackgroundPointerOver (SubtleFillColorSecondary)
// under the pointer and ButtonBackgroundPressed (ControlFillColorTertiary)
// as it's pressed, when its icon dims as secondary text is to primary,
// over ControlFasterAnimationDuration.
func roundButton(c *ui.Context, size float32, color ui.Color, label string) ui.Element {
	f := fluentLight
	if c.Theme().Dark {
		f = fluentDark
	}
	b := ui.ButtonBase(c).Size(size+16, size+16).Center().Radius((size + 16) / 2).Label(label)
	bg, fg := ui.Transparent, color
	switch {
	case b.Pressed():
		bg, fg = f.controlFillPressed, color.Alpha(0.6)
	case b.Hovered():
		bg = f.subtleSecondary
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	return b
}

// accentButton is WinUI's AccentButton: filled with the accent,
// AccentFillColorSecondary under the pointer and Tertiary as it's pressed,
// when its label takes TextOnAccentFillColorSecondary, edged
// with AccentControlElevationBorder, darker at its foot, but for as it's
// pressed. Disabled, it's gray, its label too.
func accentButton(c *ui.Context, icon *ui.SVG, label string, p palette, disabled bool) ui.Element {
	f := p.fluent
	b := fluentButton(c, icon, label).Disabled(disabled)
	bg, text := p.accent, p.onAccent
	switch {
	case disabled:
		bg, text = f.accentDisabled, f.textOnAccentDisabled
	case b.Pressed():
		bg, text = p.accentPressed, f.textOnAccentSecondary
	case b.Hovered():
		bg = p.accentHover
	}
	if !disabled && !b.Pressed() {
		b.Border(1, f.onAccentStroke).BorderLinearGradient(elevation(32, f.onAccentStrokeSecondary, f.onAccentStroke, false))
	}
	return b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", text, fluentFast))
}

// standardButton is WinUI's standard button: ControlFillColorDefault on the
// page, Secondary under the pointer and Tertiary as it's pressed, when its
// label dims; edged with ControlElevationBorder, which takes a lighter top
// in the dark and a darker foot in the light, and as it's pressed with
// ControlStrokeColorDefault alone.
func standardButton(c *ui.Context, icon *ui.SVG, label string, p palette) ui.Element {
	return standardButtonOf(c, icon, label, p, false)
}

// textButton is a standard button of a label alone, disabled if disabled:
// ControlFillColorDisabled, its label in TextFillColorDisabled.
func textButton(c *ui.Context, label string, p palette, disabled bool) ui.Element {
	return standardButtonOf(c, nil, label, p, disabled)
}

func standardButtonOf(c *ui.Context, icon *ui.SVG, label string, p palette, disabled bool) ui.Element {
	f := p.fluent
	b := fluentButton(c, icon, label).Disabled(disabled)
	bg, text := f.controlFill, p.text
	switch {
	case disabled:
		bg, text = f.controlFillDisabled, f.textDisabled
	case b.Pressed():
		bg, text = f.controlFillPressed, p.muted
	case b.Hovered():
		bg = f.controlFillHover
	}
	b.Border(1, f.controlStroke)
	if !b.Pressed() && !disabled {
		b.BorderLinearGradient(elevation(32, f.controlStrokeSecondary, f.controlStroke, p.dark))
	}
	return b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", text, fluentFast))
}

// fluentButton is the frame of WinUI's buttons, without their colors: 32
// tall, padded 11 at the sides, with corners of a control, holding an icon
// and a label in body text, centered.
func fluentButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Height(32).PaddingX(11).Gap(8).Radius(radiusControl).AlignItems(ui.Center).Justify(ui.Center)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(16, 16)
		}
		ui.Text(c, label).FontSize(typeBody).FontWeight(weightRegular).SingleLine()
	})
	return b
}

// elevation is the border of a control h tall, as WinUI's elevation
// brushes paint it: edge along one DIP at its top (top) or its foot,
// fading over two more into rest, which takes the other sides.
func elevation(h float32, edge, rest ui.Color, top bool) ui.LinearGradient {
	a, b := 1/h, 3/h
	if top {
		return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{stop(edge, 0), stop(edge, a), stop(rest, b), stop(rest, 1)}}
	}
	return ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{stop(rest, 0), stop(rest, 1-b), stop(edge, 1-a), stop(edge, 1)}}
}

// stop is a color of a gradient at its place along it.
func stop(c ui.Color, at float32) ui.GradientStop { return ui.GradientStop{Color: c, At: at} }

// rowFill is what fills a subtle row, as WinUI's NavigationViewItem: b as
// it's hovered or pressed, and whether it's the one selected.
func rowFill(b ui.Element, p palette, selected bool) ui.Color {
	switch {
	case selected && b.Pressed():
		return p.selected
	case selected && b.Hovered():
		return p.selectedHover
	case selected:
		return p.selected
	case b.Pressed():
		return p.pressed
	case b.Hovered():
		return p.hover
	}
	return ui.Transparent
}

// textField dresses field, h tall, as WinUI's TextBox: ControlFillColor
// Default, Secondary under the pointer and InputActive with the focus;
// edged with ControlStrokeColorDefault over a foot of ControlStrongStroke,
// which, with the focus, is two DIPs of the accent.
func textField(field ui.Element, p palette, h float32, focused bool) ui.Element {
	f := p.fluent
	bg, foot, w := f.controlFill, f.controlStrongStroke, float32(1)
	switch {
	case focused:
		bg, foot, w = f.inputActive, p.accent, 2
	case field.Hovered():
		bg = f.controlFillHover
	}
	at := 1 - w/h
	return field.Radius(radiusControl).Background(bg).BorderWidth(1, 1, w, 1).
		BorderLinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{stop(f.controlStroke, 0), stop(f.controlStroke, at), stop(foot, at), stop(foot, 1)}})
}

// fluentTip shows s by e as WinUI's ToolTip does, as the pointer rests on
// it or the keyboard focus comes to it: SystemChromeMediumLow, edged with
// SurfaceStrokeColorFlyout, in caption type, padded 9 at the sides, 6 over
// it and 8 under, with corners of a control. It describes e to assistive
// technology, and returns it.
func fluentTip(c *ui.Context, e ui.Element, s string, p palette) ui.Element {
	f := p.fluent
	fill := ui.Hex("#f2f2f2")
	if p.dark {
		fill = ui.Hex("#2b2b2b")
	}
	ui.TooltipBase(c, e, func(tip ui.Element) {
		tip.AttachTo(e, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 8, 0).MaxWidth(320).Padding(6, 9, 8, 9).
			Radius(radiusControl).Background(fill).Border(1, f.flyoutStroke).Shadow(0, 4, 8, 0, f.shadow).TextColor(p.text)
		tip.Children(func() { ui.Text(c, s).FontSize(typeCaption) })
	})
	return e.Description(s)
}

// textBox is WinUI's TextBox: a field 32 tall of body text, padded as
// TextControlThemePadding, dressed as textField says.
func textBox(c *ui.Context, value *string, p palette) ui.Element {
	in := ui.TextInputBase(c, value).Height(32).Padding(5, 10, 6, 10).FontSize(typeBody).TextColor(p.text)
	return textField(in, p, 32, in.Focused())
}

// fieldButton is a button inside a field, as AutoSuggestBox's delete and
// query buttons: subtle, 30 by 24, its icon 12 in secondary text.
func fieldButton(c *ui.Context, icon *ui.SVG, label string, p palette) ui.Element {
	b := ui.ButtonBase(c).Size(30, 24).Center().Radius(radiusControl).KeepFocus().FocusRing(false).Label(label)
	fg := p.muted
	if b.Pressed() {
		fg = p.faint
	}
	b.Background(rowFill(b, p, false)).TextColor(fg)
	b.Children(func() { ui.Icon(c, atWeight(icon, symbolRegular)).Size(12, 12) })
	return b
}

// symbolIn is icon as the design's FontIcon of pt, centered on a column
// box across, which it may overhang, so what follows stays where it was.
func symbolIn(c *ui.Context, icon *ui.SVG, pt, box float32) ui.Element {
	s := symbolSize(pt)
	o := (box - s) / 2
	return ui.Icon(c, icon).Size(s, s).Margin(o, o, o, o).Shrink(0)
}

// fluentSwitch is WinUI's ToggleSwitch: a track 40 by 20, outlined with
// ControlStrongStroke while off with a knob of secondary text, filled with
// the accent while on (AccentFillColorSecondary hovered, Tertiary pressed)
// with a knob of TextOnAccentFillColorPrimary on it; the knob grows from 12 to 14
// under the pointer, and stretches to 17 as it's pressed. The knob crosses
// over ControlNormalAnimationDuration, decelerating, and grows over
// ControlFasterAnimationDuration.
func fluentSwitch(c *ui.Context, on *bool, disabled bool, p palette) ui.Element {
	f := p.fluent
	sw := ui.SwitchBase(c, on).Size(40, 20).Radius(10).Disabled(disabled).FocusRing(true)
	pos := sw.AnimateTo("on", b2f(*on), fluentNormal)
	offFill, offEdge, offKnob := f.controlAltSecondary, f.controlStrongStroke, f.textSecondary
	onFill, onKnob := p.accent, p.onAccent
	kw, kh := float32(12), float32(12)
	switch {
	case disabled:
		offFill, offEdge, offKnob = ui.Transparent, f.strongStrokeDisabled, f.textDisabled
		onFill, onKnob = f.accentDisabled, f.textOnAccentDisabled
	case sw.Pressed():
		offFill, onFill = f.controlAltQuarternary, p.accentPressed
		kw, kh = 17, 14
	case sw.Hovered():
		offFill, onFill = f.controlAltTertiary, p.accentHover
		kw, kh = 14, 14
	}
	kw = sw.Animate("kw", kw, fluentFast.Duration)
	kh = sw.Animate("kh", kh, fluentFast.Duration)
	sw.Background(offFill.Mix(onFill, pos)).Border(1, offEdge.Mix(onFill, pos))
	// The knob's center goes from 10 to 30; stretched, it keeps clear of
	// the ends.
	x := min(max(10+20*pos-kw/2, 4), 36-kw) - 1
	sw.Children(func() {
		ui.Box(c).Absolute().Left(x).Top((18-kh)/2).Size(kw, kh).Radius(kh / 2).Background(offKnob.Mix(onKnob, pos)).PassThrough()
	})
	return sw
}

// fluentCheckbox is WinUI's CheckBox, toggling *on, with label: at least
// 32 tall, a box of 20 with a control's corners, 8 before its label in
// Body. Off, it's ControlAltFillColorSecondary edged with
// ControlStrongStroke, Tertiary under the pointer and Quarternary pressed;
// on, the accent's, with a check of the text on it.
func fluentCheckbox(c *ui.Context, on *bool, label string, p palette) ui.Element {
	f := p.fluent
	cb := ui.CheckboxBase(c, on).MinHeight(32).AlignItems(ui.Center).Gap(8).FocusRing(true).Label(label)
	fill, edge := f.controlAltSecondary, f.controlStrongStroke
	switch {
	case *on && cb.Pressed():
		fill, edge = p.accentPressed, p.accentPressed
	case *on && cb.Hovered():
		fill, edge = p.accentHover, p.accentHover
	case *on:
		fill, edge = p.accent, p.accent
	case cb.Pressed():
		fill = f.controlAltQuarternary
	case cb.Hovered():
		fill = f.controlAltTertiary
	}
	cb.Children(func() {
		ui.Box(c).Size(20, 20).Radius(radiusControl).Background(cb.AnimateColor("fill", fill, fluentFast)).
			Border(1, cb.AnimateColor("edge", edge, fluentFast)).Center().PassThrough().Children(func() {
			if *on {
				ui.Icon(c, iconCheck).Size(12, 12).TextColor(p.onAccent)
			}
		})
		textBody.on(ui.Text(c, label).SingleLine())
	})
	return cb
}

// contentDialog lays out a dialog as WinUI's ContentDialog, as the
// design's AskUserDialog shows one: its title in Subtitle type, 24 over
// its body (ContentDialogTitleMargin's 12 and the 12 of AskUserDialog's
// TitleTemplate), on LayerFillColorAlt, padded 24, and its buttons, 8 apart and
// sharing its width, in a foot of SolidBackgroundFillColorBase that a line
// of CardStroke parts from them; 320 to 548 wide and at least 184 tall
// (ContentDialogMinHeight), with corners of an
// overlay, edged with SurfaceStroke, over SmokeFill. It comes in growing
// from 105% as it fades in, over ControlNormalAnimationDuration, the smoke
// fading in with it, and goes back as it came, faster.
func contentDialog(c *ui.Context, backdrop, panel ui.Element, p palette, title string, body, buttons func()) {
	f := p.fluent
	backdrop.Background(fluentSmoke).Transition(dialogMotion(nil))
	panel.Width(440).MinWidth(320).MaxWidth(548).MinHeight(184).Radius(radiusOverlay).Clip().Background(f.solidBase).
		Border(1, f.surfaceStroke).Shadow(0, 32, 64, 0, f.shadow).
		Transition(dialogMotion(&ui.Motion{Scale: 1.05, Opacity: 0}))
	// The command row keeps to the foot as the panel takes its least height.
	ui.Column(c).Padding(24).Gap(12).Grow(1).Background(f.layerAlt.Over(f.solidBase)).Children(func() {
		ui.Text(c, title).FontSize(typeSubtitle).FontWeight(weightSemibold).LineHeight(28.0/20).Margin(0, 0, 12, 0)
		body()
	})
	ui.Row(c).Padding(24).Gap(8).BorderWidth(1, 0, 0, 0).BorderColor(f.cardStroke).Children(buttons)
}

// dialogMotion is how a dialog and its smoke come and go: from and to
// away, which is a fade when nil, over ControlNormalAnimationDuration on
// the decelerating curve as they come, and over
// ControlFastAnimationDuration on the accelerating one as they go.
func dialogMotion(away *ui.Motion) ui.ElementTransition {
	if away == nil {
		away = &ui.Motion{Opacity: 0}
	}
	return ui.ElementTransition{
		Duration: 250 * time.Millisecond, Ease: fluentDecelerate, Colors: true, Enter: away, Exit: away,
		ExitDuration: 167 * time.Millisecond, ExitEase: fluentAccelerate,
	}
}

// navRowHeight is the height of the rows of a sidebar, WinUI's
// NavigationViewItemOnLeftMinHeight; navIconBox is the width their icons
// center in, NavigationViewIconBoxWidth.
const (
	navRowHeight = 36
	navIconBox   = 40
)

// navRow dresses b as WinUI's NavigationViewItem: 36 tall, an icon box at
// its start and its label after, filled as rowFill says, its label in
// secondary text as it's pressed.
func navRow(c *ui.Context, b ui.Element, p palette, selected bool) ui.Element {
	b.Height(navRowHeight).PaddingEnd(8).Radius(radiusControl).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
	fg := p.text
	if b.Pressed() {
		fg = p.muted
	}
	return b.Background(b.AnimateColor("bg", rowFill(b, p, selected), fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
}

// menuRow dresses b as WinUI's MenuFlyoutItem, with the narrow padding
// menus opened by the pointer take (MenuFlyoutItemThemePaddingNarrow,
// 11,4,11,5): 11 at its sides, 27 tall as the design's measure, its
// parts 12 apart, so that a label after an icon of 16 sits 39 in, as
// MenuFlyoutItemPlaceholderThemeThickness has it. It's filled as rowFill
// says, highlighted as hovered, its label in secondary text as it's
// pressed and in disabled text when it can't be chosen, the colors
// changing over ControlFasterAnimationDuration. menuItem lays out its
// parts.
func menuRow(b ui.Element, p palette, highlighted bool) ui.Element {
	b.Height(27).PaddingX(11).Gap(12).Radius(radiusControl).AlignItems(ui.Center).Justify(ui.Start).Shrink(0)
	bg := rowFill(b, p, false)
	if highlighted && bg == ui.Transparent || b.FocusVisible() {
		bg = p.hover
	}
	fg := p.text
	switch {
	case b.IsDisabled():
		bg, fg = ui.Transparent, p.fluent.textDisabled
	case b.Pressed():
		fg = p.muted
	}
	return b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(fg)
}

// flyout dresses panel as WinUI's MenuFlyoutPresenter and FlyoutPresenter:
// AcrylicInAppFillColorDefault (paneAcrylic), the content behind it blurred,
// edged with SurfaceStrokeColorFlyout, with corners of an overlay and a
// flyout's shadow, its items 4 in from its edges and from each other. It
// comes in from where it's attached, as flyoutMotion says.
func flyout(panel ui.Element, p palette) ui.Element {
	f := p.fluent
	return panel.Padding(4).Gap(4).Radius(radiusOverlay).Background(ui.Transparent).Material(paneAcrylic(p)).
		Border(1, f.flyoutStroke).NoShadow().Shadow(0, 8, 16, 0, f.shadow).Transition(flyoutMotion)
}

// navPill marks the selected item of a sidebar, as WinUI's NavigationView
// does: a bar of the accent 3 by 16 at its leading edge, which grows in
// as the item is chosen. b is the item.
func navPill(c *ui.Context, b ui.Element, p palette, selected bool) {
	to := float32(0)
	if selected {
		to = 1
	}
	v := b.AnimateTo("pill", to, ui.Animation{Spring: ui.SpringOptions{Duration: 250 * time.Millisecond, Bounce: 0}})
	if v <= 0.01 {
		return
	}
	ui.Box(c).Absolute().Left(0).Top((navRowHeight-16)/2).Size(3, 16).Radius(2).Background(p.accent).
		Scale(1, v).Opacity(min(v, 1)).PassThrough()
}

// cover shows an artwork, or a placeholder of the same size while it loads.
func (a *app) cover(c *ui.Context, url string, px int, size, radius float32) ui.Element {
	p := a.pal
	box := ui.Box(c).Size(size, size).Radius(radius).Center()
	bmp := bitmap(a.art.get(sized(url, px), false))
	in := artIn(box, bmp)
	if in < 1 {
		box.Background(p.hover)
	}
	box.Children(func() {
		if in < 1 {
			ui.Icon(c, iconNote).Size(size*0.3, size*0.3).TextColor(p.faint).Opacity(1 - in)
		}
		artImage(c, bmp, radius, in)
	})
	return box
}

// bitmap returns the cover of art, nil while it loads.
func bitmap(art *artwork) *ui.Bitmap {
	if art == nil {
		return nil
	}
	return art.bmp
}

// backdrop returns the blurred cover of art, nil while it loads.
func backdrop(art *artwork) *ui.Bitmap {
	if art == nil {
		return nil
	}
	return art.backdrop
}

// artFade is how an artwork fades in over its placeholder.
var artFade = ui.Animation{Duration: 320 * time.Millisecond}

// artIn returns how far bmp has faded in on el, the element that shows it
// or its placeholder: over a moment once it loads while el shows, and at
// once if it was ready as el first showed.
func artIn(el ui.Element, bmp *ui.Bitmap) float32 {
	if bmp == nil {
		return el.Jump("art", 0)
	}
	return el.AnimateTo("art", 1, artFade)
}

// artImage fills its parent with bmp, its corners rounded by radius, as
// far faded in as in.
func artImage(c *ui.Context, bmp *ui.Bitmap, radius, in float32) {
	if bmp == nil || in <= 0 {
		return
	}
	img := ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Radius(radius)
	if in < 1 {
		img.Opacity(in)
	}
}

// clock formats a duration as minutes and seconds.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// bars draws n bars of an equalizer in r, from the levels of what plays,
// smoothed in st between frames; idle bars rest low.
type barState struct {
	h    [player.Bands]float32
	last time.Time
}

func (st *barState) step(now time.Time, target [player.Bands]float32, live bool) {
	dt := float32(now.Sub(st.last).Seconds())
	if st.last.IsZero() || dt > 0.2 {
		dt = 0.016
	}
	st.last = now
	for i := range st.h {
		tg := target[i]
		if !live {
			tg = 0
		}
		k := float32(18) // rises fast
		if tg < st.h[i] {
			k = 6 // falls slowly
		}
		st.h[i] += (tg - st.h[i]) * min(1, k*dt)
	}
}

// group returns the mean of bands [from, to).
func (st *barState) group(from, to int) float32 {
	var s float32
	for i := from; i < to; i++ {
		s += st.h[i]
	}
	return s / float32(to-from)
}

func drawBars(p *ui.Painter, r ui.Rect, st *barState, n int, color ui.Color, minH float32) {
	gap := r.W / float32(n) * 0.38
	w := (r.W - gap*float32(n-1)) / float32(n)
	per := player.Bands / n
	for i := range n {
		// Shape the response: low bands are loud already.
		v := st.group(i*per, (i+1)*per)
		v = v * v * 1.15
		h := max(minH, min(r.H, r.H*v))
		x := r.X + float32(i)*(w+gap)
		p.Fill(ui.Rect{X: x, Y: r.Y + (r.H-h)/2, W: w, H: h}, color, w/2)
	}
}

// segmented is the design's segmented control, its SearchPageSelector
// ToggleButtons of one width, 2 apart, in a track
// of SelectorBackgroundBrush (SubtleFillColorSecondary) edged 2 wide in the
// same, with corners of a control. Each is WinUI's ToggleButton, 32 tall,
// padded 11 at its sides, its label in body text; the one chosen is
// filled white in the light and black in the dark, TextFillColorTertiary
// under the pointer and Secondary as it's pressed, edged with
// AccentControlElevationBorder; the others are clear, SubtleFillColor
// Tertiary under the pointer and Secondary as they're pressed, edged with
// ControlElevationBorder. Pressed, a label takes secondary text. Fills
// change over ControlFasterAnimationDuration, with no indicator moving. It
// reports whether the user chose another.
func segmented(c *ui.Context, selected *int, labels ...string) bool {
	t := c.Theme()
	f, d := fluentLight, designFor(t.Dark)
	checked := ui.RGB(255, 255, 255)
	if t.Dark {
		f, checked = fluentDark, ui.RGB(0, 0, 0)
	}
	const height, edge, spacing = 32, 2, 2
	width := float32(0)
	for _, l := range labels {
		w, _ := c.MeasureText(0, ui.Span{Text: l, Size: typeBody})
		width = max(width, w+2*11+2)
	}
	before := *selected
	parts := ui.SegmentedBase(c, selected, len(labels))
	parts.Track.Row().Height(height + 2*edge).Padding(edge).Gap(spacing).Radius(radiusControl).
		Background(f.subtleSecondary).AlignItems(ui.Center).Children(func() {
		for i, l := range labels {
			seg := parts.Segment(i).Width(width).Height(height).Center().Radius(radiusControl).FocusRing(true)
			on := i == *selected
			bg, text := ui.Transparent, d.textPrimary
			switch {
			case on && seg.Pressed():
				bg, text = d.textSecondary, d.textSecondary
			case on && seg.Hovered():
				bg = d.textTertiary
			case on:
				bg = checked
			case seg.Pressed():
				bg, text = f.subtleSecondary, d.textSecondary
			case seg.Hovered():
				bg = f.subtleTertiary
			}
			switch {
			case seg.Pressed() && on:
				seg.Border(1, ui.Transparent)
			case seg.Pressed():
				seg.Border(1, f.controlStroke)
			case on:
				seg.Border(1, f.onAccentStroke).BorderLinearGradient(elevation(height, f.onAccentStrokeSecondary, f.onAccentStroke, false))
			default:
				seg.Border(1, f.controlStroke).BorderLinearGradient(elevation(height, f.controlStrokeSecondary, f.controlStroke, t.Dark))
			}
			seg.Background(seg.AnimateColor("bg", bg, fluentFast)).TextColor(text)
			seg.Children(func() { textBody.on(ui.Text(c, l).SingleLine()) })
		}
	})
	return *selected != before
}

// pivotHeaders are the headers of WinUI's Pivot as the design's Info
// Panel shows them (CenterPivotStyle, its HeaderTemplate in BodyEmph): a
// row of them, centered, 48 tall, each padded 12 at its sides, in
// SystemBaseMediumColor (BaseMediumHigh under the pointer and as it's
// pressed), the one showing in BaseHigh over a pipe of the accent 3 tall
// and as wide as its label, 2 above its foot, with corners of 1.5. Its
// headers are tabs (RoleTab in a RoleTabList), chosen by a click; it
// reports whether the user chose another.
func pivotHeaders(c *ui.Context, selected *int, p palette, labels ...string) bool {
	base := ui.RGB(0, 0, 0)
	if p.dark {
		base = ui.RGB(255, 255, 255)
	}
	before := *selected
	ui.Row(c.Key("pivot")).Height(48).Justify(ui.Center).AlignItems(ui.Stretch).Shrink(0).Role(ui.RoleTabList).Children(func() {
		for i, label := range labels {
			on := i == *selected
			b := ui.ButtonBase(c.Key(i)).PaddingX(12).Role(ui.RoleTab).AccessSelected(on).Label(label).FocusRing(true).Radius(radiusControl)
			fg := base.Alpha(0.6)
			switch {
			case b.Pressed() || b.Hovered():
				fg = base.Alpha(0.8)
			case on:
				fg = base
			}
			b.TextColor(fg)
			b.Children(func() {
				ui.Column(c).AlignItems(ui.Stretch).Justify(ui.Center).Children(func() {
					textBodyEmph.on(ui.Text(c, label).SingleLine())
				})
				if on {
					ui.Box(c).Absolute().Left(12).Right(12).Bottom(2).Height(3).Radius(1.5).Background(p.accent).PassThrough()
				}
			})
			if b.Clicked() {
				*selected = i
			}
		}
	})
	return *selected != before
}

// paged is how a list loaded a page at a time is coming along.
type paged struct {
	loaded  bool // whether the first page came
	loading bool
	more    bool   // whether there is a page after those loaded
	err     string // why the last page didn't load
}

// pageFoot ends a list loaded a page at a time, asking next for the next
// page once it is within a screen of coming into view: where the last
// failed, it says so, with a button to try again.
func (a *app) pageFoot(c *ui.Context, pg *paged, next func()) {
	foot := ui.Row(c.Key("foot")).Height(56).Gap(12).Center()
	foot.Children(func() {
		switch {
		case pg.loading:
			// The design's Spinner, small, in tertiary text.
			progressRing(c, 16, a.pal.faint).Label(T("Loading…"))
			ui.Text(c, T("Loading…")).FontSize(typeCaption).TextColor(a.pal.muted)
		case pg.err != "":
			ui.Text(c, pg.err).FontSize(typeCaption).TextColor(a.pal.muted)
			if textButton(c.Key("retry"), T("Retry"), a.pal, false).Clicked() {
				next()
			}
		}
	})
	_, h := c.Size()
	if b := foot.Bounds(); pg.more && !pg.loading && pg.err == "" && b.W > 0 && b.Y < 2*h {
		next()
	}
}
