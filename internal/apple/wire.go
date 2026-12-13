package apple

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// Wire JSON structures matching Apple Music's amp-api responses.

type wireAnswer struct {
	Data    []wireResource `json:"data"`
	Next    string         `json:"next"`
	Meta    wireMeta       `json:"meta"`
	Results json.RawMessage `json:"results"`
}

type wireMeta struct {
	Total int `json:"total"`
}

type wireRelation struct {
	Data []wireResource `json:"data"`
	Next string         `json:"next"`
}

type wireResource struct {
	ID            string            `json:"id"`
	Type          string            `json:"type"`
	Attributes    wireAttributes    `json:"attributes"`
	Relationships wireRelationships `json:"relationships"`
	Views         wireViews         `json:"views"`
	Meta          wireRowMeta       `json:"meta"`
}

type wireRowMeta struct {
	Metrics struct {
		ModuleType string `json:"moduleType"`
	} `json:"metrics"`
}

type wireAttributes struct {
	Name             string               `json:"name"`
	ArtistName       string               `json:"artistName"`
	AlbumName        string               `json:"albumName"`
	CuratorName      string               `json:"curatorName"`
	ContentRating    string               `json:"contentRating"`
	ReleaseDate      string               `json:"releaseDate"`
	DateAdded        string               `json:"dateAdded"`
	DurationInMillis int64                `json:"durationInMillis"`
	TrackCount       int                  `json:"trackCount"`
	CanEdit          bool                 `json:"canEdit"`
	IsPublic         bool                 `json:"isPublic"`
	ParentID         string               `json:"parentId"`
	PersonalRating   int                  `json:"personalRating"`
	InFavorites      *bool                `json:"inFavorites"`
	Value            int                  `json:"value"` // /me/ratings/*
	Kind             string               `json:"kind"`
	HasSeeAll        bool                 `json:"hasSeeAll"`
	URL              string               `json:"url"`
	GenreNames       []string             `json:"genreNames"`
	PlayParams       *wirePlayParams      `json:"playParams"`
	Artwork          wireArtwork          `json:"artwork"`
	EditorialArtwork wireEditorialArtwork `json:"editorialArtwork"`
	EditorialNotes   *wireNotes           `json:"editorialNotes"`
	Description      *wireNotes           `json:"description"`
	Title            *wireTitle           `json:"title"`
	TTML             string               `json:"ttml"`
}

type wirePlayParams struct {
	ID          string `json:"id"`
	CatalogID   string `json:"catalogId"`
	ReportingID string `json:"reportingId"`
	GlobalID    string `json:"globalId"`
	Kind        string `json:"kind"`
}

type wireArtwork struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type wireEditorialArtwork struct {
	BannerUber                   wireArtwork `json:"bannerUber"`
	SuperHeroWide                wireArtwork `json:"superHeroWide"`
	CenteredFullscreenBackground wireArtwork `json:"centeredFullscreenBackground"`
}

type wireNotes struct {
	Standard string `json:"standard"`
	Short    string `json:"short"`
}

func (n *wireNotes) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		n.Standard = s
		return nil
	}
	type alias wireNotes
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return nil // tolerate unexpected shapes gracefully
	}
	*n = wireNotes(a)
	return nil
}

func (n *wireNotes) text() string {
	if n == nil {
		return ""
	}
	if s := strings.TrimSpace(n.Standard); s != "" {
		return s
	}
	return strings.TrimSpace(n.Short)
}

type wireTitle struct {
	StringForDisplay string `json:"stringForDisplay"`
}

type wireRelationships struct {
	Catalog  wireRelation `json:"catalog"`
	Artists  wireRelation `json:"artists"`
	Albums   wireRelation `json:"albums"`
	Tracks   wireRelation `json:"tracks"`
	Contents wireRelation `json:"contents"`
	Tabs     wireRelation `json:"tabs"`
	Children wireRelation `json:"children"`
}

type wireViews struct {
	TopSongs          wireRelation `json:"top-songs"`
	FullAlbums        wireRelation `json:"full-albums"`
	LiveAlbums        wireRelation `json:"live-albums"`
	CompilationAlbums wireRelation `json:"compilation-albums"`
	Singles           wireRelation `json:"singles"`
	AppearsOnAlbums   wireRelation `json:"appears-on-albums"`
	RelatedAlbums     wireRelation `json:"related-albums"`
	SimilarArtists    wireRelation `json:"similar-artists"`
	LatestRelease     wireRelation `json:"latest-release"`
}

type wireSearchResults struct {
	Songs     wireRelation `json:"songs"`
	Albums    wireRelation `json:"albums"`
	Artists   wireRelation `json:"artists"`
	Playlists wireRelation `json:"playlists"`
}

type wireChartsResults struct {
	Songs     []wireRelation `json:"songs"`
	Albums    []wireRelation `json:"albums"`
	Playlists []wireRelation `json:"playlists"`
}

func (r *wireResource) catalogResource() *wireResource {
	if len(r.Relationships.Catalog.Data) > 0 {
		return &r.Relationships.Catalog.Data[0]
	}
	return nil
}

