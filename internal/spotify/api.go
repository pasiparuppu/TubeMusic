package spotify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"bitchord/internal/music"
)

// spclient endpoints (matching crates/spotify/src/APIS.md and spotifyapis/src/proto/).
const (
	epExtendedMetadata = "/extended-metadata/v0/extended-metadata"
	epSearchView       = "/searchview/v3/search"
	epHome             = "/casita/v1/home/default"
	epBrowse           = "/browsita/v1/browse"
	epUserProfile      = "/user-profile-view/v3/profile"
	epColorLyrics      = "/color-lyrics/v3/track"
	epCollectionPaging = "/collection/v2/paging"
	epCollectionWrite  = "/collection/v2/write"
	epGetLists         = "/playlist/spotify.list.v1.ListReadService/GetLists"
	epPlaylistV2       = "/playlist/v2/playlist"
	epPlaylistUserV2   = "/playlist/v2/user"
	epResolveContext   = "/sequence-proxy/spotify.sequenceproxy.v1.SequenceProxyService/ResolveContext"
	epResolvePage      = "/sequence-proxy/spotify.sequenceproxy.v1.SequenceProxyService/ResolvePage"
	epStorageResolve   = "/storage-resolve/files/audio/interactive"
)

// Extended metadata extension kinds (spotifyapis/src/proto/extended_metadata.rs).
const (
	extTrackDescriptor     int32 = 6
	extArtistV4            int32 = 8
	extAlbumV4             int32 = 9
	extTrackV4             int32 = 10
	extUserProfile         int32 = 15
	extRelatedReleases     int32 = 153
	extRelatedCreators     int32 = 165
	extVisualIdentity      int32 = 179
	extReputation          int32 = 185
	extListMetadataV2      int32 = 205
	extArtistHeadline      int32 = 206
	extAudioAttributesV2   int32 = 222
	extSearchGenreMetadata int32 = 280
)

// ListReadService AttributeKind values (spotifyapis/src/proto/list_read_service.rs).
const (
	attrURI                int32 = 1
	attrName               int32 = 3
	attrDescription        int32 = 4
	attrUpdatedAt          int32 = 5
	attrAddedByUsername    int32 = 6
	attrOwnerUsername      int32 = 7
	attrCapabilities       int32 = 9
	attrApproximateLength  int32 = 13
	attrPublishedToProfile int32 = 15
	attrAddedAt            int32 = 18
	attrPictureFileID      int32 = 20
	attrPictureSizes       int32 = 21
	attrFormat             int32 = 23
	attrFormatAttributes   int32 = 24
)

// Playlist v2 op kinds (spotifyapis/src/proto/playlist_v2.rs).
const (
	opKindAdd                  int32 = 2
	opKindRem                  int32 = 3
	opKindMov                  int32 = 4
	opKindUpdateListAttributes int32 = 6
	playlistSourceClient       int32 = 2
)

const (
	prefixTrack    = "spotify:track:"
	prefixAlbum    = "spotify:album:"
	prefixArtist   = "spotify:artist:"
	prefixPlaylist = "spotify:playlist:"
	prefixUser     = "spotify:user:"
	prefixGenre    = "spotify:genre:"
	prefixPage     = "spotify:page:"
	prefixSection  = "spotify:section:"

	metadataBatchSize = 500
	albumBatchSize    = 200
	maxSequencePages  = 40
	madeForYouGenreID = "0JQ5DAt0tbjZptfcdMSKl3"
)

var (
	spokenWordShelves = map[string]bool{
		"spotify:section:0JQ5DAwD41iU1g70AywV44": true, // Podcasts
		"spotify:section:0JQ5DAwD41iU1g70AywW88": true, // Audiobooks
	}
	spokenWordDirs = map[string]bool{
		"spotify:genre:0JQ5DArNBzkmxXHCqFLx3j": true, // Podcasts
		"spotify:genre:0JQ5DArNBzkmxXHCqFLx3q": true, // Audiobooks
	}
)

var collectionUpdateSeq atomic.Uint64

// --- Extended Metadata ---

type metaKey struct {
	kind int32
	uri  string
}

type metaReq struct {
	uri   string
	kinds []int32
}

func (s *Source) extendedMetadata(ctx context.Context, reqs []metaReq) (map[metaKey][]byte, error) {
	if len(reqs) == 0 {
		return map[metaKey][]byte{}, nil
	}
	// Deduplicate by URI while merging requested extension kinds.
	type entry struct {
		uri   string
		kinds []int32
	}
	idxByURI := make(map[string]int, len(reqs))
	var merged []entry
	for _, r := range reqs {
		if r.uri == "" || len(r.kinds) == 0 {
			continue
		}
		idx, ok := idxByURI[r.uri]
		if !ok {
			idx = len(merged)
			idxByURI[r.uri] = idx
			merged = append(merged, entry{uri: r.uri})
		}
		for _, k := range r.kinds {
			if !slices.Contains(merged[idx].kinds, k) {
				merged[idx].kinds = append(merged[idx].kinds, k)
			}
		}
	}
	if len(merged) == 0 {
		return map[metaKey][]byte{}, nil
	}

	out := make(map[metaKey][]byte, len(merged))
	for start := 0; start < len(merged); start += metadataBatchSize {
		end := min(start+metadataBatchSize, len(merged))
		chunk := merged[start:end]
		var w protoWriter
		for _, e := range chunk {
			w.msg(2, func(er *protoWriter) { // EntityRequest
				er.str(1, e.uri)
				for _, k := range e.kinds {
					er.msg(2, func(q *protoWriter) { // ExtensionQuery
						q.int32(1, k)
					})
				}
			})
		}
		raw, err := s.spReadProto(ctx, epExtendedMetadata, protobufMIME, w.bytes())
		if err != nil {
			return nil, err
		}
		if err := decodeBatchedExtensionResponse(raw, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func decodeBatchedExtensionResponse(data []byte, out map[metaKey][]byte) error {
	return decodeProto(data, func(f protoField) error {
		if f.num != 2 || f.wire != wireBytes {
			return nil
		}
		var kind int32
		type item struct {
			uri   string
			value []byte
		}
		var items []item
		err := decodeProto(f.data, func(af protoField) error {
			switch {
			case af.num == 2 && af.wire == wireVarint:
				kind = af.int32()
			case af.num == 3 && af.wire == wireBytes:
				var it item
				if err := decodeProto(af.data, func(ef protoField) error {
					switch {
					case ef.num == 2 && ef.wire == wireBytes:
						it.uri = ef.str()
					case ef.num == 3 && ef.wire == wireBytes:
						return decodeProto(ef.data, func(pf protoField) error {
							if pf.num == 2 && pf.wire == wireBytes {
								it.value = append([]byte(nil), pf.data...)
							}
							return nil
						})
					}
					return nil
				}); err != nil {
					return err
				}
				if it.uri != "" && it.value != nil {
					items = append(items, it)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, it := range items {
			key := metaKey{kind: kind, uri: it.uri}
			if _, exists := out[key]; !exists {
				out[key] = it.value
			}
		}
		return nil
	})
}

// --- Catalogue Protobuf Structures & Decoders ---

type spImage struct {
	fileID []byte
	size   int32 // 0=Default, 1=Small, 2=Large, 3=Xlarge
	width  int32
}

func decodeSPImage(data []byte) (spImage, error) {
	var img spImage
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			img.fileID = append([]byte(nil), f.data...)
		case f.num == 2 && f.wire == wireVarint:
			img.size = f.int32()
		case f.num == 3 && f.wire == wireVarint:
			img.width = f.sint32()
		}
		return nil
	})
	return img, err
}

func decodeSPImageGroup(data []byte) ([]spImage, error) {
	var imgs []spImage
	err := decodeProto(data, func(f protoField) error {
		if f.num == 1 && f.wire == wireBytes {
			img, err := decodeSPImage(f.data)
			if err != nil {
				return err
			}
			imgs = append(imgs, img)
		}
		return nil
	})
	return imgs, err
}

func spImageWidth(img spImage) int32 {
	if img.width > 0 {
		return img.width
	}
	switch img.size {
	case 1:
		return 64
	case 0:
		return 300
	case 2:
		return 640
	case 3:
		return 1000
	default:
		return 300
	}
}

func bestImageURL(imgs []spImage, large bool) string {
	var best *spImage
	for i := range imgs {
		if len(imgs[i].fileID) == 0 {
			continue
		}
		if best == nil {
			best = &imgs[i]
			continue
		}
		w := spImageWidth(imgs[i])
		bw := spImageWidth(*best)
		if (large && w > bw) || (!large && w < bw) {
			best = &imgs[i]
		}
	}
	if best == nil {
		return ""
	}
	return imageURL(best.fileID)
}

type spDate struct {
	year, month, day int32
}

func decodeSPDate(data []byte) (spDate, error) {
	var d spDate
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireVarint:
			d.year = f.sint32()
		case f.num == 2 && f.wire == wireVarint:
			d.month = f.sint32()
		case f.num == 3 && f.wire == wireVarint:
			d.day = f.sint32()
		}
		return nil
	})
	return d, err
}

func formatSPDate(d spDate) string {
	if d.year <= 0 {
		return ""
	}
	if d.month > 0 && d.day > 0 {
		return fmt.Sprintf("%04d-%02d-%02d", d.year, d.month, d.day)
	}
	if d.month > 0 {
		return fmt.Sprintf("%04d-%02d", d.year, d.month)
	}
	return fmt.Sprintf("%04d", d.year)
}

type spAudioFile struct {
	fileID    []byte
	format    int32
	hasFormat bool
}

type spTrack struct {
	gid          []byte
	name         string
	album        *spAlbum
	artists      []spArtist
	trackNumber  int32
	discNumber   int32
	durationMs   int32
	popularity   int32
	explicit     bool
	files        []spAudioFile
	alternatives [][]byte // 16-byte GIDs
}

func decodeSPTrackRef(data []byte) ([]byte, error) {
	var gid []byte
	err := decodeProto(data, func(f protoField) error {
		if f.num == 1 && f.wire == wireBytes {
			gid = append([]byte(nil), f.data...)
		}
		return nil
	})
	return gid, err
}

func decodeSPTrack(data []byte) (*spTrack, error) {
	t := &spTrack{}
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			t.gid = append([]byte(nil), f.data...)
		case f.num == 2 && f.wire == wireBytes:
			t.name = f.str()
		case f.num == 3 && f.wire == wireBytes:
			alb, err := decodeSPAlbum(f.data)
			if err != nil {
				return err
			}
			t.album = alb
		case f.num == 4 && f.wire == wireBytes:
			art, err := decodeSPArtist(f.data)
			if err != nil {
				return err
			}
			t.artists = append(t.artists, *art)
		case f.num == 5 && f.wire == wireVarint:
			t.trackNumber = f.sint32()
		case f.num == 6 && f.wire == wireVarint:
			t.discNumber = f.sint32()
		case f.num == 7 && f.wire == wireVarint:
			t.durationMs = f.sint32()
		case f.num == 8 && f.wire == wireVarint:
			t.popularity = f.sint32()
		case f.num == 9 && f.wire == wireVarint:
			t.explicit = f.bool()
		case f.num == 12 && f.wire == wireBytes:
			var af spAudioFile
			if err := decodeProto(f.data, func(ff protoField) error {
				switch {
				case ff.num == 1 && ff.wire == wireBytes:
					af.fileID = append([]byte(nil), ff.data...)
				case ff.num == 2 && ff.wire == wireVarint:
					af.format = ff.int32()
					af.hasFormat = true
				}
				return nil
			}); err != nil {
				return err
			}
			t.files = append(t.files, af)
		case f.num == 13 && f.wire == wireBytes:
			gid, err := decodeSPTrackRef(f.data)
			if err != nil {
				return err
			}
			if len(gid) == 16 {
				t.alternatives = append(t.alternatives, gid)
			}
		}
		return nil
	})
	return t, err
}

