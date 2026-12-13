package deezer

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"bitchord/internal/music"
)

const (
	searchPageSize  = 30
	discographySize = 1000
	topSongsSize    = 20
	appearancesSize = 100
	featuredRoleID  = 5
	flowPlaylistRds = 4
)

var (
	pageCards = []string{"album", "artist", "channel", "flow", "playlist", "smarttracklist", "track"}
	pageGrids = []string{
		"grid",
		"grid-preview-one",
		"grid-preview-two",
		"horizontal-grid",
		"item-highlight",
		"large-card",
		"long-card-horizontal-grid",
		"slideshow",
		"small-horizontal-grid",
	}
	pageLists = []string{"horizontal-list", "list"}
)

func pageSupport() map[string][]string {
	support := make(map[string][]string, len(pageGrids)+len(pageLists)+1)
	for _, layout := range pageGrids {
		support[layout] = pageCards
	}
	for _, layout := range pageLists {
		support[layout] = []string{"track"}
	}
	support["filterable-grid"] = []string{"flow"}
	return support
}

func (s *Source) ensureGatewayToken() (sessionState, error) {
	if s.c.hasARL() {
		return s.c.ensureSession()
	}
	st := s.c.snapshot()
	if st.apiToken != "" {
		return st, nil
	}
	if err := s.c.ping(); err != nil {
		return st, err
	}
	if err := s.c.refresh(); err != nil {
		return st, err
	}
	return s.c.snapshot(), nil
}

func (s *Source) pageGet(page string) (rawObj, sessionState, error) {
	st, err := s.ensureGatewayToken()
	if err != nil {
		return nil, st, err
	}
	raw, err := s.c.gw("page.get", map[string]any{
		"PAGE":    page,
		"VERSION": "2.5",
		"SUPPORT": pageSupport(),
		"LANG":    "en",
	})
	if err != nil {
		return nil, st, err
	}
	return asObj(raw), st, nil
}

func (s *Source) rememberFlows(flows []music.Station) {
	if len(flows) == 0 {
		return
	}
	s.mu.Lock()
	for _, fl := range flows {
		s.flows[fl.ID] = fl
	}
	s.mu.Unlock()
}

// Home returns Deezer's personalized home page (including Flow and mixes) when
// signed in, or public charts when anonymous.
func (s *Source) Home() (*music.Browse, error) {
	if s.c.hasARL() {
		page, st, err := s.pageGet("home")
		if err != nil {
			return nil, err
		}
		title := wirePlain(page, "title")
		sections, flows := parsePageSections(page, st.userID, st.loved, title)
		s.rememberFlows(flows)
		return &music.Browse{Title: title, Sections: sections}, nil
	}
	return s.publicChartHome()
}

func (s *Source) publicChartHome() (*music.Browse, error) {
	chart, err := s.c.public("/chart")
	if err != nil {
		return nil, err
	}
	var secs []music.Section
	if tracks := parseTrackList(asObj(chart["tracks"])); len(tracks) > 0 {
		secs = append(secs, music.Section{Title: "Top Tracks", Tracks: tracks})
	}
	if albObj := asObj(chart["albums"]); albObj != nil {
		var albums []music.Album
		for _, item := range asSlice(albObj["data"]) {
			if a, ok := parseAlbum(asObj(item)); ok {
				albums = append(albums, a)
			}
		}
		if len(albums) > 0 {
			secs = append(secs, music.Section{Title: "Top Albums", Albums: albums})
		}
	}
	if artObj := asObj(chart["artists"]); artObj != nil {
		var artists []music.Artist
		for _, item := range asSlice(artObj["data"]) {
			if a, ok := parseArtist(asObj(item)); ok {
				artists = append(artists, a)
			}
		}
		if len(artists) > 0 {
			secs = append(secs, music.Section{Title: "Top Artists", Artists: artists})
		}
	}
	if plObj := asObj(chart["playlists"]); plObj != nil {
		var playlists []music.Playlist
		for _, item := range asSlice(plObj["data"]) {
			if p, ok := parsePlaylist(asObj(item), "", ""); ok {
				playlists = append(playlists, p)
			}
		}
		if len(playlists) > 0 {
			secs = append(secs, music.Section{Title: "Top Playlists", Playlists: playlists})
		}
	}
	return &music.Browse{Title: "Home", Sections: secs}, nil
}

