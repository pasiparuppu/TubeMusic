package app

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/local"
	"bitchord/internal/music"
)

// searchRequest is a search asked of a source.
type searchRequest struct {
	query  string
	kind   music.SearchKind
	offset int
}

// fakeSearch makes the source's search report what it was asked, and find
// nothing, which lands nowhere without a window.
func fakeSearch(a *app) chan searchRequest {
	asked := make(chan searchRequest, 8)
	fake(a).search = func(q string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
		asked <- searchRequest{q, kind, offset}
		return nil, errors.New("offline")
	}
	return asked
}

// Enter searches the source's catalog for every kind it has pages of; the
// selector's Library looks through the listener's own instead, which the next
// search keeps, and back leaves the search.
func TestSearchScopes(t *testing.T) {
	a := newTestApp()
	asked := fakeSearch(a)
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Type("迷星叫")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	var kinds []music.SearchKind
	for range 4 {
		got := wait(t, asked, "the search")
		if got.query != "迷星叫" || got.offset != 0 {
			t.Fatalf("searched %+v", got)
		}
		kinds = append(kinds, got.kind)
	}
	slices.Sort(kinds)
	if want := []music.SearchKind{music.SearchAlbums, music.SearchArtists, music.SearchPlaylists, music.SearchTracks}; !slices.Equal(kinds, want) {
		t.Fatalf("searched for %q", kinds)
	}

	if !clickInPage(tt, "Library") {
		t.Fatal("no Library scope")
	}
	tt.Frame()
	if a.route.kind != searchLibrary || a.route.query != "迷星叫" {
		t.Fatalf("on %+v", a.route)
	}
	if len(asked) > 0 {
		t.Error("the library's scope searched the catalog")
	}
	a.search("壱雫空")
	if a.route.kind != searchLibrary || a.route.query != "壱雫空" {
		t.Errorf("the next search went to %+v", a.route)
	}

	tt.Key(0, ui.KeyBack)
	tt.Key(0, ui.KeyBack)
	tt.Key(0, ui.KeyBack)
	if a.route.page != pageHome {
		t.Errorf("back went to %+v", a.route)
	}
}

// clickInPage clicks what shows name in the page, rather than in the
// sidebar's rail, reporting whether there was one.
func clickInPage(tt *ui.Tester, name string) bool {
	for _, in := range tt.AccessAll() {
		if b := in.Bounds; in.Name == name && b.X > railWidth {
			tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
			return true
		}
	}
	return false
}

// A shelf's title on a catalog search's page opens all it found of the
// kind, which it had searched for already, and its selector goes from there
// to the library: it crashed, the list's state reset as the list built the
// selector in its header.
func TestSearchShelfOpensKind(t *testing.T) {
	a := catalogApp()
	asked := fakeSearch(a)
	a.open(route{page: pageSearch, query: "MyGO"})
	if got := wait(t, asked, "the playlists"); got != (searchRequest{"MyGO", music.SearchPlaylists, 0}) {
		t.Fatalf("searched %+v", got)
	}
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if !clickInPage(tt, "Songs") {
		t.Fatal("no shelf of songs")
	}
	tt.Frame()
	if a.route.kind != music.SearchTracks {
		t.Fatalf("on %+v", a.route)
	}
	if len(asked) > 0 {
		t.Error("the songs found were searched for again")
	}
	if !clickInPage(tt, "Library") {
		t.Fatal("no Library scope")
	}
	tt.Frame()
	if a.route.kind != searchLibrary {
		t.Errorf("on %+v", a.route)
	}
}

// A playlist a catalog search found opens its page from its shelf.
func TestSearchPlaylists(t *testing.T) {
	a := catalogApp()
	r := route{page: pageSearch, src: "fake", query: "MyGO", kind: music.SearchPlaylists}
	a.searches[r] = &searchData{
		res:  music.SearchResult{Playlists: []music.Playlist{{ID: "42", Name: "迷途人偶", TrackCount: 52}}},
		page: paged{loaded: true},
	}
	a.playlists["42"] = &music.Playlist{ID: "42", Name: "迷途人偶"} // so its page loads nothing
	a.open(route{page: pageSearch, query: "MyGO"})
	tt := ui.NewTester(a.view, 1200, 1600)
	settled(tt)
	if !clickInPage(tt, "迷途人偶") {
		t.Fatal("no playlist found")
	}
	tt.Frame()
	if a.route != (route{page: pagePlaylist, src: "fake", id: "42"}) {
		t.Errorf("clicked through to %+v", a.route)
	}
}

