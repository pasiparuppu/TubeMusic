package apple

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
	"bitchord/internal/widevine"
)

const (
	flavorHigh     = "28:ctrp256"
	flavorStandard = "32:ctrp64"

	cencMethod        = "ISO-23001-7"
	maxPlaylistBytes  = 1 << 20
	streamTokenHeader = "X-TubeMusic-Stream-Token"
	relayTTL          = 2 * time.Hour
	maxFragmentBuffer = 32 << 20
)

// decryptor abstracts widevine.Cdm for in-memory CENC playback and unit testing.
type decryptor interface {
	Challenge(initData []byte) ([]byte, error)
	Accept(license []byte) error
	Decrypt(data, keyID, iv []byte, subs []widevine.Subsample) ([]byte, error)
	Close()
}

type selectedAsset struct {
	flavor string
	url    string
	plain  bool
}

type webPlaybackSong struct {
	SongID         json.RawMessage    `json:"songId"`
	HLSPlaylistURL string             `json:"hls-playlist-url"`
	Assets         []webPlaybackAsset `json:"assets"`
}

type webPlaybackAsset struct {
	Flavor string `json:"flavor"`
	URL    string `json:"URL"`
}

type webPlaybackResponse struct {
	FailureType string            `json:"failureType"`
	SongList    []webPlaybackSong `json:"songList"`
}

func (s *Source) getCDM() (decryptor, error) {
	s.cdmMu.Lock()
	defer s.cdmMu.Unlock()
	if s.cdm != nil {
		return s.cdm, nil
	}
	if s.openCDMFunc != nil {
		d, err := s.openCDMFunc()
		if err != nil {
			return nil, err
		}
		s.cdm = d
		return d, nil
	}
	if err := widevine.Require(); err != nil {
		return nil, music.Fail(music.ErrSetup, "Widevine CDM is required to play Apple Music tracks. Install Chrome, Edge, or Firefox, or set the Widevine CDM Path in Apple Music settings.")
	}
	d, err := widevine.Open("")
	if err != nil {
		return nil, music.Fail(music.ErrSetup, "Cannot open Widevine CDM: "+err.Error())
	}
	s.cdm = d
	return d, nil
}

func (s *Source) resetCDM() {
	s.cdmMu.Lock()
	old := s.cdm
	s.cdm = nil
	s.cdmMu.Unlock()
	if old != nil {
		old.Close()
	}
}

// Stream resolves an Apple Music track, acquires a Widevine license in memory
// (for encrypted catalog tracks), and serves the decrypted fMP4 stream over a
// loopback-only HTTP relay with Confidential: true.
func (s *Source) Stream(id, quality string) (*music.Stream, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	if id == "" {
		return nil, music.ErrUnavailable
	}
	bearer, err := s.c.bearer.get()
	if err != nil {
		return nil, err
	}
	userToken := s.c.getUserToken()

	song, err := s.fetchWebPlayback(id, bearer, userToken)
	if err != nil && errors.Is(err, music.ErrSignIn) {
		s.c.bearer.forget()
		if fresh, berr := s.c.bearer.get(); berr == nil && fresh != "" && fresh != bearer {
			bearer = fresh
			song, err = s.fetchWebPlayback(id, bearer, userToken)
		}
	}
	if err != nil {
		return nil, err
	}
	sel, err := selectAsset(song, quality)
	if err != nil {
		return nil, err
	}

	// Plain unencrypted user upload: stream directly without DRM.
	if sel.plain {
		return &music.Stream{
			URL:     sel.url,
			Type:    "m4a",
			Quality: "high",
			Headers: map[string]string{
				"User-Agent":               UserAgent,
				"x-apple-music-user-token": userToken,
			},
		}, nil
	}

	// Encrypted catalog/matched stream: read HLS playlist for fMP4 URL & CENC key URI.
	playlistText, err := s.fetchPlaylist(sel.url)
	if err != nil {
		return nil, err
	}
	mediaURL, keyURI, err := parsePlaylist(playlistText, sel.url)
	if err != nil {
		return nil, err
	}

	comma := strings.LastIndexByte(keyURI, ',')
	if comma < 0 || comma == len(keyURI)-1 {
		return nil, music.Fail(music.ErrUnavailable, "Widevine key URI carries no key ID")
	}
	keyID, err := base64.StdEncoding.DecodeString(strings.TrimSpace(keyURI[comma+1:]))
	if err != nil || len(keyID) == 0 {
		return nil, music.Fail(music.ErrUnavailable, "Widevine key ID is not valid base64")
	}

	cdm, err := s.getCDM()
	if err != nil {
		return nil, err
	}

	songID := extractSongID(song.SongID, id)
	pssh := widevine.PSSH(keyID)

	// Serialize challenge -> license exchange through the global Widevine licensing lock.
	licMu := widevine.Licensing()
	licMu.Lock()
	challenge, err := cdm.Challenge(pssh)
	if err != nil {
		licMu.Unlock()
		return nil, fmt.Errorf("apple: widevine challenge failed: %w", err)
	}
	license, err := s.acquireLicense(challenge, keyURI, id, songID, bearer, userToken)
	if err != nil {
		licMu.Unlock()
		return nil, err
	}
	if err := cdm.Accept(license); err != nil {
		licMu.Unlock()
		return nil, fmt.Errorf("apple: widevine CDM refused license: %w", err)
	}
	licMu.Unlock()

	streamURL, authToken, err := s.relay.add(&relayedTrack{
		assetURL:  mediaURL,
		userToken: userToken,
		keyID:     keyID,
		cdm:       cdm,
		http:      s.c.http,
	})
	if err != nil {
		return nil, err
	}

	streamQuality := "high"
	bitRate := 256
	if sel.flavor == flavorStandard {
		streamQuality = "standard"
		bitRate = 64
	}
	return &music.Stream{
		URL:          streamURL,
		Type:         "m4a",
		Quality:      streamQuality,
		BitRate:      bitRate,
		Headers:      map[string]string{streamTokenHeader: authToken},
		Confidential: true, // Strictly in-memory playback only; never cache or export.
	}, nil
}