// Browse opens Explore (channels/explore), genre/channel pages, followed
// artists, smarttracklists, or any MorePage target returned by page.get.
func (s *Source) Browse(page string) (*music.Browse, error) {
	page = strings.TrimPrefix(strings.TrimSpace(page), "/")
	if page == "" {
		return nil, music.ErrUnsupported
	}
	switch {
	case page == followedPage:
		return s.followedArtistsBrowse()
	case page == "explore" || page == explorePage:
		return s.exploreBrowse()
	case strings.HasPrefix(page, smartPrefix):
		pl, err := s.smartTracklist(strings.TrimPrefix(page, smartPrefix))
		if err != nil {
			return nil, err
		}
		return &music.Browse{
			Title:       pl.Name,
			Description: pl.Description,
			ImageURL:    pl.ImageURL,
			Sections:    []music.Section{{Title: "Tracks", Tracks: pl.Tracks}},
		}, nil
	case strings.HasPrefix(page, "genre:"):
		return s.publicGenreBrowse(strings.TrimPrefix(page, "genre:"))
	default:
		res, st, err := s.pageGet(page)
		if err != nil {
			return nil, err
		}
		title := wirePlain(res, "title")
		sections, flows := parsePageSections(res, st.userID, st.loved, title)
		s.rememberFlows(flows)
		return &music.Browse{Title: title, Sections: sections}, nil
	}
}

func (s *Source) exploreBrowse() (*music.Browse, error) {
	if s.c.hasARL() {
		res, st, err := s.pageGet(explorePage)
		if err == nil {
			title := wirePlain(res, "title")
			if title == "" {
				title = "Explore"
			}
			sections, flows := parsePageSections(res, st.userID, st.loved, title)
			s.rememberFlows(flows)
			if len(sections) > 0 {
				return &music.Browse{Title: title, Sections: sections}, nil
			}
		}
	}
	// Public REST API fallback for Explore / genres.
	genres, err := s.c.public("/genre")
	if err != nil {
		return nil, err
	}
	var links []music.Link
	for _, item := range asSlice(genres["data"]) {
		g := asObj(item)
		id := wireIDOf(g, "id")
		name := wirePlain(g, "name")
		if id == "" || name == "" {
			continue
		}
		img := templatizeImage(wireStr(g, "picture_xl", "picture_big", "picture_medium"))
		links = append(links, music.Link{Title: name, ImageURL: img, Page: "genre:" + id})
	}
	return &music.Browse{
		Title:    "Explore",
		Sections: []music.Section{{Title: "Genres", Links: links}},
	}, nil
}

func (s *Source) publicGenreBrowse(genreID string) (*music.Browse, error) {
	genre, err := s.c.public("/genre/" + url.PathEscape(genreID))
	if err != nil {
		return nil, err
	}
	title := wirePlain(genre, "name")
	var secs []music.Section
	if artRes, err := s.c.public("/genre/" + url.PathEscape(genreID) + "/artists"); err == nil {
		var artists []music.Artist
		for _, item := range asSlice(artRes["data"]) {
			if a, ok := parseArtist(asObj(item)); ok {
				artists = append(artists, a)
			}
		}
		if len(artists) > 0 {
			secs = append(secs, music.Section{Title: "Artists", Artists: artists})
		}
	}
	return &music.Browse{Title: title, Sections: secs}, nil
}

func (s *Source) followedArtistsBrowse() (*music.Browse, error) {
	rows, _, err := s.profileTab("artists")
	if err != nil {
		return nil, err
	}
	var artists []music.Artist
	set := make(map[string]bool, len(rows))
	for _, row := range rows {
		if a, ok := parseArtist(asObj(row)); ok {
			a.Following = true
			set[a.ID] = true
			artists = append(artists, a)
		}
	}
	s.mu.Lock()
	s.followedArtists = set
	s.mu.Unlock()
	return &music.Browse{
		Title: "Followed Artists",
		Sections: []music.Section{{
			Title:   "Artists",
			Artists: artists,
			Empty:   "No followed artists yet",
		}},
	}, nil
}

// Search queries Deezer's public catalog for tracks, albums, artists, or playlists.
func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	var endpoint string
	switch kind {
	case music.SearchTracks:
		endpoint = "/search/track"
	case music.SearchAlbums:
		endpoint = "/search/album"
	case music.SearchArtists:
		endpoint = "/search/artist"
	case music.SearchPlaylists:
		endpoint = "/search/playlist"
	default:
		return nil, music.ErrUnsupported
	}
	path := fmt.Sprintf("%s?q=%s&index=%d&limit=%d",
		endpoint, url.QueryEscape(query), max(offset, 0), searchPageSize)
	page, err := s.c.public(path)
	if err != nil {
		return nil, err
	}

	res := &music.SearchResult{}
	rows := asSlice(page["data"])
	st := s.c.snapshot()
	for _, item := range rows {
		obj := asObj(item)
		switch kind {
		case music.SearchTracks:
			if t, ok := parseTrack(obj); ok {
				res.Tracks = append(res.Tracks, t)
			}
		case music.SearchAlbums:
			if a, ok := parseAlbum(obj); ok {
				res.Albums = append(res.Albums, a)
			}
		case music.SearchArtists:
			if a, ok := parseArtist(obj); ok {
				res.Artists = append(res.Artists, a)
			}
		case music.SearchPlaylists:
			if p, ok := parsePlaylist(obj, st.userID, st.loved); ok {
				res.Playlists = append(res.Playlists, p)
			}
		}
	}
	total, _ := wireInt(page, "total")
	res.More = res.Len() > 0 && (wireStr(page, "next") != "" || int64(offset+len(rows)) < total)
	return res, nil
}

