package tidal

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"bitchord/internal/music"
)

// Tidal takes a change of a playlist's details only with the ETag of the
// playlist as it stands, and refuses one made against an older one with 412.
// Its rows it changes by their own IDs, through its newer API, since where a
// row is can't be told: a listing leaves out what isn't available in the
// listener's country, and lags behind an edit for a while.

// entry is a row of a playlist: the track it holds, "" for a video, and the
// row's own ID.
type entry struct {
	track string
	uuid  string
}

// errStale is Tidal not showing a change yet, or showing an older listing.
var errStale = errors.New("tidal: the playlist hasn't caught up")

// entriesOf reads the rows of a playlist's listing, a row to each item.
func entriesOf(items []json.RawMessage) []entry {
	out := make([]entry, len(items))
	for i, raw := range items {
		var row struct {
			ItemUUID string `json:"itemUuid"`
		}
		json.Unmarshal(raw, &row)
		body, _ := unwrap(raw)
		var item struct {
			ItemUUID string `json:"itemUuid"`
		}
		json.Unmarshal(body, &item)
		out[i].uuid = cmp.Or(item.ItemUUID, row.ItemUUID)
		if t, ok := trackOf(raw); ok {
			out[i].track = t.ID
		}
	}
	return out
}

// keepEntries keeps the rows of a playlist as the app shows them, for edits
// to tell which rows it means.
func (s *Source) keepEntries(playlistID string, rows []entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) > 50 {
		clear(s.entries)
	}
	if rows == nil {
		delete(s.entries, playlistID)
		return
	}
	s.entries[playlistID] = slices.Clone(rows)
}

func (s *Source) keptEntries(playlistID string) []entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.entries[playlistID])
}

// rows reads the rows of a playlist as Tidal lists them now.
func (s *Source) rows(playlistID string) ([]entry, error) {
	items, err := s.all(s.v1+"/playlists/"+esc(playlistID)+"/items", nil, 100, maxPages)
	if err != nil {
		return nil, err
	}
	return entriesOf(items), nil
}

// retry makes an edit, and again after a growing wait while Tidal hasn't
// caught up with the playlist: 412 for an ETag gone stale, 404 for a
// playlist just made, or a listing that doesn't show the change yet.
func (s *Source) retry(change func() error) error {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if err = change(); !stale(err) {
			return err
		}
		if attempt < 3 {
			time.Sleep(s.settle * time.Duration(attempt))
		}
	}
	return err
}

func stale(err error) bool {
	var ae *apiError
	return errors.Is(err, errStale) ||
		errors.As(err, &ae) && (ae.Status == http.StatusPreconditionFailed || ae.Status == http.StatusNotFound)
}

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

// edit makes a change to a playlist with its ETag.
func (s *Source) edit(playlistID string, change func(tag string, playlist json.RawMessage) error) error {
	if strings.HasPrefix(playlistID, mixID) {
		return music.ErrUnsupported
	}
	return s.retry(func() error {
		tag, data, err := s.playlistTag(playlistID)
		if err != nil {
			return err
		}
		return change(tag, data)
	})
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
	s.keepEntries(p.ID, []entry{})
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
	err := s.edit(playlistID, func(tag string, _ json.RawMessage) error {
		_, _, err := s.do(call{method: http.MethodDelete, url: s.v1 + "/playlists/" + esc(playlistID), etag: tag})
		return err
	})
	if err == nil {
		s.keepEntries(playlistID, nil)
	}
	return err
}

// addChunk is how many tracks one call adds.
const addChunk = 100

