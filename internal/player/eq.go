package player

import (
	"math"
	"sync/atomic"
)

// The equaliser, as the design's EqualizerView has it: ten bands an
// octave apart, from 32 Hz to 16 kHz, each a peaking filter (RBJ's audio EQ
// cookbook) of up to 12 dB either way, after a preamp of as much. It
// filters what plays as it is decoded, on the decoder's goroutine: the
// settings the main thread gives come in through an atomic pointer, and
// the levels heard glide to them, a little at a time, so that moving a
// slider or turning it on or off doesn't click. Off, once the levels have
// glided back to nothing, it costs a pointer's load a read.

// EQBands is how many bands the equaliser has.
const EQBands = 10

// EQMaxGain is how far a band and the preamp go, up or down, in dB.
const EQMaxGain = 12

// EQFrequencies are the bands' centers, in Hz.
var EQFrequencies = [EQBands]float64{32, 64, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// EQ is what the equaliser is set to: whether it is on, and the preamp and
// each band's gain, in dB.
type EQ struct {
	On     bool
	Preamp float64
	Gains  [EQBands]float64
}

// eqQ is each band's Q: an octave wide, as the bands are apart.
const eqQ = math.Sqrt2

// eqChunk is how many frames go by between the steps of a glide, and
// eqGlide how long a glide takes to come most of the way: a time
// constant, in seconds.
const (
	eqChunk = 64
	eqGlide = 0.04
)

// equalizer holds what the equaliser is set to, for every stream it
// filters.
type equalizer struct {
	set atomic.Pointer[EQ]
}

// SetEQ sets the equaliser, which what plays glides to, now and for the
// tracks after. Levels beyond EQMaxGain are held to it.
func (p *Player) SetEQ(eq EQ) {
	eq.Preamp = clampGain(eq.Preamp)
	for i, g := range eq.Gains {
		eq.Gains[i] = clampGain(g)
	}
	p.eq.set.Store(&eq)
}

// EQ returns what the equaliser is set to: off, and flat, until SetEQ.
func (p *Player) EQ() EQ {
	if eq := p.eq.set.Load(); eq != nil {
		return *eq
	}
	return EQ{}
}

// clampGain holds g within EQMaxGain either way, taking what isn't a
// number for 0.
func clampGain(g float64) float64 {
	if math.IsNaN(g) {
		return 0
	}
	return min(max(g, -EQMaxGain), EQMaxGain)
}

// wrap returns s filtered by the equaliser.
func (e *equalizer) wrap(s stream) stream {
	return &eqStream{stream: s, eq: e}
}

// biquad is a filter's coefficients, divided by a0.
type biquad struct{ b0, b1, b2, a1, a2 float64 }

// eqStream filters what its stream decodes as the equaliser says. Its
// Read and SetPosition run on one goroutine at a time.
type eqStream struct {
	stream
	eq *equalizer

	rate     int                    // the sample rate the coefficients are of, 0 before the first
	cosw     [EQBands]float64       // cos and sin of each band's center, at rate
	sinw     [EQBands]float64       //
	usable   [EQBands]bool          // the band is under Nyquist, with room: else it's left out
	gains    [EQBands]float64       // the bands' gains as heard, in dB, gliding to the settings'
	preamp   float64                // the preamp as heard, in dB
	from, to float64                // the preamp's gain at the start of the chunk and at its end
	coef     [EQBands]biquad        // of gains
	z        [2][EQBands][2]float64 // each channel's state, by band (transposed direct form II)
	active   bool                   // it filters: on, or gliding back to flat
	leftover int                    // frames into the chunk the last read ended in
}

func (s *eqStream) Read(dst []float32) (int, error) {
	n, err := s.stream.Read(dst)
	set := s.eq.set.Load()
	on := set != nil && set.On
	if !on && !s.active || n <= 0 {
		return n, err
	}
	s.filter(dst[:n], set, on)
	return n, err
}

// SetPosition goes to frame, forgetting what the filters held of where
// it was.
func (s *eqStream) SetPosition(frame int64) error {
	s.z = [2][EQBands][2]float64{}
	return s.stream.SetPosition(frame)
}

// filter filters buf, interleaved samples, in chunks, the levels gliding a
// step to the settings' between them.
func (s *eqStream) filter(buf []float32, set *EQ, on bool) {
	ch := max(s.Channels(), 1)
	if rate := s.SampleRate(); rate != s.rate && rate > 0 {
		s.setRate(rate)
	}
	if s.rate == 0 {
		return
	}
	if !s.active {
		// Coming on: from flat, with nothing held.
		s.active = true
		s.z = [2][EQBands][2]float64{}
		s.gains, s.preamp = [EQBands]float64{}, 0
		s.from, s.to = 1, 1
		s.computeAll()
	}
	var target EQ
	if on {
		target = *set
	}
	keep := min(ch, 2) // what plays: the rest isn't heard
	frames := len(buf) / ch
	for at := 0; at < frames; {
		if s.leftover == 0 {
			s.step(&target)
		}
		n := min(eqChunk-s.leftover, frames-at)
		for c := range keep {
			s.run(buf[at*ch+c:], n, ch, c)
		}
		// The preamp, ramping across the chunk to where its step took it.
		if s.from != 1 || s.to != 1 {
			for i := range n {
				g := float32(s.from + (s.to-s.from)*float64(s.leftover+i+1)/eqChunk)
				for c := range ch {
					buf[(at+i)*ch+c] *= g
				}
			}
		}
		at += n
		s.leftover = (s.leftover + n) % eqChunk
	}
	s.flush()
	if !on && s.flat() {
		// Back to flat: no more filtering until it comes on again.
		s.active = false
		s.z = [2][EQBands][2]float64{}
	}
}

// run filters n frames of channel c from buf, stride samples a frame,
// through each band.
func (s *eqStream) run(buf []float32, n, stride, c int) {
	z := &s.z[c]
	for b := range EQBands {
		if !s.usable[b] || s.gains[b] == 0 {
			continue
		}
		q := s.coef[b]
		z1, z2 := z[b][0], z[b][1]
		for i := 0; i < n; i++ {
			x := float64(buf[i*stride])
			y := q.b0*x + z1
			z1 = q.b1*x - q.a1*y + z2
			z2 = q.b2*x - q.a2*y
			buf[i*stride] = float32(y)
		}
		z[b][0], z[b][1] = z1, z2
	}
}

// step glides the levels heard a chunk's way to target, and computes the
// coefficients of the bands that moved.
func (s *eqStream) step(target *EQ) {
	k := 1 - math.Exp(-float64(eqChunk)/(eqGlide*float64(s.rate)))
	for b := range EQBands {
		g := glide(s.gains[b], target.Gains[b], k)
		if g != s.gains[b] {
			s.gains[b] = g
			s.compute(b)
			if g == 0 {
				// Flat, it's passed by: what it held would come out
				// as it moves again.
				for c := range s.z {
					s.z[c][b] = [2]float64{}
				}
			}
		}
	}
	s.preamp = glide(s.preamp, target.Preamp, k)
	s.from, s.to = s.to, math.Pow(10, s.preamp/20)
}

// glide moves from k of the way to to, landing on it once near.
func glide(from, to, k float64) float64 {
	if math.Abs(to-from) < 0.01 {
		return to
	}
	return from + (to-from)*k
}

// flat reports whether the levels heard are all 0 dB.
func (s *eqStream) flat() bool {
	return s.preamp == 0 && s.gains == [EQBands]float64{}
}

// flush lets go of what the filters hold that is too small to hear, which
// as subnormal numbers would slow them.
func (s *eqStream) flush() {
	for c := range s.z {
		for b := range s.z[c] {
			for i, v := range s.z[c][b] {
				if math.Abs(v) < 1e-20 || math.IsNaN(v) || math.IsInf(v, 0) {
					s.z[c][b][i] = 0
				}
			}
		}
	}
}

// setRate works out the bands' centers at rate. A band too near Nyquist to
// filter, as 16 kHz at 32 kHz, is left out.
func (s *eqStream) setRate(rate int) {
	s.rate = rate
	for b, f := range EQFrequencies {
		w := 2 * math.Pi * f / float64(rate)
		s.cosw[b], s.sinw[b] = math.Cos(w), math.Sin(w)
		s.usable[b] = f < 0.45*float64(rate)
	}
	s.computeAll()
}

func (s *eqStream) computeAll() {
	for b := range EQBands {
		s.compute(b)
	}
}

// compute works out band b's coefficients for its gain: RBJ's peaking EQ.
func (s *eqStream) compute(b int) {
	a := math.Pow(10, s.gains[b]/40)
	alpha := s.sinw[b] / (2 * eqQ)
	a0 := 1 + alpha/a
	s.coef[b] = biquad{
		b0: (1 + alpha*a) / a0,
		b1: -2 * s.cosw[b] / a0,
		b2: (1 - alpha*a) / a0,
		a1: -2 * s.cosw[b] / a0,
		a2: (1 - alpha/a) / a0,
	}
}
