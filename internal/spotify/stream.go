package spotify

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	vorbisHeaderLen   = 0xa7 // 167 bytes: Spotify proprietary Ogg Vorbis prefix
	vorbisGainOffset  = 144  // 8 bytes: little-endian float32 track gain + float32 track peak
	streamTokenHeader = "X-Stream-Token"
	keepServed        = 12 * time.Hour
	maxAudioBytes     = 256 << 20
)

// Spotify's fixed AES-128-CTR initial counter for audio files (crates/spotify/src/playback/media.rs).
var mediaCounter = [16]byte{
	0x72, 0xe0, 0x67, 0xfb, 0xdd, 0xcb, 0xcf, 0x77,
	0xeb, 0xe8, 0xbc, 0x64, 0x3f, 0x63, 0x0d, 0x93,
}

// Spotify AudioFile format numbers for Ogg Vorbis.
const (
	fmtVorbis96  int32 = 0
	fmtVorbis160 int32 = 1
	fmtVorbis320 int32 = 2
)

// newMediaCTR constructs an AES-128-CTR stream cipher positioned at byte offset
// in Spotify's encrypted audio file (matching ctr::Ctr128BE<aes::Aes128>).
func newMediaCTR(key [16]byte, offset uint64) (cipher.Stream, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	blockIdx := offset / aes.BlockSize
	intra := offset % aes.BlockSize

	iv := mediaCounter
	hi := binary.BigEndian.Uint64(iv[0:8])
	lo := binary.BigEndian.Uint64(iv[8:16])
	loNew, carry := bits.Add64(lo, blockIdx, 0)
	hiNew, _ := bits.Add64(hi, 0, carry)
	binary.BigEndian.PutUint64(iv[0:8], hiNew)
	binary.BigEndian.PutUint64(iv[8:16], loNew)

	stream := cipher.NewCTR(block, iv[:])
	if intra > 0 {
		var skip [aes.BlockSize]byte
		stream.XORKeyStream(skip[:intra], skip[:intra])
	}
	return stream, nil
}

// parseVorbisHeaderGain extracts ReplayGain track gain (dB) and peak amplitude
// from a decrypted 167-byte Spotify Vorbis header.
func parseVorbisHeaderGain(decryptedHeader []byte) (gain, peak float64, ok bool) {
	if len(decryptedHeader) < vorbisGainOffset+8 {
		return 0, 0, false
	}
	g := math.Float32frombits(binary.LittleEndian.Uint32(decryptedHeader[vorbisGainOffset : vorbisGainOffset+4]))
	p := math.Float32frombits(binary.LittleEndian.Uint32(decryptedHeader[vorbisGainOffset+4 : vorbisGainOffset+8]))
	if math.IsNaN(float64(g)) || math.IsInf(float64(g), 0) {
		return 0, 0, false
	}
	gain = float64(g)
	if !math.IsNaN(float64(p)) && !math.IsInf(float64(p), 0) && p > 0 {
		peak = float64(p)
	}
	return gain, peak, true
}

func selectVorbisFile(t *spTrack, quality string) (format int32, fileID [20]byte, ok bool) {
	var order [3]int32
	switch strings.ToLower(quality) {
	case "standard":
		order = [3]int32{fmtVorbis160, fmtVorbis96, fmtVorbis320}
	case "low":
		order = [3]int32{fmtVorbis96, fmtVorbis160, fmtVorbis320}
	default: // "high", "lossless", ""
		order = [3]int32{fmtVorbis320, fmtVorbis160, fmtVorbis96}
	}
	for _, want := range order {
		for _, f := range t.files {
			if f.hasFormat && f.format == want && len(f.fileID) == 20 {
				var id [20]byte
				copy(id[:], f.fileID)
				return want, id, true
			}
		}
	}
	return 0, [20]byte{}, false
}

func formatMeta(format int32) (quality string, bitRate int) {
	switch format {
	case fmtVorbis320:
		return "high", 320
	case fmtVorbis160:
		return "standard", 160
	default:
		return "standard", 96
	}
}

