package apple

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

const (
	listenNowTypes = "activities,albums,apple-curators,artists,concerts,curators," +
		"editorial-items,library-albums,library-playlists,music-movies,music-videos,playlists," +
		"social-profiles,social-upsells,songs,stations,tv-episodes,tv-shows,uploaded-audios," +
		"uploaded-videos"

	listenNowShelves = "MusicCircleCoverShelf,MusicConcertsEmptyShelf,MusicCoverGrid," +
		"MusicCoverShelf,MusicNotesHeroShelf,MusicSocialCardShelf,MusicSuperHeroShelf"
)

// --- Home & Browse ---

func (s *Source) Home() (*music.Browse, error) {
	sf := s.c.storefrontName()
	var sections []music.Section

	if s.c.signedIn() {
		q := url.Values{
			"name":                {"listen-now"},
			"platform":            {"web"},
			"timezone":            {utcOffsetString()},
			"types":               {listenNowTypes},
			"with":                {"friendsMix,library,social"},
			"displayFilter[kind]": {listenNowShelves},
			"include[albums]":     {"artists"},
			"extend":              {"trackCount"},
		}
		var ans wireAnswer
		if err := s.c.get("/me/recommendations", q, &ans); err != nil {
			return nil, err
		}
		for i := range ans.Data {
			sec := groupToSection(&ans.Data[i], sf)
			if !sectionEmpty(&sec) {
				sections = append(sections, sec)
			}
		}
	}

	if len(sections) == 0 {
		chartSecs, err := s.chartSections("")
		if err != nil {
			return nil, err
		}
		sections = chartSecs
	}

	return &music.Browse{
		Title:    "Home",
		Sections: sections,
	}, nil
}

func (s *Source) Browse(page string) (*music.Browse, error) {
	switch {
	case page == "charts":
		secs, err := s.chartSections("")
		if err != nil {
			return nil, err
		}
		return &music.Browse{Title: "Charts", Sections: secs}, nil

	case page == "new":
		return s.editorsPage()

	case page == "genres":
		return s.genresPage()

	case strings.HasPrefix(page, "genre:"):
		genreID := strings.TrimPrefix(page, "genre:")
		return s.genrePage(genreID)

	case strings.HasPrefix(page, "shelf:"):
		shelfID := strings.TrimPrefix(page, "shelf:")
		return s.listenNowShelf(shelfID)

	default:
		return nil, music.ErrUnavailable
	}
}

func (s *Source) chartSections(genreID string) ([]music.Section, error) {
	q := url.Values{
		"types":           {"songs,albums,playlists"},
		"limit":           {"20"},
		"include[songs]":  {"artists,albums"},
		"include[albums]": {"artists"},
		"extend":          {"trackCount"},
	}
	if genreID != "" {
		q.Set("genre", genreID)
	}
	var ans wireAnswer
	if err := s.c.get(s.c.catalogPath("/charts"), q, &ans); err != nil {
		return nil, err
	}
	var charts wireChartsResults
	if len(ans.Results) > 0 {
		_ = json.Unmarshal(ans.Results, &charts)
	}
	sf := s.c.storefrontName()
	var out []music.Section

	var playlists []music.Playlist
	for _, rel := range charts.Playlists {
		for i := range rel.Data {
			if pl, ok := toPlaylist(&rel.Data[i], sf); ok {
				playlists = append(playlists, pl)
			}
		}
	}
	if len(playlists) > 0 {
		out = append(out, music.Section{Title: "Top Playlists", Playlists: playlists})
	}

	var albums []music.Album
	for _, rel := range charts.Albums {
		for i := range rel.Data {
			if alb, ok := toAlbum(&rel.Data[i], sf); ok {
				albums = append(albums, alb)
			}
		}
	}
	if len(albums) > 0 {
		out = append(out, music.Section{Title: "Top Albums", Albums: albums})
	}

	var tracks []music.Track
	for _, rel := range charts.Songs {
		for i := range rel.Data {
			if tr, ok := toTrack(&rel.Data[i], sf); ok {
				tracks = append(tracks, tr)
			}
		}
	}
	if len(tracks) > 0 {
		out = append(out, music.Section{Title: "Top Songs", Tracks: tracks})
	}
	return out, nil
}

