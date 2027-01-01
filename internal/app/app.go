package app

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/local"
	"bitchord/internal/music"
	"bitchord/internal/player"
	"bitchord/internal/plugin"
	"bitchord/internal/youtube"
)

type pageKind int

const (
	pageHome pageKind = iota
	pagePlaylist
	pageSearch
	pageStations
	pageArtist
	pageAlbum
	pageLiked
	pageSavedAlbums
	pageBrowse
	pageSettings
)

type route struct {
	page pageKind
	// src is the ID of the source the page is of. Opened without one, a page
	// is of the active source's.
	src string
	// id is the playlist, artist, album, show or browse page shown.
	id string
	// query and kind are what a search page searched for.
	query string
	kind  music.SearchKind
}

// app is the state both windows show. Everything in it is read and changed
// on the main thread: by the views, and by goroutines through post.
type app struct {
	win   *mygo.Window
	notch *notch
	tray        *mygo.Tray // the icon in the menu bar or notification area, while it shows
	playTray    *mygo.Tray // Windows taskbar notification-area play/pause button
	playTrayOn  bool       // whether playTray currently shows Pause
	playTrayTip string     // last tooltip written to playTray
	// thumbBar is the buttons under the main window's taskbar thumbnail
	// (Windows), or nil.
	thumbBar *thumbBar
	// dockMenu is what the Dock icon's menu shows (macOS), or nil before
	// it's made.
	dockMenu *dockMenuState
	art      *artCache
	pl       *player.Player
	pal      palette

	// libs are the sources, the built-in one first, and what the app has of
	// each. The active one's is embedded: a.mine is what the active source
	// lists, and what comes back from a goroutine goes to the library it asked.
	libs []*library
	*library
	local   *local.Source // the built-in source, nil in tests that have none
	plugins []*plugin.Plugin
	headers *headerPlugins // the plugins on, for the headers of their pictures
	allLibs []*library     // every plugin, on or off; libs are those on

	wasBehind bool // the window wasn't at the front as last built

	installer pluginInstaller // installing and updating plugins
	// links are the app's links opened before its window was made, macOS
	// handing over the one it was started with first.
	links []string

	route   route
	history []route
	forward []route // the pages gone back from, the last first to go to

	accountOpen bool         // the dropdown of the account row shows
	signIn      signInDialog // signing in to a source
	// signInPages are the windows of plugins' sign-in pages showing, by
	// plugin. Main thread only.
	signInPages map[string]*mygo.Window
	// signInOver is the window the sign-in dialog is in, for a sign-in page
	// to open over: the settings window's, if asked there. Set on the main
	// thread, read on the plugin's.
	signInOver     *atomic.Pointer[mygo.Window]
	naming         nameDialog                   // the name of a playlist asked for
	deleting       deleteDialog                 // whether to delete a playlist, asked
	jump           letterJump                   // jump-to-letter overlay
	toast          string                       // a message to show once
	settingText    map[string]*string           // the settings of sources, as being typed
	settingEdits   map[string]*settingEdit      // pending typed-setting saves, main thread only
	settingSaves   map[*library]<-chan struct{} // source save order, main thread only
	settingPending map[string]*settingWrite     // last queued value per source/key

	trackList ui.ListState
	// Where the page and the sidebar are scrolled, kept while Now Playing
	// covers them, unbuilt.
	pageScroll ui.ScrollState
	navScroll  ui.ScrollState
	scrolled   route // the page trackList and pageScroll are of

	mineCollapsed, savedCollapsed bool

	// The shell (design.go).
	paneOpen         bool // the navigation pane shows over the content, as a narrow window's does
	libraryCollapsed bool // the sidebar's Library section is folded
	sidePane         int  // what the pane along the right shows: sideNone, sideLyrics or sideQueue
	mainMenuOpen     bool // the sidebar's … menu shows

	// Shell (ui_shell.go).
	paneCompact     bool // the listener folded the docked pane to its rail, on a wide window
	libraryFlyout   bool // the rail's Library shows its pages beside it
	playlistsFlyout bool // the rail's Playlists shows the playlists beside it
	libraryEditOpen bool // Library's More shows which of its items show
	// libraryHidden are the items of Library the listener turned off, by
	// libraryKey, as kept in sidebar.json (session.go); nil until read.
	libraryHidden map[string]bool
	// navInd is where the selection indicator last showed, and
	// navIndMisses how many builds of the shell since have not shown it
	// (navIndicator).
	navInd       navIndicatorAt
	navIndMisses int
	navIndDown   bool // the indicator moves down the pane

	// Pages.
	pageOff     float32                    // how much narrower than the window the page showing laid out: the panes' room
	pageOffOK   bool                       // pageOff is measured
	snapLayout  bool                       // snap pane widths on the next visible frame instead of animating
	lastWinW    float32                    // last non-zero window width seen by view, kept across minimized 0x0 frames
	shelves     map[string]*ui.ScrollState // where each shelf of the page showing is scrolled to, by its key
	shelfRoute  route                      // the page shelves are of
	sorts       map[sortKey]sortSpec       // active sort per page and section
	albumToPlay string                     // the album a lockup's Play loads, to play once it's here

	query           string
	searchBox       ui.Handle
	openSuggestions bool // open suggestions once searchBox takes focus

	settingsPage     string // the settings' page that shows
	settingsUnderTop bool   // the settings' page has scrolled under its top edge

	suggestions suggestState // what the search field's query may be after

	nowPlaying  bool
	npOpen      bool    // Now Playing as it last showed: open or not
	npT         float32 // how far open Now Playing last showed, 0 to 1
	lyricScroll ui.ScrollState
	lyricGlide  lyricGlide
	lyricAt     int
	lyricTrack  string

	// Now Playing (ui_nowplaying.go).
	npSolo          bool         // Now Playing shows the cover and the controls alone, its pane hidden
	npVolumeOpen    bool         // Now Playing's volume flyout shows
	sideQueueTab    int          // what the side pane's queue lists: queueUpNext or queuePlayed
	sideList        ui.ListState // the side pane's queue
	sideLyricFollow lyricState   // the side pane's lyrics, as they follow the song
	// The songs chosen in the side pane's queue (SelectionMode Extended),
	// and the one a Shift-click chooses from.
	sideChosen map[queueEntry]bool
	sidePivot  queueEntry
	// Where the queue's songs were in the last frame, and one past the row
	// before which those dragged would go, 0 while none is dragged.
	sideRows []rowBox
	sideDrop int

	radioStarting string // the radio asked for its first songs, or ""

	volume     float64
	volumeOpen bool // the volume popover of the player bar shows
	mutedFrom  float64

	rowBars barState
	// underTop and underBottom say whether the page has content under its
	// bars, which show their scroll edges then.
	underTop, underBottom bool
	barScrub              scrubState
	npScrub               scrubState
	backdropCache         backdropCache // the backdrop of Now Playing, as last painted
	npArt                 *artwork      // the cover whose colors Now Playing shows
	sig                   playerSig
	quitting              bool

	settings  settings
	cacheUsed int64 // the bytes the song cache takes, -1 until measured
	updates   bool  // the update plugin is used (useUpdater)

	restored     bool                  // playback picked up where it was left
	savedSession string                // the session as last kept
	sessionDue   bool                  // a save of the session is due
	winStates    *windowStateStore     // window-state.json store shared with mygo
	winStateStop func()                // stops a pending debounced window state save
	winStateSnap func() windowSnapshot // replaces reading a.win in tests

	// Mini player.
	miniWin    *mygo.Window // its window, while it shows
	miniOpen   bool         // it stands in for the main window, which hides
	miniAlbum  bool         // it shows the AlbumView, the cover filling it
	miniPane   int          // what it expands to show: sideNone, sideLyrics or sideQueue
	miniH      int          // the height its window was last given
	miniScrub  scrubState   // its progress
	miniHooked bool         // the main window closes it as it shows (hookMain)

	// Menus and Activity (ui_shell.go's mainMenu, ui_info.go, ui_activity.go).
	libraryMenuOpen bool            // the main menu's Library submenu shows
	info            infoPanel       // the Info Panel of a song (Get Info)
	activity        []*activityItem // what Activity lists of the work reported to it, oldest first
	activityOpen    bool            // the Activity window shows
	activityWin     *mygo.Window    // its window, while it shows
	activitySel     activitySelection
	downloads       []*downloadJob // the downloads to come, oldest first: waiting, coming in or paused

	// postFn, if set, takes what post would run on the main thread, as in
	// tests, which have no window.
	postFn func(func())
}

