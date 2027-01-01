package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	// mainWindowStateKey is the StateKey under which the main window's bounds
	// and maximized/full-screen state are kept in window-state.json.
	mainWindowStateKey = "main"
	// defaultWinWidth and defaultWinHeight are the main window's initial size
	// in DIPs when no saved state exists yet.
	defaultWinWidth  = 1180
	defaultWinHeight = 780
	// windowStateSaveDelay is how long the main window must stop moving or
	// resizing before its state is written to disk.
	windowStateSaveDelay = 300 * time.Millisecond
)

// windowStatePath returns the path to window-state.json in PathUserData,
// matching mygo's default window state file.
func windowStatePath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "window-state.json"), nil
}

// windowStateStore implements mygo.WindowStateStore on top of window-state.json
// so the app can also flush the main window's state when the window is closed
// to the tray/Dock (where OnClose calls PreventDefault and Hide, bypassing
// mygo's close-time save) or shortly after a resize, move, or maximize.
type windowStateStore struct {
	pathFn   func() (string, error)
	loaded   bool
	states   map[string]mygo.WindowState
	sanitize func(map[string]mygo.WindowState)
}

func newWindowStateStore() *windowStateStore {
	return &windowStateStore{pathFn: windowStatePath}
}

func (s *windowStateStore) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.states = map[string]mygo.WindowState{}
	path, err := s.pathFn()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return
		}
		return
	}
	var m map[string]mygo.WindowState
	if json.Unmarshal(data, &m) == nil && m != nil {
		s.states = m
	}
}

// LoadWindowStates implements mygo.WindowStateStore.
func (s *windowStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	s.load()
	if len(s.states) == 0 {
		return nil, nil
	}
	return maps.Clone(s.states), nil
}

// SaveWindowStates implements mygo.WindowStateStore.
func (s *windowStateStore) SaveWindowStates(states map[string]mygo.WindowState) error {
	s.loaded = true
	if len(states) == 0 {
		s.states = map[string]mygo.WindowState{}
	} else {
		next := maps.Clone(states)
		if s.sanitize != nil {
			s.sanitize(next)
		}
		s.states = next
	}
	return s.write()
}

// state returns the saved state for key, loading window-state.json first if
// needed.
func (s *windowStateStore) state(key string) (mygo.WindowState, bool) {
	if s == nil {
		return mygo.WindowState{}, false
	}
	s.load()
	st, ok := s.states[key]
	return st, ok
}

// update replaces key's state and writes window-state.json if it changed.
func (s *windowStateStore) update(key string, st mygo.WindowState) error {
	if s == nil {
		return nil
	}
	s.load()
	if prev, ok := s.states[key]; ok && prev == st {
		return nil
	}
	s.states[key] = st
	return s.write()
}