func (s *Source) editorsPage() (*music.Browse, error) {
	sf := s.c.storefrontName()
	q := url.Values{
		"name":            {"music"},
		"platform":        {"web"},
		"art[url]":        {"f"},
		"include[albums]": {"artists"},
		"include[songs]":  {"artists,albums"},
	}
	var ans wireAnswer
	if err := s.c.get("/editorial/"+url.PathEscape(sf)+"/groupings", q, &ans); err != nil {
		return nil, err
	}
	var sections []music.Section
	if len(ans.Data) > 0 && len(ans.Data[0].Relationships.Tabs.Data) > 0 {
		shelves := ans.Data[0].Relationships.Tabs.Data[0].Relationships.Children.Data
		for i := range shelves {
			sh := &shelves[i]
			title := strings.TrimSpace(sh.Attributes.Name)
			sec := resourcesToSection(title, sh.Relationships.Contents.Data, sf)
			if !sectionEmpty(&sec) {
				sections = append(sections, sec)
			}
		}
	}
	return &music.Browse{Title: "New", Sections: sections}, nil
}

func (s *Source) genresPage() (*music.Browse, error) {
	q := url.Values{"limit": {"100"}}
	var ans wireAnswer
	if err := s.c.get(s.c.catalogPath("/genres"), q, &ans); err != nil {
		return nil, err
	}
	var links []music.Link
	for i := range ans.Data {
		g := &ans.Data[i]
		// Skip the root "Music" genre (no parentId).
		if g.Attributes.ParentID == "" || g.ID == "" || strings.TrimSpace(g.Attributes.Name) == "" {
			continue
		}
		links = append(links, music.Link{
			Title: strings.TrimSpace(g.Attributes.Name),
			Page:  "genre:" + g.ID,
		})
	}
	return &music.Browse{
		Title: "Genres",
		Sections: []music.Section{
			{Title: "Browse by Genre", Links: links},
		},
	}, nil
}

func (s *Source) genrePage(genreID string) (*music.Browse, error) {
	var ans wireAnswer
	title := "Genre"
	if err := s.c.get(s.c.catalogPath("/genres/"+url.PathEscape(genreID)), nil, &ans); err == nil && len(ans.Data) > 0 {
		if n := strings.TrimSpace(ans.Data[0].Attributes.Name); n != "" {
			title = n
		}
	}
	secs, err := s.chartSections(genreID)
	if err != nil {
		return nil, err
	}
	return &music.Browse{Title: title, Sections: secs}, nil
}

func (s *Source) listenNowShelf(shelfID string) (*music.Browse, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	q := url.Values{
		"name":                              {"listen-now"},
		"platform":                          {"web"},
		"timezone":                          {utcOffsetString()},
		"types":                             {listenNowTypes},
		"with":                              {"library"},
		"include[personal-recommendation]":  {"contents"},
		"limit[contents]":                   {"100"},
		"include[albums]":                   {"artists"},
		"extend":                            {"trackCount"},
	}
	var ans wireAnswer
	if err := s.c.get("/me/recommendations/"+url.PathEscape(shelfID)+"/view/see-all", q, &ans); err != nil {
		return nil, err
	}
	if len(ans.Data) == 0 {
		return nil, music.ErrUnavailable
	}
	sf := s.c.storefrontName()
	group := &ans.Data[0]
	title := recommendationTitle(group)

	var sections []music.Section
	var earlier []wireResource
	for i := range group.Relationships.Contents.Data {
		part := &group.Relationships.Contents.Data[i]
		if part.Type != "personal-recommendation" {
			continue
		}
		if subTitle := recommendationTitle(part); subTitle != "" {
			sec := resourcesToSection(subTitle, part.Relationships.Contents.Data, sf)
			if !sectionEmpty(&sec) {
				sections = append(sections, sec)
			}
		} else {
			earlier = append(earlier, part.Relationships.Contents.Data...)
		}
	}
	if len(sections) == 0 && len(earlier) == 0 {
		sec := resourcesToSection(title, group.Relationships.Contents.Data, sf)
		if !sectionEmpty(&sec) {
			sections = append(sections, sec)
		}
	} else if len(earlier) > 0 {
		sec := resourcesToSection("Earlier", earlier, sf)
		if !sectionEmpty(&sec) {
			sections = append(sections, sec)
		}
	}
	return &music.Browse{Title: title, Sections: sections}, nil
}

