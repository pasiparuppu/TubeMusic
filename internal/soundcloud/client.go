package soundcloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	apiBase  = "https://api-v2.soundcloud.com"
	siteBase = "https://soundcloud.com"

	// userAgent is a browser's: api-v2 answers what looks like its web
	// player, and turns other clients away.
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"

	// clientIDFor is how long a client_id read off the site is used before
	// it's read again. SoundCloud changes it every few weeks; one refused is
	// read again at once.
	clientIDFor = 3 * 24 * time.Hour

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

// client talks to api-v2 as SoundCloud's web player does: with the player's
// public client_id, and the listener's token once they sign in.
type client struct {
	http *http.Client
	api  string // where api-v2 is
	site string // soundcloud.com, which names the client_id and renews tokens
	dir  string

	mu       sync.Mutex
	clientID string
	readAt   time.Time
	cookies  string // the session's, as a Cookie header
	token    string // its oauth_token
	// renewed is told when the token is renewed, to keep the new one.
	renewed func()
}

func newClient(dir string) *client {
	return &client{http: &http.Client{Timeout: 30 * time.Second}, api: apiBase, site: siteBase, dir: dir}
}

// setSession signs requests in with the cookies of a soundcloud.com session;
// empty signs out.
func (c *client) setSession(cookies string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cookies = strings.TrimSpace(cookies)
	c.token = cookieValue(c.cookies, "oauth_token")
}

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

// cookieValue is the value of cookie name in a Cookie header.
func cookieValue(header, name string) string {
	for _, pair := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && k == name {
			return strings.Trim(v, `"`)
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
			names = append(names, k)
			jar[k] = v
		}
	}
	for _, line := range lines {
		first, attrs, _ := strings.Cut(line, ";")
		k, v, ok := strings.Cut(strings.TrimSpace(first), "=")
		if !ok || k == "" {
			continue
		}
		gone := v == "" || strings.Contains(strings.ToLower(attrs), "max-age=0")
		if _, had := jar[k]; !had && !gone {
			names = append(names, k)
		}
		if gone {
			delete(jar, k)
		} else {
			jar[k] = strings.Trim(v, `"`)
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

func (c *client) fetchText(u string) (string, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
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

// idAge is how long ago the client_id in use was read off the site: one
// just read isn't read again for a refusal, which may be of something else.
func (c *client) idAge() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.readAt)
}

// get calls api-v2 at path, a path or a whole URL such as a next_href, and
// decodes what it answers into out.
func (c *client) get(path string, query url.Values, out any) error {
	return c.call("GET", path, query, nil, out)
}

// call makes a call, reading the client_id again if SoundCloud refuses the
// one it has, and renewing the listener's token if it refuses that.
func (c *client) call(method, path string, query url.Values, body any, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	id, err := c.id(false)
	if err != nil {
		return err
	}
	err = c.do(method, path, query, payload, id, out)
	if s := statusOf(err); (s == http.StatusUnauthorized || s == http.StatusForbidden) && c.idAge() > time.Minute {
		if fresh, ferr := c.id(true); ferr == nil && fresh != id {
			id = fresh
			err = c.do(method, path, query, payload, id, out)
		}
	}
	if statusOf(err) == http.StatusUnauthorized && c.signedIn() {
		if c.renew() {
			err = c.do(method, path, query, payload, id, out)
		}
		if statusOf(err) == http.StatusUnauthorized {
			return music.Fail(music.ErrSignIn, "Your SoundCloud session has ended. Sign in again.")
		}
	}
	return err
}

func (c *client) do(method, path string, query url.Values, payload []byte, id string, out any) error {
	u, err := c.url(path, query, id)
	if err != nil {
		return err
	}
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.1")
	req.Header.Set("Origin", siteBase)
	req.Header.Set("Referer", siteBase+"/")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.mu.Lock()
	token, cookies := c.token, c.cookies
	c.mu.Unlock()
	if token != "" {
		req.Header.Set("Authorization", "OAuth "+token)
		// The anti-bot check of api-v2 reads its own cookie.
		if dd := cookieValue(cookies, "datadome"); dd != "" {
			req.Header.Set("Cookie", "datadome="+dd)
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &ErrHTTP{Status: res.StatusCode, Body: string(data)}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// url is path on api-v2, or a whole URL on it, with query and the client_id.
func (c *client) url(path string, query url.Values, id string) (string, error) {
	raw := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		raw = c.api + "/" + strings.TrimPrefix(path, "/")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for k, vs := range query {
		q[k] = vs
	}
	q.Set("client_id", id)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// renew asks soundcloud.com for a new token, as the web player does with
// the refresh cookie of its session, and reports whether it got one.
func (c *client) renew() bool {
	c.mu.Lock()
	cookies, before := c.cookies, c.token
	c.mu.Unlock()
	if cookieValue(cookies, "oauth_refresh_token") == "" {
		return false
	}
	req, err := http.NewRequest("POST", c.site+"/n/api/refresh-token", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Origin", siteBase)
	req.Header.Set("Referer", siteBase+"/")
	req.Header.Set("Cookie", cookies)
	res, err := c.http.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return false
	}
	lines := append(res.Header.Values("Set-Cookie"), res.Header.Values("X-Set-Cookie")...)
	jar := setCookies(cookies, lines)
	c.mu.Lock()
	if c.token != before {
		c.mu.Unlock()
		return true // renewed while this waited, or signed out
	}
	c.cookies = jar
	c.token = cookieValue(jar, "oauth_token")
	ok := c.token != "" && c.token != before
	c.mu.Unlock()
	if ok && c.renewed != nil {
		c.renewed()
	}
	return ok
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
