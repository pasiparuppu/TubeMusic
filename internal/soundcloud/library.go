package soundcloud

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"bitchord/internal/music"
)

// The listener's library: their likes, their playlists and those they liked.
// api-v2 takes a playlist's tracks only as the whole list of their IDs, so an
// edit reads the list, changes it and writes it back.

// maxPages is how many pages a whole list is read to.
const maxPages = 10

func (s *Source) forgetLikes() {
	s.mu.Lock()
	s.liked, s.likedAt = nil, time.Time{}
	s.mu.Unlock()
}

func (s *Source) Liked(offset int) (*music.Page, error) {
	me, err := s.user()
	if err != nil {
		return nil, err
	}
	l, err := s.page("liked", "users/"+me+"/track_likes", listQuery(), offset)
	if err != nil {
		return nil, err
	}
	var tracks []music.Track
	for i := range l.Collection {
		if t, ok := toTrack(l.Collection[i].Track); ok {
			tracks = append(tracks, t)
		}
	}
	page := &music.Page{Tracks: tracks, More: s.more("liked", offset, len(tracks), l.NextHref)}
	s.mu.Lock()
	if s.liked != nil {
		for _, t := range tracks {
			s.liked[t.ID] = true
		}
	}
	s.mu.Unlock()
	return page, nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	if !s.c.signedIn() {
		return map[string]bool{}, nil
	}
	s.mu.Lock()
	stale := s.liked == nil || time.Since(s.likedAt) > 10*time.Minute
	s.mu.Unlock()
	if stale {
		var l struct {
			Collection []id `json:"collection"`
		}
		if err := s.c.get("me/track_likes/ids", url.Values{"limit": {"5000"}}, &l); err != nil {
			return nil, err
		}
		liked := map[string]bool{}
		for _, i := range l.Collection {
			liked[string(i)] = true
		}
		s.mu.Lock()
		s.liked, s.likedAt = liked, time.Now()
		s.mu.Unlock()
	}
	out := map[string]bool{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range ids {
		out[i] = s.liked[i]
	}
	return out, nil
}

// likeIn puts a like into one of the listener's lists of them, track_likes,
// playlist_likes or system_playlist_likes, or takes it out.
func (s *Source) likeIn(list, what string, on bool) error {
	me, err := s.user()
	if err != nil {
		return err
	}
	method := "PUT"
	if !on {
		method = "DELETE"
	}
	return s.c.call(method, "users/"+me+"/"+list+"/"+url.PathEscape(what), nil, nil, nil)
}

func (s *Source) Like(tid string, on bool) error {
	if !numeric(tid) {
		return music.ErrUnavailable
	}
	if err := s.likeIn("track_likes", tid, on); err != nil {
		return err
	}
	s.mu.Lock()
	if s.liked != nil {
		s.liked[tid] = on
	}
	s.mu.Unlock()
	return nil
}

// all reads every page of a list, up to maxPages.
func (s *Source) all(path string) ([]object, error) {
	var out []object
	query := listQuery("limit", "50")
	for range maxPages {
		var l listing
		if err := s.c.get(path, query, &l); err != nil {
			return nil, err
		}
		out = append(out, l.Collection...)
		if l.NextHref == "" || len(l.Collection) == 0 {
			break
		}
		path, query = l.NextHref, nil
	}
	return out, nil
}

// Playlists are the listener's own, then those they liked, SoundCloud's own
// mixes and stations among them.
func (s *Source) Playlists() ([]music.Playlist, error) {
	me, err := s.user()
	if err != nil {
		return nil, err
	}
	own, err := s.all("users/" + me + "/playlists_without_albums")
	if err != nil {
		return nil, err
	}
	var out []music.Playlist
	seen := map[string]bool{}
	for i := range own {
		p := toPlaylist(&own[i], me)
		p.Mine, p.Saved = true, false
		seen[p.ID] = true
		out = append(out, p)
	}
	library, err := s.all("me/library/all")
	if err != nil {
		return out, nil
	}
	for i := range library {
		r := &library[i]
		var p music.Playlist
		switch {
		case r.Type == "playlist-like" && r.Playlist != nil && !r.Playlist.IsAlbum:
			p = toPlaylist(r.Playlist, me)
		case r.Type == "system-playlist-like" && r.SystemPlaylist != nil:
			p = toPlaylist(r.SystemPlaylist, me)
		default:
			continue
		}
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		p.Saved = !p.Mine
		out = append(out, p)
	}
	return out, nil
}

// SavedAlbums are the albums the listener liked, or made, at once.
func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	if offset > 0 {
		return &music.AlbumList{}, nil
	}
	library, err := s.all("me/library/all")
	if err != nil {
		return nil, err
	}
	out := &music.AlbumList{}
	for i := range library {
		r := &library[i]
		if (r.Type == "playlist" || r.Type == "playlist-like") && r.Playlist != nil && r.Playlist.IsAlbum {
			a := toAlbum(r.Playlist)
			a.Saved = true
			out.Albums = append(out.Albums, a)
		}
	}
	return out, nil
}

