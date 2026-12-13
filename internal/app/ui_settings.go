package app

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
	"bitchord/internal/local"
	"bitchord/internal/music"
	"bitchord/internal/plugin"
)

// The settings, as the design's SettingsPage: a NavigationView without
// its pane, whose header is a BreadcrumbBar, showing MainSettingsPage, a
// card (NavigatorButtonStyle) for each of the pages under it and what's
// said about the app, or one of those pages, with its cards
// (SettingContainerView) in groups (PivotStackStyle). The breadcrumb's
// first crumb goes back to the main page.

// The pages of the settings, as a.settingsPage names them; "" is the main
// page.
const (
	settingsMain       = ""
	settingsGeneral    = "general"
	settingsAppearance = "appearance"
	settingsPlayback   = "playback"
	settingsFiles      = "files"
	settingsAdvanced   = "advanced"
)

// openSettings shows the settings in the main window, as a page under the
// transport bar, as the design navigates to SettingsPage.
func (a *app) openSettings() {
	a.measureCache()
	a.open(route{page: pageSettings})
	a.showMain()
}

// openPlugins shows the settings' General page, where plugins are installed
// and set up.
func (a *app) openPlugins() {
	a.settingsPage = settingsGeneral
	a.openSettings()
}

// changed applies the settings everywhere and keeps them.
func (a *app) changed() {
	a.settings.save()
	a.settings.applyAppearance()
	if a.notch != nil {
		a.notch.setEnabled(a.settings.Notch)
	}
	a.redraw()
}

// systemLanguages are the languages the system prefers; tests replace it.
var systemLanguages = func() []string { return mygo.App.PreferredLanguages() }

// setLanguage speaks another language from now on: the views say it as they
// redraw; the menus, and what the sources wrote out in it, are made anew.
func (a *app) setLanguage(code string) {
	a.settings.Language = code
	i18n.SetLanguage(i18n.Resolve(code, systemLanguages()))
	a.changed()
	if a.win != nil {
		a.setMenu()
		a.refreshTray()
		a.refreshDockMenu()
	}
	if lib := a.libOf(local.ID); lib != nil {
		a.libraryChanged(lib)
	}
	// A plugin's pages are in the language it was asked in.
	if lib := a.library; pluginOf(lib) != nil {
		a.libraryChanged(lib)
	}
}

// choice is a combo box of labels, to translate, reporting the index of the
// one chosen once it changes. Its label, for assistive technology, is label.
func choice(c *ui.Context, key, label string, labels []string, at int, p palette) (int, bool) {
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = T(l)
	}
	chosen := names[max(at, 0)]
	if comboBox(c.Key(key), &chosen, names, p).Label(label).Changed() {
		for i, n := range names {
			if n == chosen {
				return i, true
			}
		}
	}
	return at, false
}

// settingsSubPage is a page under the main one: what it's called, what
// its card on the main page says of it and shows, and what it draws.
type settingsSubPage struct {
	id, title, desc string
	icon            *ui.SVG
	draw            func()
}

// settingsState is what the settings keep between frames that the
// settings don't: which of its expanders are shut. Main thread only.
type settingsState struct {
	foldersShut bool            // the local files' folders
	shut        map[string]bool // plugins' cards, by ID
}

// settingsStates are the settings' states, by app.
var settingsStates = map[*app]*settingsState{}

func (a *app) settingsUI() *settingsState {
	st := settingsStates[a]
	if st == nil {
		st = &settingsState{shut: map[string]bool{}}
		settingsStates[a] = st
	}
	return st
}

// The settings' measures, as SettingsPage lays its pages out, under its row
// 0 (MainPage_TransportBar_Height), which the page's insets keep for the
// transport bar. The NavigationView is in 26 from the
// start, 21 under that and 10 from the end; its header in 12 more, 12
// over the page; the page's stack (SettingsStackStyle) in 13 at its sides,
// 48 over its foot, in a column at most StandardControlMaxWidth wide.
const (
	settingsNavStart   = 26
	settingsNavTop     = 21
	settingsNavEnd     = 10
	settingsStackInset = 13
	settingsInsetStart = settingsNavStart + settingsStackInset
	settingsInsetEnd   = settingsNavEnd + settingsStackInset
	settingsMaxWidth   = 1000
)

