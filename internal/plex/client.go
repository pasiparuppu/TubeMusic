package plex

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"bitchord/internal/music"
)

const (
	product = "TubeMusic"
	version = "1.0"
	// library is Plex's name for the library that ratings and plays go to.
	library = "com.plexapp.plugins.library"
)

// httpError is a status the server answered with other than success.
type httpError struct {
	status int
	url    string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("plex: %s answered %d", e.url, e.status)
}

// identity sets the headers that say who's asking, which plex.tv lists the
// app by and a media server wants on every request.
func (s *Source) identity(h http.Header, token string) {
	device, _ := os.Hostname()
	if device == "" {
		device = product
	}
	h.Set("Accept", "application/json")
	h.Set("X-Plex-Client-Identifier", s.clientID())
	h.Set("X-Plex-Product", product)
	h.Set("X-Plex-Version", version)
	h.Set("X-Plex-Platform", runtime.GOOS)
	h.Set("X-Plex-Device", product)
	h.Set("X-Plex-Device-Name", device)
	if token != "" {
		h.Set("X-Plex-Token", token)
	}
}

// send asks base+path, where path may carry its query already, and reads
// the JSON answer into out, if out isn't nil. An answer of 401 is ErrSignIn.
func (s *Source) send(method, base, token, path string, query url.Values, out any) error {
	resp, err := s.open(method, base, token, path, query, "application/json", s.http)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

// open asks base+path and answers the response, which succeeded.
func (s *Source) open(method, base, token, path string, query url.Values, accept string, client *http.Client) (*http.Response, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil {
		return nil, err
	}
	if len(query) > 0 {
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += query.Encode()
	}
	req, err := http.NewRequest(method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	s.identity(req.Header, token)
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, music.ErrSignIn
		}
		return nil, &httpError{resp.StatusCode, u.Scheme + "://" + u.Host + u.Path}
	}
	return resp, nil
}

// notFound reports whether the server said there's no such thing.
func notFound(err error) bool {
	var h *httpError
	return errors.As(err, &h) && h.status == http.StatusNotFound
}

// pms asks the media server, connecting first if need be. A server found
// through plex.tv that stops answering is looked for again, once, as it may
// have moved.
func (s *Source) pms(method, path string, query url.Values, out any) (*conn, error) {
	c, err := s.server()
	if err != nil {
		return nil, err
	}
	err = s.send(method, c.Base, c.Token, path, query, out)
	var h *httpError
	if err != nil && c.Found && !errors.As(err, &h) && !errors.Is(err, music.ErrSignIn) {
		s.dropConn()
		if c, err = s.server(); err != nil {
			return nil, err
		}
		err = s.send(method, c.Base, c.Token, path, query, out)
	}
	return c, err
}

// items asks the server for a listing and answers its items.
func (s *Source) items(path string, query url.Values) (*conn, []item, error) {
	var env envelope
	c, err := s.pms(http.MethodGet, path, query, &env)
	if err != nil {
		return nil, nil, err
	}
	return c, env.MediaContainer.Metadata, nil
}

// paged is a query for size items from start.
func paged(q url.Values, start, size int) url.Values {
	if q == nil {
		q = url.Values{}
	}
	q.Set("X-Plex-Container-Start", fmt.Sprint(start))
	q.Set("X-Plex-Container-Size", fmt.Sprint(size))
	return q
}

// defaultHTTP is the client of ordinary requests; a stream is the player's.
func defaultHTTP() *http.Client { return &http.Client{Timeout: 30 * time.Second} }
