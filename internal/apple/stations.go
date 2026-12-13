package apple

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"bitchord/internal/music"
)

const songStationPrefix = "song:"

// Stations lists the listener's Apple Music personal & recent radio stations.
func (s *Source) Stations() ([]music.Station, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	var ans wireAnswer
	err := s.c.get("/me/stations", url.Values{"limit": {"25"}}, &ans)
	if err != nil || len(ans.Data) == 0 {
		var recent wireAnswer
		if rerr := s.c.get("/me/recent/radio-stations", url.Values{"limit": {"25"}}, &recent); rerr == nil && len(recent.Data) > 0 {
			ans = recent
			err = nil
		} else if err != nil && !isNotFound(err) {
			return nil, err
		}
	}
	out := make([]music.Station, 0, len(ans.Data))
	for i := range ans.Data {
		if st, ok := toStation(&ans.Data[i]); ok {
			out = append(out, st)
		}
	}
	return out, nil
}

// SongStation returns an infinite radio station seeded from a catalog track.
func (s *Source) SongStation(track music.Track) (music.Station, bool) {
	if track.ID == "" || isMine(track.ID) {
		return music.Station{}, false
	}
	name := strings.TrimSpace(track.Name)
	if name == "" {
		name = "Song"
	}
	return music.Station{
		ID:       songStationPrefix + track.ID,
		Name:     name + " Radio",
		ImageURL: track.Album.ImageURL,
	}, true
}

// StationNext fetches the next batch of tracks for a personal, catalog, or song-seeded station.
func (s *Source) StationNext(id string) ([]music.Track, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	sf := s.c.storefrontName()

	if trackID, ok := strings.CutPrefix(id, songStationPrefix); ok {
		return s.songStationNext(trackID, sf)
	}

	q := url.Values{
		"limit":          {"10"},
		"include[songs]": {"artists,albums"},
	}
	var ans wireAnswer
	err := s.c.post(s.c.catalogPath("/stations/"+url.PathEscape(id)+"/next-tracks"), q, nil, &ans)
	if err != nil {
		// Personal / continuous stations use /me/stations/next-tracks/{id}.
		var meAns wireAnswer
		if err2 := s.c.post("/me/stations/next-tracks/"+url.PathEscape(id), q, nil, &meAns); err2 == nil {
			ans = meAns
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}
	return extractStationTracks(ans.Data, sf), nil
}

func (s *Source) songStationNext(trackID, storefront string) ([]music.Track, error) {
	s.mu.Lock()
	stationID := s.songStations[trackID]
	s.mu.Unlock()

	q := url.Values{
		"limit":          {"10"},
		"include[songs]": {"artists,albums"},
	}
	if stationID != "" {
		var ans wireAnswer
		if err := s.c.post("/me/stations/next-tracks/"+url.PathEscape(stationID), q, nil, &ans); err == nil {
			tracks := filterOutSeed(extractStationTracks(ans.Data, storefront), trackID)
			if len(tracks) > 0 {
				return tracks, nil
			}
		}
	}

	seedQ := url.Values{
		"with":                  {"tracks"},
		"limit[results:tracks]": {"10"},
		"include[songs]":        {"artists,albums"},
	}
	seedBody := map[string]any{
		"data": []map[string]string{{"id": trackID, "type": "songs"}},
	}
	var ans wireAnswer
	if err := s.c.post("/me/stations/continuous", seedQ, seedBody, &ans); err != nil {
		return nil, err
	}

	var seeded struct {
		Station struct {
			ID string `json:"id"`
		} `json:"station"`
		Tracks []wireResource `json:"tracks"`
	}
	if len(ans.Results) > 0 {
		_ = json.Unmarshal(ans.Results, &seeded)
	}
	if seeded.Station.ID == "" {
		return nil, errors.New("apple: continuous station returned no station ID")
	}

	s.mu.Lock()
	s.songStations[trackID] = seeded.Station.ID
	s.mu.Unlock()

	tracks := filterOutSeed(extractStationTracks(seeded.Tracks, storefront), trackID)
	if len(tracks) == 0 {
		var nextAns wireAnswer
		if err := s.c.post("/me/stations/next-tracks/"+url.PathEscape(seeded.Station.ID), q, nil, &nextAns); err == nil {
			tracks = filterOutSeed(extractStationTracks(nextAns.Data, storefront), trackID)
		}
	}
	return tracks, nil
}

func extractStationTracks(rows []wireResource, storefront string) []music.Track {
	out := make([]music.Track, 0, len(rows))
	for i := range rows {
		if tr, ok := toTrack(&rows[i], storefront); ok {
			out = append(out, tr)
		}
	}
	return out
}

func filterOutSeed(tracks []music.Track, seedID string) []music.Track {
	out := make([]music.Track, 0, len(tracks))
	seen := map[string]bool{seedID: true}
	for _, tr := range tracks {
		if !seen[tr.ID] {
			seen[tr.ID] = true
			out = append(out, tr)
		}
	}
	return out
}
