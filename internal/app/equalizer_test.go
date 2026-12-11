package app

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// eqTester builds the equaliser's window of a, at its size.
func eqTester(a *app) (*ui.Tester, *eqView) {
	st := &eqView{}
	tt := ui.NewTester(func(c *ui.Context) { a.equalizerView(c, st) }, eqWidth, eqHeight)
	tt.Frame()
	return tt, st
}

// presetOf returns the preset that comes with the equaliser named name.
func presetOf(t *testing.T, name string) eqBuiltIn {
	t.Helper()
	for _, e := range eqPresets {
		if e.name == name {
			return e
		}
	}
	t.Fatalf("no preset %q", name)
	return eqBuiltIn{}
}

// Choosing a preset in the box sets the bands to it, and the player's
// equaliser with them.
func TestEQChoosePreset(t *testing.T) {
	a := newTestApp()
	tt, _ := eqTester(a)
	if err := tt.Click("Presets"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if err := tt.Click("Bass Booster"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	bass := presetOf(t, "Bass Booster")
	if a.settings.EQPreset != "Bass Booster" || a.settings.EQGains != bass.gains {
		t.Fatalf("set to %q %v", a.settings.EQPreset, a.settings.EQGains)
	}
	if got := a.pl.EQ().Gains; got != bass.gains {
		t.Errorf("the player's bands are %v, want %v", got, bass.gains)
	}
}

// Dragging a band moves it where the pointer goes, and makes the preset
// Manual; the arrows then move it a dB at a time.
func TestEQDragBandIsManual(t *testing.T) {
	a := newTestApp()
	a.settings.EQPreset, a.settings.EQGains = "Rock", presetOf(t, "Rock").gains
	tt, _ := eqTester(a)
	r, ok := tt.Find("1 kHz")
	if !ok {
		t.Fatal("no 1 kHz band")
	}
	x := r.X + r.W/2
	tt.Press(x, r.Y+r.H/2)
	tt.Move(x, r.Y+r.H/4)
	tt.Move(x, r.Y)
	tt.Release(x, r.Y)
	tt.Frame()
	if a.settings.EQPreset != eqManual {
		t.Errorf("the preset is %q after a drag", a.settings.EQPreset)
	}
	if g := a.settings.EQGains[5]; g != 12 {
		t.Errorf("1 kHz dragged to the top is %v dB", g)
	}
	if got := a.pl.EQ().Gains[5]; got != a.settings.EQGains[5] {
		t.Errorf("the player's 1 kHz is %v dB, the slider's %v", got, a.settings.EQGains[5])
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if g := a.settings.EQGains[5]; g != 11 {
		t.Errorf("down, down and up from 12 dB is %v dB", g)
	}
	if got := a.pl.EQ().Gains[5]; got != 11 {
		t.Errorf("the player's 1 kHz is %v dB after the keys", got)
	}
}

// The On switch turns the player's equaliser on and off, its bands kept as
// they are.
func TestEQSwitchBypasses(t *testing.T) {
	a := newTestApp()
	a.settings.EQPreset, a.settings.EQGains = "Rock", presetOf(t, "Rock").gains
	tt, _ := eqTester(a)
	if err := tt.Click("Equaliser"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if eq := a.pl.EQ(); !eq.On || eq.Gains != a.settings.EQGains {
		t.Fatalf("switched on, the player's equaliser is %+v", eq)
	}
	if err := tt.Click("Equaliser"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if eq := a.pl.EQ(); eq.On || a.settings.EQOn {
		t.Errorf("switched off, the player's equaliser is %+v", eq)
	}
	if a.settings.EQPreset != "Rock" {
		t.Errorf("switching changed the preset to %q", a.settings.EQPreset)
	}
}

// New Preset keeps the levels under the name typed, which no other preset
// may have; Rename renames it, and Delete leaves the levels of no preset.
func TestEQOwnPresets(t *testing.T) {
	a := newTestApp()
	a.settings.EQPreset, a.settings.EQPreamp = eqManual, -3
	a.settings.EQGains[0] = 6
	tt, st := eqTester(a)

	if err := tt.Click("New Preset"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	tt.Type("rock")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !st.naming || len(a.settings.EQPresets) != 0 {
		t.Fatal("saved a preset under the name of one that comes with the equaliser")
	}
	for range 4 {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("Mine")
	tt.Key(0, ui.KeyEnter)
	settled(tt)
	want := eqPreset{Name: "Mine", Preamp: -3, Gains: a.settings.EQGains}
	if len(a.settings.EQPresets) != 1 || a.settings.EQPresets[0] != want || a.settings.EQPreset != "Mine" {
		t.Fatalf("made %+v, set to %q", a.settings.EQPresets, a.settings.EQPreset)
	}

	if err := tt.Click("Rename Preset"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	tt.Type(" Too")
	tt.Key(0, ui.KeyEnter)
	settled(tt)
	if a.settings.EQPresets[0].Name != "Mine Too" || a.settings.EQPreset != "Mine Too" {
		t.Fatalf("renamed to %+v, set to %q", a.settings.EQPresets, a.settings.EQPreset)
	}

	if err := tt.Click("Delete Preset"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.settings.EQPresets) != 0 || a.settings.EQPreset != eqManual || a.settings.EQGains[0] != 6 {
		t.Errorf("deleted, left %+v, set to %q %v", a.settings.EQPresets, a.settings.EQPreset, a.settings.EQGains)
	}
}

// eqDB writes levels as the design's scale does.
func TestEQDB(t *testing.T) {
	for v, want := range map[float64]string{12: "+12 dB", 0: "0 dB", -12: "-12 dB", 3.5: "+3.5 dB", -0.04: "0 dB", math.Copysign(0, -1): "0 dB"} {
		if got := eqDB(v); got != want {
			t.Errorf("eqDB(%v) = %q, want %q", v, got, want)
		}
	}
}

// With MM_FRAMES set, saves the equaliser off and flat, on with a preset,
// with a band dragged, with its presets dropped down, and with its dialog
// naming a preset, in the light and the dark.
func TestEqualizerFrames(t *testing.T) {
	dir := framesDir(t)
	for _, ap := range appearances {
		a := newTestApp()
		tt, st := eqTester(a)
		tt.SetScale(2)
		tt.SetDark(ap.dark)
		settled(tt)
		saveFrame(t, dir, "eq-off-"+ap.name+".png", tt.Image())

		a.settings.EQOn = true
		a.chooseEQPreset("Rock")
		settled(tt)
		saveFrame(t, dir, "eq-rock-"+ap.name+".png", tt.Image())

		// A band dragged, its tooltip over its thumb.
		if r, ok := tt.Find("1 kHz"); ok {
			tt.Press(r.X+r.W/2, r.Y+r.H/2)
			tt.Move(r.X+r.W/2, r.Y+r.H/4)
			settled(tt)
			saveFrame(t, dir, "eq-drag-"+ap.name+".png", tt.Image())
			tt.Release(r.X+r.W/2, r.Y+r.H/4)
		}

		// The presets, as their box drops them down.
		if err := tt.Click("Presets"); err == nil {
			settled(tt)
			saveFrame(t, dir, "eq-presets-"+ap.name+".png", tt.Image())
			tt.Key(0, ui.KeyEscape)
		}

		st.naming, st.name = true, "Mine"
		settled(tt)
		saveFrame(t, dir, "eq-dialog-"+ap.name+".png", tt.Image())
	}
}