func mapAPStreamError(err error) error {
	switch {
	case errors.Is(err, errAPPremium):
		return music.Fail(music.ErrUnavailable, errAPPremium.Error())
	case errors.Is(err, errAPDenied):
		return music.Fail(music.ErrUnavailable, errAPDenied.Error())
	case errors.Is(err, errAPRegion):
		return music.Fail(music.ErrUnavailable, errAPRegion.Error())
	case errors.Is(err, errAPThrottled):
		return music.Fail(music.ErrUnavailable, errAPThrottled.Error())
	case errors.Is(err, errAPCredentials):
		return music.ErrSignIn
	case errors.Is(err, errAPRefused):
		return music.Fail(music.ErrUnavailable, errAPRefused.Error())
	default:
		return err
	}
}

// Stream resolves a track's encrypted Vorbis file, obtains its authorized AES-128 key
// from Spotify's Access Point, and serves clean decrypted Ogg Vorbis bytes over an
// authenticated loopback HTTP endpoint with Confidential: true.
func (s *Source) Stream(trackID, quality string) (*music.Stream, error) {
	ctx := context.Background()
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	uri := prefixTrack + trackID
	meta, err := s.extendedMetadata(ctx, []metaReq{{uri: uri, kinds: []int32{extTrackV4}}})
	if err != nil {
		return nil, err
	}
	raw, ok := meta[metaKey{kind: extTrackV4, uri: uri}]
	if !ok {
		return nil, music.Fail(music.ErrUnavailable, "Spotify has no metadata for this track")
	}
	track, err := decodeSPTrack(raw)
	if err != nil {
		return nil, err
	}

	playable := track
	format, fileID, found := selectVorbisFile(track, quality)
	if !found && len(track.alternatives) > 0 {
		altReqs := make([]metaReq, 0, len(track.alternatives))
		altURIs := make([]string, 0, len(track.alternatives))
		for _, gid := range track.alternatives {
			if id, ok := encodeBase62(gid); ok {
				au := prefixTrack + id
				altURIs = append(altURIs, au)
				altReqs = append(altReqs, metaReq{uri: au, kinds: []int32{extTrackV4}})
			}
		}
		if len(altReqs) > 0 {
			altMeta, err := s.extendedMetadata(ctx, altReqs)
			if err != nil {
				return nil, err
			}
			for _, au := range altURIs {
				if araw, ok := altMeta[metaKey{kind: extTrackV4, uri: au}]; ok {
					if at, err := decodeSPTrack(araw); err == nil {
						if f, fid, ok := selectVorbisFile(at, quality); ok {
							playable, format, fileID, found = at, f, fid, true
							break
						}
					}
				}
			}
		}
	}
	if !found {
		return nil, music.Fail(music.ErrUnavailable, "Spotify has no playable Ogg Vorbis stream for this track")
	}

	var trackGID [16]byte
	if len(playable.gid) == 16 {
		copy(trackGID[:], playable.gid)
	} else {
		var ok bool
		trackGID, ok = decodeBase62(trackID)
		if !ok {
			return nil, music.Fail(music.ErrUnavailable, "invalid Spotify track ID")
		}
	}

	fileHex := hex.EncodeToString(fileID[:])
	cdnURLs, err := s.audioURLs(ctx, fileHex)
	if err != nil {
		return nil, err
	}
	if len(cdnURLs) == 0 {
		return nil, music.Fail(music.ErrUnavailable, "Spotify returned no audio CDN URL")
	}

	disc, err := s.discover(ctx)
	if err != nil {
		return nil, err
	}
	tok, err := s.accessToken(ctx, "")
	if err != nil {
		return nil, err
	}
	aesKey, err := s.ap.audioKey(ctx, disc.accessPoints, tok, user, s.ensureDeviceID(), trackGID, fileID)
	if err != nil {
		return nil, mapAPStreamError(err)
	}

	// Probe the first working CDN URL for the 167-byte header and total size.
	cdnURL, encHeader, totalSize, err := s.probeAudioHeader(ctx, cdnURLs)
	if err != nil {
		return nil, err
	}
	if totalSize > 0 && totalSize <= vorbisHeaderLen {
		return nil, music.Fail(music.ErrUnavailable, "Spotify audio file is empty")
	}
	if totalSize > maxAudioBytes {
		return nil, music.Fail(music.ErrUnavailable, "Spotify audio file is too large")
	}

	ctr, err := newMediaCTR(aesKey, 0)
	if err != nil {
		return nil, err
	}
	decHeader := make([]byte, len(encHeader))
	ctr.XORKeyStream(decHeader, encHeader)
	gain, peak, _ := parseVorbisHeaderGain(decHeader)

	var cleanSize int64
	if totalSize > vorbisHeaderLen {
		cleanSize = totalSize - vorbisHeaderLen
	}

	streamURL, streamToken, err := s.loopback.add(&decryptedStream{
		fileHex:   fileHex,
		key:       aesKey,
		cdnURL:    cdnURL,
		cdnURLs:   cdnURLs,
		totalSize: totalSize,
		cleanSize: cleanSize,
	})
	if err != nil {
		return nil, err
	}

	qName, bitRate := formatMeta(format)
	return &music.Stream{
		URL:          streamURL,
		Type:         "ogg",
		Quality:      qName,
		BitRate:      bitRate,
		Size:         cleanSize,
		Gain:         gain,
		Peak:         peak,
		Headers:      map[string]string{streamTokenHeader: streamToken},
		Confidential: true,
	}, nil
}