type spAlbum struct {
	gid         []byte
	name        string
	artists     []spArtist
	albumType   int32
	label       string
	date        spDate
	covers      []spImage
	coverGroup  []spImage
	trackGIDs   [][]byte
	prerelease  int64
}

func decodeSPAlbum(data []byte) (*spAlbum, error) {
	a := &spAlbum{}
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			a.gid = append([]byte(nil), f.data...)
		case f.num == 2 && f.wire == wireBytes:
			a.name = f.str()
		case f.num == 3 && f.wire == wireBytes:
			art, err := decodeSPArtist(f.data)
			if err != nil {
				return err
			}
			a.artists = append(a.artists, *art)
		case f.num == 4 && f.wire == wireVarint:
			a.albumType = f.int32()
		case f.num == 5 && f.wire == wireBytes:
			a.label = f.str()
		case f.num == 6 && f.wire == wireBytes:
			d, err := decodeSPDate(f.data)
			if err != nil {
				return err
			}
			a.date = d
		case f.num == 9 && f.wire == wireBytes:
			img, err := decodeSPImage(f.data)
			if err != nil {
				return err
			}
			a.covers = append(a.covers, img)
		case f.num == 11 && f.wire == wireBytes: // Disc
			return decodeProto(f.data, func(df protoField) error {
				if df.num == 3 && df.wire == wireBytes {
					gid, err := decodeSPTrackRef(df.data)
					if err != nil {
						return err
					}
					if len(gid) == 16 {
						a.trackGIDs = append(a.trackGIDs, gid)
					}
				}
				return nil
			})
		case f.num == 17 && f.wire == wireBytes:
			imgs, err := decodeSPImageGroup(f.data)
			if err != nil {
				return err
			}
			a.coverGroup = append(a.coverGroup, imgs...)
		case f.num == 42 && f.wire == wireVarint:
			a.prerelease = f.int64()
		}
		return nil
	})
	return a, err
}

func (a *spAlbum) coverURL(large bool) string {
	if u := bestImageURL(a.coverGroup, large); u != "" {
		return u
	}
	return bestImageURL(a.covers, large)
}

type spTopTracks struct {
	country   string
	trackGIDs [][]byte
}

type spArtist struct {
	gid              []byte
	name             string
	topTracks        []spTopTracks
	albumGroupGIDs   [][]byte
	singleGroupGIDs  [][]byte
	compGroupGIDs    [][]byte
	appearsGroupGIDs [][]byte
	portraits        []spImage
	portraitGroup    []spImage
}

func decodeSPAlbumGroup(data []byte) ([][]byte, error) {
	var gids [][]byte
	err := decodeProto(data, func(f protoField) error {
		if f.num == 1 && f.wire == wireBytes {
			var gid []byte
			if err := decodeProto(f.data, func(af protoField) error {
				if af.num == 1 && af.wire == wireBytes {
					gid = append([]byte(nil), af.data...)
				}
				return nil
			}); err != nil {
				return err
			}
			if len(gid) == 16 {
				gids = append(gids, gid)
			}
		}
		return nil
	})
	return gids, err
}

func decodeSPArtist(data []byte) (*spArtist, error) {
	a := &spArtist{}
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			a.gid = append([]byte(nil), f.data...)
		case f.num == 2 && f.wire == wireBytes:
			a.name = f.str()
		case f.num == 4 && f.wire == wireBytes:
			var tt spTopTracks
			if err := decodeProto(f.data, func(tf protoField) error {
				switch {
				case tf.num == 1 && tf.wire == wireBytes:
					tt.country = tf.str()
				case tf.num == 2 && tf.wire == wireBytes:
					gid, err := decodeSPTrackRef(tf.data)
					if err != nil {
						return err
					}
					if len(gid) == 16 {
						tt.trackGIDs = append(tt.trackGIDs, gid)
					}
				}
				return nil
			}); err != nil {
				return err
			}
			a.topTracks = append(a.topTracks, tt)
		case f.num == 5 && f.wire == wireBytes:
			gids, err := decodeSPAlbumGroup(f.data)
			if err != nil {
				return err
			}
			a.albumGroupGIDs = append(a.albumGroupGIDs, gids...)
		case f.num == 6 && f.wire == wireBytes:
			gids, err := decodeSPAlbumGroup(f.data)
			if err != nil {
				return err
			}
			a.singleGroupGIDs = append(a.singleGroupGIDs, gids...)
		case f.num == 7 && f.wire == wireBytes:
			gids, err := decodeSPAlbumGroup(f.data)
			if err != nil {
				return err
			}
			a.compGroupGIDs = append(a.compGroupGIDs, gids...)
		case f.num == 8 && f.wire == wireBytes:
			gids, err := decodeSPAlbumGroup(f.data)
			if err != nil {
				return err
			}
			a.appearsGroupGIDs = append(a.appearsGroupGIDs, gids...)
		case f.num == 11 && f.wire == wireBytes:
			img, err := decodeSPImage(f.data)
			if err != nil {
				return err
			}
			a.portraits = append(a.portraits, img)
		case f.num == 17 && f.wire == wireBytes:
			imgs, err := decodeSPImageGroup(f.data)
			if err != nil {
				return err
			}
			a.portraitGroup = append(a.portraitGroup, imgs...)
		}
		return nil
	})
	return a, err
}