func (s *Source) fetchWebPlayback(adamID, bearer, userToken string) (*webPlaybackSong, error) {
	bodyMap := map[string]string{"salableAdamId": adamID}
	if isMine(adamID) {
		bodyMap = map[string]string{"universalLibraryId": adamID}
	}
	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, s.c.playbackURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Origin", playerOrigin)
	req.Header.Set("Referer", playerPage)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("x-apple-music-user-token", userToken)
	req.Header.Set("Content-Type", "application/json")

	res, err := s.c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("apple: cannot reach webPlayback: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPlaylistBytes))
	if err != nil {
		return nil, fmt.Errorf("apple: reading webPlayback: %w", err)
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, music.Fail(music.ErrSignIn, fmt.Sprintf("Apple Music webPlayback rejected session (HTTP %d)", res.StatusCode))
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, music.Fail(music.ErrUnavailable, fmt.Sprintf("Apple Music webPlayback refused track (HTTP %d)", res.StatusCode))
	}
	var resp webPlaybackResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("apple: decoding webPlayback: %w", err)
	}
	if resp.FailureType != "" {
		return nil, music.Fail(music.ErrUnavailable, "Apple Music refused playback: "+resp.FailureType)
	}
	if len(resp.SongList) == 0 {
		return nil, music.Fail(music.ErrUnavailable, "Apple Music returned no playable song")
	}
	return &resp.SongList[0], nil
}

func selectAsset(song *webPlaybackSong, quality string) (selectedAsset, error) {
	if song.HLSPlaylistURL != "" {
		return selectedAsset{}, music.Fail(music.ErrUnavailable, "track is served as an unsupported FairPlay HLS playlist")
	}
	if len(song.Assets) == 0 {
		return selectedAsset{}, music.Fail(music.ErrUnavailable, "track has no playable assets")
	}

	findFlavor := func(flavor string) (string, bool) {
		for _, a := range song.Assets {
			if a.Flavor == flavor && a.URL != "" {
				return a.URL, true
			}
		}
		return "", false
	}

	order := []string{flavorHigh, flavorStandard}
	if strings.EqualFold(quality, "standard") {
		order = []string{flavorStandard, flavorHigh}
	}
	for _, fl := range order {
		if u, ok := findFlavor(fl); ok {
			return selectedAsset{flavor: fl, url: u}, nil
		}
	}

	// Plain unencrypted user upload fallback (no flavor or item:audio, not .m3u8).
	for _, a := range song.Assets {
		if a.Flavor != "" && a.Flavor != "item:audio" {
			continue
		}
		if a.URL == "" {
			continue
		}
		pathPart, _, _ := strings.Cut(a.URL, "?")
		if strings.HasSuffix(strings.ToLower(pathPart), ".m3u8") {
			continue
		}
		return selectedAsset{url: a.URL, plain: true}, nil
	}

	return selectedAsset{}, music.Fail(music.ErrUnavailable, "track has no Widevine-compatible (ctrp) or plain audio asset")
}

func extractSongID(raw json.RawMessage, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil && n.String() != "" {
		return n.String()
	}
	return fallback
}

