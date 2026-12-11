package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// shelfApp is an app whose Home is a shelf of more albums than it shows
// across, the album "8" loaded with its songs.
func shelfApp() *app {
	a := newTestApp()
	var albums []music.Album
	for i := range 12 {
		albums = append(albums, music.Album{ID: fmt.Sprint(8 + i), Name: fmt.Sprintf("专辑%d", i)})
	}
	a.home = &music.Browse{Sections: []music.Section{{Title: "New Albums", Albums: albums}}}
	a.albums["8"] = &albumData{album: &music.AlbumPage{Album: albums[0], Tracks: sourced(song("1", "一"), song("2", "二"), song("3", "三"))}}
	return a
}

// The arrow at a shelf's end, which shows under the pointer, pages it to the
// lockups after those showing, and the one at its start back.
func TestShelfArrowsPage(t *testing.T) {
	a := shelfApp()
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if _, ok := tt.Find("Next Page"); ok {
		t.Fatal("the arrow shows without the pointer")
	}
	r, ok := tt.Find("专辑0")
	if !ok {
		t.Fatalf("no lockup in %q", tt.Texts())
	}
	tt.Move(r.X+r.W/2, r.Y+r.W/2)
	settled(tt)
	if _, ok := tt.Find("Previous Page"); ok {
		t.Error("the arrow back shows at the shelf's start")
	}
	if err := tt.Click("Next Page"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	// One that showed past the first, by a page, starts the shelf.
	first := -1
	for i := 1; i < 12; i++ {
		if p, ok := tt.Find(fmt.Sprintf("专辑%d", i)); ok && p.X > r.X-1 && p.X < r.X+1 {
			first = i
		}
	}
	if first < 2 {
		t.Errorf("the shelf starts at lockup %d", first)
	}
	tt.Move(r.X+r.W/2, r.Y+r.W/2)
	if err := tt.Click("Previous Page"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if p, ok := tt.Find("专辑0"); !ok || p.X != r.X {
		t.Errorf("back, the first lockup is at %v, not %v", p.X, r.X)
	}
}

// A lockup's Play, under the pointer, plays its album where it is, without
// opening it.
func TestLockupPlays(t *testing.T) {
	a := shelfApp()
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	r, _ := tt.Find("专辑0")
	tt.Move(r.X+r.W/2, r.Y+r.W/2)
	settled(tt)
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != "1" || len(a.pl.Queue()) != 3 || a.route.page != pageHome {
		t.Fatalf("playing %+v on %+v", cur, a.route)
	}
}

// A lockup's Play plays an album not yet loaded once it comes, and not one
// another Play asked for since.
func TestLockupPlaysAlbumAsItLoads(t *testing.T) {
	a := shelfApp()
	ch := posts(a)
	asked := make(chan string, 4)
	fake(a).album = func(id string) (*music.AlbumPage, error) {
		asked <- id
		return &music.AlbumPage{Album: music.Album{ID: id}, Tracks: sourced(song(id+"-1", "甲"))}, nil
	}
	a.playAlbum(a.library, "9")
	if id := wait(t, asked, "the album"); id != "9" {
		t.Fatalf("asked for %q", id)
	}
	a.playAlbum(a.library, "10")
	wait(t, asked, "the next album")
	runPost(t, ch)
	if cur := a.pl.Current(); cur != nil {
		t.Fatalf("the album asked for first played: %+v", cur)
	}
	runPost(t, ch)
	if cur := a.pl.Current(); cur == nil || cur.ID != "10-1" {
		t.Errorf("playing %+v", cur)
	}
}

// Shuffle in a page's header plays its songs shuffled, and Play then plays
// them in order, from the first.
func TestHeaderShuffleAndPlay(t *testing.T) {
	a := newTestApp()
	tracks := sourced(song("1", "一"), song("2", "二"), song("3", "三"), song("4", "四"))
	a.playlists["5"] = &music.Playlist{ID: "5", Name: "歌单", Tracks: tracks}
	a.open(route{page: pagePlaylist, id: "5"})
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("Shuffle"); err != nil {
		t.Fatal(err)
	}
	if !a.pl.Shuffle() || len(a.pl.Queue()) != 4 || a.pl.Current() == nil {
		t.Fatalf("shuffle %v, %d queued", a.pl.Shuffle(), len(a.pl.Queue()))
	}
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	if a.pl.Shuffle() || a.pl.Current().ID != "1" {
		t.Errorf("shuffle %v, playing %+v", a.pl.Shuffle(), a.pl.Current())
	}
}

// doubleClick double-clicks the middle of what shows s.
func doubleClick(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no %q in %q", s, tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
}

// A click on a song's row chooses it, as a list's row is, without playing
// it; a double click plays the list from it.
func TestRowClickChoosesDoubleClickPlays(t *testing.T) {
	a := newTestApp()
	a.playlists["5"] = &music.Playlist{ID: "5", Name: "歌单", Tracks: sourced(song("1", "一"), song("2", "二"), song("3", "三"))}
	a.open(route{page: pagePlaylist, id: "5"})
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("二"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cur := a.pl.Current(); cur != nil {
		t.Fatalf("a click played %+v", cur)
	}
	doubleClick(t, tt, "三")
	if cur := a.pl.Current(); cur == nil || cur.ID != "3" || len(a.pl.Queue()) != 3 {
		t.Fatalf("a double click played %+v", cur)
	}
}

// The Play that takes the place of an album's song's number under the
// pointer plays it at a click.
func TestRowPlayButtonPlays(t *testing.T) {
	a := shelfApp()
	a.open(route{page: pageAlbum, id: "8"})
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	r, ok := tt.Find("二")
	if !ok {
		t.Fatalf("no song in %q", tt.Texts())
	}
	// The row's: its number's column is after the favourite's.
	x, y := r.X+trackLeadL+trackNumW/2-4, r.Y+r.H/2
	tt.Move(x, y)
	settled(tt)
	tt.ClickAt(x, y)
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" {
		t.Fatalf("playing %+v", cur)
	}
}

// A song on a shelf of Home's plays the shelf's songs from it at a click.
func TestTrackShelfPlays(t *testing.T) {
	a := newTestApp()
	a.home = &music.Browse{Sections: []music.Section{{Title: "Made for You", Tracks: sourced(song("1", "一"), song("2", "二"), song("3", "三"), song("4", "四"), song("5", "五"))}}}
	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("五"); err != nil {
		t.Fatal(err)
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != "5" || len(a.pl.Queue()) != 5 {
		t.Fatalf("playing %+v", cur)
	}
}

// Share on an album's page copies the link its source gave it; an album
// without one has no Share.
func TestDetailShareCopiesLink(t *testing.T) {
	var copied string
	real := copyText
	copyText = func(s string) error { copied = s; return nil }
	defer func() { copyText = real }()

	a := newTestApp()
	a.albums["8"] = &albumData{album: &music.AlbumPage{Album: music.Album{ID: "8", Name: "迷跡波", URL: "https://example.com/album/8"}, Tracks: []music.Track{song("1", "迷星叫")}}}
	a.albums["9"] = &albumData{album: &music.AlbumPage{Album: music.Album{ID: "9", Name: "跡暖空"}, Tracks: []music.Track{song("2", "壱雫空")}}}
	a.open(route{page: pageAlbum, id: "8"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if err := tt.Click("Share"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Copy Link"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Frame()
	if copied != "https://example.com/album/8" {
		t.Errorf("copied %q", copied)
	}

	a.open(route{page: pageAlbum, id: "9"})
	tt.Frame()
	if _, ok := tt.Find("Share"); ok {
		t.Error("an album with no link has Share")
	}
}
