package subsonic

import (
	"errors"
	"net/url"
	"regexp"

	"bitchord/internal/music"
)

// lrcTime is a time of an LRC line, which tells lyrics that are timed.
var lrcTime = regexp.MustCompile(`\[\d+:\d+(?:[.:]\d+)?\]`)

// Lyrics are OpenSubsonic's structured lyrics where the server has them,
// else the API's older getLyrics, by artist and title. Only timed lyrics are
// answered, as the app shows no others.
func (s *Source) Lyrics(trackID string) (*music.Lyrics, error) {
	if s.has("songLyrics") {
		r, err := s.call("getLyricsBySongId", url.Values{"id": {trackID}})
		if err == nil && r.LyricsList != nil {
			if l := timedLyrics(r.LyricsList.StructuredLyrics); l != nil {
				return l, nil
			}
		} else if errors.Is(err, music.ErrSignIn) || errors.Is(err, music.ErrSetup) {
			return nil, err
		}
	}
	x, err := s.song(trackID)
	if err != nil {
		return nil, err
	}
	artist := x.Artist
	if artist == "" && len(x.Artists) > 0 {
		artist = x.Artists[0].Name
	}
	r, err := s.call("getLyrics", url.Values{"artist": {artist}, "title": {x.Title}})
	if err != nil {
		return nil, err
	}
	if r.Lyrics == nil || !lrcTime.MatchString(r.Lyrics.Value) {
		return nil, music.ErrUnavailable
	}
	return &music.Lyrics{LRC: r.Lyrics.Value}, nil
}

// timedLyrics are the first synced lyrics of those the server has, moved by
// their offset. Translations and pronunciations are left out.
func timedLyrics(all []structuredLyrics) *music.Lyrics {
	for _, l := range all {
		if !l.Synced || l.Kind != "" && l.Kind != "main" {
			continue
		}
		out := &music.Lyrics{}
		for _, line := range l.Line {
			if line.Start == nil {
				continue
			}
			out.Lines = append(out.Lines, music.LyricLine{Start: max(int64(*line.Start-l.Offset), 0), Text: line.Value})
		}
		if len(out.Lines) > 0 {
			return out
		}
	}
	return nil
}