func recommendationTitle(g *wireResource) string {
	if g.Attributes.Title != nil && strings.TrimSpace(g.Attributes.Title.StringForDisplay) != "" {
		return strings.TrimSpace(g.Attributes.Title.StringForDisplay)
	}
	return strings.TrimSpace(g.Attributes.Name)
}

func groupToSection(g *wireResource, storefront string) music.Section {
	title := recommendationTitle(g)
	if title == "" {
		title = "For You"
	}
	sec := resourcesToSection(title, g.Relationships.Contents.Data, storefront)
	if g.Attributes.HasSeeAll && g.ID != "" {
		sec.MorePage = "shelf:" + g.ID
	}
	return sec
}

func resourcesToSection(title string, rows []wireResource, storefront string) music.Section {
	sec := music.Section{Title: title}
	for i := range rows {
		r := &rows[i]
		switch r.Type {
		case "songs":
			if tr, ok := toTrack(r, storefront); ok {
				sec.Tracks = append(sec.Tracks, tr)
			}
		case "library-songs":
			if tr, ok := toLibraryTrack(r, storefront); ok {
				sec.Tracks = append(sec.Tracks, tr)
			}
		case "albums":
			if alb, ok := toAlbum(r, storefront); ok {
				sec.Albums = append(sec.Albums, alb)
			}
		case "library-albums":
			if alb, ok := toLibraryAlbum(r, storefront); ok {
				sec.Albums = append(sec.Albums, alb)
			}
		case "artists":
			if ar, ok := toArtist(r, storefront); ok {
				sec.Artists = append(sec.Artists, ar)
			}
		case "playlists":
			if pl, ok := toPlaylist(r, storefront); ok {
				sec.Playlists = append(sec.Playlists, pl)
			}
		case "library-playlists":
			if pl, ok := toLibraryPlaylist(r, storefront); ok {
				sec.Playlists = append(sec.Playlists, pl)
			}
		case "stations":
			if st, ok := toStation(r); ok {
				sec.Stations = append(sec.Stations, st)
			}
		}
	}
	return sec
}

func sectionEmpty(sec *music.Section) bool {
	return len(sec.Tracks) == 0 && len(sec.Albums) == 0 && len(sec.Artists) == 0 &&
		len(sec.Playlists) == 0 && len(sec.Shows) == 0 && len(sec.Stations) == 0 && len(sec.Links) == 0
}

// --- Album & Artist ---