// settingsPageView is the settings page, in the content column of the main
// window, its transport bar over it.
func (a *app) settingsPageView(c *ui.Context) {
	p := a.pal
	top, bottom := a.insets(c)
	pages := a.settingsPages(c, p)
	var current *settingsSubPage
	for i := range pages {
		if pages[i].id == a.settingsPage {
			current = &pages[i]
		}
	}
	// SettingsPage is on SettingsPageBackground, its NavigationView's
	// panes clear over it.
	ui.Column(c).Grow(1).MinHeight(0).Background(settingsPageColor(p)).TextColor(p.text).AlignItems(ui.Stretch).Children(func() {
		// Row 0, where the transport bar is over the page.
		ui.Box(c).Height(top).Shrink(0)
		ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).
			Margin(settingsNavTop, settingsNavEnd, settingsNavEnd+bottom, settingsNavStart).Children(func() {
			a.settingsBreadcrumb(c, p, current)
			id := settingsMain
			if current != nil {
				id = current.id
			}
			ui.Scroll(c.Key("page-" + id)).Grow(1).MinHeight(0).Children(func() {
				// The page comes in as one navigated to, up from below.
				ui.Column(c).MaxWidth(settingsMaxWidth).AlignItems(ui.Stretch).Transition(pageEntrance).Children(func() {
					ui.Column(c).Margin(0, settingsStackInset, 48, settingsStackInset).AlignItems(ui.Stretch).Children(func() {
						if current != nil {
							current.draw()
							return
						}
						for _, pg := range pages {
							a.settingsNavigator(c.Key(pg.id), p, pg)
						}
					})
					if current == nil {
						a.settingsAbout(c, p)
					}
				})
			})
		})
	})
}

// settingsBreadcrumb is the NavigationView's header, its BreadcrumbBar: the
// way to the page showing, in 34 SemiBold, each crumb but the last in
// secondary text, primary under the pointer and tertiary pressed, going
// back to it; a chevron of 16 after each, padded 11 before, 12 after and 4
// over.
func (a *app) settingsBreadcrumb(c *ui.Context, p palette, current *settingsSubPage) {
	ui.Row(c.Key("breadcrumb")).MaxWidth(settingsMaxWidth).Margin(0, 0, 12, 12).AlignItems(ui.Center).Shrink(0).Children(func() {
		if current == nil {
			styledText(c, T("Settings"), textXLargeEmph).SingleLine().Shrink(1).MinWidth(0).Role(ui.RoleHeading)
			return
		}
		b := ui.ButtonBase(c.Key("crumb")).Label(T("Settings")).Shrink(0).FocusRing(true)
		fg := p.muted
		switch {
		case b.Pressed():
			fg = p.faint
		case b.Hovered():
			fg = p.text
		}
		b.TextColor(b.AnimateColor("fg", fg, fluentFast)).Children(func() {
			styledText(c, T("Settings"), textXLargeEmph).SingleLine()
		})
		if b.Clicked() {
			a.settingsPage = settingsMain
			a.installer.marked = "" // a plugin just installed is marked until the listener leaves
		}
		ui.Icon(c, atWeight(iconForward, symbolRegular)).Size(16, 16).TextColor(p.muted).Margin(4, 12, 0, 11).Shrink(0)
		styledText(c, current.title, textXLargeEmph).SingleLine().Shrink(1).MinWidth(0).Role(ui.RoleHeading)
	})
}

// settingsNavigator is a card of the main page leading to a page under it,
// as NavigatorButtonStyle: at least 64 tall, padded 16 at its start and 8
// at its end, 4 under the one before, on ExpanderHeaderBackground edged
// with its border, ToggleButton's fills and borders under the pointer and
// pressed; its icon of 16 in a column 48 wide, 5 in, what it is and what
// it has, and a chevron of 10, 20 after them and 8 in from the end.
func (a *app) settingsNavigator(c *ui.Context, p palette, pg settingsSubPage) {
	f := p.fluent
	b := ui.ButtonBase(c).Label(pg.title).MinHeight(64).Padding(0, 8, 0, 16).Margin(4, 0, 0, 0).
		Radius(radiusControl).AlignItems(ui.Center).FocusRing(true)
	bg := f.cardFill.Over(settingsPageColor(p))
	switch {
	case b.Pressed():
		bg = f.controlFillPressed.Over(settingsPageColor(p))
		b.Border(1, f.controlStroke)
	case b.Hovered():
		bg = f.controlFillHover.Over(settingsPageColor(p))
		b.Border(1, f.controlStroke).BorderLinearGradient(elevation(32, f.controlStrokeSecondary, f.controlStroke, p.dark))
	default:
		b.Border(1, f.cardStroke)
	}
	b.Background(b.AnimateColor("bg", bg, fluentFast))
	b.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MinHeight(64).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(48).Shrink(0).Children(func() {
				// SettingButtonSFFontIconStyle: 16, Normal.
				ui.Icon(c, atWeight(pg.icon, symbolRegular)).Size(symbolSize(16), symbolSize(16)).MarginStart(5)
			})
			settingsText(c, p, pg.title, pg.desc)
		})
		ui.Icon(c, atWeight(iconForward, symbolBold)).Size(10, 10).Margin(0, 8, 0, 20).Shrink(0)
	})
	if b.Clicked() {
		a.settingsPage = pg.id
	}
}

