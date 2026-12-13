package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"bitchord/internal/i18n"
)

// settings are the listener's choices, kept in settings.json in the user
// data directory.
type settings struct {
	// Language is what the app speaks: i18n.English or i18n.Chinese, or
	// i18n.System for the system's.
	Language string `json:"language"`
	// Source is the ID of the source last used.
	Source string `json:"source,omitempty"`
	// DisabledPlugins are the IDs of the plugins turned off. All are on until
	// then, the built-in one included.
	DisabledPlugins []string `json:"disabledPlugins,omitempty"`
	// EnabledServices are the IDs of the built-in services that are off
	// until the listener turns them on, which they did (services.go).
	EnabledServices []string `json:"enabledServices,omitempty"`
	// PluginsChecked is when plugins were last checked for new versions, once a
	// day, and PluginUpdates the versions found, by plugin.
	PluginsChecked time.Time         `json:"pluginsChecked,omitzero"`
	PluginUpdates  map[string]string `json:"pluginUpdates,omitempty"`
	// Notch shows the quick player around the notch: the listener turns
	// it on.
	Notch bool `json:"notch"`
	// NotchActivity shows the cover and the music's levels beside the
	// notch while music plays, which hides the menu bar there.
	NotchActivity bool `json:"notchActivity"`
	// NotchVirtual keeps a notch of the app's own showing at the top of a
	// display without one; else it shows only while the pointer asks.
	NotchVirtual bool `json:"notchVirtual"`
	// NotchGreeted says the notch showed itself, once, as the first song
	// played (greet).
	NotchGreeted bool `json:"notchGreeted"`
	// Quality is what's asked of sources: standard, high or lossless. A source
	// may ignore it.
	Quality string `json:"quality"`
	// Appearance is light, dark, or system to follow the system.
	Appearance string `json:"appearance"`
	// Volume is where the volume was left, from 0 to 1.
	Volume float64 `json:"volume"`
	// Normalize evens out the loudness of tracks, by what their source
	// measured of each.
	Normalize bool `json:"normalize"`
	// AppIcon is where the app's icon shows on macOS (appIcons); elsewhere
	// it is always in the notification area.
	AppIcon string `json:"appIcon"`
	// CacheMB is how many megabytes the songs kept on disk may take; 0
	// keeps none.
	CacheMB int `json:"cacheMB"`
	// MiniOnTop keeps the Mini Player over all other windows, as the
	// design's KeepMiniPlayerOnTop.
	MiniOnTop bool `json:"miniOnTop"`
	// SimultaneousDownloads lets songs download several at once, rather than
	// one at a time, as Activity's checkbox says.
	SimultaneousDownloads bool `json:"simultaneousDownloads"`
	// PlayerAtTop puts the player bar across the top of the content, off
	// macOS; by default it runs along the foot of it.
	PlayerAtTop bool `json:"playerAtTop"`

	// Equaliser.
	// EQOn turns the equaliser on. EQPreset is the preset it's set to: the
	// English name of one that comes with it (eqPresets), the name of one
	// of EQPresets, or eqManual once a slider moved; "" is Flat. EQPreamp
	// and EQGains are its levels in dB, the bands' from 32 Hz up.
	EQOn     bool        `json:"eqOn"`
	EQPreset string      `json:"eqPreset,omitempty"`
	EQPreamp float64     `json:"eqPreamp"`
	EQGains  [10]float64 `json:"eqGains"`
	// EQPresets are the listener's own presets, made in the equaliser.
	EQPresets []eqPreset `json:"eqPresets,omitempty"`

	path string // where they were loaded from, and are saved to
}

func defaultSettings() settings {
	return settings{Language: i18n.System, NotchActivity: true, Quality: "high", Appearance: "system", Volume: 0.8, Normalize: true, AppIcon: "dock-and-menubar", CacheMB: 2048, MiniOnTop: true, SimultaneousDownloads: true}
}

func settingsPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// loadSettings reads the settings, or returns the defaults.
func loadSettings() settings {
	s := defaultSettings()
	if path, err := settingsPath(); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			json.Unmarshal(b, &s)
		}
		s.path = path
	}
	// The settings have no choice of the language, as the design's
	// haven't: the app follows the system's, whatever was chosen before.
	// The appearance is chosen on the Appearance page.
	s.Language = defaultSettings().Language
	if !validAppearance(s.Appearance) {
		s.Appearance = defaultSettings().Appearance
	}
	return s
}

// save keeps the settings where they were loaded from; defaults that were
// never loaded, as in tests, are not saved.
func (s settings) save() error {
	path := s.path
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// applyAppearance makes the windows light, dark, or follow the system. Only
// a new one: it repaints every window, waiting for the main thread, and any
// setting changed applies it.
func (s settings) applyAppearance() {
	src := mygo.ThemeSystem
	switch s.Appearance {
	case "light":
		src = mygo.ThemeLight
	case "dark":
		src = mygo.ThemeDark
	}
	if src != mygo.Theme.Source() {
		mygo.Theme.SetSource(src)
	}
}

// themes are the appearances the windows can take, as the Appearance
// page offers them.
var themes = []struct{ id, label string }{
	{"system", N("Use System Setting")},
	{"light", N("Light")},
	{"dark", N("Dark")},
}

// validAppearance reports whether s is one of themes.
func validAppearance(s string) bool {
	for _, t := range themes {
		if t.id == s {
			return true
		}
	}
	return false
}

// qualityLevels are what can be asked of sources, by what they sound like.
var qualityLevels = []struct{ level, label string }{
	{"standard", N("Standard")},
	{"high", N("High")},
	{"lossless", N("Lossless")},
}

// cacheLimits are the sizes the song cache may take, in megabytes.
var cacheLimits = []struct {
	mb    int
	label string
}{
	{0, N("Off")},
	{1024, N("1 GB")},
	{2048, N("2 GB")},
	{5120, N("5 GB")},
	{10240, N("10 GB")},
}
