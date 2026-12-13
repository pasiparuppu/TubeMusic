package tidal

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tidal sends its hi-res tracks, and some others, as DASH: an MPD that names
// an init segment and the media segments of one fragmented MP4. The player
// reads one file, so the source serves the segments one after another, as
// that file, from an address of its own on this computer. Only an MPD with no
// protection is read; one with any is refused before it gets here.

// maxSegments is the most segments a track is cut into that's believed.
const maxSegments = 20000

type mpd struct {
	Duration string   `xml:"mediaPresentationDuration,attr"`
	BaseURL  string   `xml:"BaseURL"`
	Periods  []period `xml:"Period"`
}

type period struct {
	Duration string          `xml:"duration,attr"`
	BaseURL  string          `xml:"BaseURL"`
	Sets     []adaptationSet `xml:"AdaptationSet"`
}

type adaptationSet struct {
	Codecs   string           `xml:"codecs,attr"`
	BaseURL  string           `xml:"BaseURL"`
	Template *segmentTemplate `xml:"SegmentTemplate"`
	Reps     []representation `xml:"Representation"`
}

type representation struct {
	ID        string           `xml:"id,attr"`
	Codecs    string           `xml:"codecs,attr"`
	Bandwidth string           `xml:"bandwidth,attr"`
	BaseURL   string           `xml:"BaseURL"`
	Template  *segmentTemplate `xml:"SegmentTemplate"`
}

type segmentTemplate struct {
	Init        string  `xml:"initialization,attr"`
	Media       string  `xml:"media,attr"`
	StartNumber *uint64 `xml:"startNumber,attr"`
	Timescale   uint64  `xml:"timescale,attr"`
	Duration    uint64  `xml:"duration,attr"`
	Offset      uint64  `xml:"presentationTimeOffset,attr"`
	Timeline    *struct {
		S []struct {
			T *uint64 `xml:"t,attr"`
			D uint64  `xml:"d,attr"`
			R int64   `xml:"r,attr"`
		} `xml:"S"`
	} `xml:"SegmentTimeline"`
}

// readMPD reads an MPD of one track into the addresses of its segments, and
// how its audio is coded.
func readMPD(data []byte) (*manifest, error) {
	var m mpd
	if err := xml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("tidal: unreadable MPD: %w", err)
	}
	if len(m.Periods) != 1 || len(m.Periods[0].Sets) == 0 || len(m.Periods[0].Sets[0].Reps) == 0 {
		return nil, errors.New("tidal: the MPD isn't one track")
	}
	p := m.Periods[0]
	set := p.Sets[0]
	rep := set.Reps[0]
	codec := strings.ToLower(cmp.Or(rep.Codecs, set.Codecs))
	tpl := rep.Template
	if tpl == nil {
		tpl = set.Template
	}
	if tpl == nil || tpl.Init == "" || tpl.Media == "" {
		return nil, errors.New("tidal: the MPD names no segments")
	}
	scale := tpl.Timescale
	if scale == 0 {
		scale = 1
	}
	var end uint64
	if secs, ok := isoSeconds(cmp.Or(p.Duration, m.Duration)); ok {
		end = tpl.Offset + uint64(secs*float64(scale)+0.5)
	}
	ticks, err := segmentTimes(tpl, end)
	if err != nil {
		return nil, err
	}
	var base *url.URL
	for _, b := range []string{m.BaseURL, p.BaseURL, set.BaseURL, rep.BaseURL} {
		if b = strings.TrimSpace(b); b == "" {
			continue
		}
		u, err := url.Parse(b)
		if err != nil {
			return nil, fmt.Errorf("tidal: unreadable base URL in the MPD: %w", err)
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		base = u
	}
	resolve := func(ref string) (string, error) {
		u, err := url.Parse(ref)
		if err != nil {
			return "", err
		}
		if u.IsAbs() {
			return ref, nil
		}
		if base == nil {
			return "", fmt.Errorf("tidal: the MPD names %s with no base", ref)
		}
		return base.ResolveReference(u).String(), nil
	}
	out := &manifest{typ: "m4a", codec: codec}
	init, err := expand(tpl.Init, rep, 0, 0)
	if err == nil {
		out.init, err = resolve(init)
	}
	if err != nil {
		return nil, err
	}
	number := uint64(1)
	if tpl.StartNumber != nil {
		number = *tpl.StartNumber
	}
	for i, t := range ticks {
		ref, err := expand(tpl.Media, rep, number+uint64(i), t)
		if err == nil {
			ref, err = resolve(ref)
		}
		if err != nil {
			return nil, err
		}
		out.media = append(out.media, ref)
	}
	return out, nil
}

