package apple

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

const (
	beaconBuild = "AppleMusic/1.0 Linux/0.0 model/Linux x86_64 build/2638.11.0-external"
	beaconAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:156.0) Gecko/20100101 Firefox/156.0"
	maxRecent   = 50
)

// --- Library & Likes ---

func (s *Source) Liked(offset int) (*music.Page, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	q := url.Values{
		"include[library-songs]": {"catalog,albums,artists"},
		"include[songs]":         {"artists,albums"},
		"fields[library-albums]": {"dateAdded"},
		"sort":                   {"-dateAdded"},
		"limit":                  {strconv.Itoa(defaultListPageSize)},
		"offset":                 {strconv.Itoa(offset)},
	}
	var ans wireAnswer
	if err := s.c.get("/me/library/songs", q, &ans); err != nil {
		return nil, err
	}
	sf := s.c.storefrontName()
	tracks := make([]music.Track, 0, len(ans.Data))
	for i := range ans.Data {
		if tr, ok := toLibraryTrack(&ans.Data[i], sf); ok {
			tracks = append(tracks, tr)
		}
	}
	more := ans.Next != "" && len(ans.Data) > 0
	return &music.Page{Tracks: tracks, More: more}, nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if !s.c.signedIn() || len(ids) == 0 {
		return out, nil
	}

	var catalogIDs, libraryIDs []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if isMine(id) {
			libraryIDs = append(libraryIDs, id)
		} else {
			catalogIDs = append(catalogIDs, id)
		}
	}

	for i := 0; i < len(catalogIDs); i += 100 {
		end := min(i+100, len(catalogIDs))
		q := url.Values{"ids": {strings.Join(catalogIDs[i:end], ",")}}
		var ans wireAnswer
		if err := s.c.get("/me/ratings/songs", q, &ans); err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		for _, r := range ans.Data {
			if r.Attributes.Value == 1 {
				out[r.ID] = true
			}
		}
	}

	for i := 0; i < len(libraryIDs); i += 100 {
		end := min(i+100, len(libraryIDs))
		q := url.Values{
			"ids[library-songs]":    {strings.Join(libraryIDs[i:end], ",")},
			"fields[library-songs]": {"personalRating"},
		}
		var ans wireAnswer
		if err := s.c.get("/me/library", q, &ans); err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		for _, r := range ans.Data {
			if r.Attributes.PersonalRating == 1 {
				out[r.ID] = true
			}
		}
	}
	return out, nil
}

func (s *Source) Like(id string, on bool) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	return s.favorite("songs", id, on)
}

func (s *Source) FollowArtist(id string, on bool) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	return s.favorite("artists", id, on)
}

func (s *Source) favorite(kind, id string, on bool) error {
	mine := isMine(id)
	if on && !mine && (kind == "songs" || kind == "albums") {
		if err := s.c.idempotent(http.MethodPost, "/me/library", url.Values{"ids[" + kind + "]": {id}}); err != nil {
			return err
		}
	}
	key := "ids[" + kind + "]"
	if mine {
		key = "ids[library-" + kind + "]"
	}
	method := http.MethodPost
	if !on {
		method = http.MethodDelete
	}
	return s.c.idempotent(method, "/me/favorites", url.Values{key: {id}})
}

// --- Saved Albums ---

func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	q := url.Values{
		"include":         {"catalog,artists"},
		"include[albums]": {"artists"},
		"limit":           {strconv.Itoa(defaultListPageSize)},
		"offset":          {strconv.Itoa(offset)},
	}
	var ans wireAnswer
	if err := s.c.get("/me/library/albums", q, &ans); err != nil {
		return nil, err
	}
	sf := s.c.storefrontName()
	albums := make([]music.Album, 0, len(ans.Data))
	for i := range ans.Data {
		if alb, ok := toLibraryAlbum(&ans.Data[i], sf); ok {
			albums = append(albums, alb)
		}
	}
	more := ans.Next != "" && len(ans.Data) > 0
	return &music.AlbumList{Albums: albums, More: more}, nil
}

