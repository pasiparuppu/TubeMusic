package soundcloud

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// Playing. A track lists its transcodings, each a protocol, a preset and a
// format; resolving one with the track's authorization answers where its
// audio is. Only clear ones are played: those under DRM, as label releases
// often come, are passed over, and a track with nothing else doesn't play.
// "progressive" is the whole file; "hls" is a playlist of pieces, which the
// player can't read, so the source serves them joined from this machine.

// drmWords mark a transcoding as protected, in its protocol, preset or type.
var drmWords = []string{"encrypted", "cbc", "ctr", "widevine", "playready", "fairplay", "drm"}

// option is a transcoding the player can play.
type option struct {
	url         string
	progressive bool
	typ         string // the Stream's: mp3, m4a, ogg or aac
	kbps        int
}

// options are the clear transcodings of t the player can play.
func options(t *object) []option {
	var out []option
	for _, tc := range t.Media.Transcodings {
		proto := strings.ToLower(tc.Format.Protocol)
		mime := strings.ToLower(tc.Format.MimeType)
		preset := strings.ToLower(tc.Preset)
		if tc.Snipped || tc.URL == "" || protected(proto, mime, preset) {
			continue
		}
		if proto != "progressive" && proto != "hls" {
			continue
		}
		typ := streamType(mime)
		if typ == "" {
			continue
		}
		out = append(out, option{url: tc.URL, progressive: proto == "progressive", typ: typ, kbps: kbps(preset, typ)})
	}
	return out
}

func protected(fields ...string) bool {
	for _, f := range fields {
		for _, w := range drmWords {
			if strings.Contains(f, w) {
				return true
			}
		}
	}
	return false
}

// streamType is what the player calls audio of a MIME type, or empty for
// what it can't play, such as Opus.
func streamType(mime string) string {
	base, params, _ := strings.Cut(mime, ";")
	if strings.Contains(params, "opus") {
		return ""
	}
	switch strings.TrimSpace(base) {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/mp4", "audio/x-m4a", "audio/m4a":
		return "m4a"
	case "audio/aac", "audio/aacp":
		return "aac"
	case "audio/ogg":
		if strings.Contains(params, "vorbis") {
			return "ogg"
		}
	}
	return ""
}

// kbps is the bit rate a preset names, such as aac_160k, or else the one
// SoundCloud streams the type at.
func kbps(preset, typ string) int {
	for _, part := range strings.FieldsFunc(preset, func(r rune) bool { return r == '_' || r == '-' }) {
		if n, err := strconv.Atoi(strings.TrimSuffix(part, "k")); err == nil && strings.HasSuffix(part, "k") {
			return n
		}
	}
	if typ == "mp3" {
		return 128
	}
	return 160
}

// rank orders options for quality as the web player would pick: AAC before
// MP3, then the bit rate nearest what's asked, not over it before over it,
// then the whole file before pieces.
func rank(opts []option, quality string) {
	want := 256
	if quality == "standard" {
		want = 160
	}
	key := func(o option) [4]int {
		var k [4]int
		if o.typ == "mp3" {
			k[0] = 1
		}
		k[2] = want - o.kbps
		if o.kbps > want {
			k[1], k[2] = 1, o.kbps-want
		}
		if !o.progressive {
			k[3] = 1
		}
		return k
	}
	slices.SortStableFunc(opts, func(a, b option) int {
		ka, kb := key(a), key(b)
		for i := range ka {
			if ka[i] != kb[i] {
				return ka[i] - kb[i]
			}
		}
		return 0
	})
}

// grade is the quality of the app's a bit rate is: SoundCloud's high is
// 256k AAC, for Go+; everything else is standard.
func grade(kbps int) string {
	if kbps >= 256 {
		return "high"
	}
	return "standard"
}

