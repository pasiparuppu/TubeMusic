package deezer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	defaultGatewayURL = "https://www.deezer.com/ajax/gw-light.php"
	defaultPublicURL  = "https://api.deezer.com"
	defaultMediaURL   = "https://media.deezer.com/v1/get_url"
	siteBase          = "https://www.deezer.com"
	signInURL         = "https://www.deezer.com/login"
	familyCookie      = "familyUserId"

	defaultPace    = 110 * time.Millisecond
	publicRetries  = 3
	defaultBackoff = time.Second
	maxBody        = 32 << 20

	quotaErrorCode  = 4
	serviceBusyCode = 700
	noDataCode      = 800
)

var (
	allFormats   = []string{"FLAC_24", "FLAC", "MP3_320", "MP3_128"}
	uploadFormat = "MP3_MISC"
)

type busyError struct {
	code int64
}

func (e *busyError) Error() string {
	return fmt.Sprintf("deezer: api is busy (code %d)", e.code)
}

var errMissing = errors.New("deezer: item not found")

type gwError struct {
	method string
	detail string
}

func (e *gwError) Error() string {
	return fmt.Sprintf("deezer: %s refused: %s", e.method, e.detail)
}

type sessionState struct {
	arl           string
	sid           string
	jar           map[string]string
	apiToken      string
	licenseToken  string
	plan          int
	country       string
	family        bool
	loved         string
	userID        string
	userName      string
	userImage     string
	profiles      []familyProfile
	targetProfile string
}

func (s *sessionState) cookieHeader() string {
	var parts []string
	if s.arl != "" {
		parts = append(parts, "arl="+s.arl)
	}
	if s.sid != "" {
		parts = append(parts, "sid="+s.sid)
	}
	if len(s.jar) > 0 {
		keys := make([]string, 0, len(s.jar))
		for k := range s.jar {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+"="+s.jar[k])
		}
	}
	return strings.Join(parts, "; ")
}

// client manages Deezer's dual APIs: the paced public REST API (api.deezer.com),
// the authenticated web gateway (gw-light.php), and the media URL endpoint.
type client struct {
	http         *http.Client
	gatewayURL   string
	publicURL    string
	mediaURL     string
	webPlayerURL string

	pace         time.Duration
	backoff      time.Duration
	sleep        func(time.Duration)
	onARLChanged func(arl string)

	mu   sync.Mutex
	sess sessionState

	initMu    sync.Mutex
	refreshMu sync.Mutex
	secretMu  sync.Mutex
	hasKey    bool
	secret    [16]byte

	slotMu   sync.Mutex
	nextSlot time.Time
}

func newClient() *client {
	return &client{
		http:         &http.Client{Timeout: 30 * time.Second},
		gatewayURL:   defaultGatewayURL,
		publicURL:    defaultPublicURL,
		mediaURL:     defaultMediaURL,
		webPlayerURL: defaultWebPlayerURL,
		pace:         defaultPace,
		backoff:      defaultBackoff,
		sleep:        time.Sleep,
		sess: sessionState{
			jar: map[string]string{},
		},
	}
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func (c *client) setCredentials(arl, profile string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sess = sessionState{
		arl:           arl,
		jar:           map[string]string{},
		targetProfile: profile,
	}
	if profile != "" {
		c.sess.jar[familyCookie] = profile
	}
}

func (c *client) clearSession() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sess = sessionState{
		jar: map[string]string{},
	}
}

func (c *client) hasARL() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess.arl != ""
}

func (c *client) snapshot() sessionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := c.sess
	cp.jar = make(map[string]string, len(c.sess.jar))
	for k, v := range c.sess.jar {
		cp.jar[k] = v
	}
	cp.profiles = slices.Clone(c.sess.profiles)
	return cp
}

