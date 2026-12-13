package soundcloud

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	apiBase   = "https://api-v2.soundcloud.com"
	siteBase  = "https://soundcloud.com"
	graphBase = "https://graph.soundcloud.com/graphql"

	// clientIDFor is how long a client_id read off the site is used before
	// it's read again. SoundCloud changes it every few weeks; one refused is
	// read again at once.
	clientIDFor = 3 * 24 * time.Hour

	// renewAhead is how long before it lapses the listener's token is renewed.
	renewAhead = 5 * time.Minute

	// tries is how many times a GET is made that SoundCloud's servers fail.
	tries = 3

	// slowDownMost is the longest a 429 is waited out, once.
	slowDownMost = 10 * time.Second

	// maxBody is the most an answer of the API may take.
	maxBody = 16 << 20
)

// ErrHTTP is an answer of a status other than 2xx.
type ErrHTTP struct {
	Status int
	Body   string
}

func (e *ErrHTTP) Error() string { return fmt.Sprintf("soundcloud: HTTP %d", e.Status) }

func statusOf(err error) int {
	var h *ErrHTTP
	if errors.As(err, &h) {
		return h.Status
	}
	return 0
}

// errBlocked is SoundCloud's bot check turning a request away outright,
// with nothing to solve.
var errBlocked = errors.New("SoundCloud's bot check turned this computer away. Try again later.")

// client talks to api-v2 as SoundCloud's web player does: with the player's
// public client_id, the browser's cookies, and the listener's token once
// they sign in.
type client struct {
	http  *http.Client
	api   string // where api-v2 is
	site  string // soundcloud.com, which names the client_id and renews tokens
	graph string // where the GraphQL of comments' likes is
	dir   string

	// changed is told when the session's cookies change, to keep them.
	changed func()
	// challenge shows the bot check's captcha at a URL for the listener to
	// solve, and answers the cookies of soundcloud.com it leaves.
	challenge func(captcha string) (string, error)
	// sleep waits, between tries.
	sleep func(time.Duration)

	mu       sync.Mutex
	clientID string
	readAt   time.Time
	cookies  string // the session's, as a Cookie header
	token    string // its oauth_token

	renewing    sync.Mutex
	challenging sync.Mutex
}

func newClient(dir string) *client {
	return &client{http: &http.Client{Timeout: 30 * time.Second}, api: apiBase, site: siteBase, graph: graphBase,
		dir: dir, sleep: time.Sleep}
}

// setSession signs requests in with the cookies of a soundcloud.com session;
// empty signs out, keeping what the bot check left.
func (c *client) setSession(cookies string) {
	c.mu.Lock()
	cookies = strings.TrimSpace(cookies)
	if cookies == "" {
		if dd := cookieValue(c.cookies, "datadome"); dd != "" {
			cookies = "datadome=" + dd
		}
	}
	c.cookies = cookies
	c.token = cookieValue(cookies, "oauth_token")
	c.mu.Unlock()
}

// session is the cookies of the session, as a Cookie header.
func (c *client) session() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cookies
}

func (c *client) signedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token != ""
}

func (c *client) datadome() string { return cookieValue(c.session(), "datadome") }