func (a *spArtist) portraitURL(large bool) string {
	imgs := make([]spImage, 0, len(a.portraitGroup)+len(a.portraits))
	imgs = append(imgs, a.portraitGroup...)
	imgs = append(imgs, a.portraits...)
	return bestImageURL(imgs, large)
}

func decodeVisualBanner(data []byte) string {
	var bestURL string
	var bestSize int32 = -1
	_ = decodeProto(data, func(f protoField) error {
		if f.num != 6 || f.wire != wireBytes { // wide_full_bleed_image
			return nil
		}
		return decodeProto(f.data, func(vf protoField) error {
			if vf.num != 1 || vf.wire != wireBytes { // instances
				return nil
			}
			var cdn string
			var sz int32
			_ = decodeProto(vf.data, func(inf protoField) error {
				switch {
				case inf.num == 1 && inf.wire == wireBytes:
					_ = decodeProto(inf.data, func(ff protoField) error {
						if ff.num == 1 && ff.wire == wireBytes {
							cdn = ff.str()
						}
						return nil
					})
				case inf.num == 2 && inf.wire == wireVarint:
					sz = inf.int32()
				}
				return nil
			})
			if fetchableURL(cdn) && sz >= bestSize {
				bestSize = sz
				bestURL = cdn
			}
			return nil
		})
	})
	return bestURL
}

type spIdentityProfile struct {
	name   string
	avatar string
}

func decodeIdentityProfile(data []byte) (spIdentityProfile, error) {
	var p spIdentityProfile
	var bestWidth int32 = -1
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 2 && f.wire == wireBytes:
			return decodeProto(f.data, func(nf protoField) error {
				if nf.num == 1 && nf.wire == wireBytes {
					p.name = nf.str()
				}
				return nil
			})
		case f.num == 3 && f.wire == wireBytes:
			var w int32
			var u string
			if err := decodeProto(f.data, func(imf protoField) error {
				switch {
				case imf.num == 1 && imf.wire == wireVarint:
					w = imf.int32()
				case imf.num == 3 && imf.wire == wireBytes:
					u = imf.str()
				}
				return nil
			}); err != nil {
				return err
			}
			if img := playlistImageURL(u); img != "" && w >= bestWidth {
				bestWidth = w
				p.avatar = img
			}
		}
		return nil
	})
	return p, err
}

type spGenreMeta struct {
	name     string
	imageURL string
}

func decodeSearchGenreMetadata(data []byte) (spGenreMeta, error) {
	var g spGenreMeta
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			g.name = f.str()
		case f.num == 2 && f.wire == wireBytes:
			g.imageURL = f.str()
		}
		return nil
	})
	return g, err
}

// --- Model Converters ---

func artistsToMusic(in []spArtist) []music.Artist {
	out := make([]music.Artist, 0, len(in))
	for _, a := range in {
		if a.name == "" {
			continue
		}
		id, _ := encodeBase62(a.gid)
		out = append(out, music.Artist{
			ID:       id,
			Name:     a.name,
			ImageURL: a.portraitURL(false),
			URL:      shareURL("artist", id),
		})
	}
	return out
}

func albumToMusic(uri string, a *spAlbum) music.Album {
	id := strings.TrimPrefix(uri, prefixAlbum)
	if id == "" {
		id, _ = encodeBase62(a.gid)
	}
	return music.Album{
		ID:       id,
		Name:     cmp.Or(a.name, "Unknown"),
		ImageURL: a.coverURL(true),
		Artists:  artistsToMusic(a.artists),
		Released: formatSPDate(a.date),
		URL:      shareURL("album", id),
	}
}

func artistToMusic(uri string, a *spArtist) music.Artist {
	id := strings.TrimPrefix(uri, prefixArtist)
	if id == "" {
		id, _ = encodeBase62(a.gid)
	}
	return music.Artist{
		ID:       id,
		Name:     cmp.Or(a.name, "Unknown"),
		ImageURL: a.portraitURL(true),
		URL:      shareURL("artist", id),
	}
}

func trackToMusic(uri string, t *spTrack) music.Track {
	id := strings.TrimPrefix(uri, prefixTrack)
	if id == "" {
		id, _ = encodeBase62(t.gid)
	}
	var alb music.Album
	if t.album != nil {
		albID, _ := encodeBase62(t.album.gid)
		alb = music.Album{
			ID:       albID,
			Name:     t.album.name,
			ImageURL: t.album.coverURL(true),
			Artists:  artistsToMusic(t.album.artists),
			Released: formatSPDate(t.album.date),
			URL:      shareURL("album", albID),
		}
	}
	dur := int64(max(t.durationMs, 0))
	return music.Track{
		ID:          id,
		Source:      SourceID,
		Name:        cmp.Or(t.name, "Unknown"),
		Artists:     artistsToMusic(t.artists),
		Album:       alb,
		Duration:    dur,
		URL:         shareURL("track", id),
		Unavailable: len(t.files) == 0 && len(t.alternatives) == 0,
		Explicit:    t.explicit,
	}
}

func (s *Source) hydrateTracks(ctx context.Context, uris []string) ([]music.Track, error) {
	if len(uris) == 0 {
		return nil, nil
	}
	reqs := make([]metaReq, 0, len(uris))
	for _, u := range uris {
		reqs = append(reqs, metaReq{uri: u, kinds: []int32{extTrackV4}})
	}
	data, err := s.extendedMetadata(ctx, reqs)
	if err != nil {
		return nil, err
	}
	tracks := make([]music.Track, 0, len(uris))
	for _, u := range uris {
		raw, ok := data[metaKey{kind: extTrackV4, uri: u}]
		if !ok {
			continue
		}
		t, err := decodeSPTrack(raw)
		if err != nil {
			continue
		}
		tracks = append(tracks, trackToMusic(u, t))
	}
	return tracks, nil
}

func (s *Source) hydrateAlbums(ctx context.Context, uris []string) (map[string]music.Album, error) {
	out := make(map[string]music.Album, len(uris))
	for start := 0; start < len(uris); start += albumBatchSize {
		end := min(start+albumBatchSize, len(uris))
		chunk := uris[start:end]
		reqs := make([]metaReq, len(chunk))
		for i, u := range chunk {
			reqs[i] = metaReq{uri: u, kinds: []int32{extAlbumV4}}
		}
		data, err := s.extendedMetadata(ctx, reqs)
		if err != nil {
			return nil, err
		}
		for _, u := range chunk {
			if raw, ok := data[metaKey{kind: extAlbumV4, uri: u}]; ok {
				if a, err := decodeSPAlbum(raw); err == nil {
					out[u] = albumToMusic(u, a)
				}
			}
		}
	}
	return out, nil
}

func (s *Source) hydrateArtists(ctx context.Context, uris []string) (map[string]music.Artist, error) {
	out := make(map[string]music.Artist, len(uris))
	reqs := make([]metaReq, len(uris))
	for i, u := range uris {
		reqs[i] = metaReq{uri: u, kinds: []int32{extArtistV4}}
	}
	data, err := s.extendedMetadata(ctx, reqs)
	if err != nil {
		return nil, err
	}
	for _, u := range uris {
		if raw, ok := data[metaKey{kind: extArtistV4, uri: u}]; ok {
			if a, err := decodeSPArtist(raw); err == nil {
				out[u] = artistToMusic(u, a)
			}
		}
	}
	return out, nil
}