// connect establishes a live gateway session for the configured ARL and optional
// family profile.
func (c *client) connect() (sessionState, error) {
	c.initMu.Lock()
	defer c.initMu.Unlock()

	st := c.snapshot()
	if st.arl == "" {
		return sessionState{}, music.ErrSignIn
	}
	if err := c.ping(); err != nil {
		return sessionState{}, err
	}
	if err := c.refresh(); err != nil {
		return sessionState{}, err
	}
	st = c.snapshot()
	if st.userID == "" {
		return sessionState{}, music.Fail(music.ErrSignIn, "The Deezer session was refused. Sign in again.")
	}
	if st.family {
		_ = c.loadFamilyProfiles()
	}
	if st.targetProfile != "" && st.targetProfile != st.userID {
		if err := c.switchProfileLocked(st.targetProfile); err != nil {
			return sessionState{}, err
		}
	}
	return c.snapshot(), nil
}

// ensureSession makes sure an authenticated gateway session is ready.
func (c *client) ensureSession() (sessionState, error) {
	st := c.snapshot()
	if st.arl == "" {
		return sessionState{}, music.ErrSignIn
	}
	if st.apiToken != "" && st.userID != "" {
		return st, nil
	}
	return c.connect()
}

// ping initializes the sid session cookie bound to checkForm.
func (c *client) ping() error {
	u := c.gatewayURL + "?method=deezer.ping&input=3&api_version=1.0&api_token="
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	cookies := c.sess.cookieHeader()
	c.mu.Unlock()
	req.Header.Set("User-Agent", UserAgent)
	if cookies != "" {
		req.Header.Set("Cookie", cookies)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("deezer: ping: %w", err)
	}
	defer res.Body.Close()
	c.adoptCookies(res.Header)
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return fmt.Errorf("deezer: ping read: %w", err)
	}
	raw, err := decodeJSON(body)
	if err != nil {
		return fmt.Errorf("deezer: ping json: %w", err)
	}
	if results := asObj(asObj(raw)["results"]); results != nil {
		if sid := wireStr(results, "SESSION"); sid != "" {
			c.mu.Lock()
			c.sess.sid = sid
			c.mu.Unlock()
		}
	}
	return nil
}

// refresh calls deezer.getUserData to populate checkForm, license_token, user
// metadata, plan entitlements, loved tracks playlist ID, and family status.
func (c *client) refresh() error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	raw, err := c.gwRaw("deezer.getUserData", "", map[string]any{})
	if err != nil {
		return err
	}
	results := asObj(raw)
	if results == nil {
		return errors.New("deezer: getUserData returned empty results")
	}
	user := asObj(results["USER"])
	opts := asObj(user["OPTIONS"])
	multi := asObj(user["MULTI_ACCOUNT"])

	uid := wireIDOf(user, "USER_ID")
	name := wirePlain(user, "BLOG_NAME")
	if name == "" && uid != "" {
		name = "Deezer"
	}
	img := userImageURL(user)
	apiToken := wireStr(results, "checkForm")
	licenseToken := wireStr(opts, "license_token")
	plan := parsePlan(opts)
	country := wireStr(results, "COUNTRY")
	if country == "" {
		country = wireStr(user, "COUNTRY")
	}
	family := wireTruthy(multi, "ENABLED")
	loved := wireIDOf(user, "LOVEDTRACKS_ID")

	c.mu.Lock()
	c.sess.userID = uid
	c.sess.userName = name
	c.sess.userImage = img
	c.sess.apiToken = apiToken
	c.sess.licenseToken = licenseToken
	c.sess.plan = plan
	c.sess.country = country
	c.sess.family = family
	c.sess.loved = loved
	c.mu.Unlock()
	return nil
}

