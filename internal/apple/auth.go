// Package apple implements Apple Music as a streaming music.Source for TubeMusic.
//
// Encrypted catalog streams are decrypted strictly in memory through the system
// Widevine CDM via internal/widevine and served over a local loopback HTTP relay
// with Confidential: true so plaintext audio is never written to disk or exported.
package apple

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// SourceID is the stable TubeMusic source identifier for Apple Music.
	SourceID = "apple"

	// UserAgent matches Apple Music's Safari web player user agent.
	UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15"

	playerOrigin = "https://music.apple.com"
	playerPage   = "https://music.apple.com/"

	envUserToken       = "TUBEMUSIC_APPLE_MEDIA_USER_TOKEN"
	envLegacyUserToken = "SONORA_APPLE_MEDIA_USER_TOKEN"
	envBearer          = "TUBEMUSIC_APPLE_BEARER_TOKEN"
	envLegacyBearer    = "SONORA_APPLE_BEARER_TOKEN"

	mediaUserTokenCookie = "media-user-token"
	bearerFile           = "bearer.json"
	bearerMargin         = 7 * 24 * time.Hour
	maxScrapeBody        = 16 << 20
)

// WebSignInFunc opens a sign-in browser window at url and returns the Cookie
// header for cookiesOf once every cookie named in until is present.
type WebSignInFunc func(url, cookiesOf string, until []string) (string, error)

// parseUserToken extracts media-user-token from a full Cookie header, a
// "media-user-token=<val>" pair, or a bare token string.
func parseUserToken(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errors.New("apple: media-user-token is empty")
	}
	if strings.Contains(input, ";") {
		for _, pair := range strings.Split(input, ";") {
			name, val, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if !ok {
				continue
			}
			if strings.TrimSpace(name) == mediaUserTokenCookie {
				val = strings.TrimSpace(val)
				if val == "" {
					return "", errors.New("apple: media-user-token cookie is empty")
				}
				return val, nil
			}
		}
		return "", errors.New("apple: cookies contain no media-user-token")
	}
	if name, val, ok := strings.Cut(input, "="); ok && strings.TrimSpace(name) == mediaUserTokenCookie {
		val = strings.TrimSpace(val)
		if val == "" {
			return "", errors.New("apple: media-user-token is empty")
		}
		return val, nil
	}
	return input, nil
}

// envUserTokenValue returns an environment-provided user token if set.
func envUserTokenValue() string {
	for _, name := range []string{envUserToken, envLegacyUserToken} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			if tok, err := parseUserToken(v); err == nil {
				return tok
			}
		}
	}
	return ""
}

// envBearerValue returns an environment-provided developer bearer JWT if set.
func envBearerValue() string {
	for _, name := range []string{envBearer, envLegacyBearer} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

type keptBearer struct {
	Token string `json:"token"`
}

type bearerStore struct {
	dir     string
	pageURL string
	http    *http.Client

	mu    sync.Mutex
	token string
}

func newBearerStore(dir string, hc *http.Client) *bearerStore {
	return &bearerStore{
		dir:     dir,
		pageURL: playerPage,
		http:    hc,
	}
}

func (b *bearerStore) path() string {
	if b.dir == "" {
		return ""
	}
	return filepath.Join(b.dir, bearerFile)
}

// get returns a valid Apple Music web player bearer JWT, reading from env,
// memory cache, disk cache (if >7 days remain before exp), or scraping music.apple.com.
func (b *bearerStore) get() (string, error) {
	if tok := envBearerValue(); tok != "" {
		return tok, nil
	}
	b.mu.Lock()
	if b.token != "" {
		tok := b.token
		b.mu.Unlock()
		return tok, nil
	}
	b.mu.Unlock()

	if tok := b.readDisk(); tok != "" {
		b.mu.Lock()
		b.token = tok
		b.mu.Unlock()
		return tok, nil
	}

	tok, err := b.scrape()
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	b.token = tok
	b.mu.Unlock()
	b.writeDisk(tok)
	return tok, nil
}

// forget clears the cached bearer token from memory and disk so the next get scrapes a fresh one.
func (b *bearerStore) forget() {
	b.mu.Lock()
	b.token = ""
	b.mu.Unlock()
	if p := b.path(); p != "" {
		_ = os.Remove(p)
	}
}

func (b *bearerStore) readDisk() string {
	p := b.path()
	if p == "" {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var kept keptBearer
	if json.Unmarshal(data, &kept) != nil || kept.Token == "" {
		return ""
	}
	exp, ok := jwtExpiry(kept.Token)
	if !ok || time.Until(exp) <= bearerMargin {
		return ""
	}
	return kept.Token
}

func (b *bearerStore) writeDisk(token string) {
	p := b.path()
	if p == "" {
		return
	}
	if data, err := json.Marshal(keptBearer{Token: token}); err == nil {
		_ = writeFile(p, data)
	}
}

func (b *bearerStore) scrape() (string, error) {
	html, err := b.fetchText(b.pageURL)
	if err != nil {
		return "", fmt.Errorf("apple: cannot reach %s: %w", b.pageURL, err)
	}
	if tok := extractJWT(html); tok != "" {
		return tok, nil
	}
	bundlePath := extractBundle(html)
	if bundlePath == "" {
		return "", errors.New("apple: music.apple.com names no script bundle")
	}
	scriptURL := strings.TrimRight(b.pageURL, "/") + bundlePath
	script, err := b.fetchText(scriptURL)
	if err != nil {
		return "", fmt.Errorf("apple: cannot fetch web player script bundle: %w", err)
	}
	tok := extractJWT(script)
	if tok == "" {
		return "", errors.New("apple: script bundle carries no bearer token")
	}
	return tok, nil
}

func (b *bearerStore) fetchText(u string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := b.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxScrapeBody))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// extractBundle finds `/assets/index~<hash>.js` in the music.apple.com HTML.
func extractBundle(html string) string {
	const prefix = "/assets/index~"
	at := strings.Index(html, prefix)
	if at < 0 {
		return ""
	}
	rest := html[at:]
	end := strings.Index(rest, ".js")
	if end < 0 {
		return ""
	}
	path := rest[:end+len(".js")]
	if strings.Contains(path[len("/assets/"):], "/") {
		return ""
	}
	return path
}

// extractJWT returns the first JWT-like token (three dot-separated base64url
// segments starting with "eyJ" and at least 100 chars long) in body.
func extractJWT(body string) string {
	from := 0
	for from < len(body) {
		at := strings.Index(body[from:], "eyJ")
		if at < 0 {
			return ""
		}
		start := from + at
		end := start
		for end < len(body) {
			c := body[end]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
				end++
			} else {
				break
			}
		}
		tok := body[start:end]
		if len(tok) >= 100 && strings.Count(tok, ".") == 2 {
			return tok
		}
		from = start + 3
	}
	return ""
}

// jwtExpiry reads the exp claim from a JWT payload without logging or verifying signature.
func jwtExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}

// writeFile atomically writes data to path with 0600 permissions.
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