// settingsAbout is what MainSettingsPage says of the app under its cards,
// 14 in and 28 under them: its name in HeadlineEmph, its version 10 under
// it in body text, and, where it updates itself, a hyperlink 10 under that
// that checks for a new version.
func (a *app) settingsAbout(c *ui.Context, p palette) {
	ui.Column(c.Key("about")).Margin(-20, 0, 10, 14).AlignItems(ui.Start).Children(func() {
		styledText(c, Tf("About %s", mygo.App.Name()), textHeadlineEmph)
		textBody.on(ui.Text(c, Tf("Current Version %s", mygo.App.Version()))).Margin(10, 0, 0, 0).Selectable()
		if a.updates {
			// SettingsHyperlinkStyle: body text in ButtonAccentTextFillColorPrimary.
			l := ui.ButtonBase(c.Key("check-updates")).Label(T("Check for Updates")).Margin(10, 0, 0, 0).FocusRing(true)
			fg := p.accentText
			switch {
			case l.Pressed():
				fg = p.accentText.Alpha(0.5)
			case l.Hovered():
				fg = p.accentText.Alpha(0.8)
			}
			l.TextColor(l.AnimateColor("fg", fg, fluentFast)).Children(func() {
				textBody.on(ui.Text(c, T("Check for Updates")))
			})
			if l.Clicked() {
				checkForUpdates()
			}
		}
	})
}

// settingsPageColor is SettingsPageBackground, under the pages of the
// settings and inside their expanders: SolidBackgroundFillColorQuarternary
// in the light, Secondary in the dark.
func settingsPageColor(p palette) ui.Color {
	if p.dark {
		return argb("#FF1C1C1C")
	}
	return argb("#FFFFFFFF")
}

// settingsPivot is a group of a page's cards, as PivotStackStyle: 20 over
// the next.
func settingsPivot(c *ui.Context, cards func()) {
	ui.Column(c).Margin(0, 0, 20, 0).AlignItems(ui.Stretch).Children(cards)
}

// settingsRow is a setting, as the design's SettingContainerView: a card
// 4 under the one before, saying what it is and what it means, its control
// at its end.
func settingsRow(c *ui.Context, p palette, label, desc string, control func()) {
	settingsCard(c, p).Margin(4, 0, 0, 0).Children(func() { settingsRowView(c, p, label, desc, control) })
}

// settingsCard is a card of the settings, as the design's NonExpanderGrid:
// ExpanderHeaderBackground, CardBackgroundFillColorDefault over the page,
// edged with CardStroke, with corners of a control.
func settingsCard(c *ui.Context, p palette) ui.Element {
	f := p.fluent
	return ui.Column(c).Radius(radiusControl).Background(f.cardFill.Over(settingsPageColor(p))).Border(1, f.cardStroke)
}

// settingsRowView is a row of the settings, as the design's
// SettingContainerView: at least 64 tall, padded 16 at its start and 8 at
// its end, what it is and what it means, then its control, which keeps 10
// from the end (ToggleSwitchInExpanderStyle, SettingsDetailComboBoxStyle,
// SettingsDetailButtonStyle).
func settingsRowView(c *ui.Context, p palette, label, desc string, control func()) {
	ui.Row(c).MinHeight(64).PaddingStart(16).PaddingEnd(8).AlignItems(ui.Center).Children(func() {
		settingsText(c, p, label, desc)
		ui.Row(c).MarginEnd(10).Shrink(0).AlignItems(ui.Center).Children(control)
	})
}

