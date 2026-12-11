package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// A song's Get Info opens its Info Panel, whose Next Song steps to the
// next song of the playlist it was opened from, stopping at its end, and
// whose OK closes it.
func TestGetInfoStepsThroughList(t *testing.T) {
	a := newTestApp()
	a.playlists["42"] = &music.Playlist{ID: "42", Name: "飙升榜", Tracks: []music.Track{
		song("1", "一张相片", "林宥嘉"), song("2", "宝船", "DOUDOU"), song("3", "迷跡波", "DOUDOU"),
	}}
	a.route = route{page: pagePlaylist, src: "fake", id: "42"}
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()

	if err := tt.RightClick("宝船"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Get Info"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Menu())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tr := a.infoTrack(); !a.info.open || tr == nil || tr.ID != "2" {
		t.Fatalf("the Info Panel shows %+v, open %v", tr, a.info.open)
	}
	for range 2 {
		if err := tt.Click("Next Song"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if tr := a.infoTrack(); tr == nil || tr.ID != "3" {
		t.Fatalf("after Next Song past the end, it shows %+v", tr)
	}
	if err := tt.Click("Previous Song"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tr := a.infoTrack(); tr == nil || tr.ID != "2" {
		t.Fatalf("after Previous Song, it shows %+v", tr)
	}
	if err := tt.Click("OK"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.info.open {
		t.Error("OK left the Info Panel open")
	}
}

// The Info Panel's Lyrics tab shows the words its source has for the song,
// and those of the next song once it steps there, not the first's.
func TestInfoPanelLyrics(t *testing.T) {
	a := newTestApp()
	ch := posts(a)
	fake(a).lyrics = func(id string) (*music.Lyrics, error) {
		if id == "1" {
			return &music.Lyrics{LRC: "[00:01.00]first words"}, nil
		}
		return &music.Lyrics{}, nil
	}
	list := []music.Track{song("1", "一张相片"), song("2", "宝船")}
	a.openInfoIn(list, list[0])
	runPost(t, ch)
	if a.info.lyrics != "first words" {
		t.Fatalf("lyrics %q", a.info.lyrics)
	}
	a.showInfo(1)
	runPost(t, ch)
	if !a.info.lyricsOK || a.info.lyrics != "" {
		t.Errorf("the next song's lyrics: %q, came %v", a.info.lyrics, a.info.lyricsOK)
	}
}

// With MM_FRAMES set, saves the Info Panel's Details, Artwork and Lyrics,
// light and dark.
func TestInfoPanelFrames(t *testing.T) {
	dir := framesDir(t)
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		a := shellApp()
		tracks := a.playlists["10"].Tracks
		tracks[1].URL = "https://music.youtube.com/watch?v=abc"
		tracks[1].Album.Released = "2021-04-09"
		a.info = infoPanel{open: true, list: tracks, at: 1, lyricsOK: true,
			lyrics: "The tide comes slow\nOver the stones\nAnd the harbor lights\nAre calling me home"}
		tt := ui.NewTester(a.view, 1440, 900)
		tt.SetDark(dark)
		for _, tab := range []struct {
			name string
			at   int
		}{{"details", infoDetails}, {"artwork", infoArtwork}, {"lyrics", infoLyrics}} {
			a.info.tab = tab.at
			settled(tt)
			saveFrame(t, dir, "info-"+tab.name+"-"+mode+".png", tt.Image())
		}
	}
}
