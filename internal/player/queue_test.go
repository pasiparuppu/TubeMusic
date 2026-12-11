package player

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"bitchord/internal/music"
)

// cued is a player with songs a to e queued, a playing, that loads nothing.
func cued(ids string) *Player {
	p := New(func(func()) {})
	var tracks []music.Track
	for _, id := range ids {
		tracks = append(tracks, music.Track{ID: string(id), Name: string(id)})
	}
	p.Cue(tracks)
	return p
}

// upNext spells the songs to play after the one playing, those added to play
// next apart from the rest: "yx|bc".
func upNext(p *Player) string {
	added, rest := p.UpNext()
	var b strings.Builder
	for _, i := range added {
		b.WriteString(p.queue[i].ID)
	}
	b.WriteString("|")
	for _, i := range rest {
		b.WriteString(p.queue[i].ID)
	}
	return b.String()
}

// Play Next puts a song right after the one playing, before those added
// earlier; Play Last puts it after those added, before the rest.
func TestPlayNextAndLast(t *testing.T) {
	p := cued("abc")
	p.PlayNext(music.Track{ID: "x"})
	p.PlayNext(music.Track{ID: "y"})
	p.PlayLast(music.Track{ID: "z"})
	if got := upNext(p); got != "yxz|bc" {
		t.Fatalf("up next %q, want yxz|bc", got)
	}
	p.Next()
	if p.Current().ID != "y" || upNext(p) != "xz|bc" {
		t.Fatalf("next played %s, up next %q", p.Current().ID, upNext(p))
	}
	// Going back, those added still play next, but the one played.
	p.Prev()
	if p.Current().ID != "a" || upNext(p) != "xz|ybc" {
		t.Errorf("back on %s, up next %q", p.Current().ID, upNext(p))
	}
}

// With nothing queued, Play Next plays the song.
func TestPlayNextWithNothingQueued(t *testing.T) {
	p := New(func(func()) {})
	p.PlayNext(music.Track{ID: "x"})
	if p.Current() == nil || p.Current().ID != "x" || !p.Playing() {
		t.Errorf("current %v, playing %v", p.Current(), p.Playing())
	}
}

// Playing a song from the history puts it in after the song playing, and
// the queue goes on after it as it would have.
func TestPlayNow(t *testing.T) {
	p := cued("abc")
	p.PlayNow(music.Track{ID: "x"})
	if p.Current().ID != "x" || upNext(p) != "|bc" {
		t.Errorf("playing %s, up next %q", p.Current().ID, upNext(p))
	}
}

// Remove takes a song out of what is to play, but not the one playing nor
// those played; Clear takes out all that is to play.
func TestRemoveAndClear(t *testing.T) {
	p := cued("abcd")
	p.Next()
	p.PlayNext(music.Track{ID: "x"})
	p.Remove(0) // a, played
	p.Remove(1) // b, playing
	p.Remove(2) // c
	if got := upNext(p); got != "x|d" || p.Current().ID != "b" {
		t.Fatalf("on %s, up next %q", p.Current().ID, got)
	}
	if order, at := p.PlayOrder(); len(order) != 4 || p.queue[order[at]].ID != "b" || p.queue[order[0]].ID != "a" {
		t.Fatalf("order %v at %d", order, at)
	}
	p.ClearUpNext()
	if got := upNext(p); got != "|" || len(p.Queue()) != 2 {
		t.Errorf("cleared: up next %q, queue %v", got, p.Queue())
	}
	p.Next() // without repeat, back to the first
	if p.Current().ID != "a" {
		t.Errorf("after clearing, next is %s", p.Current().ID)
	}
}

// Clear leaves the songs a radio brings, which AutoPlay plays on with.
func TestClearKeepsRadio(t *testing.T) {
	p := cued("abc")
	p.AttachRadio("station", func(got func([]music.Track)) {})
	p.PlayLast(music.Track{ID: "x"})
	p.ClearUpNext()
	if got := upNext(p); got != "|bc" {
		t.Errorf("up next %q, want |bc", got)
	}
}

// Leaving a radio drops the songs it queued, but not those added.
func TestEndRadioKeepsAdded(t *testing.T) {
	p := cued("abc")
	p.AttachRadio("station", func(got func([]music.Track)) {})
	p.PlayNext(music.Track{ID: "x"})
	p.EndRadio()
	if got := upNext(p); got != "x|" || p.Current().ID != "a" {
		t.Errorf("on %s, up next %q", p.Current().ID, got)
	}
}

// Shuffling, on or off, keeps the songs added next, in their order.
func TestShuffleKeepsAdded(t *testing.T) {
	p := cued("abcdefgh")
	p.PlayNext(music.Track{ID: "y"})
	p.PlayLast(music.Track{ID: "z"})
	for range 2 {
		p.ToggleShuffle()
		if got := upNext(p); !strings.HasPrefix(got, "yz|") || len(got) != 10 || p.Current().ID != "a" {
			t.Fatalf("shuffle %v: on %s, up next %q", p.Shuffle(), p.Current().ID, got)
		}
	}
	if got := upNext(p); got != "yz|bcdefgh" {
		t.Errorf("unshuffled: up next %q", got)
	}
}

