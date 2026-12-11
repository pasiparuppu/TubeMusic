package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// Controls of the design beyond those of ui_kit.go: its pill buttons, combo
// boxes, menus drawn in the window, expanders and the progress ring.

// The design's button sizes: its pill buttons are pillHeight tall, rounded
// by half of it, and its round ones RoundButtonSize, RoundMediumButtonSize and
// RoundLargeButtonSize across.
const (
	pillHeight        = 36
	roundButtonSmall  = 32
	roundButtonMedium = 40
	roundButtonLarge  = 60
)

// pillStandardButton is the design's pill button: 36 tall
// without an edge, filled with a gray, darker under
// the pointer and lighter as it's pressed, its label in primary text.
func pillStandardButton(c *ui.Context, icon *ui.SVG, label string, p palette) ui.Element {
	f := p.fluent
	b := pillFrame(c, icon, label)
	// ControlAltFillColorTertiary, Quarternary and Secondary in the light;
	// ControlFillColorDefault, Secondary and Tertiary in the dark.
	rest, hover, pressed := f.controlAltTertiary, f.controlAltQuarternary, f.controlAltSecondary
	if p.dark {
		rest, hover, pressed = f.controlFill, f.controlFillHover, f.controlFillPressed
	}
	bg := rest
	switch {
	case b.Pressed():
		bg = pressed
	case b.Hovered():
		bg = hover
	}
	return b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(p.text)
}

// pillFrame is the frame of the pill buttons, without their colors.
func pillFrame(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	b := ui.ButtonBase(c).Height(pillHeight).PaddingX(20).Gap(8).Radius(pillHeight / 2).AlignItems(ui.Center).Justify(ui.Center).Label(label)
	b.Children(func() {
		if icon != nil {
			// ChromeSymbolMediumFontIconStyle: 16, Medium.
			ui.Icon(c, atWeight(icon, symbolMedium)).Size(symbolSize(16), symbolSize(16))
		}
		textBody.on(ui.Text(c, label).SingleLine())
	})
	return b
}

// comboBox is WinUI's ComboBox choosing one of options into *selected: a
// field 32 tall dressed as a standard button (ControlFillColorDefault,
// Secondary hovered, Tertiary pressed with its text secondary, edged with
// ControlElevationBorder), the choice 12 in from its start and a chevron
// of 12 in secondary text 14 from its end, in a column 38 wide, which drops
// a little as it's pressed; as wide as its widest option, at least 64. It
// opens its options over itself, as ComboBox's popup does, the one chosen
// over the box: a flyout at least as wide, edged with
// SurfaceStrokeColorFlyout, its options 4 from its top and foot and 5 from
// its sides, 4 apart, as ComboBoxItem (comboItem). The popup unfolds from
// the box (comboUnfold) and fades in over 383 ms, and fades out over 216
// ms, on the decelerating curve, its OverlayOpening and OverlayClosing
// animations.
func comboBox(c *ui.Context, selected *string, options []string, p palette) ui.Element {
	f := p.fluent
	sel := ui.SelectBase(c, selected)
	// As wide as its widest option, as WinUI sizes it, so it keeps its
	// width as the choice changes.
	widest := float32(0)
	for _, opt := range options {
		w, _ := c.MeasureText(0, ui.Span{Text: opt, Size: typeBody})
		widest = max(widest, w)
	}
	b := sel.Trigger.Height(32).PaddingStart(12).PaddingEnd(14).Gap(12).Radius(radiusControl).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).MinWidth(max(64, 1+12+widest+38+1))
	bg, text := f.controlFill, p.text
	drop := float32(0)
	switch {
	case b.Pressed():
		bg, text, drop = f.controlFillPressed, p.muted, 2
	case b.Hovered():
		bg = f.controlFillHover
	}
	b.Border(1, f.controlStroke)
	if !b.Pressed() {
		b.BorderLinearGradient(elevation(32, f.controlStrokeSecondary, f.controlStroke, p.dark))
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", text, fluentFast))
	drop = b.Animate("drop", drop, fluentFast.Duration)
	b.Children(func() {
		textBody.on(ui.Text(c, *selected).SingleLine().Shrink(1).MinWidth(0))
		ui.Icon(c, atWeight(iconDown, symbolRegular)).Size(12, 12).TextColor(p.muted).Shrink(0).Translate(0, drop)
	})
	width := b.Bounds().W
	// The chosen option's center on the box's: past the popup's edge (1),
	// its top padding (4 + 2) and the options before it, 36 apart.
	at := 0
	for i, opt := range options {
		if opt == *selected {
			at = i
		}
	}
	at = min(at, comboVisible-1)
	sel.Popup(func(panel ui.Element) {
		flyout(panel, p).AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Top(-float32(7+36*at)).
			Padding(6, 5, 6, 5).Gap(4).MinWidth(width).MaxHeight(504).Transition(comboMotion)
		comboUnfold(panel, float32(7+36*at), min(504, float32(36*len(options)+10)))
		for _, opt := range options {
			comboItem(c, sel.Item(opt).Label(opt), p, opt == *selected, func() {
				textBody.on(ui.Text(c, opt).SingleLine().Shrink(1).MinWidth(0))
			})
		}
	})
	return b
}