// post runs fn on the main thread and redraws both windows. Without a
// window, as in tests, it drops fn.
func (a *app) post(fn func()) {
	if a.postFn != nil {
		a.postFn(fn)
		return
	}
	if a.win == nil {
		return
	}
	a.win.Update(func() {
		fn()
		a.redraw()
	})
}

func (a *app) redraw() {
	if a.win != nil {
		a.win.Invalidate()
	}
	if a.notch != nil && a.notch.win != nil {
		a.notch.win.Invalidate()
	}
	if a.miniWin != nil {
		a.miniWin.Invalidate()
	}
	if a.activityWin != nil {
		a.activityWin.Invalidate()
	}
	a.syncDockMenu()
}

// shotHook, when set, drives the app to check its design.
var shotHook func(a *app)

func (a *app) showMain() {
	if a.win != nil {
		wasVisible := a.win.IsVisible()
		if !wasVisible {
			a.snapLayout = true
			a.pageOffOK = false
			setWindowTransitions(a.win, false)
		}
		if a.win.IsMinimized() {
			a.win.Restore()
		}
		a.win.Show()
		if !wasVisible && a.savedMainMaximized() && !a.win.IsMaximized() {
			a.win.Maximize()
		}
		a.win.Focus()
		// From the menu bar alone the app may be inactive.
		mygo.App.Focus()
		if !wasVisible {
			restoreWindowTransitionsLater(a.win)
		}
	}
}