func (s *Source) Stream(tid, quality string) (*music.Stream, error) {
	if !numeric(tid) {
		return nil, music.ErrUnavailable
	}
	t, err := s.track(tid)
	if err != nil {
		return nil, err
	}
	switch {
	case t.Policy == "BLOCK" || (t.Streamable != nil && !*t.Streamable):
		return nil, music.Fail(music.ErrUnavailable, "SoundCloud doesn't stream this track here")
	case t.Policy == "SNIP":
		return nil, music.Fail(music.ErrUnavailable, "SoundCloud only plays a preview of this track")
	}
	opts := options(t)
	if len(opts) == 0 {
		return nil, music.Fail(music.ErrUnavailable, "SoundCloud streams this track only with copy protection")
	}
	rank(opts, quality)
	var last error
	for _, o := range opts {
		st, err := s.open(t, o)
		if err == nil {
			return st, nil
		}
		last = err
	}
	return nil, last
}

// track reads a track to play.
func (s *Source) track(tid string) (*object, error) {
	var t object
	if err := s.c.get("tracks/"+tid, nil, &t); err != nil {
		if statusOf(err) == http.StatusNotFound {
			return nil, music.Fail(music.ErrUnavailable, "SoundCloud doesn't have this track anymore")
		}
		return nil, err
	}
	return &t, nil
}

// resolve asks where option o of track t is.
func (s *Source) resolve(t *object, o option) (string, error) {
	var q url.Values
	if t.TrackAuthorization != "" {
		q = url.Values{"track_authorization": {t.TrackAuthorization}}
	}
	var where struct {
		URL string `json:"url"`
	}
	if err := s.c.get(o.url, q, &where); err != nil {
		return "", err
	}
	if where.URL == "" {
		return "", errors.New("soundcloud: the stream resolved to nothing")
	}
	return where.URL, nil
}

// open resolves option o of track t to audio the player can read.
func (s *Source) open(t *object, o option) (*music.Stream, error) {
	where, err := s.resolve(t, o)
	if err != nil {
		return nil, err
	}
	st := &music.Stream{Type: o.typ, BitRate: o.kbps * 1000, Quality: grade(o.kbps)}
	if o.progressive {
		st.URL = where
		return st, nil
	}
	pl, err := s.playlist(where)
	if err != nil {
		return nil, err
	}
	if whole, ok := pl.whole(); ok {
		st.URL = whole
		return st, nil
	}
	tid := string(t.ID)
	// The pieces' addresses are signed for a while; past it, the same
	// stream is resolved again for new ones.
	renew := func() (*mediaList, error) {
		t, err := s.track(tid)
		if err != nil {
			return nil, err
		}
		for _, again := range options(t) {
			if !again.progressive && again.typ == o.typ && again.kbps == o.kbps {
				where, err := s.resolve(t, again)
				if err != nil {
					return nil, err
				}
				return s.playlist(where)
			}
		}
		return nil, music.ErrUnavailable
	}
	st.URL, err = s.hls.add(pl, o.typ, renew)
	return st, err
}

// HLS

// piece is a part of a stream: a file, or a range of one.
type piece struct {
	url    string
	from   int64
	length int64 // -1 for all of it
}

// mediaList is a media playlist: the pieces of a stream, in order, its
// header first if it has one.
type mediaList struct {
	pieces []piece
	init   bool
}

// whole is the file a stream is all of, for one cut into ranges of a single
// file from its start, as SoundCloud's MP3 streams are.
func (m *mediaList) whole() (string, bool) {
	if m.init || len(m.pieces) == 0 {
		return "", false
	}
	at := int64(0)
	for i, p := range m.pieces {
		if p.url != m.pieces[0].url || p.from != at {
			return "", false
		}
		if p.length < 0 {
			return p.url, i == len(m.pieces)-1
		}
		at += p.length
	}
	return m.pieces[0].url, true
}