// comboUnfold unfolds panel, a combo box's popup, from the box, as
// ComboBox's SplitOpenThemeAnimation does: as it opens, it shows only the
// band of the box, at from in it, 32 tall, and its clip opens out from
// there to the whole of it, full tall, over the popup's 383 ms on the
// decelerating curve. Clipped only as it unfolds, its shadow shows once
// it has. full is what it measured the frame before, once it has.
func comboUnfold(panel ui.Element, from, full float32) {
	if h := panel.Bounds().H; h > 0 {
		full = h
	}
	start := ui.Local(panel, "unfold", func() bool { return true })
	if *start {
		*start = false
		panel.Jump("unfold", 0)
	}
	u := panel.AnimateTo("unfold", 1, ui.Animation{Duration: comboMotion.Duration, Ease: comboMotion.Ease})
	if u >= 1 {
		return
	}
	// Beyond its sides, so that its shadow shows there as it unfolds.
	const side = -24
	panel.ClipInset(from*(1-u), side, max(0, full-from-32)*(1-u), side, radiusOverlay)
}

// comboVisible is how many options a combo box's popup shows before it
// scrolls, within its MaxDropDownHeight of 504.
const comboVisible = (504 - 14) / 36

// comboMotion is how a combo box's popup comes and goes: fading in over
// 383 ms and out over 216 ms, both on the decelerating curve, as
// ComboBox's OverlayOpeningAnimation and OverlayClosingAnimation.
var comboMotion = ui.ElementTransition{
	Duration:     383 * time.Millisecond,
	Ease:         fluentDecelerate,
	Enter:        &ui.Motion{Opacity: 0},
	Exit:         &ui.Motion{Opacity: 0},
	ExitDuration: 216 * time.Millisecond,
	ExitEase:     fluentDecelerate,
}

// comboItem dresses item, an option of a comboBox or a row of a list
// choosing one, as ComboBoxItem, and gives it content: 32 tall, padded 11
// at its sides, with corners of 3 (ComboBoxItemCornerRadius), filled as
// rowFill says, the one chosen marked by a pill of the accent 3 by 16 at
// its start.
func comboItem(c *ui.Context, item ui.Element, p palette, chosen bool, content func()) ui.Element {
	item.Height(32).PaddingX(11).Gap(8).Radius(3).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
	bg := rowFill(item, p, chosen)
	if item.Highlighted() && bg == ui.Transparent {
		bg = p.hover
	}
	fg := p.text
	if item.Pressed() {
		fg = p.muted
	}
	item.Background(item.AnimateColor("bg", bg, fluentFast)).TextColor(fg)
	return item.Children(func() {
		if chosen {
			ui.Box(c).Absolute().Left(0).Top(8).Size(3, 16).Radius(1.5).Background(p.accent).PassThrough()
		}
		content()
	})
}

