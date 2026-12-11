package app

import (
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/player"
)

// The equaliser, as the design's EqualizerView: a small window of its
// own, its On switch and its presets along the top, and under them the
// preamp and the ten bands as vertical sliders of ±12 dB, with the buttons
// that make, rename and delete the listener's own presets
// (EditEQPresetDialog) at the end. The player filters what plays as it
// says (player/eq.go).

// eqManual is the preset the equaliser is of once a slider moved: no
// preset, as the design's EQPreset_Manual.
const eqManual = "Manual"

// eqPreset is a preset of the listener's own, kept in the settings.
type eqPreset struct {
	Name   string                  `json:"name"`
	Preamp float64                 `json:"preamp"`
	Gains  [player.EQBands]float64 `json:"gains"`
}

// eqBuiltIn is a preset that comes with the equaliser.
type eqBuiltIn struct {
	name  string
	gains [player.EQBands]float64
}

// eqPresets are the presets that come with the equaliser, by their English
// names, which the settings keep: those of the design's app, flat
// first. Their preamps are 0.
var eqPresets = []eqBuiltIn{
	{N("Flat"), [player.EQBands]float64{}},
	{N("Acoustic"), [player.EQBands]float64{5, 4.9, 3.95, 1.05, 2.15, 1.75, 3.5, 4.1, 3.55, 2.15}},
	{N("Bass Booster"), [player.EQBands]float64{5.5, 4.35, 3.5, 2.5, 1.25, 0, 0, 0, 0, 0}},
	{N("Bass Reducer"), [player.EQBands]float64{-5.5, -4.35, -3.5, -2.5, -1.25, 0, 0, 0, 0, 0}},
	{N("Classical"), [player.EQBands]float64{4.75, 3.75, 3, 2.5, -1.5, -1.5, 0, 2.25, 3.25, 3.75}},
	{N("Dance"), [player.EQBands]float64{3.57, 6.55, 4.99, 0, 1.92, 3.65, 5.15, 4.54, 3.59, 0}},
	{N("Deep"), [player.EQBands]float64{4.95, 3.55, 1.75, 1, 2.85, 2.5, 1.45, -2.15, -3.55, -4.6}},
	{N("Electronic"), [player.EQBands]float64{4.25, 3.8, 1.2, 0, -2.15, 2.25, 0.85, 1.25, 3.95, 4.8}},
	{N("Hip-Hop"), [player.EQBands]float64{5, 4.25, 1.5, 3, -1, -1, 1.5, -0.5, 2, 3}},
	{N("Jazz"), [player.EQBands]float64{4, 3, 1.5, 2.25, -1.5, -1.5, 0, 1.5, 3, 3.75}},
	{N("Latin"), [player.EQBands]float64{4.5, 3, 0, 0, -1.5, -1.5, -1.5, 0, 3, 4.5}},
	{N("Loudness"), [player.EQBands]float64{6, 4, 0, 0, -2, 0, -1, -5, 5, 1}},
	{N("Lounge"), [player.EQBands]float64{-3, -1.5, -0.5, 1.5, 4, 2.5, 0, -1.5, 2, 1}},
	{N("Piano"), [player.EQBands]float64{3, 2, 0, 2.5, 3, 1.5, 3.5, 4.5, 3, 3.5}},
	{N("Pop"), [player.EQBands]float64{-1.5, -1, 0, 2, 4, 4, 2, 0, -1, -1.5}},
	{N("R&B"), [player.EQBands]float64{2.62, 6.92, 5.65, 1.33, -2.19, -1.5, 2.32, 2.65, 3, 3.75}},
	{N("Rock"), [player.EQBands]float64{5, 4, 3, 1.5, -0.5, -1, 0.5, 2.5, 3.5, 4.5}},
	{N("Small Speakers"), [player.EQBands]float64{5.5, 4.25, 3.5, 2.5, 1.25, 0, -1.25, -2.5, -3.5, -4.25}},
	{N("Spoken Word"), [player.EQBands]float64{-3.46, -0.47, 0, 0.69, 3.46, 4.61, 4.84, 4.28, 2.54, 0}},
	{N("Treble Booster"), [player.EQBands]float64{0, 0, 0, 0, 0, 1.25, 2.5, 3.5, 4.25, 5.5}},
	{N("Treble Reducer"), [player.EQBands]float64{0, 0, 0, 0, 0, -1.25, -2.5, -3.5, -4.25, -5.5}},
	{N("Vocal Booster"), [player.EQBands]float64{-1.5, -3, -3, 1.5, 3.75, 3.75, 3, 1.5, 0, -1.5}},
}