func (s *windowStateStore) write() error {
	path, err := s.pathFn()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.states, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// windowSnapshot is the geometry and state read from a window, separated from
// *mygo.Window so captureMainWindowState can be tested without native windows.
type windowSnapshot struct {
	bounds      mygo.Rectangle
	pixelBounds mygo.Rectangle
	maximized   bool
	fullScreen  bool
	minimized   bool
	// npFull reports that Now Playing temporarily put the window in full
	// screen, which should not trap the next launch in full screen.
	npFull bool
}

// captureMainWindowState folds snap into prev, preserving normal bounds while
// maximized, full screen, or minimized. It returns ok false when no valid
// bounds can be recorded.
func captureMainWindowState(prev mygo.WindowState, snap windowSnapshot) (mygo.WindowState, bool) {
	st := prev
	st.Maximized = snap.maximized
	st.FullScreen = snap.fullScreen && !snap.npFull
	if snap.maximized || snap.fullScreen || snap.minimized {
		if st.Width <= 0 || st.Height <= 0 {
			st.Width, st.Height = defaultWinWidth, defaultWinHeight
		}
		return st, true
	}
	if snap.bounds.Width <= 0 || snap.bounds.Height <= 0 {
		return prev, false
	}
	st.X, st.Y, st.Width, st.Height = snap.bounds.X, snap.bounds.Y, snap.bounds.Width, snap.bounds.Height
	if snap.pixelBounds.Width > 0 && snap.pixelBounds.Height > 0 {
		st.PixelX, st.PixelY, st.PixelWidth, st.PixelHeight = snap.pixelBounds.X, snap.pixelBounds.Y, snap.pixelBounds.Width, snap.pixelBounds.Height
	}
	return st, true
}

// windowStateAfter schedules fn on the main thread after d and returns a stop
// function; tests replace it.
var windowStateAfter = func(d time.Duration, fn func()) func() {
	t := time.AfterFunc(d, func() { mygo.RunOnMain(fn) })
	return func() { t.Stop() }
}

// hookWindowState watches geometry and state changes on the main window so
// window-state.json stays current even if the window is closed to the tray or
// the app is later stopped without a clean quit, and so maximize, unmaximize,
// minimize, restore, and full-screen transitions snap the layout instead of
// animating panes across frames.
func (a *app) hookWindowState() {
	if a.win == nil {
		return
	}
	saveSoon := func() { a.scheduleWindowStateSave() }
	snapAndSave := func() {
		a.snapLayout = true
		a.pageOffOK = false
		a.scheduleWindowStateSave()
	}
	snapOnly := func() {
		a.snapLayout = true
		a.pageOffOK = false
	}
	a.win.OnResize(saveSoon)
	a.win.OnMove(saveSoon)
	a.win.OnMaximize(snapAndSave)
	a.win.OnUnmaximize(snapAndSave)
	a.win.OnEnterFullScreen(snapAndSave)
	a.win.OnLeaveFullScreen(snapAndSave)
	a.win.OnMinimize(snapOnly)
	a.win.OnRestore(snapOnly)
}

func (a *app) scheduleWindowStateSave() {
	if a.winStateStop != nil {
		a.winStateStop()
	}
	a.winStateStop = windowStateAfter(windowStateSaveDelay, func() {
		a.winStateStop = nil
		a.saveWindowState()
	})
}

func (a *app) snapshotMainWindow() (windowSnapshot, bool) {
	if a.winStateSnap != nil {
		return a.winStateSnap(), true
	}
	if a.win == nil || a.win.IsDestroyed() {
		return windowSnapshot{}, false
	}
	return windowSnapshot{
		bounds:      a.win.Bounds(),
		pixelBounds: windowPixelBounds(a.win),
		maximized:   a.win.IsMaximized(),
		fullScreen:  a.win.IsFullScreen(),
		minimized:   a.win.IsMinimized(),
		npFull:      npMadeFull[a],
	}, true
}

// saveWindowState captures the main window's current bounds and state and
// persists them to window-state.json immediately.
func (a *app) saveWindowState() {
	if a.winStateStop != nil {
		a.winStateStop()
		a.winStateStop = nil
	}
	if a.winStates == nil {
		return
	}
	snap, ok := a.snapshotMainWindow()
	if !ok {
		return
	}
	prev, _ := a.winStates.state(mainWindowStateKey)
	if st, ok := captureMainWindowState(prev, snap); ok {
		_ = a.winStates.update(mainWindowStateKey, st)
	}
}

// savedMainMaximized reports whether the last saved state of the main window
// was maximized.
func (a *app) savedMainMaximized() bool {
	st, ok := a.winStates.state(mainWindowStateKey)
	return ok && st.Maximized
}

// showInitialMain shows the main window at startup once all listeners are
// attached, suppressing Windows DWM transition animations so a restored
// maximized or positioned window appears statically at its final size without
// visibly growing and reflowing.
func (a *app) showInitialMain() {
	if a.win == nil {
		return
	}
	a.snapLayout = true
	a.pageOffOK = false
	setWindowTransitions(a.win, false)
	var once sync.Once
	restore := func() {
		once.Do(func() { restoreWindowTransitionsLater(a.win) })
	}
	var off func()
	off = a.win.OnReadyToShow(func() {
		if off != nil {
			off()
			off = nil
		}
		restore()
	})
	// Fallback in case OnReadyToShow never fires (e.g. window minimized before
	// its first frame), so DWM transitions are never left disabled.
	time.AfterFunc(1500*time.Millisecond, restore)
	a.win.Show()
}