func (s *Source) AddToPlaylist(playlistID string, trackIDs []string) error {
	defer s.keepEntries(playlistID, nil) // the rows the app shows next are read again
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

// itemsURL is where the newer API changes a playlist's rows.
func (s *Source) itemsURL(playlistID string) string {
	return s.open + "/playlists/" + esc(playlistID) + "/relationships/items"
}

func rowRef(e entry) map[string]any {
	return map[string]any{"id": e.track, "type": "tracks", "meta": map[string]any{"itemId": e.uuid}}
}

// RemoveFromPlaylist takes every row of the tracks out of the playlist, by
// the rows' own IDs: those the app shows, or else those Tidal lists now.
func (s *Source) RemoveFromPlaylist(playlistID string, trackIDs []string) error {
	if strings.HasPrefix(playlistID, mixID) {
		return music.ErrUnsupported
	}
	return s.retry(func() error {
		rows := s.keptEntries(playlistID)
		if rows == nil {
			var err error
			if rows, err = s.rows(playlistID); err != nil {
				return err
			}
		}
		var refs []map[string]any
		gone := map[string]bool{}
		for _, r := range rows {
			if r.track != "" && r.uuid != "" && slices.Contains(trackIDs, r.track) {
				refs = append(refs, rowRef(r))
				gone[r.uuid] = true
			}
		}
		if len(refs) == 0 {
			// The listing the app shows may be newer than what's kept.
			s.keepEntries(playlistID, nil)
			return errStale
		}
		if _, _, err := s.do(call{method: http.MethodDelete, url: s.itemsURL(playlistID), json: map[string]any{"data": refs}}); err != nil {
			return err
		}
		rows = slices.DeleteFunc(rows, func(r entry) bool { return gone[r.uuid] })
		s.keepEntries(playlistID, rows)
		return nil
	})
}

// MovePlaylistTrack moves the track the app shows at from to to. The row
// goes before the row that will follow it, by their own IDs, so that a row
// the app doesn't show keeps its neighbors; then the order is read back, and
// the move made again if Tidal dropped it.
func (s *Source) MovePlaylistTrack(playlistID string, from, to int) error {
	if strings.HasPrefix(playlistID, mixID) {
		return music.ErrUnsupported
	}
	rows := s.keptEntries(playlistID)
	if rows == nil {
		var err error
		if rows, err = s.rows(playlistID); err != nil {
			return err
		}
	}
	var listed []int
	for i, r := range rows {
		if r.track != "" {
			listed = append(listed, i)
		}
	}
	if from < 0 || to < 0 || from >= len(listed) || to >= len(listed) {
		return fmt.Errorf("tidal: no track at %d in the playlist", max(from, to))
	}
	if from == to {
		return nil
	}
	moved := rows[listed[from]]
	after := slices.Delete(slices.Clone(listed), from, from+1)
	before := len(rows) // the end
	if to < len(after) {
		before = after[to]
	} else if len(after) > 0 {
		before = after[len(after)-1] + 1
	}
	next := ""
	if before < len(rows) {
		next = rows[before].uuid
	}
	if moved.uuid == "" || before < len(rows) && next == "" {
		return errors.New("tidal: the playlist's rows came without their IDs")
	}
	body := map[string]any{"data": []map[string]any{rowRef(moved)}}
	if next != "" {
		body["meta"] = map[string]any{"positionBefore": next}
	}
	return s.retry(func() error {
		if _, _, err := s.do(call{method: http.MethodPatch, url: s.itemsURL(playlistID), json: body}); err != nil {
			return err
		}
		for read := 0; read < 4; read++ {
			if read > 0 {
				time.Sleep(s.settle)
			}
			now, err := s.rows(playlistID)
			if err != nil {
				return err
			}
			if placed(now, moved.uuid, next) {
				s.keepEntries(playlistID, now)
				return nil
			}
		}
		return errStale
	})
}

// placed says the row uuid is right before the row next, or last if next is "".
func placed(rows []entry, uuid, next string) bool {
	i := slices.IndexFunc(rows, func(r entry) bool { return r.uuid == uuid })
	if i < 0 {
		return false
	}
	if next == "" {
		return i == len(rows)-1
	}
	return i+1 < len(rows) && rows[i+1].uuid == next
}
