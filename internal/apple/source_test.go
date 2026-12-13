package apple

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"bitchord/internal/music"
)

func TestInfoAndCompliance(t *testing.T) {
	src, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	info := src.Info()
	if info.ID != SourceID || info.Playback != music.PlaybackStream {
		t.Fatalf("Info = %+v", info)
	}
	if info.Download {
		t.Fatal("Apple Music Info().Download MUST be false")
	}
	for _, cap := range []string{"signIn", "search", "suggest", "home", "browse", "album", "artist", "playlist", "playlists", "liked", "isLiked", "like", "savedAlbums", "saveAlbum", "stations", "stationNext", "lyrics", "stream"} {
		if !src.Can(cap) {
			t.Errorf("Can(%q) = false, want true", cap)
		}
	}
	if src.Can("shows") || src.Can("comments") {
		t.Error("unexpected unsupported capability")
	}
}

func TestArtworkTemplateMapping(t *testing.T) {
	in := "https://is1-ssl.mzstatic.com/image/thumb/Music/v4/aa/bb/{w}x{h}bb.jpg?sig=1"
	want := "https://is1-ssl.mzstatic.com/image/thumb/Music/v4/aa/bb/{size}x{size}bb.jpg?sig=1"
	if got := artworkTemplate(in); got != want {
		t.Fatalf("artworkTemplate = %q, want %q", got, want)
	}
}