// The library's scope finds the liked songs whose title, artists or album
// hold the query, whatever its case, and the listener's playlists by name: a
// song found plays, and a playlist opens.
func TestSearchLibrary(t *testing.T) {
	a := newTestApp()
	a.likedList = []music.Track{song("1", "迷星叫", "MyGO!!!!!"), song("2", "Mayoiuta", "mygo"), song("3", "KiLLKiSS", "Ave Mujica")}
	a.likedPaged = paged{loaded: true}
	a.savedAlbumsPaged = paged{loaded: true}
	a.mine = []music.Playlist{{ID: "42", Name: "MyGO Live", Mine: true}, {ID: "43", Name: "通勤"}}
	a.playlists["42"] = &music.Playlist{ID: "42", Name: "MyGO Live"}
	a.open(route{page: pageSearch, query: "MYGO", kind: searchLibrary})
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if _, ok := tt.Find("KiLLKiSS"); ok {
		t.Error("found a song that doesn't hold the query")
	}
	if !clickInPage(tt, "Mayoiuta") {
		t.Fatal("a song by the artist searched for wasn't found")
	}
	tt.Frame()
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" {
		t.Fatalf("the click played %+v", cur)
	}
	if !clickInPage(tt, "MyGO Live") {
		t.Fatal("no playlist found")
	}
	tt.Frame()
	if a.route != (route{page: pagePlaylist, src: "fake", id: "42"}) {
		t.Errorf("clicked through to %+v", a.route)
	}
}

// A search's next page loads once its foot comes into view, from where the
// last ended, and a search done again loads from its start.
func TestSearchLoadsMore(t *testing.T) {
	a := newTestApp()
	asked := fakeSearch(a)
	r := route{page: pageSearch, src: "fake", query: "迷星叫", kind: music.SearchPlaylists}
	a.searches[r] = &searchData{
		res:  music.SearchResult{Playlists: []music.Playlist{{ID: "1", Name: "甲"}, {ID: "2", Name: "乙"}}, More: true},
		page: paged{loaded: true, more: true},
	}
	a.open(r)
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	tt.Frame()
	if got := wait(t, asked, "the next page"); got != (searchRequest{"迷星叫", music.SearchPlaylists, 2}) {
		t.Fatalf("asked for %+v", got)
	}

	a.search("迷星叫")
	if got := wait(t, asked, "the search again"); got.offset != 0 {
		t.Errorf("searched again from %d", got.offset)
	}
}

