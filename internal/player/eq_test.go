package player

import (
	"math"
	"testing"
)

// tone is a stereo sine of freq at rate, amp loud, read as a stream.
type tone struct {
	rate       int
	freq, amp  float64
	frame      int64
	positioned int64 // where SetPosition last went, or -1
}

func (t *tone) SampleRate() int                { return t.rate }
func (t *tone) Channels() int                  { return 2 }
func (t *tone) Len() int64                     { return -1 }
func (t *tone) Close() error                   { return nil }
func (t *tone) source() (*download, *spectrum) { return nil, nil }
func (t *tone) SetPosition(frame int64) error  { t.frame, t.positioned = frame, frame; return nil }
func (t *tone) sample(frame int64) float32 {
	return float32(t.amp * math.Sin(2*math.Pi*t.freq*float64(frame)/float64(t.rate)))
}

func (t *tone) Read(dst []float32) (int, error) {
	for i := 0; i+1 < len(dst); i += 2 {
		v := t.sample(t.frame)
		dst[i], dst[i+1] = v, v
		t.frame++
	}
	return len(dst) / 2 * 2, nil
}

// eqTone returns a tone filtered by an equaliser set to eq.
func eqTone(freq float64, eq EQ) (*Player, *tone, stream) {
	p := &Player{}
	p.SetEQ(eq)
	src := &tone{rate: 48000, freq: freq, amp: 0.25, positioned: -1}
	return p, src, p.eq.wrap(src)
}

// readFrames reads n frames of s in reads of 1024 samples, as the decoder
// reads them, and returns the left channel: of whole reads, n a multiple
// of 512, for what's read next to follow on.
func readFrames(t *testing.T, s stream, n int) []float32 {
	t.Helper()
	var left []float32
	buf := make([]float32, 1024)
	for len(left) < n {
		got, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < got; i += 2 {
			left = append(left, buf[i])
		}
	}
	return left[:n]
}

// peak is the loudest of samples.
func peak(samples []float32) float64 {
	m := 0.0
	for _, v := range samples {
		m = max(m, math.Abs(float64(v)))
	}
	return m
}

// The equaliser on and flat passes the music through as it is.
func TestEQFlatIsIdentity(t *testing.T) {
	_, src, s := eqTone(440, EQ{On: true})
	ref := &tone{rate: src.rate, freq: src.freq, amp: src.amp}
	got := readFrames(t, s, 48000)
	for i, v := range got {
		if want := ref.sample(int64(i)); math.Abs(float64(v-want)) > 1e-6 {
			t.Fatalf("frame %d: %v, want %v", i, v, want)
		}
	}
}

// A band raised 6 dB doubles a sine at its center, and leaves one three
// octaves off nearly alone.
func TestEQBandBoostsItsCenter(t *testing.T) {
	var eq EQ
	eq.On = true
	eq.Gains[5] = 6 // 1 kHz
	_, _, s := eqTone(1000, eq)
	got := readFrames(t, s, 48000)
	if g := peak(got[24000:]) / 0.25; math.Abs(g-1.995) > 0.04 {
		t.Errorf("1 kHz at +6 dB: gain %.3f, want about 2", g)
	}
	_, _, s = eqTone(125, eq)
	got = readFrames(t, s, 48000)
	if g := peak(got[24000:]) / 0.25; math.Abs(g-1) > 0.03 {
		t.Errorf("125 Hz with 1 kHz at +6 dB: gain %.3f, want about 1", g)
	}
}

// A band's center stays where it is at another sample rate: the stream's
// rate changing midway, its coefficients follow.
func TestEQFollowsSampleRate(t *testing.T) {
	var eq EQ
	eq.On = true
	eq.Gains[5] = 6
	_, src, s := eqTone(1000, eq)
	readFrames(t, s, 4800)
	src.rate = 96000
	got := readFrames(t, s, 96000)
	if g := peak(got[48000:]) / 0.25; math.Abs(g-1.995) > 0.04 {
		t.Errorf("1 kHz at +6 dB, at 96 kHz: gain %.3f, want about 2", g)
	}
}

// Everything at its most, or set to what isn't a number, makes nothing
// that isn't a number.
func TestEQNoNaN(t *testing.T) {
	eq := EQ{On: true, Preamp: 99}
	for i := range eq.Gains {
		eq.Gains[i] = 12
	}
	eq.Gains[3] = math.NaN()
	p, _, s := eqTone(32, eq)
	if got := p.EQ(); got.Preamp != EQMaxGain || got.Gains[3] != 0 {
		t.Errorf("set to %+v", got)
	}
	for i, v := range readFrames(t, s, 48000) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("frame %d is %v", i, v)
		}
	}
}

// Off, the equaliser passes the music by, whatever its bands say; turned
// off as it plays, it glides back to flat and then passes it by.
func TestEQOffIsBypass(t *testing.T) {
	var eq EQ
	eq.Preamp = -6
	eq.Gains[5] = 12
	_, src, s := eqTone(1000, eq)
	ref := &tone{rate: src.rate, freq: src.freq, amp: src.amp}
	for i, v := range readFrames(t, s, 4800) {
		if v != ref.sample(int64(i)) {
			t.Fatalf("off, frame %d: %v, want %v", i, v, ref.sample(int64(i)))
		}
	}

	p, src, s := eqTone(1000, EQ{On: true, Preamp: -6, Gains: eq.Gains})
	readFrames(t, s, 4800)
	p.SetEQ(eq) // off
	readFrames(t, s, 48000)
	if s.(*eqStream).active {
		t.Fatal("still filtering a second after turning off")
	}
	at := src.frame
	for i, v := range readFrames(t, s, 4800) {
		if want := ref.sample(at + int64(i)); v != want {
			t.Fatalf("turned off, frame %d: %v, want %v", i, v, want)
		}
	}
}

// Turning the equaliser on, 12 dB up, doesn't jump: the level glides a
// little each sample, so that it doesn't click, where set at once it would
// jump by up to three times the sine's height.
func TestEQGlides(t *testing.T) {
	p, _, s := eqTone(100, EQ{})
	before := readFrames(t, s, 4608)
	p.SetEQ(EQ{On: true, Preamp: 12})
	after := readFrames(t, s, 48000)
	all := append(before, after...)
	step := 0.0
	for i := 1; i < len(all); i++ {
		step = max(step, math.Abs(float64(all[i]-all[i-1])))
	}
	// A sine 4 times as loud steps at most 2π·100/48000 of its height.
	if step > 0.02 {
		t.Errorf("a step of %.3f between samples", step)
	}
	if g := peak(after[24000:]) / 0.25; math.Abs(g-3.98) > 0.05 {
		t.Errorf("preamp +12 dB: gain %.3f, want about 4", g)
	}
}
