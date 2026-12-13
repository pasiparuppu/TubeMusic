package plex

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"bitchord/internal/music"
)

// Playlists are the server's audio playlists, all the listener's own.
func (s *Source) Playlists() ([]music.Playlist, error) {
	c, items, err := s.items("/playlists", url.Values{"playlistType": {"audio"}})
	if err != nil {
		return nil, err
	}
	out := make([]music.Playlist, 0, len(items))
	for _, it := range items {
		out = append(out, c.playlist(it))
	}
	return out, nil
}

func (s *Source) Playlist(id string) (*music.Playlist, error) {
	c, it, err := s.metadataAt("/playlists/" + url.PathEscape(id))
	if err != nil {
		return nil, err
	}
	p := c.playlist(it)
	items, err := s.entries(id)
	if err != nil {
		return nil, err
	}
	p.Tracks = c.tracks(items)
	p.TrackCount = len(p.Tracks)
	return &p, nil
}

// metadataAt answers the item at path.
func (s *Source) metadataAt(path string) (*conn, item, error) {
	c, items, err := s.items(path, nil)
	if err != nil {
		if notFound(err) {
			err = music.ErrUnavailable
		}
		return nil, item{}, err
	}
	if len(items) == 0 {
		return nil, item{}, music.ErrUnavailable
	}
	return c, items[0], nil
}

// entries are a playlist's rows, which carry the playlistItemID that edits
// name them by.
func (s *Source) entries(id string) ([]item, error) {
	_, items, err := s.items("/playlists/"+url.PathEscape(id)+"/items", nil)
	return items, err
}

// uri names tracks of the server, as a playlist takes them.
func (c *conn) uri(ids []string) string {
	return "server://" + c.Machine + "/" + library + "/library/metadata/" + strings.Join(ids, ",")
}

// CreatePlaylist makes a playlist. Plex makes none empty, so it starts with
// a song of the library, taken out again at once.
func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	c, seed, err := s.listing(typeTrack, paged(url.Values{"sort": {"random"}}, 0, 1), "")
	if err != nil {
		return nil, err
	}
	if len(seed) == 0 {
		return nil, music.Fail(music.ErrUnavailable, "The library has no songs to start a playlist with")
	}
	q := url.Values{"type": {"audio"}, "title": {name}, "smart": {"0"}, "uri": {c.uri([]string{seed[0].RatingKey})}}
	var env envelope
	if _, err := s.pms(http.MethodPost, "/playlists", q, &env); err != nil {
		return nil, err
	}
	if len(env.MediaContainer.Metadata) == 0 {
		return nil, fmt.Errorf("plex: the server didn't say which playlist it made")
	}
	p := c.playlist(env.MediaContainer.Metadata[0])
	if _, err := s.pms(http.MethodDelete, "/playlists/"+url.PathEscape(p.ID)+"/items", nil, nil); err != nil {
		return nil, err
	}
	p.Name, p.TrackCount, p.Fixed = name, 0, false
	return &p, nil
}

func (s *Source) RenamePlaylist(id, name string) error {
	_, err := s.pms(http.MethodPut, "/playlists/"+url.PathEscape(id), url.Values{"title": {name}}, nil)
	return err
}

func (s *Source) DeletePlaylist(id string) error {
	_, err := s.pms(http.MethodDelete, "/playlists/"+url.PathEscape(id), nil, nil)
	return err
}

func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	if len(trackIDs) == 0 {
		return nil
	}
	c, err := s.server()
	if err != nil {
		return err
	}
	_, err = s.pms(http.MethodPut, "/playlists/"+url.PathEscape(id)+"/items", url.Values{"uri": {c.uri(trackIDs)}}, nil)
	return err
}

// RemoveFromPlaylist takes out each row of the tracks.
func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	items, err := s.entries(id)
	if err != nil {
		return err
	}
	for _, it := range items {
		if !slices.Contains(trackIDs, it.RatingKey) || it.PlaylistItemID == 0 {
			continue
		}
		path := fmt.Sprintf("/playlists/%s/items/%d", url.PathEscape(id), it.PlaylistItemID)
		if _, err := s.pms(http.MethodDelete, path, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// MovePlaylistTrack puts the row at from after the one that comes before
// index to once it's moved, or first.
func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	items, err := s.entries(id)
	if err != nil {
		return err
	}
	if from < 0 || from >= len(items) || to < 0 || to >= len(items) {
		return music.ErrUnavailable
	}
	if from == to {
		return nil
	}
	moved := items[from]
	rest := slices.Delete(slices.Clone(items), from, from+1)
	q := url.Values{}
	if to > 0 {
		q.Set("after", fmt.Sprint(rest[to-1].PlaylistItemID))
	}
	path := fmt.Sprintf("/playlists/%s/items/%d/move", url.PathEscape(id), moved.PlaylistItemID)
	_, err = s.pms(http.MethodPut, path, q, nil)
	return err
}
