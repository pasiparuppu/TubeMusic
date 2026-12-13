package jellyfin

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"bitchord/internal/music"
)

func (s *Source) Playlists() ([]music.Playlist, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	q := sorted(kind("Playlist"), "SortName", "Ascending")
	q.Set("MediaTypes", "Audio")
	list, err := c.items(q)
	if err != nil {
		return nil, err
	}
	out := make([]music.Playlist, len(list.Items))
	var wg sync.WaitGroup
	slots := make(chan struct{}, rightsAtOnce)
	for i, it := range list.Items {
		out[i] = c.playlist(it)
		wg.Add(1)
		go func(p *music.Playlist) {
			defer wg.Done()
			slots <- struct{}{}
			c.rights(p)
			<-slots
		}(&out[i])
	}
	wg.Wait()
	return out, nil
}

// rightsAtOnce is how many playlists' rights are asked for at once.
const rightsAtOnce = 8

// rights says whose the playlist is: the listener's own, or shared with
// them to edit, which they may change, or someone else's, open to all,
// which they may only play. A server older than 10.9, which knows no
// sharing, answers neither, and lists only the listener's own.
func (c *conn) rights(p *music.Playlist) {
	id := url.PathEscape(p.ID)
	var info struct {
		Shares []struct{ UserID string }
	}
	infoErr := c.do("GET", "/Playlists/"+id, nil, nil, &info)
	var perm struct{ CanEdit bool }
	permErr := c.do("GET", "/Playlists/"+id+"/Users/"+url.PathEscape(c.userID), nil, nil, &perm)
	if errors.Is(infoErr, errNotFound) && errors.Is(permErr, errNotFound) {
		return
	}
	shared := false
	for _, sh := range info.Shares {
		shared = shared || strings.EqualFold(sh.UserID, c.userID)
	}
	editable := permErr == nil && perm.CanEdit
	p.Mine = editable
	p.Saved = !editable
	if !editable || shared {
		p.Owner = ""
	}
}

func (s *Source) Playlist(id string) (*music.Playlist, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	it, err := c.item(id)
	if err != nil {
		return nil, err
	}
	entries, _, err := c.entries(id)
	if err != nil {
		return nil, err
	}
	p := c.playlist(*it)
	c.rights(&p)
	p.Tracks = c.tracks(entries)
	p.TrackCount = len(p.Tracks)
	return &p, nil
}

// entries are the songs of a playlist in its order, each with its entry's
// own ID, which removing and moving it name, and where each is among all
// the playlist holds, songs or not.
func (c *conn) entries(id string) ([]item, []int, error) {
	q := c.user()
	q.Set("Fields", fields)
	var list itemList
	if err := c.do("GET", "/Playlists/"+url.PathEscape(id)+"/Items", q, nil, &list); err != nil {
		return nil, nil, err
	}
	var out []item
	var at []int
	for i, it := range list.Items {
		if it.Type == "" || it.Type == "Audio" {
			out = append(out, it)
			at = append(at, i)
		}
	}
	return out, at, nil
}

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	var created struct{ ID string }
	body := map[string]any{"Name": name, "UserId": c.userID, "MediaType": "Audio", "Ids": []string{}}
	if err := c.do("POST", "/Playlists", nil, body, &created); err != nil {
		return nil, err
	}
	if created.ID == "" {
		return nil, errors.New("the server made no playlist")
	}
	return &music.Playlist{ID: created.ID, Name: name, Mine: true, Owner: c.userName, URL: c.page(created.ID)}, nil
}

// RenamePlaylist renames it, by the route servers have had since 10.9.
func (s *Source) RenamePlaylist(id, name string) error {
	c, err := s.conn()
	if err != nil {
		return err
	}
	return c.do("POST", "/Playlists/"+url.PathEscape(id), nil, map[string]string{"Name": name}, nil)
}

func (s *Source) DeletePlaylist(id string) error {
	c, err := s.conn()
	if err != nil {
		return err
	}
	return c.do("DELETE", "/Items/"+url.PathEscape(id), nil, nil, nil)
}

func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	if len(trackIDs) == 0 {
		return nil
	}
	c, err := s.conn()
	if err != nil {
		return err
	}
	q := c.user()
	q.Set("ids", strings.Join(trackIDs, ","))
	return c.do("POST", "/Playlists/"+url.PathEscape(id)+"/Items", q, nil, nil)
}

// RemoveFromPlaylist takes the tracks out by their entries: every entry of
// each, if the playlist has one more than once.
func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	c, err := s.conn()
	if err != nil {
		return err
	}
	entries, _, err := c.entries(id)
	if err != nil {
		return err
	}
	gone := map[string]bool{}
	for _, t := range trackIDs {
		gone[t] = true
	}
	var ids []string
	for _, e := range entries {
		if gone[e.ID] && e.PlaylistItemID != "" {
			ids = append(ids, e.PlaylistItemID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return c.do("DELETE", "/Playlists/"+url.PathEscape(id)+"/Items", url.Values{"entryIds": {strings.Join(ids, ",")}}, nil, nil)
}

// MovePlaylistTrack moves an entry to where it ends up, as Jellyfin's move
// takes it.
func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	c, err := s.conn()
	if err != nil {
		return err
	}
	entries, at, err := c.entries(id)
	if err != nil {
		return err
	}
	if from < 0 || from >= len(entries) || to < 0 || to >= len(entries) {
		return errors.New("the playlist changed")
	}
	entry := entries[from].PlaylistItemID
	if entry == "" {
		return errors.New("the server names no entry to move")
	}
	return c.do("POST", "/Playlists/"+url.PathEscape(id)+"/Items/"+url.PathEscape(entry)+"/Move/"+strconv.Itoa(at[to]), nil, nil, nil)
}
