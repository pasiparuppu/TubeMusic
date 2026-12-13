package tidal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bitchord/internal/music"
)

const (
	apiV1   = "https://api.tidal.com/v1"
	apiV2   = "https://api.tidal.com/v2"
	openAPI = "https://openapi.tidal.com/v2"
	authAPI = "https://auth.tidal.com/v1/oauth2"
)

// The OAuth client of Tidal's TV and car apps, the only kind Tidal opens its
// device sign-in to. Every token here is issued to it, and it plays what Tidal
// serves that client for the listener's plan.
const (
	deviceClientID     = "fX2JxdmntZWK0ixT"
	deviceClientSecret = "1Nn9AfDAjxrgJFJbKNWLeAyKGVGmINuXPPLHVXAvxAg="
)

const (
	scope       = "r_usr w_usr w_sub"
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	// linkHost is where a device is approved, when Tidal names no page.
	linkHost = "link.tidal.com"
	// refreshMargin renews a token this long before it runs out.
	refreshMargin = 5 * time.Minute
	// clientVersion is the version of Tidal's web player the calls say they
	// come from, without which the v2 home feed answers nothing.
	clientVersion = "2025.7.16"
)

// tokenTrouble are the subStatuses of a 401 that blame the token, rather
// than what was asked for.
var tokenTrouble = map[int]bool{6004: true, 11001: true, 11002: true, 11003: true}

// refusals are the OAuth errors that mean the sign-in is gone.
var refusals = map[string]bool{"invalid_grant": true, "invalid_client": true, "unauthorized_client": true}

// session is a sign-in, as kept on disk.
type session struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	Expires      int64  `json:"expires"` // seconds since 1970
	UserID       string `json:"userId"`
	Country      string `json:"country"`
}

// apiError is Tidal refusing a call, with what it said.
type apiError struct {
	Status  int
	Sub     int
	Message string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return "tidal: " + e.Message
	}
	return fmt.Sprintf("tidal: HTTP %d", e.Status)
}

// oauthError is what the auth server says of a refused request.
type oauthError struct {
	Error       string `json:"error"`
	Description string `json:"error_description"`
	SubStatus   int    `json:"sub_status"`
}

// tokenAnswer is a token, after a device approval or a refresh.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	UserID       id     `json:"user_id"`
	User         struct {
		UserID      id     `json:"userId"`
		CountryCode string `json:"countryCode"`
	} `json:"user"`
}

// oauth posts form to an endpoint of the auth server, reading a success into
// out and a refusal into the oauthError.
func (s *Source) oauth(endpoint string, form url.Values, out any) (int, oauthError, error) {
	var oe oauthError
	res, err := s.http.PostForm(s.auth+endpoint, form)
	if err != nil {
		return 0, oe, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, oe, err
	}
	if res.StatusCode/100 == 2 {
		return res.StatusCode, oe, json.Unmarshal(data, out)
	}
	json.Unmarshal(data, &oe)
	return res.StatusCode, oe, nil
}

// token answers an access token that works, renewing it when it's about to
// run out or Tidal turned down rejected.
func (s *Source) token(rejected string) (token, country string, err error) {
	s.renew.Lock()
	defer s.renew.Unlock()
	s.mu.Lock()
	sess := s.sess
	s.mu.Unlock()
	if sess == nil {
		return "", "", music.ErrSignIn
	}
	if sess.AccessToken != rejected && time.Now().Add(refreshMargin).Unix() < sess.Expires {
		return sess.AccessToken, sess.Country, nil
	}
	fresh, err := s.refresh(sess)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	current := s.sess == sess
	if current {
		s.sess = fresh
	}
	s.mu.Unlock()
	if !current {
		return "", "", music.ErrSignIn
	}
	s.save()
	return fresh.AccessToken, fresh.Country, nil
}

// refresh swaps the refresh token for a new access token. A refusal signs out.
func (s *Source) refresh(old *session) (*session, error) {
	var tok tokenAnswer
	status, oe, err := s.oauth("/token", url.Values{
		"client_id":     {deviceClientID},
		"client_secret": {deviceClientSecret},
		"refresh_token": {old.RefreshToken},
		"grant_type":    {"refresh_token"},
		"scope":         {scope},
	}, &tok)
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		if refusals[oe.Error] {
			s.mu.Lock()
			if s.sess == old {
				s.sess = nil
			}
			s.mu.Unlock()
			s.save()
			return nil, music.Fail(music.ErrSignIn, "Tidal ended the session. Sign in again.")
		}
		return nil, fmt.Errorf("tidal: couldn't renew the session: HTTP %d %s", status, oe.Error)
	}
	fresh := *old
	fresh.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		fresh.RefreshToken = tok.RefreshToken
	}
	fresh.Expires = time.Now().Unix() + tok.ExpiresIn
	return &fresh, nil
}