// eqBandLabels are what the design writes under its bands
// (Equalizer_Band_32 to Equalizer_Band_16K), and eqBandNames what
// assistive technology hears of them.
var (
	eqBandLabels = [player.EQBands]string{"32", "64", "125", "250", "500", "1K", "2K", "4K", "8K", "16K"}
	eqBandNames  = [player.EQBands]string{"32 Hz", "64 Hz", "125 Hz", "250 Hz", "500 Hz", "1 kHz", "2 kHz", "4 kHz", "8 kHz", "16 kHz"}
)

// eq is what the player's equaliser is set to, as the settings say.
func (s settings) eq() player.EQ {
	return player.EQ{On: s.EQOn, Preamp: s.EQPreamp, Gains: s.EQGains}
}

// eqWindow is the equaliser's window while it's open: one for the app, as
// the design's EqualizerControl is. Main thread only.
var eqWindow *mygo.Window

// eqView is the state of the equaliser's window.
type eqView struct {
	naming  bool      // EditEQPresetDialog shows
	name    string    // the name typed in it
	rename  string    // the preset it renames, or "" to make one
	box     ui.Handle // its field
	unsaved bool      // a slider moved since the settings were kept
}

// openEqualizer shows the equaliser's window, opening it the first time.
func (a *app) openEqualizer() {
	if a.win == nil {
		return // no app to show a window in, as in tests
	}
	if eqWindow != nil {
		eqWindow.Show()
		eqWindow.Focus()
		return
	}
	st := &eqView{}
	opts := mygo.WindowOptions{
		Title: TC("Equaliser", "window"),
		// EqualizerView is 252 tall, and as wide as its parts.
		Width:           eqWidth,
		Height:          eqHeight,
		UseContentSize:  true,
		StateKey:        "equalizer",
		Parent:          a.win,
		DisableResize:   true,
		DisableMaximize: true,
		DisableMinimize: true,
		AutoHideMenuBar: true,
		BackgroundColor: "light-dark(#f9f9f9, #282828)", // the pane's, design.go
		Content:         ui.View(func(c *ui.Context) { a.equalizerView(c, st) }),
	}
	// Off macOS, the window's close button sits over the corner the
	// design keeps clear for it (CaptionButtons), as the view's own.
	if runtime.GOOS != "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHidden
	}
	eqWindow = mygo.NewWindow(opts)
	eqWindow.OnClosed(func() {
		if st.unsaved {
			a.settings.save()
		}
		eqWindow = nil
	})
}

// The equaliser's size: EqualizerView's height, and the width of its parts
// at the normal text scale (TextNormal), 12 + 105 + 426 + 56.
const (
	eqWidth  = 600
	eqHeight = 252
)

