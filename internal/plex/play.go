package plex

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// Stream answers the file itself where the player can decode it, and else
// the server's transcoder making MP3. Standard quality has a file of more than
// 320 kbit/s transcoded too, to spare the connection.
func (s *Source) Stream(id, quality string) (*music.Stream, error) {
	c, it, err := s.metadata(id)
	if err != nil {
		return nil, err
	}
	if len(it.Media) == 0 || len(it.Media[0].Part) == 0 || it.Media[0].Part[0].Key == "" {
		return nil, music.ErrUnavailable
	}
	m, p := it.Media[0], it.Media[0].Part[0]
	headers := map[string]string{
		"X-Plex-Token":             c.Token,
		"X-Plex-Client-Identifier": s.clientID(),
		"X-Plex-Product":           product,
	}
	if c.Token == "" {
		delete(headers, "X-Plex-Token")
	}
	var gain, peak float64
	for _, st := range p.Stream {
		if st.StreamType == audioStream {
			gain, peak = loudness(st)
			break
		}
	}
	typ := playable(first(p.Container, m.Container), m.AudioCodec)
	if typ != "" && !(quality == "standard" && m.Bitrate > 320) {
		st := &music.Stream{
			URL: c.Base + p.Key, Type: typ, Quality: "high", BitRate: m.Bitrate, Size: p.Size,
			Gain: gain, Peak: peak, Headers: headers,
		}
		if lossless(m.AudioCodec, typ) {
			st.Quality = "lossless"
		}
		return st, nil
	}
	kbps, level := 320, "high"
	if quality == "standard" {
		kbps, level = 192, "standard"
	}
	session := make([]byte, 8)
	rand.Read(session)
	q := url.Values{
		"path":                      {"/library/metadata/" + id},
		"mediaIndex":                {"0"},
		"partIndex":                 {"0"},
		"protocol":                  {"http"},
		"directPlay":                {"0"},
		"directStream":              {"0"},
		"hasMDE":                    {"1"},
		"musicBitrate":              {strconv.Itoa(kbps)},
		"session":                   {hex.EncodeToString(session)},
		"X-Plex-Session-Identifier": {hex.EncodeToString(session)},
		"X-Plex-Client-Identifier":  {s.clientID()},
		"X-Plex-Product":            {product},
		"X-Plex-Platform":           {"Generic"},
		"X-Plex-Client-Profile-Extra": {
			"add-transcode-target(type=musicProfile&context=streaming&protocol=http&container=mp3&audioCodec=mp3)",
		},
	}
	return &music.Stream{
		URL:  c.Base + "/music/:/transcode/universal/start.mp3?" + q.Encode(),
		Type: "mp3", Quality: level, BitRate: kbps, Gain: gain, Peak: peak, Headers: headers,
	}, nil
}

// replayGainLUFS is how loud ReplayGain brings music, which a measured
// loudness is made a gain towards.
const replayGainLUFS = -18

// loudness is the gain and peak of an audio stream: the track's ReplayGain,
// or else its album's, or else what the server measured, in LUFS.
func loudness(st stream) (gain, peak float64) {
	val := func(n *num) float64 {
		if n == nil {
			return 0
		}
		return float64(*n)
	}
	switch {
	case st.Gain != nil:
		return val(st.Gain), val(st.Peak)
	case st.AlbumGain != nil:
		return val(st.AlbumGain), val(st.AlbumPeak)
	case st.Loudness != nil:
		return replayGainLUFS - val(st.Loudness), val(st.Peak)
	}
	return 0, 0
}

// playable is the type the player knows a file by, or "" for one it can't
// decode.
func playable(container, codec string) string {
	container, codec = strings.ToLower(container), strings.ToLower(codec)
	switch container {
	case "mp3":
		return "mp3"
	case "flac":
		return "flac"
	case "wav":
		return "wav"
	case "ogg":
		if codec == "vorbis" {
			return "ogg"
		}
	case "mp4", "m4a", "m4b":
		if codec == "aac" || codec == "alac" || codec == "flac" {
			return "m4a"
		}
	case "aac":
		return "aac"
	}
	return ""
}

func lossless(codec, typ string) bool {
	codec = strings.ToLower(codec)
	return typ == "flac" || typ == "wav" || codec == "alac" || codec == "flac" || strings.HasPrefix(codec, "pcm")
}

// lrcTime is how a line of LRC starts, which tells it from plain words.
var lrcTime = regexp.MustCompile(`\[\d+:\d{2}`)

// Lyrics answers the lyrics the server keeps with the file, if they're
// timed: plain words can't follow the song. None are no error.
func (s *Source) Lyrics(id string) (*music.Lyrics, error) {
	c, it, err := s.metadata(id)
	if err != nil {
		return nil, err
	}
	var sid int64
	for _, m := range it.Media {
		for _, p := range m.Part {
			for _, st := range p.Stream {
				if st.StreamType == lyricsStream && st.ID != 0 && sid == 0 {
					sid = st.ID
				}
			}
		}
	}
	if sid == 0 {
		return &music.Lyrics{}, nil
	}
	resp, err := s.open(http.MethodGet, c.Base, c.Token, "/library/streams/"+strconv.FormatInt(sid, 10), nil, "*/*", s.http)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	if !lrcTime.MatchString(text) {
		return &music.Lyrics{}, nil
	}
	return &music.Lyrics{LRC: text}, nil
}

