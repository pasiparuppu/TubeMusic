package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Radios play on without end: a station of a source, whose StationNext goes on
// giving tracks. The player knows one by a name, which says all the app needs
// after a restart: the source, the station, and what it's called.

// radioName names a station for the player.
func radioName(src string, st *music.Station) string {
	return src + "\x00" + st.ID + "\x00" + st.Name
}

// radioParts takes a radio's name apart.
func radioParts(name string) (src, id, label string) {
	parts := strings.SplitN(name, "\x00", 3)
	if len(parts) != 3 {
		return "", "", ""
	}
	return parts[0], parts[1], parts[2]
}

// radioLabel names a radio as the listener knows it.
func radioLabel(name string) string {
	_, _, label := radioParts(name)
	return label
}

func playable(tracks []music.Track) []music.Track {
	var out []music.Track
	for _, t := range tracks {
		if !t.Unavailable {
			out = append(out, t)
		}
	}
	return out
}

// radioFeed returns what gives the radio name more tracks: it loads them
// on a goroutine, and gives them to got on the main thread, none if it
// cannot.
func (a *app) radioFeed(name string) func(got func([]music.Track)) {
	return func(got func([]music.Track)) {
		src, id, _ := radioParts(name)
		lib := a.libOf(src)
		if lib == nil {
			got(nil)
			return
		}
		go func() {
			// A batch may hold only what the listener can't play: ask again
			// for those.
			var tracks []music.Track
			var err error
			for tries := 0; tries < 3 && len(tracks) == 0; tries++ {
				var more []music.Track
				more, err = lib.src.StationNext(id)
				if err != nil {
					break
				}
				tracks = playable(more)
			}
			a.post(func() {
				if err != nil {
					a.problem(lib, err, T("The station didn't answer"))
				}
				got(tracks)
			})
		}()
	}
}

// playStation plays a station, or goes on playing it.
func (a *app) playStation(lib *library, st *music.Station) {
	if lib.signedOut() {
		a.promptSignIn(lib)
		return
	}
	name := radioName(lib.id, st)
	if a.pl.Radio() == name {
		if !a.pl.Playing() {
			a.pl.TogglePlay()
		}
		return
	}
	a.radioStarting = name
	feed := a.radioFeed(name)
	feed(func(tracks []music.Track) {
		if a.radioStarting != name {
			return
		}
		a.radioStarting = ""
		if len(tracks) == 0 {
			a.toast = T("This station can't play right now. Try again later.")
			return
		}
		a.pl.PlayRadio(name, tracks, feed)
	})
}

// exitRadio stops the radio playing, but not the song it plays.
func (a *app) exitRadio() {
	name := a.pl.Radio()
	if name == "" {
		return
	}
	a.pl.EndRadio()
	a.toast = Tf("Left %s", radioLabel(name))
}

// loadStations loads a source's stations, once.
func (a *app) loadStations(lib *library) {
	if lib.stationsBusy || lib.stationsOnce {
		return
	}
	lib.stationsBusy, lib.stationsErr = true, ""
	go func() {
		stations, err := lib.src.Stations()
		a.post(func() {
			lib.stationsBusy = false
			if err != nil {
				lib.stationsErr = a.problem(lib, err, T("Couldn't load the stations"))
				return
			}
			lib.stations, lib.stationsOnce = stations, true
		})
	}()
}

// stationsPage is the source's stations, as the design's Radio page: its
// title over a grid of their lockups, a click on one playing it.
func (a *app) stationsPage(c *ui.Context) {
	lib := a.library
	if !lib.stationsOnce && !lib.stationsBusy {
		a.centered(c, lib.stationsErr, func() { a.loadStations(lib) })
		return
	}
	a.scrollPage(c, func() {
		a.pageTitle(c, a.builtinTitle("stations"), nil)
		switch {
		case !lib.stationsOnce:
			s := a.pageShimmer(c)
			a.lockupsSkeleton(c, s, lockupsAcross(windowWidth(c), false), false)
		case len(lib.stations) == 0:
			a.empty(c, T("No stations yet"))
		default:
			a.lockupGrid(c, len(lib.stations), false, func(c *ui.Context, i int) {
				a.stationCard(c.Key(lib.stations[i].ID), &lib.stations[i])
			})
		}
	})
}

// stationCard is a station's cover over its name: a click plays it.
func (a *app) stationCard(c *ui.Context, st *music.Station) {
	lib := a.library
	if a.coverCardWith(c, st.Name, st.ImageURL, iconRadio, st.Description, func() { a.playStation(lib, st) }) {
		a.playStation(lib, st)
	}
}
