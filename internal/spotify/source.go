package spotify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"bitchord/internal/music"
)

// SourceID identifies the Spotify music source in TubeMusic.
const SourceID = "spotify"

const (
	browsePage    = "browse"
	followedPage  = "followed"
	genrePrefix   = "genre:"
	profilePrefix = "profile:"

	trackRadio    = "track:"
	artistRadio   = "artist:"
	albumRadio    = "album:"
	playlistRadio = "playlist:"

	searchLimit = 25
	pageLimit   = 50
	radioLimit  = 50
	favCacheTTL = 2 * time.Minute
)

// Source implements music.Source for Spotify using pure-Go spclient protobuf
// endpoints and Spotify's Access Point protocol for authorized in-memory
// playback decryption.
type Source struct {
	dir     string
	openURL func(string) error

	clientID      string
	authURL       string
	tokenURL      string
	discoverURL   string
	testScheme    string
	allowAnyHost  bool
	throttlePause time.Duration

	http      *http.Client
	mediaHTTP *http.Client
	ap        *apManager
	loopback  *streamLoopback

	renew  sync.Mutex
	discMu sync.Mutex

	mu           sync.Mutex
	sess         *session
	deviceID     string
	redirectURI  string
	displayName  string
	discovered   *discovered
	show         func(music.SignInPrompt)
	cancelSignIn context.CancelFunc
	recent       []music.Track
	radios       map[string]*radioState
	favs         *favoritesCache
}

type radioState struct {
	seen map[string]bool
	done bool
}

type favoritesCache struct {
	tracks  map[string]bool
	albums  map[string]bool
	artists map[string]bool
	fetched time.Time
}

// New constructs a Spotify source storing session state in dir.
func New(dir string, openURL func(string) error) (*Source, error) {
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s := &Source{
		dir:           dir,
		openURL:       openURL,
		clientID:      defaultClientID,
		authURL:       defaultAuthURL,
		tokenURL:      defaultTokenURL,
		discoverURL:   defaultDiscoverURL,
		throttlePause: 2 * time.Second,
		http:          &http.Client{Timeout: 20 * time.Second, CheckRedirect: noRedirect},
		mediaHTTP:     &http.Client{Timeout: 0},
		ap:            &apManager{},
		radios:        make(map[string]*radioState),
	}
	s.loopback = newStreamLoopback(s)
	s.loadState()
	return s, nil
}

func (s *Source) Info() music.Info {
	return music.Info{
		ID:       SourceID,
		Name:     "Spotify",
		Playback: music.PlaybackStream,
		// Download is strictly false: decrypted audio is for in-memory playback only.
		Download: false,
		Settings: []music.Setting{
			{
				Key:   "redirectUri",
				Label: "Redirect URI",
				Help:  "Loopback OAuth redirect URI (default: " + defaultRedirectURI + ")",
			},
		},
		Navigation: []music.NavItem{
			{Builtin: "home"},
			{Title: "Browse", Page: browsePage, Icon: "star"},
			{Builtin: "stations"},
			{Builtin: "liked"},
			{Builtin: "savedAlbums"},
			{Title: "Artists", Page: followedPage, Icon: "artist"},
		},
	}
}

var can = map[string]bool{
	"signIn": true, "signOut": true, "account": true,
	"search": true, "home": true, "browse": true,
	"album": true, "artist": true, "playlist": true, "playlists": true,
	"liked": true, "recent": true, "isLiked": true, "like": true,
	"createPlaylist": true, "renamePlaylist": true, "deletePlaylist": true,
	"addToPlaylist": true, "removeFromPlaylist": true, "movePlaylistTrack": true, "savePlaylist": true,
	"followArtist": true, "saveAlbum": true, "savedAlbums": true,
	"stations": true, "stationNext": true,
	"lyrics": true, "stream": true,
}

func (s *Source) Can(what string) bool { return can[what] }

func (s *Source) Setting(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "redirectUri" {
		return s.redirectURI
	}
	return ""
}

