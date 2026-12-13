package deezer

import (
	"errors"
	"slices"
	"strings"
	"time"

	"bitchord/internal/music"
)

const (
	libraryPageSize = 2000
	likedPageSize   = 100
	albumsPageSize  = 100
	cacheTTL        = 10 * time.Minute
)

func (s *Source) forgetCaches() {
	s.mu.Lock()
	s.liked, s.likedAt = nil, time.Time{}
	s.savedAlbums, s.savedAlbumsAt = nil, time.Time{}
	s.followedArtists, s.followedArtistsAt = nil, time.Time{}
	s.savedPlaylists, s.savedPlaylistsAt = nil, time.Time{}
	s.mu.Unlock()
}

func (s *Source) profileTab(tab string) ([]any, sessionState, error) {
	st, err := s.c.ensureSession()
	if err != nil {
		return nil, st, err
	}
	raw, err := s.c.gw("deezer.pageProfile", map[string]any{
		"user_id": st.userID,
		"tab":     tab,
		"nb":      libraryPageSize,
	})
	if err != nil {
		return nil, st, err
	}
	tabs := asObj(asObj(raw)["TAB"])
	sec := asObj(tabs[tab])
	return asSlice(sec["data"]), st, nil
}

// Liked returns a page of the user's loved tracks, newest first.
func (s *Source) Liked(offset int) (*music.Page, error) {
	st, err := s.c.ensureSession()
	if err != nil {
		return nil, err
	}
	method := "favorite_song.getList"
	body := map[string]any{"user_id": st.userID, "start": offset, "nb": likedPageSize}
	if st.loved != "" {
		method = "playlist.getSongs"
		body = map[string]any{"playlist_id": st.loved, "start": offset, "nb": likedPageSize}
	}
	raw, err := s.c.gw(method, body)
	if err != nil {
		return nil, err
	}
	res := asObj(raw)
	listed := len(asSlice(res["data"]))
	total, _ := wireInt(res, "total")
	tracks := parseTrackList(res)

	s.mu.Lock()
	if s.liked != nil {
		for _, t := range tracks {
			s.liked[t.ID] = true
		}
	}
	s.mu.Unlock()

	return &music.Page{
		Tracks: tracks,
		More:   listed > 0 && int64(offset+listed) < total,
	}, nil
}

// IsLiked reports which of ids are in the user's loved tracks.
func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	if !s.c.hasARL() {
		return map[string]bool{}, nil
	}
	s.mu.Lock()
	stale := s.liked == nil || time.Since(s.likedAt) > cacheTTL
	s.mu.Unlock()

	if stale {
		st, err := s.c.ensureSession()
		if err != nil {
			if errors.Is(err, music.ErrSignIn) {
				return map[string]bool{}, nil
			}
			return nil, err
		}
		liked := map[string]bool{}
		start := 0
		for {
			method := "favorite_song.getList"
			body := map[string]any{"user_id": st.userID, "start": start, "nb": libraryPageSize}
			if st.loved != "" {
				method = "playlist.getSongs"
				body = map[string]any{"playlist_id": st.loved, "start": start, "nb": libraryPageSize}
			}
			raw, err := s.c.gw(method, body)
			if err != nil {
				return nil, err
			}
			res := asObj(raw)
			rows := asSlice(res["data"])
			for _, row := range rows {
				if id := wireIDOf(asObj(row), "SNG_ID", "id"); id != "" {
					liked[id] = true
				}
			}
			start += len(rows)
			total, hasTotal := wireInt(res, "total")
			if len(rows) == 0 || !hasTotal || int64(start) >= total {
				break
			}
		}
		s.mu.Lock()
		s.liked, s.likedAt = liked, time.Now()
		s.mu.Unlock()
	}

	out := make(map[string]bool, len(ids))
	s.mu.Lock()
	for _, id := range ids {
		out[id] = s.liked[id]
	}
	s.mu.Unlock()
	return out, nil
}

// Like adds or removes a track from the user's loved tracks.
func (s *Source) Like(id string, on bool) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	method := "favorite_song.remove"
	if on {
		method = "favorite_song.add"
	}
	if _, err := s.c.gw(method, map[string]any{"SNG_ID": id}); err != nil {
		return err
	}
	s.mu.Lock()
	if s.liked != nil {
		s.liked[id] = on
	}
	s.mu.Unlock()
	return nil
}

