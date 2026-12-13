package player

import (
	"testing"

	"bitchord/internal/music"
)

// A source that says why a song can't play is heard: Spotify's free accounts
// get no audio keys, and the listener should read that rather than a shrug.
func TestErrorTextSaysWhyUnavailable(t *testing.T) {
	if got := errorText(music.Fail(music.ErrUnavailable, "Spotify requires a Premium account for playback")); got != "Spotify requires a Premium account for playback" {
		t.Errorf("with a reason: %q", got)
	}
	if got := errorText(music.ErrUnavailable); got != "This song isn't available" {
		t.Errorf("without one: %q", got)
	}
}
