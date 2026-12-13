package tidal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// Tidal takes an edit of a playlist only with the ETag of the playlist as it
// stands, and refuses one made against an older one with 412.

// playlistTag reads a playlist, with its ETag.
func (s *Source) playlistTag(playlistID string) (string, json.RawMessage, error) {
	res, data, err := s.do(call{url: s.v1 + "/playlists/" + esc(playlistID)})
	if err != nil {
		return "", nil, err
	}
	tag := res.Header.Get("ETag")
	if tag == "" {
		return "", nil, errors.New("tidal: the playlist came with no ETag")
	}
	return tag, data, nil
}

// edit makes a change to a playlist with its ETag, once more if the playlist
// changed in between.
func (s *Source) edit(playlistID string, change func(tag string, playlist json.RawMessage) error) error {
	if strings.HasPrefix(playlistID, mixID) {
		return music.ErrUnsupported
	}
	var err error
	for range 2 {
		var tag string
		var data json.RawMessage
		if tag, data, err = s.playlistTag(playlistID); err != nil {
			return err
		}
		err = change(tag, data)
		var ae *apiError
		if !errors.As(err, &ae) || ae.Status != http.StatusPreconditionFailed {
			return err
		}
	}
	return err
}

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	user, err := s.user()
	if err != nil {
		return nil, err
	}
	_, data, err := s.do(call{method: http.MethodPost, url: s.v1 + "/users/" + esc(user) + "/playlists",
		form: url.Values{"title": {name}, "description": {""}}})
	if err != nil {
		return nil, err
	}
	p, ok := playlistFrom(data, user)
	if !ok {
		return nil, fmt.Errorf("tidal: the new playlist came back unreadable")
	}
	p.Mine = true
	s.credit(&p)
	return &p, nil
}

func (s *Source) RenamePlaylist(playlistID, name string) error {
	return s.edit(playlistID, func(tag string, data json.RawMessage) error {
		var p struct {
			Description string `json:"description"`
		}
		json.Unmarshal(data, &p)
		_, _, err := s.do(call{method: http.MethodPost, url: s.v1 + "/playlists/" + esc(playlistID), etag: tag,
			form: url.Values{"title": {name}, "description": {p.Description}}})
		return err
	})
}

func (s *Source) DeletePlaylist(playlistID string) error {
	return s.edit(playlistID, func(tag string, _ json.RawMessage) error {
		_, _, err := s.do(call{method: http.MethodDelete, url: s.v1 + "/playlists/" + esc(playlistID), etag: tag})
		return err
	})
}

// addChunk is how many tracks one call adds.
const addChunk = 100

func (s *Source) AddToPlaylist(playlistID string, trackIDs []string) error {
	for chunk := range slices.Chunk(trackIDs, addChunk) {
		err := s.edit(playlistID, func(tag string, _ json.RawMessage) error {
			_, _, err := s.do(call{method: http.MethodPost, url: s.v1 + "/playlists/" + esc(playlistID) + "/items", etag: tag,
				form: url.Values{"trackIds": {strings.Join(chunk, ",")}, "onDupes": {"ADD"}, "onArtifactNotFound": {"SKIP"}}})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// rows are the IDs of a playlist's items in order, a video's as "", since
// Tidal edits them by where they are.
func (s *Source) rows(playlistID string) ([]string, error) {
	items, err := s.all(s.v1+"/playlists/"+esc(playlistID)+"/items", nil, 100)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(items))
	for i, raw := range items {
		if t, ok := trackOf(raw); ok {
			out[i] = t.ID
		}
	}
	return out, nil
}

func (s *Source) RemoveFromPlaylist(playlistID string, trackIDs []string) error {
	return s.edit(playlistID, func(tag string, _ json.RawMessage) error {
		rows, err := s.rows(playlistID)
		if err != nil {
			return err
		}
		var at []string
		for i, r := range rows {
			if r != "" && slices.Contains(trackIDs, r) {
				at = append(at, strconv.Itoa(i))
			}
		}
		if len(at) == 0 {
			return nil
		}
		_, _, err = s.do(call{method: http.MethodDelete, etag: tag,
			url: s.v1 + "/playlists/" + esc(playlistID) + "/items/" + strings.Join(at, ",")})
		return err
	})
}

// MovePlaylistTrack moves the track at from to to, counting only the tracks
// the playlist shows: a video between them counts in Tidal's place of each.
func (s *Source) MovePlaylistTrack(playlistID string, from, to int) error {
	return s.edit(playlistID, func(tag string, _ json.RawMessage) error {
		rows, err := s.rows(playlistID)
		if err != nil {
			return err
		}
		var shown []int
		for i, r := range rows {
			if r != "" {
				shown = append(shown, i)
			}
		}
		if from < 0 || to < 0 || from >= len(shown) || to >= len(shown) {
			return fmt.Errorf("tidal: no track at %d in the playlist", max(from, to))
		}
		if from == to {
			return nil
		}
		_, _, err = s.do(call{method: http.MethodPost, etag: tag,
			url:  s.v1 + "/playlists/" + esc(playlistID) + "/items/" + strconv.Itoa(shown[from]),
			form: url.Values{"toIndex": {strconv.Itoa(shown[to])}}})
		return err
	})
}