func (s *Source) probeAudioHeader(ctx context.Context, urls []string) (chosen string, header []byte, totalSize int64, err error) {
	var lastErr error
	for _, u := range urls {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", vorbisHeaderLen-1))
		res, rerr := s.mediaHTTP.Do(req)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if res.StatusCode != http.StatusPartialContent && res.StatusCode != http.StatusOK {
			res.Body.Close()
			lastErr = fmt.Errorf("spotify: CDN probe HTTP %d", res.StatusCode)
			continue
		}
		hdr := make([]byte, vorbisHeaderLen)
		_, rerr = io.ReadFull(res.Body, hdr)
		res.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		var total int64
		if res.StatusCode == http.StatusPartialContent {
			total = parseContentRangeTotal(res.Header.Get("Content-Range"))
		} else if res.ContentLength > 0 {
			total = res.ContentLength
		}
		return u, hdr, total, nil
	}
	if lastErr == nil {
		lastErr = errors.New("spotify: cannot open audio on CDN")
	}
	return "", nil, 0, lastErr
}

func parseContentRangeTotal(cr string) int64 {
	_, after, ok := strings.Cut(cr, "/")
	if !ok || after == "*" {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(after), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// decryptedStream holds the in-memory decryption state for one active loopback stream.
type decryptedStream struct {
	fileHex   string
	key       [16]byte
	token     string
	added     time.Time
	totalSize int64
	cleanSize int64

	mu       sync.Mutex
	cdnURL   string
	cdnURLs  []string
	renewals int
}

// streamLoopback serves on-the-fly decrypted Ogg Vorbis streams strictly over 127.0.0.1,
// protected by an unguessable path and a per-stream random X-Stream-Token header.
type streamLoopback struct {
	src *Source

	mu      sync.Mutex
	addr    string
	streams map[string]*decryptedStream
}

func newStreamLoopback(src *Source) *streamLoopback {
	return &streamLoopback{
		src:     src,
		streams: make(map[string]*decryptedStream),
	}
}

func (l *streamLoopback) add(ds *decryptedStream) (streamURL, token string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", "", err
		}
		l.addr = ln.Addr().String()
		srv := &http.Server{
			Handler:           l,
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() { _ = srv.Serve(ln) }()
	}
	for k, old := range l.streams {
		if time.Since(old.added) > keepServed {
			delete(l.streams, k)
		}
	}
	var idBytes, tokBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return "", "", err
	}
	if _, err := rand.Read(tokBytes[:]); err != nil {
		return "", "", err
	}
	id := hex.EncodeToString(idBytes[:])
	token = hex.EncodeToString(tokBytes[:])
	ds.token = token
	ds.added = time.Now()
	l.streams[id] = ds
	return "http://" + l.addr + "/" + id + ".ogg", token, nil
}