// --- SearchView v3 ---

type searchHit struct {
	uri      string
	name     string
	imageURI string
	album    *searchAlbum
	playlist *searchPlaylist
}

type searchAlbum struct {
	artistNames string
	albumType   int32
	releaseYear int32
	releaseSec  int64
	releaseISO  string
	artists     []music.Artist
}

type searchPlaylist struct {
	trackCount int
	ownerName  string
}

func decodeSearchView(data []byte) ([]searchHit, error) {
	var hits []searchHit
	err := decodeProto(data, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes {
			return nil
		}
		var h searchHit
		if err := decodeProto(f.data, func(ef protoField) error {
			switch {
			case ef.num == 1 && ef.wire == wireBytes:
				h.uri = ef.str()
			case ef.num == 2 && ef.wire == wireBytes:
				h.name = ef.str()
			case ef.num == 3 && ef.wire == wireBytes:
				h.imageURI = ef.str()
			case ef.num == 6 && ef.wire == wireBytes:
				a := &searchAlbum{}
				if err := decodeProto(ef.data, func(af protoField) error {
					switch {
					case af.num == 1 && af.wire == wireBytes:
						a.artistNames = af.str()
					case af.num == 2 && af.wire == wireVarint:
						a.albumType = af.int32()
					case af.num == 3 && af.wire == wireVarint:
						a.releaseYear = af.int32()
					case af.num == 5 && af.wire == wireBytes:
						return decodeProto(af.data, func(tf protoField) error {
							if tf.num == 1 && tf.wire == wireVarint {
								a.releaseSec = tf.int64()
							}
							return nil
						})
					case af.num == 6 && af.wire == wireBytes:
						a.releaseISO = af.str()
					case af.num == 7 && af.wire == wireBytes:
						var uri, name string
						if err := decodeProto(af.data, func(rf protoField) error {
							switch {
							case rf.num == 1 && rf.wire == wireBytes:
								uri = rf.str()
							case rf.num == 2 && rf.wire == wireBytes:
								name = rf.str()
							}
							return nil
						}); err != nil {
							return err
						}
						id := strings.TrimPrefix(uri, prefixArtist)
						a.artists = append(a.artists, music.Artist{ID: id, Name: name, URL: shareURL("artist", id)})
					}
					return nil
				}); err != nil {
					return err
				}
				h.album = a
			case ef.num == 7 && ef.wire == wireBytes:
				p := &searchPlaylist{}
				if err := decodeProto(ef.data, func(pf protoField) error {
					switch {
					case pf.num == 3 && pf.wire == wireVarint:
						p.trackCount = max(int(pf.int32()), 0)
					case pf.num == 5 && pf.wire == wireBytes:
						p.ownerName = pf.str()
					}
					return nil
				}); err != nil {
					return err
				}
				h.playlist = p
			}
			return nil
		}); err != nil {
			return err
		}
		hits = append(hits, h)
		return nil
	})
	return hits, err
}

func (s *Source) searchView(ctx context.Context, query, entityType string, limit int) ([]searchHit, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("entity_types", entityType)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	q.Set("request_id", randomUUID())
	raw, err := s.spGet(ctx, epSearchView+"?"+q.Encode(), linuxHeaders())
	if err != nil {
		return nil, err
	}
	return decodeSearchView(raw)
}

// --- Casita Home ---

type casitaShelf struct {
	title string
	uris  []string
}

func decodeCasitaHeading(data []byte) string {
	var text, withDesc, staticText, tmpl string
	var entities []string
	_ = decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 2 && f.wire == wireBytes: // TextHeading
			_ = decodeProto(f.data, func(tf protoField) error {
				if tf.num == 1 && tf.wire == wireBytes {
					text = tf.str()
				}
				return nil
			})
		case f.num == 3 && f.wire == wireBytes: // EnrichedHeading
			_ = decodeProto(f.data, func(ef protoField) error {
				switch {
				case ef.num == 1 && ef.wire == wireBytes:
					tmpl = ef.str()
				case ef.num == 2 && ef.wire == wireBytes:
					_ = decodeProto(ef.data, func(nf protoField) error {
						if nf.num == 1 && nf.wire == wireBytes {
							entities = append(entities, nf.str())
						}
						return nil
					})
				}
				return nil
			})
		case f.num == 5 && f.wire == wireBytes: // HeadingWithDescription
			_ = decodeProto(f.data, func(df protoField) error {
				if df.num == 1 && df.wire == wireBytes {
					withDesc = df.str()
				}
				return nil
			})
		case f.num == 6 && f.wire == wireBytes: // StaticEnrichedHeading
			_ = decodeProto(f.data, func(sf protoField) error {
				if sf.num == 1 && sf.wire == wireBytes {
					staticText = sf.str()
				}
				return nil
			})
		}
		return nil
	})
	if text != "" {
		return text
	}
	if tmpl != "" {
		res := tmpl
		for i, name := range entities {
			res = strings.ReplaceAll(res, fmt.Sprintf("{%d}", i), name)
		}
		return res
	}
	return cmp.Or(withDesc, staticText)
}

func decodeCasitaShelf(data []byte) casitaShelf {
	var sh casitaShelf
	_ = decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			sh.title = decodeCasitaHeading(f.data)
		case f.num == 2 && f.wire == wireBytes: // Provided
			_ = decodeProto(f.data, func(pf protoField) error {
				if pf.num == 1 && pf.wire == wireBytes { // Items
					_ = decodeProto(pf.data, func(itf protoField) error {
						if itf.num == 1 && itf.wire == wireBytes { // Item
							_ = decodeProto(itf.data, func(uf protoField) error {
								if uf.num == 1 && uf.wire == wireBytes {
									u := uf.str()
									if strings.HasPrefix(u, "spotify:") {
										sh.uris = append(sh.uris, u)
									}
								}
								return nil
							})
						}
						return nil
					})
				}
				return nil
			})
		}
		return nil
	})
	return sh
}

func decodeCasitaHome(data []byte) (shortcuts []string, shelves []casitaShelf, err error) {
	err = decodeProto(data, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes { // HomeStructure
			return nil
		}
		return decodeProto(f.data, func(sf protoField) error {
			if sf.num != 1 || sf.wire != wireBytes { // Section
				return nil
			}
			return decodeProto(sf.data, func(secf protoField) error {
				switch {
				case secf.num == 2 && secf.wire == wireBytes: // shortcuts
					sh := decodeCasitaShelf(secf.data)
					shortcuts = append(shortcuts, sh.uris...)
				case secf.num == 3 && secf.wire == wireBytes: // shelf
					shelves = append(shelves, decodeCasitaShelf(secf.data))
				case secf.num == 12 && secf.wire == wireBytes: // single
					var title, itemURI string
					_ = decodeProto(secf.data, func(sgf protoField) error {
						switch {
						case sgf.num == 1 && sgf.wire == wireBytes:
							title = decodeCasitaHeading(sgf.data)
						case sgf.num == 2 && sgf.wire == wireBytes:
							_ = decodeProto(sgf.data, func(uf protoField) error {
								if uf.num == 1 && uf.wire == wireBytes {
									itemURI = uf.str()
								}
								return nil
							})
						}
						return nil
					})
					if strings.HasPrefix(itemURI, "spotify:") {
						shelves = append(shelves, casitaShelf{title: title, uris: []string{itemURI}})
					}
				}
				return nil
			})
		})
	})
	return shortcuts, shelves, err
}

// --- Browsita ---

type browsitaItem struct {
	entityURI string
	targetURI string
}

type browsitaSection struct {
	uri        string
	title      string
	actionURI  string
	items      []browsitaItem
}