// SavedAlbums lists the user's favorite albums.
func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	rows, _, err := s.profileTab("albums")
	if err != nil {
		return nil, err
	}
	savedSet := make(map[string]bool, len(rows))
	var all []music.Album
	for _, row := range rows {
		if a, ok := parseAlbum(asObj(row)); ok {
			a.Saved = true
			savedSet[a.ID] = true
			all = append(all, a)
		}
	}
	s.mu.Lock()
	s.savedAlbums, s.savedAlbumsAt = savedSet, time.Now()
	s.mu.Unlock()

	if offset >= len(all) {
		return &music.AlbumList{}, nil
	}
	end := min(offset+albumsPageSize, len(all))
	return &music.AlbumList{
		Albums: all[offset:end],
		More:   end < len(all),
	}, nil
}

func (s *Source) isAlbumSaved(albumID string) bool {
	if !s.c.hasARL() {
		return false
	}
	s.mu.Lock()
	stale := s.savedAlbums == nil || time.Since(s.savedAlbumsAt) > cacheTTL
	s.mu.Unlock()
	if stale {
		if rows, _, err := s.profileTab("albums"); err == nil {
			set := make(map[string]bool, len(rows))
			for _, row := range rows {
				if id := wireIDOf(asObj(row), "ALB_ID", "id"); id != "" {
					set[id] = true
				}
			}
			s.mu.Lock()
			s.savedAlbums, s.savedAlbumsAt = set, time.Now()
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.savedAlbums[albumID]
}

// SaveAlbum adds or removes an album from the user's favorites.
func (s *Source) SaveAlbum(id string, on bool) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	method := "album.deleteFavorite"
	if on {
		method = "album.addFavorite"
	}
	if _, err := s.c.gw(method, map[string]any{"ALB_ID": id}); err != nil {
		return err
	}
	s.mu.Lock()
	if s.savedAlbums != nil {
		s.savedAlbums[id] = on
	}
	s.mu.Unlock()
	return nil
}

func (s *Source) isArtistFollowed(artistID string) bool {
	if !s.c.hasARL() {
		return false
	}
	s.mu.Lock()
	stale := s.followedArtists == nil || time.Since(s.followedArtistsAt) > cacheTTL
	s.mu.Unlock()
	if stale {
		if rows, _, err := s.profileTab("artists"); err == nil {
			set := make(map[string]bool, len(rows))
			for _, row := range rows {
				if id := wireIDOf(asObj(row), "ART_ID", "id"); id != "" {
					set[id] = true
				}
			}
			s.mu.Lock()
			s.followedArtists, s.followedArtistsAt = set, time.Now()
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.followedArtists[artistID]
}

// FollowArtist adds or removes an artist from the user's favorites.
func (s *Source) FollowArtist(id string, on bool) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	method := "artist.deleteFavorite"
	if on {
		method = "artist.addFavorite"
	}
	if _, err := s.c.gw(method, map[string]any{"ART_ID": id}); err != nil {
		return err
	}
	s.mu.Lock()
	if s.followedArtists != nil {
		s.followedArtists[id] = on
	}
	s.mu.Unlock()
	return nil
}

// Playlists returns the user's own and saved playlists, with Loved Tracks
// marked Fixed: true.
func (s *Source) Playlists() ([]music.Playlist, error) {
	rows, st, err := s.profileTab("playlists")
	if err != nil {
		return nil, err
	}
	out := make([]music.Playlist, 0, len(rows))
	savedSet := make(map[string]bool, len(rows))
	for _, row := range rows {
		p, ok := parsePlaylist(asObj(row), st.userID, st.loved)
		if !ok {
			continue
		}
		if p.Saved {
			savedSet[p.ID] = true
		}
		out = append(out, p)
	}
	s.mu.Lock()
	s.savedPlaylists, s.savedPlaylistsAt = savedSet, time.Now()
	s.mu.Unlock()
	return out, nil
}

func (s *Source) isPlaylistSaved(playlistID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.savedPlaylists[playlistID]
}

// CreatePlaylist creates a new private playlist owned by the user.
func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	st, err := s.c.ensureSession()
	if err != nil {
		return nil, err
	}
	raw, err := s.c.gw("playlist.create", map[string]any{
		"title":       name,
		"status":      0,
		"description": "",
		"songs":       []any{},
	})
	if err != nil {
		return nil, err
	}
	id := wireID(raw)
	if id == "" {
		id = wireIDOf(asObj(raw), "PLAYLIST_ID", "id")
	}
	if id == "" {
		return nil, errors.New("deezer: created playlist returned no id")
	}
	return &music.Playlist{
		ID:    id,
		Name:  name,
		Owner: st.userName,
		Mine:  true,
		URL:   shareURL("playlist", id),
	}, nil
}

// RenamePlaylist changes the title of an owned playlist.
func (s *Source) RenamePlaylist(id, name string) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	_, err := s.c.gw("playlist.update", map[string]any{
		"playlist_id": id,
		"title":       name,
	})
	return err
}