func (s *Source) Album(id string) (*music.AlbumPage, error) {
	var path string
	var q url.Values
	mine := isMine(id)
	if mine {
		if !s.c.signedIn() {
			return nil, music.ErrSignIn
		}
		path = "/me/library/albums/" + url.PathEscape(id)
		q = url.Values{
			"include":                {"tracks,catalog,artists"},
			"include[albums]":        {"artists"},
			"include[library-songs]": {"catalog,artists,albums"},
			"include[songs]":         {"artists,albums"},
		}
	} else {
		path = s.c.catalogPath("/albums/" + url.PathEscape(id))
		q = url.Values{
			"include":        {"tracks,artists"},
			"include[songs]": {"artists,albums"},
		}
	}

	var ans wireAnswer
	if err := s.c.get(path, q, &ans); err != nil {
		if isNotFound(err) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	if len(ans.Data) == 0 {
		return nil, music.ErrUnavailable
	}
	sf := s.c.storefrontName()
	row := &ans.Data[0]

	var alb music.Album
	var ok bool
	if mine {
		alb, ok = toLibraryAlbum(row, sf)
	} else {
		alb, ok = toAlbum(row, sf)
	}
	if !ok {
		return nil, music.ErrUnavailable
	}

	var tracks []music.Track
	for i := range row.Relationships.Tracks.Data {
		trRow := &row.Relationships.Tracks.Data[i]
		tr, ok := toPlaylistTrack(trRow, sf)
		if !ok {
			continue
		}
		if tr.Album.ID == "" {
			tr.Album.ID = alb.ID
		}
		if tr.Album.Name == "" {
			tr.Album.Name = alb.Name
		}
		if tr.Album.ImageURL == "" {
			tr.Album.ImageURL = alb.ImageURL
		}
		tracks = append(tracks, tr)
	}
	return &music.AlbumPage{Album: alb, Tracks: tracks}, nil
}

func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	sf := s.c.storefrontName()
	if isMine(id) {
		if !s.c.signedIn() {
			return nil, music.ErrSignIn
		}
		catID, err := s.c.catalogCopy("artists", id)
		if err != nil {
			return nil, err
		}
		if catID != "" {
			id = catID
		} else {
			return s.libraryArtistPage(id)
		}
	}

	q := url.Values{
		"views":           {"top-songs,full-albums,live-albums,compilation-albums,singles,latest-release"},
		"include[songs]":  {"artists,albums"},
		"include[albums]": {"artists"},
		"extend":          {"artistBio,editorialArtwork"},
	}
	var ans wireAnswer
	if err := s.c.get(s.c.catalogPath("/artists/"+url.PathEscape(id)), q, &ans); err != nil {
		if isNotFound(err) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	if len(ans.Data) == 0 {
		return nil, music.ErrUnavailable
	}
	row := &ans.Data[0]
	ar, ok := toArtist(row, sf)
	if !ok {
		return nil, music.ErrUnavailable
	}

	var tracks []music.Track
	for i := range row.Views.TopSongs.Data {
		if tr, ok := toTrack(&row.Views.TopSongs.Data[i], sf); ok {
			tracks = append(tracks, tr)
		}
	}

	seenAlbums := map[string]bool{}
	var albums []music.Album
	addAlbums := func(rel wireRelation) {
		for i := range rel.Data {
			if alb, ok := toAlbum(&rel.Data[i], sf); ok && !seenAlbums[alb.ID] {
				seenAlbums[alb.ID] = true
				albums = append(albums, alb)
			}
		}
	}
	addAlbums(row.Views.FullAlbums)
	addAlbums(row.Views.Singles)
	addAlbums(row.Views.LiveAlbums)
	addAlbums(row.Views.CompilationAlbums)

	return &music.ArtistPage{
		Artist: ar,
		Tracks: tracks,
		Albums: albums,
	}, nil
}

func (s *Source) libraryArtistPage(id string) (*music.ArtistPage, error) {
	q := url.Values{
		"include":                 {"catalog,albums"},
		"include[library-albums]": {"catalog,artists,tracks"},
		"include[albums]":         {"artists"},
	}
	var ans wireAnswer
	if err := s.c.get("/me/library/artists/"+url.PathEscape(id), q, &ans); err != nil {
		if isNotFound(err) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	if len(ans.Data) == 0 {
		return nil, music.ErrUnavailable
	}
	sf := s.c.storefrontName()
	row := &ans.Data[0]
	ar, ok := toArtist(row, sf)
	if !ok {
		return nil, music.ErrUnavailable
	}
	var albums []music.Album
	var tracks []music.Track
	for i := range row.Relationships.Albums.Data {
		albRow := &row.Relationships.Albums.Data[i]
		if alb, ok := toLibraryAlbum(albRow, sf); ok {
			albums = append(albums, alb)
		}
		for j := range albRow.Relationships.Tracks.Data {
			if tr, ok := toLibraryTrack(&albRow.Relationships.Tracks.Data[j], sf); ok {
				tracks = append(tracks, tr)
			}
		}
	}
	return &music.ArtistPage{Artist: ar, Tracks: tracks, Albums: albums}, nil
}

// --- Playlists & Mutations ---

func (s *Source) Playlists() ([]music.Playlist, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	sf := s.c.storefrontName()
	var out []music.Playlist
	for offset := 0; offset < 10000; offset += defaultListPageSize {
		q := url.Values{
			"extend": {"trackCount"},
			"limit":  {strconv.Itoa(defaultListPageSize)},
			"offset": {strconv.Itoa(offset)},
		}
		var ans wireAnswer
		if err := s.c.get("/me/library/playlists", q, &ans); err != nil {
			return nil, err
		}
		for i := range ans.Data {
			if pl, ok := toLibraryPlaylist(&ans.Data[i], sf); ok {
				out = append(out, pl)
			}
		}
		if ans.Next == "" || len(ans.Data) < defaultListPageSize {
			break
		}
	}
	return out, nil
}

func (s *Source) Playlist(id string) (*music.Playlist, error) {
	mine := isMine(id)
	var basePath string
	if mine {
		if !s.c.signedIn() {
			return nil, music.ErrSignIn
		}
		basePath = "/me/library/playlists/" + url.PathEscape(id)
	} else {
		basePath = s.c.catalogPath("/playlists/" + url.PathEscape(id))
	}

	var metaAns wireAnswer
	if err := s.c.get(basePath, url.Values{"extend": {"trackCount"}}, &metaAns); err != nil {
		if isNotFound(err) {
			return nil, music.ErrUnavailable
		}
		return nil, err
	}
	if len(metaAns.Data) == 0 {
		return nil, music.ErrUnavailable
	}
	sf := s.c.storefrontName()
	var pl music.Playlist
	var ok bool
	if mine {
		pl, ok = toLibraryPlaylist(&metaAns.Data[0], sf)
	} else {
		pl, ok = toPlaylist(&metaAns.Data[0], sf)
	}
	if !ok {
		return nil, music.ErrUnavailable
	}

	tracks, err := s.fetchPlaylistTracks(basePath + "/tracks")
	if err != nil {
		return nil, err
	}
	pl.Tracks = tracks
	if len(tracks) > pl.TrackCount {
		pl.TrackCount = len(tracks)
	}
	return &pl, nil
}

func (s *Source) fetchPlaylistTracks(tracksPath string) ([]music.Track, error) {
	sf := s.c.storefrontName()
	var out []music.Track
	for offset := 0; offset < 100000; offset += defaultListPageSize {
		q := url.Values{
			"limit":                  {strconv.Itoa(defaultListPageSize)},
			"offset":                 {strconv.Itoa(offset)},
			"include[songs]":         {"artists,albums"},
			"include[library-songs]": {"catalog,albums,artists"},
		}
		var ans wireAnswer
		if err := s.c.get(tracksPath, q, &ans); err != nil {
			// Apple responds 404 for an empty playlist's tracks relationship.
			if isNotFound(err) && offset == 0 {
				return nil, nil
			}
			return nil, err
		}
		for i := range ans.Data {
			if tr, ok := toPlaylistTrack(&ans.Data[i], sf); ok {
				out = append(out, tr)
			}
		}
		if ans.Next == "" || len(ans.Data) < defaultListPageSize {
			break
		}
	}
	return out, nil
}

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	body := map[string]any{
		"attributes": map[string]string{"name": name},
	}
	var ans wireAnswer
	if err := s.c.post("/me/library/playlists", nil, body, &ans); err != nil {
		return nil, err
	}
	if len(ans.Data) > 0 && ans.Data[0].ID != "" {
		if pl, ok := toLibraryPlaylist(&ans.Data[0], s.c.storefrontName()); ok {
			pl.Mine = true
			return &pl, nil
		}
		return &music.Playlist{ID: ans.Data[0].ID, Name: name, Owner: "You", Mine: true}, nil
	}
	return nil, errors.New("apple: created playlist had no ID in response")
}

func (s *Source) RenamePlaylist(id, name string) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	body := map[string]any{
		"attributes": map[string]string{"name": name},
	}
	return s.c.patch("/me/library/playlists/"+url.PathEscape(id), nil, body)
}