func TestSourceAPIEndToEndMock(t *testing.T) {
	var mu sync.Mutex
	var (
		scrobbled     map[string]any
		movedBody     map[string]any
		deletedParams string
		likedCalls    []string
		unauthOnce    = true
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify bearer auto-refresh on 401 once for /v1/catalog/us/search/suggestions.
		if r.URL.Path == "/v1/catalog/us/search/suggestions" {
			mu.Lock()
			first := unauthOnce
			unauthOnce = false
			mu.Unlock()
			if first {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{
					"suggestions": []any{
						map[string]any{"displayTerm": "daft punk"},
						map[string]any{"searchTerm": "discovery"},
					},
				},
			})
			return
		}

		// Play activity beacon endpoint.
		if r.URL.Path == "/play" {
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&scrobbled)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}

		// Scraped bearer page for 401 refresh.
		if r.URL.Path == "/" {
			w.Write([]byte(`<html><script>var t="` + makeTestJWT(time.Now().Add(30*24*time.Hour)) + `";</script></html>`))
			return
		}

		switch r.URL.Path {
		case "/v1/me/storefront":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "us"}}})
		case "/v1/me/account":
			_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"subscription": map[string]any{"active": true}}})
		case "/v1/me/social-profile":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": "u1", "attributes": map[string]any{"name": "Jane Listener", "artwork": map[string]any{"url": "https://img/{w}x{h}bb.jpg"}}}},
			})
		case "/v1/catalog/us/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{
					"songs": map[string]any{
						"next": "/v1/catalog/us/search?offset=25",
						"data": []any{
							map[string]any{
								"id":   "101",
								"type": "songs",
								"attributes": map[string]any{
									"name":             "One More Time",
									"artistName":       "Daft Punk",
									"albumName":        "Discovery",
									"durationInMillis": 320000,
									"playParams":       map[string]any{"id": "101"},
									"artwork":          map[string]any{"url": "https://img/{w}x{h}bb.jpg"},
								},
								"relationships": map[string]any{
									"artists": map[string]any{"data": []any{map[string]any{"id": "ar1", "attributes": map[string]any{"name": "Daft Punk"}}}},
									"albums":  map[string]any{"data": []any{map[string]any{"id": "al1", "attributes": map[string]any{"name": "Discovery"}}}},
								},
							},
						},
					},
				},
			})
		case "/v1/catalog/us/albums/al1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "al1", "type": "albums",
						"attributes": map[string]any{"name": "Discovery", "artistName": "Daft Punk", "releaseDate": "2001-03-12", "artwork": map[string]any{"url": "https://img/{w}x{h}bb.jpg"}},
						"relationships": map[string]any{
							"tracks": map[string]any{
								"data": []any{map[string]any{"id": "101", "type": "songs", "attributes": map[string]any{"name": "One More Time", "artistName": "Daft Punk", "playParams": map[string]any{"id": "101"}}}},
							},
						},
					},
				},
			})
		case "/v1/catalog/us/artists/ar1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "ar1", "type": "artists",
						"attributes": map[string]any{
							"name":    "Daft Punk",
							"artwork": map[string]any{"url": "https://img/{w}x{h}bb.jpg"},
							"editorialArtwork": map[string]any{
								"bannerUber": map[string]any{"url": "https://img/{w}x{h}bb.jpg", "width": 3200, "height": 1200},
							},
						},
						"views": map[string]any{
							"top-songs":   map[string]any{"data": []any{map[string]any{"id": "101", "type": "songs", "attributes": map[string]any{"name": "One More Time", "playParams": map[string]any{"id": "101"}}}}},
							"full-albums": map[string]any{"data": []any{map[string]any{"id": "al1", "type": "albums", "attributes": map[string]any{"name": "Discovery"}}}},
							"singles":     map[string]any{"data": []any{map[string]any{"id": "al2", "type": "albums", "attributes": map[string]any{"name": "Get Lucky"}}}},
						},
					},
				},
			})
		case "/v1/me/recommendations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "rec1", "type": "personal-recommendation",
						"attributes": map[string]any{
							"title":     map[string]any{"stringForDisplay": "Top Picks for You"},
							"hasSeeAll": true,
						},
						"relationships": map[string]any{
							"contents": map[string]any{
								"data": []any{map[string]any{"id": "al1", "type": "albums", "attributes": map[string]any{"name": "Discovery"}}},
							},
						},
					},
				},
			})
		case "/v1/me/recommendations/rec1/view/see-all":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "rec1",
						"attributes": map[string]any{"title": map[string]any{"stringForDisplay": "Top Picks for You"}},
						"relationships": map[string]any{
							"contents": map[string]any{
								"data": []any{map[string]any{"id": "al1", "type": "albums", "attributes": map[string]any{"name": "Discovery"}}},
							},
						},
					},
				},
			})
		case "/v1/catalog/us/charts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{
					"songs": []any{map[string]any{"data": []any{map[string]any{"id": "101", "type": "songs", "attributes": map[string]any{"name": "Chart Song", "playParams": map[string]any{"id": "101"}}}}}},
				},
			})
		case "/v1/catalog/us/genres":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{"id": "34", "attributes": map[string]any{"name": "Music"}},
					map[string]any{"id": "7", "attributes": map[string]any{"name": "Electronic", "parentId": "34"}},
				},
			})
		case "/v1/me/library/songs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "i.lib1", "type": "library-songs",
						"attributes": map[string]any{"name": "Lib Track", "playParams": map[string]any{"id": "i.lib1", "catalogId": "101"}},
					},
				},
			})
		case "/v1/me/ratings/songs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": "101", "attributes": map[string]any{"value": 1}}},
			})
		case "/v1/me/library":
			mu.Lock()
			likedCalls = append(likedCalls, r.Method+" "+r.URL.RawQuery)
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
		case "/v1/me/favorites":
			mu.Lock()
			likedCalls = append(likedCalls, r.Method+" fav "+r.URL.RawQuery)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/v1/me/library/albums":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{
					map[string]any{
						"id": "l.alb1", "type": "library-albums",
						"attributes": map[string]any{"name": "Saved Alb"},
						"relationships": map[string]any{"catalog": map[string]any{"data": []any{map[string]any{"id": "al1", "type": "albums", "attributes": map[string]any{"name": "Discovery"}}}}},
					},
				},
			})
		case "/v1/me/library/playlists":
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "p.new1", "type": "library-playlists", "attributes": map[string]any{"name": "My Mix", "canEdit": true}}}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "p.new1", "type": "library-playlists", "attributes": map[string]any{"name": "My Mix", "canEdit": true, "trackCount": 2}}}})
		case "/v1/me/library/playlists/p.new1":
			if r.Method == http.MethodPatch || r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "p.new1", "type": "library-playlists", "attributes": map[string]any{"name": "My Mix", "canEdit": true, "trackCount": 2}}}})
		case "/v1/me/library/playlists/p.new1/tracks":
			switch r.Method {
			case http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []any{
						map[string]any{"id": "i.row1", "type": "library-songs", "attributes": map[string]any{"name": "First", "playParams": map[string]any{"catalogId": "101"}}},
						map[string]any{"id": "i.row2", "type": "library-songs", "attributes": map[string]any{"name": "Second", "playParams": map[string]any{"catalogId": "102"}}},
					},
				})
			case http.MethodPost:
				w.WriteHeader(http.StatusNoContent)
			case http.MethodDelete:
				mu.Lock()
				deletedParams = r.URL.RawQuery
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			case http.MethodPut:
				mu.Lock()
				_ = json.NewDecoder(r.Body).Decode(&movedBody)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			}
		case "/v1/me/stations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": "ra.u-1", "type": "stations", "attributes": map[string]any{"name": "Jane's Station"}}},
			})
		case "/v1/catalog/us/stations/ra.u-1/next-tracks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": "201", "type": "songs", "attributes": map[string]any{"name": "Radio Hit", "playParams": map[string]any{"id": "201"}}}},
			})
		case "/v1/me/stations/continuous":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{
					"station": map[string]any{"id": "ra.seed1"},
					"tracks": []any{
						map[string]any{"id": "101", "type": "songs", "attributes": map[string]any{"name": "Seed", "playParams": map[string]any{"id": "101"}}},
						map[string]any{"id": "202", "type": "songs", "attributes": map[string]any{"name": "Next Up", "playParams": map[string]any{"id": "202"}}},
					},
				},
			})
		case "/v1/catalog/us/songs/101/syllable-lyrics":
			w.WriteHeader(http.StatusNotFound)
		case "/v1/catalog/us/songs/101/lyrics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"attributes": map[string]any{"ttml": `<tt><body><div><p begin="00:01.000" end="00:03.000">One more time</p></div></body></tt>`}}},
			})
		case "/v1/me/recent/played/tracks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []any{map[string]any{"id": "101", "type": "songs", "attributes": map[string]any{"name": "One More Time", "playParams": map[string]any{"id": "101"}}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	signIn := func(u, cookiesOf string, until []string) (string, error) {
		return "geo=US; media-user-token=test-user-tok==", nil
	}
	dir := t.TempDir()
	src, err := New(dir, signIn)
	if err != nil {
		t.Fatal(err)
	}
	src.c.http = srv.Client()
	src.c.apiBase = srv.URL + "/v1"
	src.c.activityURL = srv.URL + "/play"
	src.c.bearer.pageURL = srv.URL + "/"
	src.c.bearer.http = srv.Client()
	src.c.bearer.token = "initial-bearer"

	// 1. SignIn + session persistence.
	acc, err := src.SignIn()
	if err != nil {
		t.Fatalf("SignIn error: %v", err)
	}
	if acc.ID != "us" || acc.Name != "Jane Listener" || !strings.Contains(acc.ImageURL, "{size}x{size}") {
		t.Fatalf("Account = %+v", acc)
	}

	// 2. Search & Suggest (Suggest tests 401 -> bearer refresh retry!).
	sr, err := src.Search("daft punk", music.SearchTracks, 0)
	if err != nil || len(sr.Tracks) != 1 || sr.Tracks[0].ID != "101" || !sr.More {
		t.Fatalf("Search = (%+v, %v)", sr, err)
	}
	if sr.Tracks[0].Album.ImageURL != "https://img/{size}x{size}bb.jpg" {
		t.Fatalf("Track artwork = %q", sr.Tracks[0].Album.ImageURL)
	}
	sugs, err := src.Suggest("daft")
	if err != nil || len(sugs) != 2 || sugs[0] != "daft punk" {
		t.Fatalf("Suggest = (%v, %v)", sugs, err)
	}

	// 3. Album & Artist.
	alb, err := src.Album("al1")
	if err != nil || alb.Album.Name != "Discovery" || len(alb.Tracks) != 1 {
		t.Fatalf("Album = (%+v, %v)", alb, err)
	}
	art, err := src.Artist("ar1")
	if err != nil || art.Artist.Name != "Daft Punk" || len(art.Tracks) != 1 || len(art.Albums) != 2 {
		t.Fatalf("Artist = (%+v, %v)", art, err)
	}
	if !strings.Contains(art.Artist.Banner, "1600x600") {
		t.Fatalf("Artist banner = %q, want 1600x600", art.Artist.Banner)
	}

	// 4. Home & Browse (charts, genres, shelf).
	home, err := src.Home()
	if err != nil || len(home.Sections) != 1 || home.Sections[0].MorePage != "shelf:rec1" {
		t.Fatalf("Home = (%+v, %v)", home, err)
	}
	shelf, err := src.Browse("shelf:rec1")
	if err != nil || shelf.Title != "Top Picks for You" || len(shelf.Sections) != 1 {
		t.Fatalf("Browse(shelf) = (%+v, %v)", shelf, err)
	}
	charts, err := src.Browse("charts")
	if err != nil || len(charts.Sections) != 1 {
		t.Fatalf("Browse(charts) = (%+v, %v)", charts, err)
	}
	genres, err := src.Browse("genres")
	if err != nil || len(genres.Sections) != 1 || len(genres.Sections[0].Links) != 1 || genres.Sections[0].Links[0].Page != "genre:7" {
		t.Fatalf("Browse(genres) = (%+v, %v)", genres, err)
	}

	// 5. Playlists & Mutations.
	pl, err := src.CreatePlaylist("My Mix")
	if err != nil || pl.ID != "p.new1" || !pl.Mine {
		t.Fatalf("CreatePlaylist = (%+v, %v)", pl, err)
	}
	pls, err := src.Playlists()
	if err != nil || len(pls) != 1 {
		t.Fatalf("Playlists = (%+v, %v)", pls, err)
	}
	fullPl, err := src.Playlist("p.new1")
	if err != nil || len(fullPl.Tracks) != 2 {
		t.Fatalf("Playlist = (%+v, %v)", fullPl, err)
	}
	if err := src.RenamePlaylist("p.new1", "Renamed"); err != nil {
		t.Fatalf("RenamePlaylist: %v", err)
	}
	if err := src.AddToPlaylist("p.new1", []string{"101", "i.custom"}); err != nil {
		t.Fatalf("AddToPlaylist: %v", err)
	}
	if err := src.MovePlaylistTrack("p.new1", 0, 1); err != nil {
		t.Fatalf("MovePlaylistTrack: %v", err)
	}
	if movedBody == nil {
		t.Fatal("MovePlaylistTrack did not send PUT body")
	}
	if err := src.RemoveFromPlaylist("p.new1", []string{"101"}); err != nil {
		t.Fatalf("RemoveFromPlaylist: %v", err)
	}
	if !strings.Contains(deletedParams, "i.row1") {
		t.Fatalf("RemoveFromPlaylist params = %q, want i.row1", deletedParams)
	}
	if err := src.DeletePlaylist("p.new1"); err != nil {
		t.Fatalf("DeletePlaylist: %v", err)
	}

	// 6. Liked, IsLiked, Like, SavedAlbums, SaveAlbum.
	liked, err := src.Liked(0)
	if err != nil || len(liked.Tracks) != 1 || liked.Tracks[0].ID != "101" {
		t.Fatalf("Liked = (%+v, %v)", liked, err)
	}
	isLiked, err := src.IsLiked([]string{"101"})
	if err != nil || !isLiked["101"] {
		t.Fatalf("IsLiked = (%v, %v)", isLiked, err)
	}
	if err := src.Like("101", true); err != nil {
		t.Fatalf("Like: %v", err)
	}
	if len(likedCalls) < 2 {
		t.Fatalf("expected library add + favorite POST, got %v", likedCalls)
	}
	savedAlbs, err := src.SavedAlbums(0)
	if err != nil || len(savedAlbs.Albums) != 1 || savedAlbs.Albums[0].ID != "al1" {
		t.Fatalf("SavedAlbums = (%+v, %v)", savedAlbs, err)
	}

	// 7. Stations & SongStation.
	stations, err := src.Stations()
	if err != nil || len(stations) != 1 || stations[0].ID != "ra.u-1" {
		t.Fatalf("Stations = (%+v, %v)", stations, err)
	}
	stNext, err := src.StationNext("ra.u-1")
	if err != nil || len(stNext) != 1 || stNext[0].ID != "201" {
		t.Fatalf("StationNext = (%+v, %v)", stNext, err)
	}
	songSt, ok := src.SongStation(music.Track{ID: "101", Name: "One More Time"})
	if !ok || songSt.ID != "song:101" {
		t.Fatalf("SongStation = (%+v, %v)", songSt, ok)
	}
	radioTracks, err := src.StationNext(songSt.ID)
	if err != nil || len(radioTracks) != 1 || radioTracks[0].ID != "202" {
		t.Fatalf("SongStation StationNext = (%+v, %v)", radioTracks, err)
	}

	// 8. Lyrics fallback (/syllable-lyrics 404 -> /lyrics).
	lyr, err := src.Lyrics("101")
	if err != nil || len(lyr.Lines) != 1 || lyr.Lines[0].Text != "One more time" {
		t.Fatalf("Lyrics = (%+v, %v)", lyr, err)
	}

	// 9. Recent, Played, Scrobble.
	rec, err := src.Recent()
	if err != nil || len(rec) != 1 {
		t.Fatalf("Recent = (%+v, %v)", rec, err)
	}
	src.Played(sr.Tracks[0])
	src.Scrobble(sr.Tracks[0])
	mu.Lock()
	gotBeacon := scrobbled
	mu.Unlock()
	if gotBeacon == nil || gotBeacon["event_type"] != "JSPLAY" {
		t.Fatalf("Scrobble beacon = %+v", gotBeacon)
	}

	// 10. SignOut clears session.
	if err := src.SignOut(); err != nil {
		t.Fatal(err)
	}
	if a, err := src.Account(); err != nil || a != nil {
		t.Fatalf("Account after SignOut = (%+v, %v), want nil", a, err)
	}
}

func TestSignInRefusesInactiveSubscription(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/storefront":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": "us"}}})
		case "/v1/me/account":
			_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"subscription": map[string]any{"active": false}}})
		}
	}))
	defer srv.Close()

	src, _ := New(t.TempDir(), func(string, string, []string) (string, error) {
		return "media-user-token=unsub-tok", nil
	})
	src.c.http = srv.Client()
	src.c.apiBase = srv.URL + "/v1"
	src.c.bearer.token = "tok"

	if _, err := src.SignIn(); !errors.Is(err, music.ErrSignIn) {
		t.Fatalf("SignIn(unsubscribed) err = %v, want ErrSignIn", err)
	}
}

func TestTrackSetsSourceID(t *testing.T) {
	tr, ok := toTrack(&wireResource{
		ID:         "101",
		Type:       "songs",
		Attributes: wireAttributes{Name: "Track", PlayParams: &wirePlayParams{ID: "101"}},
	}, "us")
	if !ok || tr.Source != SourceID {
		t.Fatalf("toTrack = (%+v, %v), want Source=%q", tr, ok, SourceID)
	}
}