// DeletePlaylist deletes an owned playlist.
func (s *Source) DeletePlaylist(id string) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	_, err := s.c.gw("playlist.delete", map[string]any{
		"playlist_id": id,
	})
	return err
}

// AddToPlaylist appends tracks to an owned playlist.
func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if len(trackIDs) == 0 {
		return nil
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	songs := make([][2]any, len(trackIDs))
	for i, tid := range trackIDs {
		songs[i] = [2]any{tid, 0}
	}
	_, err := s.c.gw("playlist.addSongs", map[string]any{
		"playlist_id": id,
		"songs":       songs,
	})
	return err
}

// RemoveFromPlaylist removes tracks from an owned playlist.
func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if len(trackIDs) == 0 {
		return nil
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	songs := make([][2]any, len(trackIDs))
	for i, tid := range trackIDs {
		songs[i] = [2]any{tid, 0}
	}
	_, err := s.c.gw("playlist.deleteSongs", map[string]any{
		"playlist_id": id,
		"songs":       songs,
	})
	return err
}

// MovePlaylistTrack reorders a track within an owned playlist by sending the
// complete updated order to playlist.updateOrder.
func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	var ids []string
	for {
		raw, err := s.c.gw("playlist.getSongs", map[string]any{
			"playlist_id": id,
			"start":       len(ids),
			"nb":          libraryPageSize,
		})
		if err != nil {
			return err
		}
		res := asObj(raw)
		rows := asSlice(res["data"])
		for _, row := range rows {
			if sid := wireIDOf(asObj(row), "SNG_ID", "id"); sid != "" {
				ids = append(ids, sid)
			}
		}
		total, _ := wireInt(res, "total")
		if len(rows) == 0 || int64(len(ids)) >= total {
			break
		}
	}
	if from < 0 || from >= len(ids) || to < 0 || to >= len(ids) {
		return errors.New("deezer: playlist track index out of range")
	}
	if from == to {
		return nil
	}
	moved := ids[from]
	ids = slices.Delete(ids, from, from+1)
	ids = slices.Insert(ids, to, moved)
	_, err := s.c.gw("playlist.updateOrder", map[string]any{
		"playlist_id": id,
		"position":    "0",
		"order":       ids,
	})
	return err
}

// SavePlaylist follows or unfollows another user's playlist.
func (s *Source) SavePlaylist(id string, on bool) error {
	if _, err := s.c.ensureSession(); err != nil {
		return err
	}
	if strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) {
		return music.ErrUnsupported
	}
	var err error
	if on {
		_, err = s.c.gw("playlist.addFavorite", map[string]any{"parent_playlist_id": id})
	} else {
		_, err = s.c.gw("playlist.deleteFavorite", map[string]any{"playlist_id": id})
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.savedPlaylists != nil {
		s.savedPlaylists[id] = on
	}
	s.mu.Unlock()
	return nil
}

// Recent returns the user's listening history (from Deezer's gateway history tab
// when signed in and available, combined with locally recorded plays).
func (s *Source) Recent() ([]music.Track, error) {
	s.mu.Lock()
	local := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	for i := range local {
		if local[i].Source == "" {
			local[i].Source = SourceID
		}
	}

	if s.c.hasARL() {
		if rows, _, err := s.profileTab("history"); err == nil && len(rows) > 0 {
			seen := make(map[string]bool, len(local)+len(rows))
			var merged []music.Track
			for _, t := range local {
				if !seen[t.ID] {
					seen[t.ID] = true
					merged = append(merged, t)
				}
			}
			for _, row := range rows {
				if t, ok := parseTrack(asObj(row)); ok && !seen[t.ID] {
					seen[t.ID] = true
					merged = append(merged, t)
				}
			}
			return merged, nil
		}
	}
	return local, nil
}

// Played records a played track for Recent() and Stations(), persisted in session.json.
func (s *Source) Played(t music.Track) {
	if t.ID == "" {
		return
	}
	if t.Source == "" {
		t.Source = SourceID
	}
	s.mu.Lock()
	out := []music.Track{t}
	for _, r := range s.recent {
		if r.ID != t.ID && len(out) < 50 {
			out = append(out, r)
		}
	}
	s.recent = out
	s.mu.Unlock()
	s.save()
}
