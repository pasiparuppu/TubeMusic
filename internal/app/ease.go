package app

import "bitchord/internal/i18n"

// Small helpers the views share.

func clamp01(v float32) float32 { return min(1, max(0, v)) }

func lerp(a, b, t float32) float32 { return a + (b-a)*t }

// smoothstep goes from 0 at a to 1 at b, easing in and out.
func smoothstep(a, b, t float32) float32 {
	t = clamp01((t - a) / (b - a))
	return t * t * (3 - 2*t)
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// count writes a count short, as 1.2K or 3.4万.
func count(n int) string { return i18n.Count(n) }