func (c *client) loadFamilyProfiles() error {
	raw, err := c.gw("deezer.getChildAccounts", map[string]any{})
	if err != nil {
		return err
	}
	members := asSlice(raw)
	if len(members) == 0 {
		if obj := asObj(raw); obj != nil {
			members = asSlice(obj["data"])
		}
	}
	st := c.snapshot()
	var profiles []familyProfile
	hasCurrent := false
	for _, item := range members {
		m := asObj(item)
		if m == nil {
			continue
		}
		extra := asObj(m["EXTRA_FAMILY"])
		if !wireTruthy(extra, "IS_LOGGABLE_AS") {
			continue
		}
		id := wireIDOf(m, "USER_ID")
		if id == "" {
			continue
		}
		name := wirePlain(m, "BLOG_NAME")
		if name == "" {
			name = "Deezer"
		}
		caption := strings.TrimSpace(wirePlain(extra, "CAPTION"))
		if id == st.userID {
			hasCurrent = true
		}
		profiles = append(profiles, familyProfile{ID: id, Name: name, Caption: caption})
	}
	if !hasCurrent && st.userID != "" {
		profiles = append([]familyProfile{{ID: st.userID, Name: st.userName}}, profiles...)
	}
	c.mu.Lock()
	c.sess.profiles = profiles
	c.mu.Unlock()
	return nil
}

// switchProfile switches the active Deezer Family profile.
func (c *client) switchProfile(id string) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	return c.switchProfileLocked(id)
}

func (c *client) switchProfileLocked(id string) error {
	c.mu.Lock()
	c.sess.targetProfile = id
	current := c.sess.userID
	if id == "" {
		delete(c.sess.jar, familyCookie)
	}
	c.mu.Unlock()

	if id == "" {
		// Re-authenticate back to the main account.
		if err := c.ping(); err != nil {
			return err
		}
		return c.refresh()
	}
	if current == id {
		c.mu.Lock()
		c.sess.jar[familyCookie] = id
		c.mu.Unlock()
		return nil
	}

	var account any = id
	if n, err := parseUint64(id); err == nil {
		account = n
	}
	if _, err := c.gw("user.loginMulti", map[string]any{"account_id": account}); err != nil {
		return fmt.Errorf("deezer: switch profile %s: %w", id, err)
	}
	c.mu.Lock()
	c.sess.jar[familyCookie] = id
	c.mu.Unlock()

	_, _ = c.gw("deezer.userAutolog", map[string]any{})
	if err := c.refresh(); err != nil {
		return err
	}
	now := c.snapshot().userID
	if now != id {
		return fmt.Errorf("deezer: still signed in as profile %s after switching to %s", now, id)
	}
	return nil
}

func parseUint64(s string) (uint64, error) {
	var n uint64
	if s == "" {
		return 0, errors.New("empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("not uint")
		}
		n = n*10 + uint64(s[i]-'0')
	}
	return n, nil
}

// parsePlan computes the best allowed format index in allFormats from
// USER.OPTIONS. Unmentioned flags default to allowed.
func parsePlan(options rawObj) int {
	if options == nil {
		return 0
	}
	covers := func(keys ...string) bool {
		seen := false
		for _, k := range keys {
			if b, ok := wireBool(options, k); ok {
				seen = true
				if b {
					return true
				}
			}
		}
		return !seen
	}
	if covers("web_lossless", "mobile_lossless") {
		return 0
	}
	if covers("web_hq", "mobile_hq") {
		return 2
	}
	return 3
}

// gw calls a Deezer gateway method, automatically refreshing checkForm once if
// the gateway rejects an expired/invalid token.
func (c *client) gw(method string, body any) (any, error) {
	c.mu.Lock()
	token := c.sess.apiToken
	hadARL := c.sess.arl != ""
	c.mu.Unlock()

	res, err := c.gwRaw(method, token, body)
	if err == nil {
		return res, nil
	}
	var busy *busyError
	if errors.As(err, &busy) {
		return nil, err
	}
	// Refresh token once and retry.
	if rerr := c.refresh(); rerr == nil {
		st := c.snapshot()
		if hadARL && st.userID == "" {
			return nil, music.Fail(music.ErrSignIn, "Your Deezer session has ended. Sign in again.")
		}
		if res2, err2 := c.gwRaw(method, st.apiToken, body); err2 == nil {
			return res2, nil
		}
	}
	return nil, err
}

