package spotify

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bitchord/internal/music"
)

const (
	defaultClientID    = "65b708073fc0480ea92a077233ca87bd"
	defaultRedirectURI = "http://127.0.0.1:8989/login"
	defaultAuthURL     = "https://accounts.spotify.com/authorize"
	defaultTokenURL    = "https://accounts.spotify.com/api/token"
	defaultDiscoverURL = "https://apresolve.spotify.com/v2?type=accesspoint&type=dealer&type=spclient"

	protobufMIME   = "application/x-protobuf"
	collectionMIME = "application/vnd.collection-v2.spotify.proto"

	expiryMargin      = 10 * time.Second
	oauthWaitTimeout  = 5 * time.Minute
	maxAPIBody        = 32 << 20
	maxDecodedAPIBody = 128 << 20
)

// Exact OAuth scopes matching Sonora (spotifyapis/src/auth.rs).
var oauthScopes = []string{
	"app-remote-control",
	"playlist-read-collaborative",
	"playlist-read-private",
	"streaming",
	"user-follow-read",
	"user-library-read",
	"user-read-email",
	"user-read-playback-state",
	"user-read-private",
	"user-read-recently-played",
	"user-top-read",
}

// session holds the persisted sign-in credentials and persistent device ID.
// Audio keys and decrypted audio are never persisted here.
type session struct {
	ClientID     string `json:"clientId"`
	Username     string `json:"username"`
	RefreshToken string `json:"refreshToken"`
	AccessToken  string `json:"accessToken,omitempty"`
	ExpiresAt    int64  `json:"expiresAt,omitempty"` // Unix seconds
}

// persistedState is written to filepath.Join(dir, "session.json") with mode 0600.
type persistedState struct {
	Session     *session      `json:"session,omitempty"`
	DeviceID    string        `json:"deviceId,omitempty"`
	RedirectURI string        `json:"redirectUri,omitempty"`
	Recent      []music.Track `json:"recent,omitempty"`
}

type discoveredEndpoints struct {
	AccessPoint []string `json:"accesspoint"`
	SpClient    struct {
		Regional []string `json:"regional"`
		Global   []string `json:"global"`
	} `json:"spclient"`
	Dealer []string `json:"dealer"`
}

type discovered struct {
	accessPoints []string
	apiURLs      []string
	dealer       []string
}

type httpError struct {
	Status int
	Path   string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("spotify: %s returned HTTP %d", e.Path, e.Status)
}

func (e *httpError) transient() bool {
	switch e.Status {
	case http.StatusRequestTimeout,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	}
	return false
}

func (s *Source) statePath() string {
	return filepath.Join(s.dir, "session.json")
}

func (s *Source) loadState() {
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		return
	}
	var st persistedState
	if json.Unmarshal(data, &st) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.DeviceID != "" {
		s.deviceID = st.DeviceID
	}
	if st.RedirectURI != "" {
		s.redirectURI = st.RedirectURI
	}
	if st.Session != nil && st.Session.Username != "" && st.Session.RefreshToken != "" &&
		(st.Session.ClientID == "" || st.Session.ClientID == s.clientID) {
		if st.Session.ClientID == "" {
			st.Session.ClientID = s.clientID
		}
		s.sess = st.Session
	}
	if len(st.Recent) > 0 {
		s.recent = st.Recent
	}
}

func (s *Source) ensureDeviceID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deviceID == "" {
		s.deviceID = randomUUID()
	}
	return s.deviceID
}

func (s *Source) saveState() {
	s.mu.Lock()
	if s.deviceID == "" {
		s.deviceID = randomUUID()
	}
	st := persistedState{
		DeviceID:    s.deviceID,
		RedirectURI: s.redirectURI,
		Recent:      append([]music.Track(nil), s.recent...),
	}
	if s.sess != nil {
		cp := *s.sess
		st.Session = &cp
	}
	s.mu.Unlock()

	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	if os.MkdirAll(s.dir, 0o700) != nil {
		return
	}
	tmp := s.statePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, s.statePath())
	}
}

func randomSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseLoopbackRedirect(raw string) (*url.URL, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" {
		return nil, "", fmt.Errorf("redirect URI must use HTTP loopback: %s", raw)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, "", fmt.Errorf("redirect URI must use a literal loopback IP: %s", raw)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return u, net.JoinHostPort(ip.String(), port), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Username     string `json:"username"`
}