// cookieValue is the value of cookie name in a Cookie header.
func cookieValue(header, name string) string {
	for _, pair := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && k == name {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// setCookies puts what Set-Cookie lines say into a Cookie header.
func setCookies(header string, lines []string) string {
	var names []string
	jar := map[string]string{}
	for _, pair := range strings.Split(header, ";") {
		if k, v, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && k != "" {
			if _, had := jar[k]; !had {
				names = append(names, k)
			}
			jar[k] = v
		}
	}
	for _, line := range lines {
		first, attrs, _ := strings.Cut(line, ";")
		k, v, ok := strings.Cut(strings.TrimSpace(first), "=")
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"`)
		if !ok || k == "" {
			continue
		}
		attrs = strings.ToLower(strings.ReplaceAll(attrs, " ", ""))
		gone := v == "" || strings.Contains(attrs, "max-age=0") || strings.Contains(attrs, "max-age=-")
		if _, had := jar[k]; !had && !gone {
			names = append(names, k)
		}
		if gone {
			delete(jar, k)
		} else {
			jar[k] = v
		}
	}
	var out []string
	for _, k := range names {
		if v, ok := jar[k]; ok {
			out = append(out, k+"="+v)
			delete(jar, k)
		}
	}
	return strings.Join(out, "; ")
}

// absorb keeps the cookies an answer sets: in Set-Cookie, and in
// X-Set-Cookie, where the bot check renews its own on nearly every answer.
func (c *client) absorb(h http.Header) {
	lines := append(h.Values("Set-Cookie"), h.Values("X-Set-Cookie")...)
	if len(lines) == 0 {
		return
	}
	c.mu.Lock()
	jar := setCookies(c.cookies, lines)
	changed := jar != c.cookies
	c.cookies = jar
	c.token = cookieValue(jar, "oauth_token")
	c.mu.Unlock()
	if changed && c.changed != nil {
		c.changed()
	}
}

// The client_id

type keptID struct {
	ID     string    `json:"id"`
	ReadAt time.Time `json:"readAt"`
}

func (c *client) idPath() string { return filepath.Join(c.dir, "client.json") }

// id is the client_id to call with: the one in use, the one kept on disk
// while it's fresh, or one read off the site. fresh skips the first two, for
// one SoundCloud just refused.
func (c *client) id(fresh bool) (string, error) {
	c.mu.Lock()
	id, at := c.clientID, c.readAt
	c.mu.Unlock()
	if !fresh && id != "" && time.Since(at) < clientIDFor {
		return id, nil
	}
	if !fresh && id == "" {
		if data, err := os.ReadFile(c.idPath()); err == nil {
			var k keptID
			if json.Unmarshal(data, &k) == nil && validID(k.ID) && time.Since(k.ReadAt) < clientIDFor {
				c.mu.Lock()
				c.clientID, c.readAt = k.ID, k.ReadAt
				c.mu.Unlock()
				return k.ID, nil
			}
		}
	}
	id, err := c.readID()
	if err != nil {
		return "", err
	}
	now := time.Now()
	c.mu.Lock()
	c.clientID, c.readAt = id, now
	c.mu.Unlock()
	if data, err := json.Marshal(keptID{id, now}); err == nil {
		writeFile(c.idPath(), data)
	}
	return id, nil
}

// idAge is how long ago the client_id in use was read off the site: one
// just read isn't read again for a refusal, which may be of something else.
func (c *client) idAge() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.readAt)
}

var (
	scriptPattern   = regexp.MustCompile(`<script[^>]+src="([^"]+\.js)"`)
	clientIDPattern = regexp.MustCompile(`client_id\s*[:=]\s*"([A-Za-z0-9]{32})"`)
)

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9') {
			return false
		}
	}
	return true
}

// readID reads the client_id out of the script bundles soundcloud.com's page
// loads. It has always been in one of the last, so they're read from the end.
func (c *client) readID() (string, error) {
	page, err := c.fetchText(c.site + "/")
	if err != nil {
		return "", fmt.Errorf("soundcloud: reading the site: %w", err)
	}
	base, _ := url.Parse(c.site + "/")
	var scripts []string
	for _, m := range scriptPattern.FindAllStringSubmatch(page, -1) {
		u, err := base.Parse(m[1])
		if err == nil {
			scripts = append(scripts, u.String())
		}
	}
	for i := len(scripts) - 1; i >= 0; i-- {
		js, err := c.fetchText(scripts[i])
		if err != nil {
			continue
		}
		if m := clientIDPattern.FindStringSubmatch(js); m != nil {
			return m[1], nil
		}
	}
	return "", errors.New("soundcloud: no client_id on the site")
}

// fetchText gets what's at u, the site or a playlist of media, with nothing of
// the session.
func (c *client) fetchText(u string) (string, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", &ErrHTTP{Status: res.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	return string(b), err
}

// Calls

// get calls api-v2 at path, a path or a whole URL such as a next_href, and
// decodes what it answers into out.
func (c *client) get(path string, query url.Values, out any) error {
	return c.call("GET", path, query, nil, out)
}