// Suggest returns search suggestions for query.
func (s *Source) Suggest(query string) ([]string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if s.c.hasARL() {
		if _, err := s.c.ensureSession(); err == nil {
			if raw, err := s.c.gw("search_getSuggestedQueries", map[string]any{"QUERY": query}); err == nil {
				obj := asObj(raw)
				var out []string
				seen := map[string]bool{}
				for _, item := range asSlice(obj["SUGGESTION"]) {
					q := strings.TrimSpace(wirePlain(asObj(item), "QUERY", "query"))
					if q != "" && !seen[strings.ToLower(q)] {
						seen[strings.ToLower(q)] = true
						out = append(out, q)
					}
				}
				if len(out) > 0 {
					return out, nil
				}
			}
		}
	}
	page, err := s.c.public("/search?q=" + url.QueryEscape(query) + "&limit=10")
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	add := func(cand string) {
		cand = strings.TrimSpace(cand)
		low := strings.ToLower(cand)
		if cand == "" || seen[low] || len(out) >= 10 {
			return
		}
		seen[low] = true
		out = append(out, cand)
	}
	for _, t := range parseTrackList(page) {
		add(t.Name)
		if len(t.Artists) > 0 {
			add(t.Artists[0].Name)
		}
	}
	return out, nil
}

// Album returns album metadata and its complete tracklist.
func (s *Source) Album(id string) (*music.AlbumPage, error) {
	if id == "" {
		return nil, music.ErrUnavailable
	}
	var (
		detail rawObj
		detErr error
		tracks []music.Track
		trErr  error
		wg     sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		detail, detErr = s.c.public("/album/" + url.PathEscape(id))
	}()
	go func() {
		defer wg.Done()
		tracks, trErr = s.albumTracks(id)
	}()
	wg.Wait()

	if detErr != nil {
		if errors.Is(detErr, errMissing) {
			return nil, music.ErrUnavailable
		}
		return nil, detErr
	}
	album, ok := parseAlbum(detail)
	if !ok {
		return nil, music.ErrUnavailable
	}
	if trErr != nil || len(tracks) == 0 {
		tracks = parseTrackList(asObj(detail["tracks"]))
	}
	for i := range tracks {
		if tracks[i].Album.ID == "" {
			tracks[i].Album.ID = album.ID
		}
		if tracks[i].Album.Name == "" {
			tracks[i].Album.Name = album.Name
		}
		if tracks[i].Album.ImageURL == "" {
			tracks[i].Album.ImageURL = album.ImageURL
		}
		if tracks[i].Album.Released == "" {
			tracks[i].Album.Released = album.Released
		}
		if tracks[i].Album.URL == "" {
			tracks[i].Album.URL = album.URL
		}
	}
	album.Saved = s.isAlbumSaved(album.ID)
	return &music.AlbumPage{Album: album, Tracks: tracks}, nil
}

func (s *Source) albumTracks(albumID string) ([]music.Track, error) {
	var all []music.Track
	offset := 0
	for {
		path := fmt.Sprintf("/album/%s/tracks?index=%d&limit=%d",
			url.PathEscape(albumID), offset, discographySize)
		page, err := s.c.public(path)
		if err != nil {
			return nil, err
		}
		rows := asSlice(page["data"])
		all = append(all, parseTrackList(page)...)
		offset += len(rows)
		total, _ := wireInt(page, "total")
		if len(rows) == 0 || int64(offset) >= total {
			return all, nil
		}
	}
}