// settingsHeader and settingsDescription are SettingsPageItemHeaderStyle,
// body text 20 a line, and SettingsPageItemDescriptionStyle, caption text
// 16 a line at 60%.
var (
	settingsHeader      = textStyle{14, 20, weightRegular}
	settingsDescription = textStyle{textCaption1.size, 16, weightRegular}
)

// settingsText is what a setting is, and what it means 4 under it, kept 24
// from what's after it, padded 12 over and under, as
// StackPanelInExpanderStyle.
func settingsText(c *ui.Context, p palette, label, desc string) {
	ui.Column(c).Grow(1).Shrink(1).MinWidth(0).PaddingY(12).Children(func() {
		settingsHeader.on(ui.Text(c, label))
		if desc != "" {
			settingsDescription.on(ui.Text(c, desc)).Opacity(0.6).Margin(4, 24, 0, 0)
		}
	})
}

// settingsSwitch is a ToggleSwitch of the settings: what it's set to, On or
// Off, 12 before the switch, as WinUI's says it. It returns the switch.
func settingsSwitch(c *ui.Context, on *bool, disabled bool, p palette) ui.Element {
	var sw ui.Element
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		state := T("Off")
		if *on {
			state = TC("On", "switch")
		}
		fg := p.text
		if disabled {
			fg = p.fluent.textDisabled
		}
		textBody.on(ui.Text(c, state)).SingleLine().TextColor(fg)
		sw = fluentSwitch(c, on, disabled, p)
	})
	return sw
}

// settingsPages are the pages under the main one, those that apply here,
// in the design's order: General, Playback, Files and Advanced.
func (a *app) settingsPages(c *ui.Context, p palette) []settingsSubPage {
	pages := []settingsSubPage{
		{settingsGeneral, T("General"), T("Plugins, accounts and sign-in"), iconSettings, func() { a.generalPage(c, p) }},
		{settingsAppearance, T("Appearance"), a.appearanceBlurb(), iconLaptop, func() { a.appearancePage(c, p) }},
		{settingsPlayback, T("Playback"), T("Loudness and audio quality"), iconVolume, func() { a.playbackPage(c, p) }},
	}
	if a.local != nil && a.libOf(local.ID) != nil {
		pages = append(pages, settingsSubPage{settingsFiles, T("Files"), T("Where your music files are found"), iconFolder, func() { a.filesPage(c, p) }})
	}
	return append(pages, settingsSubPage{settingsAdvanced, T("Advanced"), T("The song cache, the Mini Player and more"), iconFlask, func() { a.advancedPage(c, p) }})
}

// generalPage is GeneralSettingsPage, whose Sync Library its plugins take
// the place of: installing one, then a card for each, then, on macOS,
// where the app's icon shows.
func (a *app) generalPage(c *ui.Context, p palette) {
	settingsPivot(c, func() {
		settingsRow(c, p, T("Plugins"), T("Plugins made by others bring music from more places. Install only those you trust."), func() {
			a.installMenu(c, p)
		})
		for _, lib := range a.allLibs {
			if lib.id != local.ID {
				a.pluginCard(c.Key(lib.id), lib, p)
			}
		}
	})
	if runtime.GOOS == "darwin" {
		s := &a.settings
		settingsPivot(c, func() {
			settingsRow(c, p, T("App Icon"), T("Shown in the menu bar, it opens the window again after you close it"), func() {
				labels := make([]string, len(appIcons))
				at := 0
				for i, ic := range appIcons {
					labels[i] = ic.label
					if ic.id == s.AppIcon {
						at = i
					}
				}
				if i, ok := choice(c, "app-icon", T("App Icon"), labels, at, p); ok {
					s.AppIcon = appIcons[i].id
					a.changed()
					a.changeAppIcon()
				}
			})
		})
	}
}

// appearanceBlurb says what the Appearance page holds: off macOS, where
// the player bar shows too.
func (a *app) appearanceBlurb() string {
	if layered {
		return T("Theme and where the player shows")
	}
	return T("Light, dark or as the system is")
}

