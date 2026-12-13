package plex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// Signing in is plex.tv's PIN flow: the app asks for a PIN, the listener
// approves it on plex.tv in their browser, and the PIN then hands over the
// account's token. The token finds the account's servers.

func (s *Source) createPin() (*pin, error) {
	var p pin
	q := url.Values{"strong": {"true"}}
	if err := s.send(http.MethodPost, s.tv, "", "/api/v2/pins", q, &p); err != nil {
		return nil, err
	}
	if p.ID == 0 || p.Code == "" {
		return nil, fmt.Errorf("plex: plex.tv gave no PIN")
	}
	return &p, nil
}

// approveURL is the page where the listener approves the PIN.
func (s *Source) approveURL(p *pin) string {
	return s.auth + "#?clientID=" + url.QueryEscape(s.clientID()) +
		"&code=" + url.QueryEscape(p.Code) +
		"&context%5Bdevice%5D%5Bproduct%5D=" + url.QueryEscape(product)
}

// waitPin polls the PIN until the listener approved it, and answers the
// account's token.
func (s *Source) waitPin(p *pin) (string, error) {
	deadline := time.Now().Add(s.pollFor)
	for time.Now().Before(deadline) {
		time.Sleep(s.pollEvery)
		var got pin
		err := s.send(http.MethodGet, s.tv, "", fmt.Sprintf("/api/v2/pins/%d", p.ID), url.Values{"code": {p.Code}}, &got)
		if notFound(err) {
			break // expired
		}
		if err != nil {
			continue
		}
		if got.AuthToken != "" {
			return got.AuthToken, nil
		}
	}
	return "", music.Fail(music.ErrSignIn, "The Plex sign-in timed out")
}

// user answers the plex.tv account of the token.
func (s *Source) user(token string) (*music.Account, error) {
	var u user
	if err := s.send(http.MethodGet, s.tv, token, "/api/v2/user", nil, &u); err != nil {
		return nil, err
	}
	acc := &music.Account{ID: fmt.Sprint(u.ID), Name: u.Title, ImageURL: u.Thumb}
	if acc.Name == "" {
		acc.Name = u.Username
	}
	return acc, nil
}

// resources lists the media servers the account can use, its own first.
func (s *Source) resources(token string) ([]resource, error) {
	var all []resource
	q := url.Values{"includeHttps": {"1"}, "includeRelay": {"1"}}
	if err := s.send(http.MethodGet, s.tv, token, "/api/v2/resources", q, &all); err != nil {
		return nil, err
	}
	var out []resource
	for _, r := range all {
		if slices.Contains(strings.Split(r.Provides, ","), "server") {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b resource) int {
		switch {
		case a.Owned == b.Owned:
			return 0
		case a.Owned:
			return -1
		}
		return 1
	})
	return out, nil
}

// rank orders a server's connections: on this network before across the
// internet, and the relay always last; within those, secure before plain and
// IPv4 before IPv6. A plain one is tried only on this network, since the
// request carries the token.
func rank(c connection) (int, bool) {
	secure := strings.HasPrefix(c.URI, "https://")
	if !secure && (!c.Local || c.Relay) {
		return 0, false
	}
	r := 0
	switch {
	case c.Relay:
		r = 20
	case !c.Local:
		r = 10
	}
	if !secure {
		r += 2
	}
	if c.IPv6 {
		r++
	}
	return r, true
}

