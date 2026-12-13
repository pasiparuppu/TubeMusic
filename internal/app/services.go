package app

import (
	"log"

	"github.com/egoist/mygo"

	"bitchord/internal/jellyfin"
	"bitchord/internal/music"
	"bitchord/internal/plex"
	"bitchord/internal/plugin"
	"bitchord/internal/soundcloud"
	"bitchord/internal/subsonic"
	"bitchord/internal/tidal"
)

// The services built into the app besides YouTube Music and the listener's
// files: their own servers (Jellyfin, Plex, Subsonic) and streaming services
// that serve audio without DRM (SoundCloud, Tidal). Each is off until the
// listener turns it on in Settings > General, as it needs setting up or
// signing in first: a new listener sees YouTube Music and their files alone.

// serviceIDs are the services that are off until turned on, in the order
// Settings lists them.
var serviceIDs = []string{jellyfin.SourceID, plex.SourceID, subsonic.SourceID, soundcloud.SourceID, tidal.SourceID}

// optInService reports whether id is one of serviceIDs.
func optInService(id string) bool {
	for _, s := range serviceIDs {
		if s == id {
			return true
		}
	}
	return false
}

// makeServices makes the services, none started: they ask nothing of their
// servers until used. One that can't be made is left out.
func (a *app) makeServices() []*library {
	open := func(url string) error { return mygo.Shell.OpenExternal(url) }
	type maker func() (music.Source, error)
	makers := []struct {
		id   string
		make maker
	}{
		{jellyfin.SourceID, func() (music.Source, error) { return jellyfin.New(userDataDir(jellyfin.SourceID), open) }},
		{plex.SourceID, func() (music.Source, error) { return plex.New(userDataDir(plex.SourceID), open) }},
		{subsonic.SourceID, func() (music.Source, error) { return subsonic.New(userDataDir(subsonic.SourceID), open) }},
		{soundcloud.SourceID, func() (music.Source, error) {
			return soundcloud.New(userDataDir(soundcloud.SourceID), func(url, cookiesOf string, until []string) (string, error) {
				// The window tells the site the agent the API calls go with,
				// as the cookies it gives were issued to that agent; its
				// bot check, if it asks, opens in the same window.
				return a.webSignIn(plugin.WebSignIn{Plugin: soundcloud.SourceID, Name: "SoundCloud", URL: url, CookiesOf: cookiesOf, Until: until, UserAgent: soundcloud.UserAgent})
			})
		}},
		{tidal.SourceID, func() (music.Source, error) { return tidal.New(userDataDir(tidal.SourceID), open) }},
	}
	var libs []*library
	for _, m := range makers {
		src, err := m.make()
		if err != nil {
			log.Printf("%s: %v", m.id, err)
			continue
		}
		libs = append(libs, newLibrary(src))
	}
	return libs
}
