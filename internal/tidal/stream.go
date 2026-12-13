package tidal

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"bitchord/internal/music"
)

// levels are Tidal's audio qualities, best first. A track Tidal serves at
// one in a way that can't be played here is asked for again at the next.
var levels = []string{"HI_RES_LOSSLESS", "LOSSLESS", "HIGH", "LOW"}

// asked is the level of Tidal's the app's quality setting asks for.
func asked(quality string) string {
	switch quality {
	case "standard", "low":
		return "LOW"
	case "lossless":
		return "LOSSLESS"
	case "hires", "hi-res", "hi_res":
		return "HI_RES_LOSSLESS"
	}
	return "HIGH"
}

// playbackInfo is what Tidal answers of how to play a track.
type playbackInfo struct {
	AssetPresentation  string  `json:"assetPresentation"`
	AudioQuality       string  `json:"audioQuality"`
	ManifestMimeType   string  `json:"manifestMimeType"`
	Manifest           string  `json:"manifest"`
	BitDepth           int     `json:"bitDepth"`
	SampleRate         int     `json:"sampleRate"`
	TrackReplayGain    float64 `json:"trackReplayGain"`
	TrackPeakAmplitude float64 `json:"trackPeakAmplitude"`
	AlbumReplayGain    float64 `json:"albumReplayGain"`
	AlbumPeakAmplitude float64 `json:"albumPeakAmplitude"`
}

const (
	btsManifest  = "application/vnd.tidal.bts"
	dashManifest = "application/dash+xml"
)

var (
	// errEncrypted is a manifest of protected audio, which is never played.
	errEncrypted = errors.New("encrypted")
	// errUnreadable is a manifest of audio the player can't decode.
	errUnreadable = errors.New("unreadable")
)

const (
	reasonEncrypted = "Tidal serves this song only encrypted, which can't be played here"
	reasonPreview   = "Tidal plays only a preview of this song on this account. Playing it in full needs a Tidal subscription."
	reasonNoFormat  = "Tidal serves this song in no format that can be played here"
)

func (s *Source) playback(trackID, level string) (playbackInfo, error) {
	var info playbackInfo
	err := s.get(s.v1+"/tracks/"+esc(trackID)+"/playbackinfopostpaywall", url.Values{
		"audioquality":      {level},
		"playbackmode":      {"STREAM"},
		"assetpresentation": {"FULL"},
	}, &info)
	return info, err
}

// Stream asks Tidal how to play the track at the quality asked for, and
// takes what it grants unencrypted: one file, or the segments of one, which
// the source serves as one file itself. What can't be played here is asked
// for again at the next level down.
func (s *Source) Stream(trackID, quality string) (*music.Stream, error) {
	from := slices.Index(levels, asked(quality))
	tried, encrypted := 0, 0
	for _, level := range levels[from:] {
		info, err := s.playback(trackID, level)
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status/100 == 4 && ae.Status != http.StatusTooManyRequests {
				return nil, music.Fail(music.ErrUnavailable, ae.Message)
			}
			return nil, err
		}
		if info.AssetPresentation == "PREVIEW" {
			return nil, music.Fail(music.ErrUnavailable, reasonPreview)
		}
		tried++
		m, err := readManifest(info.ManifestMimeType, info.Manifest)
		if errors.Is(err, errEncrypted) {
			encrypted++
			continue
		}
		if err != nil {
			continue
		}
		st := &music.Stream{URL: m.url, Type: m.typ, Quality: granted(info.AudioQuality, m.codec)}
		if m.url == "" {
			st.URL, err = s.loopback.add(&segmented{track: trackID, level: level, codec: m.codec, init: m.init, media: m.media})
			if err != nil {
				return nil, err
			}
		}
		st.Gain, st.Peak = info.TrackReplayGain, info.TrackPeakAmplitude
		if st.Gain == 0 && st.Peak == 0 {
			st.Gain, st.Peak = info.AlbumReplayGain, info.AlbumPeakAmplitude
		}
		return st, nil
	}
	if tried > 0 && encrypted == tried {
		return nil, music.Fail(music.ErrUnavailable, reasonEncrypted)
	}
	return nil, music.Fail(music.ErrUnavailable, reasonNoFormat)
}

// granted is the app's name of the quality Tidal gave: lossless for what's
// coded so, hi-res included, whatever level was asked for.
func granted(level, codec string) string {
	switch {
	case codec == "flac" || codec == "alac":
		return "lossless"
	case level == "LOW":
		return "standard"
	}
	return "high"
}

// manifest is where a track's audio is: one file, or an init segment and
// media segments that make one.
type manifest struct {
	url   string
	init  string
	media []string
	typ   string
	codec string
}

// readManifest reads a manifest of Tidal's.
func readManifest(mime, encoded string) (*manifest, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, errUnreadable
	}
	switch mime {
	case btsManifest:
		var m struct {
			MimeType       string   `json:"mimeType"`
			Codecs         string   `json:"codecs"`
			EncryptionType string   `json:"encryptionType"`
			KeyID          string   `json:"keyId"`
			URLs           []string `json:"urls"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, errUnreadable
		}
		if m.EncryptionType != "" && m.EncryptionType != "NONE" || m.KeyID != "" {
			return nil, errEncrypted
		}
		typ := fileType(m.MimeType, m.Codecs)
		if typ == "" || len(m.URLs) == 0 || m.URLs[0] == "" {
			return nil, errUnreadable
		}
		codec := strings.ToLower(m.Codecs)
		if codec == "" && typ == "flac" {
			codec = "flac"
		}
		return &manifest{url: m.URLs[0], typ: typ, codec: codec}, nil
	case dashManifest:
		text := string(data)
		if strings.Contains(text, "ContentProtection") || strings.Contains(text, "cenc:") {
			return nil, errEncrypted
		}
		m, err := readMPD(data)
		if err != nil || m.codec == "" || fileType("audio/mp4", m.codec) != "m4a" {
			return nil, errUnreadable
		}
		return m, nil
	}
	return nil, errUnreadable
}

// fileType is the player's name of a file's format, or "" for one it can't
// decode, such as Dolby's.
func fileType(mime, codecs string) string {
	codec := strings.ToLower(codecs)
	known := codec == "" || codec == "flac" || codec == "alac" || strings.HasPrefix(codec, "mp4a.40.") || codec == "mp3"
	if !known {
		return ""
	}
	switch strings.ToLower(mime) {
	case "audio/flac", "audio/x-flac":
		return "flac"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		if codec == "mp3" {
			return ""
		}
		return "m4a"
	case "audio/aac", "audio/aacp":
		return "aac"
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	}
	switch {
	case codec == "flac":
		return "flac"
	case codec == "alac", strings.HasPrefix(codec, "mp4a.40."):
		return "m4a"
	case codec == "mp3":
		return "mp3"
	}
	return ""
}