func (s *Source) exchangeToken(ctx context.Context, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("spotify: cannot reach accounts server: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusBadRequest {
		var rej struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &rej) == nil && rej.Error == "invalid_grant" {
			return nil, music.ErrSignIn
		}
		return nil, music.Fail(music.ErrSignIn, "Spotify refused sign-in")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("spotify: token exchange returned HTTP %d", res.StatusCode)
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, errors.New("spotify: token exchange omitted access_token")
	}
	return &tok, nil
}

// SignIn completes Spotify OAuth 2.0 + PKCE (S256) via a local loopback callback.
func (s *Source) SignIn() (*music.Account, error) {
	s.mu.Lock()
	redirectRaw := s.redirectURI
	if redirectRaw == "" {
		redirectRaw = defaultRedirectURI
	}
	show := s.show
	openURL := s.openURL
	if s.cancelSignIn != nil {
		s.cancelSignIn()
	}
	ctx, cancel := context.WithTimeout(context.Background(), oauthWaitTimeout)
	s.cancelSignIn = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.cancelSignIn = nil
		s.mu.Unlock()
	}()

	redirectU, listenAddr, err := parseLoopbackRedirect(redirectRaw)
	if err != nil {
		return nil, music.Fail(music.ErrSetup, err.Error())
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, music.Fail(music.ErrSignIn, fmt.Sprintf("cannot listen on %s for Spotify sign-in: %v", listenAddr, err))
	}
	defer ln.Close()

	// If port 0 was configured (e.g., in tests), use the actual bound address.
	effectiveRedirect := *redirectU
	effectiveRedirect.Host = ln.Addr().String()
	redirectURI := effectiveRedirect.String()

	state, err := randomSecret()
	if err != nil {
		return nil, err
	}
	verifier, err := randomSecret()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	authU, err := url.Parse(s.authURL)
	if err != nil {
		return nil, err
	}
	q := authU.Query()
	q.Set("response_type", "code")
	q.Set("client_id", s.clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", strings.Join(oauthScopes, " "))
	q.Set("state", state)
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", challenge)
	authU.RawQuery = q.Encode()
	authorizeLink := authU.String()

	type callbackResult struct {
		code string
		err  error
	}
	cbCh := make(chan callbackResult, 1)

	srv := &http.Server{
		ReadHeaderTimeout: 15 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != effectiveRedirect.Path {
				http.Error(w, "Bad Request", http.StatusBadRequest)
				return
			}
			states := r.URL.Query()["state"]
			if len(states) != 1 || states[0] != state {
				http.Error(w, "Invalid OAuth state", http.StatusBadRequest)
				return
			}
			if oauthErr := r.URL.Query().Get("error"); oauthErr != "" {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte("Spotify sign-in did not complete. You can close this window."))
				reason := "Spotify refused sign-in"
				if oauthErr == "access_denied" {
					reason = "Spotify sign-in was cancelled"
				}
				select {
				case cbCh <- callbackResult{err: music.Fail(music.ErrSignIn, reason)}:
				default:
				}
				return
			}
			code := r.URL.Query().Get("code")
			if code == "" {
				http.Error(w, "Missing authorization code", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Signed in to Spotify. You can close this window and return to TubeMusic."))
			select {
			case cbCh <- callbackResult{code: code}:
			default:
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if show != nil {
		// No QR: Spotify sends the browser back to this computer's loopback
		// address, which a phone that scanned it can't reach.
		show(music.SignInPrompt{
			Link: authorizeLink,
			Text: "Sign in to Spotify in your browser to continue. If it didn't open, open it from here.",
		})
	}
	if openURL != nil {
		_ = openURL(authorizeLink)
	}

	var code string
	select {
	case res := <-cbCh:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	case <-ctx.Done():
		return nil, music.Fail(music.ErrSignIn, "Spotify sign-in was cancelled or timed out")
	}

	tok, err := s.exchangeToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {s.clientID},
		"redirect_uri":  {redirectURI},
		"code":          {code},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		return nil, errors.New("spotify: token exchange omitted refresh_token")
	}

	username := strings.TrimSpace(tok.Username)
	if username == "" {
		disc, err := s.discover(ctx)
		if err != nil {
			return nil, fmt.Errorf("spotify: cannot establish account identity: %w", err)
		}
		username, err = apAccountUsername(ctx, disc.accessPoints, tok.AccessToken, s.ap.cfg)
		if err != nil {
			return nil, fmt.Errorf("spotify: cannot establish account identity: %w", err)
		}
	}

	expires := time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).Unix()
	s.ensureDeviceID()
	s.mu.Lock()
	s.sess = &session{
		ClientID:     s.clientID,
		Username:     username,
		RefreshToken: tok.RefreshToken,
		AccessToken:  tok.AccessToken,
		ExpiresAt:    expires,
	}
	s.displayName = ""
	s.favs = nil
	s.mu.Unlock()
	s.ap.close()
	s.saveState()

	acc, err := s.Account()
	if err != nil || acc == nil {
		return &music.Account{ID: username, Name: username, Page: profilePrefix + username}, nil
	}
	return acc, nil
}

// SignOut clears stored credentials and closes any active Access Point session.
func (s *Source) SignOut() error {
	s.mu.Lock()
	cancel := s.cancelSignIn
	s.sess = nil
	s.displayName = ""
	s.discovered = nil
	s.favs = nil
	clear(s.radios)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.ap.close()
	s.saveState()
	return nil
}

func (s *Source) username() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess == nil || s.sess.Username == "" {
		return "", music.ErrSignIn
	}
	return s.sess.Username, nil
}