func decodeBrowsita(data []byte) ([]browsitaSection, error) {
	var sections []browsitaSection
	err := decodeProto(data, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes {
			return nil
		}
		return decodeProto(f.data, func(sf protoField) error {
			if sf.num != 1 || sf.wire != wireBytes {
				return nil
			}
			var sec browsitaSection
			if err := decodeProto(sf.data, func(bf protoField) error {
				switch {
				case bf.num == 1 && bf.wire == wireBytes: // SectionMetadata
					return decodeProto(bf.data, func(mf protoField) error {
						if mf.num == 1 && mf.wire == wireBytes {
							sec.uri = mf.str()
						}
						return nil
					})
				case bf.num == 2 && bf.wire == wireBytes: // BrowseShelf
					return decodeProto(bf.data, func(shf protoField) error {
						switch {
						case shf.num == 1 && shf.wire == wireBytes: // BrowseHeading
							return decodeProto(shf.data, func(hf protoField) error {
								if hf.num == 1 && hf.wire == wireBytes { // BrowseTextHeading
									return decodeProto(hf.data, func(tf protoField) error {
										switch {
										case tf.num == 1 && tf.wire == wireBytes:
											sec.title = tf.str()
										case tf.num == 2 && tf.wire == wireBytes: // Action
											return decodeProto(tf.data, func(af protoField) error {
												if af.num == 2 && af.wire == wireBytes {
													sec.actionURI = af.str()
												}
												return nil
											})
										}
										return nil
									})
								}
								return nil
							})
						case shf.num == 2 && shf.wire == wireBytes: // BrowseItem
							var it browsitaItem
							if err := decodeProto(shf.data, func(itf protoField) error {
								switch {
								case itf.num == 1 && itf.wire == wireBytes:
									it.entityURI = itf.str()
								case itf.num == 2 && itf.wire == wireBytes:
									it.targetURI = itf.str()
								}
								return nil
							}); err != nil {
								return err
							}
							sec.items = append(sec.items, it)
						}
						return nil
					})
				}
				return nil
			}); err != nil {
				return err
			}
			sections = append(sections, sec)
			return nil
		})
	})
	return sections, err
}

// --- UserProfileView ---

type spUserProfile struct {
	uri             string
	name            string
	imageURL        string
	followersCount  uint64
	followingCount  uint64
	publicPlaylists []music.Playlist
}

func (s *Source) fetchUserProfile(ctx context.Context, user string, playlistLimit int) (*spUserProfile, error) {
	path := fmt.Sprintf("%s/%s?playlist_limit=%d&artist_limit=0", epUserProfile, url.PathEscape(user), playlistLimit)
	h := http.Header{}
	h.Set("Accept", protobufMIME)
	raw, err := s.spGet(ctx, path, h)
	if err != nil {
		return nil, err
	}
	p := &spUserProfile{}
	err = decodeProto(raw, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			p.uri = f.str()
		case f.num == 2 && f.wire == wireBytes:
			p.name = f.str()
		case f.num == 3 && f.wire == wireBytes:
			p.imageURL = f.str()
		case f.num == 4 && f.wire == wireVarint:
			p.followersCount = f.u64
		case f.num == 5 && f.wire == wireVarint:
			p.followingCount = f.u64
		case f.num == 8 && f.wire == wireBytes:
			var uri, name, img, ownerName, ownerURI string
			if err := decodeProto(f.data, func(pf protoField) error {
				switch {
				case pf.num == 1 && pf.wire == wireBytes:
					uri = pf.str()
				case pf.num == 2 && pf.wire == wireBytes:
					name = pf.str()
				case pf.num == 3 && pf.wire == wireBytes:
					img = pf.str()
				case pf.num == 5 && pf.wire == wireBytes:
					ownerName = pf.str()
				case pf.num == 6 && pf.wire == wireBytes:
					ownerURI = pf.str()
				}
				return nil
			}); err != nil {
				return err
			}
			id := strings.TrimPrefix(uri, prefixPlaylist)
			if id == "" || name == "" {
				return nil
			}
			owner := ownerName
			if owner == "" {
				owner = strings.TrimPrefix(ownerURI, prefixUser)
			}
			p.publicPlaylists = append(p.publicPlaylists, music.Playlist{
				ID:       id,
				Name:     name,
				ImageURL: playlistImageURL(img),
				Owner:    owner,
				URL:      shareURL("playlist", id),
			})
		}
		return nil
	})
	return p, err
}

// --- Color Lyrics v3 ---

type spLyricSync struct {
	startMs  int64
	endMs    int64
	numChars int64
}

type spLyricLine struct {
	startMs  int64
	endMs    int64
	words    string
	syncData []spLyricSync
}

type spLyricSheet struct {
	syncType int32 // 0=Unsynced, 1=LineSynced, 2=SyllableSynced
	lines    []spLyricLine
}

func decodeColorLyrics(data []byte) (*spLyricSheet, error) {
	var sheet *spLyricSheet
	err := decodeProto(data, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes {
			return nil
		}
		s := &spLyricSheet{}
		if err := decodeProto(f.data, func(sf protoField) error {
			switch {
			case sf.num == 1 && sf.wire == wireVarint:
				s.syncType = sf.int32()
			case sf.num == 2 && sf.wire == wireBytes:
				var ln spLyricLine
				if err := decodeProto(sf.data, func(lf protoField) error {
					switch {
					case lf.num == 1 && lf.wire == wireVarint:
						ln.startMs = lf.int64()
					case lf.num == 2 && lf.wire == wireVarint:
						ln.endMs = lf.int64()
					case lf.num == 3 && lf.wire == wireBytes:
						ln.words = lf.str()
					case lf.num == 4 && lf.wire == wireBytes:
						var sd spLyricSync
						if err := decodeProto(lf.data, func(df protoField) error {
							switch {
							case df.num == 1 && df.wire == wireVarint:
								sd.startMs = df.int64()
							case df.num == 2 && df.wire == wireVarint:
								sd.endMs = df.int64()
							case df.num == 3 && df.wire == wireVarint:
								sd.numChars = df.int64()
							}
							return nil
						}); err != nil {
							return err
						}
						ln.syncData = append(ln.syncData, sd)
					}
					return nil
				}); err != nil {
					return err
				}
				s.lines = append(s.lines, ln)
			}
			return nil
		}); err != nil {
			return err
		}
		sheet = s
		return nil
	})
	return sheet, err
}

// buildLyricWords splits text by UTF-16 code unit counts from Spotify's SyncData.
func buildLyricWords(text string, syncData []spLyricSync) []music.LyricWord {
	if len(syncData) == 0 {
		return nil
	}
	byteIdx := 0
	var out []music.LyricWord
	for _, seg := range syncData {
		if seg.numChars < 0 {
			return nil
		}
		if seg.numChars == 0 {
			continue
		}
		rem := int(seg.numChars)
		startByte := byteIdx
		for rem > 0 {
			if byteIdx >= len(text) {
				return nil
			}
			r, sz := utf8.DecodeRuneInString(text[byteIdx:])
			u16Len := utf16.RuneLen(r)
			if u16Len <= 0 || rem < u16Len {
				return nil
			}
			rem -= u16Len
			byteIdx += sz
		}
		if seg.startMs < 0 || seg.endMs <= seg.startMs {
			return nil
		}
		out = append(out, music.LyricWord{
			Start: seg.startMs,
			End:   seg.endMs,
			Text:  text[startByte:byteIdx],
		})
	}
	if len(out) == 0 || strings.TrimSpace(text[byteIdx:]) != "" {
		return nil
	}
	return out
}

