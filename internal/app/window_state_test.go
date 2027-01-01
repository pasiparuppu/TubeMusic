package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestWindowStateStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-state.json")
	newStore := func() *windowStateStore {
		return &windowStateStore{pathFn: func() (string, error) { return path, nil }}
	}

	s := newStore()
	if got, err := s.LoadWindowStates(); err != nil || got != nil {
		t.Fatalf("missing file: LoadWindowStates() = %+v, %v; want nil, nil", got, err)
	}

	mini := mygo.WindowState{X: 40, Y: 60, Width: 350, Height: 160}
	main := mygo.WindowState{
		X: 120, Y: 80, Width: 1400, Height: 900,
		Maximized:   true,
		PixelX:      150, PixelY: 100, PixelWidth: 1750, PixelHeight: 1125,
	}
	if err := s.SaveWindowStates(map[string]mygo.WindowState{"mini": mini}); err != nil {
		t.Fatalf("SaveWindowStates: %v", err)
	}
	if err := s.update(mainWindowStateKey, main); err != nil {
		t.Fatalf("update(main): %v", err)
	}

	// Reload from disk in a fresh store, as on the next launch.
	reloaded := newStore()
	got, err := reloaded.LoadWindowStates()
	if err != nil {
		t.Fatalf("reload LoadWindowStates: %v", err)
	}
	if got["main"] != main {
		t.Errorf("reloaded main = %+v, want %+v", got["main"], main)
	}
	if got["mini"] != mini {
		t.Errorf("reloaded mini = %+v, want %+v", got["mini"], mini)
	}

	// Sanitizer runs on mygo's SaveWindowStates (e.g. stripping transient Now Playing fullscreen).
	reloaded.sanitize = func(m map[string]mygo.WindowState) {
		if st, ok := m[mainWindowStateKey]; ok {
			st.FullScreen = false
			m[mainWindowStateKey] = st
		}
	}
	withFS := main
	withFS.FullScreen = true
	if err := reloaded.SaveWindowStates(map[string]mygo.WindowState{mainWindowStateKey: withFS}); err != nil {
		t.Fatalf("SaveWindowStates with sanitize: %v", err)
	}
	if st, ok := newStore().state(mainWindowStateKey); !ok || st.FullScreen {
		t.Errorf("sanitized main = %+v (ok=%v), want FullScreen=false", st, ok)
	}

	// Clearing states writes an empty store.
	if err := reloaded.SaveWindowStates(map[string]mygo.WindowState{}); err != nil {
		t.Fatalf("clear SaveWindowStates: %v", err)
	}
	if cleared, err := newStore().LoadWindowStates(); err != nil || cleared != nil {
		t.Errorf("after clear: LoadWindowStates() = %+v, %v; want nil, nil", cleared, err)
	}

	// Damaged JSON is ignored cleanly.
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if damaged, err := newStore().LoadWindowStates(); err != nil || damaged != nil {
		t.Errorf("damaged file: LoadWindowStates() = %+v, %v; want nil, nil", damaged, err)
	}
}