// accessToken returns a valid OAuth bearer token, refreshing when expired or rejected.
func (s *Source) accessToken(ctx context.Context, rejected string) (string, error) {
	s.renew.Lock()
	defer s.renew.Unlock()

	s.mu.Lock()
	if s.sess == nil || s.sess.RefreshToken == "" {
		s.mu.Unlock()
		return "", music.ErrSignIn
	}
	sess := *s.sess
	s.mu.Unlock()

	if sess.AccessToken != "" && sess.AccessToken != rejected &&
		time.Now().Add(expiryMargin).Before(time.Unix(sess.ExpiresAt, 0)) {
		return sess.AccessToken, nil
	}

	tok, err := s.exchangeToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {s.clientID},
		"refresh_token": {sess.RefreshToken},
	})
	if err != nil {
		if errors.Is(err, music.ErrSignIn) {
			s.mu.Lock()
			s.sess = nil
			s.mu.Unlock()
			s.ap.close()
			s.saveState()
		}
		return "", err
	}
	if tok.Username != "" && tok.Username != sess.Username {
		return "", music.ErrSignIn
	}

	expires := time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).Unix()
	s.mu.Lock()
	if s.sess == nil || s.sess.Username != sess.Username {
		s.mu.Unlock()
		return "", music.ErrSignIn
	}
	s.sess.AccessToken = tok.AccessToken
	s.sess.ExpiresAt = expires
	if tok.RefreshToken != "" {
		s.sess.RefreshToken = tok.RefreshToken
	}
	s.mu.Unlock()
	s.saveState()
	return tok.AccessToken, nil
}

func (s *Source) regionalURL(address string) (string, bool) {
	scheme := "https"
	if s.testScheme != "" {
		scheme = s.testScheme
	}
	raw := address
	if !strings.Contains(raw, "://") {
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	if u.Path != "" && u.Path != "/" {
		return "", false
	}
	if !s.allowAnyHost {
		if u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".spotify.com") {
			return "", false
		}
	}
	u.Path = ""
	return u.String(), true
}

// discover resolves regional spclient and accesspoint hosts via apresolve.spotify.com.
func (s *Source) discover(ctx context.Context) (*discovered, error) {
	s.mu.Lock()
	if s.discovered != nil {
		d := s.discovered
		s.mu.Unlock()
		return d, nil
	}
	s.mu.Unlock()

	s.discMu.Lock()
	defer s.discMu.Unlock()
	s.mu.Lock()
	if s.discovered != nil {
		d := s.discovered
		s.mu.Unlock()
		return d, nil
	}
	s.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.discoverURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("spotify: endpoint discovery failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("spotify: endpoint discovery returned HTTP %d", res.StatusCode)
	}
	var eps discoveredEndpoints
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&eps); err != nil {
		return nil, fmt.Errorf("spotify: invalid discovery response: %w", err)
	}
	seen := make(map[string]bool)
	var apiURLs []string
	for _, addr := range append(append([]string(nil), eps.SpClient.Regional...), eps.SpClient.Global...) {
		if u, ok := s.regionalURL(addr); ok && !seen[u] {
			seen[u] = true
			apiURLs = append(apiURLs, u)
		}
	}
	if len(apiURLs) == 0 {
		return nil, errors.New("spotify: discovery returned no API host")
	}
	d := &discovered{
		accessPoints: eps.AccessPoint,
		apiURLs:      apiURLs,
		dealer:       eps.Dealer,
	}
	s.mu.Lock()
	s.discovered = d
	s.mu.Unlock()
	return d, nil
}

