package tidal

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"bitchord/internal/music"
)

// levels are Tidal's audio qualities, best first. A track asked for at one
// that Tidal serves only in a way the player can't read is asked for again
// at the next.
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
	// errUnreadable is a manifest the player can't play from, such as DASH's.
	errUnreadable = errors.New("unreadable")
)

const (
	reasonEncrypted = "Tidal serves this song only encrypted, which can't be played here"
	reasonPreview   = "Tidal plays only a preview of this song on this account. Playing it in full needs a Tidal subscription."
	reasonNoFormat  = "Tidal serves this song in no format that can be played here"
)

// Stream asks Tidal how to play the track at the quality asked for, and
// takes what it grants: one unencrypted file the player reads. A level that
// only comes as segments falls back to the next below it.
func (s *Source) Stream(trackID, quality string) (*music.Stream, error) {
	from := slices.Index(levels, asked(quality))
	for _, level := range levels[from:] {
		var info playbackInfo
		err := s.get(s.v1+"/tracks/"+esc(trackID)+"/playbackinfopostpaywall", url.Values{
			"audioquality":      {level},
			"playbackmode":      {"STREAM"},
			"assetpresentation": {"FULL"},
		}, &info)
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) && ae.Status/100 == 4 {
				return nil, music.Fail(music.ErrUnavailable, ae.Message)
			}
			return nil, err
		}
		if info.AssetPresentation == "PREVIEW" {
			return nil, music.Fail(music.ErrUnavailable, reasonPreview)
		}
		st, codec, err := readManifest(info.ManifestMimeType, info.Manifest)
		if errors.Is(err, errEncrypted) {
			return nil, music.Fail(music.ErrUnavailable, reasonEncrypted)
		}
		if err != nil {
			continue
		}
		st.Quality = granted(info.AudioQuality, codec)
		st.Gain, st.Peak = info.TrackReplayGain, info.TrackPeakAmplitude
		if st.Gain == 0 && st.Peak == 0 {
			st.Gain, st.Peak = info.AlbumReplayGain, info.AlbumPeakAmplitude
		}
		return st, nil
	}
	return nil, music.Fail(music.ErrUnavailable, reasonNoFormat)
}

// granted is the app's name of the quality Tidal gave: lossless for what's
// coded so, whatever level was asked for.
func granted(level, codec string) string {
	switch {
	case codec == "flac" || codec == "alac":
		return "lossless"
	case level == "LOW":
		return "standard"
	}
	return "high"
}

// readManifest reads a manifest of Tidal's into the one file it names, and
// how that's coded.
func readManifest(mime, encoded string) (*music.Stream, string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, "", errUnreadable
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
			return nil, "", errUnreadable
		}
		if m.EncryptionType != "" && m.EncryptionType != "NONE" || m.KeyID != "" {
			return nil, "", errEncrypted
		}
		typ := fileType(m.MimeType, m.Codecs)
		if typ == "" || len(m.URLs) == 0 || m.URLs[0] == "" {
			return nil, "", errUnreadable
		}
		codec := strings.ToLower(m.Codecs)
		if codec == "" && typ == "flac" {
			codec = "flac"
		}
		return &music.Stream{URL: m.URLs[0], Type: typ}, codec, nil
	case dashManifest:
		text := string(data)
		if strings.Contains(text, "ContentProtection") || strings.Contains(text, "cenc:") {
			return nil, "", errEncrypted
		}
		return nil, "", errUnreadable
	}
	return nil, "", errUnreadable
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