func TestCaptureMainWindowState(t *testing.T) {
	normal := mygo.WindowState{
		X: 100, Y: 50, Width: 1300, Height: 820,
		PixelX: 125, PixelY: 62, PixelWidth: 1625, PixelHeight: 1025,
	}

	// Capturing normal bounds records DIPs and pixels.
	got, ok := captureMainWindowState(mygo.WindowState{}, windowSnapshot{
		bounds:      mygo.Rectangle{X: 100, Y: 50, Width: 1300, Height: 820},
		pixelBounds: mygo.Rectangle{X: 125, Y: 62, Width: 1625, Height: 1025},
	})
	if !ok || got != normal {
		t.Fatalf("normal capture = %+v (ok=%v), want %+v", got, ok, normal)
	}

	// Maximizing preserves normal bounds and pixels while setting Maximized.
	got, ok = captureMainWindowState(normal, windowSnapshot{
		bounds:    mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040},
		maximized: true,
	})
	wantMax := normal
	wantMax.Maximized = true
	if !ok || got != wantMax {
		t.Fatalf("maximized capture = %+v (ok=%v), want %+v", got, ok, wantMax)
	}

	// Maximizing with no prior normal bounds seeds the default window size.
	got, ok = captureMainWindowState(mygo.WindowState{}, windowSnapshot{maximized: true})
	if !ok || !got.Maximized || got.Width != defaultWinWidth || got.Height != defaultWinHeight {
		t.Fatalf("maximized without prior bounds = %+v (ok=%v)", got, ok)
	}

	// Minimizing preserves normal bounds and maximized state.
	got, ok = captureMainWindowState(wantMax, windowSnapshot{
		bounds:    mygo.Rectangle{X: -32000, Y: -32000, Width: 160, Height: 28},
		maximized: true,
		minimized: true,
	})
	if !ok || got != wantMax {
		t.Fatalf("minimized capture = %+v (ok=%v), want %+v", got, ok, wantMax)
	}

	// User-initiated full screen is recorded; Now Playing's transient full screen is not.
	got, ok = captureMainWindowState(normal, windowSnapshot{fullScreen: true})
	if !ok || !got.FullScreen || got.Width != normal.Width {
		t.Fatalf("user fullscreen capture = %+v (ok=%v)", got, ok)
	}
	got, ok = captureMainWindowState(wantMax, windowSnapshot{maximized: true, fullScreen: true, npFull: true})
	if !ok || got.FullScreen || !got.Maximized || got.Width != normal.Width {
		t.Fatalf("Now Playing fullscreen capture = %+v (ok=%v), want FullScreen=false Maximized=true", got, ok)
	}

	// Invalid zero bounds do not overwrite valid previous bounds.
	if _, ok := captureMainWindowState(normal, windowSnapshot{}); ok {
		t.Fatal("zero normal bounds unexpectedly accepted")
	}
}

func TestWindowStateSaveDebounceAndImmediate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window-state.json")
	var (
		stopped int
		pending func()
	)
	defer func(orig func(time.Duration, func()) func()) { windowStateAfter = orig }(windowStateAfter)
	windowStateAfter = func(_ time.Duration, fn func()) func() {
		pending = fn
		return func() { stopped++; pending = nil }
	}

	a := newTestApp()
	a.winStates = &windowStateStore{pathFn: func() (string, error) { return path, nil }}
	snap := windowSnapshot{
		bounds:      mygo.Rectangle{X: 200, Y: 100, Width: 1420, Height: 860},
		pixelBounds: mygo.Rectangle{X: 200, Y: 100, Width: 1420, Height: 860},
	}
	a.winStateSnap = func() windowSnapshot { return snap }

	// Rapid resizes cancel the prior timer and leave one pending save.
	a.scheduleWindowStateSave()
	a.scheduleWindowStateSave()
	if stopped != 1 || pending == nil {
		t.Fatalf("after 2 schedules: stopped=%d pending=%v, want 1 and non-nil", stopped, pending != nil)
	}

	// Closing to tray calls saveWindowState immediately, cancelling the timer
	// and writing window-state.json right away.
	snap.maximized = true
	a.saveWindowState()
	if stopped != 2 || pending != nil {
		t.Fatalf("after immediate save: stopped=%d pending=%v, want 2 and nil", stopped, pending != nil)
	}
	if !a.savedMainMaximized() {
		t.Fatal("savedMainMaximized() = false after saving maximized state")
	}

	// Reopening from a fresh store sees the exact state saved on close-to-tray.
	reloaded := &windowStateStore{pathFn: func() (string, error) { return path, nil }}
	st, ok := reloaded.state(mainWindowStateKey)
	if !ok || !st.Maximized || st.Width != defaultWinWidth || st.Height != defaultWinHeight {
		t.Fatalf("reloaded state = %+v (ok=%v)", st, ok)
	}

	// Unmaximizing and firing the debounced timer persists normal bounds.
	snap.maximized = false
	a.scheduleWindowStateSave()
	if pending == nil {
		t.Fatal("expected pending debounced save")
	}
	pending()
	st, ok = (&windowStateStore{pathFn: func() (string, error) { return path, nil }}).state(mainWindowStateKey)
	if !ok || st.Maximized || st.Width != 1420 || st.Height != 860 {
		t.Fatalf("after debounced normal save: %+v (ok=%v)", st, ok)
	}
}