// artworkTemplate converts Apple Music's "{w}x{h}" artwork URL template into
// TubeMusic's "{size}x{size}" template, preserving any query string signature.
func artworkTemplate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	out := strings.ReplaceAll(raw, "{w}x{h}", "{size}x{size}")
	out = strings.ReplaceAll(out, "{w}", "{size}")
	out = strings.ReplaceAll(out, "{h}", "{size}")
	out = strings.ReplaceAll(out, "{f}", "jpg")
	out = strings.ReplaceAll(out, "{c}", "bb")
	return out
}

// bannerURL sizes an editorial banner artwork up to 1600px wide while keeping aspect ratio.
func bannerURL(ed wireEditorialArtwork) string {
	const maxWidth = 1600
	for _, art := range []wireArtwork{ed.BannerUber, ed.SuperHeroWide, ed.CenteredFullscreenBackground} {
		if art.URL == "" {
			continue
		}
		w, h := art.Width, art.Height
		if w <= 0 || h <= 0 {
			w, h = 1600, 620
		} else if w > maxWidth {
			h = h * maxWidth / w
			w = maxWidth
		}
		u := strings.ReplaceAll(art.URL, "{w}", strconv.Itoa(w))
		u = strings.ReplaceAll(u, "{h}", strconv.Itoa(h))
		u = strings.ReplaceAll(u, "{f}", "jpg")
		u = strings.ReplaceAll(u, "{c}", "bb")
		return u
	}
	return ""
}

func shareURL(storefront, kind, id string) string {
	if id == "" || isMine(id) {
		return ""
	}
	if storefront == "" {
		storefront = defaultStorefront
	}
	return fmt.Sprintf("https://music.apple.com/%s/%s/%s",
		url.PathEscape(storefront), kind, url.PathEscape(id))
}

func extractArtists(r *wireResource) []music.Artist {
	var out []music.Artist
	for i := range r.Relationships.Artists.Data {
		ar := &r.Relationships.Artists.Data[i]
		name := strings.TrimSpace(ar.Attributes.Name)
		if name == "" {
			continue
		}
		out = append(out, music.Artist{
			ID:       ar.ID,
			Name:     name,
			ImageURL: artworkTemplate(ar.Attributes.Artwork.URL),
		})
	}
	if len(out) == 0 && strings.TrimSpace(r.Attributes.ArtistName) != "" {
		out = []music.Artist{{Name: strings.TrimSpace(r.Attributes.ArtistName)}}
	}
	return out
}

func toTrack(r *wireResource, storefront string) (music.Track, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Track{}, false
	}
	return trackAs(r, r.ID, storefront), true
}

func trackAs(r *wireResource, id, storefront string) music.Track {
	attrs := &r.Attributes
	img := artworkTemplate(attrs.Artwork.URL)
	alb := music.Album{
		Name:     strings.TrimSpace(attrs.AlbumName),
		ImageURL: img,
	}
	if len(r.Relationships.Albums.Data) > 0 {
		ar := &r.Relationships.Albums.Data[0]
		alb.ID = ar.ID
		if alb.Name == "" {
			alb.Name = strings.TrimSpace(ar.Attributes.Name)
		}
		if alb.ImageURL == "" {
			alb.ImageURL = artworkTemplate(ar.Attributes.Artwork.URL)
		}
		alb.Released = ar.Attributes.ReleaseDate
	}
	u := attrs.URL
	if u == "" {
		u = shareURL(storefront, "song", id)
	}
	return music.Track{
		ID:          id,
		Source:      SourceID,
		Name:        strings.TrimSpace(attrs.Name),
		Artists:     extractArtists(r),
		Album:       alb,
		Duration:    attrs.DurationInMillis,
		URL:         u,
		Unavailable: attrs.PlayParams == nil,
		Explicit:    strings.EqualFold(attrs.ContentRating, "explicit"),
	}
}

func toLibraryTrack(r *wireResource, storefront string) (music.Track, bool) {
	if r == nil {
		return music.Track{}, false
	}
	attrs := &r.Attributes
	cat := r.catalogResource()

	var catalogID string
	if attrs.PlayParams != nil && attrs.PlayParams.CatalogID != "" {
		catalogID = attrs.PlayParams.CatalogID
	} else if cat != nil && cat.ID != "" {
		catalogID = cat.ID
	}

	streams := true
	if cat != nil {
		streams = cat.Attributes.PlayParams != nil
	}

	id := r.ID
	unavailable := false
	switch {
	case catalogID != "" && streams:
		id = catalogID
	case catalogID != "" && !streams:
		if attrs.PlayParams != nil && attrs.PlayParams.ReportingID != "" && attrs.PlayParams.ReportingID != catalogID {
			id = attrs.PlayParams.ReportingID
		} else if attrs.PlayParams != nil && r.ID != "" {
			id = r.ID
		} else {
			id = catalogID
			unavailable = true
		}
	default:
		if r.ID == "" {
			return music.Track{}, false
		}
		id = r.ID
	}

	var tr music.Track
	if cat != nil && strings.TrimSpace(cat.Attributes.Name) != "" {
		tr = trackAs(cat, id, storefront)
		if n := strings.TrimSpace(attrs.Name); n != "" {
			tr.Name = n
		}
		if a := strings.TrimSpace(attrs.AlbumName); a != "" {
			tr.Album.Name = a
		}
		if img := artworkTemplate(attrs.Artwork.URL); img != "" {
			tr.Album.ImageURL = img
		}
		if tr.Album.ID == "" && len(r.Relationships.Albums.Data) > 0 {
			tr.Album.ID = r.Relationships.Albums.Data[0].ID
		}
		if len(tr.Artists) == 0 || (len(tr.Artists) == 1 && tr.Artists[0].ID == "") {
			if ownArtists := extractArtists(r); len(ownArtists) > 0 {
				tr.Artists = ownArtists
			}
		}
	} else {
		if strings.TrimSpace(attrs.Name) == "" {
			return music.Track{}, false
		}
		tr = trackAs(r, id, storefront)
	}
	if unavailable {
		tr.Unavailable = true
	} else if attrs.PlayParams != nil {
		tr.Unavailable = false
	}
	return tr, true
}