func (s *Source) fetchLyrics(ctx context.Context, trackID string) (*music.Lyrics, error) {
	path := epColorLyrics + "/" + url.PathEscape(trackID)
	h := linuxHeaders()
	h.Set("User-Agent", "TubeMusic/1.0")
	raw, err := s.spGet(ctx, path, h)
	var he *httpError
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusGone) {
		return nil, music.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	sheet, err := decodeColorLyrics(raw)
	if err != nil {
		return nil, err
	}
	if sheet == nil || len(sheet.lines) == 0 {
		return nil, music.ErrUnavailable
	}
	if sheet.syncType == 0 { // Unsynced
		var lines []music.LyricLine
		var plain []string
		for _, ln := range sheet.lines {
			txt := strings.TrimSpace(ln.words)
			if txt == "" {
				continue
			}
			lines = append(lines, music.LyricLine{Start: 0, Text: txt})
			plain = append(plain, txt)
		}
		if len(lines) == 0 {
			return nil, music.ErrUnavailable
		}
		return &music.Lyrics{LRC: strings.Join(plain, "\n"), Lines: lines}, nil
	}
	var lines []music.LyricLine
	for _, ln := range sheet.lines {
		txt := strings.TrimSpace(ln.words)
		if txt == "" || txt == "♪" || ln.startMs < 0 {
			continue
		}
		end := int64(0)
		if ln.endMs > ln.startMs {
			end = ln.endMs
		}
		lines = append(lines, music.LyricLine{
			Start: ln.startMs,
			End:   end,
			Text:  txt,
			Words: buildLyricWords(ln.words, ln.syncData),
		})
	}
	if len(lines) == 0 {
		return nil, music.ErrUnavailable
	}
	return &music.Lyrics{Lines: lines}, nil
}

// --- Collection v2 ---

type collectionItem struct {
	uri       string
	addedAt   int32
	isRemoved bool
}

func (s *Source) collectionItems(ctx context.Context, set, prefix string) ([]collectionItem, error) {
	user, err := s.username()
	if err != nil {
		return nil, err
	}
	limit := int32(300)
	if set == "collection" {
		limit = 2000
	}
	var found []collectionItem
	token := ""
	for range 200 {
		var w protoWriter
		w.str(1, user)
		w.str(2, set)
		w.optStr(3, token)
		w.int32(4, limit)
		raw, err := s.spReadProto(ctx, epCollectionPaging, collectionMIME, w.bytes())
		if err != nil {
			return nil, err
		}
		var next string
		err = decodeProto(raw, func(f protoField) error {
			switch {
			case f.num == 1 && f.wire == wireBytes:
				var it collectionItem
				if err := decodeProto(f.data, func(cf protoField) error {
					switch {
					case cf.num == 1 && cf.wire == wireBytes:
						it.uri = cf.str()
					case cf.num == 2 && cf.wire == wireVarint:
						it.addedAt = cf.int32()
					case cf.num == 3 && cf.wire == wireVarint:
						it.isRemoved = cf.bool()
					}
					return nil
				}); err != nil {
					return err
				}
				if !it.isRemoved && strings.HasPrefix(it.uri, prefix) {
					found = append(found, it)
				}
			case f.num == 2 && f.wire == wireBytes:
				next = f.str()
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if next == "" {
			return found, nil
		}
		token = next
	}
	return found, nil
}

func (s *Source) writeCollection(ctx context.Context, set, uri string, saved bool) error {
	user, err := s.username()
	if err != nil {
		return err
	}
	now := time.Now()
	seq := collectionUpdateSeq.Add(1)
	updateID := fmt.Sprintf("tubemusic-%d-%d-%d", now.Unix(), now.Nanosecond(), seq)

	var w protoWriter
	w.str(1, user)
	w.str(2, set)
	w.msg(3, func(it *protoWriter) {
		it.str(1, uri)
		if saved {
			it.int32(2, int32(now.Unix()))
		} else {
			it.bool(3, true)
		}
	})
	w.str(4, updateID)
	_, err = s.spPostProto(ctx, epCollectionWrite, collectionMIME, w.bytes())
	return err
}

// --- ListReadService & Playlist v2 ---

type listQuery struct {
	uri     string
	hasPage bool
	pageLen int32
	offset  int32
}

type listProjection struct {
	list       []int32
	items      []int32
	referenced []int32
}

type listAttributes struct {
	uri                string
	name               string
	description        string
	ownerUsername      string
	canEditItems       bool
	approximateLength  int64
	publishedToProfile bool
	pictureFileID      []byte
	pictureSizes       []pictureSize
	formatAttributes   map[string]string
}

type pictureSize struct {
	targetName string
	url        string
}

type listEntity struct {
	attributes *listAttributes
	items      []*listAttributes
	metaItems  map[string]*listAttributes
	revision   []byte
}

func decodeListAttributes(data []byte) (*listAttributes, error) {
	a := &listAttributes{}
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			a.uri = f.str()
		case f.num == 3 && f.wire == wireBytes:
			a.name = f.str()
		case f.num == 4 && f.wire == wireBytes:
			a.description = f.str()
		case f.num == 7 && f.wire == wireBytes:
			a.ownerUsername = f.str()
		case f.num == 9 && f.wire == wireBytes:
			return decodeProto(f.data, func(cf protoField) error {
				if cf.num == 5 && cf.wire == wireVarint {
					a.canEditItems = cf.bool()
				}
				return nil
			})
		case f.num == 13 && f.wire == wireVarint:
			a.approximateLength = f.int64()
		case f.num == 15 && f.wire == wireVarint:
			a.publishedToProfile = f.bool()
		case f.num == 20 && f.wire == wireBytes:
			a.pictureFileID = append([]byte(nil), f.data...)
		case f.num == 21 && f.wire == wireBytes:
			return decodeProto(f.data, func(pf protoField) error {
				if pf.num != 1 || pf.wire != wireBytes {
					return nil
				}
				var ps pictureSize
				if err := decodeProto(pf.data, func(sf protoField) error {
					switch {
					case sf.num == 1 && sf.wire == wireBytes:
						ps.targetName = sf.str()
					case sf.num == 2 && sf.wire == wireBytes:
						ps.url = sf.str()
					}
					return nil
				}); err != nil {
					return err
				}
				a.pictureSizes = append(a.pictureSizes, ps)
				return nil
			})
		case f.num == 24 && f.wire == wireBytes:
			return decodeProto(f.data, func(mf protoField) error {
				if mf.num == 1 && mf.wire == wireBytes {
					k, v, err := decodeMapStringString(mf.data)
					if err != nil {
						return err
					}
					if a.formatAttributes == nil {
						a.formatAttributes = map[string]string{}
					}
					a.formatAttributes[k] = v
				}
				return nil
			})
		}
		return nil
	})
	return a, err
}

func (a *listAttributes) coverURL() string {
	for _, target := range []string{"xlarge", "large", "default", "small"} {
		for _, ps := range a.pictureSizes {
			if ps.targetName == target {
				if u := playlistImageURL(ps.url); u != "" {
					return u
				}
			}
		}
	}
	for _, ps := range a.pictureSizes {
		if u := playlistImageURL(ps.url); u != "" {
			return u
		}
	}
	if len(a.pictureFileID) > 0 {
		if s := string(a.pictureFileID); strings.HasPrefix(s, "spotify:image:") {
			return playlistImageURL(s)
		}
		return imageURL(a.pictureFileID)
	}
	return ""
}

func (a *listAttributes) toPlaylist(id, currentUser string) music.Playlist {
	owner := a.ownerUsername
	if owner == "spotify" {
		owner = "Spotify"
	}
	return music.Playlist{
		ID:          id,
		Name:        cmp.Or(a.name, "Unknown"),
		ImageURL:    a.coverURL(),
		Description: a.description,
		Owner:       owner,
		TrackCount:  max(int(a.approximateLength), 0),
		Mine:        a.ownerUsername != "" && a.ownerUsername == currentUser,
		URL:         shareURL("playlist", id),
	}
}

func encodeRequestedFields(w *protoWriter, proj listProjection) {
	w.msg(2, func(lr *protoWriter) { // ListResponseRequestedFields
		lr.msg(1, func(ent *protoWriter) { // ListEntityRequestedFields
			if len(proj.list) > 0 {
				ent.msg(1, func(a *protoWriter) { a.packedInt32(1, proj.list) })
			}
			if len(proj.items) > 0 {
				ent.msg(2, func(it *protoWriter) {
					it.msg(2, func(a *protoWriter) { a.packedInt32(1, proj.items) })
				})
			}
			if len(proj.referenced) > 0 {
				ent.msg(3, func(mi *protoWriter) {
					mi.msg(1, func(a *protoWriter) { a.packedInt32(1, proj.referenced) })
				})
			}
		})
	})
}

