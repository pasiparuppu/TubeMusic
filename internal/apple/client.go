package apple

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

const (
	defaultAPIBase      = "https://amp-api.music.apple.com/v1"
	defaultActivityURL  = "https://universal-activity-service.itunes.apple.com/play"
	defaultPlaybackURL  = "https://play.music.apple.com/WebObjects/MZPlay.woa/wa/webPlayback"
	defaultLicenseURL   = "https://play.itunes.apple.com/WebObjects/MZPlay.woa/wa/acquireWebPlaybackLicense"
	defaultStorefront   = "us"
	maxAPIBody          = 32 << 20
	maxRetryAttempts    = 3
	retryBaseWait       = 400 * time.Millisecond
	retryAfterCap       = 5 * time.Second
	defaultListPageSize = 100
	searchPageSize      = 25
)

// apiError represents a non-2xx response from the Apple Music API.
type apiError struct {
	Status int
	Detail string
	Path   string
}

func (e *apiError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("apple: HTTP %d for %s: %s", e.Status, e.Path, e.Detail)
	}
	return fmt.Sprintf("apple: HTTP %d for %s", e.Status, e.Path)
}

func isNotFound(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// client speaks to amp-api.music.apple.com/v1 with Apple Music's public bearer
// JWT and the listener's Music-User-Token.
type client struct {
	http        *http.Client
	apiBase     string
	activityURL string
	playbackURL string
	licenseURL  string
	bearer      *bearerStore
	sleep       func(time.Duration)

	mu         sync.Mutex
	userToken  string
	storefront string
	rootGenre  string
}

func newClient(dir string) *client {
	hc := &http.Client{Timeout: 30 * time.Second}
	return &client{
		http:        hc,
		apiBase:     defaultAPIBase,
		activityURL: defaultActivityURL,
		playbackURL: defaultPlaybackURL,
		licenseURL:  defaultLicenseURL,
		bearer:      newBearerStore(dir, hc),
		sleep:       time.Sleep,
	}
}

func (c *client) setUserToken(tok string) {
	c.mu.Lock()
	c.userToken = tok
	if tok == "" {
		c.storefront = ""
	}
	c.mu.Unlock()
}

func (c *client) getUserToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.userToken
}

func (c *client) signedIn() bool {
	return c.getUserToken() != ""
}

func (c *client) setStorefront(sf string) {
	c.mu.Lock()
	c.storefront = sf
	c.mu.Unlock()
}

func (c *client) storefrontName() string {
	c.mu.Lock()
	sf := c.storefront
	c.mu.Unlock()
	if sf != "" {
		return sf
	}
	if c.signedIn() {
		if fetched, err := c.fetchStorefront(); err == nil && fetched != "" {
			c.setStorefront(fetched)
			return fetched
		}
	}
	return defaultStorefront
}

func (c *client) catalogPath(suffix string) string {
	return "/catalog/" + url.PathEscape(c.storefrontName()) + suffix
}

func (c *client) fetchStorefront() (string, error) {
	if !c.signedIn() {
		return "", music.ErrSignIn
	}
	var ans wireAnswer
	if err := c.get("/me/storefront", nil, &ans); err != nil {
		return "", err
	}
	if len(ans.Data) == 0 || ans.Data[0].ID == "" {
		return "", errors.New("apple: no storefront returned for account")
	}
	return ans.Data[0].ID, nil
}

// checkSubscription verifies that the signed-in account has an active Apple Music
// subscription. Returns (false, nil) only when Apple explicitly reports inactive.
func (c *client) checkSubscription() (bool, error) {
	var raw struct {
		Meta struct {
			Subscription *struct {
				Active *bool `json:"active"`
			} `json:"subscription"`
		} `json:"meta"`
	}
	if err := c.get("/me/account", url.Values{"meta": {"subscription"}}, &raw); err != nil {
		return true, err
	}
	if raw.Meta.Subscription != nil && raw.Meta.Subscription.Active != nil {
		return *raw.Meta.Subscription.Active, nil
	}
	return true, nil
}

func (c *client) fetchProfile() (name, imageURL string) {
	var ans wireAnswer
	if err := c.get("/me/social-profile", nil, &ans); err != nil || len(ans.Data) == 0 {
		return "Apple Music", ""
	}
	attrs := ans.Data[0].Attributes
	name = strings.TrimSpace(attrs.Name)
	if name == "" {
		name = "Apple Music"
	}
	return name, artworkTemplate(attrs.Artwork.URL)
}

func (c *client) get(path string, query url.Values, out any) error {
	return c.call(http.MethodGet, path, query, nil, out, maxRetryAttempts)
}

func (c *client) post(path string, query url.Values, body any, out any) error {
	return c.call(http.MethodPost, path, query, body, out, 1)
}

func (c *client) put(path string, query url.Values, body any) error {
	return c.call(http.MethodPut, path, query, body, nil, 1)
}

func (c *client) patch(path string, query url.Values, body any) error {
	return c.call(http.MethodPatch, path, query, body, nil, 1)
}

func (c *client) del(path string, query url.Values) error {
	return c.call(http.MethodDelete, path, query, nil, nil, 1)
}

func (c *client) idempotent(method, path string, query url.Values) error {
	return c.call(method, path, query, nil, nil, maxRetryAttempts)
}