// appearancePage is how the app looks: its theme, light, dark or as the
// system is; and, off macOS, whether the player bar runs along the foot
// of the content, as it does by default, or across its top.
func (a *app) appearancePage(c *ui.Context, p palette) {
	s := &a.settings
	settingsPivot(c, func() {
		settingsRow(c, p, T("Theme"), T("Light, dark or as the system is"), func() {
			labels := make([]string, len(themes))
			at := 0
			for i, t := range themes {
				labels[i] = t.label
				if t.id == s.Appearance {
					at = i
				}
			}
			if i, ok := choice(c, "theme", T("Theme"), labels, at, p); ok {
				s.Appearance = themes[i].id
				a.changed()
			}
		})
		if layered {
			settingsRow(c, p, T("Player Position"), T("Where the player bar shows in the window"), func() {
				labels := []string{N("Bottom"), N("Top")}
				at := 0
				if s.PlayerAtTop {
					at = 1
				}
				if i, ok := choice(c, "player-position", T("Player Position"), labels, at, p); ok {
					s.PlayerAtTop = i == 1
					a.changed()
				}
			})
		}
	})
}

// playbackPage is PlaybackSettingsPage: its Sound Check, evening out the
// loudness, then its audio quality.
func (a *app) playbackPage(c *ui.Context, p palette) {
	s := &a.settings
	settingsPivot(c, func() {
		settingsRow(c, p, T("Even Out Loudness"), T("Adjust each song's volume by what its plugin measured of it, for them to sound as loud as each other"), func() {
			if settingsSwitch(c.Key("normalize"), &s.Normalize, false, p).Label(T("Even Out Loudness")).Changed() {
				a.pl.SetVolume(a.volume)
				a.changed()
			}
		})
	})
	settingsPivot(c, func() {
		settingsRow(c, p, T("Quality"), T("What's asked of plugins that have a choice, from the next song on"), func() {
			labels := make([]string, len(qualityLevels))
			at := 1
			for i, q := range qualityLevels {
				labels[i] = q.label
				if q.level == s.Quality {
					at = i
				}
			}
			if i, ok := choice(c, "quality", T("Quality"), labels, at, p); ok {
				s.Quality = qualityLevels[i].level
				a.changed()
			}
		})
	})
}

// filesPage is FilesSettingsPage: the folders local files are found in, as
// its media folder's expander, each with a button that takes it away and,
// under them, Add Folder and Rescan, then whether local files show at all.
func (a *app) filesPage(c *ui.Context, p palette) {
	lib := a.libOf(local.ID)
	st := a.settingsUI()
	folders := a.local.Folders()
	status := ""
	if a.local.Scanning() {
		status = T("Looking for music…")
	} else if len(folders) > 0 {
		status = Tf("%d songs found", a.local.TrackCount())
	}
	open := !st.foldersShut
	settingsExpander(c.Key("folders"), p, &open, T("Local Files"), T("Add the folders where your music lives"), status, func() {
		for _, dir := range folders {
			ui.Row(c.Key(dir)).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, atWeight(iconFolder, symbolRegular)).Size(symbolSize(16), symbolSize(16)).Margin(0, 15, 0, 5).Shrink(0)
				textBody.on(ui.Text(c, dir)).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				// BrowseButtonStyle, 10 from the end.
				if textButton(c.Key("remove"), T("Remove"), p, false).Label(Tf("Remove %s", dir)).MarginEnd(10).Shrink(0).Clicked() {
					a.local.RemoveFolder(dir)
				}
			})
		}
		ui.Row(c).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if len(folders) > 0 && textButton(c.Key("rescan"), T("Rescan"), p, a.local.Scanning()).MarginEnd(10).Clicked() {
				a.local.Rescan()
			}
			if standardButton(c.Key("add-folder"), atWeight(iconFolder, symbolRegular), T("Add Folder…"), p).MarginEnd(10).Clicked() {
				a.addMusicFolder()
			}
		})
	}).Margin(4, 0, 0, 0)
	st.foldersShut = !open
	label := Tf("Enable %s", T("Local Files"))
	settingsRow(c, p, label, "", func() { a.pluginSwitch(c, lib, p) })
}