// answer is what a request got back.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// call makes a call as the web player would: it waits out a 429 once, tries
// a GET again that the servers failed, renews the listener's token if it's
// refused, reads the client_id again if that is, and puts the bot check's
// captcha before the listener once. body is JSON, or url.Values for a form.
func (c *client) call(method, path string, query url.Values, body any, out any) error {
	var payload []byte
	form := false
	switch b := body.(type) {
	case nil:
	case url.Values:
		payload, form = []byte(b.Encode()), true
	default:
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	c.renewIfDue()
	renewed, reread, slowed, challenged := false, false, false, false
	for try := 1; ; try++ {
		id, err := c.id(false)
		if err != nil {
			return err
		}
		c.mu.Lock()
		token, cookies := c.token, c.cookies
		c.mu.Unlock()
		dd := cookieValue(cookies, "datadome")
		a, err := c.do(method, path, query, payload, form, id, token, cookies)
		if err != nil {
			if method == "GET" && try < tries {
				c.sleep(time.Duration(try) * 400 * time.Millisecond)
				continue
			}
			return err
		}
		botCheck := a.status == http.StatusForbidden &&
			(a.header.Get("X-Datadome") != "" || bytes.Contains(a.body, []byte("captcha-delivery")))
		if !botCheck {
			// A challenge's cookie is of the check it starts: kept, it would
			// undo one another call passed meanwhile.
			c.absorb(a.header)
		}
		switch s := a.status; {
		case s >= 200 && s <= 299:
			if out == nil || len(bytes.TrimSpace(a.body)) == 0 {
				return nil
			}
			return json.Unmarshal(a.body, out)
		case botCheck:
			var page struct {
				URL string `json:"url"`
			}
			json.Unmarshal(a.body, &page)
			if blocks(a.header.Get("X-Dd-B"), page.URL) {
				return errBlocked
			}
			if !challenged && page.URL != "" {
				challenged = true
				if c.pass(page.URL, dd) {
					continue
				}
			}
			return music.Fail(music.ErrSignIn, "SoundCloud wants to check you're not a robot. Try again to solve its check.")
		case s == http.StatusUnauthorized:
			if token != "" && !renewed {
				renewed = true
				if c.renew(token) {
					continue
				}
			}
			if !reread && (token == "" || renewed) && c.idAge() > time.Minute {
				reread = true
				if fresh, err := c.id(true); err == nil && fresh != id {
					continue
				}
			}
			if token != "" {
				return music.Fail(music.ErrSignIn, "Your SoundCloud session has ended. Sign in again.")
			}
		case s == http.StatusTooManyRequests && !slowed:
			slowed = true
			wait := 2 * time.Second
			if n, err := strconv.Atoi(strings.TrimSpace(a.header.Get("Retry-After"))); err == nil && n >= 0 {
				wait = time.Duration(n) * time.Second
			}
			c.sleep(min(wait, slowDownMost))
			continue
		case s >= 500 && method == "GET" && try < tries:
			c.sleep(time.Duration(try) * 400 * time.Millisecond)
			continue
		}
		return &ErrHTTP{Status: a.status, Body: string(a.body)}
	}
}

// blocks says whether the bot check turned a request away for good rather
// than asking for a captcha: by the low byte of X-DD-B, 2, or by its page,
// whose t is bv.
func blocks(ddb, page string) bool {
	if n, err := strconv.Atoi(strings.TrimSpace(ddb)); err == nil && n&0xff == 2 {
		return true
	}
	if u, err := url.Parse(page); err == nil && page != "" {
		return u.Query().Get("t") == "bv"
	}
	return false
}

// pass puts the bot check's captcha before the listener, and keeps the
// cookie solving it leaves. refused is the cookie the challenged request
// went with: if another has passed the check since, there's nothing to do.
// It reports whether to try again.
func (c *client) pass(captcha, refused string) bool {
	c.challenging.Lock()
	defer c.challenging.Unlock()
	if c.datadome() != refused {
		return true
	}
	if c.challenge == nil {
		return false
	}
	cookies, err := c.challenge(captcha)
	if err != nil {
		return false
	}
	dd := cookieValue(cookies, "datadome")
	if dd == "" || dd == refused {
		return false
	}
	c.mu.Lock()
	c.cookies = setCookies(c.cookies, []string{"datadome=" + dd})
	c.mu.Unlock()
	if c.changed != nil {
		c.changed()
	}
	return true
}

func (c *client) do(method, path string, query url.Values, payload []byte, form bool, id, token, cookies string) (*answer, error) {
	u, err := c.url(path, query, id)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return nil, err
	}
	c.browserHeaders(req, cookies)
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.1")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	switch {
	case form:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	case payload != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "OAuth "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, err
	}
	return &answer{res.StatusCode, res.Header, data}, nil
}

