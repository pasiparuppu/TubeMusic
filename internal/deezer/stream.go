package deezer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	streamAuthHeader = "X-TubeMusic-Deezer-Token"
	keepServed       = 12 * time.Hour
)

// Stream resolves an encrypted Deezer stream within the user's account
// entitlements and exposes an on-the-fly decrypted loopback URL guarded by a
// per-stream auth token. Confidential is always true so decrypted audio stays
// in memory only and is never cached on disk or exported.
func (s *Source) Stream(trackID, quality string) (*music.Stream, error) {
	if strings.TrimSpace(trackID) == "" {
		return nil, music.ErrUnavailable
	}
	st, err := s.c.ensureSession()
	if err != nil {
		return nil, err
	}

	eff, outer, err := s.trackData(trackID)
	if err != nil {
		return nil, err
	}

	effectiveID := wireIDOf(eff, "SNG_ID")
	trackToken := wireStr(eff, "TRACK_TOKEN")
	if effectiveID == "" || trackToken == "" {
		return nil, music.Fail(music.ErrUnavailable, "Deezer does not allow streaming this track")
	}

	formats := candidateFormats(effectiveID, quality, st.plan)
	cdnURL, resolvedFmt, err := s.resolveMediaURL(st.licenseToken, trackToken, formats)
	if err != nil {
		return nil, err
	}
	if cdnURL == "" {
		// License or track token may have expired; refresh once and retry.
		if rerr := s.c.refresh(); rerr == nil {
			st = s.c.snapshot()
			if st.userID == "" {
				return nil, music.Fail(music.ErrSignIn, "Your Deezer session has ended. Sign in again.")
			}
			if eff2, outer2, terr := s.trackData(trackID); terr == nil {
				if eid := wireIDOf(eff2, "SNG_ID"); eid != "" {
					effectiveID = eid
					eff, outer = eff2, outer2
				}
				if tok := wireStr(eff2, "TRACK_TOKEN"); tok != "" {
					trackToken = tok
				}
				formats = candidateFormats(effectiveID, quality, st.plan)
				cdnURL, resolvedFmt, err = s.resolveMediaURL(st.licenseToken, trackToken, formats)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if cdnURL == "" {
		return nil, music.Fail(music.ErrUnavailable, "Deezer did not grant a playable stream for this account")
	}

	secret := s.c.ensureSecret()
	key := deriveTrackKey(effectiveID, secret)
	typ, qual, kbps, size := formatMeta(resolvedFmt, eff, outer)

	renew := func() (string, error) {
		effNow, _, err := s.trackData(trackID)
		if err != nil {
			return "", err
		}
		if nowID := wireIDOf(effNow, "SNG_ID"); nowID != effectiveID {
			return "", fmt.Errorf("deezer: track %s switched effective id from %s to %s", trackID, effectiveID, nowID)
		}
		tokNow := wireStr(effNow, "TRACK_TOKEN")
		if tokNow == "" {
			return "", music.ErrUnavailable
		}
		lic := s.c.snapshot().licenseToken
		u, _, err := s.c.mediaStreamURL(lic, tokNow, resolvedFmt)
		if err != nil {
			return "", err
		}
		if u == "" {
			return "", music.ErrUnavailable
		}
		return u, nil
	}

	localURL, token, err := s.relay.register(&servedStream{
		cdnURL: cdnURL,
		key:    key,
		typ:    typ,
		renew:  renew,
	})
	if err != nil {
		return nil, err
	}

	gain := trackGain(eff, outer)
	return &music.Stream{
		URL:          localURL,
		Type:         typ,
		Quality:      qual,
		BitRate:      kbps,
		Size:         size,
		Gain:         gain,
		Headers:      map[string]string{streamAuthHeader: token},
		Confidential: true,
	}, nil
}

// trackData fetches full track playback metadata via song.getListData,
// unwrapping FALLBACK when Deezer substitutes a playable release.
func (s *Source) trackData(trackID string) (eff rawObj, outer rawObj, err error) {
	raw, err := s.c.gw("song.getListData", map[string]any{"sng_ids": []string{trackID}})
	if err != nil {
		return nil, nil, err
	}
	res := asObj(raw)
	arr := asSlice(res["data"])
	if len(arr) == 0 {
		return nil, nil, music.ErrUnavailable
	}
	outer = asObj(arr[0])
	if outer == nil {
		return nil, nil, music.ErrUnavailable
	}
	if fb := asObj(outer["FALLBACK"]); fb != nil && wireIDOf(fb, "SNG_ID") != "" {
		return fb, outer, nil
	}
	return outer, outer, nil
}

func (s *Source) resolveMediaURL(licenseToken, trackToken string, formats []string) (string, string, error) {
	if licenseToken == "" {
		return "", "", nil
	}
	var lastErr error
	for _, f := range formats {
		u, resolved, err := s.c.mediaStreamURL(licenseToken, trackToken, f)
		if err != nil {
			lastErr = err
			continue
		}
		if u != "" {
			return u, resolved, nil
		}
	}
	if lastErr != nil {
		return "", "", lastErr
	}
	return "", "", nil
}

func candidateFormats(effectiveID, quality string, plan int) []string {
	if strings.HasPrefix(effectiveID, "-") {
		return []string{uploadFormat}
	}
	start := 2 // high -> MP3_320
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "lossless", "hires", "hi-res", "hi_res":
		start = 0
	case "standard", "low":
		start = 3
	}
	if plan > start {
		start = plan
	}
	if start >= len(allFormats) {
		start = len(allFormats) - 1
	}
	return allFormats[start:]
}

func formatMeta(format string, eff, outer rawObj) (typ, qual string, kbps int, size int64) {
	sizeOf := func(keys ...string) int64 {
		for _, k := range keys {
			if n, ok := wireInt(eff, k); ok && n > 0 {
				return n
			}
			if n, ok := wireInt(outer, k); ok && n > 0 {
				return n
			}
		}
		return 0
	}
	switch strings.ToUpper(format) {
	case "FLAC_24":
		return "flac", "lossless", 2116, sizeOf("FILESIZE_FLAC_24", "FILESIZE_FLAC")
	case "FLAC":
		return "flac", "lossless", 1411, sizeOf("FILESIZE_FLAC")
	case "MP3_320":
		return "mp3", "high", 320, sizeOf("FILESIZE_MP3_320")
	case "MP3_MISC":
		return "mp3", "standard", 128, sizeOf("FILESIZE_MP3_MISC")
	default:
		return "mp3", "standard", 128, sizeOf("FILESIZE_MP3_128")
	}
}

func trackGain(eff, outer rawObj) float64 {
	for _, obj := range []rawObj{eff, outer} {
		if g, ok := wireFloat(obj, "GAIN", "gain"); ok && g > -70 && g < 20 && g != 0 {
			return g
		}
	}
	return 0
}

type servedStream struct {
	mu     sync.Mutex
	cdnURL string
	key    [16]byte
	typ    string
	token  string
	added  time.Time
	renew  func() (string, error)
}

// decryptRelay serves on-the-fly decrypted BF_CBC_STRIPE streams over a local
// loopback listener (127.0.0.1:0). Every stream is guarded by a random path and
// a per-stream auth header so only TubeMusic's player can read it.
type decryptRelay struct {
	http *http.Client

	mu      sync.Mutex
	ln      net.Listener
	srv     *http.Server
	addr    string
	streams map[string]*servedStream
}

func newDecryptRelay(hc *http.Client) *decryptRelay {
	return &decryptRelay{
		http:    hc,
		streams: map[string]*servedStream{},
	}
}

func (r *decryptRelay) register(st *servedStream) (localURL, token string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.addr == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", "", fmt.Errorf("deezer: loopback listen: %w", err)
		}
		r.ln = ln
		r.addr = ln.Addr().String()
		r.srv = &http.Server{Handler: r}
		go r.srv.Serve(ln)
	}
	for k, old := range r.streams {
		if time.Since(old.added) > keepServed {
			delete(r.streams, k)
		}
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return "", "", err
	}
	tokBytes := make([]byte, 32)
	if _, err := rand.Read(tokBytes); err != nil {
		return "", "", err
	}
	name := hex.EncodeToString(idBytes)
	token = hex.EncodeToString(tokBytes)
	st.token = token
	st.added = time.Now()
	r.streams[name] = st
	return "http://" + r.addr + "/" + name + "." + st.typ, token, nil
}