func (s *Source) fetchPlaylist(u string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := s.c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("apple: fetching media playlist: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("apple: media playlist HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPlaylistBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPlaylistBytes {
		return "", errors.New("apple: media playlist exceeds maximum size")
	}
	return string(data), nil
}

// parsePlaylist extracts the fMP4 media URL (#EXT-X-MAP) and Widevine/CENC key
// URI (#EXT-X-KEY) from an Apple Music HLS media playlist, refusing FairPlay (skd://).
func parsePlaylist(playlist, baseURL string) (mediaURL, keyURI string, err error) {
	sawFairPlay := false
	for _, rawLine := range strings.Split(playlist, "\n") {
		line := strings.TrimSpace(rawLine)
		if rest, ok := strings.CutPrefix(line, "#EXT-X-KEY:"); ok {
			attrs := parseHLSAttrs(rest)
			uri := attrs["URI"]
			if strings.HasPrefix(uri, "skd://") {
				sawFairPlay = true
				continue
			}
			isCenc := attrs["KEYFORMAT"] == widevine.KeyFormat || attrs["METHOD"] == cencMethod
			if isCenc && uri != "" {
				keyURI = uri
			}
		} else if rest, ok := strings.CutPrefix(line, "#EXT-X-MAP:"); ok {
			attrs := parseHLSAttrs(rest)
			if uri := attrs["URI"]; uri != "" {
				mediaURL = resolveRelativeURL(uri, baseURL)
			}
		}
	}
	if keyURI == "" {
		if sawFairPlay {
			return "", "", music.Fail(music.ErrUnavailable, "this track uses FairPlay (skd://) DRM and cannot be played with Widevine")
		}
		return "", "", music.Fail(music.ErrUnavailable, "media playlist carries no Widevine/CENC key")
	}
	if mediaURL == "" {
		return "", "", music.Fail(music.ErrUnavailable, "media playlist carries no EXT-X-MAP media file")
	}
	return mediaURL, keyURI, nil
}

func resolveRelativeURL(ref, base string) string {
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return ref
	}
	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		return base[:idx+1] + ref
	}
	return ref
}

// parseHLSAttrs parses HLS attribute lists preserving commas inside double-quoted values.
func parseHLSAttrs(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.ToUpper(strings.TrimSpace(k))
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
		out[k] = strings.TrimSpace(v)
		s = rest
	}
	return out
}