// browserHeaders makes req look like the web player's own, with the session's
// cookies, and the bot check's cookie once more where its script puts it.
func (c *client) browserHeaders(req *http.Request, cookies string) {
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", siteBase)
	req.Header.Set("Referer", siteBase+"/")
	if cookies != "" {
		req.Header.Set("Cookie", cookies)
	}
	if dd := cookieValue(cookies, "datadome"); dd != "" {
		req.Header.Set("X-Datadome-Clientid", dd)
	}
}

// url is path on api-v2, or a whole URL of SoundCloud's, with query and the
// client_id. Any other is refused, since the session goes with it.
func (c *client) url(path string, query url.Values, id string) (string, error) {
	raw := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		raw = c.api + "/" + strings.TrimPrefix(path, "/")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if !c.ours(u) {
		return "", fmt.Errorf("soundcloud: won't send the session to %s", u.Hostname())
	}
	q := u.Query()
	for k, vs := range query {
		q[k] = vs
	}
	q.Set("client_id", id)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ours says whether u is SoundCloud's, over https: soundcloud.com or
// sndcdn.com, or one below them. The hosts the client was given are too.
func (c *client) ours(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	for _, base := range []string{c.api, c.site, c.graph} {
		if b, err := url.Parse(base); err == nil && b.Host == u.Host && b.Scheme == u.Scheme {
			return true
		}
	}
	if u.Scheme != "https" {
		return false
	}
	for _, d := range []string{"soundcloud.com", "sndcdn.com"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// The listener's token

// expiry is when a token lapses, by the exp of a JWT; zero for a token of
// the older kind, which carries none.
func expiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(data, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

// renewIfDue renews the token when it's about to lapse. One that fails
// leaves the token as it is: it may still be good, and once it isn't, the
// 401 it meets tries again.
func (c *client) renewIfDue() {
	c.mu.Lock()
	token, cookies := c.token, c.cookies
	c.mu.Unlock()
	if token == "" || cookieValue(cookies, "oauth_refresh_token") == "" {
		return
	}
	if at := expiry(token); !at.IsZero() && time.Until(at) < renewAhead {
		c.renew(token)
	}
}

// renew asks soundcloud.com for a new token, as the web player does with
// the refresh cookie of its session, and reports whether there's one other
// than before.
func (c *client) renew(before string) bool {
	c.renewing.Lock()
	defer c.renewing.Unlock()
	c.mu.Lock()
	token, cookies := c.token, c.cookies
	c.mu.Unlock()
	if token != before {
		return token != "" // renewed while this waited
	}
	if cookieValue(cookies, "oauth_refresh_token") == "" {
		return false
	}
	for _, u := range []string{c.site + "/n/api/refresh-token", c.api + "/-/refresh-token"} {
		req, err := http.NewRequest("POST", u, nil)
		if err != nil {
			continue
		}
		c.browserHeaders(req, c.session())
		res, err := c.http.Do(req)
		if err != nil {
			continue
		}
		res.Body.Close()
		c.absorb(res.Header)
		c.mu.Lock()
		after := c.token
		c.mu.Unlock()
		if res.StatusCode >= 200 && res.StatusCode <= 299 && after != "" && after != before {
			return true
		}
	}
	return false
}

// writeFile writes data to path for the listener alone, whole or not at all.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