func (s *Source) SetSetting(key, value string) error {
	if key != "redirectUri" {
		return nil
	}
	v := strings.TrimSpace(value)
	if v != "" {
		if _, _, err := parseLoopbackRedirect(v); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.redirectURI = v
	s.mu.Unlock()
	s.saveState()
	return nil
}

// OnSignInPrompt registers the UI callback invoked during OAuth sign-in.
func (s *Source) OnSignInPrompt(show func(music.SignInPrompt)) {
	s.mu.Lock()
	s.show = show
	s.mu.Unlock()
}

// Account returns the currently signed-in Spotify account, or nil if signed out.
func (s *Source) Account() (*music.Account, error) {
	user, err := s.username()
	if err != nil {
		return nil, nil
	}
	ctx := context.Background()
	uri := prefixUser + user
	data, err := s.extendedMetadata(ctx, []metaReq{{uri: uri, kinds: []int32{extUserProfile}}})
	if errors.Is(err, music.ErrSignIn) {
		return nil, nil
	}
	name := user
	avatar := ""
	if err == nil {
		if raw, ok := data[metaKey{kind: extUserProfile, uri: uri}]; ok {
			if p, derr := decodeIdentityProfile(raw); derr == nil {
				if p.name != "" {
					name = p.name
				}
				avatar = p.avatar
			}
		}
	}
	s.mu.Lock()
	s.displayName = name
	s.mu.Unlock()
	return &music.Account{
		ID:       user,
		Name:     name,
		ImageURL: avatar,
		Page:     profilePrefix + user,
	}, nil
}

// Search queries Spotify SearchView v3 for tracks, albums, artists, or playlists.
func (s *Source) Search(query string, kind music.SearchKind, offset int) (*music.SearchResult, error) {
	if _, err := s.username(); err != nil {
		return nil, err
	}
	entityType := ""
	switch kind {
	case music.SearchTracks:
		entityType = "track"
	case music.SearchAlbums:
		entityType = "album"
	case music.SearchArtists:
		entityType = "artist"
	case music.SearchPlaylists:
		entityType = "playlist"
	default:
		return nil, music.ErrUnsupported
	}
	query = strings.TrimSpace(query)
	if query == "" || offset > 0 {
		return &music.SearchResult{}, nil
	}
	ctx := context.Background()
	hits, err := s.searchView(ctx, query, entityType, searchLimit)
	if err != nil {
		return nil, err
	}
	res := &music.SearchResult{}
	switch kind {
	case music.SearchTracks:
		var uris []string
		for _, h := range hits {
			if strings.HasPrefix(h.uri, prefixTrack) {
				uris = append(uris, h.uri)
			}
		}
		tracks, err := s.hydrateTracks(ctx, uris)
		if err != nil {
			return nil, err
		}
		res.Tracks = tracks
	case music.SearchAlbums:
		for _, h := range hits {
			if h.album == nil {
				continue
			}
			// Filter out audiobooks (5) and podcasts (6) like Sonora search.rs.
			if h.album.albumType == 5 || h.album.albumType == 6 {
				continue
			}
			id, ok := strings.CutPrefix(h.uri, prefixAlbum)
			if !ok || id == "" {
				continue
			}
			released := ""
			if h.album.releaseISO != "" {
				released = strings.Split(h.album.releaseISO, "T")[0]
			} else if h.album.releaseSec > 0 {
				released = time.Unix(h.album.releaseSec, 0).UTC().Format("2006-01-02")
			} else if h.album.releaseYear > 0 {
				released = fmt.Sprintf("%04d", h.album.releaseYear)
			}
			artists := h.album.artists
			if len(artists) == 0 && h.album.artistNames != "" {
				artists = []music.Artist{{Name: h.album.artistNames}}
			}
			res.Albums = append(res.Albums, music.Album{
				ID:       id,
				Name:     cmp.Or(h.name, "Unknown"),
				ImageURL: playlistImageURL(h.imageURI),
				Artists:  artists,
				Released: released,
				URL:      shareURL("album", id),
			})
		}
	case music.SearchArtists:
		for _, h := range hits {
			id, ok := strings.CutPrefix(h.uri, prefixArtist)
			if !ok || id == "" {
				continue
			}
			res.Artists = append(res.Artists, music.Artist{
				ID:       id,
				Name:     cmp.Or(h.name, "Unknown"),
				ImageURL: playlistImageURL(h.imageURI),
				URL:      shareURL("artist", id),
			})
		}
	case music.SearchPlaylists:
		for _, h := range hits {
			if h.playlist == nil {
				continue
			}
			id, ok := strings.CutPrefix(h.uri, prefixPlaylist)
			if !ok || id == "" {
				continue
			}
			res.Playlists = append(res.Playlists, music.Playlist{
				ID:         id,
				Name:       cmp.Or(h.name, "Unknown"),
				ImageURL:   playlistImageURL(h.imageURI),
				Owner:      h.playlist.ownerName,
				TrackCount: h.playlist.trackCount,
				URL:        shareURL("playlist", id),
			})
		}
	}
	return res, nil
}

func (s *Source) Suggest(string) ([]string, error) { return nil, music.ErrUnsupported }

// Home loads personalized Casita shelves and shortcuts, supplemented with Made For You.
func (s *Source) Home() (*music.Browse, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	tz := "UTC"
	if loc := time.Now().Location().String(); loc != "" && loc != "Local" {
		tz = loc
	}
	raw, err := s.spGet(ctx, epHome+"?timezone="+urlEscapeQuery(tz), http.Header{})
	if err != nil {
		return nil, err
	}
	shortcuts, shelves, err := decodeCasitaHome(raw)
	if err != nil {
		return nil, err
	}

	var allURIs []string
	allURIs = append(allURIs, shortcuts...)
	for _, sh := range shelves {
		allURIs = append(allURIs, sh.uris...)
	}
	cards, err := s.hydrateCards(ctx, allURIs, nil, user)
	if err != nil {
		return nil, err
	}

	var sections []music.Section
	if len(shortcuts) > 0 {
		sec := buildSection("Shortcuts", shortcuts, cards)
		if !sectionEmpty(sec) {
			sections = append(sections, sec)
		}
	}
	seenTitles := make(map[string]bool)
	for _, sh := range shelves {
		sec := buildSection(sh.title, sh.uris, cards)
		if !sectionEmpty(sec) {
			sections = append(sections, sec)
			if sec.Title != "" {
				seenTitles[sec.Title] = true
			}
		}
	}

	// Best-effort supplement with Made For You shelves (as in Sonora feeds.rs).
	if mfy, merr := s.browseGenre(ctx, madeForYouGenreID, user); merr == nil && mfy != nil {
		for _, sec := range mfy.Sections {
			if sec.Title != "" && seenTitles[sec.Title] {
				continue
			}
			if !sectionEmpty(sec) {
				sections = append(sections, sec)
				if sec.Title != "" {
					seenTitles[sec.Title] = true
				}
			}
		}
	}
	return &music.Browse{Sections: sections}, nil
}

// Browse opens Spotify's Browse categories, genre detail pages, followed artists, or user profiles.
func (s *Source) Browse(page string) (*music.Browse, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	switch {
	case page == browsePage:
		return s.browseLanding(ctx)
	case page == followedPage:
		return s.browseFollowed(ctx)
	case strings.HasPrefix(page, genrePrefix):
		return s.browseGenre(ctx, strings.TrimPrefix(page, genrePrefix), user)
	case strings.HasPrefix(page, profilePrefix):
		return s.browseProfile(ctx, strings.TrimPrefix(page, profilePrefix))
	default:
		return nil, music.ErrUnsupported
	}
}

func (s *Source) browseLanding(ctx context.Context) (*music.Browse, error) {
	raw, err := s.spGet(ctx, epBrowse, http.Header{})
	if err != nil {
		return nil, err
	}
	secs, err := decodeBrowsita(raw)
	if err != nil {
		return nil, err
	}
	var targets []string
	dirNames := make(map[string]string)
	seen := make(map[string]bool)
	addTarget := func(u string) {
		if strings.HasPrefix(u, prefixGenre) && !spokenWordDirs[u] && !seen[u] {
			seen[u] = true
			targets = append(targets, u)
		}
	}
	for _, sec := range secs {
		if spokenWordShelves[sec.uri] || spokenWordDirs[sec.actionURI] {
			continue
		}
		for _, it := range sec.items {
			if strings.HasPrefix(it.entityURI, prefixPage) {
				addTarget(it.targetURI)
			}
		}
		if sec.actionURI != "" {
			addTarget(sec.actionURI)
			if sec.title != "" {
				dirNames[sec.actionURI] = sec.title
			}
		}
	}
	reqs := make([]metaReq, len(targets))
	for i, u := range targets {
		reqs[i] = metaReq{uri: u, kinds: []int32{extSearchGenreMetadata}}
	}
	data, err := s.extendedMetadata(ctx, reqs)
	if err != nil {
		return nil, err
	}
	var links []music.Link
	for _, u := range targets {
		id := strings.TrimPrefix(u, prefixGenre)
		title := dirNames[u]
		img := ""
		if raw, ok := data[metaKey{kind: extSearchGenreMetadata, uri: u}]; ok {
			if g, derr := decodeSearchGenreMetadata(raw); derr == nil && strings.TrimSpace(g.name) != "" {
				title = g.name
				img = playlistImageURL(g.imageURL)
			}
		}
		if title == "" {
			continue
		}
		links = append(links, music.Link{
			Title:    title,
			ImageURL: img,
			Page:     genrePrefix + id,
		})
	}
	return &music.Browse{
		Title:    "Browse",
		Sections: []music.Section{{Title: "Categories", Links: links}},
	}, nil
}

func (s *Source) browseGenre(ctx context.Context, id, user string) (*music.Browse, error) {
	rootURI := prefixGenre + id
	roots, err := s.getLists(ctx, []listQuery{{uri: rootURI}}, listProjection{
		list:  []int32{attrName},
		items: []int32{attrURI},
	})
	if err != nil {
		return nil, err
	}
	root := roots[0]
	title := ""
	if root.attributes != nil {
		title = root.attributes.name
	}
	var secQueries []listQuery
	for _, it := range root.items {
		if it != nil && strings.HasPrefix(it.uri, prefixSection) {
			secQueries = append(secQueries, listQuery{uri: it.uri})
		}
	}
	if len(secQueries) == 0 {
		return &music.Browse{Title: title}, nil
	}
	secEnts, err := s.getLists(ctx, secQueries, listProjection{
		list:       []int32{attrName},
		items:      []int32{attrURI, attrFormatAttributes},
		referenced: []int32{attrName, attrOwnerUsername, attrPictureSizes},
	})
	if err != nil {
		return nil, err
	}

	type rawSec struct {
		title string
		uris  []string
	}
	var rawSecs []rawSec
	prePlaylists := make(map[string]music.Playlist)
	var allURIs []string

	for _, ent := range secEnts {
		st := ""
		if ent.attributes != nil {
			st = ent.attributes.name
		}
		var uris []string
		for _, it := range ent.items {
			if it == nil {
				continue
			}
			target := ""
			if it.formatAttributes != nil {
				target = it.formatAttributes["target_uri"]
			}
			u := mapBrowseItemURI(it.uri, target)
			if u != "" {
				uris = append(uris, u)
				allURIs = append(allURIs, u)
			}
		}
		for uri, attr := range ent.metaItems {
			pid, ok := strings.CutPrefix(uri, prefixPlaylist)
			if !ok || attr == nil || attr.name == "" {
				continue
			}
			pl := attr.toPlaylist(pid, user)
			if pl.ImageURL != "" && attr.ownerUsername != "" {
				prePlaylists[uri] = pl
			}
		}
		rawSecs = append(rawSecs, rawSec{title: st, uris: uris})
	}
	if title == "" {
		allURIs = append(allURIs, rootURI)
	}
	cards, err := s.hydrateCards(ctx, allURIs, prePlaylists, user)
	if err != nil {
		return nil, err
	}
	if title == "" {
		if c, ok := cards[rootURI]; ok && c.link != nil {
			title = c.link.Title
		}
	}
	var sections []music.Section
	for _, rs := range rawSecs {
		sec := buildSection(rs.title, rs.uris, cards)
		if !sectionEmpty(sec) {
			sections = append(sections, sec)
		}
	}
	return &music.Browse{Title: title, Sections: sections}, nil
}

func mapBrowseItemURI(uri, target string) string {
	switch {
	case strings.HasPrefix(uri, prefixPage):
		if spokenWordDirs[target] {
			return ""
		}
		if strings.HasPrefix(target, prefixGenre) && !spokenWordDirs[target] {
			return target
		}
		return prefixGenre + strings.TrimPrefix(uri, prefixPage)
	case strings.HasPrefix(uri, prefixAlbum),
		strings.HasPrefix(uri, prefixArtist),
		strings.HasPrefix(uri, prefixPlaylist),
		strings.HasPrefix(uri, prefixTrack):
		return uri
	default:
		return ""
	}
}

func (s *Source) browseFollowed(ctx context.Context) (*music.Browse, error) {
	items, err := s.collectionItems(ctx, "artist", prefixArtist)
	if err != nil {
		return nil, err
	}
	uris := make([]string, len(items))
	for i, it := range items {
		uris[i] = it.uri
	}
	byURI, err := s.hydrateArtists(ctx, uris)
	if err != nil {
		return nil, err
	}
	var artists []music.Artist
	for _, u := range uris {
		if a, ok := byURI[u]; ok {
			a.Following = true
			artists = append(artists, a)
		}
	}
	return &music.Browse{
		Title:    "Artists",
		Sections: []music.Section{{Title: "Following", Artists: artists, Empty: "No followed artists"}},
	}, nil
}

func (s *Source) browseProfile(ctx context.Context, user string) (*music.Browse, error) {
	p, err := s.fetchUserProfile(ctx, user, 50)
	if err != nil {
		return nil, err
	}
	name := cmp.Or(p.name, user)
	desc := ""
	if p.followersCount > 0 || p.followingCount > 0 {
		desc = fmt.Sprintf("%d followers · %d following", p.followersCount, p.followingCount)
	}
	return &music.Browse{
		Title:       name,
		ImageURL:    playlistImageURL(p.imageURL),
		Description: desc,
		Sections: []music.Section{
			{Title: "Public Playlists", Playlists: p.publicPlaylists, Empty: "No public playlists"},
		},
	}, nil
}

type cardItem struct {
	track    *music.Track
	album    *music.Album
	artist   *music.Artist
	playlist *music.Playlist
	link     *music.Link
}

func (s *Source) hydrateCards(ctx context.Context, uris []string, prePlaylists map[string]music.Playlist, user string) (map[string]cardItem, error) {
	cards := make(map[string]cardItem, len(uris))
	for u, pl := range prePlaylists {
		p := pl
		cards[u] = cardItem{playlist: &p}
	}
	var reqs []metaReq
	for _, u := range uris {
		if _, ok := cards[u]; ok {
			continue
		}
		switch {
		case strings.HasPrefix(u, prefixAlbum):
			reqs = append(reqs, metaReq{uri: u, kinds: []int32{extAlbumV4}})
		case strings.HasPrefix(u, prefixArtist):
			reqs = append(reqs, metaReq{uri: u, kinds: []int32{extArtistV4}})
		case strings.HasPrefix(u, prefixTrack):
			reqs = append(reqs, metaReq{uri: u, kinds: []int32{extTrackV4}})
		case strings.HasPrefix(u, prefixPlaylist):
			reqs = append(reqs, metaReq{uri: u, kinds: []int32{extListMetadataV2}})
		case strings.HasPrefix(u, prefixGenre):
			reqs = append(reqs, metaReq{uri: u, kinds: []int32{extSearchGenreMetadata}})
		}
	}
	data, err := s.extendedMetadata(ctx, reqs)
	if err != nil {
		return nil, err
	}
	for k, raw := range data {
		switch k.kind {
		case extAlbumV4:
			if a, derr := decodeSPAlbum(raw); derr == nil {
				m := albumToMusic(k.uri, a)
				cards[k.uri] = cardItem{album: &m}
			}
		case extArtistV4:
			if a, derr := decodeSPArtist(raw); derr == nil {
				m := artistToMusic(k.uri, a)
				cards[k.uri] = cardItem{artist: &m}
			}
		case extTrackV4:
			if t, derr := decodeSPTrack(raw); derr == nil {
				m := trackToMusic(k.uri, t)
				cards[k.uri] = cardItem{track: &m}
			}
		case extListMetadataV2:
			if attr, derr := decodeListAttributes(raw); derr == nil && attr.name != "" {
				id := strings.TrimPrefix(k.uri, prefixPlaylist)
				m := attr.toPlaylist(id, user)
				cards[k.uri] = cardItem{playlist: &m}
			}
		case extSearchGenreMetadata:
			if g, derr := decodeSearchGenreMetadata(raw); derr == nil && strings.TrimSpace(g.name) != "" {
				id := strings.TrimPrefix(k.uri, prefixGenre)
				l := music.Link{Title: g.name, ImageURL: playlistImageURL(g.imageURL), Page: genrePrefix + id}
				cards[k.uri] = cardItem{link: &l}
			}
		}
	}
	return cards, nil
}

func buildSection(title string, uris []string, cards map[string]cardItem) music.Section {
	sec := music.Section{Title: title}
	seen := make(map[string]bool)
	for _, u := range uris {
		if seen[u] {
			continue
		}
		seen[u] = true
		c, ok := cards[u]
		if !ok {
			continue
		}
		switch {
		case c.track != nil:
			sec.Tracks = append(sec.Tracks, *c.track)
		case c.album != nil:
			sec.Albums = append(sec.Albums, *c.album)
		case c.artist != nil:
			sec.Artists = append(sec.Artists, *c.artist)
		case c.playlist != nil:
			sec.Playlists = append(sec.Playlists, *c.playlist)
		case c.link != nil:
			sec.Links = append(sec.Links, *c.link)
		}
	}
	return sec
}

func sectionEmpty(sec music.Section) bool {
	return len(sec.Tracks)+len(sec.Albums)+len(sec.Artists)+len(sec.Playlists)+len(sec.Links)+len(sec.Stations)+len(sec.Shows) == 0
}

// Album loads an album's metadata and ordered track list.
func (s *Source) Album(id string) (*music.AlbumPage, error) {
	if _, err := s.username(); err != nil {
		return nil, err
	}
	ctx := context.Background()
	uri := prefixAlbum + id
	data, err := s.extendedMetadata(ctx, []metaReq{{uri: uri, kinds: []int32{extAlbumV4}}})
	if err != nil {
		return nil, err
	}
	raw, ok := data[metaKey{kind: extAlbumV4, uri: uri}]
	if !ok {
		return nil, music.ErrUnavailable
	}
	spAlb, err := decodeSPAlbum(raw)
	if err != nil {
		return nil, err
	}
	alb := albumToMusic(uri, spAlb)
	if favs, ferr := s.loadFavorites(ctx); ferr == nil {
		alb.Saved = favs.albums[id]
	}

	trackURIs := make([]string, 0, len(spAlb.trackGIDs))
	for _, gid := range spAlb.trackGIDs {
		if tid, ok := encodeBase62(gid); ok {
			trackURIs = append(trackURIs, prefixTrack+tid)
		}
	}
	tracks, err := s.hydrateTracks(ctx, trackURIs)
	if err != nil {
		return nil, err
	}
	for i := range tracks {
		tracks[i].Album = alb
	}
	return &music.AlbumPage{Album: alb, Tracks: tracks}, nil
}

// Artist loads an artist's profile, banner, top tracks, and discography.
func (s *Source) Artist(id string) (*music.ArtistPage, error) {
	if _, err := s.username(); err != nil {
		return nil, err
	}
	ctx := context.Background()
	uri := prefixArtist + id
	data, err := s.extendedMetadata(ctx, []metaReq{
		{uri: uri, kinds: []int32{extArtistV4, extVisualIdentity}},
	})
	if err != nil {
		return nil, err
	}
	raw, ok := data[metaKey{kind: extArtistV4, uri: uri}]
	if !ok {
		return nil, music.ErrUnavailable
	}
	spArt, err := decodeSPArtist(raw)
	if err != nil {
		return nil, err
	}
	art := artistToMusic(uri, spArt)
	if vraw, ok := data[metaKey{kind: extVisualIdentity, uri: uri}]; ok {
		art.Banner = decodeVisualBanner(vraw)
	}
	if favs, ferr := s.loadFavorites(ctx); ferr == nil {
		art.Following = favs.artists[id]
	}

	// Pick top tracks for the account's country if present, else first/default group.
	topURIs := selectArtistTopTracks(spArt, s.ap.country())

	// Collect unique album/single/compilation URIs (up to 48 for quick overview).
	seenAlb := make(map[string]bool)
	var albURIs []string
	for _, group := range [][][]byte{spArt.albumGroupGIDs, spArt.singleGroupGIDs, spArt.compGroupGIDs} {
		for _, gid := range group {
			if len(albURIs) >= 48 {
				break
			}
			if aid, ok := encodeBase62(gid); ok && !seenAlb[aid] {
				seenAlb[aid] = true
				albURIs = append(albURIs, prefixAlbum+aid)
			}
		}
	}

	reqs := make([]metaReq, 0, len(topURIs)+len(albURIs))
	for _, u := range topURIs {
		reqs = append(reqs, metaReq{uri: u, kinds: []int32{extTrackV4}})
	}
	for _, u := range albURIs {
		reqs = append(reqs, metaReq{uri: u, kinds: []int32{extAlbumV4}})
	}
	batch, err := s.extendedMetadata(ctx, reqs)
	if err != nil {
		return nil, err
	}

	var tracks []music.Track
	for _, u := range topURIs {
		if traw, ok := batch[metaKey{kind: extTrackV4, uri: u}]; ok {
			if t, derr := decodeSPTrack(traw); derr == nil {
				tracks = append(tracks, trackToMusic(u, t))
			}
		}
	}

	var albums []music.Album
	seenTitle := make(map[string]bool)
	for _, u := range albURIs {
		if araw, ok := batch[metaKey{kind: extAlbumV4, uri: u}]; ok {
			if a, derr := decodeSPAlbum(araw); derr == nil {
				m := albumToMusic(u, a)
				key := strings.ToLower(m.Name) + "|" + fmt.Sprint(a.albumType)
				if !seenTitle[key] {
					seenTitle[key] = true
					albums = append(albums, m)
				}
			}
		}
	}
	slices.SortStableFunc(albums, func(a, b music.Album) int {
		return strings.Compare(b.Released, a.Released)
	})

	return &music.ArtistPage{Artist: art, Tracks: tracks, Albums: albums}, nil
}

func selectArtistTopTracks(art *spArtist, country string) []string {
	var fallback []string
	var first []string
	for _, tt := range art.topTracks {
		var uris []string
		seen := make(map[string]bool)
		for _, gid := range tt.trackGIDs {
			if tid, ok := encodeBase62(gid); ok && !seen[tid] {
				seen[tid] = true
				uris = append(uris, prefixTrack+tid)
			}
		}
		if len(uris) == 0 {
			continue
		}
		if first == nil {
			first = uris
		}
		if country != "" && strings.EqualFold(tt.country, country) {
			return uris
		}
		if tt.country == "" && fallback == nil {
			fallback = uris
		}
	}
	if fallback != nil {
		return fallback
	}
	return first
}

// Playlists lists all playlists in the signed-in user's rootlist.
func (s *Source) Playlists() ([]music.Playlist, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	const pageSize = int32(100)
	rootURI := fmt.Sprintf("spotify:user:%s:rootlist", user)
	proj := listProjection{
		items: []int32{attrURI, attrPublishedToProfile},
		referenced: []int32{
			attrName, attrOwnerUsername, attrUpdatedAt, attrCapabilities,
			attrApproximateLength, attrPictureFileID, attrPictureSizes, attrFormat, attrFormatAttributes,
		},
	}

	var playlists []music.Playlist
	for attempt := range 3 {
		_ = attempt
		playlists = nil
		seen := make(map[string]bool)
		var revision []byte
		offset := int32(0)
		consistent := true
		for {
			ents, err := s.getLists(ctx, []listQuery{{
				uri: rootURI, hasPage: true, pageLen: pageSize, offset: offset,
			}}, proj)
			if err != nil {
				return nil, err
			}
			ent := ents[0]
			if revision != nil && string(revision) != string(ent.revision) {
				consistent = false
				break
			}
			revision = ent.revision
			for _, it := range ent.items {
				if it == nil {
					continue
				}
				id, ok := strings.CutPrefix(it.uri, prefixPlaylist)
				if !ok || id == "" || seen[id] {
					continue
				}
				seen[id] = true
				attr := ent.metaItems[it.uri]
				if attr == nil {
					attr = &listAttributes{}
				}
				pl := attr.toPlaylist(id, user)
				pl.Saved = !pl.Mine
				playlists = append(playlists, pl)
			}
			if int32(len(ent.items)) < pageSize {
				break
			}
			offset += int32(len(ent.items))
		}
		if consistent {
			s.resolvePlaylistOwners(ctx, playlists, user)
			return playlists, nil
		}
	}
	return nil, errors.New("spotify: playlist library changed during read")
}

// Playlist loads one playlist's metadata and hydrated track list.
func (s *Source) Playlist(id string) (*music.Playlist, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	ents, err := s.getLists(ctx, []listQuery{{uri: prefixPlaylist + id}}, listProjection{
		list: []int32{
			attrName, attrDescription, attrOwnerUsername, attrUpdatedAt, attrCapabilities,
			attrApproximateLength, attrPictureFileID, attrPictureSizes, attrFormat, attrFormatAttributes,
		},
		items: []int32{attrURI, attrAddedAt, attrAddedByUsername},
	})
	if err != nil {
		return nil, err
	}
	ent := ents[0]
	attr := ent.attributes
	if attr == nil {
		return nil, music.ErrUnavailable
	}
	pl := attr.toPlaylist(id, user)
	var trackURIs []string
	for _, it := range ent.items {
		if it != nil && strings.HasPrefix(it.uri, prefixTrack) {
			trackURIs = append(trackURIs, it.uri)
		}
	}
	tracks, err := s.hydrateTracks(ctx, trackURIs)
	if err != nil {
		return nil, err
	}
	pl.Tracks = tracks
	if pl.TrackCount == 0 {
		pl.TrackCount = len(tracks)
	}
	s.resolvePlaylistOwners(ctx, []music.Playlist{pl}, user)
	return &pl, nil
}

func (s *Source) resolvePlaylistOwners(ctx context.Context, playlists []music.Playlist, currentUser string) {
	s.mu.Lock()
	ownName := s.displayName
	s.mu.Unlock()

	var reqs []metaReq
	seen := make(map[string]bool)
	for _, pl := range playlists {
		owner := pl.Owner
		if owner == "" || owner == "Spotify" || owner == "spotify" || seen[owner] {
			continue
		}
		if owner == currentUser && ownName != "" {
			continue
		}
		seen[owner] = true
		reqs = append(reqs, metaReq{uri: prefixUser + owner, kinds: []int32{extUserProfile}})
	}
	resolved := make(map[string]string)
	if len(reqs) > 0 {
		if data, err := s.extendedMetadata(ctx, reqs); err == nil {
			for k, raw := range data {
				if k.kind == extUserProfile {
					if p, derr := decodeIdentityProfile(raw); derr == nil && p.name != "" {
						uid := strings.TrimPrefix(k.uri, prefixUser)
						resolved[uid] = p.name
					}
				}
			}
		}
	}
	for i := range playlists {
		owner := playlists[i].Owner
		if owner == currentUser && ownName != "" {
			playlists[i].Owner = ownName
		} else if name, ok := resolved[owner]; ok {
			playlists[i].Owner = name
		}
	}
}

// Liked returns a page of the user's saved ("Liked") tracks.
func (s *Source) Liked(offset int) (*music.Page, error) {
	ctx := context.Background()
	items, err := s.collectionItems(ctx, "collection", prefixTrack)
	if err != nil {
		return nil, err
	}
	// Keep cache warm with current liked tracks.
	s.mu.Lock()
	if s.favs != nil {
		s.favs.tracks = make(map[string]bool, len(items))
		for _, it := range items {
			s.favs.tracks[strings.TrimPrefix(it.uri, prefixTrack)] = true
		}
	}
	s.mu.Unlock()

	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return &music.Page{}, nil
	}
	end := min(offset+pageLimit, len(items))
	uris := make([]string, end-offset)
	for i, it := range items[offset:end] {
		uris[i] = it.uri
	}
	tracks, err := s.hydrateTracks(ctx, uris)
	if err != nil {
		return nil, err
	}
	return &music.Page{Tracks: tracks, More: end < len(items)}, nil
}

