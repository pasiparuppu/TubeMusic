package jellyfin

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"

	"bitchord/internal/music"
)

// capOf is the most bit rate, in bits a second, a quality allows: none for
// lossless, or one the app doesn't know.
func capOf(quality string) int {
	switch quality {
	case "standard":
		return 128000
	case "high":
		return 320000
	}
	return 0
}

// playable is the type the app plays a file of the container and codec as,
// or "" if it can't.
func playable(container, codec string) string {
	codec = strings.ToLower(codec)
	for _, c := range strings.Split(strings.ToLower(container), ",") {
		switch strings.TrimSpace(c) {
		case "mp3":
			return "mp3"
		case "flac":
			return "flac"
		case "wav":
			return "wav"
		case "aac", "adts":
			return "aac"
		case "ogg", "oga":
			if codec == "" || codec == "vorbis" {
				return "ogg"
			}
			return ""
		case "m4a", "mp4", "mov", "m4b":
			if codec == "" || codec == "aac" || codec == "alac" || codec == "flac" {
				return "m4a"
			}
			return ""
		}
	}
	return ""
}

// lossless says the codec loses nothing.
func lossless(codec string) bool {
	codec = strings.ToLower(codec)
	switch codec {
	case "flac", "alac", "ape", "wavpack", "tta", "mlp", "truehd":
		return true
	}
	return strings.HasPrefix(codec, "pcm") || strings.HasPrefix(codec, "dsd")
}

// grade is the quality a stream of the codec and bit rate plays at.
func grade(codec string, bitRate int) string {
	switch {
	case lossless(codec):
		return "lossless"
	case bitRate == 0 || bitRate >= 256000:
		return "high"
	}
	return "standard"
}

// plan is how a track is fetched: its file as it is, or made over.
type plan struct {
	direct  bool
	typ     string // the type of what comes
	codec   string // what's asked of a conversion
	bitRate int    // bits a second
}

// choose plans a track's stream: the file as it is if the app plays it and
// it's within the quality's bit rate, else FLAC of a lossless file the app
// can't play when nothing less is asked, else MP3.
func choose(src mediaSource, quality string) plan {
	codec := ""
	for _, ms := range src.MediaStreams {
		if strings.EqualFold(ms.Type, "Audio") {
			codec = ms.Codec
			if src.Bitrate == 0 {
				src.Bitrate = ms.BitRate
			}
			break
		}
	}
	limit := capOf(quality)
	if typ := playable(src.Container, codec); typ != "" && (limit == 0 || src.Bitrate == 0 || src.Bitrate <= limit) {
		return plan{direct: true, typ: typ, codec: codec, bitRate: src.Bitrate}
	}
	if limit == 0 && lossless(codec) {
		return plan{typ: "flac", codec: "flac"}
	}
	if limit == 0 {
		limit = 320000
	}
	return plan{typ: "mp3", codec: "mp3", bitRate: limit}
}

// Stream answers the file as it is where the app plays it within the
// quality asked, and a conversion by the server otherwise.
func (s *Source) Stream(id, quality string) (*music.Stream, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	list, err := c.items(url.Values{"Ids": {id}, "Fields": {"MediaSources"}})
	if err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, music.ErrUnavailable
	}
	it := list.Items[0]
	var src mediaSource
	if len(it.MediaSources) > 0 {
		src = it.MediaSources[0]
	} else {
		src.Container = it.Container
	}
	p := choose(src, quality)
	st := &music.Stream{
		Type:    p.typ,
		Quality: grade(p.codec, p.bitRate),
		BitRate: p.bitRate / 1000,
		Headers: map[string]string{"Authorization": c.header()},
	}
	if it.NormalizationGain != nil {
		st.Gain = *it.NormalizationGain
	}
	path := c.server + "/Audio/" + url.PathEscape(id)
	if p.direct {
		st.URL = path + "/stream?static=true"
		st.Size = src.Size
		return st, nil
	}
	// universal sends the file as it is if it's already what's asked, under
	// the bit rate, and converts it otherwise: what comes is of the type
	// asked either way.
	q := c.user()
	q.Set("deviceId", c.deviceID)
	q.Set("container", p.codec)
	q.Set("transcodingContainer", p.codec)
	q.Set("audioCodec", p.codec)
	q.Set("transcodingProtocol", "http")
	if p.bitRate > 0 {
		q.Set("maxStreamingBitrate", strconv.Itoa(p.bitRate))
		q.Set("audioBitRate", strconv.Itoa(p.bitRate))
	}
	st.URL = path + "/universal?" + q.Encode()
	return st, nil
}