// equalizerView is EqualizerView: the switch and the presets over the
// sliders.
func (a *app) equalizerView(c *ui.Context, st *eqView) {
	t := *c.Theme()
	p := paletteFor(&t)
	useFluent(&t, p)
	c.SetTheme(&t)
	c.Root().Background(p.sidebar).TextColor(p.text)
	c.OnShortcut(ui.Cmd, ui.KeyW, func() {
		if eqWindow != nil {
			eqWindow.Close()
		}
	})
	s := &a.settings
	custom := a.eqCustom()
	// The Delete key deletes the listener's preset showing, as the
	// design's DeleteButton's KeyboardAccelerator.
	c.OnShortcut(0, ui.KeyDelete, func() {
		if custom >= 0 && !st.naming {
			a.deleteEQPreset(custom)
		}
	})

	held := false // a slider is being dragged
	ui.Column(c).Fill().Padding(6, 0, 20, 0).Children(func() {
		// The switch and the presets, the end kept clear for the window's
		// buttons.
		ui.Row(c).Margin(8, 20, 8, 20).Height(32).AlignItems(ui.Center).Shrink(0).DragWindow().Children(func() {
			ui.Row(c).Width(160).Shrink(0).Gap(12).AlignItems(ui.Center).Children(func() {
				on := s.EQOn
				if fluentSwitch(c.Key("eq-on"), &on, false, p).Label(TC("Equaliser", "window")).Changed() {
					s.EQOn = on
					a.applyEQ(true)
				}
				state := T("Off")
				if s.EQOn {
					state = TC("On", "equaliser")
				}
				textBody.on(ui.Text(c, state).SingleLine())
			})
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				chosen := a.eqLabel()
				if eqPresetBox(c.Key("eq-presets"), &chosen, a.eqLabels(), p).Label(T("Presets")).Changed() {
					a.chooseEQPreset(chosen)
				}
			})
			ui.Box(c).Width(160).Shrink(0)
		})
		ui.Row(c).Grow(1).PaddingStart(12).AlignItems(ui.Stretch).Children(func() {
			// The preamp, its scale beside it, and "Preamp" under both.
			ui.Column(c).Width(105).Shrink(0).Children(func() {
				ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
					ui.Column(c).Padding(0, 8, 0, 8).Children(func() {
						sl := a.eqSlider(c.Key("preamp"), &s.EQPreamp, T("Preamp"), p)
						if sl.Changed() {
							a.movedEQ(st)
						}
						held = held || sl.Pressed()
					})
					ui.Column(c).Width(50).Shrink(0).Justify(ui.SpaceBetween).AlignItems(ui.End).Margin(0, 0, 8, 0).Children(func() {
						for _, l := range []string{"+12 dB", "0 dB", "-12 dB"} {
							textBody.on(ui.Text(c, l).SingleLine().TextColor(p.text))
						}
					})
				})
				eqText(c, T("Preamp")).AlignSelf(ui.Center)
			})
			// The bands, sharing the room.
			ui.Row(c).Width(426).Shrink(0).AlignItems(ui.Stretch).Children(func() {
				for i := range player.EQBands {
					ui.Column(c.Key(eqBandNames[i])).Grow(1).Basis(0).AlignItems(ui.Center).Children(func() {
						sl := a.eqSlider(c.Key("band"), &s.EQGains[i], eqBandNames[i], p)
						if sl.Changed() {
							a.movedEQ(st)
						}
						held = held || sl.Pressed()
						eqText(c, eqBandLabels[i])
					})
				}
			})
			// Make, rename and delete a preset of one's own.
			ui.Column(c).Width(56).Shrink(0).Padding(0, 12, 8+16, 0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				if eqButton(c.Key("add"), iconPlus, T("New Preset"), p, false).Clicked() {
					st.naming, st.rename, st.name = true, "", ""
				}
				if eqButton(c.Key("rename"), iconRename, T("Rename Preset"), p, custom < 0).Clicked() {
					st.naming, st.rename, st.name = true, s.EQPresets[custom].Name, s.EQPresets[custom].Name
				}
				if eqButton(c.Key("delete"), iconTrash, T("Delete Preset"), p, custom < 0).Margin(10, 0, 0, 0).Clicked() {
					a.deleteEQPreset(custom)
				}
			})
		})
	})
	a.eqPresetDialog(c, st, p)
	// What the sliders moved is kept once they're let go.
	if st.unsaved && !held {
		st.unsaved = false
		s.save()
	}
}