func (r *decryptRelay) close() {
	r.mu.Lock()
	srv := r.srv
	ln := r.ln
	r.srv, r.ln, r.addr = nil, nil, ""
	clear(r.streams)
	r.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	} else if ln != nil {
		_ = ln.Close()
	}
}

func (r *decryptRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name, _, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/"), ".")
	r.mu.Lock()
	st := r.streams[name]
	r.mu.Unlock()
	if st == nil {
		http.NotFound(w, req)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	gotToken := req.Header.Get(streamAuthHeader)
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(st.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	res, err := r.openUpstream(req.Context(), st, req.Method)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()

	contentType := "audio/mpeg"
	if st.typ == "flac" {
		contentType = "audio/flac"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	if res.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	w.WriteHeader(http.StatusOK)
	if req.Method == http.MethodHead {
		return
	}

	dec, err := newStripeDecryptor(res.Body, st.key, 0)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	if _, err := io.Copy(w, dec); err != nil {
		if req.Context().Err() != nil {
			return
		}
		panic(http.ErrAbortHandler)
	}
}

func (r *decryptRelay) openUpstream(ctx context.Context, st *servedStream, method string) (*http.Response, error) {
	hc := r.http
	if hc == nil {
		hc = http.DefaultClient
	}
	renewed := false
	for {
		st.mu.Lock()
		u := st.cdnURL
		st.mu.Unlock()

		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", UserAgent)
		res, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusOK {
			return res, nil
		}
		status := res.StatusCode
		res.Body.Close()

		if !renewed && st.renew != nil &&
			(status == http.StatusUnauthorized || status == http.StatusForbidden ||
				status == http.StatusNotFound || status == http.StatusGone) {
			renewed = true
			fresh, rerr := st.renew()
			if rerr == nil && fresh != "" {
				st.mu.Lock()
				st.cdnURL = fresh
				st.mu.Unlock()
				continue
			}
		}
		return nil, fmt.Errorf("deezer: upstream stream HTTP %d", status)
	}
}