func (s *Source) DeletePlaylist(id string) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	return s.c.del("/me/library/playlists/"+url.PathEscape(id), nil)
}

func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	if len(trackIDs) == 0 {
		return nil
	}
	data := make([]map[string]string, 0, len(trackIDs))
	for _, tid := range trackIDs {
		kind := "songs"
		if isMine(tid) {
			kind = "library-songs"
		}
		data = append(data, map[string]string{"id": tid, "type": kind})
	}
	return s.c.post("/me/library/playlists/"+url.PathEscape(id)+"/tracks", nil, map[string]any{"data": data}, nil)
}

func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	if len(trackIDs) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, tid := range trackIDs {
		wanted[tid] = true
	}

	tracksPath := "/me/library/playlists/" + url.PathEscape(id) + "/tracks"
	var rowIDs []string
	for offset := 0; offset < 100000; offset += defaultListPageSize {
		q := url.Values{
			"limit":  {strconv.Itoa(defaultListPageSize)},
			"offset": {strconv.Itoa(offset)},
		}
		var ans wireAnswer
		if err := s.c.get(tracksPath, q, &ans); err != nil {
			return err
		}
		for i := range ans.Data {
			row := &ans.Data[i]
			if matchesPlaylistRow(row, wanted) && row.ID != "" {
				rowIDs = append(rowIDs, row.ID)
			}
		}
		if ans.Next == "" || len(ans.Data) < defaultListPageSize {
			break
		}
	}
	if len(rowIDs) == 0 {
		return errors.New("apple: track not found in playlist")
	}
	for _, rowID := range rowIDs {
		q := url.Values{
			"ids[library-songs]": {rowID},
			"mode":               {"all"},
		}
		if err := s.c.del(tracksPath, q); err != nil {
			return err
		}
	}
	return nil
}