func (s *Source) SaveAlbum(id string, on bool) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	if on {
		catID := id
		if isMine(id) {
			var err error
			catID, err = s.c.catalogCopy("albums", id)
			if err != nil {
				return err
			}
			if catID == "" {
				return nil
			}
		}
		return s.c.idempotent(http.MethodPost, "/me/library", url.Values{"ids[albums]": {catID}})
	}
	libID := id
	if !isMine(id) {
		var err error
		libID, err = s.c.mine("albums", id)
		if err != nil {
			return err
		}
		if libID == "" {
			return nil
		}
	}
	return s.c.del("/me/library/albums/"+url.PathEscape(libID), nil)
}

// --- Recent, Played (Recorder), & Scrobble (Play Activity Beacon) ---

func (s *Source) Recent() ([]music.Track, error) {
	if s.c.signedIn() {
		q := url.Values{
			"limit":          {"30"},
			"include[songs]": {"artists,albums"},
			"types":          {"songs"},
		}
		var ans wireAnswer
		if err := s.c.get("/me/recent/played/tracks", q, &ans); err == nil {
			sf := s.c.storefrontName()
			tracks := make([]music.Track, 0, len(ans.Data))
			for i := range ans.Data {
				if tr, ok := toTrack(&ans.Data[i], sf); ok {
					tracks = append(tracks, tr)
				}
			}
			if len(tracks) > 0 {
				return tracks, nil
			}
		}
	}
	s.mu.Lock()
	out := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	for i := range out {
		if out[i].Source == "" {
			out[i].Source = SourceID
		}
	}
	return out, nil
}

// Played records track in local recently-played history.
func (s *Source) Played(track music.Track) {
	if track.ID == "" {
		return
	}
	if track.Source == "" {
		track.Source = SourceID
	}
	s.mu.Lock()
	next := make([]music.Track, 0, min(len(s.recent)+1, maxRecent))
	next = append(next, track)
	for _, old := range s.recent {
		if old.ID != track.ID && len(next) < maxRecent {
			next = append(next, old)
		}
	}
	s.recent = next
	s.mu.Unlock()
	s.save()
}

// Scrobble reports a play to Apple Music's play activity service
// (universal-activity-service.itunes.apple.com/play) so plays sync to the
// account's Recently Played across Apple devices.
func (s *Source) Scrobble(track music.Track) {
	if !s.c.signedIn() || track.ID == "" || isMine(track.ID) {
		return
	}
	// Only numeric catalog IDs are accepted by Apple's play activity service.
	if _, err := strconv.ParseUint(track.ID, 10, 64); err != nil {
		return
	}
	tok, err := s.c.bearer.get()
	if err != nil {
		return
	}
	ut := s.c.getUserToken()
	if ut == "" {
		return
	}

	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	persistentID := hex.EncodeToString(rnd[:])

	item := map[string]any{
		"build-version":                  beaconBuild,
		"developer-token":                tok,
		"event-type":                     1,
		"event-reason-hint-type":         1,
		"type":                           1,
		"ids":                            map[string]string{"subscription-adam-id": track.ID},
		"internal-build":                 false,
		"media-type":                     0,
		"media-duration-in-milliseconds": track.Duration,
		"milliseconds-since-play":        1,
		"offline":                        false,
		"persistent-id":                  persistentID,
		"play-mode": map[string]int{
			"auto-play-mode":   1,
			"repeat-play-mode": 1,
			"shuffle-play-mode": 1,
		},
		"private-enabled":                false,
		"sb-enabled":                     true,
		"siri-initiated":                 false,
		"source-type":                    16,
		"start-position-in-milliseconds": 0,
		"store-front":                    s.c.storefrontName(),
		"user-agent":                     beaconAgent,
		"user-token":                     ut,
		"utc-offset-in-seconds":          0,
	}
	if track.Album.ID != "" && !isMine(track.Album.ID) {
		item["container-type"] = 3
		item["container-ids"] = map[string]string{"album-adam-id": track.Album.ID}
	}

	payload, err := json.Marshal(map[string]any{
		"client_id":  "JSCLIENT",
		"event_type": "JSPLAY",
		"data":       []any{item},
	})
	if err != nil {
		return
	}

	req, err := http.NewRequest(http.MethodPost, s.c.activityURL, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Music-User-Token", ut)
	req.Header.Set("Origin", playerOrigin)
	req.Header.Set("Referer", playerPage)
	req.Header.Set("Content-Type", "application/json")

	res, err := s.c.http.Do(req)
	if err == nil {
		res.Body.Close()
	}
}
