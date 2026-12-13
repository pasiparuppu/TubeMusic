package soundcloud

import (
	"net/url"
	"strings"

	"bitchord/internal/music"
)

// Stations are radios: of a song, its related tracks, which go on with
// what's like it; of an artist, the station SoundCloud makes for them, then
// the related tracks of its first song. An artist without a station starts
// from their most played song.

const (
	trackStation  = "related:"
	artistStation = "artist:"
	// artistStations starts the urn of SoundCloud's station of an artist.
	artistStations = systemPrefix + "artist-stations:"
)

// radio is a station playing: what it gave already, and where it goes on.
type radio struct {
	seen    map[string]bool
	started bool
	seed    string // the song whose related tracks it goes on with
	next    string // their next page
}

func songStation(t music.Track) music.Station {
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{ID: trackStation + t.ID, Name: t.Name + " Radio", Description: desc, ImageURL: t.Album.ImageURL}
}

// Stations are the radios of the songs played last, and of their artists.
func (s *Source) Stations() ([]music.Station, error) {
	s.mu.Lock()
	recent := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	var songs, artists []music.Station
	seen := map[string]bool{}
	for _, t := range recent {
		if len(songs) < 8 {
			songs = append(songs, songStation(t))
		}
		if len(t.Artists) > 0 && numeric(t.Artists[0].ID) && !seen[t.Artists[0].ID] && len(artists) < 4 {
			a := t.Artists[0]
			seen[a.ID] = true
			artists = append(artists, music.Station{ID: artistStation + a.ID, Name: a.Name + " Station",
				Description: a.Name, ImageURL: t.Album.ImageURL})
		}
	}
	return append(songs, artists...), nil
}

// SongStation is the radio of a song's related tracks, which AutoPlay plays
// on with.
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if !numeric(t.ID) {
		return music.Station{}, false
	}
	return songStation(t), true
}

func (s *Source) StationNext(id string) ([]music.Track, error) {
	var seed, artist string
	if tid, ok := strings.CutPrefix(id, trackStation); ok && numeric(tid) {
		seed = tid
	} else if uid, ok := strings.CutPrefix(id, artistStation); ok && numeric(uid) {
		artist = uid
	} else {
		return nil, music.ErrUnavailable
	}
	s.mu.Lock()
	r := s.radios[id]
	if r == nil {
		if len(s.radios) > 100 {
			clear(s.radios)
		}
		r = &radio{seen: map[string]bool{}, seed: seed}
		if seed != "" {
			r.seen[seed] = true
		}
		s.radios[id] = r
	}
	started := r.started
	r.started = true
	s.mu.Unlock()

	if artist != "" && !started {
		tracks, err := s.artistStart(artist)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		fresh := r.fresh(tracks)
		if len(fresh) > 0 && r.seed == "" {
			r.seed = fresh[0].ID
		}
		return fresh, nil
	}
	s.mu.Lock()
	seed, path, query := r.seed, r.next, url.Values(nil)
	s.mu.Unlock()
	if !numeric(seed) {
		return nil, nil
	}
	if path == "" {
		path, query = "tracks/"+seed+"/related", listQuery()
	}
	var l listing
	if err := s.c.get(path, query, &l); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.next = l.NextHref
	return r.fresh(toTracks(l.Collection)), nil
}

// fresh are those of tracks the radio hasn't given, that play.
func (r *radio) fresh(tracks []music.Track) []music.Track {
	var out []music.Track
	for _, t := range tracks {
		if !r.seen[t.ID] && !t.Unavailable {
			r.seen[t.ID] = true
			out = append(out, t)
		}
	}
	return out
}

// artistStart is what an artist's radio starts with: their station, or the
// related tracks of their most played song.
func (s *Source) artistStart(uid string) ([]music.Track, error) {
	if st, err := s.set(artistStations + uid); err == nil {
		tracks := toTracks(st.Tracks)
		for _, t := range tracks {
			if !t.Unavailable {
				return tracks, nil
			}
		}
	}
	var top listing
	if err := s.c.get("users/"+uid+"/toptracks", url.Values{"limit": {"10"}}, &top); err != nil {
		return nil, err
	}
	tracks := toTracks(top.Collection)
	if len(tracks) == 0 {
		return nil, music.ErrUnavailable
	}
	var l listing
	if err := s.c.get("tracks/"+tracks[0].ID+"/related", listQuery(), &l); err != nil {
		return nil, err
	}
	return append(tracks[:1], toTracks(l.Collection)...), nil
}
