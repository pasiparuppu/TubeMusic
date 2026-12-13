package player

import (
	"testing"
	"time"

	"bitchord/internal/music"
)

// counter is a source that counts what's played and what's heard enough.
type counter struct {
	nothing
	played, heard chan string
}

func (c counter) Played(t music.Track)   { c.played <- t.ID }
func (c counter) Scrobble(t music.Track) { c.heard <- t.ID }

// A track counts as heard once half of it, or four minutes, played: one
// skipped early is told as playing, but never as heard.
func TestScrobbleOnlyWhatWasHeard(t *testing.T) {
	src := counter{played: make(chan string, 4), heard: make(chan string, 4)}
	p := New(func(func()) {})
	p.Source = func(string) music.Source { return src }

	p.Cue([]music.Track{{ID: "a", Source: "s", Duration: 200_000}})
	p.Start()
	if got := <-src.played; got != "a" {
		t.Fatalf("played %q", got)
	}
	p.Hold(20 * time.Second)
	p.stop()
	select {
	case id := <-src.heard:
		t.Fatalf("scrobbled %q after 20 of 200 seconds", id)
	case <-time.After(50 * time.Millisecond):
	}

	p.Hold(100 * time.Second)
	p.stop()
	p.stop() // once only
	if got := <-src.heard; got != "a" {
		t.Fatalf("heard %q", got)
	}
	select {
	case id := <-src.heard:
		t.Fatalf("scrobbled %q twice", id)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHeardEnough(t *testing.T) {
	for _, c := range []struct {
		pos, length time.Duration
		want        bool
	}{
		{100 * time.Second, 200 * time.Second, true},
		{99 * time.Second, 200 * time.Second, false},
		{4 * time.Minute, 20 * time.Minute, true},
		{3 * time.Minute, 20 * time.Minute, false},
		{20 * time.Second, 25 * time.Second, false}, // too short to count
		{4 * time.Minute, 0, true},
		{time.Minute, 0, false},
	} {
		if got := heardEnough(c.pos, c.length); got != c.want {
			t.Errorf("heardEnough(%v, %v) = %v", c.pos, c.length, got)
		}
	}
}