// call is a request to Tidal's API.
type call struct {
	method string
	url    string
	query  url.Values
	form   url.Values
	json   any    // a JSON:API body, which the openapi takes
	etag   string // sent as If-None-Match, which edits of a playlist need
}

// do sends c, signed in as the listener in their country, once more with a
// renewed token if Tidal turns the token down, and answers the body.
func (s *Source) do(c call) (*http.Response, []byte, error) {
	if c.method == "" {
		c.method = http.MethodGet
	}
	if s.countryChecked.CompareAndSwap(false, true) {
		s.checkCountry()
	}
	rejected, slowed := "", false
	for {
		token, country, err := s.token(rejected)
		if err != nil {
			return nil, nil, err
		}
		q := url.Values{}
		for k, v := range c.query {
			q[k] = v
		}
		if country != "" {
			q.Set("countryCode", country)
		}
		var body io.Reader
		if c.form != nil {
			body = strings.NewReader(c.form.Encode())
		} else if c.json != nil {
			data, err := json.Marshal(c.json)
			if err != nil {
				return nil, nil, err
			}
			body = bytes.NewReader(data)
		}
		req, err := http.NewRequest(c.method, c.url+"?"+q.Encode(), body)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("x-tidal-client-version", clientVersion)
		if c.form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else if c.json != nil {
			req.Header.Set("Content-Type", "application/vnd.api+json")
		}
		if c.etag != "" {
			req.Header.Set("If-None-Match", c.etag)
		}
		res, err := s.http.Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if res.StatusCode/100 == 2 {
			return res, data, nil
		}
		var e struct {
			SubStatus   int    `json:"subStatus"`
			UserMessage string `json:"userMessage"`
			Errors      []struct {
				Detail string `json:"detail"`
			} `json:"errors"` // the openapi's
		}
		json.Unmarshal(data, &e)
		if e.UserMessage == "" && len(e.Errors) > 0 {
			e.UserMessage = e.Errors[0].Detail
		}
		if res.StatusCode == http.StatusTooManyRequests && !slowed {
			slowed = true
			wait, _ := strconv.Atoi(res.Header.Get("Retry-After"))
			time.Sleep(time.Duration(min(max(wait, 1), 5)) * time.Second)
			continue
		}
		if res.StatusCode == http.StatusUnauthorized && (e.SubStatus == 0 || tokenTrouble[e.SubStatus]) {
			if rejected == "" {
				rejected = token
				continue
			}
			return nil, nil, music.Fail(music.ErrSignIn, "Tidal didn't take the sign-in")
		}
		return nil, nil, &apiError{Status: res.StatusCode, Sub: e.SubStatus, Message: e.UserMessage}
	}
}

// get reads what Tidal answers at u into out.
func (s *Source) get(u string, q url.Values, out any) error {
	_, data, err := s.do(call{url: u, query: q})
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("tidal: unreadable answer: %w", err)
	}
	return nil
}

// list is a page of what Tidal lists.
type list struct {
	Items []json.RawMessage `json:"items"`
	Total int               `json:"totalNumberOfItems"`
}

// page reads limit items of a list from offset.
func (s *Source) page(u string, q url.Values, offset, limit int) (list, error) {
	asked := url.Values{}
	for k, v := range q {
		asked[k] = v
	}
	asked.Set("limit", strconv.Itoa(limit))
	asked.Set("offset", strconv.Itoa(offset))
	var l list
	err := s.get(u, asked, &l)
	return l, err
}

// maxPages is how many pages a whole list follows.
const maxPages = 200

// all reads a whole list, a page of limit at a time, up to pages of them. It
// goes on until the list's total: Tidal may answer a page short, leaving out
// what isn't available in the listener's country, with more after it.
func (s *Source) all(u string, q url.Values, limit, pages int) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for p := 0; p < pages; p++ {
		l, err := s.page(u, q, p*limit, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, l.Items...)
		if l.Total > 0 && (p+1)*limit >= l.Total || l.Total <= 0 && len(l.Items) == 0 {
			break
		}
	}
	return out, nil
}

// checkCountry reads the country of a session kept from before, which is
// where the listener is now and decides what the catalog holds.
func (s *Source) checkCountry() {
	var cur struct {
		CountryCode string `json:"countryCode"`
	}
	if s.get(s.v1+"/sessions", nil, &cur) != nil || cur.CountryCode == "" {
		return
	}
	s.mu.Lock()
	if s.sess != nil && s.sess.Country != cur.CountryCode {
		moved := *s.sess
		moved.Country = cur.CountryCode
		s.sess = &moved
	}
	s.mu.Unlock()
}

func esc(s string) string { return url.PathEscape(s) }