func (s *Source) acquireLicense(challenge []byte, keyURI, adamID, songID, bearer, userToken string) ([]byte, error) {
	envelope := map[string]any{
		"challenge":      base64.StdEncoding.EncodeToString(challenge),
		"key-system":     "com.widevine.alpha",
		"uri":            keyURI,
		"adamId":         songID,
		"isLibrary":      isMine(adamID),
		"user-initiated": true,
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, s.c.licenseURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Origin", playerOrigin)
	req.Header.Set("Referer", playerPage)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("x-apple-music-user-token", userToken)
	req.Header.Set("Content-Type", "application/json")

	res, err := s.c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("apple: cannot reach license endpoint: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPlaylistBytes))
	if err != nil {
		return nil, fmt.Errorf("apple: reading license response: %w", err)
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, music.Fail(music.ErrSignIn, fmt.Sprintf("Apple Music refused license (HTTP %d)", res.StatusCode))
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, music.Fail(music.ErrUnavailable, fmt.Sprintf("Apple Music refused license (HTTP %d)", res.StatusCode))
	}
	var resp struct {
		ErrorCode int64  `json:"errorCode"`
		License   string `json:"license"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("apple: decoding license response: %w", err)
	}
	if resp.ErrorCode != 0 {
		return nil, music.Fail(music.ErrUnavailable, fmt.Sprintf("Apple Music refused license (error code %d)", resp.ErrorCode))
	}
	if resp.License == "" {
		return nil, music.Fail(music.ErrUnavailable, "Apple Music license response contained no license")
	}
	lic, err := base64.StdEncoding.DecodeString(resp.License)
	if err != nil {
		return nil, errors.New("apple: license payload is not valid base64")
	}
	return lic, nil
}

// --- Loopback in-memory CENC decrypting relay ---

type relayedTrack struct {
	assetURL  string
	userToken string
	keyID     []byte
	cdm       decryptor
	http      *http.Client
	authToken string
	added     time.Time
}

type streamRelay struct {
	once sync.Once
	base string
	err  error

	mu      sync.Mutex
	streams map[string]*relayedTrack
}

func newStreamRelay() *streamRelay {
	return &streamRelay{streams: map[string]*relayedTrack{}}
}

func (r *streamRelay) start() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.err = fmt.Errorf("apple: cannot bind loopback stream relay: %w", err)
		return
	}
	r.base = "http://" + ln.Addr().String()
	go http.Serve(ln, r)
}

func (r *streamRelay) add(tr *relayedTrack) (streamURL, authToken string, err error) {
	r.once.Do(r.start)
	if r.err != nil {
		return "", "", r.err
	}
	var pathBytes, tokBytes [16]byte
	_, _ = rand.Read(pathBytes[:])
	_, _ = rand.Read(tokBytes[:])
	pathKey := hex.EncodeToString(pathBytes[:])
	tok := hex.EncodeToString(tokBytes[:])

	tr.authToken = tok
	tr.added = time.Now()

	r.mu.Lock()
	for k, old := range r.streams {
		if time.Since(old.added) > relayTTL {
			delete(r.streams, k)
		}
	}
	r.streams[pathKey] = tr
	r.mu.Unlock()

	return r.base + "/" + pathKey + ".m4a", tok, nil
}

func (r *streamRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	pathKey := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/"), ".m4a")
	r.mu.Lock()
	tr := r.streams[pathKey]
	r.mu.Unlock()
	if tr == nil {
		http.NotFound(w, req)
		return
	}

	gotToken := req.Header.Get(streamTokenHeader)
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(tr.authToken)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Cache-Control", "no-store")
	if req.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	upReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, tr.assetURL, nil)
	if err != nil {
		http.Error(w, "bad asset URL", http.StatusBadGateway)
		return
	}
	upReq.Header.Set("User-Agent", UserAgent)
	if tr.userToken != "" {
		upReq.Header.Set("x-apple-music-user-token", tr.userToken)
	}

	res, err := tr.http.Do(upReq)
	if err != nil {
		http.Error(w, "upstream fetch failed", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		http.Error(w, fmt.Sprintf("upstream HTTP %d", res.StatusCode), http.StatusBadGateway)
		return
	}

	w.WriteHeader(http.StatusOK)
	if err := streamDecryptFMP4(res.Body, w, tr.cdm, tr.keyID); err != nil {
		// Abort response so the player never mistakes a truncated stream for EOF.
		panic(http.ErrAbortHandler)
	}
}

// streamDecryptFMP4 reads an encrypted CENC fMP4 from src, unlocks its init
// segment (enca -> mp4a), decrypts every moof+mdat fragment in memory through cdm,
// and writes the clear fMP4 stream directly to dst without touching disk.
func streamDecryptFMP4(src io.Reader, dst io.Writer, cdm decryptor, keyID []byte) error {
	flusher, _ := dst.(http.Flusher)
	buf := make([]byte, 0, 128<<10)
	chunk := make([]byte, 64<<10)
	eof := false

	readMore := func() error {
		if eof {
			return io.EOF
		}
		if len(buf) >= maxFragmentBuffer {
			return errors.New("apple: fMP4 box exceeds memory limit")
		}
		n, err := src.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
		}
		if err == io.EOF {
			eof = true
			if n > 0 {
				return nil
			}
			return io.EOF
		}
		return err
	}

	// 1. Read until complete init segment (ftyp + moov) has arrived.
	var init *widevine.Init
	for {
		var ok bool
		var err error
		init, ok, err = widevine.ReadInit(buf)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if err := readMore(); err != nil {
			return fmt.Errorf("apple: truncated fMP4 init segment: %w", err)
		}
	}

	// Relabel enca -> mp4a on a copy and write unlocked init segment.
	unlocked := widevine.Unlock(buf[:init.End], init.Entries)
	if _, err := dst.Write(unlocked); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}

	origin := init.End
	rem := copy(buf, buf[init.End:])
	buf = buf[:rem]

	// 2. Decrypt and stream each subsequent moof+mdat fragment.
	for {
		if len(buf) == 0 {
			if err := readMore(); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		}

		step, err := widevine.ReadFragment(buf, origin, init)
		if err != nil {
			return err
		}
		switch step.Kind {
		case widevine.StepPartial:
			if err := readMore(); err != nil {
				if err == io.EOF {
					if len(buf) == 0 {
						return nil
					}
					return io.ErrUnexpectedEOF
				}
				return err
			}
		case widevine.StepOther:
			n := step.Next - origin
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			origin = step.Next
			rem := copy(buf, buf[n:])
			buf = buf[:rem]
		case widevine.StepFragment:
			fragLen := step.Next - origin
			frag := buf[:fragLen]
			for _, sample := range step.Samples {
				relStart := sample.Start - origin
				relEnd := relStart + sample.Len
				if relStart < 0 || relEnd > len(frag) {
					return errors.New("apple: sample range outside fragment")
				}
				plain, err := cdm.Decrypt(frag[relStart:relEnd], keyID, sample.IV[:], sample.Subs)
				if err != nil {
					return err
				}
				if len(plain) != sample.Len {
					return fmt.Errorf("apple: decrypted sample length %d != %d", len(plain), sample.Len)
				}
				copy(frag[relStart:relEnd], plain)
			}
			_, werr := dst.Write(frag)
			// Scrub decrypted plaintext bytes from the reusable memory buffer immediately.
			clear(frag)
			if werr != nil {
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
			origin = step.Next
			rem := copy(buf, buf[fragLen:])
			buf = buf[:rem]
		}
	}
}
