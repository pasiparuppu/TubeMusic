package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

func TestLetterBucket(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Alpha", "A"},
		{"  zeta", "Z"},
		{"Édith", "E"},
		{"ñandú", "N"},
		{"1979", "#"},
		{"24K Magic", "#"},
		{"(Don't Fear) The Reaper", "&"},
		{"$ave Dat Money", "&"},
		{"", "&"},
		{"迷星叫", "…"},
		{"Кино", "…"},
	}
	for _, tc := range cases {
		if got := letterBucket(tc.in); got != tc.want {
			t.Errorf("letterBucket(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Browse Songs (such as Local Files › Songs) shows a Shuffle and play button
// and an A–Z jump button that opens the 8-column letter grid and scrolls to
// the chosen letter.
func TestBrowseSongsShuffleAndLetterJump(t *testing.T) {
	a := newTestApp()
	var tracks []music.Track
	letters := []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf", "Hotel", "India", "Juliet", "Kilo", "Lima", "Mike", "November", "Oscar", "Papa", "Romeo", "Sierra", "Tango", "Uniform", "Victor", "Whiskey", "Xray", "Yankee", "Zulu"}
	for i, name := range letters {
		for j := range 3 {
			tracks = append(tracks, song(fmt.Sprintf("%d-%d", i, j), fmt.Sprintf("%s %d", name, j), "Artist"))
		}
	}
	a.browses["songs"] = &browseData{page: &music.Browse{
		Title:    "Songs",
		Sections: []music.Section{{Tracks: sourced(tracks...)}},
	}}
	a.open(route{page: pageBrowse, id: "songs"})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)

	// Shuffle and play starts shuffled playback of all tracks.
	if err := tt.Click("Shuffle and play"); err != nil {
		t.Fatal(err)
	}
	if !a.pl.Shuffle() || len(a.pl.Queue()) != len(tracks) || a.pl.Current() == nil {
		t.Fatalf("shuffle=%v queue=%d cur=%+v", a.pl.Shuffle(), len(a.pl.Queue()), a.pl.Current())
	}

	// Open Go to letter dialog and jump to "Z".
	if err := tt.Click("Go to letter"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if !a.jump.open {
		t.Fatal("letter jump dialog did not open")
	}
	// Q has no tracks so it must not be in targets; Z must be.
	if _, ok := a.jump.targets["Q"]; ok {
		t.Error("Q should not be enabled")
	}
	if _, ok := a.jump.targets["Z"]; !ok {
		t.Fatal("Z should be enabled")
	}
	if err := tt.Click("Z"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if a.jump.open {
		t.Error("letter jump dialog stayed open after choosing Z")
	}
	rZ, ok := tt.Find("Zulu 0")
	if !ok {
		t.Fatalf("Zulu 0 not visible after jumping to Z; texts=%q", tt.Texts())
	}
	if rZ.Y < transportBarHeight {
		t.Errorf("Zulu 0 at Y=%v, hidden under transport bar (%v)", rZ.Y, transportBarHeight)
	}
}

// Playlist detail headers also offer Go to letter when tracks span multiple
// letters.
func TestPlaylistLetterJump(t *testing.T) {
	a := newTestApp()
	a.playlists["p1"] = &music.Playlist{
		ID:     "p1",
		Name:   "Mix",
		Tracks: sourced(song("1", "Alpha", "B"), song("2", "Zulu", "A")),
	}
	a.open(route{page: pagePlaylist, id: "p1"})

	tt := ui.NewTester(a.view, 1200, 800)
	settled(tt)
	if err := tt.Click("Go to letter"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if !a.jump.open {
		t.Fatal("playlist jump dialog did not open")
	}
	if err := tt.Click("Z"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if a.jump.open {
		t.Error("playlist jump dialog did not close")
	}
}