// SavedAlbums returns a page of the user's saved albums.
func (s *Source) SavedAlbums(offset int) (*music.AlbumList, error) {
	ctx := context.Background()
	items, err := s.collectionItems(ctx, "collection", prefixAlbum)
	if err != nil {
		return nil, err
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return &music.AlbumList{}, nil
	}
	end := min(offset+pageLimit, len(items))
	uris := make([]string, end-offset)
	for i, it := range items[offset:end] {
		uris[i] = it.uri
	}
	byURI, err := s.hydrateAlbums(ctx, uris)
	if err != nil {
		return nil, err
	}
	albums := make([]music.Album, 0, len(uris))
	for _, u := range uris {
		if a, ok := byURI[u]; ok {
			a.Saved = true
			albums = append(albums, a)
		}
	}
	return &music.AlbumList{Albums: albums, More: end < len(items)}, nil
}

// Recent returns the tracks recently played through TubeMusic.
func (s *Source) Recent() ([]music.Track, error) {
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

// Played records a track play in the local recent list (implements music.Recorder).
func (s *Source) Played(t music.Track) {
	if t.ID == "" {
		return
	}
	if t.Source == "" {
		t.Source = SourceID
	}
	s.mu.Lock()
	out := make([]music.Track, 0, min(len(s.recent)+1, 50))
	out = append(out, t)
	for _, old := range s.recent {
		if old.ID != t.ID && len(out) < 50 {
			out = append(out, old)
		}
	}
	s.recent = out
	s.mu.Unlock()
	s.saveState()
}

func (s *Source) loadFavorites(ctx context.Context) (*favoritesCache, error) {
	s.mu.Lock()
	if s.favs != nil && time.Since(s.favs.fetched) < favCacheTTL {
		f := s.favs
		s.mu.Unlock()
		return f, nil
	}
	s.mu.Unlock()

	colItems, err := s.collectionItems(ctx, "collection", "spotify:")
	if err != nil {
		return nil, err
	}
	artItems, err := s.collectionItems(ctx, "artist", prefixArtist)
	if err != nil {
		return nil, err
	}
	f := &favoritesCache{
		tracks:  make(map[string]bool),
		albums:  make(map[string]bool),
		artists: make(map[string]bool, len(artItems)),
		fetched: time.Now(),
	}
	for _, it := range colItems {
		if id, ok := strings.CutPrefix(it.uri, prefixTrack); ok {
			f.tracks[id] = true
		} else if id, ok := strings.CutPrefix(it.uri, prefixAlbum); ok {
			f.albums[id] = true
		}
	}
	for _, it := range artItems {
		if id, ok := strings.CutPrefix(it.uri, prefixArtist); ok {
			f.artists[id] = true
		}
	}
	s.mu.Lock()
	s.favs = f
	s.mu.Unlock()
	return f, nil
}

func (s *Source) IsLiked(ids []string) (map[string]bool, error) {
	favs, err := s.loadFavorites(context.Background())
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if favs.tracks[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (s *Source) Like(id string, on bool) error {
	if err := s.writeCollection(context.Background(), "collection", prefixTrack+id, on); err != nil {
		return err
	}
	s.mu.Lock()
	if s.favs != nil {
		if on {
			s.favs.tracks[id] = true
		} else {
			delete(s.favs.tracks, id)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Source) SaveAlbum(id string, on bool) error {
	if err := s.writeCollection(context.Background(), "collection", prefixAlbum+id, on); err != nil {
		return err
	}
	s.mu.Lock()
	if s.favs != nil {
		if on {
			s.favs.albums[id] = true
		} else {
			delete(s.favs.albums, id)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Source) FollowArtist(id string, on bool) error {
	if err := s.writeCollection(context.Background(), "artist", prefixArtist+id, on); err != nil {
		return err
	}
	s.mu.Lock()
	if s.favs != nil {
		if on {
			s.favs.artists[id] = true
		} else {
			delete(s.favs.artists, id)
		}
	}
	s.mu.Unlock()
	return nil
}

// Playlist mutations.

func (s *Source) CreatePlaylist(name string) (*music.Playlist, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	body := encodeListChanges(nil, []func(*protoWriter){opRenamePlaylist(name)})
	raw, err := s.spPostProto(ctx, epPlaylistV2, protobufMIME, body)
	if err != nil {
		return nil, err
	}
	var uri string
	if err := decodeProto(raw, func(f protoField) error {
		if f.num == 1 && f.wire == wireBytes {
			uri = f.str()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	id, ok := strings.CutPrefix(uri, prefixPlaylist)
	if !ok || id == "" {
		return nil, errors.New("spotify: create playlist returned invalid URI")
	}
	if err := s.RenamePlaylist(id, name); err != nil {
		return nil, err
	}
	if err := s.SavePlaylist(id, true); err != nil {
		return nil, err
	}
	s.mu.Lock()
	owner := cmp.Or(s.displayName, user)
	s.mu.Unlock()
	return &music.Playlist{
		ID:    id,
		Name:  name,
		Owner: owner,
		Mine:  true,
		URL:   shareURL("playlist", id),
	}, nil
}

func (s *Source) RenamePlaylist(id, name string) error {
	if _, err := s.username(); err != nil {
		return err
	}
	body := encodeListChanges(nil, []func(*protoWriter){opRenamePlaylist(name)})
	return s.postPlaylistChanges(context.Background(), id, body)
}

func (s *Source) DeletePlaylist(id string) error {
	return s.SavePlaylist(id, false)
}

func (s *Source) SavePlaylist(id string, on bool) error {
	user, err := s.username()
	if err != nil {
		return err
	}
	ctx := context.Background()
	uri := prefixPlaylist + id
	if on {
		body := encodeListChanges(nil, []func(*protoWriter){opAppendItems([]string{uri})})
		return s.postRootlistChanges(ctx, body)
	}
	rootURI := fmt.Sprintf("spotify:user:%s:rootlist", user)
	items, rev, err := s.playlistSnapshot(ctx, rootURI)
	if err != nil {
		return err
	}
	idx := slices.Index(items, uri)
	if idx < 0 {
		return errors.New("spotify: playlist not found in library")
	}
	body := encodeListChanges(rev, []func(*protoWriter){opRemoveItem(uri, int32(idx))})
	return s.postRootlistChanges(ctx, body)
}

func (s *Source) AddToPlaylist(id string, trackIDs []string) error {
	if _, err := s.username(); err != nil {
		return err
	}
	if len(trackIDs) == 0 {
		return nil
	}
	uris := make([]string, len(trackIDs))
	for i, tid := range trackIDs {
		uris[i] = prefixTrack + tid
	}
	body := encodeListChanges(nil, []func(*protoWriter){opAppendItems(uris)})
	return s.postPlaylistChanges(context.Background(), id, body)
}

func (s *Source) RemoveFromPlaylist(id string, trackIDs []string) error {
	if _, err := s.username(); err != nil {
		return err
	}
	if len(trackIDs) == 0 {
		return nil
	}
	ctx := context.Background()
	items, rev, err := s.playlistSnapshot(ctx, prefixPlaylist+id)
	if err != nil {
		return err
	}
	want := make(map[string]bool, len(trackIDs))
	for _, tid := range trackIDs {
		want[prefixTrack+tid] = true
	}
	// Remove from highest index to lowest so each Rem op stays aligned.
	var ops []func(*protoWriter)
	for i := len(items) - 1; i >= 0; i-- {
		if want[items[i]] {
			ops = append(ops, opRemoveItem(items[i], int32(i)))
		}
	}
	if len(ops) == 0 {
		return nil
	}
	body := encodeListChanges(rev, ops)
	return s.postPlaylistChanges(ctx, id, body)
}

func (s *Source) MovePlaylistTrack(id string, from, to int) error {
	if _, err := s.username(); err != nil {
		return err
	}
	if from == to {
		return nil
	}
	ctx := context.Background()
	items, rev, err := s.playlistSnapshot(ctx, prefixPlaylist+id)
	if err != nil {
		return err
	}
	var listed []int
	for i, u := range items {
		if strings.HasPrefix(u, prefixTrack) {
			listed = append(listed, i)
		}
	}
	if from < 0 || to < 0 || from >= len(listed) || to >= len(listed) {
		return fmt.Errorf("spotify: track index out of range (%d -> %d of %d)", from, to, len(listed))
	}
	rawFrom := listed[from]
	after := slices.Delete(slices.Clone(listed), from, from+1)
	before := len(items)
	if to < len(after) {
		before = after[to]
	} else if len(after) > 0 {
		before = after[len(after)-1] + 1
	}
	body := encodeListChanges(rev, []func(*protoWriter){opMoveOne(int32(rawFrom), int32(before))})
	return s.postPlaylistChanges(ctx, id, body)
}

// Radio / Stations.

func (s *Source) Stations() ([]music.Station, error) {
	s.mu.Lock()
	recent := append([]music.Track(nil), s.recent...)
	s.mu.Unlock()
	var out []music.Station
	for _, t := range recent {
		if len(out) == 12 {
			break
		}
		if st, ok := s.SongStation(t); ok {
			out = append(out, st)
		}
	}
	return out, nil
}

// SongStation returns Spotify's radio station seeded by t (implements music.SongRadio).
func (s *Source) SongStation(t music.Track) (music.Station, bool) {
	if t.ID == "" {
		return music.Station{}, false
	}
	desc := ""
	if len(t.Artists) > 0 {
		desc = t.Artists[0].Name
	}
	return music.Station{
		ID:          trackRadio + t.ID,
		Name:        t.Name + " Radio",
		Description: desc,
		ImageURL:    t.Album.ImageURL,
	}, true
}

// StationNext resolves the next batch of tracks for a Spotify radio station.
func (s *Source) StationNext(stationID string) ([]music.Track, error) {
	if _, err := s.username(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	st := s.radios[stationID]
	if st == nil {
		if len(s.radios) > 100 {
			clear(s.radios)
		}
		st = &radioState{seen: make(map[string]bool)}
		s.radios[stationID] = st
	}
	if st.done {
		s.mu.Unlock()
		return nil, nil
	}
	s.mu.Unlock()

	var stationURI string
	switch {
	case strings.HasPrefix(stationID, "spotify:station:"):
		stationURI = stationID
	case strings.HasPrefix(stationID, trackRadio):
		stationURI = "spotify:station:track:" + strings.TrimPrefix(stationID, trackRadio)
	case strings.HasPrefix(stationID, artistRadio):
		stationURI = "spotify:station:artist:" + strings.TrimPrefix(stationID, artistRadio)
	case strings.HasPrefix(stationID, albumRadio):
		stationURI = "spotify:station:album:" + strings.TrimPrefix(stationID, albumRadio)
	case strings.HasPrefix(stationID, playlistRadio):
		stationURI = "spotify:station:playlist:" + strings.TrimPrefix(stationID, playlistRadio)
	default:
		return nil, music.ErrUnavailable
	}

	ctx := context.Background()
	uris, err := s.resolveSequence(ctx, stationURI)
	if err != nil {
		return nil, err
	}
	if len(uris) > radioLimit {
		uris = uris[:radioLimit]
	}
	tracks, err := s.hydrateTracks(ctx, uris)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var fresh []music.Track
	for _, t := range tracks {
		if !t.Unavailable && !st.seen[t.ID] {
			st.seen[t.ID] = true
			fresh = append(fresh, t)
		}
	}
	st.done = true
	return fresh, nil
}

// Lyrics fetches timed or unsynced lyrics from Spotify's color-lyrics v3 API.
func (s *Source) Lyrics(id string) (*music.Lyrics, error) {
	if _, err := s.username(); err != nil {
		return nil, err
	}
	return s.fetchLyrics(context.Background(), id)
}

func urlEscapeQuery(v string) string {
	var b strings.Builder
	for i := range len(v) {
		c := v[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// Unsupported music.Source methods.

func (s *Source) LikeEpisode(string, bool) error                   { return music.ErrUnsupported }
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

// Compile-time interface assertions.
var (
	_ music.Source    = (*Source)(nil)
	_ music.Prompter  = (*Source)(nil)
	_ music.SongRadio = (*Source)(nil)
	_ music.Recorder  = (*Source)(nil)
)