// lyricsAnswer is what the server keeps of a track's words.
type lyricsAnswer struct {
	Metadata struct{ Offset int64 }
	Lyrics   []struct {
		Text  string
		Start *int64
		Cues  []struct {
			Position, EndPosition int
			Start                 int64
			End                   *int64
		}
	}
}

// Lyrics are those the server has of a track, from a file beside it, its
// tags or a plugin of the server's: none from a server older than 10.9.
func (s *Source) Lyrics(id string) (*music.Lyrics, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	var ans lyricsAnswer
	err = c.do("GET", "/Audio/"+url.PathEscape(id)+"/Lyrics", nil, nil, &ans)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return lyricsOf(ans), nil
}

// lyricsOf makes the server's lyrics the app's: timed lines, with their
// words where the file times them, or plain text.
func lyricsOf(ans lyricsAnswer) *music.Lyrics {
	if len(ans.Lyrics) == 0 {
		return nil
	}
	ms := func(ticks int64) int64 { return max(0, (ticks+ans.Metadata.Offset)/ticksPerMs) }
	if ans.Lyrics[0].Start == nil {
		var text []string
		for _, l := range ans.Lyrics {
			text = append(text, l.Text)
		}
		return &music.Lyrics{LRC: strings.Join(text, "\n")}
	}
	out := &music.Lyrics{}
	for _, l := range ans.Lyrics {
		if l.Start == nil {
			continue
		}
		line := music.LyricLine{Start: ms(*l.Start), Text: l.Text}
		units := utf16.Encode([]rune(l.Text))
		for _, cue := range l.Cues {
			from, to := cue.Position, cue.EndPosition
			if from < 0 || to > len(units) || from >= to {
				continue
			}
			w := music.LyricWord{Start: ms(cue.Start), Text: string(utf16.Decode(units[from:to]))}
			if cue.End != nil {
				w.End = ms(*cue.End)
			}
			line.Words = append(line.Words, w)
		}
		// A word without an end ends where the next starts.
		for i := range line.Words {
			if line.Words[i].End == 0 && i+1 < len(line.Words) {
				line.Words[i].End = line.Words[i+1].Start
			}
		}
		if n := len(line.Words); n > 0 && line.Words[n-1].End == 0 {
			line.Words = nil
		}
		out.Lines = append(out.Lines, line)
	}
	for i := range out.Lines {
		if i+1 < len(out.Lines) {
			out.Lines[i].End = out.Lines[i+1].Start
		}
	}
	return out
}

// What Jellyfin doesn't do here.

func (s *Source) LikeEpisode(string, bool) error                   { return music.ErrUnsupported }
func (s *Source) SavePlaylist(string, bool) error                  { return music.ErrUnsupported }
func (s *Source) Shows() ([]music.Show, error)                     { return nil, music.ErrUnsupported }
func (s *Source) Show(string, int) (*music.ShowPage, error)        { return nil, music.ErrUnsupported }
func (s *Source) SubscribeShow(string, bool) error                 { return music.ErrUnsupported }
func (s *Source) Comments(string, int) (*music.CommentPage, error) { return nil, music.ErrUnsupported }
func (s *Source) LikeComment(string, string, bool) error           { return music.ErrUnsupported }
func (s *Source) PostComment(string, string) (*music.Comment, error) {
	return nil, music.ErrUnsupported
}
func (s *Source) RemotePlay([]string, int, int64) error    { return music.ErrUnsupported }
func (s *Source) RemotePause() error                       { return music.ErrUnsupported }
func (s *Source) RemoteResume() error                      { return music.ErrUnsupported }
func (s *Source) RemoteSeek(int64) error                   { return music.ErrUnsupported }
func (s *Source) RemoteVolume(int) error                   { return music.ErrUnsupported }
func (s *Source) RemoteState() (*music.RemoteState, error) { return nil, music.ErrUnsupported }
func (s *Source) RemoteDevices() ([]music.Device, error)   { return nil, music.ErrUnsupported }
func (s *Source) RemoteUse(string) error                   { return music.ErrUnsupported }