// advancedPage is AdvancedSettingsPage: the song cache, as its Store cache;
// keeping the Mini Player on top; on macOS, the notch player; and checking
// for updates, as its last.
func (a *app) advancedPage(c *ui.Context, p palette) {
	s := &a.settings
	settingsPivot(c, func() {
		settingsRow(c, p, T("Song Cache"), Tf("Songs from elsewhere are kept here to play again at once, without the network. %s", a.cacheUsage()), func() {
			labels := make([]string, len(cacheLimits))
			at := 2
			for i, l := range cacheLimits {
				labels[i] = l.label
				if l.mb == s.CacheMB {
					at = i
				}
			}
			if i, ok := choice(c, "cache", T("Song Cache"), labels, at, p); ok {
				s.CacheMB = cacheLimits[i].mb
				a.changed()
				a.applyCacheLimit()
			}
		})
		settingsRow(c, p, T("Clear the Cache"), T("Delete all the songs kept here"), func() {
			if textButton(c.Key("clear-cache"), T("Clear"), p, a.cacheUsed <= 0).MinWidth(56).Clicked() {
				a.clearCache()
			}
		})
	})
	settingsPivot(c, func() {
		label := T("Keep Mini Player on top of all other windows")
		settingsRow(c, p, label, "", func() {
			if settingsSwitch(c.Key("mini-on-top"), &s.MiniOnTop, false, p).Label(label).Changed() {
				if a.miniWin != nil {
					a.miniWin.SetAlwaysOnTop(s.MiniOnTop)
				}
				a.changed()
			}
		})
	})
	// Only on macOS, the one with a notch player.
	if a.notch != nil {
		settingsPivot(c, func() {
			settingsRow(c, p, T("Show the Notch Player"), T("A small player at the notch on top of the screen, which opens as the pointer rests on it"), func() {
				if settingsSwitch(c.Key("notch"), &s.Notch, false, p).Label(T("Show the Notch Player")).Changed() {
					a.changed()
				}
			})
			settingsRow(c, p, T("Show Activity While Playing"), T("The cover and levels beside the notch, which can cover menu bar icons there"), func() {
				if settingsSwitch(c.Key("activity"), &s.NotchActivity, !s.Notch, p).Label(T("Show Activity While Playing")).Changed() {
					a.changed()
				}
			})
			settingsRow(c, p, T("Keep It Showing Without a Notch"), T("When off, move the pointer to the top center of the screen to bring it up, without covering the menu bar"), func() {
				if settingsSwitch(c.Key("virtual"), &s.NotchVirtual, !s.Notch, p).Label(T("Keep It Showing Without a Notch")).Changed() {
					a.changed()
				}
			})
		})
	}
	if a.updates {
		settingsPivot(c, func() {
			desc := T("Check for a new version once a day")
			if t := lastUpdateCheck(); !t.IsZero() {
				desc = Tf("Check for a new version once a day. Last checked: %s", i18n.Ago(t, time.Now()))
			}
			settingsRow(c, p, T("Check for Updates Automatically"), desc, func() {
				on := updateChecks()
				if settingsSwitch(c.Key("update-checks"), &on, false, p).Label(T("Check for Updates Automatically")).Changed() {
					setUpdateChecks(on)
				}
			})
			settingsRow(c, p, T("Download and Install Automatically"), T("Download new versions in the background, to take effect the next time the app opens"), func() {
				on := updateDownloads()
				if settingsSwitch(c.Key("update-downloads"), &on, !updateChecks(), p).Label(T("Download and Install Automatically")).Changed() {
					setUpdateDownloads(on)
				}
			})
		})
	}
}

// revealFolder shows a folder in the file manager, making it if need be;
// tests replace it.
var revealFolder = func(dir string) {
	os.MkdirAll(dir, 0o755)
	mygo.Shell.OpenPath(dir)
}

// setupNotice says what a plugin that needs setting up wants: what it said, or
// else the settings still empty, or else only that it does. A plugin may need
// something no field holds, such as a program installed or allowed, so the
// fields alone aren't the answer.
func setupNotice(lib *library, info music.Info) string {
	if lib.setupReason != "" {
		return lib.setupReason
	}
	var empty []string
	for _, st := range info.Settings {
		if strings.TrimSpace(lib.src.Setting(st.Key)) == "" {
			empty = append(empty, st.Label)
		}
	}
	if len(empty) > 0 {
		return Tf("Fill in %s for it to work", strings.Join(empty, ", "))
	}
	return Tf("%s needs setting up first", lib.name())
}

// pluginEnabled reports whether a plugin is on.
func (a *app) pluginEnabled(lib *library) bool { return slices.Contains(a.libs, lib) }

// pluginSwitch turns a plugin on or off; the last one on stays.
func (a *app) pluginSwitch(c *ui.Context, lib *library, p palette) {
	on := a.pluginEnabled(lib)
	last := on && len(a.libs) == 1
	if settingsSwitch(c.Key("enabled"), &on, last, p).Label(Tf("Enable %s", lib.name())).Changed() {
		a.setPluginEnabled(lib, on)
	}
}

