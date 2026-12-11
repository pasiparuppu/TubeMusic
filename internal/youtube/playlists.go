package youtube

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"bitchord/internal/music"
)

// The listener's playlists, made and changed through the calls YouTube
// Music's own web app makes: playlist/create and playlist/delete, and
// browse/edit_playlist, whose actions add, take out, move and rename. A
// song is taken out or moved by its entry's own ID in the playlist, its
// setVideoId, which a playlist's page gives each row: Playlist remembers
// them, in order.

// entry is a row of a playlist: the song, and the row's own ID.
type entry struct{ video, set string }

// bare is a playlist's ID as edits take it, without the VL of its page.
func bare(id string) string { return strings.TrimPrefix(id, "VL") }

// entries reads the rows of a playlist's page, in order, as
// playlistItemData has them.
func entries(root node) []entry {
	var out []entry
	for _, d := range root.collect("playlistItemData") {
		v, s := d.get("videoId").str(), d.get("playlistSetVideoId").str()
		if v != "" && s != "" {
			out = append(out, entry{v, s})
		}
	}
	return out
}

// rememberEntries keeps the rows of playlist id, as its page last listed
// them.
func (s *Source) rememberEntries(id string, rows []entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[string][]entry{}
	}
	s.entries[bare(id)] = rows
}

// rowsOf are the rows of playlist id, its page read for them when they
// aren't known.
func (s *Source) rowsOf(id string) ([]entry, error) {
	s.mu.Lock()
	rows, ok := s.entries[bare(id)]
	s.mu.Unlock()
	if ok {
		return rows, nil
	}
	if _, err := s.Playlist(id); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[bare(id)], nil
}

// forget drops what's remembered of playlist id's rows, which an edit
// changed in ways only its page tells.
func (s *Source) forget(id string) {
	s.mu.Lock()
	delete(s.entries, bare(id))
	s.mu.Unlock()
}

// edit applies actions to playlist id.
func (s *Source) edit(id string, actions ...map[string]any) error {
	if err := s.needSignIn(); err != nil {
		return err
	}
	root, err := s.client.post(request{endpoint: "browse/edit_playlist", body: map[string]any{
		"playlistId": bare(id),
		"actions":    actions,
	}})
	if err != nil {
		return err
	}
	return refused(root, "YouTube didn't change the playlist")
}

// refused is the error of an answer YouTube says didn't go through.
func refused(root node, msg string) error {
	if root.get("error").ok() {
		return errors.New(msg)
	}
	if st := root.get("status").str(); st != "" && st != "STATUS_SUCCEEDED" {
		return fmt.Errorf("%s (%s)", msg, st)
	}
	return nil
}

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	if err := s.needSignIn(); err != nil {
		return nil, err
	}
	root, err := s.client.post(request{endpoint: "playlist/create", body: map[string]any{
		"title":         name,
		"description":   "",
		"privacyStatus": "PRIVATE",
	}})
	if err != nil {
		return nil, err
	}
	id := root.get("playlistId").str()
	if id == "" {
		return nil, errors.New("YouTube didn't make the playlist")
	}
	s.rememberEntries(id, nil)
	return &music.Playlist{ID: id, Name: name, Mine: true, URL: playlistURL(id)}, nil
}

func (s *Source) RenamePlaylist(id, name string) error {
	return s.edit(id, map[string]any{"action": "ACTION_SET_PLAYLIST_NAME", "playlistName": name})
}

func (s *Source) DeletePlaylist(id string) error {
	if err := s.needSignIn(); err != nil {
		return err
	}
	root, err := s.client.post(request{endpoint: "playlist/delete", body: map[string]any{"playlistId": bare(id)}})
	if err != nil {
		return err
	}
	if err := refused(root, "YouTube didn't delete the playlist"); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	var actions []map[string]any
	for _, v := range trackIDs {
		actions = append(actions, map[string]any{
			"action":       "ACTION_ADD_VIDEO",
			"addedVideoId": v,
			// A song already there isn't added again.
			"dedupeOption": "DEDUPE_OPTION_SKIP",
		})
	}
	if len(actions) == 0 {
		return nil
	}
	if err := s.edit(id, actions...); err != nil {
		return err
	}
	// The new rows' IDs come with the page, read again when next needed.
	s.forget(id)
	return nil
}

func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	rows, err := s.rowsOf(id)
	if err != nil {
		return err
	}
	var actions []map[string]any
	for _, r := range rows {
		if slices.Contains(trackIDs, r.video) {
			actions = append(actions, map[string]any{
				"action":         "ACTION_REMOVE_VIDEO",
				"setVideoId":     r.set,
				"removedVideoId": r.video,
			})
		}
	}
	if len(actions) == 0 {
		return errors.New("the song isn't in the playlist")
	}
	if err := s.edit(id, actions...); err != nil {
		return err
	}
	s.rememberEntries(id, slices.DeleteFunc(slices.Clone(rows), func(r entry) bool { return slices.Contains(trackIDs, r.video) }))
	return nil
}

func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	rows, err := s.rowsOf(id)
	if err != nil {
		return err
	}
	if from < 0 || from >= len(rows) || to < 0 || to >= len(rows) {
		return errors.New("no such song in the playlist")
	}
	if from == to {
		return nil
	}
	moved := rows[from]
	after := slices.Insert(slices.Delete(slices.Clone(rows), from, from+1), to, moved)
	action := map[string]any{"action": "ACTION_MOVE_VIDEO_BEFORE", "setVideoId": moved.set}
	// Before the row that will follow it; at the end, before none.
	if to+1 < len(after) {
		action["movedSetVideoIdSuccessor"] = after[to+1].set
	}
	if err := s.edit(id, action); err != nil {
		return err
	}
	s.rememberEntries(id, after)
	return nil
}

func (s *Source) SavePlaylist(id string, on bool) error {
	if err := s.needSignIn(); err != nil {
		return err
	}
	endpoint := "like/like"
	if !on {
		endpoint = "like/removelike"
	}
	root, err := s.client.post(request{endpoint: endpoint, body: map[string]any{"target": map[string]any{"playlistId": bare(id)}}})
	if err != nil {
		return err
	}
	return refused(root, "YouTube didn't save the playlist")
}

// ownedBy tells whether a playlist of the library is the listener's own:
// its card credits them by name, as YouTube credits a playlist's maker.
func ownedBy(p music.Playlist, name string) bool {
	if name == "" {
		return false
	}
	for _, part := range strings.Split(p.Description, " • ") {
		if strings.TrimSpace(part) == name {
			return true
		}
	}
	return false
}