func (s *Source) doSPOnce(ctx context.Context, base, method, path, tok string, hdr http.Header, body []byte) ([]byte, error) {
	u := base + path
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	for k, vals := range hdr {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept-Encoding", "gzip")

	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, &httpError{Status: res.StatusCode, Path: path}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAPIBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxAPIBody {
		return nil, errors.New("spotify: API response exceeds maximum size")
	}
	if strings.EqualFold(res.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		decoded, err := io.ReadAll(io.LimitReader(gz, maxDecodedAPIBody+1))
		if err != nil {
			return nil, err
		}
		if len(decoded) > maxDecodedAPIBody {
			return nil, errors.New("spotify: decoded API response exceeds maximum size")
		}
		return decoded, nil
	}
	return raw, nil
}

func isTransientSP(err error) bool {
	if err == nil {
		return false
	}
	var he *httpError
	if errors.As(err, &he) {
		return he.transient()
	}
	return true // network / timeout error
}

func (s *Source) spRead(ctx context.Context, method, path string, hdr http.Header, body []byte) ([]byte, error) {
	disc, err := s.discover(ctx)
	if err != nil {
		return nil, err
	}
	tok, err := s.accessToken(ctx, "")
	if err != nil {
		return nil, err
	}
	attempt := func(bearer string) ([]byte, error) {
		hosts := disc.apiURLs
		data, err := s.doSPOnce(ctx, hosts[0], method, path, bearer, hdr, body)
		if !isTransientSP(err) {
			return data, err
		}
		failovers := hosts[1:]
		if len(failovers) == 0 {
			failovers = hosts[:1]
		}
		for _, host := range failovers {
			data, err = s.doSPOnce(ctx, host, method, path, bearer, hdr, body)
			if !isTransientSP(err) {
				break
			}
		}
		return data, err
	}

	data, err := attempt(tok)
	var he *httpError
	if errors.As(err, &he) && he.Status == http.StatusUnauthorized {
		tok2, terr := s.accessToken(ctx, tok)
		if terr != nil {
			return nil, terr
		}
		tok = tok2
		data, err = attempt(tok)
	}
	if errors.As(err, &he) && he.Status == http.StatusTooManyRequests {
		pause := s.throttlePause
		if pause <= 0 {
			pause = 2 * time.Second
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		data, err = attempt(tok)
	}
	return data, err
}

func (s *Source) spWrite(ctx context.Context, method, path string, hdr http.Header, body []byte) ([]byte, error) {
	disc, err := s.discover(ctx)
	if err != nil {
		return nil, err
	}
	tok, err := s.accessToken(ctx, "")
	if err != nil {
		return nil, err
	}
	data, err := s.doSPOnce(ctx, disc.apiURLs[0], method, path, tok, hdr, body)
	var he *httpError
	if errors.As(err, &he) && he.Status == http.StatusUnauthorized {
		tok2, terr := s.accessToken(ctx, tok)
		if terr != nil {
			return nil, terr
		}
		data, err = s.doSPOnce(ctx, disc.apiURLs[0], method, path, tok2, hdr, body)
	}
	return data, err
}

func (s *Source) spGet(ctx context.Context, path string, hdr http.Header) ([]byte, error) {
	return s.spRead(ctx, http.MethodGet, path, hdr, nil)
}

func (s *Source) spReadProto(ctx context.Context, path, mime string, body []byte) ([]byte, error) {
	h := http.Header{}
	h.Set("Content-Type", mime)
	h.Set("Accept", mime)
	return s.spRead(ctx, http.MethodPost, path, h, body)
}

func (s *Source) spPostProto(ctx context.Context, path, mime string, body []byte) ([]byte, error) {
	h := http.Header{}
	h.Set("Content-Type", mime)
	h.Set("Accept", mime)
	return s.spWrite(ctx, http.MethodPost, path, h, body)
}

func linuxHeaders() http.Header {
	h := http.Header{}
	h.Set("app-platform", "Linux")
	return h
}