// playlist reads the media playlist at u: of the master playlist at u, its
// first stream's.
func (s *Source) playlist(u string) (*mediaList, error) {
	for range 2 {
		text, err := s.c.fetchText(u)
		if err != nil {
			return nil, fmt.Errorf("soundcloud: reading the stream's playlist: %w", err)
		}
		m, variant, err := parseHLS(text, u)
		if err != nil {
			return nil, err
		}
		if variant == "" {
			return m, nil
		}
		u = variant
	}
	return nil, errors.New("soundcloud: the stream's playlist leads nowhere")
}

// parseHLS reads an HLS playlist found at base: a media playlist's pieces, or
// the first stream a master playlist names.
func parseHLS(text, base string) (*mediaList, string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return nil, "", err
	}
	resolve := func(ref string) (string, error) {
		u, err := b.Parse(ref)
		if err != nil {
			return "", err
		}
		return u.String(), nil
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	if !sc.Scan() || !strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff")), "#EXTM3U") {
		return nil, "", errors.New("soundcloud: the stream's playlist isn't one")
	}
	m := &mediaList{}
	var rng *piece // a byte range for the next piece
	var next int64 // where a range without an offset starts
	master, ended := false, false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-KEY:"), strings.HasPrefix(line, "#EXT-X-SESSION-KEY:"):
			attrs := attributes(line[strings.IndexByte(line, ':')+1:])
			if !strings.EqualFold(attrs["METHOD"], "NONE") {
				return nil, "", music.Fail(music.ErrUnavailable, "SoundCloud streams this track only with copy protection")
			}
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			attrs := attributes(line[len("#EXT-X-MAP:"):])
			u, err := resolve(attrs["URI"])
			if err != nil || attrs["URI"] == "" {
				return nil, "", errors.New("soundcloud: the stream's header has no address")
			}
			p := piece{url: u, length: -1}
			if r := attrs["BYTERANGE"]; r != "" {
				p.length, p.from, _ = byteRange(r, 0)
			}
			m.pieces = append([]piece{p}, m.pieces...)
			m.init = true
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			n, from, ok := byteRange(line[len("#EXT-X-BYTERANGE:"):], next)
			if !ok {
				return nil, "", errors.New("soundcloud: the stream's playlist has a bad range")
			}
			rng = &piece{from: from, length: n}
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF"):
			master = true
		case line == "#EXT-X-ENDLIST":
			ended = true
		case strings.HasPrefix(line, "#"):
		default:
			u, err := resolve(line)
			if err != nil {
				return nil, "", err
			}
			if master {
				return nil, u, nil
			}
			p := piece{url: u, length: -1}
			if rng != nil {
				p.from, p.length = rng.from, rng.length
				next = rng.from + rng.length
				rng = nil
			}
			m.pieces = append(m.pieces, p)
		}
	}
	if !ended {
		return nil, "", errors.New("soundcloud: the stream's playlist isn't finished")
	}
	if len(m.pieces) == 0 || (m.init && len(m.pieces) == 1) {
		return nil, "", errors.New("soundcloud: the stream's playlist is empty")
	}
	return m, "", nil
}

// byteRange reads "n[@o]": n bytes from o, or from next.
func byteRange(s string, next int64) (n, from int64, ok bool) {
	ns, os, has := strings.Cut(strings.TrimSpace(s), "@")
	n, err := strconv.ParseInt(ns, 10, 64)
	if err != nil || n < 0 {
		return 0, 0, false
	}
	from = next
	if has {
		if from, err = strconv.ParseInt(os, 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return n, from, true
}

// attributes reads an attribute list of a tag: KEY=value,KEY="quoted, value".
func attributes(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.TrimSpace(k)
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				v, rest = rest[1:], ""
			} else {
				v, rest = rest[1:1+end], rest[2+end:]
			}
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			v, rest, _ = strings.Cut(rest, ",")
		}
		out[strings.ToUpper(k)] = strings.TrimSpace(v)
		s = rest
	}
	return out
}

// The relay

// relay serves streams cut into pieces whole, from this machine alone, for
// the player to read as one file.
type relay struct {
	once  sync.Once
	base  string
	err   error
	media *http.Client

	mu      sync.Mutex
	streams map[string]*relayed
}