func (c *client) gwRaw(method, apiToken string, body any) (any, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	cid := time.Now().UnixNano() & 0x7fffffff
	u := fmt.Sprintf("%s?method=%s&input=3&api_version=1.0&api_token=%s&cid=%d",
		c.gatewayURL, url.QueryEscape(method), url.QueryEscape(apiToken), cid)

	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	cookies := c.sess.cookieHeader()
	c.mu.Unlock()
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	req.Header.Set("Origin", siteBase)
	req.Header.Set("Referer", siteBase+"/")
	if cookies != "" {
		req.Header.Set("Cookie", cookies)
	}

	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("deezer: %s: %w", method, err)
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusTooManyRequests {
		return nil, &busyError{code: http.StatusTooManyRequests}
	}
	c.adoptCookies(res.Header)

	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("deezer: %s read: %w", method, err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("deezer: %s HTTP %d", method, res.StatusCode)
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("deezer: %s invalid json: %w", method, err)
	}
	obj := asObj(raw)
	if obj == nil {
		return nil, fmt.Errorf("deezer: %s unexpected response", method)
	}
	if errField, ok := obj["error"]; ok && errField != nil {
		switch e := errField.(type) {
		case map[string]any:
			if len(e) > 0 {
				b, _ := json.Marshal(e)
				return nil, &gwError{method: method, detail: string(b)}
			}
		case []any:
			if len(e) > 0 {
				b, _ := json.Marshal(e)
				return nil, &gwError{method: method, detail: string(b)}
			}
		}
	}
	return obj["results"], nil
}

