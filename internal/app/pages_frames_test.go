package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// pagesApp is an app with a Home of the source's own, a playlist, an album,
// an artist and a search, all with covers, for looking at the pages.
func pagesApp() *app {
	a := newTestApp()
	a.account = &music.Account{ID: "1", Name: "Alex"}
	tracks := framesTracks(a)
	band := tracks[0].Artists[0]
	var albums []music.Album
	var lists []music.Playlist
	for i, name := range []string{"Polar Night", "Harbor Lights", "Paper Boats", "Snowfield", "Quiet Hours", "North", "Ferries"} {
		url := fmt.Sprintf("cover:%d", i%3)
		albums = append(albums, music.Album{ID: fmt.Sprint(10 + i), Name: name, ImageURL: url, Artists: []music.Artist{band}, Released: "2026-03-01"})
		lists = append(lists, music.Playlist{ID: fmt.Sprint(30 + i), Name: name + " Mix", ImageURL: url, TrackCount: 20 + i, Owner: "Alex"})
	}
	giveCover(a, "photo", coverImage(ui.RGB(200, 90, 60), ui.RGB(40, 30, 90)))
	artists := []music.Artist{band, {ID: "2", Name: "Tidewater", ImageURL: "photo"}, {ID: "3", Name: "Lumen"}, {ID: "4", Name: "Halcyon", ImageURL: "photo"}, {ID: "5", Name: "Fjord"}, {ID: "6", Name: "Aster"}, {ID: "7", Name: "Wren"}}
	a.home = &music.Browse{Sections: []music.Section{
		{Title: "Made for You", Tracks: tracks[:5]},
		{Title: "New Releases", Albums: albums, MorePage: "new"},
		{Title: "Your Playlists", Playlists: lists},
		{Title: "Artists You Like", Artists: artists},
	}}
	long := append([]music.Track(nil), tracks...)
	for i := range 16 {
		tr := tracks[i%len(tracks)]
		tr.ID = fmt.Sprint("more-", i)
		long = append(long, tr)
	}
	a.playlists["30"] = &music.Playlist{ID: "30", Name: "Evening Walks", Owner: "Alex", Description: "For the long way home, when the streetlights come on one by one.", ImageURL: "cover:0", Tracks: long}
	a.albums["10"] = &albumData{album: &music.AlbumPage{Album: albums[0], Tracks: tracks}}
	band.ImageURL = "photo"
	a.artists["1"] = &artistData{page: &music.ArtistPage{Artist: band, Tracks: tracks, Albums: albums}}
	a.searches[route{page: pageSearch, src: "fake", query: "north", kind: music.SearchTracks}] = &searchData{res: music.SearchResult{Tracks: tracks}, page: paged{loaded: true}}
	return a
}

// With MM_FRAMES set, saves Home, a playlist, an album, an artist and a
// search, in a window of a laptop, light and dark.
func TestPagesFrames(t *testing.T) {
	dir := framesDir(t)
	for _, page := range []struct {
		name string
		r    route
	}{
		{"home", route{page: pageHome, src: "fake"}},
		{"playlist", route{page: pagePlaylist, src: "fake", id: "30"}},
		{"album", route{page: pageAlbum, src: "fake", id: "10"}},
		{"artist", route{page: pageArtist, src: "fake", id: "1"}},
		{"search", route{page: pageSearch, src: "fake", query: "north", kind: music.SearchTracks}},
	} {
		a := pagesApp()
		a.route = page.r
		tt := ui.NewTester(a.view, 1440, 900)
		settled(tt)
		settled(tt)
		saveFrame(t, dir, "pages-"+page.name+".png", tt.Image())
		tt.SetDark(true)
		settled(tt)
		saveFrame(t, dir, "pages-"+page.name+"-dark.png", tt.Image())
		if page.name == "playlist" {
			// Scrolled, the headings hold under the bar.
			tt.Wheel(800, 500, 0, 400)
			settled(tt)
			saveFrame(t, dir, "pages-playlist-scrolled-dark.png", tt.Image())
		}
		if page.name != "home" {
			continue
		}
		// Further down, the pointer on a lockup: its buttons, and the
		// shelf's arrows.
		tt.SetDark(false)
		tt.Wheel(800, 500, 0, 560)
		settled(tt)
		r, ok := tt.Find("Harbor Lights Mix")
		if !ok {
			t.Fatalf("no lockup in %q", tt.Texts())
		}
		tt.Move(r.X+r.W/2, r.Y+r.W/2)
		settled(tt)
		saveFrame(t, dir, "pages-home-hover.png", tt.Image())
	}
}

// With MM_FRAMES set, saves the other pages of lockups: the artists a search
// found, and the stations of Radio.
func TestMorePagesFrames(t *testing.T) {
	dir := framesDir(t)
	for _, page := range []struct {
		name string
		r    route
	}{
		{"search-artists", route{page: pageSearch, src: "fake", query: "MyGO", kind: music.SearchArtists}},
		{"radio", route{page: pageStations, src: "fake"}},
	} {
		a := catalogApp()
		a.stations, a.stationsOnce = []music.Station{{ID: "1", Name: "Night Drive", Description: "Songs for the road"}, {ID: "2", Name: "Focus"}, {ID: "3", Name: "Chill"}}, true
		a.route = page.r
		tt := ui.NewTester(a.view, 1440, 900)
		settled(tt)
		settled(tt)
		saveFrame(t, dir, "pages-"+page.name+".png", tt.Image())
	}
}
