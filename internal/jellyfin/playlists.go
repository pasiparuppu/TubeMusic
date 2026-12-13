package jellyfin

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

func (s *Source) Playlists() ([]music.Playlist, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	list, err := c.items(sorted(kind("Playlist"), "SortName", "Ascending"))
	if err != nil {
		return nil, err
	}
	out := make([]music.Playlist, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, c.playlist(it))
	}
	return out, nil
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