// Artist returns an artist's profile, top tracks, discography, and featured
// appearances.
func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	if id == "" {
		return nil, music.ErrUnavailable
	}
	escID := url.PathEscape(id)
	var (
		detail     rawObj
		detErr     error
		topPage    rawObj
		albumsPage rawObj
		appearsRaw any
		wg         sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		detail, detErr = s.c.public("/artist/" + escID)
	}()
	go func() {
		defer wg.Done()
		topPage, _ = s.c.public("/artist/" + escID + "/top?limit=" + strconv.Itoa(topSongsSize))
	}()
	go func() {
		defer wg.Done()
		albumsPage, _ = s.c.public("/artist/" + escID + "/albums?limit=" + strconv.Itoa(discographySize))
	}()
	if s.c.hasARL() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.c.ensureSession(); err == nil {
				appearsRaw, _ = s.c.gw("album.getDiscography", map[string]any{
					"art_id":           id,
					"discography_mode": "all",
					"filter_role_id":   []int{featuredRoleID},
					"nb":               appearancesSize,
					"nb_songs":         0,
					"start":            0,
				})
			}
		}()
	}
	wg.Wait()

	if detErr != nil {
		if errors.Is(detErr, errMissing) {
			return nil, music.ErrUnavailable
		}
		return nil, detErr
	}
	artist, ok := parseArtist(detail)
	if !ok {
		return nil, music.ErrUnavailable
	}
	if banner := wireStr(detail, "picture_xl"); banner != "" {
		artist.Banner = templatizeImage(banner)
	}
	artist.Following = s.isArtistFollowed(artist.ID)

	topTracks := parseTrackList(topPage)

	var albums []music.Album
	seenID := map[string]bool{}
	seenTitle := map[string]bool{}
	for _, item := range asSlice(albumsPage["data"]) {
		a, ok := parseAlbum(asObj(item))
		if !ok || seenID[a.ID] {
			continue
		}
		if len(a.Artists) == 0 {
			a.Artists = []music.Artist{{ID: artist.ID, Name: artist.Name, URL: artist.URL}}
		}
		seenID[a.ID] = true
		seenTitle[strings.ToLower(a.Name)] = true
		albums = append(albums, a)
	}
	if appearsObj := asObj(appearsRaw); appearsObj != nil {
		for _, item := range asSlice(appearsObj["data"]) {
			a, ok := parseAlbum(asObj(item))
			if !ok || seenID[a.ID] {
				continue
			}
			key := strings.ToLower(a.Name) + "\x00" + strings.ToLower(artistNames(a.Artists))
			if seenTitle[key] {
				continue
			}
			seenID[a.ID] = true
			seenTitle[key] = true
			albums = append(albums, a)
		}
	}

	return &music.ArtistPage{
		Artist: artist,
		Tracks: topTracks,
		Albums: albums,
	}, nil
}

