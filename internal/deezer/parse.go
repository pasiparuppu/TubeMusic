package deezer

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// SourceID is the ID Deezer tracks carry.
const SourceID = "deezer"

const (
	smartPrefix       = "smarttracklist:"
	flowPrefix        = "flow:"
	trackRadioPrefix  = "track:"
	artistRadioPrefix = "artist:"
	explorePage       = "channels/explore"
	followedPage      = "artists"
)

// rawObj is a generic JSON object decoded lazily so tolerant helpers can read
// both gateway SCREAMING_SNAKE and public REST snake_case responses.
type rawObj map[string]any

func asObj(v any) rawObj {
	if m, ok := v.(map[string]any); ok {
		return rawObj(m)
	}
	if m, ok := v.(rawObj); ok {
		return m
	}
	return nil
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

// wireID reads a numeric or string ID. Zero and empty mean absent; negative IDs
// (user-uploaded tracks) preserve their sign.
func wireID(v any) string {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" || s == "0" {
			return ""
		}
		return s
	case json.Number:
		s := strings.TrimSpace(x.String())
		if s == "" || s == "0" {
			return ""
		}
		return s
	case float64:
		n := int64(x)
		if n == 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	case int64:
		if x == 0 {
			return ""
		}
		return strconv.FormatInt(x, 10)
	case int:
		if x == 0 {
			return ""
		}
		return strconv.Itoa(x)
	}
	return ""
}

func wireIDOf(m rawObj, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if id := wireID(v); id != "" {
				return id
			}
		}
	}
	return ""
}

func wireStr(m rawObj, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func wirePlain(m rawObj, keys ...string) string {
	if s := wireStr(m, keys...); s != "" {
		return html.UnescapeString(s)
	}
	return ""
}

func wireInt(m rawObj, keys ...string) (int64, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return n, true
			}
			if f, err := x.Float64(); err == nil {
				return int64(f), true
			}
		case float64:
			return int64(x), true
		case int64:
			return x, true
		case int:
			return int64(x), true
		case string:
			if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func wireFloat(m rawObj, keys ...string) (float64, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case json.Number:
			if f, err := x.Float64(); err == nil {
				return f, true
			}
		case float64:
			return x, true
		case int64:
			return float64(x), true
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func wireBool(m rawObj, keys ...string) (bool, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case bool:
			return x, true
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return n != 0, true
			}
		case float64:
			return x != 0, true
		case string:
			s := strings.ToLower(strings.TrimSpace(x))
			if s == "1" || s == "true" {
				return true, true
			}
			if s == "0" || s == "false" {
				return false, true
			}
		}
	}
	return false, false
}

func wireTruthy(m rawObj, keys ...string) bool {
	b, _ := wireBool(m, keys...)
	return b
}

// isHash reports whether v is a Deezer image hash (hex string or hyphen-joined
// collage of hex hashes).
func isHash(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return false
	}
	for _, part := range strings.Split(v, "-") {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// imageTemplate returns a Deezer CDN cover/picture URL with the {size}
// placeholder so TubeMusic requests the exact display size needed.
func imageTemplate(kind, md5 string) string {
	md5 = strings.TrimSpace(md5)
	if !isHash(md5) {
		return ""
	}
	return fmt.Sprintf("https://cdn-images.dzcdn.net/images/%s/%s/{size}x{size}-000000-80-0-0.jpg", kind, md5)
}

var dzSquareSizeRe = regexp.MustCompile(`(https://(?:cdn-images|e-cdns-images)\.dzcdn\.net/images/[^/]+/[^/]+/)(\d+)x(\d+)(-[^/]+\.jpg)$`)

// templatizeImage replaces fixed square dimensions on Deezer CDN image URLs
// with {size}x{size}.
func templatizeImage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m := dzSquareSizeRe.FindStringSubmatch(raw); m != nil && m[2] == m[3] {
		return m[1] + "{size}x{size}" + m[4]
	}
	return raw
}

func coverURL(m rawObj) string {
	if u := imageTemplate("cover", wireStr(m, "md5_image", "ALB_PICTURE", "picture")); u != "" {
		return u
	}
	return templatizeImage(wireStr(m, "cover_xl", "cover_big", "cover_medium", "picture_xl", "picture_big", "picture_medium"))
}