// Stations: a radio of the whole library, and of each artist played last.
// A song's radio is the server's sonically nearest songs, or else its
// artist's.

const stationSize = 25

func (s *Source) Stations() ([]music.Station, error) {
	out := []music.Station{{ID: "library", Name: "Library Radio"}}
	c, items, err := s.listing(typeTrack, paged(url.Values{"sort": {"lastViewedAt:desc"}}, 0, 50), "")
	if err != nil {
		return out, nil
	}
	seen := map[string]bool{}
	for _, it := range items {
		if it.LastViewedAt == 0 || it.GrandparentRatingKey == "" || seen[it.GrandparentRatingKey] {
			continue
		}
		seen[it.GrandparentRatingKey] = true
		out = append(out, music.Station{
			ID: "artist:" + it.GrandparentRatingKey, Name: it.GrandparentTitle + " Radio",
			ImageURL: c.image(first(it.GrandparentThumb, it.ParentThumb)),
		})
		if len(out) == 9 {
			break
		}
	}
	return out, nil
}

// SongStation is the radio of a song: "track:<id>:<artist id>".
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" {
		return music.Station{}, false
	}
	artist, desc := "", ""
	if len(t.Artists) > 0 {
		artist, desc = t.Artists[0].ID, t.Artists[0].Name
	}
	return music.Station{ID: "track:" + t.ID + ":" + artist, Name: t.Name + " Radio", Description: desc, ImageURL: t.Album.ImageURL}, true
}

func (s *Source) StationNext(id string) ([]music.Track, error) {
	var tracks []music.Track
	var err error
	switch {
	case id == "library":
		tracks, err = s.randomTracks(url.Values{}, stationSize)
	case strings.HasPrefix(id, "artist:"):
		tracks, err = s.artistRadio(strings.TrimPrefix(id, "artist:"))
	case strings.HasPrefix(id, "track:"):
		trackID, artist, _ := strings.Cut(strings.TrimPrefix(id, "track:"), ":")
		s.mu.Lock()
		gone := s.nearestGone[id]
		s.mu.Unlock()
		if !gone {
			var c *conn
			var items []item
			c, items, err = s.items("/library/metadata/"+url.PathEscape(trackID)+"/nearest", url.Values{"limit": {strconv.Itoa(stationSize)}})
			if err == nil {
				tracks = c.tracks(items)
			}
		}
		if fresh := s.fresh(id, tracks); len(fresh) > 0 {
			return fresh, nil
		}
		s.mu.Lock()
		s.nearestGone[id] = true
		s.mu.Unlock()
		if artist == "" {
			tracks, err = s.randomTracks(url.Values{}, stationSize)
		} else {
			tracks, err = s.artistRadio(artist)
		}
	default:
		return nil, music.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	fresh := s.fresh(id, tracks)
	if len(fresh) == 0 {
		// Everything was played: go round again.
		s.mu.Lock()
		delete(s.radios, id)
		s.mu.Unlock()
		fresh = s.fresh(id, tracks)
	}
	return fresh, nil
}

// fresh keeps the tracks the station hasn't given yet.
func (s *Source) fresh(id string, tracks []music.Track) []music.Track {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.radios[id]
	if seen == nil {
		if len(s.radios) > 50 {
			clear(s.radios)
		}
		seen = map[string]bool{}
		s.radios[id] = seen
	}
	var out []music.Track
	for _, t := range tracks {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, t)
		}
	}
	return out
}

func (s *Source) randomTracks(q url.Values, n int) ([]music.Track, error) {
	q.Set("sort", "random")
	c, items, err := s.listing(typeTrack, paged(q, 0, n), "")
	if err != nil {
		return nil, err
	}
	return c.tracks(items), nil
}

// artistRadio is the artist's songs, with some of artists like them.
func (s *Source) artistRadio(artist string) ([]music.Track, error) {
	own := stationSize
	_, similar, err := s.items("/library/metadata/"+url.PathEscape(artist)+"/similar", url.Values{"count": {"5"}})
	if err == nil && len(similar) > 0 {
		own = stationSize / 2
	}
	tracks, err := s.randomTracks(url.Values{"artist.id": {artist}}, own)
	if err != nil {
		return nil, err
	}
	ownPart := tracks
	each := int(math.Ceil(float64(stationSize-own) / float64(max(len(similar), 1))))
	for _, a := range similar {
		if more, err := s.randomTracks(url.Values{"artist.id": {a.RatingKey}}, each); err == nil {
			tracks = append(tracks, more...)
		}
	}
	// Mixed, so the artist's own don't all come first.
	mixed := make([]music.Track, 0, len(tracks))
	others := tracks[len(ownPart):]
	for i := 0; i < len(ownPart) || i < len(others); i++ {
		if i < len(ownPart) {
			mixed = append(mixed, ownPart[i])
		}
		if i < len(others) {
			mixed = append(mixed, others[i])
		}
	}
	return mixed, nil
}