func (s *Source) SaveAlbum(aid string, on bool) error {
	if !numeric(aid) {
		return music.ErrUnavailable
	}
	return s.likeIn("playlist_likes", aid, on)
}

func (s *Source) SavePlaylist(pid string, on bool) error {
	if strings.HasPrefix(pid, systemPrefix) {
		return s.likeIn("system_playlist_likes", pid, on)
	}
	if !numeric(pid) {
		return music.ErrUnavailable
	}
	return s.likeIn("playlist_likes", pid, on)
}

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	if _, err := s.user(); err != nil {
		return nil, err
	}
	body := map[string]any{"playlist": map[string]any{"title": name, "sharing": "private", "tracks": []int64{}}}
	var made object
	if err := s.c.call("POST", "playlists", nil, body, &made); err != nil {
		return nil, err
	}
	if made.ID == "" {
		return nil, errors.New("soundcloud: no playlist made")
	}
	p := toPlaylist(&made, s.myID())
	p.Mine = true
	if p.Name == "" {
		p.Name = name
	}
	return &p, nil
}

// own checks that pid is a playlist the listener can change.
func (s *Source) own(pid string) error {
	if _, err := s.user(); err != nil {
		return err
	}
	if !numeric(pid) {
		return music.ErrUnsupported
	}
	return nil
}

// trackIDs are the IDs of playlist pid's tracks, in order.
func (s *Source) trackIDs(pid string) ([]int64, error) {
	var set struct {
		Tracks []struct {
			ID int64 `json:"id"`
		} `json:"tracks"`
	}
	if err := s.c.get("playlists/"+pid, nil, &set); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(set.Tracks))
	for _, t := range set.Tracks {
		if t.ID == 0 {
			// Written back without it, the track would be lost.
			return nil, fmt.Errorf("soundcloud: playlist %s lists a track without its ID", pid)
		}
		ids = append(ids, t.ID)
	}
	return ids, nil
}

// write sets fields of playlist pid; its tracks, unless fields has them, are
// written back as they were, as the web player does.
func (s *Source) write(pid string, fields map[string]any) error {
	if _, ok := fields["tracks"]; !ok {
		ids, err := s.trackIDs(pid)
		if err != nil {
			return err
		}
		fields["tracks"] = ids
	}
	return s.c.call("PUT", "playlists/"+pid, nil, map[string]any{"playlist": fields}, nil)
}

func (s *Source) RenamePlaylist(pid, name string) error {
	if err := s.own(pid); err != nil {
		return err
	}
	return s.write(pid, map[string]any{"title": name})
}

func (s *Source) DeletePlaylist(pid string) error {
	if err := s.own(pid); err != nil {
		return err
	}
	return s.c.call("DELETE", "playlists/"+pid, nil, nil, nil)
}

// edit changes the tracks of playlist pid.
func (s *Source) edit(pid string, change func([]int64) ([]int64, error)) error {
	if err := s.own(pid); err != nil {
		return err
	}
	ids, err := s.trackIDs(pid)
	if err != nil {
		return err
	}
	if ids, err = change(ids); err != nil {
		return err
	}
	return s.write(pid, map[string]any{"tracks": ids})
}

func parseIDs(ids []string) ([]int64, error) {
	out := make([]int64, 0, len(ids))
	for _, i := range ids {
		n, err := strconv.ParseInt(i, 10, 64)
		if err != nil {
			return nil, music.ErrUnsupported
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Source) AddToPlaylist(pid string, trackIDs []string) error {
	added, err := parseIDs(trackIDs)
	if err != nil {
		return err
	}
	return s.edit(pid, func(ids []int64) ([]int64, error) { return append(ids, added...), nil })
}

func (s *Source) RemoveFromPlaylist(pid string, trackIDs []string) error {
	gone, err := parseIDs(trackIDs)
	if err != nil {
		return err
	}
	return s.edit(pid, func(ids []int64) ([]int64, error) {
		return slices.DeleteFunc(ids, func(i int64) bool { return slices.Contains(gone, i) }), nil
	})
}

func (s *Source) MovePlaylistTrack(pid string, from, to int) error {
	return s.edit(pid, func(ids []int64) ([]int64, error) {
		if from < 0 || from >= len(ids) || to < 0 || to >= len(ids) {
			return nil, errors.New("soundcloud: no such place in the playlist")
		}
		t := ids[from]
		ids = slices.Delete(ids, from, from+1)
		return slices.Insert(ids, to, t), nil
	})
}