// segmentTimes are when each segment starts, in the template's ticks: as its
// timeline lists them, or evenly to the end.
func segmentTimes(tpl *segmentTemplate, end uint64) ([]uint64, error) {
	var out []uint64
	if tpl.Timeline != nil {
		at := uint64(0)
		steps := tpl.Timeline.S
		for i, s := range steps {
			if s.T != nil {
				at = *s.T
			}
			if s.D == 0 {
				return nil, errors.New("tidal: a segment of the MPD has no length")
			}
			count := uint64(s.R) + 1
			if s.R < 0 { // until the next step, or the end
				stop := end
				if i+1 < len(steps) && steps[i+1].T != nil {
					stop = *steps[i+1].T
				}
				if stop <= at {
					return nil, errors.New("tidal: a segment of the MPD repeats with no end")
				}
				count = (stop - at + s.D - 1) / s.D
			}
			for range count {
				if len(out) >= maxSegments {
					return nil, errors.New("tidal: the MPD names too many segments")
				}
				out = append(out, at)
				at += s.D
			}
		}
	} else {
		if tpl.Duration == 0 || end <= tpl.Offset {
			return nil, errors.New("tidal: the MPD doesn't say how its segments go")
		}
		count := (end - tpl.Offset + tpl.Duration - 1) / tpl.Duration
		if count > maxSegments {
			return nil, errors.New("tidal: the MPD names too many segments")
		}
		for i := range count {
			out = append(out, tpl.Offset+i*tpl.Duration)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("tidal: the MPD names no segments")
	}
	return out, nil
}

// expand fills in the $…$ of a segment's address.
func expand(tpl string, rep representation, number, at uint64) (string, error) {
	var out strings.Builder
	rest := tpl
	for {
		open := strings.IndexByte(rest, '$')
		if open < 0 {
			out.WriteString(rest)
			return out.String(), nil
		}
		out.WriteString(rest[:open])
		rest = rest[open+1:]
		end := strings.IndexByte(rest, '$')
		if end < 0 {
			return "", errors.New("tidal: a segment address of the MPD leaves a $ open")
		}
		tag := rest[:end]
		rest = rest[end+1:]
		name, format, _ := strings.Cut(tag, "%")
		var v uint64
		switch name {
		case "":
			out.WriteByte('$')
			continue
		case "RepresentationID":
			out.WriteString(rep.ID)
			continue
		case "Number":
			v = number
		case "Time":
			v = at
		case "Bandwidth":
			v, _ = strconv.ParseUint(rep.Bandwidth, 10, 64)
		default:
			return "", fmt.Errorf("tidal: a segment address of the MPD asks for $%s$", name)
		}
		width := 0
		if format != "" {
			w, err := strconv.Atoi(strings.TrimSuffix(format, "d"))
			if err != nil || !strings.HasSuffix(format, "d") || w > 20 {
				return "", fmt.Errorf("tidal: a segment address of the MPD formats $%s$", tag)
			}
			width = w
		}
		fmt.Fprintf(&out, "%0*d", width, v)
	}
}

// isoSeconds reads a duration such as PT3M25.4S.
func isoSeconds(text string) (float64, bool) {
	text, ok := strings.CutPrefix(strings.TrimSpace(text), "P")
	if !ok {
		return 0, false
	}
	date, clock, _ := strings.Cut(text, "T")
	total := 0.0
	for _, part := range []struct {
		text  string
		units map[byte]float64
	}{
		{date, map[byte]float64{'W': 604800, 'D': 86400}},
		{clock, map[byte]float64{'H': 3600, 'M': 60, 'S': 1}},
	} {
		rest := part.text
		for rest != "" {
			i := strings.IndexFunc(rest, func(r rune) bool { return r >= 'A' && r <= 'Z' })
			if i <= 0 {
				return 0, false
			}
			n, err := strconv.ParseFloat(rest[:i], 64)
			scale, known := part.units[rest[i]]
			if err != nil || !known {
				return 0, false
			}
			total += n * scale
			rest = rest[i+1:]
		}
	}
	return total, true
}

// segmented is a track Tidal sends in segments, being served.
type segmented struct {
	track, level, codec string
	added               time.Time

	mu       sync.Mutex
	init     string
	media    []string
	renewals int
}

// loopback serves tracks sent in segments as single files, at addresses only
// this computer reaches, each under a path no one can guess.
type loopback struct {
	src *Source

	mu      sync.Mutex
	addr    string
	streams map[string]*segmented
}

// keepServed is how long a track's address works.
const keepServed = 12 * time.Hour

func newLoopback(src *Source) *loopback {
	return &loopback{src: src, streams: map[string]*segmented{}}
}

// add serves seg, and answers its address.
func (l *loopback) add(seg *segmented) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		l.addr = ln.Addr().String()
		go http.Serve(ln, l)
	}
	for k, old := range l.streams {
		if time.Since(old.added) > keepServed {
			delete(l.streams, k)
		}
	}
	key := make([]byte, 16)
	rand.Read(key)
	name := hex.EncodeToString(key)
	seg.added = time.Now()
	l.streams[name] = seg
	return "http://" + l.addr + "/" + name + ".m4a", nil
}