func matchesPlaylistRow(row *wireResource, wanted map[string]bool) bool {
	if wanted[row.ID] {
		return true
	}
	if pp := row.Attributes.PlayParams; pp != nil {
		if wanted[pp.CatalogID] || wanted[pp.ReportingID] || wanted[pp.ID] {
			return true
		}
	}
	return false
}

func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	if !isMine(id) {
		return errors.New("apple: only library playlists can be reordered")
	}
	if from == to {
		return nil
	}
	tracksPath := "/me/library/playlists/" + url.PathEscape(id) + "/tracks"

	type plRow struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	var rows []plRow
	for offset := 0; offset < 100000; offset += defaultListPageSize {
		q := url.Values{
			"limit":  {strconv.Itoa(defaultListPageSize)},
			"offset": {strconv.Itoa(offset)},
		}
		var ans wireAnswer
		if err := s.c.get(tracksPath, q, &ans); err != nil {
			return err
		}
		for i := range ans.Data {
			r := &ans.Data[i]
			if r.ID == "" || r.Type == "" {
				return errors.New("apple: playlist row missing id or type")
			}
			rows = append(rows, plRow{ID: r.ID, Type: r.Type})
		}
		if ans.Next == "" || len(ans.Data) < defaultListPageSize {
			break
		}
	}
	if from < 0 || from >= len(rows) || to < 0 || to >= len(rows) {
		return fmt.Errorf("apple: move index out of range (%d -> %d of %d)", from, to, len(rows))
	}

	item := rows[from]
	rows = append(rows[:from], rows[from+1:]...)
	rows = append(rows[:to], append([]plRow{item}, rows[to:]...)...)

	return s.c.put(tracksPath, nil, map[string]any{"data": rows})
}

func (s *Source) SavePlaylist(id string, on bool) error {
	if !s.c.signedIn() {
		return music.ErrSignIn
	}
	if on {
		return s.c.post("/me/library", url.Values{"ids[playlists]": {id}}, nil, nil)
	}
	libID := id
	if !isMine(id) {
		var err error
		libID, err = s.c.mine("playlists", id)
		if err != nil {
			return err
		}
		if libID == "" {
			return nil
		}
	}
	return s.c.del("/me/library/playlists/"+url.PathEscape(libID), nil)
}