// adoptCookies absorbs Set-Cookie headers returned by the gateway and persists
// rotated arl values via onARLChanged.
func (c *client) adoptCookies(h http.Header) {
	lines := h.Values("Set-Cookie")
	if len(lines) == 0 {
		return
	}
	var newARL, newSID string
	type kv struct {
		name    string
		val     string
		expired bool
	}
	var others []kv

	for _, line := range lines {
		parts := strings.Split(line, ";")
		first := strings.TrimSpace(parts[0])
		name, val, ok := strings.Cut(first, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		val = strings.Trim(strings.TrimSpace(val), `"`)
		expired := val == "" || strings.EqualFold(val, "deleted")
		if !expired {
			for _, attr := range parts[1:] {
				low := strings.ToLower(strings.TrimSpace(attr))
				if age, ok := strings.CutPrefix(low, "max-age="); ok {
					age = strings.TrimSpace(age)
					if strings.HasPrefix(age, "0") || strings.HasPrefix(age, "-") {
						expired = true
						break
					}
				}
			}
		}
		switch name {
		case "arl":
			if !expired && validARL(val) {
				newARL = val
			}
		case "sid":
			if !expired {
				newSID = val
			}
		default:
			if name != "" {
				others = append(others, kv{name: name, val: val, expired: expired})
			}
		}
	}

	if newARL == "" && newSID == "" && len(others) == 0 {
		return
	}

	var notifyARL string
	c.mu.Lock()
	if c.sess.jar == nil {
		c.sess.jar = map[string]string{}
	}
	for _, o := range others {
		if o.expired {
			delete(c.sess.jar, o.name)
		} else {
			c.sess.jar[o.name] = o.val
		}
	}
	if newARL != "" && newARL != c.sess.arl {
		c.sess.arl = newARL
		notifyARL = newARL
	}
	if newSID != "" {
		c.sess.sid = newSID
	}
	cb := c.onARLChanged
	c.mu.Unlock()

	if notifyARL != "" && cb != nil {
		cb(notifyARL)
	}
}

// public makes a paced GET to api.deezer.com with exponential backoff retries on
// quota / service busy / 429 responses.
func (c *client) public(path string) (rawObj, error) {
	for attempt := 0; ; attempt++ {
		c.waitPace()
		obj, err := c.publicOnce(path)
		if err == nil {
			return obj, nil
		}
		var busy *busyError
		if !errors.As(err, &busy) {
			return nil, err
		}
		if attempt >= publicRetries {
			return nil, fmt.Errorf("deezer: %s stayed busy after %d retries: %w", path, publicRetries, err)
		}
		wait := c.backoff * (1 << attempt)
		c.holdBack(wait)
	}
}

func (c *client) waitPace() {
	if c.pace <= 0 {
		return
	}
	c.slotMu.Lock()
	now := time.Now()
	slot := c.nextSlot
	if slot.Before(now) {
		slot = now
	}
	c.nextSlot = slot.Add(c.pace)
	c.slotMu.Unlock()

	if d := time.Until(slot); d > 0 {
		c.sleep(d)
	}
}

func (c *client) holdBack(wait time.Duration) {
	if wait <= 0 {
		return
	}
	c.slotMu.Lock()
	until := time.Now().Add(wait)
	if until.After(c.nextSlot) {
		c.nextSlot = until
	}
	c.slotMu.Unlock()
}

func (c *client) publicOnce(path string) (rawObj, error) {
	u := c.publicURL + path
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("deezer: public %s: %w", path, err)
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusTooManyRequests {
		return nil, &busyError{code: http.StatusTooManyRequests}
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, errMissing
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("deezer: public %s read: %w", path, err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("deezer: public %s HTTP %d", path, res.StatusCode)
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("deezer: public %s invalid json: %w", path, err)
	}
	obj := asObj(raw)
	if obj == nil {
		return nil, fmt.Errorf("deezer: public %s unexpected response", path)
	}
	if errObj := asObj(obj["error"]); errObj != nil {
		code, _ := wireInt(errObj, "code")
		switch code {
		case quotaErrorCode, serviceBusyCode:
			return nil, &busyError{code: code}
		case noDataCode:
			return nil, errMissing
		}
		msg := wireStr(errObj, "message")
		if msg == "" {
			msg = fmt.Sprintf("error code %d", code)
		}
		return nil, fmt.Errorf("deezer: public %s: %s", path, msg)
	}
	return obj, nil
}

// ensureSecret returns the 16-byte master stream secret, extracting it once from
// the web player bundle and falling back to fallbackSecret on failure.
func (c *client) ensureSecret() [16]byte {
	c.secretMu.Lock()
	defer c.secretMu.Unlock()
	if c.hasKey {
		return c.secret
	}
	sec, _ := fetchMasterSecret(c.http, c.webPlayerURL)
	c.secret = sec
	c.hasKey = true
	return c.secret
}

// mediaURLRequest resolves a signed encrypted media URL from media.deezer.com/v1/get_url.
func (c *client) mediaStreamURL(licenseToken, trackToken, format string) (string, string, error) {
	payload := map[string]any{
		"license_token": licenseToken,
		"media": []map[string]any{
			{
				"type": "FULL",
				"formats": []map[string]any{
					{"cipher": "BF_CBC_STRIPE", "format": format},
				},
			},
		},
		"track_tokens": []string{trackToken},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.mediaURL, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", siteBase)
	req.Header.Set("Referer", siteBase+"/")

	res, err := c.http.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("deezer: media get_url: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return "", "", fmt.Errorf("deezer: media get_url read: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", "", fmt.Errorf("deezer: media get_url HTTP %d", res.StatusCode)
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return "", "", fmt.Errorf("deezer: media get_url json: %w", err)
	}
	root := asObj(raw)
	entries := asSlice(root["data"])
	if len(entries) == 0 {
		return "", "", nil
	}
	entry := asObj(entries[0])
	if errs := asSlice(entry["errors"]); len(errs) > 0 {
		return "", "", nil
	}
	mediaArr := asSlice(entry["media"])
	if len(mediaArr) == 0 {
		return "", "", nil
	}
	media0 := asObj(mediaArr[0])
	sources := asSlice(media0["sources"])
	if len(sources) == 0 {
		return "", "", nil
	}
	src0 := asObj(sources[0])
	u := wireStr(src0, "url")
	resolvedFmt := wireStr(media0, "format")
	if resolvedFmt == "" {
		resolvedFmt = format
	}
	return u, resolvedFmt, nil
}