func (l *loopback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".m4a")
	l.mu.Lock()
	seg := l.streams[name]
	l.mu.Unlock()
	if seg == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "audio/mp4")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	seg.mu.Lock()
	count := len(seg.media)
	seg.mu.Unlock()
	for i := 0; i <= count; i++ {
		data, err := seg.fetch(r.Context(), l.src, i)
		if err != nil {
			// Cut short, so the player doesn't take what came as all of it.
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(data); err != nil {
			return
		}
	}
}

// fetch reads segment i, 0 being the init segment, asking Tidal for fresh
// addresses if the ones it gave ran out.
func (seg *segmented) fetch(ctx context.Context, src *Source, i int) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		seg.mu.Lock()
		u := seg.init
		if i > 0 {
			u = seg.media[i-1]
		}
		seg.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		res, err := src.http.Do(req)
		if err == nil {
			data, rerr := io.ReadAll(io.LimitReader(res.Body, 64<<20))
			res.Body.Close()
			switch {
			case res.StatusCode == http.StatusOK && rerr == nil:
				return data, nil
			case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden ||
				res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
				if err := seg.renew(src); err != nil {
					return nil, err
				}
				continue
			}
			err = fmt.Errorf("tidal: segment %d: HTTP %d", i, res.StatusCode)
		}
		if ctx.Err() != nil || attempt >= 2 {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
}

// renew asks Tidal again how to play the track, for addresses of the same
// segments that work.
func (seg *segmented) renew(src *Source) error {
	seg.mu.Lock()
	if seg.renewals >= 3 {
		seg.mu.Unlock()
		return errors.New("tidal: the segments' addresses keep running out")
	}
	seg.renewals++
	seg.mu.Unlock()
	info, err := src.playback(seg.track, seg.level)
	if err != nil {
		return err
	}
	m, err := readManifest(info.ManifestMimeType, info.Manifest)
	if err != nil {
		return err
	}
	seg.mu.Lock()
	defer seg.mu.Unlock()
	if m.init == "" || m.codec != seg.codec || len(m.media) != len(seg.media) {
		return errors.New("tidal: the track comes in other segments now")
	}
	seg.init, seg.media = m.init, m.media
	return nil
}