func toPlaylistTrack(r *wireResource, storefront string) (music.Track, bool) {
	if r.Type == "library-songs" {
		return toLibraryTrack(r, storefront)
	}
	return toTrack(r, storefront)
}

func toAlbum(r *wireResource, storefront string) (music.Album, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Album{}, false
	}
	attrs := &r.Attributes
	u := attrs.URL
	if u == "" {
		u = shareURL(storefront, "album", r.ID)
	}
	return music.Album{
		ID:       r.ID,
		Name:     strings.TrimSpace(attrs.Name),
		ImageURL: artworkTemplate(attrs.Artwork.URL),
		Artists:  extractArtists(r),
		Released: attrs.ReleaseDate,
		URL:      u,
	}, true
}

func toLibraryAlbum(r *wireResource, storefront string) (music.Album, bool) {
	if r == nil {
		return music.Album{}, false
	}
	if cat := r.catalogResource(); cat != nil && cat.ID != "" {
		if alb, ok := toAlbum(cat, storefront); ok {
			alb.Saved = true
			return alb, true
		}
		if alb, ok := toAlbum(r, storefront); ok {
			alb.ID = cat.ID
			alb.URL = shareURL(storefront, "album", cat.ID)
			alb.Saved = true
			return alb, true
		}
	}
	alb, ok := toAlbum(r, storefront)
	if !ok {
		return music.Album{}, false
	}
	alb.Saved = true
	return alb, true
}

func toArtist(r *wireResource, storefront string) (music.Artist, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Artist{}, false
	}
	attrs := &r.Attributes
	u := attrs.URL
	if u == "" {
		u = shareURL(storefront, "artist", r.ID)
	}
	return music.Artist{
		ID:       r.ID,
		Name:     strings.TrimSpace(attrs.Name),
		ImageURL: artworkTemplate(attrs.Artwork.URL),
		Banner:   bannerURL(attrs.EditorialArtwork),
		URL:      u,
	}, true
}

func toPlaylist(r *wireResource, storefront string) (music.Playlist, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Playlist{}, false
	}
	attrs := &r.Attributes
	owner := strings.TrimSpace(attrs.CuratorName)
	if owner == "" {
		owner = "Apple Music"
	}
	count := attrs.TrackCount
	if count == 0 {
		count = len(r.Relationships.Tracks.Data)
	}
	desc := attrs.Description.text()
	if desc == "" {
		desc = attrs.EditorialNotes.text()
	}
	u := attrs.URL
	if u == "" {
		u = shareURL(storefront, "playlist", r.ID)
	}
	return music.Playlist{
		ID:          r.ID,
		Name:        strings.TrimSpace(attrs.Name),
		ImageURL:    artworkTemplate(attrs.Artwork.URL),
		Description: desc,
		Owner:       owner,
		TrackCount:  count,
		URL:         u,
	}, true
}

func toLibraryPlaylist(r *wireResource, storefront string) (music.Playlist, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Playlist{}, false
	}
	attrs := &r.Attributes
	mine := attrs.CanEdit
	owner := "You"
	if !mine && strings.TrimSpace(attrs.CuratorName) != "" {
		owner = strings.TrimSpace(attrs.CuratorName)
	}
	return music.Playlist{
		ID:          r.ID,
		Name:        strings.TrimSpace(attrs.Name),
		ImageURL:    artworkTemplate(attrs.Artwork.URL),
		Description: attrs.Description.text(),
		Owner:       owner,
		TrackCount:  attrs.TrackCount,
		Mine:        mine,
		Saved:       !mine,
	}, true
}

func toStation(r *wireResource) (music.Station, bool) {
	if r == nil || r.ID == "" || strings.TrimSpace(r.Attributes.Name) == "" {
		return music.Station{}, false
	}
	return music.Station{
		ID:          r.ID,
		Name:        strings.TrimSpace(r.Attributes.Name),
		Description: r.Attributes.EditorialNotes.text(),
		ImageURL:    artworkTemplate(r.Attributes.Artwork.URL),
	}, true
}