func artistImageURL(m rawObj) string {
	if u := imageTemplate("artist", wireStr(m, "ART_PICTURE", "picture")); u != "" {
		return u
	}
	return templatizeImage(wireStr(m, "picture_xl", "picture_big", "picture_medium"))
}

func userImageURL(m rawObj) string {
	if u := imageTemplate("user", wireStr(m, "USER_PICTURE", "picture")); u != "" {
		return u
	}
	return templatizeImage(wireStr(m, "picture_xl", "picture_big", "picture_medium"))
}

func shareURL(kind, id string) string {
	if id == "" || strings.HasPrefix(id, smartPrefix) || strings.HasPrefix(id, flowPrefix) || strings.HasPrefix(id, "-") {
		return ""
	}
	return "https://www.deezer.com/" + kind + "/" + url.PathEscape(id)
}

func versionedTitle(title, version string) string {
	version = strings.TrimSpace(version)
	if version != "" && !strings.Contains(title, version) {
		return strings.TrimSpace(title + " " + version)
	}
	return title
}

func parseArtistsOf(m rawObj) []music.Artist {
	// 1. Gateway ARTISTS or public API contributors.
	for _, key := range []string{"ARTISTS", "contributors"} {
		if arr := asSlice(m[key]); len(arr) > 0 {
			var out []music.Artist
			for _, item := range arr {
				a := asObj(item)
				if a == nil {
					continue
				}
				name := wirePlain(a, "ART_NAME", "name")
				if name == "" {
					continue
				}
				id := wireIDOf(a, "ART_ID", "id")
				out = append(out, music.Artist{
					ID:       id,
					Name:     name,
					ImageURL: artistImageURL(a),
					URL:      shareURL("artist", id),
				})
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	// 2. Gateway SNG_CONTRIBUTORS.main_artist / mainartist.
	if contrib := asObj(m["SNG_CONTRIBUTORS"]); contrib != nil {
		arr := asSlice(contrib["main_artist"])
		if len(arr) == 0 {
			arr = asSlice(contrib["mainartist"])
		}
		if len(arr) > 0 {
			var names []string
			for _, item := range arr {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					names = append(names, html.UnescapeString(strings.TrimSpace(s)))
				}
			}
			if len(names) > 0 {
				artID := wireIDOf(m, "ART_ID")
				out := make([]music.Artist, len(names))
				for i, name := range names {
					id := ""
					if len(names) == 1 {
						id = artID
					}
					out[i] = music.Artist{ID: id, Name: name, URL: shareURL("artist", id)}
				}
				return out
			}
		}
	}
	// 3. Public API single artist object.
	if a := asObj(m["artist"]); a != nil {
		if name := wirePlain(a, "name"); name != "" {
			id := wireIDOf(a, "id")
			return []music.Artist{{
				ID:       id,
				Name:     name,
				ImageURL: artistImageURL(a),
				URL:      shareURL("artist", id),
			}}
		}
	}
	// 4. Flat gateway ART_NAME / ART_ID.
	if name := wirePlain(m, "ART_NAME", "artist_name"); name != "" {
		id := wireIDOf(m, "ART_ID")
		return []music.Artist{{
			ID:       id,
			Name:     name,
			ImageURL: artistImageURL(m),
			URL:      shareURL("artist", id),
		}}
	}
	return nil
}

func parseTrack(m rawObj) (music.Track, bool) {
	if m == nil {
		return music.Track{}, false
	}
	id := wireIDOf(m, "SNG_ID", "id")
	if id == "" {
		return music.Track{}, false
	}
	name := versionedTitle(
		wirePlain(m, "SNG_TITLE", "title", "TITLE"),
		wirePlain(m, "VERSION", "title_version"),
	)
	artists := parseArtistsOf(m)
	albObj := asObj(m["album"])
	albID := wireIDOf(albObj, "id")
	if albID == "" {
		albID = wireIDOf(m, "ALB_ID")
	}
	albName := wirePlain(albObj, "title")
	if albName == "" {
		albName = wirePlain(m, "ALB_TITLE")
	}
	albCover := coverURL(albObj)
	if albCover == "" {
		albCover = coverURL(m)
	}
	released := wireStr(m, "PHYSICAL_RELEASE_DATE", "release_date")
	if released == "" {
		released = wireStr(albObj, "release_date")
	}
	durSecs, _ := wireInt(m, "DURATION", "duration")

	unavailable := false
	if r, ok := m["readable"].(bool); ok && !r {
		unavailable = true
	}

	return music.Track{
		ID:      id,
		Source:  SourceID,
		Name:    name,
		Artists: artists,
		Album: music.Album{
			ID:       albID,
			Name:     albName,
			ImageURL: albCover,
			Released: released,
			URL:      shareURL("album", albID),
		},
		Duration:    durSecs * 1000,
		URL:         shareURL("track", id),
		Unavailable: unavailable,
		Explicit:    wireTruthy(m, "explicit_lyrics", "EXPLICIT_LYRICS"),
	}, true
}

func parseTrackList(m rawObj) []music.Track {
	if m == nil {
		return nil
	}
	arr := asSlice(m["data"])
	if len(arr) == 0 {
		return nil
	}
	out := make([]music.Track, 0, len(arr))
	for _, item := range arr {
		if t, ok := parseTrack(asObj(item)); ok {
			out = append(out, t)
		}
	}
	return out
}

func parseAlbum(m rawObj) (music.Album, bool) {
	if m == nil {
		return music.Album{}, false
	}
	id := wireIDOf(m, "ALB_ID", "id")
	if id == "" {
		return music.Album{}, false
	}
	return music.Album{
		ID:       id,
		Name:     wirePlain(m, "ALB_TITLE", "title"),
		ImageURL: coverURL(m),
		Artists:  parseArtistsOf(m),
		Released: wireStr(m, "release_date", "PHYSICAL_RELEASE_DATE", "DIGITAL_RELEASE_DATE"),
		URL:      shareURL("album", id),
	}, true
}

func parseArtist(m rawObj) (music.Artist, bool) {
	if m == nil {
		return music.Artist{}, false
	}
	id := wireIDOf(m, "ART_ID", "id")
	if id == "" {
		return music.Artist{}, false
	}
	return music.Artist{
		ID:       id,
		Name:     wirePlain(m, "ART_NAME", "name"),
		ImageURL: artistImageURL(m),
		URL:      shareURL("artist", id),
	}, true
}

func parsePlaylist(m rawObj, userID, lovedID string) (music.Playlist, bool) {
	if m == nil {
		return music.Playlist{}, false
	}
	id := wireIDOf(m, "PLAYLIST_ID", "id")
	if id == "" {
		return music.Playlist{}, false
	}
	creator := asObj(m["creator"])
	if creator == nil {
		creator = asObj(m["user"])
	}
	owner := wirePlain(m, "PARENT_USERNAME", "CREATOR_NAME")
	if owner == "" {
		owner = wirePlain(creator, "name")
	}
	ownerID := wireIDOf(m, "PARENT_USER_ID")
	if ownerID == "" {
		ownerID = wireIDOf(creator, "id")
	}
	picType := wireStr(m, "PICTURE_TYPE")
	if picType == "" {
		picType = "playlist"
	}
	img := imageTemplate(picType, wireStr(m, "PLAYLIST_PICTURE", "picture"))
	if img == "" {
		img = templatizeImage(wireStr(m, "picture_xl", "picture_big", "picture_medium"))
	}
	count, _ := wireInt(m, "NB_SONG", "nb_tracks")
	mine := ownerID != "" && userID != "" && ownerID == userID
	fixed := (lovedID != "" && id == lovedID) || wireTruthy(m, "IS_LOVED_TRACK") || wireStr(m, "TYPE") == "loved"
	if fixed {
		mine = true
	}
	return music.Playlist{
		ID:          id,
		Name:        wirePlain(m, "TITLE", "title"),
		ImageURL:    img,
		Description: wirePlain(m, "DESCRIPTION", "description"),
		Owner:       owner,
		TrackCount:  int(count),
		Mine:        mine,
		Saved:       !mine && userID != "",
		Fixed:       fixed,
		URL:         shareURL("playlist", id),
	}, true
}

func parseSmartTracklist(m rawObj) (music.Playlist, bool) {
	if m == nil {
		return music.Playlist{}, false
	}
	smartID := wireStr(m, "SMARTTRACKLIST_ID")
	if smartID == "" {
		return music.Playlist{}, false
	}
	name := undatedTitle(wirePlain(m, "AUTO_GENERATED_TITLE"))
	if name == "" {
		name = wirePlain(m, "TITLE")
	}
	if name == "" {
		name = smartID
	}
	var img string
	if cov := asObj(m["COVER"]); cov != nil {
		kind := wireStr(cov, "TYPE")
		if kind == "" {
			kind = "cover"
		}
		img = imageTemplate(kind, wireStr(cov, "MD5"))
	}
	count, _ := wireInt(m, "NB_SONG")
	return music.Playlist{
		ID:          smartPrefix + smartID,
		Name:        name,
		ImageURL:    img,
		Description: wirePlain(m, "SUBTITLE", "DESCRIPTION"),
		Owner:       "Deezer",
		TrackCount:  int(count),
	}, true
}

// undatedTitle strips trailing " - 31.10.2026" date suffixes from Deezer's
// auto-generated daily mix titles.
func undatedTitle(title string) string {
	title = strings.TrimSpace(title)
	idx := strings.LastIndex(title, " - ")
	if idx < 0 {
		return title
	}
	date := title[idx+3:]
	hasDigit := false
	for i := 0; i < len(date); i++ {
		c := date[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c != '.' && c != '/' && c != '-' {
			return title
		}
	}
	if hasDigit {
		return strings.TrimSpace(title[:idx])
	}
	return title
}

func cardPicture(item rawObj) string {
	pics := asSlice(item["pictures"])
	if len(pics) > 0 {
		if first := asObj(pics[0]); first != nil {
			kind := wireStr(first, "type")
			if kind == "" {
				kind = "cover"
			}
			if u := imageTemplate(kind, wireStr(first, "md5")); u != "" {
				return u
			}
		}
	}
	return ""
}

func parseFlowStation(item rawObj) (music.Station, bool) {
	if item == nil {
		return music.Station{}, false
	}
	data := asObj(item["data"])
	config := wireStr(item, "id")
	if config == "" {
		config = wireStr(data, "id")
	}
	if config == "" {
		return music.Station{}, false
	}
	name := wirePlain(item, "title")
	if name == "" {
		name = wirePlain(data, "title")
	}
	if name == "" {
		name = "Flow"
	}
	desc := wirePlain(item, "subtitle")
	if desc == "" {
		desc = wirePlain(data, "subtitle")
	}
	return music.Station{
		ID:          flowPrefix + config,
		Name:        name,
		Description: desc,
		ImageURL:    cardPicture(item),
	}, true
}

func parseChannelLink(item rawObj) (music.Link, bool) {
	if item == nil {
		return music.Link{}, false
	}
	target := strings.TrimPrefix(wireStr(item, "target"), "/")
	if !strings.HasPrefix(target, "channels/") {
		return music.Link{}, false
	}
	if target == "channels/podcasts" {
		return music.Link{}, false
	}
	data := asObj(item["data"])
	title := wirePlain(item, "title")
	if title == "" {
		title = wirePlain(data, "title", "name")
	}
	if title == "" {
		return music.Link{}, false
	}
	img := cardPicture(item)
	if img == "" {
		if linked := asObj(item["image_linked_item"]); linked != nil {
			kind := wireStr(linked, "type")
			if kind == "" {
				kind = "playlist"
			}
			img = imageTemplate(kind, wireStr(linked, "md5"))
		}
	}
	return music.Link{
		Title:    title,
		Subtitle: wirePlain(item, "subtitle"),
		ImageURL: img,
		Page:     target,
	}, true
}

// parsePageSections turns a gateway page.get result into TubeMusic sections,
// also returning any Flow stations discovered so Stations() can list them.
func parsePageSections(page rawObj, userID, lovedID, fallbackTitle string) ([]music.Section, []music.Station) {
	rawSections := asSlice(page["sections"])
	var sections []music.Section
	var flows []music.Station

	for _, rs := range rawSections {
		sObj := asObj(rs)
		if sObj == nil {
			continue
		}
		items := asSlice(sObj["items"])
		if len(items) == 0 {
			continue
		}
		// Skip podcast channel sections (same rule as Sonora).
		isTalkSection := false
		for _, it := range items {
			if obj := asObj(it); obj != nil {
				if linked := asObj(obj["image_linked_item"]); linked != nil && wireStr(linked, "type") == "talk" {
					isTalkSection = true
					break
				}
			}
		}
		if isTalkSection {
			continue
		}

		title := wirePlain(sObj, "title")
		if title == "" {
			title = fallbackTitle
		}
		sec := music.Section{
			Title:    title,
			Subtitle: wirePlain(sObj, "subtitle"),
		}
		if target := strings.TrimPrefix(wireStr(sObj, "target"), "/"); target != "" &&
			(strings.HasPrefix(target, "channels/") || strings.HasPrefix(target, "page/") || wireTruthy(sObj, "has_more_items")) {
			sec.MorePage = target
		}

		for _, it := range items {
			item := asObj(it)
			if item == nil {
				continue
			}
			kind := wireStr(item, "type")
			data := asObj(item["data"])
			switch kind {
			case "track":
				if t, ok := parseTrack(data); ok {
					sec.Tracks = append(sec.Tracks, t)
				}
			case "album":
				if a, ok := parseAlbum(data); ok {
					sec.Albums = append(sec.Albums, a)
				}
			case "artist":
				if a, ok := parseArtist(data); ok {
					sec.Artists = append(sec.Artists, a)
				}
			case "playlist":
				if p, ok := parsePlaylist(data, userID, lovedID); ok {
					sec.Playlists = append(sec.Playlists, p)
				}
			case "smarttracklist":
				if p, ok := parseSmartTracklist(data); ok {
					sec.Playlists = append(sec.Playlists, p)
				}
			case "flow":
				if st, ok := parseFlowStation(item); ok {
					sec.Stations = append(sec.Stations, st)
					flows = append(flows, st)
				}
			case "channel":
				if l, ok := parseChannelLink(item); ok {
					sec.Links = append(sec.Links, l)
				}
			}
		}

		if len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists)+len(sec.Stations)+len(sec.Links) > 0 {
			sections = append(sections, sec)
		}
	}
	return sections, flows
}

// parseLyrics converts song.getLyrics results into music.Lyrics.
func parseLyrics(res rawObj) (*music.Lyrics, bool) {
	if res == nil {
		return nil, false
	}
	out := &music.Lyrics{}
	if writers := wirePlain(res, "LYRICS_WRITERS"); writers != "" {
		for _, w := range strings.Split(writers, ",") {
			if w = strings.TrimSpace(w); w != "" {
				out.Writers = append(out.Writers, w)
			}
		}
	}
	if syncArr := asSlice(res["LYRICS_SYNC_JSON"]); len(syncArr) > 0 {
		for _, entry := range syncArr {
			obj := asObj(entry)
			if obj == nil {
				continue
			}
			text := strings.TrimSpace(wirePlain(obj, "line"))
			if text == "" {
				continue
			}
			startMs, ok := wireInt(obj, "milliseconds")
			if !ok {
				startMs, ok = parseLRCTimestamp(wireStr(obj, "lrc_timestamp"))
			}
			if !ok {
				continue
			}
			line := music.LyricLine{
				Start: startMs,
				Text:  text,
			}
			if dur, hasDur := wireInt(obj, "duration"); hasDur && dur > 0 {
				line.End = startMs + dur
			}
			out.Lines = append(out.Lines, line)
		}
	}
	if len(out.Lines) == 0 {
		text := strings.TrimSpace(wirePlain(res, "LYRICS_TEXT"))
		if text == "" {
			return nil, false
		}
		out.LRC = text
	}
	return out, true
}

var lrcStampRe = regexp.MustCompile(`\[(\d+):(\d+)(?:[.:](\d+))?\]`)

func parseLRCTimestamp(s string) (int64, bool) {
	m := lrcStampRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	mins, _ := strconv.ParseInt(m[1], 10, 64)
	secs, _ := strconv.ParseInt(m[2], 10, 64)
	var ms int64
	if m[3] != "" {
		f := m[3]
		for len(f) < 3 {
			f += "0"
		}
		if len(f) > 3 {
			f = f[:3]
		}
		ms, _ = strconv.ParseInt(f, 10, 64)
	}
	return (mins*60+secs)*1000 + ms, true
}