// menuTheme is the theme the menus MyGo draws take, as WinUI's
// MenuFlyout. MyGo lays out the rows of those menus in units of the
// theme's Spacing; at 1 the room it leaves is all but none, and each item's
// Content (fluentItem) draws the MenuFlyoutItem over it, with its fill,
// icon, label and chevron. So that what MyGo draws under that doesn't
// show, its highlight and its text, icons and chevrons are clear. Its
// separators are DividerStrokeColorDefault, 1 over and under them; its
// panel's corners, for the menus that take no flyout panel (PopoverMenu),
// those of an overlay.
func menuTheme(t *ui.Theme, p palette) *ui.Theme {
	m := *t
	f := p.fluent
	m.Background, m.Border = f.flyoutFill, f.divider
	m.Accent, m.AccentText, m.SurfaceHover = ui.Transparent, ui.Transparent, ui.Transparent
	m.Text, m.TextMuted = ui.Transparent, ui.Transparent
	m.FontSize, m.Radius = typeBody, radiusOverlay-2
	m.Spacing = menuSpacing
	return &m
}

// menuSpacing is the Spacing of menuTheme. MyGo pads a row 1.5 units over
// and under it and 2 at its sides, puts its icon (16) 2 before its label,
// the chevron of a submenu (4) 2 after it, and a separator 1 from the rows
// around it and 2 from the panel's sides.
const menuSpacing = 1

// inMenuTheme runs fn, which opens a menu MyGo draws, with menuTheme: the
// menu takes the theme it is opened in. It holds fn in a column of no
// size and out of the layout, which shows nothing.
func inMenuTheme(c *ui.Context, p palette, fn func()) {
	ui.Themed(c, menuTheme(c.Theme(), p)).Absolute().Size(0, 0).Background(ui.Transparent).PassThrough().Children(fn)
}

// fluentMenuButton makes b a menu button whose menu build fills, as
// ui.Menu's function does, with fluentItem and fluentSubmenu, and which
// the window draws as WinUI's MenuFlyout: in the flyout panel, its edge
// 2 from its rows over and under them and none at their sides, and at
// least FlyoutThemeMinWidth (96) wide, coming in from b. Tester.Menu and
// ChooseMenuItem see it as they see the system's. It returns b.
func fluentMenuButton(c *ui.Context, b ui.Element, p palette, build func(m *ui.Menu)) ui.Element {
	return fluentMenuButtonOpen(c, b, p, build, nil)
}

// fluentMenuButtonOpen is fluentMenuButton keeping in *open, when set,
// whether its menu shows: a button shown only under the pointer stays
// while its menu is open, which would close with it.
func fluentMenuButtonOpen(c *ui.Context, b ui.Element, p palette, build func(m *ui.Menu), open *bool) ui.Element {
	inMenuTheme(c, p, func() {
		b.PopoverMenuButton(build, ui.PopoverMenuButtonOptions{Open: open, Panel: func(panel ui.Element) {
			flyout(panel, p).Padding(2, 0).Gap(0).MinWidth(96)
		}})
	})
	return b
}

// fluentContextMenu gives e a context menu, as ContextMenu does, which the
// window draws in menuTheme, its items made with fluentItem and
// fluentSubmenu. MyGo styles its panel itself: the flyout's fill without
// its acrylic, corners of 8, its edge 1 from its rows, and no motion. It
// returns e.
func fluentContextMenu(c *ui.Context, e ui.Element, p palette, build func(m *ui.Menu)) ui.Element {
	inMenuTheme(c, p, func() { e.PopoverMenu(build) })
	return e
}

// fluentItem adds to m an item showing label after icon, or alone when
// icon is nil, which the menus MyGo draws in menuTheme show as menuContent
// says; give every item of a menu with icons one. The system's menus show
// icon by label.
func fluentItem(m *ui.Menu, p palette, icon *ui.SVG, label string) *ui.MenuItem {
	return m.Item(label).Icon(menuIconOf(iconOrBlank(icon))).Content(menuContent(p, icon, label, false))
}

