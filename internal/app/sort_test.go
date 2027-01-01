package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

func TestSortedTracks(t *testing.T) {
	tracks := []music.Track{
		{ID: "1", Name: "zebra", Artists: []music.Artist{{Name: "Beta"}}, Album: music.Album{Name: "Gamma"}, Duration: 180_000, Plays: 50_000},
		{ID: "2", Name: "Alpha", Artists: []music.Artist{{Name: "alpha"}}, Album: music.Album{Name: ""}, Duration: 240_000, Plays: 1_200_000_000},
		{ID: "3", Name: "middle", Artists: nil, Album: music.Album{Name: "alpha"}, Duration: 0, Plays: 0},
	}
	ids := func(list []music.Track) []string {
		out := make([]string, len(list))
		for i, tr := range list {
			out[i] = tr.ID
		}
		return out
	}

	if got := ids(sortedTracks(tracks, sortSpec{})); !slices.Equal(got, []string{"1", "2", "3"}) {
		t.Errorf("default: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortTitle})); !slices.Equal(got, []string{"2", "3", "1"}) {
		t.Errorf("title asc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortTitle, desc: true})); !slices.Equal(got, []string{"1", "3", "2"}) {
		t.Errorf("title desc: %v", got)
	}
	// Empty artists/albums and zero plays/durations stay last regardless of direction.
	if got := ids(sortedTracks(tracks, sortSpec{by: sortArtist})); !slices.Equal(got, []string{"2", "1", "3"}) {
		t.Errorf("artist asc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortArtist, desc: true})); !slices.Equal(got, []string{"1", "2", "3"}) {
		t.Errorf("artist desc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortAlbum})); !slices.Equal(got, []string{"3", "1", "2"}) {
		t.Errorf("album asc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortPlays, desc: true})); !slices.Equal(got, []string{"2", "1", "3"}) {
		t.Errorf("plays desc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortPlays, desc: false})); !slices.Equal(got, []string{"1", "2", "3"}) {
		t.Errorf("plays asc: %v", got)
	}
	if got := ids(sortedTracks(tracks, sortSpec{by: sortDuration, desc: true})); !slices.Equal(got, []string{"2", "1", "3"}) {
		t.Errorf("duration desc: %v", got)
	}
	// Original slice must not be mutated.
	if got := ids(tracks); !slices.Equal(got, []string{"1", "2", "3"}) {
		t.Errorf("input mutated: %v", got)
	}
}

func TestSortedAlbumsAndPlaylists(t *testing.T) {
	albums := []music.Album{
		{ID: "a", Name: "Beta", Artists: []music.Artist{{Name: "Zed"}}, Released: "2019"},
		{ID: "b", Name: "alpha", Artists: []music.Artist{{Name: "Art"}}, Released: "2024"},
		{ID: "c", Name: "Gamma", Artists: []music.Artist{{Name: "Mid"}}, Released: ""},
	}
	aids := func(list []music.Album) []string {
		out := make([]string, len(list))
		for i, x := range list {
			out[i] = x.ID
		}
		return out
	}
	if got := aids(sortedAlbums(albums, sortSpec{by: sortReleased, desc: true})); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Errorf("released desc: %v", got)
	}
	if got := aids(sortedAlbums(albums, sortSpec{by: sortReleased, desc: false})); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("released asc: %v", got)
	}
	if got := aids(sortedAlbums(albums, sortSpec{by: sortTitle})); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Errorf("album title asc: %v", got)
	}

	pls := []music.Playlist{
		{ID: "1", Name: "Short", TrackCount: 5},
		{ID: "2", Name: "Long", TrackCount: 40},
		{ID: "3", Name: "Unknown", TrackCount: 0},
	}
	got := sortedPlaylists(pls, sortSpec{by: sortTrackCount, desc: true})
	if got[0].ID != "2" || got[1].ID != "1" || got[2].ID != "3" {
		t.Errorf("playlists by track count: %+v", got)
	}
}

// Clicking column headings in a playlist cycles sort order and Play follows the
// sorted order; tracks with play counts display the Plays column.
func TestPlaylistSortAndPlays(t *testing.T) {
	a := newTestApp()
	t1 := song("1", "Song Bravo", "Beta")
	t1.Plays = 5_000_000
	t1.Duration = 180_000
	t2 := song("2", "Song Alpha", "Gamma")
	t2.Plays = 1_200_000_000
	t2.Duration = 240_000
	t3 := song("3", "Song Charlie", "Alpha")
	t3.Plays = 42_000
	t3.Duration = 120_000
	a.playlists["p1"] = &music.Playlist{ID: "p1", Name: "Mix", Tracks: sourced(t1, t2, t3)}
	a.open(route{page: pagePlaylist, id: "p1"})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)

	// Play counts show compactly under the Plays column heading.
	if _, ok := tt.Find("Plays"); !ok {
		t.Fatalf("no Plays heading in %q", tt.Texts())
	}
	if _, ok := tt.Find("1.2B"); !ok {
		t.Fatalf("no play count 1.2B in %q", tt.Texts())
	}

	// Click Plays heading -> most played first (Song Alpha, Song Bravo, Song Charlie).
	clickHeading := func(name string) {
		t.Helper()
		var hit ui.Rect
		found := false
		for _, in := range tt.AccessAll() {
			if in.Name == name && in.Bounds.Y > hit.Y {
				hit, found = in.Bounds, true
			}
		}
		if !found {
			t.Fatalf("no heading %q in %q", name, tt.Texts())
		}
		tt.ClickAt(hit.X+hit.W/2, hit.Y+hit.H/2)
	}
	clickHeading("Plays")
	settled(tt)
	rAlpha, ok1 := tt.Find("Song Alpha")
	rBravo, ok2 := tt.Find("Song Bravo")
	rCharlie, ok3 := tt.Find("Song Charlie")
	if !ok1 || !ok2 || !ok3 || !(rAlpha.Y < rBravo.Y && rBravo.Y < rCharlie.Y) {
		t.Fatalf("plays desc positions: Alpha=%v Bravo=%v Charlie=%v", rAlpha.Y, rBravo.Y, rCharlie.Y)
	}

	// Play button plays in the sorted order.
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" {
		t.Fatalf("playing %+v, want track 2 (most played)", cur)
	}

	// Click Plays heading again -> least played first (Song Charlie, Song Bravo, Song Alpha).
	clickHeading("Plays")
	settled(tt)
	rAlpha, _ = tt.Find("Song Alpha")
	rBravo, _ = tt.Find("Song Bravo")
	rCharlie, _ = tt.Find("Song Charlie")
	if !(rCharlie.Y < rBravo.Y && rBravo.Y < rAlpha.Y) {
		t.Fatalf("plays asc positions: Charlie=%v Bravo=%v Alpha=%v", rCharlie.Y, rBravo.Y, rAlpha.Y)
	}

	// Third click resets to default order (Song Bravo, Song Alpha, Song Charlie).
	clickHeading("Plays")
	settled(tt)
	rAlpha, _ = tt.Find("Song Alpha")
	rBravo, _ = tt.Find("Song Bravo")
	rCharlie, _ = tt.Find("Song Charlie")
	if !(rBravo.Y < rAlpha.Y && rAlpha.Y < rCharlie.Y) {
		t.Fatalf("default order positions: Bravo=%v Alpha=%v Charlie=%v", rBravo.Y, rAlpha.Y, rCharlie.Y)
	}
}

// An album's tracks show their play counts and sort through the Sort menu in
// the detail header; Song Info shows the Plays row too.
func TestAlbumSortAndPlayCounts(t *testing.T) {
	a := newTestApp()
	t1 := song("1", "Track One", "Daft Punk")
	t1.Plays = 28_000_000
	t2 := song("2", "Track Two", "Daft Punk")
	t2.Plays = 97_000_000
	a.albums["al1"] = &albumData{album: &music.AlbumPage{
		Album:  music.Album{ID: "al1", Name: "RAM", Artists: []music.Artist{{Name: "Daft Punk"}}},
		Tracks: sourced(t1, t2),
	}}
	a.open(route{page: pageAlbum, id: "al1"})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if _, ok := tt.Find("97M plays"); !ok {
		t.Fatalf("album row missing play count in %q", tt.Texts())
	}
	if err := tt.Click("Sort"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Plays"); err != nil {
		t.Fatalf("%v; menu=%q", err, tt.Menu())
	}
	settled(tt)
	r1, _ := tt.Find("Track One")
	r2, _ := tt.Find("Track Two")
	if !(r2.Y < r1.Y) {
		t.Fatalf("after sorting by Plays: Track Two at %v, Track One at %v", r2.Y, r1.Y)
	}

	// Info panel shows Plays for tracks with play counts and steps in sorted order.
	a.openInfo(a.albums["al1"].album.Tracks[1])
	settled(tt)
	if _, ok := tt.Find("Plays"); !ok {
		t.Errorf("info panel missing Plays label in %q", tt.Texts())
	}
	rows := a.detailRows(&a.albums["al1"].album.Tracks[1])
	if !slices.Contains(rows, infoRow{title: "Plays", value: "97M"}) {
		t.Errorf("detailRows = %+v, want Plays=97M", rows)
	}
	if err := tt.Click("Next Song"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if tr := a.infoTrack(); tr == nil || tr.ID != "1" {
		t.Errorf("Next Song in sorted album gave %+v, want Track One", tr)
	}
}

// Saved albums sort via the Sort menu in the page header.
func TestSavedAlbumsSort(t *testing.T) {
	a := newTestApp()
	a.savedAlbums = []music.Album{
		{ID: "1", Name: "Zeta", Released: "2010"},
		{ID: "2", Name: "Alpha", Released: "2024"},
	}
	a.savedAlbumsPaged = paged{loaded: true}
	a.open(route{page: pageSavedAlbums})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("Sort"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Release Date"); err != nil {
		t.Fatalf("%v; menu=%q", err, tt.Menu())
	}
	settled(tt)
	rAlpha, _ := tt.Find("Alpha")
	rZeta, _ := tt.Find("Zeta")
	if !(rAlpha.X < rZeta.X) {
		t.Fatalf("saved albums sorted by release date: Alpha=%v Zeta=%v", rAlpha.X, rZeta.X)
	}
}

// Search track results show play counts and sort through the Sort button or
// column headings.
func TestSearchTracksSortAndPlays(t *testing.T) {
	a := newTestApp()
	t1 := song("1", "Quiet", "Band")
	t1.Plays = 10_000
	t2 := song("2", "Viral", "Band")
	t2.Plays = 900_000_000
	r := route{page: pageSearch, src: "fake", query: "band", kind: music.SearchTracks}
	a.searches[r] = &searchData{
		res:  music.SearchResult{Tracks: sourced(t1, t2)},
		page: paged{loaded: true},
	}
	a.open(r)

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if _, ok := tt.Find("900M"); !ok {
		t.Fatalf("search track list missing 900M in %q", tt.Texts())
	}
	if err := tt.Click("Plays"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	rViral, _ := tt.Find("Viral")
	rQuiet, _ := tt.Find("Quiet")
	if !(rViral.Y < rQuiet.Y) {
		t.Fatalf("search tracks sorted by plays: Viral=%v Quiet=%v", rViral.Y, rQuiet.Y)
	}
}

// Single-section browse pages (such as Local Files' Songs and Albums) show a
// Sort button in the header and clickable column headings for tracks.
func TestBrowseSongsAndAlbumsSort(t *testing.T) {
	a := newTestApp()
	a.browses["songs"] = &browseData{page: &music.Browse{
		Title: "Songs",
		Sections: []music.Section{{
			Tracks: sourced(song("1", "Zebra Song", "Beta"), song("2", "Alpha Song", "Alpha")),
		}},
	}}
	a.open(route{page: pageBrowse, id: "songs"})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if _, ok := tt.Find("Sort"); !ok {
		t.Fatalf("browse songs missing Sort button in %q", tt.Texts())
	}
	if err := tt.Click("Song"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	rAlpha, _ := tt.Find("Alpha Song")
	rZebra, _ := tt.Find("Zebra Song")
	if !(rAlpha.Y < rZebra.Y) {
		t.Fatalf("browse songs sorted by title: Alpha=%v Zebra=%v", rAlpha.Y, rZebra.Y)
	}

	a.browses["albums"] = &browseData{page: &music.Browse{
		Title: "Albums",
		Sections: []music.Section{{
			Albums: []music.Album{
				{ID: "1", Name: "Old Album", Released: "2005"},
				{ID: "2", Name: "New Album", Released: "2024"},
			},
		}},
	}}
	a.open(route{page: pageBrowse, id: "albums"})
	settled(tt)
	if err := tt.Click("Sort"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Release Date"); err != nil {
		t.Fatalf("%v; menu=%q", err, tt.Menu())
	}
	settled(tt)
	rNew, _ := tt.Find("New Album")
	rOld, _ := tt.Find("Old Album")
	if !(rNew.X < rOld.X) {
		t.Fatalf("browse albums sorted by release date: New=%v Old=%v", rNew.X, rOld.X)
	}
}

// Artist page shelves display play counts and sort Songs and Albums
// independently.
func TestArtistSortAndPlayCounts(t *testing.T) {
	a := newTestApp()
	s1 := song("1", "Smaller Hit", "Daft Punk")
	s1.Plays = 56_000_000
	s2 := song("2", "Biggest Hit", "Daft Punk")
	s2.Plays = 1_900_000_000
	a.artists["ar1"] = &artistData{page: &music.ArtistPage{
		Artist: music.Artist{ID: "ar1", Name: "Daft Punk"},
		Tracks: sourced(s1, s2),
		Albums: []music.Album{
			{ID: "a1", Name: "Homework", Released: "1997"},
			{ID: "a2", Name: "Random Access Memories", Released: "2013"},
		},
	}}
	a.open(route{page: pageArtist, id: "ar1"})

	tt := ui.NewTester(a.view, 1200, 900)
	settled(tt)
	if _, ok := tt.Find("1.9B plays"); !ok {
		t.Fatalf("artist shelf missing play count in %q", tt.Texts())
	}

	// Sort Songs by Plays -> Biggest Hit comes before Smaller Hit.
	a.setSort(sortKey{route: a.route, section: "songs"}, sortSpec{by: sortPlays, desc: true})
	settled(tt)
	rBig, _ := tt.Find("Biggest Hit")
	rSmall, _ := tt.Find("Smaller Hit")
	if !(rBig.Y < rSmall.Y) {
		t.Fatalf("artist songs sorted by plays: Biggest=%v Smaller=%v", rBig.Y, rSmall.Y)
	}

	// Sort Albums by Release Date (newest first) -> RAM before Homework.
	a.setSort(sortKey{route: a.route, section: "albums"}, sortSpec{by: sortReleased, desc: true})
	settled(tt)
	rRAM, _ := tt.Find("Random Access Memories")
	rHW, _ := tt.Find("Homework")
	if !(rRAM.X < rHW.X) {
		t.Fatalf("artist albums sorted by release date: RAM=%v Homework=%v", rRAM.X, rHW.X)
	}
}