// userDataDir is where the app keeps what's the listener's.
func userDataDir(sub string) string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		dir = filepath.Join(os.TempDir(), "tubemusic")
	}
	return filepath.Join(dir, sub)
}

// makeSources makes the built-in source and those of the plugins dropped in,
// none of them started yet, and makes active the one last used, if it's there.
func (a *app) makeSources() {
	a.local = local.New(userDataDir("local"))
	builtIn := newLibrary(a.local)
	a.allLibs = []*library{builtIn}
	// YouTube Music is TubeMusic's own source, and comes first: it's what a
	// new listener sees.
	yt, err := youtube.New(userDataDir("youtube"), func(url, cookiesOf string, until []string) (string, error) {
		return a.webSignIn(plugin.WebSignIn{Plugin: youtube.SourceID, Name: "YouTube Music", URL: url, CookiesOf: cookiesOf, Until: until})
	})
	if err == nil {
		a.allLibs = []*library{newLibrary(yt), builtIn}
	}
	// The other services, off until the listener turns them on (services.go).
	a.allLibs = append(a.allLibs, a.makeServices()...)
	plugin.SetOpenURL(mygo.Shell.OpenExternal)
	plugin.SetAppVersion(mygo.App.Version())
	plugin.SetWebSignIn(a.webSignIn)
	a.plugins = plugin.Discover(pluginsDir(), userDataDir("plugin-data"))
	a.headers = &headerPlugins{}
	music.ImageHeaders = a.headers.image
	for _, p := range a.plugins {
		lib := newLibrary(p)
		if !slices.ContainsFunc(a.allLibs, func(l *library) bool { return l.id == lib.id }) {
			a.allLibs = append(a.allLibs, lib)
		}
	}
	a.enabledChanged()
	a.library = a.libs[0]
	if lib := a.libOf(a.settings.Source); lib != nil {
		a.library = lib
	}
	a.route = route{page: pageHome, src: a.library.id}
	a.local.OnChange(func() {
		a.post(func() { a.libraryChanged(builtIn) })
	})
}