func (s *Source) getLists(ctx context.Context, queries []listQuery, proj listProjection) ([]*listEntity, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	// Deduplicate queries (duplicate projections can fail the entire GetLists RPC).
	type qkey struct {
		uri     string
		hasPage bool
		pageLen int32
		offset  int32
	}
	slots := make(map[qkey]int, len(queries))
	var unique []listQuery
	order := make([]int, len(queries))
	for i, q := range queries {
		k := qkey(q)
		idx, ok := slots[k]
		if !ok {
			idx = len(unique)
			slots[k] = idx
			unique = append(unique, q)
		}
		order[i] = idx
	}

	var w protoWriter
	for _, q := range unique {
		w.msg(1, func(r *protoWriter) { // GetListRequest
			r.msg(1, func(id *protoWriter) { // ListIdentifier
				id.str(1, q.uri)
			})
			r.msg(2, func(opt *protoWriter) { // RequestOptions
				opt.msg(4, func(rf *protoWriter) {
					encodeRequestedFields(rf, proj)
				})
				if q.hasPage {
					opt.msg(6, func(pg *protoWriter) {
						pg.int32(1, q.pageLen)
						if q.offset != 0 {
							pg.int32(3, q.offset)
						}
					})
				}
			})
		})
	}
	raw, err := s.spReadProto(ctx, epGetLists, protobufMIME, w.bytes())
	if err != nil {
		return nil, err
	}
	var rawResps [][]byte
	if err := decodeProto(raw, func(f protoField) error {
		if f.num == 1 && f.wire == wireBytes {
			rawResps = append(rawResps, f.data)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(rawResps) != len(unique) {
		return nil, fmt.Errorf("spotify: GetLists returned %d entries, expected %d", len(rawResps), len(unique))
	}

	parsed := make([]*listEntity, len(unique))
	for i, respBytes := range rawResps {
		ent, err := decodeGetListResponse(respBytes)
		if err != nil {
			return nil, err
		}
		parsed[i] = ent
	}
	out := make([]*listEntity, len(queries))
	for i, idx := range order {
		out[i] = parsed[idx]
	}
	return out, nil
}

func decodeGetListResponse(data []byte) (*listEntity, error) {
	var ent *listEntity
	var revision []byte
	var reqErrMsg string
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes: // ListEntity
			e := &listEntity{metaItems: map[string]*listAttributes{}}
			if err := decodeProto(f.data, func(ef protoField) error {
				switch {
				case ef.num == 1 && ef.wire == wireBytes:
					a, err := decodeListAttributes(ef.data)
					if err != nil {
						return err
					}
					e.attributes = a
				case ef.num == 2 && ef.wire == wireBytes: // ListItem
					var itemAttr *listAttributes
					if err := decodeProto(ef.data, func(itf protoField) error {
						if itf.num == 2 && itf.wire == wireBytes {
							a, err := decodeListAttributes(itf.data)
							if err != nil {
								return err
							}
							itemAttr = a
						}
						return nil
					}); err != nil {
						return err
					}
					e.items = append(e.items, itemAttr)
				case ef.num == 3 && ef.wire == wireBytes: // map<string, ProjectedMetaItem>
					k, valBytes, err := decodeMapStringBytes(ef.data)
					if err != nil {
						return err
					}
					var metaAttr *listAttributes
					if err := decodeProto(valBytes, func(mf protoField) error {
						if mf.num == 1 && mf.wire == wireBytes {
							a, err := decodeListAttributes(mf.data)
							if err != nil {
								return err
							}
							metaAttr = a
						}
						return nil
					}); err != nil {
						return err
					}
					if k != "" && metaAttr != nil {
						e.metaItems[k] = metaAttr
					}
				}
				return nil
			}); err != nil {
				return err
			}
			ent = e
		case f.num == 2 && f.wire == wireBytes: // ResponseInfo
			return decodeProto(f.data, func(inf protoField) error {
				switch {
				case inf.num == 1 && inf.wire == wireBytes: // RequestError
					return decodeProto(inf.data, func(rf protoField) error {
						if rf.num == 6 && rf.wire == wireBytes {
							reqErrMsg = rf.str()
						}
						return nil
					})
				case inf.num == 7 && inf.wire == wireBytes:
					revision = append([]byte(nil), inf.data...)
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if reqErrMsg != "" {
		return nil, fmt.Errorf("spotify: list read failed: %s", reqErrMsg)
	}
	if ent == nil {
		return nil, errors.New("spotify: GetLists omitted list entity")
	}
	ent.revision = revision
	return ent, nil
}

// Playlist v2 ListChanges builders.

func encodeListChanges(revision []byte, ops []func(*protoWriter)) []byte {
	var w protoWriter
	if len(revision) > 0 {
		w.rawBytes(1, revision)
	}
	w.msg(2, func(d *protoWriter) { // Delta
		for _, op := range ops {
			d.msg(2, op)
		}
		d.msg(4, func(ci *protoWriter) { // ChangeInfo
			ci.msg(10, func(si *protoWriter) { // SourceInfo
				si.int32(1, playlistSourceClient)
			})
		})
	})
	w.bool(3, true) // want_resulting_revisions
	return w.bytes()
}

func opRenamePlaylist(name string) func(*protoWriter) {
	return func(op *protoWriter) {
		op.int32(1, opKindUpdateListAttributes)
		op.msg(6, func(u *protoWriter) { // UpdateListAttributes
			u.msg(1, func(ps *protoWriter) { // ListAttributesPartialState
				ps.msg(1, func(la *protoWriter) { // ListAttributes
					la.str(1, name)
				})
			})
		})
	}
}

func opAppendItems(uris []string) func(*protoWriter) {
	return func(op *protoWriter) {
		op.int32(1, opKindAdd)
		op.msg(2, func(add *protoWriter) {
			for _, u := range uris {
				add.msg(2, func(it *protoWriter) {
					it.str(1, u)
				})
			}
			add.bool(4, true) // add_last
		})
	}
}

func opRemoveItem(uri string, index int32) func(*protoWriter) {
	return func(op *protoWriter) {
		op.int32(1, opKindRem)
		op.msg(3, func(rem *protoWriter) {
			rem.int32(1, index)
			rem.int32(2, 1)
			rem.msg(3, func(it *protoWriter) {
				it.str(1, uri)
			})
			rem.bool(7, true) // items_as_key
		})
	}
}

func opMoveOne(from, before int32) func(*protoWriter) {
	return func(op *protoWriter) {
		op.int32(1, opKindMov)
		op.msg(4, func(mov *protoWriter) {
			mov.int32(1, from)
			mov.int32(2, 1)
			mov.int32(3, before)
		})
	}
}

func (s *Source) postPlaylistChanges(ctx context.Context, playlistID string, body []byte) error {
	path := epPlaylistV2 + "/" + url.PathEscape(playlistID) + "/changes"
	_, err := s.spPostProto(ctx, path, protobufMIME, body)
	return err
}

func (s *Source) postRootlistChanges(ctx context.Context, body []byte) error {
	user, err := s.username()
	if err != nil {
		return err
	}
	path := epPlaylistUserV2 + "/" + url.PathEscape(user) + "/rootlist/changes"
	_, err = s.spPostProto(ctx, path, protobufMIME, body)
	return err
}

func (s *Source) playlistSnapshot(ctx context.Context, uri string) ([]string, []byte, error) {
	ents, err := s.getLists(ctx, []listQuery{{uri: uri}}, listProjection{items: []int32{attrURI}})
	if err != nil {
		return nil, nil, err
	}
	ent := ents[0]
	items := make([]string, len(ent.items))
	for i, it := range ent.items {
		if it != nil {
			items[i] = it.uri
		}
	}
	return items, ent.revision, nil
}

// --- SequenceProxy (Radio / Stations) ---

type seqChild struct {
	contextID string
	uid       string
}

type seqPage struct {
	pageID   []byte
	children []seqChild
}

type seqPageResult struct {
	hasError   bool
	children   []seqChild
	nextPageID []byte
}

func decodeSeqChild(data []byte) (seqChild, error) {
	var c seqChild
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			c.contextID = f.str()
		case f.num == 2 && f.wire == wireBytes:
			c.uid = f.str()
		}
		return nil
	})
	return c, err
}

func decodeSeqPage(data []byte) (seqPage, error) {
	var p seqPage
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			p.pageID = append([]byte(nil), f.data...)
		case f.num == 2 && f.wire == wireBytes:
			c, err := decodeSeqChild(f.data)
			if err != nil {
				return err
			}
			p.children = append(p.children, c)
		}
		return nil
	})
	return p, err
}