// Enter searches for what's typed while search hints show, and for a hint
// once Down picks it; the popup holds the hints alone, so the first Down is
// the first hint.
func TestSearchHintByKeys(t *testing.T) {
	for _, c := range []struct {
		downs int
		want  string
	}{{0, "迷跡"}, {1, "迷跡波"}, {2, "迷跡波 Live"}} {
		a := newTestApp()
		ch := posts(a)
		asked := fakeSearch(a)
		fake(a).suggest = func(q string) ([]string, error) { return []string{"迷跡波", "迷跡波 Live"}, nil }
		tt := ui.NewTester(a.view, 1400, 800)
		tt.Frame()
		if err := tt.Click("Search"); err != nil {
			t.Fatal(err)
		}
		tt.Type("迷跡")
		tt.Frame()
		runPost(t, ch)
		tt.Frame()
		for range c.downs {
			tt.Key(0, ui.KeyDown)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if got := wait(t, asked, "the search"); got.query != c.want || a.query != c.want {
			t.Errorf("%d down: searched %+v, field %q, want %q", c.downs, got, a.query, c.want)
		}
	}
}

// searchFieldWidth is the width of the pane's search box, centered in it.
const searchFieldWidth = paneWidth - 18

// A click anywhere on the sidebar's search field focuses it: only the text
// in the middle took the click, not the icon, the padding or the edges.
func TestSearchFieldClickFocuses(t *testing.T) {
	shellOffMac(t)
	for _, at := range []struct {
		name   string
		dx, dy float32 // from the field's center
	}{
		{"start", -searchFieldWidth/2 + 12, 0},
		{"end", searchFieldWidth/2 - 4, 0},
		{"top", 0, -13},
		{"bottom", 0, 13},
	} {
		a := newTestApp()
		tt := ui.NewTester(a.view, 1400, 800)
		tt.Frame()
		r, ok := tt.Find("Search")
		if !ok {
			t.Fatal("no search field")
		}
		tt.ClickAt(paneWidth/2+at.dx, r.Y+r.H/2+at.dy)
		tt.Frame()
		tt.Type("迷星叫")
		tt.Frame()
		if a.query != "迷星叫" {
			t.Errorf("a click on the field's %s left it unfocused", at.name)
		}
	}
}

// The × in the search field empties it and takes Search Results out of the
// sidebar, leaving the results' page for Home, but not another page.
func TestClearSearch(t *testing.T) {
	for _, onPage := range []bool{true, false} {
		a := newTestApp()
		fakeSearch(a)
		tt := ui.NewTester(a.view, 1400, 800)
		tt.Frame()
		tt.Click("Search")
		tt.Type("迷星叫")
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if !onPage {
			a.open(route{page: pageLiked})
		}
		before := a.route
		tt.Frame()
		if err := tt.Click("Clear Search"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText("Search Results") || a.query != "" {
			t.Errorf("on page %v: the results stay in the sidebar, field %q", onPage, a.query)
		}
		want := before
		if onPage {
			want = route{page: pageHome, src: "fake"}
		}
		if a.route != want {
			t.Errorf("on page %v: showing %+v, want %+v", onPage, a.route, want)
		}
	}
}

// The search field's query button searches for what's typed, as Enter does.
func TestSearchQueryButton(t *testing.T) {
	a := newTestApp()
	fakeSearch(a)
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	tt.Click("Search")
	tt.Type("迷星叫")
	tt.Frame()
	if err := tt.Click("Start Search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.route.page != pageSearch || a.route.query != "迷星叫" {
		t.Fatalf("opened %+v", a.route)
	}
}

// With MM_FRAMES set, saves the search field's popup of search hints,
// light and dark.
func TestSearchPopupFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, dark := range []bool{false, true} {
		for _, typed := range []bool{false, true} {
			a := newTestApp()
			ch := posts(a)
			fake(a).suggest = func(q string) ([]string, error) { return []string{"迷跡波", "迷跡波 Live"}, nil }
			tt := ui.NewTester(a.view, 1000, 600)
			tt.SetDark(dark)
			tt.Frame()
			tt.Click("Search")
			if typed {
				tt.Type("迷跡")
				tt.Frame()
				runPost(t, ch)
			}
			tt.Advance(time.Second)
			tt.Frame()
			img := tt.Image()
			s := float32(img.Bounds().Dx()) / 1000
			crop := image.Rect(0, 0, int((sidebarWidth+80)*s), int(300*s))
			out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
			draw.Draw(out, out.Bounds(), img, crop.Min, draw.Src)
			name := fmt.Sprintf("search-dark%v-typed%v.png", dark, typed)
			saveFrame(t, dir, name, out)
		}
	}
}

// Typing asks for suggestions once it pauses, and a suggestion searches for
// what it says.
func TestSuggestionSearches(t *testing.T) {
	asked := make(chan string, 4)
	a := newTestApp()
	ch := posts(a)
	fake(a).suggest = func(q string) ([]string, error) { asked <- q; return []string{"迷跡波 Live"}, nil }
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	tt.Click("Search")
	tt.Type("迷跡")
	tt.Frame()
	if q := wait(t, asked, "suggestions"); q != "迷跡" {
		t.Fatalf("suggestions for %q", q)
	}
	runPost(t, ch)
	tt.Frame()
	if err := tt.Click("迷跡波 Live"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.route.page != pageSearch || a.route.query != "迷跡波 Live" {
		t.Fatalf("opened %+v", a.route)
	}
}

// Local Files suggests matching songs from the library as the listener types,
// and choosing one opens its search.
func TestLocalSuggestions(t *testing.T) {
	musicDir := t.TempDir()
	audio, err := os.ReadFile(filepath.Join("..", "player", "testdata", "seek.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Blue Moon.mp3", "Blue Sky.mp3", "Red Sun.mp3"} {
		if err := os.WriteFile(filepath.Join(musicDir, name), audio[:256], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := local.New(t.TempDir())
	src.AddFolders(musicDir)
	for src.Scanning() {
		time.Sleep(time.Millisecond)
	}

	a := newTestApp()
	lib := newLibrary(src)
	lib.started, lib.accountAsked = true, true
	a.libs = []*library{lib}
	a.allLibs = []*library{lib}
	a.library = lib
	a.local = src
	a.route = route{page: pageHome, src: lib.id}
	ch := posts(a)

	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Type("blu")
	tt.Frame()
	runPost(t, ch)
	settled(tt)
	if !tt.HasText("Blue Moon") || !tt.HasText("Blue Sky") || tt.HasText("Red Sun") {
		t.Fatalf("local suggestions: %+v, texts %q", a.suggestions, tt.Texts())
	}
	if err := tt.Click("Blue Moon"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.route.page != pageSearch || a.route.query != "Blue Moon" {
		t.Fatalf("opened %+v", a.route)
	}
}

// Focusing the search box from the rail or Cmd+F while it already holds a query
// reopens suggestions, and one Down highlights the first hint.
func TestSearchFocusReopensSuggestions(t *testing.T) {
	shellOffMac(t)
	asked := make(chan string, 4)
	a := newTestApp()
	ch := posts(a)
	fake(a).suggest = func(q string) ([]string, error) {
		asked <- q
		return []string{"daft punk", "daft punk live"}, nil
	}
	tt := ui.NewTester(a.view, 1180, 780)
	tt.Frame()
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Type("daft")
	tt.Key(0, ui.KeyEnter)
	settled(tt)
	for len(ch) > 0 {
		(<-ch)()
	}
	for len(asked) > 0 {
		<-asked
	}

	// Reopening via the rail Search button fetches and shows suggestions.
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if q := wait(t, asked, "suggestions on refocus"); q != "daft" {
		t.Fatalf("suggestions for %q", q)
	}
	runPost(t, ch)
	settled(tt)
	if !tt.HasText("daft punk") {
		t.Fatalf("popup missing suggestion; state=%+v", a.suggestions)
	}
	// One Down picks the first visible hint immediately.
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.query != "daft punk" || a.route.query != "daft punk" {
		t.Fatalf("chose query=%q route=%+v", a.query, a.route)
	}
}

// A song row's album opens its page, not playing the song as the row's
// click would.
func TestAlbumLinkInRow(t *testing.T) {
	a := newTestApp()
	tr := music.Track{ID: "2", Name: "起风了", Artists: []music.Artist{{ID: "13", Name: "丙"}}, Album: music.Album{ID: "8", Name: "迷跡波"}, Duration: 200000}
	a.playlists["5"] = &music.Playlist{ID: "5", Name: "歌单", Tracks: []music.Track{tr}}
	a.open(route{page: pagePlaylist, id: "5"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	// Its name, at the start of the column it fills.
	r, ok := tt.Find("迷跡波")
	if !ok {
		t.Fatal("no album")
	}
	tt.ClickAt(r.X+8, r.Y+r.H/2)
	tt.Frame()
	if a.route != (route{page: pageAlbum, src: "fake", id: "8"}) || a.pl.Current() != nil {
		t.Fatalf("opened %+v, playing %+v", a.route, a.pl.Current())
	}
}

// Save on an album saves it at once and asks the source to, and the list of
// those saved loads anew once it took it.
func TestSaveAlbum(t *testing.T) {
	asked := make(chan bool, 4)
	a := catalogApp()
	ch := posts(a)
	fake(a).saveAlbum = func(id string, on bool) error { asked <- on; return nil }
	without(a, "isLiked")
	a.account = &music.Account{ID: "1"}
	a.savedAlbums, a.savedAlbumsPaged = []music.Album{{ID: "20"}}, paged{loaded: true}
	a.open(route{page: pageAlbum, id: "8"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if !wait(t, asked, "the saving") || !a.albums["8"].album.Album.Saved {
		t.Fatal("not saved")
	}
	runPost(t, ch)
	if a.savedAlbums != nil || a.savedAlbumsPaged.loaded {
		t.Errorf("the albums saved stayed as they were: %+v", a.savedAlbums)
	}
}

// catalogApp is an app with an artist and an album loaded, and searches
// for each kind, to look at.
func catalogApp() *app {
	a := newTestApp()
	band := music.Artist{ID: "7", Name: "MyGO!!!!!"}
	al := music.Album{ID: "8", Name: "迷跡波"}
	var songs []music.Track
	for i, name := range []string{"詩超絆", "迷星叫", "壱雫空", "碧天伴走", "音一会", "栞"} {
		songs = append(songs, music.Track{ID: fmt.Sprint(i + 1), Name: name, Artists: []music.Artist{band}, Album: al, Duration: int64(210000 + 16000*i)})
	}
	var albums []music.Album
	for i, name := range []string{"迷跡波", "跡暖空", "壱雫空", "音一会", "迷星叫", "焚音打"} {
		albums = append(albums, music.Album{ID: fmt.Sprint(20 + i), Name: name, Artists: []music.Artist{band}, Released: "2026-10-01"})
	}
	a.artists["7"] = &artistData{page: &music.ArtistPage{Artist: band, Tracks: songs, Albums: albums}}
	a.albums["8"] = &albumData{album: &music.AlbumPage{Album: music.Album{ID: "8", Name: "迷跡波", Artists: []music.Artist{band}, Released: "2026-10-01"}, Tracks: songs}}
	for _, res := range []struct {
		kind music.SearchKind
		res  music.SearchResult
	}{
		{music.SearchTracks, music.SearchResult{Tracks: songs}},
		{music.SearchArtists, music.SearchResult{Artists: []music.Artist{band, {ID: "10", Name: "Ave Mujica"}}}},
		{music.SearchAlbums, music.SearchResult{Albums: albums}},
	} {
		a.searches[route{page: pageSearch, src: "fake", query: "MyGO", kind: res.kind}] = &searchData{res: res.res, page: paged{loaded: true}}
	}
	return a
}

// catalogScenes are the pages of catalogApp.
var catalogScenes = []struct {
	name string
	r    route
}{
	{"search", route{page: pageSearch, query: "MyGO"}},
	{"search-songs", route{page: pageSearch, query: "MyGO", kind: music.SearchTracks}},
	{"search-artists", route{page: pageSearch, query: "MyGO", kind: music.SearchArtists}},
	{"search-albums", route{page: pageSearch, query: "MyGO", kind: music.SearchAlbums}},
	{"artist", route{page: pageArtist, id: "7"}},
	{"album", route{page: pageAlbum, id: "8"}},
}

// With MM_FRAMES set, saves the pages of searches, artists and albums in the
// light and the dark.
func TestCatalogFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, s := range catalogScenes {
		for _, dark := range []bool{false, true} {
			a := catalogApp()
			a.open(s.r)
			tt := ui.NewTester(a.view, 1200, 800)
			tt.SetDark(dark)
			tt.Advance(time.Second)
			tt.Frame()
			name := s.name
			if dark {
				name += "-dark"
			}
			saveFrame(t, dir, "catalog-"+name+".png", tt.Image())
		}
	}
}

// The pages of searches, artists and albums ask for no frames once shown.
func TestCatalogFrameBudget(t *testing.T) {
	for _, s := range catalogScenes {
		a := catalogApp()
		a.open(s.r)
		tt := ui.NewTester(a.view, 1200, 800)
		tt.Advance(time.Second)
		tt.Frame()
		tt.Advance(time.Second)
		if tt.FramePending() {
			t.Errorf("%s asks for frames while idle", s.name)
		}
	}
}