// enabledChanged lists the plugins that are on. There's always one: with all of
// them off in the settings, as by hand, it's the built-in one.
func (a *app) enabledChanged() {
	a.libs = nil
	for _, lib := range a.allLibs {
		if a.settingsEnable(lib.id) {
			a.libs = append(a.libs, lib)
		}
	}
	if len(a.libs) == 0 && len(a.allLibs) > 0 {
		a.libs = a.allLibs[:1]
	}
	if a.headers != nil {
		var on []*plugin.Plugin
		for _, lib := range a.libs {
			if p := pluginOf(lib); p != nil {
				on = append(on, p)
			}
		}
		a.headers.set(on)
	}
}

// settingsEnable reports whether the settings have the source of id on: a
// service only once turned on (EnabledServices), any other until turned off.
func (a *app) settingsEnable(id string) bool {
	if optInService(id) {
		return slices.Contains(a.settings.EnabledServices, id)
	}
	return !slices.Contains(a.settings.DisabledPlugins, id)
}

// setPluginEnabled turns a plugin on or off. Off, it stops, its pages go, and if
// it's the one showing, the first one on takes over; its songs still queued say
// they're gone. The last one on can't go.
func (a *app) setPluginEnabled(lib *library, on bool) {
	if !on && len(a.libs) == 1 && a.libs[0] == lib {
		return
	}
	not := func(id string) bool { return id == lib.id }
	if optInService(lib.id) {
		enabled := slices.DeleteFunc(slices.Clone(a.settings.EnabledServices), not)
		if on {
			enabled = append(enabled, lib.id)
		}
		a.settings.EnabledServices = enabled
	} else {
		disabled := slices.DeleteFunc(slices.Clone(a.settings.DisabledPlugins), not)
		if !on {
			disabled = append(disabled, lib.id)
		}
		a.settings.DisabledPlugins = disabled
	}
	a.enabledChanged()
	if !on {
		if a.library == lib {
			a.leaveSource()
		}
		if closer, ok := lib.src.(interface{ Close() }); ok {
			go closer.Close()
		}
	}
	a.changed()
}

// pluginsDir is where plugins are dropped in.
func pluginsDir() string { return userDataDir("plugins") }

// sourceByID finds the source a track says it's of, for the player.
func (a *app) sourceByID(id string) music.Source {
	if lib := a.libOf(id); lib != nil {
		return lib.src
	}
	return nil
}

// closeSources stops the plugins, which end with the app.
func (a *app) closeSources() {
	for _, p := range a.plugins {
		p.Close()
	}
}