func encodeSeqClient(w *protoWriter, deviceID string) {
	w.msg(2, func(cl *protoWriter) { // Client
		cl.msg(1, func(dev *protoWriter) { // Device
			dev.str(2, deviceID)
		})
	})
}

func (s *Source) resolveSequencePages(ctx context.Context, uri, deviceID string, pageIDs [][]byte) ([]seqPageResult, error) {
	if len(pageIDs) == 0 {
		return nil, nil
	}
	var w protoWriter
	for _, pid := range pageIDs {
		w.msg(1, func(pq *protoWriter) {
			pq.rawBytes(1, pid)
			pq.msg(2, func(q *protoWriter) {
				q.str(1, uri)
			})
		})
	}
	encodeSeqClient(&w, deviceID)
	raw, err := s.spReadProto(ctx, epResolvePage, protobufMIME, w.bytes())
	if err != nil {
		return nil, err
	}
	byIdx := make(map[uint32]seqPageResult, len(pageIDs))
	if err := decodeProto(raw, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes {
			return nil
		}
		idx, valBytes, err := decodeMapUint32Bytes(f.data)
		if err != nil {
			return err
		}
		var pr seqPageResult
		if err := decodeProto(valBytes, func(pf protoField) error {
			switch {
			case pf.num == 1 && pf.wire == wireBytes:
				pr.hasError = true
			case pf.num == 2 && pf.wire == wireBytes:
				c, err := decodeSeqChild(pf.data)
				if err != nil {
					return err
				}
				pr.children = append(pr.children, c)
			case pf.num == 4 && pf.wire == wireBytes:
				pr.nextPageID = append([]byte(nil), pf.data...)
			}
			return nil
		}); err != nil {
			return err
		}
		byIdx[idx] = pr
		return nil
	}); err != nil {
		return nil, err
	}

	out := make([]seqPageResult, len(pageIDs))
	for i := range pageIDs {
		pr, ok := byIdx[uint32(i)]
		if !ok || pr.hasError {
			return nil, errors.New("spotify: could not resolve sequence page")
		}
		out[i] = pr
	}
	return out, nil
}

func (s *Source) resolveSequence(ctx context.Context, uri string) ([]string, error) {
	deviceID := s.ensureDeviceID()
	var w protoWriter
	w.msg(1, func(q *protoWriter) {
		q.str(1, uri)
	})
	encodeSeqClient(&w, deviceID)

	raw, err := s.spReadProto(ctx, epResolveContext, protobufMIME, w.bytes())
	if err != nil {
		return nil, err
	}

	var resultBytes []byte
	if err := decodeProto(raw, func(f protoField) error {
		if f.num != 1 || f.wire != wireBytes {
			return nil
		}
		idx, val, err := decodeMapUint32Bytes(f.data)
		if err != nil {
			return err
		}
		if idx == 0 {
			resultBytes = val
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(resultBytes) == 0 {
		return nil, errors.New("spotify: missing context result")
	}

	var hasErr bool
	var ctxBytes []byte
	if err := decodeProto(resultBytes, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			hasErr = true
		case f.num == 2 && f.wire == wireBytes:
			ctxBytes = f.data
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if hasErr || len(ctxBytes) == 0 {
		return nil, errors.New("spotify: could not resolve context")
	}

	var inline []seqChild
	var hasInline bool
	var paged []seqPage
	var hasPaged bool
	var chainPage *seqPage
	var chainNext []byte
	var hasChain bool

	if err := decodeProto(ctxBytes, func(f protoField) error {
		switch {
		case f.num == 7 && f.wire == wireBytes: // Sequence
			hasInline = true
			return decodeProto(f.data, func(sf protoField) error {
				if sf.num == 1 && sf.wire == wireBytes {
					c, err := decodeSeqChild(sf.data)
					if err != nil {
						return err
					}
					inline = append(inline, c)
				}
				return nil
			})
		case f.num == 8 && f.wire == wireBytes: // PagedSequence
			hasPaged = true
			return decodeProto(f.data, func(pf protoField) error {
				if pf.num == 1 && pf.wire == wireBytes {
					p, err := decodeSeqPage(pf.data)
					if err != nil {
						return err
					}
					paged = append(paged, p)
				}
				return nil
			})
		case f.num == 9 && f.wire == wireBytes: // ChainSequence
			hasChain = true
			return decodeProto(f.data, func(cf protoField) error {
				switch {
				case cf.num == 1 && cf.wire == wireBytes:
					p, err := decodeSeqPage(cf.data)
					if err != nil {
						return err
					}
					chainPage = &p
				case cf.num == 3 && cf.wire == wireBytes:
					chainNext = append([]byte(nil), cf.data...)
				}
				return nil
			})
		}
		return nil
	}); err != nil {
		return nil, err
	}

	var children []seqChild
	switch {
	case hasInline:
		children = inline
	case hasPaged:
		limit := min(len(paged), maxSequencePages)
		var missing [][]byte
		for _, p := range paged[:limit] {
			if len(p.children) == 0 && len(p.pageID) > 0 {
				missing = append(missing, p.pageID)
			}
		}
		resolved, err := s.resolveSequencePages(ctx, uri, deviceID, missing)
		if err != nil {
			return nil, err
		}
		ri := 0
		for _, p := range paged[:limit] {
			if len(p.children) == 0 && len(p.pageID) > 0 {
				children = append(children, resolved[ri].children...)
				ri++
			} else {
				children = append(children, p.children...)
			}
		}
	case hasChain:
		seen := make(map[string]bool)
		pagesRead := 0
		next := chainNext
		if chainPage != nil {
			if len(chainPage.pageID) > 0 {
				seen[string(chainPage.pageID)] = true
			}
			children = append(children, chainPage.children...)
			if len(children) == 0 && len(chainPage.pageID) > 0 {
				res, err := s.resolveSequencePages(ctx, uri, deviceID, [][]byte{chainPage.pageID})
				if err != nil {
					return nil, err
				}
				children = append(children, res[0].children...)
				if len(res[0].nextPageID) > 0 {
					next = res[0].nextPageID
				}
			}
			pagesRead = 1
		}
		for ; pagesRead < maxSequencePages && len(next) > 0; pagesRead++ {
			if seen[string(next)] {
				break
			}
			seen[string(next)] = true
			res, err := s.resolveSequencePages(ctx, uri, deviceID, [][]byte{next})
			if err != nil {
				return nil, err
			}
			children = append(children, res[0].children...)
			next = res[0].nextPageID
		}
	default:
		return nil, errors.New("spotify: context has no sequence")
	}

	var trackURIs []string
	for _, c := range children {
		if strings.HasPrefix(c.contextID, prefixTrack) {
			trackURIs = append(trackURIs, c.contextID)
		}
	}
	return trackURIs, nil
}

// --- Storage Resolve ---

func (s *Source) audioURLs(ctx context.Context, fileIDHex string) ([]string, error) {
	if !isHex40(fileIDHex) {
		return nil, errors.New("spotify: invalid audio file ID")
	}
	raw, err := s.spGet(ctx, epStorageResolve+"/"+fileIDHex, http.Header{})
	if err != nil {
		return nil, err
	}
	var result int32
	var urls []string
	if err := decodeProto(raw, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireVarint:
			result = f.int32()
		case f.num == 2 && f.wire == wireBytes:
			addr := f.str()
			u, err := url.Parse(addr)
			if err != nil || u.User != nil {
				return nil
			}
			if u.Scheme == "https" || (s.allowAnyHost && u.Scheme == "http") {
				urls = append(urls, addr)
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if result != 0 {
		return nil, errors.New("spotify: storage-resolve denied CDN access")
	}
	return urls, nil
}