func (c *client) call(method, path string, query url.Values, body any, out any, maxTries int) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}

	refreshed := false
	for attempt := 1; ; attempt++ {
		tok, err := c.bearer.get()
		if err != nil {
			return err
		}
		fullURL, err := c.buildURL(path, query)
		if err != nil {
			return err
		}

		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, fullURL, rd)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Origin", playerOrigin)
		req.Header.Set("Referer", playerPage)
		if ut := c.getUserToken(); ut != "" {
			req.Header.Set("Music-User-Token", ut)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.ContentLength = 0
		}

		res, err := c.http.Do(req)
		if err != nil {
			if attempt < maxTries {
				c.sleep(retryBackoff(attempt - 1))
				continue
			}
			return fmt.Errorf("apple: request %s %s: %w", method, path, err)
		}

		data, readErr := io.ReadAll(io.LimitReader(res.Body, maxAPIBody))
		res.Body.Close()
		if readErr != nil {
			if attempt < maxTries {
				c.sleep(retryBackoff(attempt - 1))
				continue
			}
			return fmt.Errorf("apple: reading %s %s: %w", method, path, readErr)
		}

		status := res.StatusCode
		if status >= 200 && status < 300 {
			if out == nil || len(bytes.TrimSpace(data)) == 0 {
				return nil
			}
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("apple: decoding %s %s: %w", method, path, err)
			}
			return nil
		}

		// On 401, drop the cached bearer token and retry once.
		if status == http.StatusUnauthorized && !refreshed {
			refreshed = true
			c.bearer.forget()
			continue
		}
		if status == http.StatusUnauthorized {
			return music.Fail(music.ErrSignIn, "Apple Music rejected the session; sign in again")
		}

		if (status == http.StatusTooManyRequests || status >= 500) && attempt < maxTries {
			wait := parseRetryAfter(res.Header.Get("Retry-After"))
			if wait <= 0 {
				wait = retryBackoff(attempt - 1)
			}
			c.sleep(wait)
			continue
		}

		return &apiError{
			Status: status,
			Detail: parseErrorDetail(data),
			Path:   path,
		}
	}
}

func (c *client) buildURL(path string, query url.Values) (string, error) {
	raw := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		p := strings.TrimPrefix(path, "/v1")
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		raw = strings.TrimRight(c.apiBase, "/") + p
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if len(query) > 0 {
		q := u.Query()
		for k, vs := range query {
			q[k] = vs
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func parseRetryAfter(hdr string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(hdr))
	if err != nil || secs <= 0 {
		return 0
	}
	d := time.Duration(secs) * time.Second
	if d > retryAfterCap {
		return retryAfterCap
	}
	return d
}

func retryBackoff(attempt int) time.Duration {
	return retryBaseWait * time.Duration(1<<attempt)
}

func parseErrorDetail(body []byte) string {
	var errResp struct {
		Errors []struct {
			Detail string `json:"detail"`
			Title  string `json:"title"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &errResp) == nil && len(errResp.Errors) > 0 {
		if errResp.Errors[0].Detail != "" {
			return errResp.Errors[0].Detail
		}
		return errResp.Errors[0].Title
	}
	return ""
}

// isMine reports whether id is a listener-scoped Apple Music library ID
// (i.* library song, l.* library album, r.* library artist, p.* library playlist).
func isMine(id string) bool {
	if len(id) < 2 || id[1] != '.' {
		return false
	}
	switch id[0] {
	case 'i', 'l', 'r', 'p':
		return true
	default:
		return false
	}
}

// mine resolves the listener's library ID for a catalog resource (songs/albums/playlists).
func (c *client) mine(kind, catalogID string) (string, error) {
	path := c.catalogPath("/" + kind + "/" + url.PathEscape(catalogID) + "/library")
	var ans wireAnswer
	if err := c.get(path, nil, &ans); err != nil {
		if isNotFound(err) {
			return "", nil
		}
		return "", err
	}
	if len(ans.Data) == 0 {
		return "", nil
	}
	return ans.Data[0].ID, nil
}

// catalogCopy resolves the catalog ID behind a library resource (songs/albums/artists).
func (c *client) catalogCopy(kind, libID string) (string, error) {
	path := "/me/library/" + kind + "/" + url.PathEscape(libID)
	q := url.Values{"include": {"catalog"}}
	if kind == "albums" {
		q = url.Values{
			"include":                {"catalog,tracks"},
			"include[library-songs]": {"catalog"},
			"include[songs]":         {"albums"},
		}
	}
	var ans wireAnswer
	if err := c.get(path, q, &ans); err != nil {
		if isNotFound(err) {
			return "", nil
		}
		return "", err
	}
	if len(ans.Data) == 0 {
		return "", nil
	}
	row := &ans.Data[0]
	if cat := row.catalogResource(); cat != nil && cat.ID != "" {
		return cat.ID, nil
	}
	if kind == "albums" {
		for i := range row.Relationships.Tracks.Data {
			if cat := row.Relationships.Tracks.Data[i].catalogResource(); cat != nil {
				if len(cat.Relationships.Albums.Data) > 0 && cat.Relationships.Albums.Data[0].ID != "" {
					return cat.Relationships.Albums.Data[0].ID, nil
				}
			}
		}
	}
	if row.Attributes.PlayParams != nil && row.Attributes.PlayParams.CatalogID != "" {
		return row.Attributes.PlayParams.CatalogID, nil
	}
	return "", nil
}

func utcOffsetString() string {
	_, offset := time.Now().Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	hours := offset / 3600
	mins := (offset % 3600) / 60
	return fmt.Sprintf("%s%02d:%02d", sign, hours, mins)
}