func TestStartupPageOffMatchesLayout(t *testing.T) {
	if !layered {
		t.Skip("layered shell layout test")
	}
	cases := []struct {
		name        string
		w, h        int
		compact     bool
		side        int
		wantPageOff float32
	}{
		{"default narrow rail", defaultWinWidth, defaultWinHeight, false, sideNone, railWidth + 1},
		{"wide docked", 1440, 900, false, sideNone, paneWidth + 1},
		{"maximized docked", 1920, 1040, false, sideNone, paneWidth + 1},
		{"wide compact rail", 1440, 900, true, sideNone, railWidth + 1},
		{"wide inline side pane", 1920, 1040, false, sideQueue, paneWidth + 1 + sidePaneWidth},
		{"narrow overlay side pane", defaultWinWidth, defaultWinHeight, false, sideQueue, railWidth + 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := shellApp()
			a.paneCompact = tc.compact
			a.sidePane = tc.side
			a.snapLayout = true
			tt := ui.NewTester(a.view, tc.w, tc.h)
			tt.Frame()
			tt.Frame()
			if !a.pageOffOK {
				t.Fatal("pageOff was not measured")
			}
			if a.pageOff != tc.wantPageOff {
				t.Errorf("measured pageOff = %v, want %v (expectedPageOff matched first frame)", a.pageOff, tc.wantPageOff)
			}
		})
	}
}

func TestSnapLayoutPreventsStartupPaneReflow(t *testing.T) {
	if !layered {
		t.Skip("layered shell layout test")
	}
	a := shellApp()
	tt := ui.NewTester(a.view, defaultWinWidth, defaultWinHeight)

	// Simulate the window hiding (or starting hidden at its normal size while
	// saved maximized): OnHide sets snapLayout and clears pageOffOK.
	tt.SetWindowHidden(true)
	a.snapLayout = true
	a.pageOffOK = false
	tt.Frame()
	if !a.snapLayout {
		t.Fatal("snapLayout cleared while window was still hidden")
	}

	// Main window now shows maximized at 1920x1040.
	tt.SetSize(1920, 1040)
	tt.SetWindowHidden(false)
	tt.Frame()
	if a.snapLayout {
		t.Fatal("snapLayout not cleared after first visible frame")
	}
	// On the second frame (reading laid-out bounds from the first visible frame),
	// the navigation pane must already be at full paneWidth (290), not mid-animation
	// growing out of railWidth (48).
	tt.Frame()
	wantOff := float32(paneWidth + 1)
	if a.pageOff != wantOff {
		t.Fatalf("pageOff after hidden-to-maximized show = %v, want %v (pane animated instead of snapping)", a.pageOff, wantOff)
	}

	// Once visible, user-triggered folding still animates rather than snapping.
	tt.Click("Close Navigation")
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	if a.pageOff <= railWidth+1 || a.pageOff >= paneWidth+1 {
		t.Errorf("interactive pane fold pageOff = %v, expected intermediate animated width between %v and %v", a.pageOff, railWidth+1, paneWidth+1)
	}
}

