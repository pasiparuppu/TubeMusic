package deezer

import (
	"net/url"
	"strings"

	"bitchord/internal/music"
)

const flowRoundsPerFetch = 2

type radioState struct {
	seen   map[string]bool
	offset int
	done   bool
}

// Stations returns Deezer Flow (default + any mood/genre flows discovered from
// Home) when signed in, followed by radios seeded from recent tracks/artists.
func (s *Source) Stations() ([]music.Station, error) {
	var out []music.Station
	added := map[string]bool{}

	if s.c.hasARL() {
		// Default Flow is always available for authenticated listeners.
		def := music.Station{
			ID:          flowPrefix + "default",
			Name:        "Flow",
			Description: "Endless mix tailored to your taste",
		}
		s.mu.Lock()
		hasFlows := len(s.flows) > 0
		s.mu.Unlock()
		if !hasFlows {
			// Best-effort discovery of mood/genre Flows from Home.
			_, _ = s.Home()
		}
		s.mu.Lock()
		if known, ok := s.flows[def.ID]; ok {
			def = known
		}
		flowList := make([]music.Station, 0, len(s.flows))
		for _, fl := range s.flows {
			if fl.ID != def.ID {
				flowList = append(flowList, fl)
			}
		}
		s.mu.Unlock()

		out = append(out, def)
		added[def.ID] = true
		for _, fl := range flowList {
			if !added[fl.ID] {
				out = append(out, fl)
				added[fl.ID] = true
			}
		}
	}

	s.mu.Lock()
	recent := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()

	var songs, artists []music.Station
	seenArtist := map[string]bool{}
	for _, t := range recent {
		if len(songs) < 8 {
			if st, ok := s.SongStation(t); ok && !added[st.ID] {
				songs = append(songs, st)
				added[st.ID] = true
			}
		}
		if len(t.Artists) > 0 && t.Artists[0].ID != "" && !seenArtist[t.Artists[0].ID] && len(artists) < 4 {
			a := t.Artists[0]
			seenArtist[a.ID] = true
			st := music.Station{
				ID:          artistRadioPrefix + a.ID,
				Name:        a.Name + " Mix",
				Description: a.Name,
				ImageURL:    a.ImageURL,
			}
			if st.ImageURL == "" {
				st.ImageURL = t.Album.ImageURL
			}
			if !added[st.ID] {
				artists = append(artists, st)
				added[st.ID] = true
			}
		}
	}
	out = append(out, songs...)
	out = append(out, artists...)
	return out, nil
}

// SongStation returns the track mix station for AutoPlay (music.SongRadio).
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" || strings.HasPrefix(t.ID, "-") {
		return music.Station{}, false
	}
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{
		ID:          trackRadioPrefix + t.ID,
		Name:        t.Name + " Radio",
		Description: desc,
		ImageURL:    t.Album.ImageURL,
	}, true
}

// StationNext yields the next batch of tracks for a Flow, track mix, or artist mix.
func (s *Source) StationNext(id string) ([]music.Track, error) {
	s.mu.Lock()
	r := s.radios[id]
	if r == nil {
		if len(s.radios) > 100 {
			clear(s.radios)
		}
		r = &radioState{seen: map[string]bool{}}
		s.radios[id] = r
	}
	offset, done := r.offset, r.done
	s.mu.Unlock()

	switch {
	case strings.HasPrefix(id, flowPrefix):
		config := strings.TrimPrefix(id, flowPrefix)
		if config == "" {
			config = "default"
		}
		st, err := s.c.ensureSession()
		if err != nil {
			return nil, err
		}
		var tracks []music.Track
		var lastErr error
		for range flowRoundsPerFetch {
			raw, err := s.c.gw("radio.getUserRadio", map[string]any{
				"user_id":   st.userID,
				"config_id": config,
			})
			if err != nil {
				lastErr = err
				continue
			}
			tracks = append(tracks, parseTrackList(asObj(raw))...)
		}
		if len(tracks) == 0 && lastErr != nil {
			return nil, lastErr
		}
		return s.freshRadioTracks(r, tracks), nil

	case strings.HasPrefix(id, trackRadioPrefix):
		if done {
			return nil, nil
		}
		tid := strings.TrimPrefix(id, trackRadioPrefix)
		if tid == "" {
			return nil, music.ErrUnavailable
		}
		s.mu.Lock()
		r.seen[tid] = true
		s.mu.Unlock()

		var tracks []music.Track
		if s.c.hasARL() {
			if _, err := s.c.ensureSession(); err != nil {
				return nil, err
			}
			raw, err := s.c.gw("song.getSearchTrackMix", map[string]any{
				"SNG_ID": tid,
				"start":  offset,
				"nb":     25,
			})
			if err != nil {
				return nil, err
			}
			tracks = parseTrackList(asObj(raw))
		} else {
			// Anonymous fallback: look up the track's main artist radio.
			obj, err := s.c.public("/track/" + url.PathEscape(tid))
			if err != nil {
				return nil, err
			}
			if art := asObj(obj["artist"]); art != nil {
				if artID := wireIDOf(art, "id"); artID != "" {
					page, err := s.c.public("/artist/" + url.PathEscape(artID) + "/radio?limit=50")
					if err != nil {
						return nil, err
					}
					tracks = parseTrackList(page)
				}
			}
		}

		s.mu.Lock()
		r.offset += len(tracks)
		if len(tracks) == 0 {
			r.done = true
		}
		s.mu.Unlock()
		return s.freshRadioTracks(r, tracks), nil

	case strings.HasPrefix(id, artistRadioPrefix):
		if done {
			return nil, nil
		}
		artID := strings.TrimPrefix(id, artistRadioPrefix)
		if artID == "" {
			return nil, music.ErrUnavailable
		}
		page, err := s.c.public("/artist/" + url.PathEscape(artID) + "/radio?limit=50")
		if err != nil {
			if err == errMissing {
				return nil, music.ErrUnavailable
			}
			return nil, err
		}
		tracks := parseTrackList(page)
		s.mu.Lock()
		r.done = true
		s.mu.Unlock()
		return s.freshRadioTracks(r, tracks), nil

	default:
		return nil, music.ErrUnavailable
	}
}

func (s *Source) freshRadioTracks(r *radioState, tracks []music.Track) []music.Track {
	s.mu.Lock()
	defer s.mu.Unlock()
	var fresh []music.Track
	for _, t := range tracks {
		if t.Unavailable || r.seen[t.ID] {
			continue
		}
		r.seen[t.ID] = true
		fresh = append(fresh, t)
	}
	return fresh
}