func (l *streamLoopback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".ogg")
	l.mu.Lock()
	ds := l.streams[id]
	l.mu.Unlock()
	if ds == nil {
		http.NotFound(w, r)
		return
	}
	gotTok := r.Header.Get(streamTokenHeader)
	if len(gotTok) != len(ds.token) || subtle.ConstantTimeCompare([]byte(gotTok), []byte(ds.token)) != 1 {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	// Determine requested clean-audio byte range [start, end] (inclusive end if known).
	var start int64
	var end int64 = -1
	isRange := false
	if rng := r.Header.Get("Range"); rng != "" && ds.cleanSize > 0 {
		s, e, ok := parseByteRange(rng, ds.cleanSize)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", ds.cleanSize))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start, end, isRange = s, e, true
	}

	w.Header().Set("Content-Type", "audio/ogg")
	w.Header().Set("Cache-Control", "no-store")
	if ds.cleanSize > 0 {
		w.Header().Set("Accept-Ranges", "bytes")
	}

	if r.Method == http.MethodHead {
		if ds.cleanSize > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(ds.cleanSize, 10))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	rawStart := int64(vorbisHeaderLen) + start
	rawEnd := int64(-1)
	if isRange {
		rawEnd = int64(vorbisHeaderLen) + end
	}

	res, err := l.openCDN(r.Context(), ds, rawStart, rawEnd)
	if err != nil {
		http.Error(w, "Upstream audio unavailable", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()

	// If the CDN ignored Range and sent 200 OK from byte 0, skip rawStart bytes.
	var body io.Reader = res.Body
	if res.StatusCode == http.StatusOK && rawStart > 0 {
		if _, err := io.CopyN(io.Discard, res.Body, rawStart); err != nil {
			http.Error(w, "Upstream audio truncated", http.StatusBadGateway)
			return
		}
	}
	if isRange {
		wantLen := end - start + 1
		body = io.LimitReader(body, wantLen)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, ds.cleanSize))
		w.Header().Set("Content-Length", strconv.FormatInt(wantLen, 10))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		if ds.cleanSize > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(ds.cleanSize, 10))
		}
		w.WriteHeader(http.StatusOK)
	}

	ctr, err := newMediaCTR(ds.key, uint64(rawStart))
	if err != nil {
		panic(http.ErrAbortHandler)
	}

	buf := make([]byte, 32<<10)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			ctr.XORKeyStream(buf[:n], buf[:n])
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
		}
		if rerr == io.EOF {
			return
		}
		if rerr != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func (l *streamLoopback) openCDN(ctx context.Context, ds *decryptedStream, rawStart, rawEnd int64) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		ds.mu.Lock()
		u := ds.cdnURL
		ds.mu.Unlock()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		if rawEnd >= rawStart {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rawStart, rawEnd))
		} else {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", rawStart))
		}
		res, err := l.src.mediaHTTP.Do(req)
		if err == nil {
			if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent {
				return res, nil
			}
			status := res.StatusCode
			res.Body.Close()
			if status == http.StatusUnauthorized || status == http.StatusForbidden ||
				status == http.StatusNotFound || status == http.StatusGone {
				if rerr := l.renewCDN(ctx, ds); rerr != nil {
					return nil, rerr
				}
				continue
			}
			err = fmt.Errorf("spotify: CDN HTTP %d", status)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("spotify: could not stream audio from CDN")
}

func (l *streamLoopback) renewCDN(ctx context.Context, ds *decryptedStream) error {
	ds.mu.Lock()
	if ds.renewals >= 3 {
		ds.mu.Unlock()
		return errors.New("spotify: CDN URLs keep expiring")
	}
	ds.renewals++
	ds.mu.Unlock()

	urls, err := l.src.audioURLs(ctx, ds.fileHex)
	if err != nil {
		return err
	}
	if len(urls) == 0 {
		return errors.New("spotify: renewal returned no CDN URL")
	}
	ds.mu.Lock()
	ds.cdnURL = urls[0]
	ds.cdnURLs = urls
	ds.mu.Unlock()
	return nil
}

func parseByteRange(hdr string, size int64) (start, end int64, ok bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(hdr), "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	a, b, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" {
		// Suffix range: bytes=-N
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	s, err := strconv.ParseInt(a, 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false
	}
	if b == "" {
		return s, size - 1, true
	}
	e, err := strconv.ParseInt(b, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true
}