// fluentSubmenu adds to m an item opening the submenu build fills, shown as
// fluentItem's with a chevron at its end.
func fluentSubmenu(m *ui.Menu, p palette, icon *ui.SVG, label string, build func(m *ui.Menu)) *ui.MenuItem {
	return m.Submenu(label, build).Icon(menuIconOf(iconOrBlank(icon))).Content(menuContent(p, icon, label, true))
}

// iconBlank takes the place of an item's icon where it has none, so that
// MyGo gives each row of a menu the same room before its content.
var iconBlank = strokeIcon("")

func iconOrBlank(icon *ui.SVG) *ui.SVG {
	if icon == nil {
		return iconBlank
	}
	return icon
}

// menuContent is the content of an item a menu MyGo draws in menuTheme
// shows: reaching out over the room MyGo leaves around it (menuSpacing) to
// the whole row, 31 tall, it holds the MenuFlyoutItem, 4 in from the
// panel's sides and 2 from the rows over and under it, so that items are
// 4 apart and 7 across a separator: 27 tall (the design's measure, as
// menuRow), padded 11 (MenuFlyoutItemThemePaddingNarrow), its icon of 16
// at its start and its label 12 after it, 39 in, as
// MenuFlyoutItemPlaceholderThemeThickness has it, and a submenu's
// chevron of 12 in secondary text at its end. It's filled with
// SubtleFillColorSecondary as it's highlighted, and its text is disabled
// text when it can't be chosen.
func menuContent(p palette, icon *ui.SVG, label string, submenu bool) func(x ui.MenuItemContent) {
	return func(x ui.MenuItemContent) {
		c := x.Context
		const s = menuSpacing
		end := float32(-2 * s)
		if submenu {
			end = -(2*s + 4*s + 2*s)
		}
		bg, fg, muted := ui.Transparent, p.text, p.muted
		switch {
		case x.Disabled:
			fg, muted = p.fluent.textDisabled, p.fluent.textDisabled
		case x.Highlighted:
			bg = p.hover
		}
		ui.Row(c).Height(31).Margin(-1.5*s, end, -1.5*s, -(2*s+16+2*s)).Padding(2, 4).Children(func() {
			ui.Row(c).Grow(1).Height(27).PaddingX(11).Gap(12).Radius(radiusControl).AlignItems(ui.Center).
				Background(bg).TextColor(fg).Children(func() {
				if icon != nil {
					// ChromeSymbolSmallFontIconStyle, fitted to IconRoot,
					// a Viewbox 16 across.
					symbolIn(c, icon, boxedPt(16), 16).TextColor(fg)
				}
				textBody.on(ui.Text(c, label).SingleLine().TextColor(fg).Grow(1).Shrink(1).MinWidth(0))
				if submenu {
					ui.Icon(c, atWeight(iconForward, symbolRegular)).Size(12, 12).TextColor(muted).Shrink(0)
				}
			})
		})
	}
}

// menuItem fills b, a row of a menu of one's own (MenuBase) that menuRow
// dresses, as MenuFlyoutItem lays out its parts: an icon of 16, or the
// room of one when icon is nil and room is set, as for the items beside
// one with an icon or a check, then the label, then its keyboard
// accelerator in secondary text, 24 after it at the end, and, for an item
// opening a submenu, a chevron of 12.
func menuItem(c *ui.Context, b ui.Element, p palette, icon *ui.SVG, room bool, label, accel string, submenu bool) ui.Element {
	b.Children(func() {
		switch {
		case icon != nil:
			// ChromeSymbolSmallFontIconStyle, fitted to IconRoot, a
			// Viewbox 16 across.
			symbolIn(c, icon, boxedPt(16), 16)
		case room:
			ui.Box(c).Size(16, 16).Shrink(0)
		}
		textBody.on(ui.Text(c, label).SingleLine().Grow(1).Shrink(1).MinWidth(0))
		if accel != "" {
			textCallout.on(ui.Text(c, accel).SingleLine().TextColor(p.muted).Shrink(0).MarginStart(24))
		}
		if submenu {
			ui.Icon(c, atWeight(iconForward, symbolRegular)).Size(12, 12).TextColor(p.muted).Shrink(0).MarginStart(12)
		}
	})
	return b
}

