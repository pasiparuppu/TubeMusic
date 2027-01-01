package app

import (
	"bytes"
	"image/png"
	"testing"

	"bitchord/internal/music"
)

func TestTrayPlayPNGAndTooltip(t *testing.T) {
	for _, playing := range []bool{false, true} {
		data := trayPlayPNG(playing)
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("playing=%v: decode png: %v", playing, err)
		}
		b := img.Bounds()
		if b.Dx() != 32 || b.Dy() != 32 {
			t.Fatalf("playing=%v: got %dx%d, want 32x32", playing, b.Dx(), b.Dy())
		}
		opaque := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				_, _, _, a := img.At(x, y).RGBA()
				if a > 0 {
					opaque++
				}
			}
		}
		if opaque == 0 {
			t.Errorf("playing=%v: glyph has no visible pixels", playing)
		}
	}
	if got := playTrayTooltip(nil, false); got != "Play/Pause" {
		t.Errorf("empty tooltip = %q", got)
	}
	tr := &music.Track{Name: "Instant Crush", Artists: []music.Artist{{Name: "Daft Punk"}}}
	if got := playTrayTooltip(tr, true); got != "Pause · Instant Crush — Daft Punk" {
		t.Errorf("playing tooltip = %q", got)
	}
	if got := playTrayTooltip(tr, false); got != "Play · Instant Crush — Daft Punk" {
		t.Errorf("paused tooltip = %q", got)
	}
}