func artistNames(artists []music.Artist) string {
	names := make([]string, len(artists))
	for i, a := range artists {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}

// Playlist loads a regular playlist, a smarttracklist, or a Flow as a tracklist.
func (s *Source) Playlist(id string) (*music.Playlist, error) {
	if smartID, ok := strings.CutPrefix(id, smartPrefix); ok {
		return s.smartTracklist(smartID)
	}
	if cfg, ok := strings.CutPrefix(id, flowPrefix); ok {
		return s.flowPlaylist(cfg)
	}
	if id == "" {
		return nil, music.ErrUnavailable
	}

	if s.c.hasARL() {
		st, err := s.c.ensureSession()
		if err != nil {
			return nil, err
		}
		raw, err := s.c.gw("deezer.pagePlaylist", map[string]any{
			"playlist_id": id,
			"start":       0,
			"nb":          libraryPageSize,
			"lang":        "en",
			"tab":         0,
			"tags":        true,
			"header":      true,
		})
		if err != nil {
			return nil, err
		}
		res := asObj(raw)
		data := asObj(res["DATA"])
		songs := asObj(res["SONGS"])
		tracks := parseTrackList(songs)
		fetched := len(asSlice(songs["data"]))
		total, _ := wireInt(songs, "total")
		for int64(fetched) < total {
			pageRaw, err := s.c.gw("playlist.getSongs", map[string]any{
				"playlist_id": id,
				"start":       fetched,
				"nb":          libraryPageSize,
			})
			if err != nil {
				return nil, err
			}
			pageObj := asObj(pageRaw)
			rows := asSlice(pageObj["data"])
			if len(rows) == 0 {
				break
			}
			fetched += len(rows)
			tracks = append(tracks, parseTrackList(pageObj)...)
		}
		pl, ok := parsePlaylist(data, st.userID, st.loved)
		if !ok {
			return nil, music.ErrUnavailable
		}
		pl.Tracks = tracks
		if pl.TrackCount == 0 {
			pl.TrackCount = len(tracks)
		}
		if !pl.Mine {
			pl.Saved = s.isPlaylistSaved(pl.ID)
		}
		if pl.ImageURL == "" {
			for _, t := range tracks {
				if t.Album.ImageURL != "" {
					pl.ImageURL = t.Album.ImageURL
					break
				}
			}
		}
		return &pl, nil
	}

	// Anonymous fallback via public REST API.
	detail, err := s.c.public("/playlist/" + url.PathEscape(id))
	if err != nil {
		if errors.Is(err, errMissing) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	pl, ok := parsePlaylist(detail, "", "")
	if !ok {
		return nil, music.ErrUnavailable
	}
	tracks := parseTrackList(asObj(detail["tracks"]))
	if len(tracks) == 0 || len(tracks) < pl.TrackCount {
		if all, err := s.publicPlaylistTracks(id); err == nil && len(all) > len(tracks) {
			tracks = all
		}
	}
	pl.Tracks = tracks
	if pl.TrackCount == 0 {
		pl.TrackCount = len(tracks)
	}
	return &pl, nil
}

func (s *Source) publicPlaylistTracks(id string) ([]music.Track, error) {
	var all []music.Track
	offset := 0
	for {
		path := fmt.Sprintf("/playlist/%s/tracks?index=%d&limit=%d",
			url.PathEscape(id), offset, discographySize)
		page, err := s.c.public(path)
		if err != nil {
			return nil, err
		}
		rows := asSlice(page["data"])
		all = append(all, parseTrackList(page)...)
		offset += len(rows)
		total, _ := wireInt(page, "total")
		if len(rows) == 0 || int64(offset) >= total {
			return all, nil
		}
	}
}

func (s *Source) smartTracklist(smartID string) (*music.Playlist, error) {
	if _, err := s.ensureGatewayToken(); err != nil {
		return nil, err
	}
	raw, err := s.c.gw("deezer.pageSmartTracklist", map[string]any{
		"SMARTTRACKLIST_ID": smartID,
		"start":             0,
		"nb":                libraryPageSize,
	})
	if err != nil {
		return nil, err
	}
	res := asObj(raw)
	pl, ok := parseSmartTracklist(asObj(res["DATA"]))
	if !ok {
		return nil, music.ErrUnavailable
	}
	tracks := parseTrackList(asObj(res["SONGS"]))
	pl.Tracks = tracks
	pl.TrackCount = len(tracks)
	if pl.ImageURL == "" {
		for _, t := range tracks {
			if t.Album.ImageURL != "" {
				pl.ImageURL = t.Album.ImageURL
				break
			}
		}
	}
	return &pl, nil
}

func (s *Source) flowPlaylist(config string) (*music.Playlist, error) {
	st, err := s.c.ensureSession()
	if err != nil {
		return nil, err
	}
	if config == "" {
		config = "default"
	}
	seen := map[string]bool{}
	var tracks []music.Track
	var lastErr error
	for range flowPlaylistRds {
		raw, err := s.c.gw("radio.getUserRadio", map[string]any{
			"user_id":   st.userID,
			"config_id": config,
		})
		if err != nil {
			lastErr = err
			continue
		}
		for _, t := range parseTrackList(asObj(raw)) {
			if !seen[t.ID] {
				seen[t.ID] = true
				tracks = append(tracks, t)
			}
		}
	}
	if len(tracks) == 0 && lastErr != nil {
		return nil, lastErr
	}
	id := flowPrefix + config
	pl := music.Playlist{
		ID:         id,
		Name:       "Flow",
		Owner:      "Deezer",
		Tracks:     tracks,
		TrackCount: len(tracks),
	}
	s.mu.Lock()
	if known, ok := s.flows[id]; ok {
		pl.Name = known.Name
		pl.Description = known.Description
		pl.ImageURL = known.ImageURL
	}
	s.mu.Unlock()
	if pl.ImageURL == "" {
		for _, t := range tracks {
			if t.Album.ImageURL != "" {
				pl.ImageURL = t.Album.ImageURL
				break
			}
		}
	}
	return &pl, nil
}

// Lyrics fetches synced or unsynced lyrics and songwriters via song.getLyrics.
func (s *Source) Lyrics(id string) (*music.Lyrics, error) {
	if id == "" || strings.HasPrefix(id, "-") {
		return nil, music.ErrUnavailable
	}
	if _, err := s.ensureGatewayToken(); err != nil {
		return nil, err
	}
	raw, err := s.c.gw("song.getLyrics", map[string]any{"sng_id": id})
	if err != nil {
		var ge *gwError
		if errors.As(err, &ge) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	l, ok := parseLyrics(asObj(raw))
	if !ok {
		return nil, music.ErrUnavailable
	}
	return l, nil
}