// menuSeparator is MenuFlyoutSeparator, between the items of a flyout: a
// line of DividerStrokeColorDefault across it, edge to edge.
func menuSeparator(c *ui.Context, p palette) ui.Element {
	// MenuFlyoutSeparatorThemePadding is 1 over and under it, inside the
	// items' margins of 2: 7 from item to item across it, of which the
	// flyout's gaps are 8.
	return ui.Box(c).Height(1).Margin(-1, -4).Background(p.fluent.divider).Shrink(0)
}

// flyoutMotion is how a flyout comes and goes: in from its anchor's side,
// 12 away, fading in over ControlNormalAnimationDuration on WinUI's
// decelerating curve; out fading over a little more than
// ControlFasterAnimationDuration, accelerating.
var flyoutMotion = ui.ElementTransition{
	Duration:     250 * time.Millisecond,
	Ease:         fluentDecelerate,
	Enter:        &ui.Motion{Y: -12, Opacity: 0, Flip: true},
	Exit:         &ui.Motion{Opacity: 0},
	ExitDuration: 120 * time.Millisecond,
	ExitEase:     fluentAccelerate,
}

// settingsExpander is the design's ExpanderSettingContainerStyle: a
// settings card whose header, at least 64 tall, says what it holds, what
// it means and, at its end, what it's set to in secondary text, with a
// chevron that turns as body opens below it, on the page's background
// under a line of CardStroke. A click on the header, Enter or Space opens
// and closes it, as *open says.
func settingsExpander(c *ui.Context, p palette, open *bool, label, desc, current string, body func()) ui.Element {
	card := settingsCard(c, p)
	card.Children(func() {
		parts := ui.CollapsibleBase(c, open)
		h := parts.Trigger.MinHeight(64).PaddingStart(16).PaddingEnd(8).Gap(16).AlignItems(ui.Center).Label(label).
			Radius(radiusControl).FocusRing(true)
		h.Background(h.AnimateColor("bg", rowFill(h, p, false), fluentFast))
		turn := parts.Progress()
		h.Children(func() {
			settingsText(c, p, label, desc)
			if current != "" {
				textCallout.on(ui.Text(c, current).TextColor(p.muted).MaxWidth(250).SingleLine())
			}
			// A button's room, 32 across, holding the chevron.
			ui.Box(c).Size(32, 32).Center().Shrink(0).Children(func() {
				ui.Icon(c, atWeight(iconDown, symbolRegular)).Size(12, 12).TextColor(p.text).Rotate(180 * turn)
			})
		})
		parts.Panel(func() {
			ui.Column(c).Padding(16).Gap(8).Background(settingsPageColor(p)).
				BorderWidth(1, 0, 0, 0).BorderColor(p.fluent.cardStroke).Children(body)
		})
	})
	return card
}

// progressRing is WinUI's ProgressRing as the design's Spinner shows it
// while a page loads: an arc size across, of a stroke a tenth as wide but
// at least 2, turning once a second and a half as it grows to three
// quarters of the ring and shrinks again, in color (TertiaryTextBrush for
// the design's). It paints its turns without building the view.
func progressRing(c *ui.Context, size float32, color ui.Color) ui.Element {
	w := max(2, size/10)
	return ui.Box(c).Size(size, size).Shrink(0).Role(ui.RoleProgress).Draw(func(pt *ui.Painter, r ui.Rect) {
		const period = 1500 * time.Millisecond
		u := float64(pt.Now().UnixNano()%int64(period)) / float64(period)
		length := float32(0.1 + 0.65*(0.5-0.5*math.Cos(2*math.Pi*u)))
		head := float32(u)
		arc := func(from, to float32) {
			var path ui.Path
			path.Circle(r.X+r.W/2, r.Y+r.H/2, (r.W-w)/2).Cap(ui.RoundCap).Trim(from, to)
			pt.StrokePath(&path, w, color)
		}
		if tail := head + length; tail > 1 {
			arc(head, 1)
			arc(0, tail-1)
		} else {
			arc(head, tail)
		}
		pt.After(time.Second / 60)
	})
}
