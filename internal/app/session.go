package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"

	"bitchord/internal/player"
)

// Where playback was left is kept in session.json in the user data
// directory: on quitting, and every little while as it plays, in case the
// app does not get to quit.

func sessionPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "session.json"), nil
}

// saveSession keeps where playback is, if it moved on since last kept.
func (a *app) saveSession() {
	s, ok := a.pl.Session()
	if !ok {
		return
	}
	b, err := json.Marshal(s)
	if err != nil || string(b) == a.savedSession {
		return
	}
	path, err := sessionPath()
	if err != nil {
		return
	}
	if os.WriteFile(path+".part", b, 0o600) == nil && os.Rename(path+".part", path) == nil {
		a.savedSession = string(b)
	}
}

// sessionEvery is how long after playback changed, and how often as it
// plays, the session is kept.
const sessionEvery = 30 * time.Second

// keepSession saves the session a while after playback changed, and every
// while again as it plays. Paused, nothing is due, and the app sleeps.
func (a *app) keepSession() {
	if a.sessionDue {
		return
	}
	a.sessionDue = true
	sessionAfter(sessionEvery, func() {
		a.sessionDue = false
		a.saveSession()
		if a.pl.Playing() {
			a.keepSession()
		}
	})
}

// sessionAfter runs fn on the main thread after d, without redrawing a
// window as Update would.
var sessionAfter = func(d time.Duration, fn func()) {
	time.AfterFunc(d, func() { mygo.RunOnMain(fn) })
}

// restoreSession picks up playback where it was left, paused, and the station
// it played, whose source goes on with it.
func (a *app) restoreSession() {
	if a.restored {
		return
	}
	a.restored = true
	path, err := sessionPath()
	if err != nil {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var s player.Session
	if json.Unmarshal(b, &s) != nil {
		return
	}
	a.savedSession = string(b)
	a.pl.Restore(s)
	if s.Radio != "" && a.pl.Current() != nil {
		a.pl.AttachRadio(s.Radio, a.radioFeed(s.Radio))
	}
}

// What the listener chose of the sidebar is kept in sidebar.json in the user
// data directory: the items of Library they turned off in its More.

// sidebarPrefs is what sidebar.json holds.
type sidebarPrefs struct {
	HiddenInLibrary []string `json:"hiddenInLibrary,omitempty"`
}

func sidebarPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sidebar.json"), nil
}

// hiddenInLibrary returns the items of Library turned off, by libraryKey,
// read from sidebar.json the first time.
func (a *app) hiddenInLibrary() map[string]bool {
	if a.libraryHidden != nil {
		return a.libraryHidden
	}
	a.libraryHidden = map[string]bool{}
	path, err := sidebarPath()
	if err != nil {
		return a.libraryHidden
	}
	var prefs sidebarPrefs
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &prefs) == nil {
		for _, key := range prefs.HiddenInLibrary {
			a.libraryHidden[key] = true
		}
	}
	return a.libraryHidden
}

// setHiddenInLibrary turns an item of Library off or on, and keeps it so.
func (a *app) setHiddenInLibrary(key string, hidden bool) {
	set := a.hiddenInLibrary()
	if hidden {
		set[key] = true
	} else {
		delete(set, key)
	}
	var prefs sidebarPrefs
	for k := range set {
		prefs.HiddenInLibrary = append(prefs.HiddenInLibrary, k)
	}
	slices.Sort(prefs.HiddenInLibrary)
	path, err := sidebarPath()
	if err != nil {
		return
	}
	if b, err := json.Marshal(prefs); err == nil && os.WriteFile(path+".part", b, 0o600) == nil {
		os.Rename(path+".part", path)
	}
}