// eqPresetBox is PresetsCombo: comboBox, 200 wide (TextNormal), its
// choice centered in it, as its HorizontalContentAlignment, and its
// options centered in theirs (ComboBoxItemStyleCentered). Its flyout
// opens over it as comboBox's, unfolding from it, and reaches down to the
// window's foot, which is too short to hold the presets, so it scrolls the
// chosen one over the box, as WinUI's ComboBox does where its popup meets
// the screen's edge.
func eqPresetBox(c *ui.Context, selected *string, options []string, p palette) ui.Element {
	f := p.fluent
	sel := ui.SelectBase(c, selected)
	b := sel.Trigger.Width(200).Height(32).PaddingStart(12).PaddingEnd(14).Gap(12).Radius(radiusControl).
		AlignItems(ui.Center)
	bg, text := f.controlFill, p.text
	drop := float32(0)
	switch {
	case b.Pressed():
		bg, text, drop = f.controlFillPressed, p.muted, 2
	case b.Hovered() || sel.Open():
		bg = f.controlFillHover
	}
	b.Border(1, f.controlStroke)
	if !b.Pressed() {
		b.BorderLinearGradient(elevation(32, f.controlStrokeSecondary, f.controlStroke, p.dark))
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", text, fluentFast))
	drop = b.Animate("drop", drop, fluentFast.Duration)
	b.Children(func() {
		textBody.on(ui.Text(c, *selected).SingleLine().TextAlign(ui.Center).Grow(1).Shrink(1).MinWidth(0))
		// DropDownGlyph: Segoe's chevron at 12, Normal, which fills its em.
		ui.Icon(c, atWeight(iconDown, symbolRegular)).Size(12, 12).TextColor(p.muted).Shrink(0).Translate(0, drop)
	})
	sel.Popup(func(panel ui.Element) {
		// Its first option over the box: past the popup's edge (1) and its
		// top padding (6). It reaches down to 11 from the window's foot,
		// as near as MyGo lets it come with its shadow before it moves it
		// up; its list takes all of it but its edges and padding.
		full := eqHeight - 11 - (b.Bounds().Y - 7)
		flyout(panel, p).AttachTo(b, ui.AnchorTopStart, ui.AnchorTopStart).Top(-7).MinWidth(200).
			Padding(6, 5, 6, 5).Transition(comboMotion)
		comboUnfold(panel, 7, full)
		reveal := ui.Local(panel, "reveal", func() bool { return true })
		ui.Scroll(c.Key("list")).MaxHeight(full - 14).Gap(4).Children(func() {
			for _, opt := range options {
				item := comboItem(c, sel.Item(opt).Label(opt), p, opt == *selected, func() {
					textBody.on(ui.Text(c, opt).SingleLine().TextAlign(ui.Center).Grow(1).Shrink(1).MinWidth(0))
				})
				if opt == *selected && *reveal {
					*reveal = false
					item.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
				}
			}
		})
	})
	return b
}

// eqText is EQSliderLabelStyle: body text, on one line, 5 in from its
// sides.
func eqText(c *ui.Context, s string) ui.Element {
	return textBody.on(ui.Text(c, s).SingleLine().MarginX(5))
}

// eqSlider is EQSliderStyle: a vertical slider from -12 to +12 dB, 32 wide,
// with a tick each dB at its right (TickPlacement BottomRight), its track
// left unfilled. Its thumb is WinUI's, its dot of the accent while the
// equaliser is on and of SystemChromeDisabledLowColor while it's off. It
// goes by whole dB, from tick to tick, as the arrows move it (SmallChange);
// a tooltip over its thumb says where it is as it's dragged.
func (a *app) eqSlider(c *ui.Context, value *float64, label string, p palette) ui.Element {
	const knob, track, tick = 20, 4, 4
	f := p.fluent
	s := ui.SliderBase(c, value, -player.EQMaxGain, player.EQMaxGain).Vertical().Step(1).
		Width(32).Grow(1).PaddingY(knob/2).Margin(0, 5, 8, 0).FocusRing(true).Label(label)
	s.Description(eqDB(*value))
	hovered, pressed := s.Hovered(), s.Pressed()
	v := float32((*value + player.EQMaxGain) / (2 * player.EQMaxGain))
	if pressed {
		// Its ThumbToolTip: where it is, over the thumb as it's dragged.
		y := (s.Bounds().H - knob) * (1 - v)
		fill := ui.Hex("#f2f2f2")
		if p.dark {
			fill = ui.Hex("#2b2b2b")
		}
		ui.Overlay(c, func() {
			ui.Box(c).AttachTo(s, ui.AnchorTop, ui.AnchorBottom).Top(y-8).Padding(6, 9, 8, 9).
				Radius(radiusControl).Background(fill).Border(1, f.flyoutStroke).Shadow(0, 4, 8, 0, f.shadow).
				TextColor(p.text).PassThrough().Children(func() {
				ui.Text(c, eqDB(*value)).FontSize(typeCaption).SingleLine()
			})
		})
	}
	dot := argb("#FF7A7A7A") // SystemChromeDisabledLowColor
	if p.dark {
		dot = argb("#FF858585")
	}
	if a.settings.EQOn {
		dot = p.accent
	}
	s.Draw(func(pt *ui.Painter, r ui.Rect) {
		top, bottom := r.Y+knob/2, r.Y+r.H-knob/2
		x := r.X + r.W/2
		pt.Fill(ui.Rect{X: x - track/2, Y: top - track/2, W: track, H: bottom - top + track}, f.controlStrongFill, track/2)
		for i := 0; i <= 2*player.EQMaxGain; i++ {
			y := top + (bottom-top)*float32(i)/(2*player.EQMaxGain)
			pt.Fill(ui.Rect{X: x + knob/2 + 1, Y: y - 0.5, W: tick, H: 1}, f.controlStrongFill, 0)
		}
		drawThumb(pt, x, bottom-(bottom-top)*v, f.controlSolidFill, f.controlStroke, dot, thumbDot(hovered, pressed))
	})
	return s
}

// eqDB writes a level as the design's thumbs and scale do: "+3.5 dB",
// "0 dB".
func eqDB(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	if s == "-0" {
		s = "0"
	}
	if v > 0 && s != "0" {
		s = "+" + s
	}
	return s + " dB"
}

// eqButton is a button of the column at the end, as ChromeButtonStyle: 32
// square, transparent, SubtleFillColorSecondary under the pointer and
// Tertiary pressed, its glyph of 16 in primary text, disabled text when it
// can't be used. Its tooltip says what it does.
func eqButton(c *ui.Context, icon *ui.SVG, label string, p palette, disabled bool) ui.Element {
	b := ui.ButtonBase(c).Size(32, 32).Shrink(0).Center().Radius(radiusControl).Label(label).Disabled(disabled)
	bg, fg := ui.Transparent, p.text
	switch {
	case disabled:
		fg = p.fluent.textDisabled
	case b.Pressed():
		bg, fg = p.pressed, p.muted
	case b.Hovered():
		bg = p.hover
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast)).TextColor(b.AnimateColor("fg", fg, fluentFast))
	b.Children(func() { ui.Icon(c, icon).Size(symbolSize(16), symbolSize(16)) })
	return fluentTip(c, b, label, p)
}