func TestMinimizeRestoreDoesNotSlideContent(t *testing.T) {
	if !layered {
		t.Skip("layered shell layout test")
	}
	a := shellApp()
	a.snapLayout = true
	tt := ui.NewTester(a.view, 1920, 1040)
	tt.Frame()
	if !a.pageOffOK || a.pageOff != paneWidth+1 {
		t.Fatalf("initial maximized pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, paneWidth+1)
	}

	// Minimizing on Windows reports a 0x0 client area and hides the window.
	tt.SetSize(0, 0)
	tt.SetWindowHidden(true)
	tt.Frame()
	if a.lastWinW != 1920 {
		t.Fatalf("minimized frame overwrote lastWinW = %v, want 1920", a.lastWinW)
	}

	// Restoring returns to 1920x1040: the pane must stay at paneWidth with no
	// rail-to-pane slide animation.
	tt.SetSize(1920, 1040)
	tt.SetWindowHidden(false)
	tt.Frame()
	tt.Frame()
	if a.pageOff != paneWidth+1 {
		t.Fatalf("restored pageOff = %v, want %v", a.pageOff, paneWidth+1)
	}
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	if a.pageOff != paneWidth+1 {
		t.Fatalf("pageOff drifted during restore = %v, want %v", a.pageOff, paneWidth+1)
	}
}

func TestMaximizeUnmaximizeSnapsWithoutReflow(t *testing.T) {
	if !layered {
		t.Skip("layered shell layout test")
	}
	a := shellApp()
	a.snapLayout = true
	var widths []float32
	view := func(c *ui.Context) {
		a.view(c)
		widths = append(widths, a.pageWidth(c))
	}
	tt := ui.NewTester(view, defaultWinWidth, defaultWinHeight)
	tt.Frame()
	if !a.pageOffOK || a.pageOff != railWidth+1 {
		t.Fatalf("initial narrow pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, railWidth+1)
	}

	assertAllWidths := func(label string, want float32) {
		t.Helper()
		if len(widths) == 0 {
			t.Fatalf("%s: no frames built", label)
		}
		for i, got := range widths {
			if got != want {
				t.Fatalf("%s frame %d: pageWidth = %v, want %v (all frames: %v)", label, i, got, want, widths)
			}
		}
	}

	// Maximize from 1180x780 (rail) to 1920x1040 (docked pane): every frame
	// during and after maximize must compute the exact final pageWidth with no
	// stale-bounds bounce or 250ms rail-to-pane slide.
	widths = nil
	tt.SetSize(1920, 1040)
	tt.Frame()
	assertAllWidths("maximize", 1920-(paneWidth+1))
	if !a.pageOffOK || a.pageOff != paneWidth+1 {
		t.Fatalf("after maximize pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, paneWidth+1)
	}
	widths = nil
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	assertAllWidths("after maximize +80ms", 1920-(paneWidth+1))

	// Unmaximize from 1920x1040 back to 1180x780: every frame must compute the
	// exact final pageWidth with no negative-offset bounce or pane slide.
	widths = nil
	tt.SetSize(defaultWinWidth, defaultWinHeight)
	tt.Frame()
	assertAllWidths("unmaximize", defaultWinWidth-(railWidth+1))
	if !a.pageOffOK || a.pageOff != railWidth+1 {
		t.Fatalf("after unmaximize pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, railWidth+1)
	}
	widths = nil
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	assertAllWidths("after unmaximize +80ms", defaultWinWidth-(railWidth+1))

	// Same check with the side pane open (overlay at 1180 <-> inline at 1920).
	a.sidePane = sideQueue
	settled(tt)
	widths = nil
	tt.SetSize(1920, 1040)
	tt.Frame()
	wantWideWithSide := float32(paneWidth + 1 + sidePaneWidth)
	assertAllWidths("maximize with side pane", 1920-wantWideWithSide)
	if !a.pageOffOK || a.pageOff != wantWideWithSide {
		t.Fatalf("after maximize with side pane pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, wantWideWithSide)
	}
	widths = nil
	tt.SetSize(defaultWinWidth, defaultWinHeight)
	tt.Frame()
	assertAllWidths("unmaximize with side pane", defaultWinWidth-(railWidth+1))
	if !a.pageOffOK || a.pageOff != railWidth+1 {
		t.Fatalf("after unmaximize with side pane pageOff = %v (ok=%v), want %v", a.pageOff, a.pageOffOK, railWidth+1)
	}
}