// reach probes a server's connections at once and answers the best that
// answered, with the server's machine identifier.
func (s *Source) reach(token string, conns []connection) (string, string, error) {
	type answer struct {
		rank          int
		base, machine string
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.probeFor)
	defer cancel()
	var mu sync.Mutex
	var best *answer
	var wg sync.WaitGroup
	for _, c := range conns {
		r, ok := rank(c)
		if !ok {
			continue
		}
		base := strings.TrimRight(c.URI, "/")
		wg.Add(1)
		go func() {
			defer wg.Done()
			machine, err := s.identify(ctx, base, token)
			if err != nil {
				return
			}
			mu.Lock()
			if best == nil || r < best.rank {
				best = &answer{r, base, machine}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if best == nil {
		return "", "", music.Fail(music.ErrUnavailable, "Couldn't reach the Plex server")
	}
	return best.base, best.machine, nil
}

// identify asks a server who it is, which also says it answers.
func (s *Source) identify(ctx context.Context, base, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/identity", nil)
	if err != nil {
		return "", err
	}
	s.identity(req.Header, token)
	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", &httpError{resp.StatusCode, base + "/identity"}
	}
	var env envelope
	decodeJSON(resp, &env)
	return env.MediaContainer.MachineIdentifier, nil
}

// server answers the connection to the media server, finding it first if
// need be: at the address set, or else through plex.tv.
func (s *Source) server() (*conn, error) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	if st.Conn != nil && st.Conn.Section != "" {
		c := *st.Conn
		return &c, nil
	}
	c := st.Conn
	if c == nil {
		var err error
		if c, err = s.connect(st); err != nil {
			return nil, err
		}
	}
	if err := s.pickSection(c, st.Library); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.st.Conn = c
	s.mu.Unlock()
	s.save()
	out := *c
	return &out, nil
}

// connect finds the server.
func (s *Source) connect(st state) (*conn, error) {
	if st.ServerURL != "" {
		base := strings.TrimRight(strings.TrimSpace(st.ServerURL), "/")
		if !strings.Contains(base, "://") {
			base = "http://" + base
		}
		ctx, cancel := context.WithTimeout(context.Background(), s.probeFor)
		defer cancel()
		machine, err := s.identify(ctx, base, st.Token)
		var h *httpError
		if errors.As(err, &h) && h.status == http.StatusUnauthorized {
			return nil, music.ErrSignIn
		}
		if err != nil {
			return nil, music.Fail(music.ErrUnavailable, "Couldn't reach the Plex server")
		}
		return &conn{Base: base, Token: st.Token, Machine: machine}, nil
	}
	if st.Token == "" {
		return nil, music.ErrSignIn
	}
	servers, err := s.resources(st.Token)
	if err != nil {
		return nil, err
	}
	known := make([]serverInfo, len(servers))
	for i, r := range servers {
		known[i] = serverInfo{ID: r.ClientIdentifier, Name: r.Name}
	}
	s.mu.Lock()
	s.st.Servers = known
	s.mu.Unlock()
	if len(servers) == 0 {
		return nil, music.Fail(music.ErrSetup, "No Plex server found on your account")
	}
	// The one chosen, or else each in turn, the listener's own first.
	if st.Server != "" {
		for _, r := range servers {
			if r.ClientIdentifier == st.Server {
				servers = []resource{r}
				break
			}
		}
	}
	err = music.Fail(music.ErrUnavailable, "Couldn't reach the Plex server")
	for _, r := range servers {
		token := r.AccessToken
		if token == "" {
			token = st.Token
		}
		base, machine, e := s.reach(token, r.Connections)
		if e != nil {
			continue
		}
		if machine == "" {
			machine = r.ClientIdentifier
		}
		return &conn{Base: base, Token: token, Machine: machine, Found: true}, nil
	}
	return nil, err
}

// pickSection lists the server's music libraries and takes the one set, or
// else the first.
func (s *Source) pickSection(c *conn, want string) error {
	var env envelope
	if err := s.send(http.MethodGet, c.Base, c.Token, "/library/sections", nil, &env); err != nil {
		return err
	}
	var secs []section
	for _, d := range env.MediaContainer.Directory {
		if d.Type == "artist" {
			secs = append(secs, section{Key: d.Key, Title: d.Title})
		}
	}
	s.mu.Lock()
	s.st.Sections = secs
	s.mu.Unlock()
	if len(secs) == 0 {
		return music.Fail(music.ErrSetup, "No music library on the Plex server")
	}
	c.Section = secs[0].Key
	for _, sec := range secs {
		if sec.Key == want {
			c.Section = sec.Key
		}
	}
	return nil
}

// dropConn forgets the connection, for the next request to find the server
// again.
func (s *Source) dropConn() {
	s.mu.Lock()
	s.st.Conn = nil
	s.mu.Unlock()
}