// guarded is a source with permissions: a plugin.
type guarded interface {
	Permissions() plugin.Permissions
	Granted() bool
	Grant(on bool) error
}

// programsWarning says which programs a plugin wants to start, before the
// listener lets it.
func programsWarning(programs plugin.Programs) string {
	if programs.Any() {
		return T("This plugin wants to start programs, which can do anything you can. Only allow it if you trust it.")
	}
	return Tf("This plugin wants to start %s, which can do anything you can. Only allow it if you trust it.", strings.Join(programs, ", "))
}

// grantPrograms changes the choice off the main thread, as the plugin starts
// over for it, and has the source load again with what it can do now.
func (a *app) grantPrograms(lib *library, g guarded, on bool) {
	go func() {
		err := g.Grant(on)
		a.post(func() {
			if err != nil {
				a.actionFailed(lib, err, T("Couldn't change that"))
				return
			}
			// Starting programs may be what it needed setting up for.
			lib.needsSetup, lib.askedSetup, lib.setupReason = false, false, ""
			a.libraryChanged(lib)
		})
	}()
}

// sourceSetting draws the control a source asks for, falling back to a text
// field saved on submission or blur for legacy or unsupported metadata.
func (a *app) sourceSetting(c *ui.Context, lib *library, st music.Setting, p palette) {
	if a.typedSourceSetting(c, lib, st, p) {
		return
	}
	key := lib.id + "\x00" + st.Key
	text := a.settingText[key]
	if text == nil {
		v := lib.src.Setting(st.Key)
		text = &v
		a.settingText[key] = text
	}
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, st.Label).FontSize(typeCaption).FontWeight(weightRegular)
		in := textBox(c.Key("value"), text, p).AlignSelf(ui.Start).Width(320).MaxWidthPercent(100).Label(st.Label).FontSize(typeBody)
		if in.Submitted() || !in.Focused() && *text != a.pendingSetting(lib, st.Key) {
			a.keepSetting(lib, st.Key, *text)
		}
		if st.Help != "" {
			ui.Text(c, st.Help).FontSize(typeCaption).TextColor(p.muted).LineHeight(1.4)
		}
		if st.Link != "" {
			ui.RichText(c).FontSize(typeCaption).Children(func() { ui.Link(c, st.Link, st.Link) })
		}
	})
}

// keepSetting gives a source a setting, off the main thread, and loads anew
// what it may now be able to show.
func (a *app) keepSetting(lib *library, key, value string) {
	a.saveSetting(lib, key, value, nil)
}

type settingWrite struct{ value string }

// pendingSetting includes a queued edit, even before the source starts saving it.
func (a *app) pendingSetting(lib *library, key string) string {
	if pending := a.settingPending[lib.id+"\x00"+key]; pending != nil {
		return pending.value
	}
	return lib.src.Setting(key)
}

// saveSetting runs completion on the main thread. Typed controls suppress
// duplicate writes themselves and must be able to retry a failed persistence
// or plugin callback even if SetSetting already changed the in-memory value.
func (a *app) saveSetting(lib *library, key, value string, done func(error)) {
	if done == nil && a.pendingSetting(lib, key) == value {
		return
	}
	if a.settingPending == nil {
		a.settingPending = map[string]*settingWrite{}
	}
	pendingKey := lib.id + "\x00" + key
	pending := &settingWrite{value: value}
	a.settingPending[pendingKey] = pending
	// SetSetting persists the whole source map. Keep UI writes in initiation
	// order so controls cannot race the same settings.json temporary file.
	if a.settingSaves == nil {
		a.settingSaves = map[*library]<-chan struct{}{}
	}
	previous := a.settingSaves[lib]
	finished := make(chan struct{})
	a.settingSaves[lib] = finished
	go func() {
		if previous != nil {
			<-previous
		}
		err := lib.src.SetSetting(key, value)
		close(finished)
		a.post(func() {
			if a.settingSaves[lib] == finished {
				delete(a.settingSaves, lib)
			}
			if a.settingPending[pendingKey] == pending {
				delete(a.settingPending, pendingKey)
			}
			if done != nil {
				done(err)
			}
			if err != nil {
				a.toast = Tf("Couldn't keep the setting: %s", err.Error())
				return
			}
			lib.needsSetup, lib.askedSetup, lib.setupReason = false, false, ""
			a.libraryChanged(lib)
			a.loadAccount(lib)
		})
	}()
}