type relayed struct {
	list  *mediaList
	typ   string
	added time.Time
	// renew resolves the stream again, for pieces whose addresses lapsed.
	renew func() (*mediaList, error)
}

// relayFor is how long a relayed stream is kept to be read again.
const relayFor = 6 * time.Hour

var mimeTypes = map[string]string{"mp3": "audio/mpeg", "m4a": "audio/mp4", "aac": "audio/aac", "ogg": "audio/ogg"}

// add serves m, of type typ, and answers where.
func (r *relay) add(m *mediaList, typ string, renew func() (*mediaList, error)) (string, error) {
	r.once.Do(r.start)
	if r.err != nil {
		return "", r.err
	}
	b := make([]byte, 16)
	rand.Read(b)
	key := hex.EncodeToString(b)
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range r.streams {
		if time.Since(v.added) > relayFor {
			delete(r.streams, k)
		}
	}
	r.streams[key] = &relayed{list: m, typ: typ, added: time.Now(), renew: renew}
	return r.base + "/" + key + "." + typ, nil
}

func (r *relay) start() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.err = fmt.Errorf("soundcloud: can't serve the stream: %w", err)
		return
	}
	r.base = "http://" + ln.Addr().String()
	r.streams = map[string]*relayed{}
	r.media = &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       time.Minute,
	}}
	go http.Serve(ln, r)
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	key, _, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/"), ".")
	r.mu.Lock()
	st := r.streams[key]
	var list *mediaList
	if st != nil {
		list = st.list
	}
	r.mu.Unlock()
	if st == nil || (req.Method != "GET" && req.Method != "HEAD") {
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", mimeTypes[st.typ])
	if req.Method == "HEAD" {
		return
	}
	started, renewed := false, false
	for i := 0; i < len(list.pieces); i++ {
		n, err := r.copyPiece(req, w, list.pieces[i], &started)
		if err == nil {
			continue
		}
		// A piece refused before any of it came may have lapsed: the
		// stream is resolved again once, for the same piece of the new list.
		if n == 0 && !renewed && st.renew != nil && lapsed(err) {
			renewed = true
			if fresh, rerr := st.renew(); rerr == nil && len(fresh.pieces) == len(list.pieces) {
				list = fresh
				r.mu.Lock()
				st.list = fresh
				r.mu.Unlock()
				i--
				continue
			}
		}
		if !started {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		// Cut short, so the player doesn't take what came for all of it.
		panic(http.ErrAbortHandler)
	}
}

// lapsed says whether a piece was refused as its signed address would be
// once it lapses.
func lapsed(err error) bool {
	s := statusOf(err)
	return s == http.StatusForbidden || s == http.StatusUnauthorized || s == http.StatusNotFound || s == http.StatusGone
}

// copyPiece writes piece p to w, and answers how much of it.
func (r *relay) copyPiece(req *http.Request, w http.ResponseWriter, p piece, started *bool) (int64, error) {
	get, err := http.NewRequestWithContext(req.Context(), "GET", p.url, nil)
	if err != nil {
		return 0, err
	}
	get.Header.Set("User-Agent", UserAgent)
	if p.length >= 0 {
		get.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", p.from, p.from+p.length-1))
	}
	res, err := r.media.Do(get)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body := io.Reader(res.Body)
	switch {
	case res.StatusCode == http.StatusPartialContent:
	case res.StatusCode == http.StatusOK && p.length >= 0:
		// The whole file, of which the range is wanted.
		if _, err := io.CopyN(io.Discard, res.Body, p.from); err != nil {
			return 0, err
		}
		body = io.LimitReader(res.Body, p.length)
	case res.StatusCode == http.StatusOK:
	default:
		return 0, &ErrHTTP{Status: res.StatusCode}
	}
	*started = true
	n, err := io.Copy(w, body)
	if err == nil && p.length >= 0 && n != p.length {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}