// eqPresetDialog is EditEQPresetDialog: the name of a preset to make of
// the levels as they are, or a new name for one, which must be new.
func (a *app) eqPresetDialog(c *ui.Context, st *eqView, p palette) {
	ui.DialogBase(c.Key("eq-preset-name"), &st.naming, func(backdrop, panel ui.Element) {
		title := T("New Preset")
		if st.rename != "" {
			title = T("Rename Preset")
		}
		ok := a.eqNameFree(st.name, st.rename)
		contentDialog(c, backdrop, panel, p, title, func() {
			ui.Text(c, T("Enter a name for this preset.")).FontSize(typeBody).LineHeight(20.0 / 14)
			// PresetNameTextBox: 498 wide, at most the dialog's room, its
			// text centered.
			in := ui.TextInputBase(c.Key("name"), &st.name).Bind(&st.box).Height(32).Padding(5, 10, 6, 10).
				Width(498).MaxWidthPercent(100).AlignSelf(ui.Start).TextAlign(ui.Center).
				Placeholder(T("Preset Name")).Label(T("Preset Name")).FontSize(typeBody).AutoFocus()
			textField(in, p, 32, c.Focused(st.box))
			if in.Submitted() && ok {
				a.nameEQPreset(st)
			}
		}, func() {
			if accentButton(c.Key("ok"), nil, T("Save"), p, !ok).Grow(1).Clicked() {
				a.nameEQPreset(st)
			}
			if standardButton(c.Key("cancel"), nil, T("Cancel"), p).Grow(1).Clicked() {
				st.naming = false
			}
		})
	})
}