// Run runs the app until it quits.
func Run() error {
	// Opening the app again shows the running one's window: Linux and
	// Windows would start another, with a second tray icon. Asked before
	// anything else, so the second one touches no data on its way out.
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	a := &app{
		signInOver:  new(atomic.Pointer[mygo.Window]),
		settingText: map[string]*string{},
		lyricAt:     -1,
		cacheUsed:   -1,
		winStates:   newWindowStateStore(),
		snapLayout:  true,
	}
	a.winStates.sanitize = func(states map[string]mygo.WindowState) {
		if npMadeFull[a] {
			if st, ok := states[mainWindowStateKey]; ok {
				st.FullScreen = false
				states[mainWindowStateKey] = st
			}
		}
	}
	mygo.App.SetWindowStateStore(a.winStates)
	// No updates until TubeMusic publishes signed releases of its own:
	// mygo-music's feed would replace it with mygo-music.
	// a.useUpdater(i18n.Resolve(loadSettings().Language, systemLanguages()))
	mygo.App.WhenReady(func() {
		a.settings = loadSettings()
		a.settings.applyAppearance()
		i18n.SetLanguage(i18n.Resolve(a.settings.Language, systemLanguages()))
		a.makeSources()
		// Before the window: on Windows it lays out its content as it is
		// made, and the view asks the player what plays.
		a.art = newArtCache(a.post)
		a.pl = player.New(a.post)
		a.pl.Quiet = func(fn func()) { mygo.RunOnMain(fn) }
		a.pl.Source = a.sourceByID
		a.pl.Failed = a.sourceFailed
		a.pl.Quality = func() string { return a.settings.Quality }
		a.pl.Normalize = func() bool { return a.settings.Normalize }
		a.pl.Cache = newSongCache(a.settings.CacheMB)
		a.pl.Changed = func() {
			a.keepSession()
			a.syncThumbBar()
			a.syncPlayTray()
		}
		a.volume = a.settings.Volume
		a.pl.SetVolume(a.volume)
		// Equaliser.
		a.pl.SetEQ(a.settings.eq())
		// Start Hidden until listeners, thumb bar, and Windows transition
		// suppression are attached: otherwise NativeHandle or IsVisible
		// forces Show early, and a restored maximized window animates growing
		// from its normal bounds on startup.
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:         mygo.App.Name(),
			Width:         defaultWinWidth,
			Height:        defaultWinHeight,
			MinWidth:      880,
			MinHeight:     580,
			StateKey:      mainWindowStateKey,
			Hidden:        true,
			TitleBarStyle: mygo.TitleBarHidden,
			// The window buttons, 46 by 32 (Linux, Windows).
			TitleBarHeight: buttonsHeight,
			// Inset from the corner, within the sidebar, as macOS 26's
			// apps with a sidebar place them.
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			Vibrancy:             mygo.VibrancySidebar,
			BackgroundColor:      "light-dark(#f9f9f9, #282828)",
			Content:              ui.View(a.view),
		})
		a.setMenu()
		a.boot()
		// The notch player is macOS's, over its menu bar: elsewhere it would
		// hang at the top of the screen as a black box.
		if runtime.GOOS == "darwin" {
			a.notch = newNotch(a)
		}
		// From the menu bar alone, the Dock icon shows while the window
		// does.
		a.win.OnShow(func() {
			a.snapLayout = true
			a.pageOffOK = false
			a.syncDock()
		})
		a.win.OnHide(func() {
			a.snapLayout = true
			a.pageOffOK = false
			a.syncDock()
			// Hidden, it draws nothing for a while: what the heap took for
			// the pages it showed goes back to the system, which Go would
			// keep for minutes.
			go debug.FreeOSMemory()
		})
		a.hookWindowState()
		// Shown or switched to a while after, it shows what's new.
		a.win.OnFocus(a.freshenHome)
		a.applyTray()
		a.setupThumbBar()
		a.syncDockMenu()
		for _, link := range a.links {
			a.openLink(link)
		}
		a.links = nil
		// Closing the window hides it: music plays on, and the Dock icon
		// or the tray's brings it back. A Linux desktop without a tray
		// has neither, so there closing it quits.
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if a.quitting {
				return
			}
			e.PreventDefault()
			a.saveWindowState()
			if runtime.GOOS == "darwin" || a.tray != nil {
				a.win.Hide()
			} else {
				mygo.App.Quit()
			}
		})
		a.restoreMiniPlayer()
		if !a.miniOpen {
			a.showInitialMain()
		} else {
			a.syncDock()
		}
		if shotHook != nil {
			shotHook(a)
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.quitting = true
		if npMadeFull[a] && a.win != nil {
			delete(npMadeFull, a)
			a.win.SetFullScreen(false)
		}
		a.saveWindowState()
		a.settings.Volume = a.volume
		a.settings.save()
		a.saveSession()
	})
	// Windows leaves an icon in the notification area after its app until
	// the pointer passes over it.
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if a.tray != nil {
			a.tray.Destroy()
		}
		a.closeSources()
	})
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnActivate(func(bool) { a.showMain() })
	mygo.App.OnSecondInstance(func([]string, string) { a.showMain() })
	// The installed app's scheme is registered as it's installed; the
	// development app, which isn't, registers its own every time it starts.
	if mygo.IsDev() {
		if err := mygo.App.RegisterURLScheme(linkScheme); err != nil {
			log.Printf("registering %s links: %v", linkScheme, err)
		}
	}
	mygo.App.OnOpenURL(func(link string) {
		if a.win == nil {
			a.links = append(a.links, link)
			return
		}
		a.openLink(link)
	})
	return mygo.App.Run()
}