// The history has the songs that played, the last first, the same song
// again as it plays again, and no more than a hundred.
func TestHistory(t *testing.T) {
	p := cued("abc")
	p.Start()
	for range 120 {
		p.Next()
		p.record() // as it loads, playing
	}
	h := p.History()
	if len(h) != historyMax || h[0].ID != p.Current().ID {
		t.Fatalf("%d songs, the last %s", len(h), h[0].ID)
	}
	if ids := h[0].ID + h[1].ID + h[2].ID + h[3].ID; ids != "acba" {
		t.Errorf("history begins %s", ids)
	}
	// Paused and played again, it is the same play.
	p.TogglePlay()
	p.TogglePlay()
	p.record()
	if p.History()[1].ID == p.Current().ID {
		t.Error("playing on counted twice")
	}
	p.ClearHistory()
	if len(p.History()) != 0 {
		t.Error("history left after clearing")
	}
}

// Stop stops the song and goes back to its start, from where it plays again.
func TestStop(t *testing.T) {
	ch, p := posted()
	defer p.out.Close()
	p.Seek(90 * time.Second)
	next(t, ch)
	p.Stop()
	if p.Playing() || p.out.Playing() || p.Position() != 0 {
		t.Fatalf("stopped: playing %v %v at %v", p.Playing(), p.out.Playing(), p.Position())
	}
	p.TogglePlay()
	if !p.Playing() || !p.out.Playing() || p.Position() > time.Second {
		t.Errorf("played again: playing %v at %v", p.out.Playing(), p.Position())
	}
}

// While a remote source plays, which goes on with the queue it was told, the
// queue can't change, and Stop pauses it at the start.
func TestRemoteQueueStays(t *testing.T) {
	r := newRemoteRig(t, 3)
	p := r.p
	before := append([]int(nil), p.order...)
	p.PlayNext(music.Track{ID: "x", Source: "remote"})
	p.PlayLast(music.Track{ID: "y", Source: "remote"})
	p.Remove(2)
	p.ClearUpNext()
	if p.Editable() || len(p.Queue()) != 3 || !reflect.DeepEqual(p.order, before) {
		t.Errorf("editable %v, queue %v, order %v", p.Editable(), p.Queue(), p.order)
	}
	p.Stop()
	r.await("pause")
	r.await("seek")
	if p.Playing() || p.Position() != 0 {
		t.Errorf("stopped: playing %v at %v", p.Playing(), p.Position())
	}
}

// The songs added and the history are kept with the session, and come back
// with it.
func TestSessionKeepsAdded(t *testing.T) {
	p := cued("abc")
	p.PlayNext(music.Track{ID: "x"})
	p.Start()
	s, _ := p.Session()
	q := New(func(func()) {})
	q.Restore(s)
	if got := upNext(q); got != "x|bc" || len(q.History()) != 1 {
		t.Errorf("restored: up next %q, history %v", got, q.History())
	}
}

// Move puts songs to play before another, in the order they played, among
// those added to play next or the rest; to the end of either without one.
func TestMove(t *testing.T) {
	p := cued("abcdef")
	p.PlayNext(music.Track{ID: "x"}) // queue index 6
	p.Move([]int{4, 2}, 3, false)    // e and c before d
	if got := upNext(p); got != "x|bcedf" {
		t.Fatalf("moved among the rest: %q", got)
	}
	p.Move([]int{5}, 6, true) // f before x, among those added
	if got := upNext(p); got != "fx|bced" {
		t.Fatalf("moved among those added: %q", got)
	}
	p.Move([]int{5}, -1, false) // f back to the end of the rest
	if got := upNext(p); got != "x|bcedf" {
		t.Fatalf("moved to the end: %q", got)
	}
	// The song playing and those played don't move.
	p.Next()
	p.Move([]int{0, 6}, 1, false)
	if got := upNext(p); p.Current().ID != "x" || got != "|bcedf" {
		t.Errorf("on %s, up next %q", p.Current().ID, got)
	}
}

// Remove takes out several songs at once, but not the one playing.
func TestRemoveSeveral(t *testing.T) {
	p := cued("abcde")
	p.Remove(0, 2, 4)
	if got := upNext(p); got != "|bd" || p.Current().ID != "a" {
		t.Errorf("on %s, up next %q", p.Current().ID, got)
	}
}

// AutoPlay turned on goes on after the songs queued with what the radio
// brings, and turned off again leaves those songs queued.
func TestAutoPlayOn(t *testing.T) {
	p := cued("abc")
	asked := 0
	p.AutoPlay("station", func(got func([]music.Track)) {
		asked++
		got([]music.Track{{ID: "a"}, {ID: "r"}, {ID: "s"}})
	})
	if got := upNext(p); asked != 1 || p.Radio() != "station" || got != "bc|rs" {
		t.Fatalf("asked %d, radio %q, up next %q", asked, p.Radio(), got)
	}
	p.EndRadio()
	if got := upNext(p); got != "bc|" {
		t.Errorf("turned off: up next %q", got)
	}
}