// eqLabel is what the presets' box shows of the preset the equaliser is
// set to.
func (a *app) eqLabel() string {
	switch name := a.settings.EQPreset; {
	case name == "":
		return T(eqPresets[0].name)
	case name == eqManual:
		return TC("Manual", "equaliser")
	case slices.ContainsFunc(eqPresets, func(e eqBuiltIn) bool { return e.name == name }):
		return T(name)
	case a.eqCustom() >= 0:
		return name
	}
	return TC("Manual", "equaliser")
}

// eqLabels are the presets to choose from: Manual, those that come with
// the equaliser, then the listener's own.
func (a *app) eqLabels() []string {
	labels := []string{TC("Manual", "equaliser")}
	for _, e := range eqPresets {
		labels = append(labels, T(e.name))
	}
	for _, e := range a.settings.EQPresets {
		labels = append(labels, e.Name)
	}
	return labels
}

// eqCustom is the index of the listener's preset the equaliser is set to,
// or -1 for none.
func (a *app) eqCustom() int {
	name := a.settings.EQPreset
	if name == "" || name == eqManual {
		return -1
	}
	return slices.IndexFunc(a.settings.EQPresets, func(e eqPreset) bool { return e.Name == name })
}

// chooseEQPreset sets the equaliser to the preset labeled label, as chosen
// in the presets' box.
func (a *app) chooseEQPreset(label string) {
	s := &a.settings
	if label == TC("Manual", "equaliser") {
		s.EQPreset = eqManual
	}
	for _, e := range eqPresets {
		if T(e.name) == label {
			s.EQPreset, s.EQPreamp, s.EQGains = e.name, 0, e.gains
		}
	}
	for _, e := range s.EQPresets {
		if e.Name == label {
			s.EQPreset, s.EQPreamp, s.EQGains = e.Name, e.Preamp, e.Gains
		}
	}
	a.applyEQ(true)
}

// movedEQ hears that a slider moved: the equaliser is of no preset now,
// and plays as they are, kept once they're let go.
func (a *app) movedEQ(st *eqView) {
	a.settings.EQPreset = eqManual
	a.applyEQ(false)
	st.unsaved = true
}

// applyEQ sets the player's equaliser as the settings say, and keeps them
// if save is set.
func (a *app) applyEQ(save bool) {
	a.pl.SetEQ(a.settings.eq())
	if save {
		a.settings.save()
	}
}

// eqNameFree reports whether name may name a preset of the listener's: it
// has more than spaces, and no other preset has it, in any language the
// settings keep it in, apart from except, the one renamed.
func (a *app) eqNameFree(name, except string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	taken := append(a.eqLabels(), eqManual)
	for _, e := range eqPresets {
		taken = append(taken, e.name)
	}
	for _, t := range taken {
		if strings.EqualFold(t, name) && t != except {
			return false
		}
	}
	return true
}

// nameEQPreset makes a preset of the levels as they are, named as typed,
// or renames the one asked, and sets the equaliser to it.
func (a *app) nameEQPreset(st *eqView) {
	s := &a.settings
	name := strings.TrimSpace(st.name)
	if !a.eqNameFree(name, st.rename) {
		return
	}
	st.naming = false
	if i := slices.IndexFunc(s.EQPresets, func(e eqPreset) bool { return e.Name == st.rename }); st.rename != "" && i >= 0 {
		s.EQPresets[i].Name = name
	} else {
		s.EQPresets = append(s.EQPresets, eqPreset{Name: name, Preamp: s.EQPreamp, Gains: s.EQGains})
	}
	s.EQPreset = name
	a.applyEQ(true)
}

// deleteEQPreset deletes the listener's preset at i. The levels stay as
// they are, of no preset.
func (a *app) deleteEQPreset(i int) {
	s := &a.settings
	s.EQPresets = slices.Delete(slices.Clone(s.EQPresets), i, i+1)
	s.EQPreset = eqManual
	s.save()
}
